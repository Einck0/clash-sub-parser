package dnsruntime

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsplan"
	M "clash-sub-parser/internal/probe/mihomo"
	"github.com/metacubex/mihomo/adapter/outbound"
	R "github.com/metacubex/mihomo/component/resolver"
	C "github.com/metacubex/mihomo/constant"
	D "github.com/miekg/dns"
)

// Exercise the same globals installed inside a worker, restoring them before
// another in-process test can consume them. No test in this file is parallel.
func installDedicatedRoleFixture(t *testing.T) *dnsFixture {
	t.Helper()
	f := startDNS(t, "udp", nil, false)
	oldDefault, oldProxy, oldDirect, oldSystem := R.DefaultResolver, R.ProxyServerHostResolver, R.DirectHostResolver, R.SystemResolver
	oldHosts, oldUseHosts, oldDisableHosts, oldDisableIPv6 := R.DefaultHosts, R.UseSystemHosts, R.DisableSystemHosts, R.DisableIPv6
	p := dnsplan.Compile(domain.DNSSettings{Source: "saved", Enabled: true, Revision: 1, RawYAML: fmt.Sprintf("nameserver: ['https://unselected.invalid/dns-query#NamedClientRoute']\nproxy-server-nameserver: [%q]\ndefault-nameserver: [%q]\n", f.url+"#DIRECT", f.url+"#DIRECT")}, dnsplan.Options{})
	if p.Status.State != "ready" || !p.Dedicated {
		t.Fatalf("dedicated node DNS rejected unrelated main route: %+v", p.Status)
	}
	capacity, err := resourceCapacity(2, p)
	if err != nil {
		t.Fatal(err)
	}
	g, err := installPlan(context.Background(), p, EgressPolicy{AllowedDNS: []netip.AddrPort{f.ap}}, capacity)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		R.ProxyServerHostResolver.ResetConnection()
		g.close()
		R.DefaultResolver, R.ProxyServerHostResolver, R.DirectHostResolver, R.SystemResolver = oldDefault, oldProxy, oldDirect, oldSystem
		R.DefaultHosts, R.UseSystemHosts, R.DisableSystemHosts, R.DisableIPv6 = oldHosts, oldUseHosts, oldDisableHosts, oldDisableIPv6
	})
	return f
}

func TestDedicatedRoleWireGuardNativeTargetResolution(t *testing.T) {
	f := installDedicatedRoleFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// ResolveUDP is the pinned core's actual target-resolution path. Supplying
	// Base avoids constructing a VPN because this operation needs no device.
	wg := &outbound.WireGuard{Base: outbound.NewBase(outbound.BaseOption{Name: "role-fixture", Type: C.WireGuard, UDP: true})}
	lookupCtx, recorder := newLookupRecorder(ctx)
	err := wg.ResolveUDP(lookupCtx, &C.Metadata{Host: "target.remote.invalid", DstPort: 443})
	e := dialEvidence(lookupCtx, recorder, err)
	if err == nil || e.Stage != "target_address" || e.Code != "dns_role_unavailable" || !e.Environment || !hasLookup(e, "target_address", "dns_role_unavailable") {
		t.Fatalf("native WireGuard target lookup escaped role denial: err=%v evidence=%+v", err, e)
	}
	if f.has("target.remote.invalid.", D.TypeA) {
		t.Fatal("target lookup silently used dedicated node DNS")
	}
	// The failed target role must not retire or contaminate node DNS.
	ips, err := R.LookupIPv4WithResolver(ctx, "proxy.node.test", R.ProxyServerHostResolver)
	if err != nil || len(ips) != 1 || ips[0].String() != "127.0.0.1" || !f.has("proxy.node.test.", D.TypeA) {
		t.Fatalf("unrelated node DNS stopped after role denial: %v %v", ips, err)
	}
	ip, err := R.ResolveIP(ctx, "192.0.2.7")
	if err != nil || ip.String() != "192.0.2.7" {
		t.Fatalf("literal target unnecessarily required DNS: %v %v", ip, err)
	}
}

func TestDedicatedRoleWireGuardConfiguredDNSRemainsSeparate(t *testing.T) {
	f := installDedicatedRoleFixture(t)
	// A core-owned deterministic RCODE upstream proves that WireGuard selects
	// its configured DNS, not DefaultResolver. This is not a VPN handshake test.
	wg, err := outbound.NewWireGuard(outbound.WireGuardOption{
		Name: "tunnel-dns-fixture", Ip: "10.254.0.2", PrivateKey: "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=",
		WireGuardPeerOption: outbound.WireGuardPeerOption{Server: "127.0.0.1", Port: 9, PublicKey: "AgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgI="},
		RemoteDnsResolve:    true, Dns: []string{"rcode://refused"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer wg.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	lookupCtx, recorder := newLookupRecorder(ctx)
	err = wg.ResolveUDP(lookupCtx, &C.Metadata{Host: "tunnel-target.invalid", DstPort: 443})
	e := dialEvidence(lookupCtx, recorder, err)
	// The pinned RCODE client returns a REFUSED message with nil transport
	// error; address extraction normalizes its empty answer to ErrIPNotFound.
	if !errors.Is(err, R.ErrIPNotFound) || e.Code == "dns_role_unavailable" || hasLookup(e, "target_address", "dns_role_unavailable") {
		t.Fatalf("configured WireGuard DNS did not select its own upstream: err=%v evidence=%+v", err, e)
	}
	if f.has("tunnel-target.invalid.", D.TypeA) {
		t.Fatal("configured target DNS leaked into dedicated node DNS")
	}
}

func TestDedicatedRoleHysteria2ReachesItsPeer(t *testing.T) {
	f := installDedicatedRoleFixture(t)
	peer, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	proxy, err := M.ParseProxy(domain.Node{LogicalID: "hy2-role", Protocol: domain.ProtocolHysteria2, Server: "hy2.node.test", Port: int(netip.MustParseAddrPort(peer.LocalAddr().String()).Port()), Credentials: domain.InboundProtocolCredential{Password: "fixture-only-password", Transport: map[string]string{"sni": "localhost", "skip-cert-verify": "true"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		conn, dialErr := proxy.DialContext(ctx, &C.Metadata{Host: "target.remote.invalid", DstPort: 80})
		if conn != nil {
			conn.Close()
		}
		done <- dialErr
	}()
	_ = peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	var packet [2048]byte
	_, _, readErr := peer.ReadFrom(packet[:])
	cancel()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("cancelled Hysteria2 fixture did not finish")
	}
	if readErr != nil || !f.has("hy2.node.test.", D.TypeA) || f.has("target.remote.invalid.", D.TypeA) {
		t.Fatalf("unrelated main route blocked native Hysteria2 node lookup/QUIC dispatch: %v", readErr)
	}
	// Receiving the initial QUIC packet proves DNS/peer dispatch only. The
	// controlled blackhole deliberately does not authenticate or proxy HTTP.
}
