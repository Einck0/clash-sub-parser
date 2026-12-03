package dnsruntime

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"clash-sub-parser/internal/probe/dnsplan"
	R "github.com/metacubex/mihomo/component/resolver"
	D "github.com/miekg/dns"
)

func TestGatewayPinsPacketsAndDrains(t *testing.T) {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	ap := netip.MustParseAddrPort(pc.LocalAddr().String())
	g := newGateway(EgressPolicy{AllowedDNS: []netip.AddrPort{ap}}, 4)
	defer g.close()
	conn, err := g.packet(context.Background(), ap, false)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err = conn.WriteTo([]byte("bound"), net.UDPAddrFromAddrPort(ap)); err != nil {
		t.Fatal(err)
	}
	_ = pc.SetReadDeadline(time.Now().Add(time.Second))
	var b [32]byte
	if n, _, err := pc.ReadFrom(b[:]); err != nil || string(b[:n]) != "bound" {
		t.Fatalf("packet %q %v", b[:n], err)
	}
	if _, err = conn.WriteTo([]byte("escape"), net.UDPAddrFromAddrPort(netip.MustParseAddrPort("127.0.0.1:1"))); err == nil {
		t.Fatal("WriteTo escaped pinned peer")
	}
	g.close()
	if _, err = g.packet(context.Background(), ap, false); err == nil {
		t.Fatal("draining gateway admitted socket")
	}
}
func TestGatewayExactSystemException(t *testing.T) {
	g := newGateway(EgressPolicy{SystemDNS: []netip.Addr{netip.MustParseAddr("127.0.0.53")}}, 4)
	defer g.close()
	for _, tc := range []struct {
		ap           string
		system, want bool
	}{{"127.0.0.53:53", true, true}, {"127.0.0.53:53", false, false}, {"127.0.0.53:54", true, false}, {"127.0.0.54:53", true, false}, {"169.254.169.254:53", true, false}, {"10.0.0.1:443", false, false}, {"[::ffff:127.0.0.1]:53", false, false}, {"1.1.1.1:53", false, true}} {
		if got := g.permit(netip.MustParseAddrPort(tc.ap), tc.system); got != tc.want {
			t.Fatalf("%s system=%v permitted=%v", tc.ap, tc.system, got)
		}
	}
}
func TestGatewayPreflightRejectsRebindingAnswers(t *testing.T) {
	g := newGateway(EgressPolicy{}, 4)
	defer g.close()
	// Returned private IPs cannot become resolver endpoints, even when mixed
	// with valid public addresses.
	resolver := &fixedResolver{ips: []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("127.0.0.1")}}
	_, err := g.nameservers(context.Background(), []dnsplan.Endpoint{{Raw: "https://dns.invalid/dns-query", Scheme: "https", Host: "dns.invalid", Port: 443}}, resolver)
	if err == nil {
		t.Fatal("private answer admitted")
	}
}

// Embedding the core interface makes a narrowly scoped resolution fixture; no
// worker/transport path in the integration suite is replaced with this fixture.
type fixedResolver struct {
	R.Resolver
	ips []netip.Addr
}

func (r *fixedResolver) LookupIP(context.Context, string) ([]netip.Addr, error) { return r.ips, nil }

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type endlessBody struct {
	read   int
	closed bool
}

func (b *endlessBody) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	b.read += len(p)
	return len(p), nil
}
func (b *endlessBody) Close() error { b.closed = true; return nil }
func TestDoHDecodeInputHardLimit(t *testing.T) {
	body := &endlessBody{}
	a := &endpointAdapter{endpoint: dnsplan.Endpoint{Raw: "https://dns.invalid/dns-query"}, http: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, ContentLength: -1, Body: body, Header: make(http.Header)}, nil
	})}}
	q := new(D.Msg)
	q.SetQuestion("node.invalid.", D.TypeA)
	wire, err := q.Pack()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.exchangeDoH(context.Background(), wire); err == nil {
		t.Fatal("unbounded response accepted")
	}
	if body.read != 65536 || !body.closed {
		t.Fatalf("body reads=%d closed=%v", body.read, body.closed)
	}
}
func TestIPCRejectsOversizedFrameBeforeReadingBody(t *testing.T) {
	var h [4]byte
	binary.BigEndian.PutUint32(h[:], maxFrame+1)
	err := readFrame(bytes.NewReader(h[:]), &message{})
	if err == nil || err == io.EOF || err == io.ErrUnexpectedEOF {
		t.Fatalf("frame limit missing: %v", err)
	}
}
