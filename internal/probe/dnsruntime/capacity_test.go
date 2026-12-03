package dnsruntime

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"net"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsplan"
	"clash-sub-parser/internal/probe/queue"
	D "github.com/miekg/dns"
)

func TestResourceCapacityUsesSelectedPlanWidth(t *testing.T) {
	p := dnsplan.Compile(domain.DNSSettings{Source: "default"}, dnsplan.Options{})
	for _, c := range []int{2, 50, 65, queue.MaxConcurrency} {
		got, err := resourceCapacity(c, p)
		if err != nil {
			t.Fatal(err)
		}
		if got.Nodes != c || got.Streams != c*42 || got.QueryWidth != 4 || got.Gateway != c*42*3*4 || got.Bootstrap != 0 || got.IdleDoT != 0 {
			t.Fatalf("C%d: %+v", c, got)
		}
	}
	// Three HTTP endpoints are wider than main+fallback (UDP2 + TCP1).
	// Two policy entries are alternatives, not multiplied into each lookup.
	p.Main = []dnsplan.Endpoint{{Scheme: "udp", Host: "1.1.1.1"}}
	p.Node = p.Main
	p.Fallback = []dnsplan.Endpoint{{Scheme: "tcp", Host: "1.1.1.1"}}
	p.Policy = []dnsplan.Policy{{Servers: []dnsplan.Endpoint{{Scheme: "https", Host: "one.invalid"}, {Scheme: "https", Host: "two.invalid"}, {Scheme: "https", Host: "three.invalid"}}}, {Servers: []dnsplan.Endpoint{{Scheme: "tls", Host: "four.invalid"}}}}
	got, err := resourceCapacity(2, p)
	if err != nil {
		t.Fatal(err)
	}
	if got.QueryWidth != 6 || got.Bootstrap != 2*4*4 || got.IdleDoT != 8 || got.Gateway != 2*42*3*6+8 {
		t.Fatalf("weighted policy plan: %+v", got)
	}
	for _, bad := range []int{-1, 0, queue.MaxConcurrency + 1, math.MaxInt} {
		if _, err := resourceCapacity(bad, p); err == nil {
			t.Fatalf("invalid C %d accepted", bad)
		}
	}
	p.Node[0].Scheme = "unbounded"
	if _, err := resourceCapacity(2, p); err == nil {
		t.Fatal("invalid transport accepted")
	}
}

func TestWorkerRejectsMalformedCapacityBeforeInstallation(t *testing.T) {
	for _, c := range []int{-1, 0, queue.MaxConcurrency + 1, math.MaxInt} {
		peer, control := net.Pipe()
		done := make(chan int, 1)
		go func() { defer control.Close(); done <- serveWorker(control) }()
		p := dnsplan.Compile(domain.DNSSettings{Source: "default"}, dnsplan.Options{})
		_ = peer.SetDeadline(time.Now().Add(2 * time.Second))
		if err := writeFrame(peer, message{Op: "init", NodeCapacity: c, Plan: &p}); err != nil {
			t.Fatal(err)
		}
		select {
		case code := <-done:
			if code != 2 {
				t.Fatalf("C%d exit=%d", c, code)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("invalid init hung")
		}
		peer.Close()
	}
}

func TestGatewayCapacityAbove64AndExactReclamation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := dnsplan.Compile(domain.DNSSettings{Source: "default"}, dnsplan.Options{})
	capacity, err := resourceCapacity(2, p)
	if err != nil {
		t.Fatal(err)
	}
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	ap := netip.MustParseAddrPort(pc.LocalAddr().String())
	g := newGateway(EgressPolicy{AllowedDNS: []netip.AddrPort{ap}}, capacity.Gateway)
	defer g.close()
	for i := 0; i < 65; i++ {
		if _, err := g.packet(ctx, ap, false); err != nil {
			t.Fatalf("socket %d: %v", i, err)
		}
	}
	if len(g.slots) != 65 {
		t.Fatalf("owned sockets=%d", len(g.slots))
	}
	g.close()
	g.close()
	if len(g.slots) != 0 || len(g.sockets) != 0 {
		t.Fatal("gateway socket ownership leaked")
	}
	tiny := newGateway(EgressPolicy{AllowedDNS: []netip.AddrPort{ap}}, 2)
	defer tiny.close()
	a, err := tiny.packet(ctx, ap, false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := tiny.packet(ctx, ap, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tiny.packet(ctx, ap, false); err == nil || err.Error() != "dns_socket_limit" {
		t.Fatalf("missing overload guard: %v", err)
	}
	a.Close()
	a.Close()
	c, err := tiny.packet(ctx, ap, false)
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
	c.Close()
	if len(tiny.slots) != 0 {
		t.Fatal("double close changed ownership count")
	}
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if _, err := tiny.packet(cancelled, ap, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled packet admission=%v", err)
	}
}

func TestDoHBridgeCancellationJoinsHTTPWork(t *testing.T) {
	for _, action := range []string{"peer_close", "context_cancel", "gateway_close"} {
		t.Run(action, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			entered, finished := make(chan struct{}), make(chan struct{})
			g := newGateway(EgressPolicy{}, 2)
			defer g.close()
			a := &endpointAdapter{g: g, endpoint: dnsplan.Endpoint{Raw: "https://controlled.invalid/dns-query"}, http: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				close(entered)
				<-r.Context().Done()
				close(finished)
				return nil, r.Context().Err()
			})}}
			c, err := a.bridge(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			q := new(D.Msg)
			q.SetQuestion("fixture.invalid.", D.TypeA)
			wire, err := q.Pack()
			if err != nil {
				t.Fatal(err)
			}
			var head [2]byte
			binary.BigEndian.PutUint16(head[:], uint16(len(wire)))
			_ = c.SetDeadline(time.Now().Add(2 * time.Second))
			if _, err = c.Write(append(head[:], wire...)); err != nil {
				t.Fatal(err)
			}
			select {
			case <-entered:
			case <-time.After(2 * time.Second):
				t.Fatal("HTTP not started")
			}
			switch action {
			case "peer_close":
				c.Close()
			case "context_cancel":
				cancel()
			case "gateway_close":
				g.close()
			}
			select {
			case <-finished:
			case <-time.After(2 * time.Second):
				t.Fatal("cancelled bridge retained HTTP work")
			}
			g.close()
			if len(g.slots) != 0 || len(g.sockets) != 0 {
				t.Fatal("bridge not drained")
			}
		})
	}
}
