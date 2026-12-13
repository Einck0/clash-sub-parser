package dnsruntime

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"sync"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsplan"
	M "clash-sub-parser/internal/probe/mihomo"
	C "github.com/metacubex/mihomo/constant"
	D "github.com/miekg/dns"
)

// Capture only the connection used by getThrough; never session-global state.
type evidenceOutbound struct {
	M.ProxyOutbound
	evidence chan *domain.ProbeDNSQueryEvidence
}

func (p *evidenceOutbound) DialContext(ctx context.Context, m *C.Metadata) (C.Conn, error) {
	c, err := p.ProxyOutbound.DialContext(ctx, m)
	if err == nil {
		if source, ok := c.(interface {
			DNSQueryEvidence() *domain.ProbeDNSQueryEvidence
		}); ok {
			select {
			case p.evidence <- source.DNSQueryEvidence():
			default:
			}
		}
	}
	return c, err
}

func controlledDNSEmptyOrTimeout(t *testing.T, timeout bool) *dnsFixture {
	t.Helper()
	f := &dnsFixture{}
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &D.Server{PacketConn: pc, Handler: D.HandlerFunc(func(w D.ResponseWriter, q *D.Msg) {
		for _, question := range q.Question {
			f.record(question)
		}
		if timeout {
			return
		} // owns a UDP socket; no external DNS or ICMP refusal
		r := new(D.Msg)
		r.SetReply(q)
		_ = w.WriteMsg(r)
	})}
	go server.ActivateAndServe()
	t.Cleanup(func() { _ = server.Shutdown() })
	f.ap = netip.MustParseAddrPort(pc.LocalAddr().String())
	f.url = f.ap.String()
	return f
}

func TestWorkerQueryEvidenceNoAddressTimeoutAndRemoteTarget(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(fmt.Sprintf("timeout=%v", timeout), func(t *testing.T) {
			f := controlledDNSEmptyOrTimeout(t, timeout)
			g := launch(t, f, 1)
			lease, err := g.Acquire()
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Close()
			node, _ := httpNode(t)
			s, err := lease.OpenSession(context.Background(), node)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			conn, err := s.DialContext(ctx, &C.Metadata{Host: "target.remote.invalid", DstPort: 80})
			if conn != nil {
				conn.Close()
				t.Fatal("empty DNS admitted a transport")
			}
			e := EvidenceFromError(err)
			if e == nil || e.Stage != "node_address" {
				t.Fatalf("missing typed stage: %v", err)
			}
			want := "node_dns_no_address"
			if timeout {
				want = "dns_lookup_timeout"
			}
			if e.Code != want || e.Environment != timeout || !hasLookup(e, "node_address", want) {
				t.Fatalf("wrong outer return: %+v", e)
			}
			if !f.has("proxy.node.test.", D.TypeA) || f.has("target.remote.invalid.", D.TypeA) {
				t.Fatal("query roles escaped")
			}
		})
	}
}

func TestWorkerQueryEvidenceECHMissingAndInvalidMaterial(t *testing.T) {
	for _, tc := range []struct {
		name     string
		material []byte
		want     string
	}{
		{"no-https65", nil, "ech_lookup_failed"},
		{"invalid-material", []byte{0, 1, 2, 3}, "ech_material_returned"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := startDNS(t, "udp", tc.material, false)
			g := launch(t, f, 1)
			lease, err := g.Acquire()
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Close()
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			closed := make(chan struct{})
			go func() {
				defer close(closed)
				c, e := ln.Accept()
				if e != nil {
					return
				}
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(8 * time.Second))
				_, _ = io.Copy(io.Discard, c)
			}()
			defer func() { ln.Close(); <-closed }()
			node := domain.Node{Protocol: domain.ProtocolVLESS, Server: "proxy.node.test", Port: int(netip.MustParseAddrPort(ln.Addr().String()).Port()), Credentials: domain.InboundProtocolCredential{UUID: "11111111-1111-4111-8111-111111111111", Transport: map[string]string{"tls": "true", "sni": "secret.node.test", "ech-opts": `{"enable":true}`}}}
			s, err := lease.OpenSession(context.Background(), node)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			c, err := s.DialContext(ctx, &C.Metadata{Host: "target.remote.invalid", DstPort: 80})
			if c != nil {
				c.Close()
				t.Fatal("invalid ECH connected")
			}
			e := EvidenceFromError(err)
			if e == nil || e.Stage != "outbound_unknown" || e.Code != "outbound_dial_failed" || e.Environment || !hasLookup(e, "ech", tc.want) {
				t.Fatalf("VLESS lost chain must remain unknown with observed fact: %+v (%v)", e, err)
			}
			if !f.has("secret.node.test.", D.TypeHTTPS) || f.has("target.remote.invalid.", D.TypeA) {
				t.Fatal("ECH identity/remote target changed")
			}
		})
	}
}

func TestWorkerQueryEvidenceIPStreamOwnership(t *testing.T) {
	f := startDNS(t, "udp", nil, false)
	g := launch(t, f, 1)
	lease, err := g.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	node, seen := httpNode(t)
	node.Server = "127.0.0.1"
	s, err := lease.OpenSession(context.Background(), node)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	c, err := s.DialContext(ctx, &C.Metadata{Host: "target.remote.invalid", DstPort: 80})
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	e := c.(interface {
		DNSQueryEvidence() *domain.ProbeDNSQueryEvidence
	}).DNSQueryEvidence()
	if e != nil && (e.Code != "" || e.Environment || hasLookup(e, "ech", "ech_material_returned")) {
		t.Fatal("IP/disabled ECH invented terminal evidence")
	}
	// Depending on the core shortcut, an IP may bypass the outer hook or return
	// an address from it. Neither is claimed to be wire DNS execution.
	f.mu.Lock()
	queries := len(f.questions)
	f.mu.Unlock()
	if queries != 0 {
		t.Fatal("IP node caused wire DNS")
	}
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	_, err = io.WriteString(c, "GET / HTTP/1.1\r\nHost: target.remote.invalid\r\nConnection: close\r\n\r\n")
	if err != nil {
		t.Fatal("completed dial context owns stream", err)
	}
	response, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if <-seen != "target.remote.invalid:80" {
		t.Fatal("remote target rewritten")
	}
}

func TestWorkerInitializationEvidenceAndManagerMemo(t *testing.T) {
	for _, mode := range []string{"bootstrap-no-address", "pin-denied", "invalid-ca"} {
		t.Run(mode, func(t *testing.T) {
			f := controlledDNSEmptyOrTimeout(t, false)
			raw := fmt.Sprintf("nameserver: ['udp://upstream.private.test:53']\ndefault-nameserver: [%q]\n", f.url)
			if mode != "bootstrap-no-address" {
				raw = fmt.Sprintf("nameserver: [%q]\ndefault-nameserver: [%q]\n", f.url, f.url)
			}
			plan := dnsplan.Compile(domain.DNSSettings{Source: "saved", Enabled: true, Revision: 1, RawYAML: raw}, dnsplan.Options{})
			policy := EgressPolicy{AllowedDNS: []netip.AddrPort{f.ap}}
			if mode == "pin-denied" {
				policy = EgressPolicy{}
			}
			if mode == "invalid-ca" {
				policy.Certificates = []string{"synthetic-invalid-certificate"}
			}
			m := NewManager(LaunchOptions{})
			defer m.Close(context.Background())
			var mu sync.Mutex
			starts := 0
			m.start = func(ctx context.Context, p dnsplan.Plan, o LaunchOptions) (*Generation, error) {
				mu.Lock()
				starts++
				mu.Unlock()
				diagnostics := &workerDiagnostics{}
				o.Executable = os.Getenv("CSP_DNS_TEST_BINARY")
				o.output, o.onExit = diagnostics, diagnostics.exitedWith
				g, err := Start(ctx, p, o)
				if g != nil {
					g.Close()
				}
				observed, code, signal := diagnostics.exitEvidence()
				diagnostics.mu.Lock()
				race := diagnostics.race
				diagnostics.mu.Unlock()
				if race || !observed || code != 1 || signal != 0 {
					t.Errorf("init worker exit_observed=%t code=%d signal=%d race=%t", observed, code, signal, race)
				}
				return g, err
			}
			load := func(context.Context) (Snapshot, error) { return Snapshot{Plan: plan, Egress: policy}, nil }
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			for i := 0; i < 2; i++ {
				lease, err := m.Acquire(ctx, load)
				if lease != nil || err == nil {
					t.Fatal("failed init admitted nodes")
				}
				var admission *AdmissionError
				if !errors.As(err, &admission) {
					t.Fatal("missing admission error")
				}
				e := EvidenceFromError(err)
				if e == nil {
					t.Fatal("memo lost safe cause")
				}
				switch mode {
				case "bootstrap-no-address":
					if e.Stage != "bootstrap" || e.Code != "node_dns_no_address" || !hasLookup(e, "bootstrap", "node_dns_no_address") {
						t.Fatalf("wrong bootstrap cause: %+v", e)
					}
				case "pin-denied":
					if e.Stage != "initialization" || e.Code != "dns_egress_denied" || !e.Environment || len(e.Observed) != 0 {
						t.Fatal("pin failure mislabeled node lookup")
					}
				case "invalid-ca":
					if e.Stage != "initialization" || e.Code != "dns_initialization_failed" || e.Environment || len(e.Observed) != 0 {
						t.Fatal("unknown init fabricated lookup")
					}
				}
			}
			mu.Lock()
			n := starts
			mu.Unlock()
			if n != 1 {
				t.Fatal("memo retried initializer")
			}
		})
	}
}
