package dnsruntime

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/netip"
	"os"
	"strings"
	"syscall"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsplan"
)

// SnapshotConfig is supplied by the process owner, never the settings API.
// Empty paths select the conventional system files. Readers are bounded and
// require regular files (symlinked resolv.conf is allowed after opening).
type SnapshotConfig struct {
	ResolvPath            string
	HostsPath             string
	DisablePublicFallback bool
	Egress                EgressPolicy
}

func readSystemFile(path string, limit int64) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("system_snapshot_read_failed")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("system_snapshot_read_failed")
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, errors.New("system_snapshot_read_failed")
	}
	return b, nil
}
func systemNameservers(path string) ([]netip.Addr, error) {
	b, err := readSystemFile(path, 64<<10)
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	seen := map[netip.Addr]bool{}
	scanner := bufio.NewScanner(strings.NewReader(string(b)))
	for scanner.Scan() {
		parts := strings.Fields(strings.SplitN(strings.SplitN(scanner.Text(), "#", 2)[0], ";", 2)[0])
		if len(parts) == 0 || parts[0] != "nameserver" {
			continue
		}
		if len(parts) != 2 {
			return nil, errors.New("system_snapshot_read_failed")
		}
		ip, err := netip.ParseAddr(parts[1])
		if err != nil || ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() {
			return nil, errors.New("system_snapshot_read_failed")
		}
		ip = ip.Unmap()
		if !seen[ip] {
			seen[ip] = true
			out = append(out, ip)
		}
		if len(out) > 32 {
			return nil, errors.New("system_snapshot_read_failed")
		}
	}
	if scanner.Err() != nil {
		return nil, errors.New("system_snapshot_read_failed")
	}
	return out, nil
}
func systemHosts(path string) (map[string][]string, error) {
	b, err := readSystemFile(path, 1<<20)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	scanner := bufio.NewScanner(strings.NewReader(string(b)))
	for scanner.Scan() {
		fields := strings.Fields(strings.SplitN(scanner.Text(), "#", 2)[0])
		if len(fields) == 0 {
			continue
		}
		if len(fields) < 2 || len(fields) > 65 {
			return nil, errors.New("system_snapshot_read_failed")
		}
		ip, err := netip.ParseAddr(fields[0])
		if err != nil || ip.Zone() != "" {
			return nil, errors.New("system_snapshot_read_failed")
		}
		for _, name := range fields[1:] {
			name = strings.ToLower(strings.TrimSuffix(name, "."))
			if len(name) > 253 || name == "" {
				return nil, errors.New("system_snapshot_read_failed")
			}
			for _, r := range name {
				if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_') {
					return nil, errors.New("system_snapshot_read_failed")
				}
			}
			if len(out[name]) >= 32 {
				return nil, errors.New("system_snapshot_read_failed")
			}
			out[name] = append(out[name], ip.Unmap().String())
			if len(out) > 4096 {
				return nil, errors.New("system_snapshot_read_failed")
			}
		}
	}
	if scanner.Err() != nil {
		return nil, errors.New("system_snapshot_read_failed")
	}
	return out, nil
}

// Options is read-only and performs no resolution or worker creation. Missing
// optional snapshots are not errors unless the compiled plan actually needs one.
func (c SnapshotConfig) Options() dnsplan.Options {
	options, _, _ := c.capture()
	return options
}
func (c SnapshotConfig) capture() (dnsplan.Options, error, error) {
	rp, hp := c.ResolvPath, c.HostsPath
	if rp == "" {
		rp = "/etc/resolv.conf"
	}
	if hp == "" {
		hp = "/etc/hosts"
	}
	dns, dnsErr := systemNameservers(rp)
	hosts, hostsErr := systemHosts(hp)
	return dnsplan.Options{DisablePublicFallback: c.DisablePublicFallback, SystemDNS: dns, SystemHosts: hosts, SystemHostsAvailable: hostsErr == nil}, dnsErr, hostsErr
}

// Loader reads the saved document when a run is admitted, and again after waits.
// A repository read failure never substitutes DefaultDNSSettings or public DNS.
func (c SnapshotConfig) Loader(repo domain.DNSSettingsRepository) SnapshotLoader {
	// Clone deployment permissions once: caller slice mutation cannot widen a
	// previously configured manager's future generations.
	c.Egress.AllowedDNS = append([]netip.AddrPort(nil), c.Egress.AllowedDNS...)
	c.Egress.Certificates = append([]string(nil), c.Egress.Certificates...)
	return func(ctx context.Context) (Snapshot, error) {
		if repo == nil {
			return Snapshot{}, unavailable(domain.ProbeDNSStatus{Source: "unknown"}, "dns_settings_unavailable")
		}
		settings, err := repo.Get(ctx)
		if err != nil || settings == nil {
			return Snapshot{}, unavailable(domain.ProbeDNSStatus{Source: "unknown"}, "dns_settings_unavailable")
		}
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		options, dnsErr, hostsErr := c.capture()
		p := dnsplan.Compile(*settings, options)
		for _, diagnostic := range p.Status.Diagnostics {
			if diagnostic.Code == "missing_system_dns" && dnsErr != nil {
				return Snapshot{}, unavailable(p.Evidence(false), "dns_system_dns_read_failed")
			}
			if diagnostic.Code == "missing_system_hosts_snapshot" && hostsErr != nil {
				return Snapshot{}, unavailable(p.Evidence(false), "dns_system_hosts_read_failed")
			}
		}
		egress := c.Egress
		// Only this trusted snapshot grants the exact system IP:53 exception.
		egress.SystemDNS = append([]netip.Addr(nil), options.SystemDNS...)
		return Snapshot{Plan: p, Egress: egress}, nil
	}
}

// ParseAllowedDNS accepts a bounded deployment-only list of exact IP:port pairs.
// It cannot authorize hostnames, CIDRs, wildcard ports, or API-supplied values.
func ParseAllowedDNS(raw string) ([]netip.AddrPort, error) {
	if len(raw) > 4096 {
		return nil, errors.New("invalid_probe_dns_allowlist")
	}
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) > 32 {
		return nil, errors.New("invalid_probe_dns_allowlist")
	}
	var out []netip.AddrPort
	for _, part := range parts {
		ap, err := netip.ParseAddrPort(strings.TrimSpace(part))
		if err != nil || ap.Port() == 0 || ap.Addr().Zone() != "" || ap.Addr().IsUnspecified() || ap.Addr().IsMulticast() || ap.Addr().IsLinkLocalUnicast() {
			return nil, errors.New("invalid_probe_dns_allowlist")
		}
		out = append(out, netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port()))
	}
	return out, nil
}
