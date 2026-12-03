package dnsruntime

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsplan"
	C "github.com/metacubex/mihomo/constant"
)

// This is the worker-resource portion of acceptance, not a substitute for the
// runner's all-kind/evidence contract. Nine live chains model Streaming3+AI4+
// speed1+risk1; remaining sequential exchanges exercise idle/replacement churn.
func TestWorkerNodeCapacityFanoutAndRecycling(t *testing.T) {
	for _, tc := range []struct {
		nodes int
		dns   string
	}{{2, "udp"}, {50, "udp"}, {50, "https"}, {65, "tls"}} {
		t.Run(fmt.Sprintf("C%d_%s", tc.nodes, tc.dns), func(t *testing.T) {
			resourceParentGoroutines := runtime.NumGoroutine()
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			// Before the first cold wave, all distinct node lookups must reach
			// the server before any is answered. DoH thus proves >64 live
			// gateway reservations (bridge+socket), independent of machine speed.
			dnsArrived := make(chan struct{}, 10000)
			dnsRelease := make(chan struct{})
			releaseDNS := sync.OnceFunc(func() { close(dnsRelease) })
			defer releaseDNS()
			f := startDNSHeld(t, tc.dns, nil, false, dnsRelease, dnsArrived)
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			var handlers sync.WaitGroup
			acceptedDone := make(chan struct{})
			go func() {
				defer close(acceptedDone)
				for {
					c, err := ln.Accept()
					if err != nil {
						return
					}
					handlers.Add(1)
					go func() {
						defer handlers.Done()
						defer c.Close()
						stop := context.AfterFunc(ctx, func() { c.Close() })
						defer stop()
						r := bufio.NewReader(c)
						request, err := http.ReadRequest(r)
						if err != nil || request.Method != "CONNECT" {
							return
						}
						request.Body.Close()
						if _, err = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
							return
						}
						_, _ = io.Copy(c, r)
					}()
				}
			}()
			defer func() {
				cancel()
				ln.Close()
				<-acceptedDone
				handlers.Wait()
				t.Logf("parent_goroutines entry=%d after_owned_handlers_join=%d", resourceParentGoroutines, runtime.NumGoroutine())
			}()
			// Two independent generations prove capacity is not consumed forever by
			// aggregate run history. Manager's separate multi-generation tests cover
			// its two-reservation admission policy.
			for generation := 1; generation <= 2; generation++ {
				p := dnsplan.Compile(domain.DNSSettings{Source: "saved", Enabled: true, Revision: int64(generation), RawYAML: fmt.Sprintf("proxy-server-nameserver: [%q]\ndefault-nameserver: [%q]\n", f.url, f.url)}, dnsplan.Options{})
				diagnostics := &workerDiagnostics{}
				policy := EgressPolicy{AllowedDNS: []netip.AddrPort{f.ap}}
				if f.cert != "" {
					policy.Certificates = []string{f.cert}
				}
				g, err := Start(ctx, p, LaunchOptions{Executable: os.Getenv("CSP_DNS_TEST_BINARY"), NodeCapacity: tc.nodes, Egress: policy, output: diagnostics, onExit: diagnostics.exitedWith})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { g.Close(); assertWorkerDiagnostics(t, diagnostics) })
				baseline := resourceSample(t, g, "ready")
				lease, err := g.Acquire()
				if err != nil {
					t.Fatal(err)
				}
				total := 65
				for offset := 0; offset < total; {
					n := min(tc.nodes, total-offset)
					sessions := make([]*Session, 0, n)
					for i := 0; i < n; i++ {
						node := domain.Node{Protocol: domain.ProtocolHTTP, Server: fmt.Sprintf("cold-%d-%d.node.test", generation, offset+i), Port: int(netip.MustParseAddrPort(ln.Addr().String()).Port()), Active: true, ConnectionRevision: 1}
						node.LogicalID = domain.ComputeConnectionLogicalID(node.Protocol, node.Server, node.Port, nil, node.Credentials)
						s, err := lease.OpenSession(ctx, node)
						if err != nil {
							t.Fatalf("plan %d: %v", offset+i, err)
						}
						sessions = append(sessions, s)
					}
					// All dials start before we await any result; keep the successful streams
					// open together. No public destination or proxy replacement is involved.
					type result struct {
						conn net.Conn
						err  error
					}
					results := make(chan result, n*9)
					for _, s := range sessions {
						for child := 0; child < 9; child++ {
							go func(s *Session) {
								c, err := s.DialContext(ctx, &C.Metadata{Host: "target.controlled.invalid", DstPort: 80})
								results <- result{c, err}
							}(s)
						}
					}
					if generation == 1 && offset == 0 {
						waitDNS, stopDNS := context.WithTimeout(ctx, 4*time.Second)
						for i := 0; i < n; i++ {
							select {
							case <-dnsArrived:
							case <-waitDNS.Done():
								stopDNS()
								releaseDNS()
								t.Fatal("cold DNS fanout did not admit all nodes")
							}
						}
						stopDNS()
						releaseDNS()
					}
					conns := make([]net.Conn, 0, n*9)
					for i := 0; i < n*9; i++ {
						r := <-results
						if r.err != nil {
							t.Fatalf("C%d wave%d dial%d: %v", tc.nodes, offset, i, r.err)
						}
						conns = append(conns, r.conn)
					}
					resourceSample(t, g, "all_chains_open")
					for _, c := range conns {
						_ = c.SetDeadline(time.Now().Add(5 * time.Second))
						if _, err := c.Write([]byte("ping")); err != nil {
							t.Fatal(err)
						}
						var b [4]byte
						if _, err := io.ReadFull(c, b[:]); err != nil || string(b[:]) != "ping" {
							t.Fatalf("stream round trip: %v", err)
						}
						c.Close()
					}
					// Remaining finite exchanges, without another node slot or generation.
					for _, s := range sessions {
						for child := 9; child < probeExchangesPerNode; child++ {
							c, err := s.DialContext(ctx, &C.Metadata{Host: "target.controlled.invalid", DstPort: 80})
							if err != nil {
								t.Fatal(err)
							}
							c.Close()
						}
						if err := s.CloseAndWait(); err != nil {
							t.Fatal(err)
						}
					}
					if len(g.sessionSlots) != 0 {
						t.Fatalf("wave cleanup retained %d sessions", len(g.sessionSlots))
					}
					after := resourceSample(t, g, "wave_drained")
					// DoT can retain up to eight sockets per installed client. The core
					// refresh tail is not the session ACK; process exit below is final proof.
					capacity, err := resourceCapacity(tc.nodes, p)
					if err != nil {
						t.Fatal(err)
					}
					if after > baseline+capacity.IdleDoT {
						t.Fatalf("drained worker FD growth: ready=%d after=%d", baseline, after)
					}
					offset += n
				}
				lease.Close()
				pid, dir := g.PID(), g.dir
				if err := g.Close(); err != nil {
					t.Fatal(err)
				}
				assertWorkerDiagnostics(t, diagnostics)
				if _, err := os.Stat(filepath.Join("/proc", strconv.Itoa(pid))); !os.IsNotExist(err) {
					t.Fatalf("worker still present after reap: %v", err)
				}
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Fatalf("worker directory retained: %v", err)
				}
			}
		})
	}
}

func resourceSample(t *testing.T, g *Generation, stage string) int {
	t.Helper()
	root := filepath.Join("/proc", strconv.Itoa(g.PID()))
	fds, err := os.ReadDir(filepath.Join(root, "fd"))
	if err != nil {
		t.Fatal(err)
	}
	status, err := os.ReadFile(filepath.Join(root, "status"))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("resource_sample stage=%s worker_fds=%d", stage, len(fds))
	for _, line := range strings.Split(string(status), "\n") {
		if strings.HasPrefix(line, "VmRSS:") || strings.HasPrefix(line, "VmHWM:") || strings.HasPrefix(line, "Threads:") {
			t.Logf("resource_sample stage=%s %s", stage, line)
		}
	}
	return len(fds)
}
