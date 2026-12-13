package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsplan"
	"clash-sub-parser/internal/probe/dnsruntime"
	"clash-sub-parser/internal/repository/sqlite"
	transporthttp "clash-sub-parser/internal/transport/http"
)

func TestDNSStatusWorkerProcess(t *testing.T) {
	if len(os.Args) == 0 || os.Args[len(os.Args)-1] != "dns-status-worker-child" {
		t.Skip("private subprocess entry")
	}
	os.Exit(dnsruntime.ServeInherited())
}

// The HTTP callback reads actual manager state. These handlers must not acquire
// a lease; readiness here proves a live generation, not successful DNS traffic.
func TestDNSSettingsRuntimeEvidenceBinding(t *testing.T) {
	db := newCleanSQLiteDB(t)
	repo := sqlite.NewDNSSettingsRepository(db)
	manager := dnsruntime.NewManager(dnsruntime.LaunchOptions{Args: []string{"-test.run=^TestDNSStatusWorkerProcess$", "--", "dns-status-worker-child"}})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := manager.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	callbackCalls := 0
	router := transporthttp.NewRouter(transporthttp.RouterConfig{
		DNSSettingsRepository: repo,
		DNSProbeEvidence: func(s domain.DNSSettings, draft bool) domain.ProbeDNSStatus {
			callbackCalls++
			p := dnsplan.Compile(s, dnsplan.Options{})
			if draft {
				return p.Evidence(true)
			}
			return manager.StatusForPlan(p)
		},
	})
	request := func(method, path string, body any) domain.ProbeDNSStatus {
		t.Helper()
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("HTTP %d", w.Code)
		}
		var response struct {
			Data struct {
				Probe domain.ProbeDNSStatus `json:"probe"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response.Data.Probe
	}
	path := "/api/v1/settings/dns"
	initial := request(http.MethodGet, path, nil)
	if initial.State != "not_started" || initial.Generation != nil || initial.Source != "default" {
		t.Fatal("GET invented runtime")
	}
	// Literal loopback DNS does not need bootstrap; no lookup is issued by
	// initialization. No public DNS or production node is used by this test.
	raw := "nameserver: [127.0.0.1:1053]\ndefault-nameserver: [127.0.0.1:1053]\n"
	put := request(http.MethodPut, path, map[string]any{"enabled": true, "raw_yaml": raw, "expected_revision": 0})
	if put.State != "not_started" || put.SettingsRevision != 1 || put.Generation != nil {
		t.Fatal("save started worker or lost revision")
	}
	draft := request(http.MethodPost, path+"/validate", map[string]any{"enabled": true, "raw_yaml": raw})
	if draft.State != "not_started" || draft.Source != "draft" || draft.SettingsRevision != 0 || draft.Generation != nil {
		t.Fatal("draft acquired runtime evidence")
	}
	load := func(ctx context.Context) (dnsruntime.Snapshot, error) {
		s, err := repo.Get(ctx)
		if err != nil {
			return dnsruntime.Snapshot{}, err
		}
		return dnsruntime.Snapshot{Plan: dnsplan.Compile(*s, dnsplan.Options{}), Egress: dnsruntime.EgressPolicy{AllowedDNS: []netip.AddrPort{netip.MustParseAddrPort("127.0.0.1:1053")}}}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	lease, err := manager.Acquire(ctx, load)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	ready := request(http.MethodGet, path, nil)
	if ready.State != "ready" || ready.Generation == nil || *ready.Generation != *lease.Status.Generation || ready.SettingsRevision != 1 {
		t.Fatal("matching live generation not exposed")
	}
	draft = request(http.MethodPost, path+"/validate", map[string]any{"enabled": true, "raw_yaml": raw})
	if draft.State != "not_started" || draft.Source != "draft" || draft.Generation != nil {
		t.Fatal("draft borrowed saved generation")
	}
	changed := request(http.MethodPut, path, map[string]any{"enabled": true, "raw_yaml": raw, "expected_revision": 1})
	if changed.State != "not_started" || changed.SettingsRevision != 2 || changed.Generation != nil {
		t.Fatal("old generation certified new revision")
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	newLease, err := manager.Acquire(ctx, load)
	if err != nil {
		t.Fatal(err)
	}
	defer newLease.Close()
	newReady := request(http.MethodGet, path, nil)
	if newReady.State != "ready" || newReady.SettingsRevision != 2 || newReady.Generation == nil || *newReady.Generation != *newLease.Status.Generation {
		t.Fatal("new revision did not have matching live evidence before reap")
	}
	if err := newLease.Close(); err != nil {
		t.Fatal(err)
	}
	if err := manager.Close(ctx); err != nil {
		t.Fatal(err)
	}
	after := request(http.MethodGet, path, nil)
	if after.State != "not_started" || after.Generation != nil || after.SettingsRevision != newReady.SettingsRevision || after.Source != newReady.Source {
		t.Fatal("same revision did not return to not_started after reap")
	}
	if callbackCalls != 8 {
		t.Fatalf("callback calls=%d", callbackCalls)
	}
}
