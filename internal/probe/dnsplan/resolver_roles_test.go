package dnsplan

import (
	"testing"

	"clash-sub-parser/internal/domain"
)

// The production-shaped case has named routes only in client DNS, while node
// addresses and ECH have a dedicated DIRECT resolver and bootstrap group.
func TestDedicatedNodeDNSDoesNotCompileClientRoutes(t *testing.T) {
	const raw = `nameserver: ['https://client.example/dns-query#client-group']
proxy-server-nameserver: ['https://node.example/dns-query#DIRECT']
default-nameserver: ['1.1.1.1#DIRECT']
nameserver-policy: {'+.client.example': ['https://policy.example/dns-query#other-client-group']}
fallback: ['https://fallback.example/dns-query#client-group']
fallback-filter: {geoip: true, geosite: [cn]}
direct-nameserver: ['https://direct.example/dns-query#client-group']
respect-rules: true
`
	saved := domain.DNSSettings{Source: "saved", Revision: 17, Enabled: true, RawYAML: raw}
	p := Compile(saved, Options{})
	if p.Status.State != "ready" || len(p.Status.Diagnostics) != 0 || !p.Dedicated {
		t.Fatalf("unused client routes blocked dedicated node DNS: %+v", p.Status)
	}
	if p.Status.NodeSource != "proxy-server-nameserver" || p.Status.BootstrapSource != "default-nameserver" {
		t.Fatalf("resolver role selection changed: %+v", p.Status)
	}
	if len(p.Node) != 1 || p.Node[0].Host != "node.example" || len(p.Main) != 0 || len(p.Bootstrap) != 1 || p.Bootstrap[0].Host != "1.1.1.1" {
		t.Fatal("worker received an unused client route instead of dedicated node/bootstrap DNS")
	}
	if len(p.Policy)+len(p.Fallback)+len(p.Direct) != 0 {
		t.Fatal("client resolver dependencies were installed in the probe plan")
	}
	if saved.RawYAML != raw || saved.Revision != 17 {
		t.Fatal("compilation altered saved client DNS")
	}
	for _, field := range []string{"nameserver", "nameserver-policy", "fallback", "fallback-filter", "direct-nameserver", "respect-rules"} {
		found := false
		for _, exportOnly := range p.Status.ExportOnlyFields {
			found = found || exportOnly == field
		}
		if !found {
			t.Fatalf("unused client field %s not identified as export-only", field)
		}
	}
}

func TestSelectedResolverRoutesStillFailClosed(t *testing.T) {
	for _, raw := range []string{
		"nameserver: ['https://client.example/dns-query#client-group']",
		"nameserver: [1.1.1.1]\nproxy-server-nameserver: ['https://node.example/dns-query#node-group']",
		"nameserver: [1.1.1.1]\nproxy-server-nameserver: [9.9.9.9]\ndefault-nameserver: ['1.1.1.1#bootstrap-group']",
		"proxy-server-nameserver: [9.9.9.9]\nproxy-server-nameserver-policy: {'+.node.example': ['https://node.example/dns-query#node-group']}",
	} {
		p := compiled(raw, Options{})
		found := false
		for _, d := range p.Status.Diagnostics {
			found = found || d.Code == "unsupported_endpoint_suffix"
		}
		if p.Status.State == "ready" || !found {
			t.Fatalf("selected DNS route was silently bypassed: %+v", p.Status)
		}
	}
}
