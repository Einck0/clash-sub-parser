// Package dnsplan compiles saved management DNS into an immutable probe plan.
// Compilation is pure: it never resolves names, reads host configuration or runs
// Mihomo's full configuration executor.
package dnsplan

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"clash-sub-parser/internal/domain"
)

const Version = 1

// Status is safe to expose to API/UI consumers. It deliberately contains no
// resolver URLs, node names, credentials or raw upstream errors.
type Status struct {
	State            string       `json:"state"`
	Source           string       `json:"source"`
	Revision         int64        `json:"revision"`
	Fingerprint      string       `json:"fingerprint,omitempty"`
	NodeSource       string       `json:"node_source"`
	BootstrapSource  string       `json:"bootstrap_source"`
	Diagnostics      []Diagnostic `json:"diagnostics,omitempty"`
	ActiveFields     []string     `json:"active_fields"`
	ExportOnlyFields []string     `json:"export_only_fields"`
}
type Diagnostic struct {
	Code  string `json:"code"`
	Field string `json:"field"`
}
type Endpoint struct {
	Raw    string `json:"raw"`
	Scheme string `json:"scheme"`
	Host   string `json:"host"`
	Port   uint16 `json:"port"`
	System bool   `json:"system,omitempty"`
}

// Plan is IPC-private, not an API response. Treat its endpoint URLs as secrets.
type Plan struct {
	Version            int        `json:"version"`
	Status             Status     `json:"status"`
	Main               []Endpoint `json:"main"`
	Node               []Endpoint `json:"node"`
	Bootstrap          []Endpoint `json:"bootstrap"`
	IPv6               bool       `json:"ipv6"`
	CacheSize          int        `json:"cache_size"`
	CacheAlgorithm     string     `json:"cache_algorithm"`
	Dedicated          bool       `json:"dedicated"`
	Policy             []Policy   `json:"policy,omitempty"`
	NodePolicy         []Policy   `json:"node_policy,omitempty"`
	Fallback           []Endpoint `json:"fallback,omitempty"`
	FallbackCIDRs      []string   `json:"fallback_cidrs,omitempty"`
	FallbackDomains    []string   `json:"fallback_domains,omitempty"`
	FallbackLazy       bool       `json:"fallback_lazy"`
	Direct             []Endpoint `json:"direct,omitempty"`
	DirectFollowPolicy bool       `json:"direct_follow_policy"`
	Hosts              []Host     `json:"hosts,omitempty"`
}

type Policy struct {
	Domain  string     `json:"domain"`
	Servers []Endpoint `json:"servers"`
}
type Host struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
}

// With a dedicated proxy-server resolver, these settings are not selected for
// proxy address or ECH lookups. Keep saved/exported DNS unchanged. The worker
// explicitly denies an operation requesting these unselected resolver roles
// (notably WireGuard targets without tunnel DNS), rather than aliasing them.
var mainResolverFields = map[string]bool{
	"nameserver": true, "nameserver-policy": true, "fallback": true,
	"fallback-filter": true, "fallback-lazy-query": true, "respect-rules": true,
	"direct-nameserver": true, "direct-nameserver-follow-policy": true,
}

// Options comes from trusted deployment configuration, not DNS YAML. SystemDNS
// is an already captured host snapshot; only its exact IP:53 endpoints get the
// system exception at the gateway. No hidden OS lookup is performed by Compile.
type Options struct {
	DisablePublicFallback bool
	SystemDNS             []netip.Addr
	SystemHosts           map[string][]string
	SystemHostsAvailable  bool
}

func Compile(s domain.DNSSettings, o Options) Plan {
	p := Plan{Version: Version, CacheSize: 4096, Status: Status{State: "ready", Source: s.Source, Revision: s.Revision, ActiveFields: []string{}, ExportOnlyFields: []string{}}}
	fail := func(code, field string) {
		if p.Status.State != "invalid" {
			p.Status.State = "invalid"
			if strings.HasPrefix(code, "unsupported_") {
				p.Status.State = "unsupported"
			}
		}
		diagnostic := Diagnostic{code, diagnosticField(field)}
		for _, existing := range p.Status.Diagnostics {
			if existing == diagnostic {
				return
			}
		}
		p.Status.Diagnostics = append(p.Status.Diagnostics, diagnostic)
	}
	auto := []Endpoint{{Raw: "223.5.5.5", Scheme: "udp", Host: "223.5.5.5", Port: 53}, {Raw: "1.1.1.1", Scheme: "udp", Host: "1.1.1.1", Port: 53}}
	if o.DisablePublicFallback {
		auto = nil
		for _, ip := range o.SystemDNS {
			if ip.IsValid() && !ip.IsUnspecified() && !ip.IsMulticast() {
				auto = append(auto, Endpoint{Raw: net.JoinHostPort(ip.String(), "53"), Scheme: "udp", Host: ip.String(), Port: 53, System: true})
			}
		}
	}
	var cfg map[string]any
	if s.Source != "saved" && s.Source != "default" {
		p.Status.Source = "unknown"
		fail("invalid_source", "source")
		return p
	}
	if s.Source == "saved" && s.Enabled {
		var err error
		cfg, err = domain.ParseDNSSettings(true, s.RawYAML)
		if err != nil {
			fail("invalid_dns_yaml", "raw_yaml")
			return p
		}
	} else {
		cfg = map[string]any{}
	}
	// Never silently ignore execution-affecting fields. Additional projections are
	// added with their own fixtures; client-only export settings stay untouched.
	supported := map[string]bool{"enable": true, "nameserver": true, "proxy-server-nameserver": true, "default-nameserver": true, "ipv6": true, "cache-algorithm": true, "cache-max-size": true, "proxy-server-nameserver-policy": true, "nameserver-policy": true, "fallback": true, "fallback-filter": true, "fallback-lazy-query": true, "direct-nameserver": true, "direct-nameserver-follow-policy": true, "hosts": true, "use-hosts": true, "use-system-hosts": true, "prefer-h3": true, "respect-rules": true}
	clientOnly := map[string]bool{"listen": true, "enhanced-mode": true, "fake-ip-range": true, "fake-ip-range6": true, "fake-ip-filter": true, "fake-ip-filter-mode": true, "store-fake-ip": true}
	dedicatedServers, _ := cfg["proxy-server-nameserver"].([]any)
	p.Dedicated = len(dedicatedServers) > 0
	keys := make([]string, 0, len(cfg))
	for k := range cfg {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if clientOnly[k] || p.Dedicated && mainResolverFields[k] {
			p.Status.ExportOnlyFields = append(p.Status.ExportOnlyFields, k)
		} else if supported[k] {
			p.Status.ActiveFields = append(p.Status.ActiveFields, k)
		}
		if !supported[k] && !clientOnly[k] {
			fail("unsupported_option", k)
		}
	}
	if v, _ := cfg["prefer-h3"].(bool); v {
		fail("unsupported_h3_preference", "prefer-h3")
	}
	if v, _ := cfg["respect-rules"].(bool); v && !p.Dedicated {
		fail("unsupported_rule_routing", "respect-rules")
	}
	parseList := func(field string) []Endpoint {
		var out []Endpoint
		xs, _ := cfg[field].([]any)
		if len(xs) > 32 {
			fail("invalid_server_count", field)
			return nil
		}
		for _, v := range xs {
			raw, ok := v.(string)
			if !ok {
				fail("invalid_endpoint", field)
				continue
			}
			es, code := parseEndpoint(raw, o)
			if code != "" {
				fail(code, field)
			} else {
				out = append(out, es...)
			}
		}
		return out
	}
	p.Node = parseList("proxy-server-nameserver")
	if !p.Dedicated {
		p.Main = parseList("nameserver")
		p.Fallback = parseList("fallback")
		p.Direct = parseList("direct-nameserver")
		p.DirectFollowPolicy, _ = cfg["direct-nameserver-follow-policy"].(bool)
	}
	p.Bootstrap = parseList("default-nameserver")
	p.Status.NodeSource = "proxy-server-nameserver"
	if len(p.Node) == 0 {
		p.Node = p.Main
		p.Status.NodeSource = "nameserver"
	}
	if len(p.Node) == 0 {
		p.Node = auto
		p.Status.NodeSource = "auto"
	}
	if len(p.Main) == 0 && !p.Dedicated {
		p.Main = auto
	}
	p.Status.BootstrapSource = "default-nameserver"
	if len(p.Bootstrap) == 0 {
		p.Bootstrap = auto
		p.Status.BootstrapSource = "auto"
	}
	for _, e := range p.Bootstrap {
		if _, err := netip.ParseAddr(e.Host); err != nil {
			fail("invalid_bootstrap_hostname", "default-nameserver")
		}
	}
	if len(p.Node) == 0 || len(p.Bootstrap) == 0 {
		fail("missing_system_dns", "auto")
	}
	p.IPv6, _ = cfg["ipv6"].(bool)
	if v, ok := cfg["cache-algorithm"].(string); ok {
		if v != "lru" && v != "arc" {
			fail("unsupported_cache_algorithm", "cache-algorithm")
		} else {
			p.CacheAlgorithm = v
		}
	}
	if v, exists := cfg["cache-max-size"]; exists {
		n, ok := v.(int)
		if !ok || n < 1 || n > 65536 {
			fail("invalid_cache_size", "cache-max-size")
		} else {
			p.CacheSize = n
		}
	}
	if len(cfg) > 0 {
		project(&p, cfg, s.RawYAML, o, fail)
	}
	// Stable diagnostics keep a semantically identical plan fingerprint stable
	// even when nested YAML maps were iterated during projection.
	sort.Slice(p.Status.Diagnostics, func(i, j int) bool {
		a, b := p.Status.Diagnostics[i], p.Status.Diagnostics[j]
		if a.Field != b.Field {
			return a.Field < b.Field
		}
		return a.Code < b.Code
	})
	// The digest includes deployment policy and source/revision, but never exposes
	// original endpoint material. It identifies a plan, not a successful lookup.
	material, _ := json.Marshal(struct {
		Plan    Plan
		Options Options
	}{p, o})
	sum := sha256.Sum256(material)
	p.Status.Fingerprint = hex.EncodeToString(sum[:])
	return p
}

// diagnosticField is the sole public field-name boundary. Unknown YAML keys
// may contain URLs, credentials or arbitrary pasted text; never echo them.
func diagnosticField(field string) string {
	switch field {
	case "source", "raw_yaml", "auto", "nameserver", "proxy-server-nameserver", "default-nameserver", "cache-algorithm", "cache-max-size", "fallback-lazy-query", "proxy-server-nameserver-policy", "nameserver-policy", "fallback", "fallback-filter", "direct-nameserver", "direct-nameserver-follow-policy", "hosts", "use-hosts", "use-system-hosts", "prefer-h3", "respect-rules":
		return field
	default:
		return "raw_yaml"
	}
}

func parseEndpoint(raw string, o Options) ([]Endpoint, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, "invalid_endpoint"
	}
	if raw == "system" || raw == "system://" {
		var es []Endpoint
		for _, ip := range o.SystemDNS {
			if ip.IsValid() && !ip.IsUnspecified() && !ip.IsMulticast() {
				es = append(es, Endpoint{Raw: net.JoinHostPort(ip.String(), "53"), Scheme: "udp", Host: ip.String(), Port: 53, System: true})
			}
		}
		if len(es) == 0 {
			return nil, "missing_system_dns"
		}
		return es, ""
	}
	normalized := raw
	if !strings.Contains(normalized, "://") {
		if ip, err := netip.ParseAddr(normalized); err == nil {
			normalized = net.JoinHostPort(ip.String(), "53")
		}
		normalized = "udp://" + normalized
	}
	u, err := url.Parse(normalized)
	if err != nil || u.Hostname() == "" || u.RawQuery != "" || u.User != nil {
		return nil, "invalid_endpoint"
	}
	port := uint64(53)
	switch u.Scheme {
	case "udp", "tcp":
	case "tls":
		port = 853
	case "https":
		port = 443
	case "http":
		port = 80
	default:
		return nil, "unsupported_transport"
	}
	// Mihomo fragments contain independent route tokens and key=value options.
	// Options such as ECS are DNS semantics, not names of proxy groups.
	var params []string
	for _, token := range strings.Split(u.Fragment, "&") {
		if token == "" || token == "DIRECT" {
			continue
		}
		key, value, option := strings.Cut(token, "=")
		if !option {
			return nil, "unsupported_endpoint_suffix"
		}
		switch key {
		case "ecs":
			if _, err := netip.ParsePrefix(value); err != nil {
				if _, err := netip.ParseAddr(value); err != nil {
					return nil, "invalid_endpoint_parameter"
				}
			}
		case "ecs-override":
			if value != "true" && value != "false" {
				return nil, "invalid_endpoint_parameter"
			}
		case "h3":
			if value == "true" {
				return nil, "unsupported_endpoint_suffix"
			}
			if u.Scheme != "https" || value != "false" {
				return nil, "invalid_endpoint_parameter"
			}
		case "skip-cert-verify":
			if value != "false" {
				return nil, "unsupported_unsafe_tls"
			}
		default:
			return nil, "unsupported_endpoint_parameter"
		}
		params = append(params, token)
	}
	// No named proxy can bypass the standalone gateway's pinned egress policy.
	u.Fragment = strings.Join(params, "&")
	raw = u.String()
	if u.Scheme != "http" && u.Scheme != "https" && u.Path != "" {
		return nil, "invalid_endpoint"
	}
	if u.Port() != "" {
		port, err = strconv.ParseUint(u.Port(), 10, 16)
		if err != nil || port == 0 {
			return nil, "invalid_endpoint"
		}
	}
	if strings.Contains(u.Hostname(), "%") {
		return nil, "unsupported_address_zone"
	}
	return []Endpoint{{Raw: raw, Scheme: u.Scheme, Host: u.Hostname(), Port: uint16(port)}}, ""
}
