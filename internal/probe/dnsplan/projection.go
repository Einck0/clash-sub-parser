package dnsplan

import (
	"net/netip"
	"sort"
	"strings"

	R "github.com/metacubex/mihomo/component/resolver"
	"github.com/metacubex/mihomo/component/trie"
	"gopkg.in/yaml.v3"
)

// project uses only exported pure core validators and data structures. It never
// executes the client config parser/apply path or loads geodata/provider files.
func project(p *Plan, cfg map[string]any, raw string, o Options, fail func(string, string)) {
	if p.Dedicated {
		// Project the selected node/ECH role only. Main/direct role requests
		// fail explicitly in the worker; they must not alias node DNS or silently
		// execute client named routes DIRECT. The saved map stays untouched.
		active := make(map[string]any, len(cfg))
		for key, value := range cfg {
			if !mainResolverFields[key] {
				active[key] = value
			}
		}
		cfg = active
	}
	policy := func(field string) []Policy {
		values, ok := cfg[field].(map[string]any)
		if !ok || len(values) == 0 {
			return nil
		}
		if len(values) > 128 {
			fail("invalid_policy_count", field)
			return nil
		}
		// Preserve the document's rule order. Sorting a map changes overlapping core
		// policy precedence and is not a semantics-preserving projection.
		var out []Policy
		for _, pattern := range orderedMappingKeys(raw, field) {
			if strings.ContainsAny(pattern, ":,/\\ \t\r\n") {
				fail("unsupported_policy_matcher", field)
				continue
			}
			if _, err := trie.ValidAndSplitDomain(pattern); err != nil {
				fail("invalid_policy_matcher", field)
				continue
			}
			servers, ok := stringsValue(values[pattern])
			if !ok || len(servers) == 0 || len(servers) > 32 {
				fail("invalid_policy_servers", field)
				continue
			}
			entry := Policy{Domain: pattern}
			for _, server := range servers {
				endpoints, code := parseEndpoint(server, o)
				if code != "" {
					fail(code, field)
				} else {
					entry.Servers = append(entry.Servers, endpoints...)
				}
			}
			out = append(out, entry)
		}
		return out
	}
	p.Policy = policy("nameserver-policy")
	if values, ok := cfg["proxy-server-nameserver-policy"].(map[string]any); ok && len(values) > 0 && !p.Dedicated {
		fail("unsupported_policy_without_dedicated", "proxy-server-nameserver-policy")
	} else {
		p.NodePolicy = policy("proxy-server-nameserver-policy")
	}
	if v, exists := cfg["fallback-lazy-query"]; exists {
		b, ok := v.(bool)
		if !ok {
			fail("invalid_fallback_filter", "fallback-lazy-query")
		} else {
			p.FallbackLazy = b
		}
	}
	if len(p.Fallback) > 0 {
		filter, _ := cfg["fallback-filter"].(map[string]any)
		geo, explicit := filter["geoip"].(bool)
		if !explicit || geo {
			fail("unsupported_geo_resource", "fallback-filter")
		}
	}
	if filter, ok := cfg["fallback-filter"].(map[string]any); ok {
		for key, v := range filter {
			switch key {
			case "geoip":
				b, ok := v.(bool)
				if !ok {
					fail("invalid_fallback_filter", "fallback-filter")
				} else if b {
					fail("unsupported_geo_resource", "fallback-filter")
				}
			case "geoip-code":
				if _, ok := v.(string); !ok {
					fail("invalid_fallback_filter", "fallback-filter")
				}
			case "geosite":
				xs, ok := stringsValue(v)
				if !ok {
					fail("invalid_fallback_filter", "fallback-filter")
				} else if len(xs) > 0 {
					fail("unsupported_geo_resource", "fallback-filter")
				}
			case "ipcidr", "domain":
				xs, ok := stringsValue(v)
				if !ok || len(xs) > 256 {
					fail("invalid_fallback_filter", "fallback-filter")
					continue
				}
				for _, value := range xs {
					if key == "ipcidr" {
						prefix, err := netip.ParsePrefix(value)
						if err != nil {
							fail("invalid_fallback_cidr", "fallback-filter")
						} else {
							p.FallbackCIDRs = append(p.FallbackCIDRs, prefix.Masked().String())
						}
					} else {
						if strings.ContainsAny(value, ":,/\\ \t\r\n") {
							fail("unsupported_policy_matcher", "fallback-filter")
							continue
						}
						if _, err := trie.ValidAndSplitDomain(value); err != nil {
							fail("invalid_policy_matcher", "fallback-filter")
						} else {
							p.FallbackDomains = append(p.FallbackDomains, value)
						}
					}
				}
			default:
				fail("unsupported_fallback_filter", "fallback-filter")
			}
		}
	}
	// The full core parser defaults fallback geoip to CN. Without geodata,
	// require explicit geoip:false rather than silently changing that policy.
	p.Hosts = projectHosts(cfg, o, fail)
}
func stringsValue(v any) ([]string, bool) {
	switch x := v.(type) {
	case string:
		return []string{x}, true
	case []any:
		out := make([]string, 0, len(x))
		for _, v := range x {
			s, ok := v.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	case []string:
		return append([]string(nil), x...), true
	default:
		return nil, false
	}
}
func orderedMappingKeys(raw, field string) []string {
	var doc yaml.Node
	if yaml.Unmarshal([]byte(raw), &doc) != nil || len(doc.Content) != 1 {
		return nil
	}
	root := doc.Content[0]
	if len(root.Content) == 2 && root.Content[0].Value == "dns" {
		root = root.Content[1]
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == field {
			m := root.Content[i+1]
			keys := make([]string, 0, len(m.Content)/2)
			for j := 0; j+1 < len(m.Content); j += 2 {
				keys = append(keys, m.Content[j].Value)
			}
			return keys
		}
	}
	return nil
}
func projectHosts(cfg map[string]any, o Options, fail func(string, string)) []Host {
	// Keep sources separate until alias resolution and matching are complete.
	// A custom wildcard is still a custom match and outranks a system exact key.
	custom := map[string][]string{}
	system := map[string][]string{}
	add := func(dst map[string][]string, name string, xs []string, systemSource bool) {
		name = strings.ToLower(name)
		if strings.ContainsAny(name, ":,/\\ \t\r\n") {
			fail("invalid_hosts_name", "hosts")
			return
		}
		if _, err := trie.ValidAndSplitDomain(name); err != nil || systemSource && (strings.ContainsAny(name, "*+") || strings.HasPrefix(name, ".")) {
			fail("invalid_hosts_name", "hosts")
			return
		}
		if _, exists := dst[name]; exists {
			fail("invalid_hosts_duplicate", "hosts")
			return
		}
		if len(xs) == 0 || len(xs) > 16 {
			fail("invalid_hosts_value", "hosts")
			return
		}
		value, err := R.NewHostValue(xs)
		if err != nil || systemSource && value.IsDomain {
			fail("invalid_hosts_value", "hosts")
			return
		}
		if value.IsDomain {
			if strings.ContainsAny(value.Domain, "*+:,/\\ \t\r\n") {
				fail("invalid_hosts_value", "hosts")
				return
			}
			if _, err := trie.ValidAndSplitDomain(value.Domain); err != nil {
				fail("invalid_hosts_value", "hosts")
				return
			}
			xs = []string{strings.ToLower(value.Domain)}
		} else {
			xs = make([]string, 0, len(value.IPs))
			for _, ip := range value.IPs {
				xs = append(xs, ip.String())
			}
		}
		dst[name] = xs
	}
	if enabled, _ := cfg["use-system-hosts"].(bool); enabled {
		if !o.SystemHostsAvailable {
			fail("missing_system_hosts_snapshot", "use-system-hosts")
		} else if len(o.SystemHosts) > 4096 {
			fail("invalid_system_hosts_count", "use-system-hosts")
		} else {
			for host, ips := range o.SystemHosts {
				add(system, host, ips, true)
			}
		}
	}
	enabled := true
	if b, ok := cfg["use-hosts"].(bool); ok {
		enabled = b
	}
	if hosts, ok := cfg["hosts"].(map[string]any); ok && enabled {
		if len(hosts) > 1024 {
			fail("invalid_hosts_count", "hosts")
		} else {
			for host, v := range hosts {
				xs, ok := stringsValue(v)
				if !ok {
					fail("invalid_hosts_value", "hosts")
					continue
				}
				add(custom, host, xs, false)
			}
		}
	}
	names := make([]string, 0, len(custom))
	for name := range custom {
		names = append(names, name)
	}
	sort.Strings(names)
	tree := trie.New[Host]()
	for _, name := range names {
		if err := tree.Insert(name, Host{Name: name, Values: custom[name]}); err != nil {
			fail("invalid_hosts_name", "hosts")
		}
	}
	// This source-priority lookup is used for every alias hop. System entries
	// shadowed by any custom match are not installed into the effective trie.
	lookup := func(name string) (Host, bool) {
		if match := tree.Search(name); match != nil {
			return match.Data(), true
		}
		if xs, ok := system[name]; ok {
			return Host{Name: name, Values: xs}, true
		}
		return Host{}, false
	}
	resolved := map[string][]string{}
	visiting := map[string]bool{}
	var resolve func(Host, int) ([]string, bool)
	resolve = func(entry Host, depth int) ([]string, bool) {
		if xs, ok := resolved[entry.Name]; ok {
			return xs, true
		}
		if visiting[entry.Name] || depth > 64 {
			return nil, false
		}
		visiting[entry.Name] = true
		defer delete(visiting, entry.Name)
		xs := entry.Values
		if len(xs) == 1 {
			if _, err := netip.ParseAddr(xs[0]); err != nil {
				if next, ok := lookup(xs[0]); ok {
					xs, ok = resolve(next, depth+1)
					if !ok {
						return nil, false
					}
				}
			}
		}
		resolved[entry.Name] = xs
		return xs, true
	}
	var out []Host
	for _, name := range names {
		xs, ok := resolve(Host{Name: name, Values: custom[name]}, 0)
		if !ok {
			fail("invalid_hosts_cycle", "hosts")
			continue
		}
		out = append(out, Host{Name: name, Values: xs})
	}
	for name, xs := range system {
		if tree.Search(name) == nil {
			out = append(out, Host{Name: name, Values: xs})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
