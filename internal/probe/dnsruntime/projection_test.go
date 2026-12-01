package dnsruntime

import (
	"bytes"
	"context"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsplan"
	R "github.com/metacubex/mihomo/component/resolver"
	"github.com/metacubex/mihomo/component/trie"
	CoreDNS "github.com/metacubex/mihomo/dns"
	D "github.com/miekg/dns"
)

func TestWorkerProjectedMainPolicyFallbackAndHosts(t *testing.T) {
	for _, mode := range []string{"main-policy", "dedicated-policy", "fallback", "hosts", "hosts-alias", "system-hosts", "hosts-wildcard-system", "hosts-case-system", "hosts-alias-system"} {
		t.Run(mode, func(t *testing.T) {
			main := startDNS(t, "udp", nil, true)
			selected := startDNS(t, "udp", nil, false)
			raw := fmt.Sprintf("nameserver: [%q]\ndefault-nameserver: [%q]\n", main.url, main.url)
			options := dnsplan.Options{}
			switch mode {
			case "main-policy":
				raw += fmt.Sprintf("nameserver-policy:\n  '+.node.test': [%q]\n", selected.url)
			case "dedicated-policy":
				raw += fmt.Sprintf("proxy-server-nameserver: [%q]\nproxy-server-nameserver-policy:\n  '+.node.test': [%q]\n", main.url, selected.url)
			case "fallback":
				raw += fmt.Sprintf("fallback: [%q]\nfallback-filter: {geoip: false, domain: ['+.node.test']}\n", selected.url)
			case "hosts":
				raw += "hosts: {proxy.node.test: 127.0.0.1}\n"
			case "hosts-alias":
				raw += fmt.Sprintf("hosts: {proxy.node.test: alias.node.test}\nnameserver-policy:\n  alias.node.test: [%q]\n", selected.url)
			case "system-hosts":
				raw += "use-system-hosts: true\n"
				options.SystemHostsAvailable = true
				options.SystemHosts = map[string][]string{"proxy.node.test": {"127.0.0.1"}}
			case "hosts-wildcard-system", "hosts-case-system", "hosts-alias-system":
				raw += "use-system-hosts: true\n"
				options.SystemHostsAvailable = true
				options.SystemHosts = map[string][]string{"proxy.node.test": {"127.0.0.2"}, "n1.shared.test": {"127.0.0.2"}, "terminal.system.test": {"127.0.0.1"}}
				switch mode {
				case "hosts-wildcard-system":
					raw += "hosts: {'+.node.test': 127.0.0.1}\n"
				case "hosts-case-system":
					raw += "hosts: {PROXY.NODE.TEST: 127.0.0.1}\n"
				case "hosts-alias-system":
					raw += "hosts: {proxy.node.test: 'N1.SHARED.TEST.', '+.shared.test': terminal.system.test}\n"
				}
			}
			plan := dnsplan.Compile(domain.DNSSettings{Source: "saved", Enabled: true, Revision: 1, RawYAML: raw}, options)
			g := launchPlan(t, plan, EgressPolicy{AllowedDNS: []netip.AddrPort{main.ap, selected.ap}}, nil)
			lease, err := g.Acquire()
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Close()
			node, _ := httpNode(t)
			session, err := lease.OpenSession(context.Background(), node)
			if err != nil {
				t.Fatal(err)
			}
			getThrough(t, session)
			if mode == "hosts" || mode == "system-hosts" || mode == "hosts-wildcard-system" || mode == "hosts-case-system" || mode == "hosts-alias-system" {
				if main.has("proxy.node.test.", D.TypeA) || selected.has("proxy.node.test.", D.TypeA) {
					t.Fatal("literal hosts escaped to DNS")
				}
			} else {
				query := "proxy.node.test."
				if mode == "hosts-alias" {
					query = "alias.node.test."
				}
				if !selected.has(query, D.TypeA) {
					t.Fatal("selected resolver did not receive node lookup")
				}
			}
			if main.has("target.remote.invalid.", D.TypeA) || selected.has("target.remote.invalid.", D.TypeA) {
				t.Fatal("ordinary target was locally resolved")
			}
		})
	}
}

func TestHostsAddressAliasPreservesECHIdentityAndPolicy(t *testing.T) {
	originalECH, aliasECH := []byte("original-ech-fixture"), []byte("alias-ech-fixture")
	original := startDNS(t, "udp", originalECH, false)
	alias := startDNS(t, "udp", aliasECH, false)
	raw := fmt.Sprintf(`nameserver: [%q]
default-nameserver: [%q]
nameserver-policy:
  secret.node.test: [%q]
  address.node.test: [%q]
hosts: {secret.node.test: address.node.test}
`, original.url, original.url, original.url, alias.url)
	plan := dnsplan.Compile(domain.DNSSettings{Source: "saved", Enabled: true, RawYAML: raw}, dnsplan.Options{})
	if plan.Status.State != "ready" {
		t.Fatalf("plan: %+v", plan.Status.Diagnostics)
	}
	servers := func(entries []dnsplan.Endpoint) []CoreDNS.NameServer {
		t.Helper()
		var out []CoreDNS.NameServer
		for _, entry := range entries {
			parsed, err := CoreDNS.ParseNameServer([]string{entry.Raw})
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, parsed...)
		}
		return out
	}
	var policies []CoreDNS.Policy
	for _, policy := range plan.Policy {
		policies = append(policies, CoreDNS.Policy{Domain: policy.Domain, NameServers: servers(policy.Servers)})
	}
	core := CoreDNS.NewResolver(CoreDNS.Config{Main: servers(plan.Main), Default: servers(plan.Bootstrap), Policy: policies}).Resolver
	t.Cleanup(core.ResetConnection)
	hosts := trie.New[R.HostValue]()
	for _, host := range plan.Hosts {
		value, err := R.NewHostValue(host.Values)
		if err != nil {
			t.Fatal(err)
		}
		if err := hosts.Insert(host.Name, value); err != nil {
			t.Fatal(err)
		}
	}
	r := &hostsResolver{Resolver: core, hosts: hosts}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if ips, err := r.LookupIPv4(ctx, "SECRET.NODE.TEST."); err != nil || len(ips) != 1 || ips[0].String() != "127.0.0.1" {
		t.Fatalf("address alias lookup: %v, %v", ips, err)
	}
	for _, typ := range []uint16{D.TypeA, D.TypeAAAA} {
		q := new(D.Msg).SetQuestion("secret.node.test.", typ)
		reply, err := r.ExchangeContext(ctx, q)
		if err != nil || reply == nil || len(reply.Answer) == 0 || reply.Answer[0].Header().Rrtype != D.TypeCNAME {
			t.Fatalf("address exchange lost alias for type %d: %v", typ, err)
		}
		if q.Question[0].Name != "secret.node.test." || !alias.has("address.node.test.", typ) {
			t.Fatal("address lookup mutated input or missed alias policy")
		}
	}
	got, err := r.ResolveECH(ctx, "secret.node.test")
	if err != nil || !bytes.Equal(got, originalECH) {
		t.Fatalf("ECH identity changed: %v", err)
	}
	for _, typ := range []uint16{D.TypeHTTPS, D.TypeTXT} {
		q := new(D.Msg).SetQuestion("secret.node.test.", typ)
		reply, err := r.ExchangeContext(ctx, q)
		if err != nil || reply == nil || reply.Question[0].Name != q.Question[0].Name {
			t.Fatalf("non-address identity changed for type %d: %v", typ, err)
		}
		for _, answer := range reply.Answer {
			if answer.Header().Rrtype == D.TypeCNAME {
				t.Fatal("hosts manufactured CNAME for non-address query")
			}
		}
		if !original.has("secret.node.test.", typ) || alias.has("address.node.test.", typ) {
			t.Fatal("non-address query used address alias/policy")
		}
	}
	if original.has("secret.node.test.", D.TypeA) || original.has("secret.node.test.", D.TypeAAAA) {
		t.Fatal("address alias unexpectedly resolved original identity")
	}
}
