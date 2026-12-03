package dnsruntime

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
	"clash-sub-parser/internal/probe/dnsplan"
	"github.com/metacubex/mihomo/adapter/outbound"
	"github.com/metacubex/mihomo/component/ca"
	"github.com/metacubex/mihomo/component/cidr"
	R "github.com/metacubex/mihomo/component/resolver"
	"github.com/metacubex/mihomo/component/trie"
	_ "github.com/metacubex/mihomo/config" // installs the fixed core's nameserver parser
	C "github.com/metacubex/mihomo/constant"
	D "github.com/metacubex/mihomo/dns"
	MD "github.com/miekg/dns"
)

var errEgress = errors.New("dns_egress_denied")
var errDNS = errors.New("dns_exchange_failed")

// gateway owns every management-DNS socket, including bootstrap and bridge
// HTTP connections. Pins are generation-local: DNS rebinding cannot change them.
type gateway struct {
	mu      sync.Mutex
	closed  bool
	sockets map[io.Closer]struct{}
	slots   chan struct{}
	allowed map[netip.AddrPort]bool
	system  map[netip.AddrPort]bool
	bridges sync.WaitGroup
}

func newGateway(o EgressPolicy, capacity int) *gateway {
	g := &gateway{sockets: make(map[io.Closer]struct{}), slots: make(chan struct{}, capacity), allowed: map[netip.AddrPort]bool{}, system: map[netip.AddrPort]bool{}}
	for _, ap := range o.AllowedDNS {
		g.allowed[ap] = true
	}
	for _, ip := range o.SystemDNS {
		g.system[netip.AddrPortFrom(ip.Unmap(), 53)] = true
	}
	return g
}
func (g *gateway) permit(ap netip.AddrPort, system bool) bool {
	ip := ap.Addr().Unmap()
	ap = netip.AddrPortFrom(ip, ap.Port())
	if !ip.IsValid() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return false
	}
	if g.allowed[ap] || system && g.system[ap] {
		return true
	}
	return ip.IsGlobalUnicast() && dnsAddressPolicy.ValidateIP(net.IP(ip.AsSlice())) == nil
}

// Reuse CSP's established special-purpose/SSRF address policy; never invoke its
// hostname resolver here (only the generation's controlled bootstrap may do so).
var dnsAddressPolicy = fetch.DefaultPolicy()

func (g *gateway) reserve() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return errEgress
	}
	select {
	case g.slots <- struct{}{}:
		return nil
	default:
		return errors.New("dns_socket_limit")
	}
}
func (g *gateway) register(c io.Closer) error {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		c.Close()
		return errEgress
	}
	g.sockets[c] = struct{}{}
	if stream, ok := c.(*trackedConn); ok && stream.cancel != nil {
		g.bridges.Add(1)
	}
	g.mu.Unlock()
	return nil
}
func (g *gateway) forget(c io.Closer) { g.mu.Lock(); delete(g.sockets, c); g.mu.Unlock(); <-g.slots }
func (g *gateway) close() {
	g.mu.Lock()
	g.closed = true
	cs := make([]io.Closer, 0, len(g.sockets))
	for c := range g.sockets {
		cs = append(cs, c)
	}
	g.mu.Unlock()
	for _, c := range cs {
		c.Close()
	}
	g.bridges.Wait()
}

type trackedConn struct {
	net.Conn
	g      *gateway
	once   sync.Once
	cancel context.CancelFunc
}

func (c *trackedConn) Close() error {
	if c.cancel != nil {
		c.cancel()
	}
	err := c.Conn.Close()
	if c.cancel == nil {
		c.release()
	}
	return err
}
func (c *trackedConn) release() { c.once.Do(func() { c.g.forget(c) }) }
func (g *gateway) dial(ctx context.Context, ap netip.AddrPort, system bool) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !g.permit(ap, system) {
		return nil, errEgress
	}
	if err := g.reserve(); err != nil {
		return nil, err
	}
	c, err := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", ap.String())
	if err != nil {
		<-g.slots
		return nil, errDNS
	}
	tc := &trackedConn{Conn: c, g: g}
	if err = g.register(tc); err != nil {
		return nil, err
	}
	return tc, nil
}

// WriteTo is checked too: checking only ListenPacket permits arbitrary packets
// after admission. The bound address is immutable for this packet connection.
type pinnedPacket struct {
	net.PacketConn
	g    *gateway
	ap   netip.AddrPort
	once sync.Once
}

func (c *pinnedPacket) WriteTo(p []byte, a net.Addr) (int, error) {
	ap, err := netip.ParseAddrPort(a.String())
	if err != nil || ap != c.ap {
		return 0, errEgress
	}
	return c.PacketConn.WriteTo(p, net.UDPAddrFromAddrPort(c.ap))
}
func (c *pinnedPacket) ReadFrom(p []byte) (int, net.Addr, error) {
	for {
		n, a, err := c.PacketConn.ReadFrom(p)
		if err != nil {
			return n, a, err
		}
		ap, e := netip.ParseAddrPort(a.String())
		if e == nil && ap == c.ap {
			return n, a, nil
		}
	}
}
func (c *pinnedPacket) Close() error {
	err := c.PacketConn.Close()
	c.once.Do(func() { c.g.forget(c) })
	return err
}
func (g *gateway) packet(ctx context.Context, ap netip.AddrPort, system bool) (net.PacketConn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !g.permit(ap, system) {
		return nil, errEgress
	}
	if err := g.reserve(); err != nil {
		return nil, err
	}
	network, address := "udp4", "0.0.0.0:0"
	if ap.Addr().Is6() {
		network, address = "udp6", "[::]:0"
	}
	c, err := (&net.ListenConfig{}).ListenPacket(ctx, network, address)
	if err != nil {
		<-g.slots
		return nil, errDNS
	}
	pc := &pinnedPacket{PacketConn: c, g: g, ap: ap}
	if err = g.register(pc); err != nil {
		return nil, err
	}
	return pc, nil
}

type endpointAdapter struct {
	*outbound.Base
	g        *gateway
	endpoint dnsplan.Endpoint
	pins     []netip.AddrPort
	http     *http.Client
}

func (a *endpointAdapter) match(m *C.Metadata) bool {
	if m.DstPort != a.endpoint.Port {
		return false
	}
	if m.Host == a.endpoint.Host {
		return true
	}
	for _, ap := range a.pins {
		if m.DstIP.Unmap() == ap.Addr() {
			return true
		}
	}
	return false
}
func (a *endpointAdapter) DialContext(ctx context.Context, m *C.Metadata) (C.Conn, error) {
	if !a.match(m) {
		return nil, errEgress
	}
	if a.http != nil {
		c, err := a.bridge(ctx)
		if err != nil {
			return nil, err
		}
		return outbound.NewConn(c, a), nil
	}
	c, err := a.g.dial(ctx, a.pins[0], a.endpoint.System)
	if err != nil {
		return nil, err
	}
	return outbound.NewConn(c, a), nil
}
func (a *endpointAdapter) ListenPacketContext(ctx context.Context, m *C.Metadata) (C.PacketConn, error) {
	if !a.match(m) || a.http != nil {
		return nil, errEgress
	}
	c, err := a.g.packet(ctx, a.pins[0], a.endpoint.System)
	if err != nil {
		return nil, err
	}
	return outbound.NewPacketConn(c, a), nil
}
func (a *endpointAdapter) ResolveUDP(_ context.Context, m *C.Metadata) error {
	if !a.match(m) {
		return errEgress
	}
	m.Host = ""
	m.DstIP = a.pins[0].Addr()
	return nil
}

// bridge presents a DNS-over-TCP connection to the fixed core. Unlike its native
// DoH io.ReadAll, it bounds HTTP headers, body (before Unpack), redirects,
// compression, concurrency, deadlines and the response/question relation. No
// listener or general forwarding proxy is exposed. Core caching, DNS selection
// and ResolveECH still use the exact pinned Mihomo version.
func (a *endpointAdapter) bridge(parent context.Context) (net.Conn, error) {
	if err := parent.Err(); err != nil {
		return nil, err
	}
	if err := a.g.reserve(); err != nil {
		return nil, err
	}
	// Core singleflight may own this context independently of a stream; the
	// bridge peer and gateway shutdown must still cancel the actual HTTP work.
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	left, right := net.Pipe()
	tc := &trackedConn{Conn: left, g: a.g, cancel: cancel}
	if err := a.g.register(tc); err != nil {
		right.Close()
		tc.release()
		return nil, err
	}
	go func() {
		defer a.g.bridges.Done()
		defer tc.release() // retain reservation through the cancelled HTTP tail
		stop := context.AfterFunc(ctx, func() { tc.Close() })
		defer stop()
		defer right.Close()
		defer tc.Close()
		_ = right.SetDeadline(time.Now().Add(10 * time.Second))
		var head [2]byte
		if _, err := io.ReadFull(right, head[:]); err != nil {
			return
		}
		n := int(binary.BigEndian.Uint16(head[:]))
		if n < 12 {
			return
		}
		wire := make([]byte, n)
		if _, err := io.ReadFull(right, wire); err != nil {
			return
		}
		answer, err := a.exchangeDoH(ctx, wire)
		if err != nil {
			return
		}
		binary.BigEndian.PutUint16(head[:], uint16(len(answer)))
		if _, err = right.Write(head[:]); err == nil {
			_, _ = right.Write(answer)
		}
	}()
	return tc, nil
}
func (a *endpointAdapter) exchangeDoH(ctx context.Context, wire []byte) ([]byte, error) {
	var query MD.Msg
	if query.Unpack(wire) != nil || len(query.Question) != 1 {
		return nil, errDNS
	}
	u, err := url.Parse(a.endpoint.Raw)
	if err != nil {
		return nil, errDNS
	}
	q := u.Query()
	q.Set("dns", base64.RawURLEncoding.EncodeToString(wire))
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errDNS
	}
	req.Header.Set("Accept", "application/dns-message")
	req.Header.Set("User-Agent", "")
	resp, err := a.http.Do(req)
	if err != nil {
		return nil, errDNS
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.ContentLength > 65535 {
		return nil, errDNS
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
	if err != nil || len(body) > 65535 {
		return nil, errDNS
	}
	var msg MD.Msg
	if msg.Unpack(body) != nil || !msg.Response || msg.Id != query.Id || len(msg.Question) != 1 {
		return nil, errDNS
	}
	got, want := msg.Question[0], query.Question[0]
	if !strings.EqualFold(got.Name, want.Name) || got.Qtype != want.Qtype || got.Qclass != want.Qclass {
		return nil, errDNS
	}
	return body, nil
}

func (g *gateway) nameservers(ctx context.Context, es []dnsplan.Endpoint, bootstrap R.Resolver) ([]D.NameServer, error) {
	var out []D.NameServer
	for _, e := range es {
		parsed, err := D.ParseNameServer([]string{e.Raw})
		if err != nil || len(parsed) != 1 {
			return nil, errors.New("invalid_core_nameserver")
		}
		ns := parsed[0]
		ips := []netip.Addr{}
		if ip, err := netip.ParseAddr(e.Host); err == nil {
			ips = append(ips, ip.Unmap())
		} else {
			if bootstrap == nil {
				return nil, errors.New("invalid_bootstrap_hostname")
			}
			ips, err = bootstrap.LookupIP(ctx, e.Host)
			if err != nil || len(ips) == 0 || len(ips) > 16 {
				code := "bootstrap_lookup_failed"
				if err != nil {
					code = lookupCode(ctx, "bootstrap", err)
				}
				return nil, &StageError{Stage: "bootstrap", Code: code, Observed: []domain.ProbeDNSLookup{{Stage: "bootstrap", Method: "lookup_ip", Code: code, Count: 1}}}
			}
		}
		a := &endpointAdapter{Base: outbound.NewBase(outbound.BaseOption{Name: "probe-dns-gateway", Type: C.Direct, UDP: true}), g: g, endpoint: e}
		for _, ip := range ips {
			ap := netip.AddrPortFrom(ip.Unmap(), e.Port)
			if !g.permit(ap, e.System) {
				return nil, errEgress
			}
			a.pins = append(a.pins, ap)
		}
		if e.Scheme == "http" || e.Scheme == "https" {
			transport := &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				return g.dial(ctx, a.pins[0], e.System)
			}, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: ca.GetCertPool()}, MaxResponseHeaderBytes: 8192, DisableCompression: true, DisableKeepAlives: true, ResponseHeaderTimeout: 5 * time.Second, TLSHandshakeTimeout: 5 * time.Second, ForceAttemptHTTP2: true}
			a.http = &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errEgress }}
			ns.Net = "tcp"
			ns.Addr = net.JoinHostPort(e.Host, strconv.Itoa(int(e.Port)))
		} else if e.Scheme == "udp" { // UDP core resolves the metadata before adapter dispatch.
			// Pin its resolver input too; otherwise it could re-query a hostname later.
			ns.Addr = a.pins[0].String()
		}
		ns.ProxyAdapter = a
		ns.ProxyName = ""
		out = append(out, ns)
	}
	return out, nil
}
func installPlan(ctx context.Context, p dnsplan.Plan, o EgressPolicy, capacity ResourceCapacity) (*gateway, error) {
	if p.Version != dnsplan.Version || p.Status.State != "ready" {
		return nil, errors.New("dns_plan_not_ready")
	}
	hosts := trie.New[R.HostValue]()
	for _, entry := range p.Hosts {
		value, err := R.NewHostValue(entry.Values)
		if err != nil {
			return nil, errors.New("invalid_dns_hosts")
		}
		if err = hosts.Insert(entry.Name, value); err != nil {
			return nil, errors.New("invalid_dns_hosts")
		}
	}
	hosts.Optimize()
	R.DefaultHosts = R.NewHosts(hosts)
	// System hosts are a frozen fallback, already filtered against every custom
	// trie match by the plan compiler. DefaultHosts and resolver wrappers consume
	// the same effective mapping; neither may re-merge the unfiltered sources.
	// Never read live worker filesystem hosts for a running generation.
	R.UseSystemHosts = false
	R.DisableSystemHosts = true
	g := newGateway(o, capacity.Gateway)
	ok := false
	defer func() {
		if !ok {
			g.close()
		}
	}()
	for _, cert := range o.Certificates {
		if len(cert) > 65536 || ca.AddCertificate(cert) != nil {
			return nil, errors.New("invalid_dns_ca")
		}
	}
	defaults, err := g.nameservers(ctx, p.Bootstrap, nil)
	if err != nil {
		return nil, err
	}
	boot := D.NewResolver(D.Config{Main: defaults, Default: defaults, IPv6: p.IPv6, CacheMaxSize: p.CacheSize})
	defer boot.ResetConnection()
	bootstrap := &hostsResolver{Resolver: boot.Resolver, hosts: hosts}
	main, err := g.nameservers(ctx, p.Main, bootstrap)
	if err != nil {
		return nil, err
	}
	var node []D.NameServer
	if p.Dedicated {
		node, err = g.nameservers(ctx, p.Node, bootstrap)
		if err != nil {
			return nil, err
		}
	}
	fallback, err := g.nameservers(ctx, p.Fallback, bootstrap)
	if err != nil {
		return nil, err
	}
	direct, err := g.nameservers(ctx, p.Direct, bootstrap)
	if err != nil {
		return nil, err
	}
	policies := func(entries []dnsplan.Policy) ([]D.Policy, error) {
		var result []D.Policy
		for _, entry := range entries {
			if _, err := trie.ValidAndSplitDomain(entry.Domain); err != nil {
				return nil, errors.New("invalid_dns_policy")
			}
			servers, err := g.nameservers(ctx, entry.Servers, bootstrap)
			if err != nil {
				return nil, err
			}
			result = append(result, D.Policy{Domain: entry.Domain, NameServers: servers})
		}
		return result, nil
	}
	mainPolicy, err := policies(p.Policy)
	if err != nil {
		return nil, err
	}
	nodePolicy, err := policies(p.NodePolicy)
	if err != nil {
		return nil, err
	}
	config := D.Config{Main: main, Default: defaults, ProxyServer: node, Policy: mainPolicy, ProxyServerPolicy: nodePolicy, Fallback: fallback, FallbackLazyQuery: p.FallbackLazy, DirectServer: direct, DirectFollowPolicy: p.DirectFollowPolicy, IPv6: p.IPv6, CacheAlgorithm: p.CacheAlgorithm, CacheMaxSize: p.CacheSize}
	if len(p.FallbackCIDRs) > 0 {
		set := cidr.NewIpCidrSet()
		for _, prefix := range p.FallbackCIDRs {
			if err := set.AddIpCidrForString(prefix); err != nil {
				return nil, errors.New("invalid_dns_filter")
			}
		}
		if err := set.Merge(); err != nil {
			return nil, errors.New("invalid_dns_filter")
		}
		config.FallbackIPFilter = append(config.FallbackIPFilter, set)
	}
	if len(p.FallbackDomains) > 0 {
		var builder trie.DomainSetBuilder
		for _, pattern := range p.FallbackDomains {
			if err := builder.Insert(pattern); err != nil {
				return nil, errors.New("invalid_dns_filter")
			}
		}
		config.FallbackDomainFilter = append(config.FallbackDomainFilter, builder.Build())
	}
	rs := D.NewResolver(config)
	R.DefaultResolver = &hostsResolver{Resolver: rs.Resolver, hosts: hosts}
	R.ProxyServerHostResolver = R.DefaultResolver
	if p.Dedicated {
		// Some L3 targets (WireGuard without tunnel DNS) consume DefaultResolver,
		// unlike normal proxy metadata. Never substitute dedicated node DNS for
		// this unselected role. A role request fails only that item's operation.
		R.DefaultResolver = unavailableResolver{}
		R.ProxyServerHostResolver = &hostsResolver{Resolver: rs.ProxyResolver, hosts: hosts}
	}
	R.ProxyServerHostResolver = &resolverObserver{Resolver: R.ProxyServerHostResolver}
	R.DirectHostResolver = R.DefaultResolver
	if rs.DirectResolver != nil {
		R.DirectHostResolver = &hostsResolver{Resolver: rs.DirectResolver, hosts: hosts}
	}
	R.DisableIPv6 = !p.IPv6
	// A missed resolver role must not escape to the host system resolver.
	R.SystemResolver = R.DefaultResolver
	ok = true
	return g, nil
}
