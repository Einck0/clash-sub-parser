package dnsplan

import (
	"strings"
	"testing"

	"clash-sub-parser/internal/domain"
	R "github.com/metacubex/mihomo/component/resolver"
	"github.com/metacubex/mihomo/component/trie"
)

func compiled(raw string, o Options) Plan {
	return Compile(domain.DNSSettings{Source: "saved", Enabled: true, Revision: 12, RawYAML: raw}, o)
}
func TestResourceFreeProjection(t *testing.T) {
	p := compiled(`nameserver: [1.1.1.1]
proxy-server-nameserver: [9.9.9.9]
nameserver-policy:
  '*.example': [8.8.8.8]
  z.example: [1.0.0.1]
proxy-server-nameserver-policy:
  '+.node.example': ['https://resolver.example/dns-query#DIRECT']
fallback: [8.8.4.4]
fallback-filter:
  geoip: false
  ipcidr: ['10.0.0.0/8']
  domain: ['+.fallback.example']
fallback-lazy-query: true
cache-max-size: 2048
direct-nameserver: [223.5.5.5]
direct-nameserver-follow-policy: true
hosts:
  a.example: b.example
  b.example: ['192.0.2.1', '2001:db8::1']
use-system-hosts: true
listen: ':53'
`, Options{SystemHostsAvailable: true, SystemHosts: map[string][]string{"host.example": {"192.0.2.2"}}})
	if p.Status.State != "ready" {
		t.Fatalf("projection %+v", p.Status.Diagnostics)
	}
	if !p.Dedicated || p.CacheSize != 2048 || len(p.Policy) != 0 || len(p.NodePolicy) != 1 {
		t.Fatal("policy role/order not projected")
	}
	if strings.Contains(p.NodePolicy[0].Servers[0].Raw, "#") {
		t.Fatal("DIRECT leaked into named core routing")
	}
	if len(p.FallbackCIDRs) != 0 || len(p.FallbackDomains) != 0 || p.FallbackLazy || p.DirectFollowPolicy || len(p.Direct) != 0 {
		t.Fatal("unused client resolver settings leaked into dedicated node resolver")
	}
	if len(p.Hosts) != 3 || p.Hosts[0].Name != "a.example" || p.Hosts[0].Values[0] != "192.0.2.1" {
		t.Fatal("alias/system hosts not frozen")
	}
	evidence := p.Evidence(false)
	if evidence.State != "not_started" || evidence.Generation != nil || evidence.SettingsRevision != 12 {
		t.Fatal("compile claimed runtime readiness")
	}
	if len(evidence.ExportOnlyFields) != 8 {
		t.Fatal("client-only field provenance missing")
	}
}
func TestCapabilityFailuresStayExplicit(t *testing.T) {
	for _, tc := range []struct{ raw, code string }{
		{"respect-rules: true\nnameserver: [https://resolver.example/dns-query]", "unsupported_rule_routing"},
		{"nameserver: ['https://resolver.example/dns-query#eth0']", "unsupported_endpoint_suffix"},
		{"fallback: [1.1.1.1]", "unsupported_geo_resource"},
		{"fallback: [1.1.1.1]\nfallback-filter: {geoip: false, geosite: [cn]}", "unsupported_geo_resource"},
		{"hosts: {a.example: b.example, b.example: a.example}", "invalid_hosts_cycle"},
		{"hosts: {a.example: 'B.EXAMPLE.', b.example: a.example}", "invalid_hosts_cycle"},
		{"hosts: {a.example: b.example, B.EXAMPLE: A.EXAMPLE}", "invalid_hosts_cycle"},
		{"hosts: {a.example: 192.0.2.1, A.EXAMPLE: 192.0.2.2}", "invalid_hosts_duplicate"},
		{"use-system-hosts: true", "missing_system_hosts_snapshot"},
	} {
		p := compiled(tc.raw, Options{})
		if p.Status.State == "ready" {
			t.Fatal("unsupported input became executable")
		}
		found := false
		for _, d := range p.Status.Diagnostics {
			if d.Code == tc.code {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing code %s in %+v", tc.code, p.Status.Diagnostics)
		}
	}
	p := compiled("use-hosts: false\nhosts: {a.example: b.example, b.example: a.example}", Options{})
	if p.Status.State != "ready" || len(p.Hosts) != 0 {
		t.Fatal("disabled hosts were consumed")
	}
}

func TestDNSOptionsRemainExecutable(t *testing.T) {
	p := compiled("prefer-h3: false\nnameserver: ['https://resolver.example/dns-query#ecs=203.0.113.0/24&ecs-override=true&h3=false']", Options{})
	if p.Status.State != "ready" || len(p.Main) != 1 || !strings.Contains(p.Main[0].Raw, "ecs=") {
		t.Fatalf("DNS options were rejected or erased: %+v", p.Status)
	}
	for _, raw := range []string{
		"nameserver: ['https://resolver.example/dns-query#ecs=invalid']",
		"nameserver: ['https://resolver.example/dns-query#skip-cert-verify=true']",
		"nameserver: ['https://resolver.example/dns-query#named-proxy']",
	} {
		if compiled(raw, Options{}).Status.State == "ready" {
			t.Fatal("invalid or unsafe endpoint suffix was admitted")
		}
	}
}

func TestHostsSourcePriorityAcrossAliasesAndCase(t *testing.T) {
	options := Options{SystemHostsAvailable: true, SystemHosts: map[string][]string{
		"proxy.node.test":      {"192.0.2.1"},
		"node.test":            {"192.0.2.1"},
		"Case.Example":         {"192.0.2.1"},
		"terminal.system.test": {"192.0.2.3"},
		"plain.system.test":    {"192.0.2.4"},
	}}
	raw := `use-system-hosts: true
hosts:
  '+.node.test': 'TERMINAL.SYSTEM.TEST.'
  CASE.EXAMPLE: 192.0.2.2
  alias.example: 'PROXY.NODE.TEST.'
`
	for _, enabled := range []bool{true, false} {
		doc := raw
		if !enabled {
			doc += "use-hosts: false\n"
		}
		p := compiled(doc, options)
		if p.Status.State != "ready" {
			t.Fatalf("projection: %+v", p.Status.Diagnostics)
		}
		tree := trie.New[R.HostValue]()
		for _, host := range p.Hosts {
			value, err := R.NewHostValue(host.Values)
			if err != nil {
				t.Fatal(err)
			}
			if err := tree.Insert(host.Name, value); err != nil {
				t.Fatal(err)
			}
		}
		// This is the same effective trie installed as DefaultHosts and used by
		// outbound wrappers; no live system-host lookup is needed for any result.
		for name, expected := range map[string]string{
			"PrOxY.NoDe.TeSt": "192.0.2.3", "node.test": "192.0.2.3",
			"alias.example": "192.0.2.3", "case.example": "192.0.2.2",
			"plain.system.test": "192.0.2.4",
		} {
			if !enabled && name != "plain.system.test" {
				expected = "192.0.2.1"
			}
			match := tree.Search(name)
			if !enabled && name == "alias.example" {
				if match != nil {
					t.Fatal("disabled custom alias was installed")
				}
				continue
			}
			if match == nil || len(match.Data().IPs) != 1 || match.Data().IPs[0].String() != expected {
				t.Fatalf("custom enabled=%t: incorrect layered address for %s", enabled, name)
			}
		}
	}
}
