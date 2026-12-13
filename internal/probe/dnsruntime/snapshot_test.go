package dnsruntime

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"clash-sub-parser/internal/domain"
)

type snapshotRepo struct {
	settings domain.DNSSettings
	err      error
}

func (r *snapshotRepo) Get(context.Context) (*domain.DNSSettings, error) {
	s := r.settings
	return &s, r.err
}
func (r *snapshotRepo) Update(context.Context, *domain.DNSSettings, int64) error { return nil }
func TestSnapshotTrustBoundaryAndReadFailure(t *testing.T) {
	dir := t.TempDir()
	resolv, hosts := filepath.Join(dir, "resolv.conf"), filepath.Join(dir, "hosts")
	if err := os.WriteFile(resolv, []byte("# controlled fixture\nnameserver 127.0.0.53\nnameserver ::1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hosts, []byte("127.0.0.9 proxy.test alias.test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := SnapshotConfig{ResolvPath: resolv, HostsPath: hosts}
	repo := &snapshotRepo{settings: domain.DNSSettings{Source: "saved", Revision: 7, Enabled: true, RawYAML: "nameserver: [system]\nuse-system-hosts: true\n"}}
	snap, err := cfg.Loader(repo)(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Plan.Status.State != "ready" || len(snap.Plan.Main) != 2 || !snap.Plan.Main[0].System || len(snap.Egress.SystemDNS) != 2 || len(snap.Plan.Hosts) != 2 {
		t.Fatalf("snapshot did not reach the real plan: %+v", snap.Plan.Status)
	}
	gw := newGateway(snap.Egress, 4)
	if !gw.permit(netip.MustParseAddrPort("127.0.0.53:53"), true) || gw.permit(netip.MustParseAddrPort("127.0.0.53:54"), true) || gw.permit(netip.MustParseAddrPort("127.0.0.53:53"), false) {
		t.Fatal("system exception not exact IP:53 and source-bound")
	}
	// API YAML never creates deployment exceptions, even for the same private IP.
	repo.settings.RawYAML = "nameserver: [127.0.0.53]\n"
	snap, err = cfg.Loader(repo)(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if snap.Plan.Main[0].System || len(snap.Egress.AllowedDNS) != 0 {
		t.Fatal("user input promoted to trusted egress permission")
	}
	repo.err = errors.New("database secret must not escape")
	_, err = cfg.Loader(repo)(context.Background())
	if err == nil || err.Error() != "dns_settings_unavailable" {
		t.Fatal("repository failure became defaults or leaked")
	}
	repo.err = nil
	cfg.ResolvPath = filepath.Join(dir, "absent")
	repo.settings.RawYAML = "nameserver: [system]\n"
	_, err = cfg.Loader(repo)(context.Background())
	var readFailure *AdmissionError
	if !errors.As(err, &readFailure) || readFailure.Code != "dns_system_dns_read_failed" || readFailure.Status.State != "unavailable" {
		t.Fatal("explicit system read failure silently fell back")
	}
	repo.settings.Enabled = false
	snap, err = cfg.Loader(repo)(context.Background())
	if err != nil || snap.Plan.Status.State != "ready" || snap.Plan.Status.NodeSource != "auto" {
		t.Fatal("unneeded snapshot failure blocked public auto fallback")
	}
	cfg.DisablePublicFallback = true
	_, err = cfg.Loader(repo)(context.Background())
	if !errors.As(err, &readFailure) || readFailure.Status.State != "unavailable" {
		t.Fatal("disabled public fallback ignored missing trusted system DNS")
	}
}
func TestSystemSnapshotLimitsAndDeploymentInput(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "resolv")
	if err := os.WriteFile(p, []byte(strings.Repeat("x", (64<<10)+1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := systemNameservers(p); err == nil {
		t.Fatal("unbounded resolv.conf")
	}
	if err := os.WriteFile(p, []byte("nameserver private.example\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := systemNameservers(p); err == nil {
		t.Fatal("system snapshot performed implicit hostname resolution")
	}
	h := filepath.Join(dir, "hosts")
	if err := os.WriteFile(h, []byte(strings.Repeat("x", (1<<20)+1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := systemHosts(h); err == nil {
		t.Fatal("unbounded hosts snapshot")
	}
	for _, raw := range []string{"127.0.0.1", "private.test:53", "127.0.0.0/8:53", "127.0.0.1:0", "169.254.1.1:53", "secret@127.0.0.1:53"} {
		if _, err := ParseAllowedDNS(raw); err == nil {
			t.Errorf("allowed invalid deployment endpoint %q", raw)
		}
	}
	if endpoints, err := ParseAllowedDNS("127.0.0.1:5353,[::1]:53"); err != nil || len(endpoints) != 2 {
		t.Fatal("exact deployment exceptions rejected")
	}
}
