package dnsplan

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"testing"

	"clash-sub-parser/internal/domain"
)

func TestCompileSelectionAndFailures(t *testing.T) {
	cases := []struct {
		name                            string
		s                               domain.DNSSettings
		wantState, wantSource, wantHost string
	}{
		{"unsaved defaults are not saved", domain.DefaultDNSSettings(), "ready", "auto", "223.5.5.5"},
		{"outer disabled ignores document", domain.DNSSettings{Source: "saved", Enabled: false, RawYAML: "nameserver: [9.9.9.9]"}, "ready", "auto", "223.5.5.5"},
		{"outer enable overrides yaml", domain.DNSSettings{Source: "saved", Enabled: true, RawYAML: "enable: false\nnameserver: [9.9.9.9]"}, "ready", "nameserver", "9.9.9.9"},
		{"dedicated", domain.DNSSettings{Source: "saved", Enabled: true, RawYAML: "nameserver: [9.9.9.9]\nproxy-server-nameserver: [https://resolver.example/dns-query]"}, "ready", "proxy-server-nameserver", "resolver.example"},
		{"explicit malformed", domain.DNSSettings{Source: "saved", Enabled: true, RawYAML: "nameserver: ['']"}, "invalid", "", ""},
		{"bootstrap terminates", domain.DNSSettings{Source: "saved", Enabled: true, RawYAML: "default-nameserver: [dns.example]"}, "invalid", "", ""},
		{"h3 is not downgraded", domain.DNSSettings{Source: "saved", Enabled: true, RawYAML: "nameserver: ['https://dns.example/dns-query#h3=true']"}, "unsupported", "", ""},
		{"quic explicit unsupported", domain.DNSSettings{Source: "saved", Enabled: true, RawYAML: "nameserver: ['quic://dns.example']"}, "unsupported", "", ""},
		{"unknown strategy not ignored", domain.DNSSettings{Source: "saved", Enabled: true, RawYAML: "respect-rules: true"}, "unsupported", "", ""},
		{"db error not default", domain.DNSSettings{Source: "error"}, "invalid", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := Compile(tc.s, Options{})
			if p.Status.State != tc.wantState {
				t.Fatalf("state %s diagnostics %+v", p.Status.State, p.Status.Diagnostics)
			}
			if tc.wantSource != "" && (p.Status.NodeSource != tc.wantSource || len(p.Node) == 0 || p.Node[0].Host != tc.wantHost) {
				t.Fatalf("selection %+v", p)
			}
		})
	}
}
func TestSystemFallbackAndSafeStatus(t *testing.T) {
	s := domain.DNSSettings{Source: "saved", Revision: 17, Enabled: true, RawYAML: "nameserver: [https://dns.example/dns-query]"}
	p := Compile(s, Options{})
	b, _ := json.Marshal(p.Status)
	if strings.Contains(string(b), "synthetic") || strings.Contains(string(b), "dns.example") {
		t.Fatal("status leaked resolver data")
	}
	if p.Status.Revision != 17 || len(p.Status.Fingerprint) != 64 {
		t.Fatal("missing plan identity")
	}
	if Compile(domain.DefaultDNSSettings(), Options{DisablePublicFallback: true}).Status.State == "ready" {
		t.Fatal("no system snapshot must not be ready")
	}
	p = Compile(domain.DefaultDNSSettings(), Options{DisablePublicFallback: true, SystemDNS: []netip.Addr{netip.MustParseAddr("127.0.0.53")}})
	if p.Status.State != "ready" || !p.Node[0].System || p.Node[0].Port != 53 {
		t.Fatalf("system snapshot: %+v", p)
	}
	changed := s
	changed.Revision++
	if Compile(changed, Options{}).Status.Fingerprint == Compile(s, Options{}).Status.Fingerprint {
		t.Fatal("revision not represented")
	}
}

func TestPolicyValidationAndDedicatedPrerequisite(t *testing.T) {
	for _, tc := range []struct{ matcher, dedicated, state string }{
		{"node.example", "proxy-server-nameserver: [1.1.1.1]\n", "ready"},
		{"node.example", "", "unsupported"},
		{".", "proxy-server-nameserver: [1.1.1.1]\n", "invalid"},
		{"+", "proxy-server-nameserver: [1.1.1.1]\n", "invalid"},
		{"**..example", "proxy-server-nameserver: [1.1.1.1]\n", "invalid"},
		{"geosite:synthetic-secret", "proxy-server-nameserver: [1.1.1.1]\n", "unsupported"},
	} {
		raw := tc.dedicated + fmt.Sprintf("proxy-server-nameserver-policy:\n  %q: [9.9.9.9]\n", tc.matcher)
		p := Compile(domain.DNSSettings{Source: "saved", Enabled: true, RawYAML: raw}, Options{})
		if p.Status.State != tc.state {
			t.Fatalf("state %s want %s", p.Status.State, tc.state)
		}
		for _, d := range p.Status.Diagnostics {
			if d.Field != "proxy-server-nameserver-policy" {
				t.Fatal("unsafe policy diagnostic")
			}
		}
	}
}

func TestDiagnosticsNeverEchoArbitraryYAMLKeysOrUserinfo(t *testing.T) {
	keys := []string{"synthetic-secret-key", "https://synthetic-secret-user:synthetic-secret-password@private.invalid/path", "synthetic-secret-" + strings.Repeat("long-text-", 1000)}
	var inputs []string
	for _, key := range keys {
		inputs = append(inputs, fmt.Sprintf("%q: true\n", key))
	}
	for _, scheme := range []string{"http", "https", "tls", "udp", "tcp"} {
		inputs = append(inputs, fmt.Sprintf("nameserver: [%q]\n", scheme+"://synthetic-secret-user:synthetic-secret-password@dns.invalid"))
	}
	for _, raw := range inputs {
		p := Compile(domain.DNSSettings{Source: "saved", Enabled: true, RawYAML: raw}, Options{})
		if p.Status.State == "ready" {
			t.Fatal("unsupported/credential input accepted")
		}
		b, err := json.Marshal(p.Status)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "synthetic-secret") || strings.Contains(string(b), "private.invalid") || len(b) > 2048 {
			t.Fatal("unsafe diagnostic content")
		}
		for _, diagnostic := range p.Status.Diagnostics {
			if diagnostic.Field != diagnosticField(diagnostic.Field) {
				t.Fatal("field not on public allowlist")
			}
		}
	}
	for _, key := range keys {
		p := Compile(domain.DNSSettings{Source: "saved", Enabled: true, RawYAML: fmt.Sprintf("%q: true\n", key)}, Options{})
		if len(p.Status.Diagnostics) != 1 || p.Status.Diagnostics[0].Field != "raw_yaml" {
			t.Fatal("unknown key must map to raw_yaml")
		}
	}
}
