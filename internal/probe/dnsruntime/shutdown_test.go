package dnsruntime

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsplan"
)

// Hold a real Session.Close ACK just before reading it. A correctly ordered
// Generation.Close cannot close control or send Shutdown while this RPC owns it.
type closeACKBarrier struct {
	net.Conn
	armed        atomic.Bool
	pending      atomic.Bool
	entered      chan struct{}
	release      chan struct{}
	shutdown     chan struct{}
	closed       chan struct{}
	closeOnce    sync.Once
	releaseOnce  sync.Once
	shutdownOnce sync.Once
}

func (b *closeACKBarrier) Write(p []byte) (int, error) {
	var m message
	if readFrame(bytes.NewReader(p), &m) == nil {
		if m.Op == "close" && b.armed.CompareAndSwap(true, false) {
			b.pending.Store(true)
		}
		if m.Op == "shutdown" {
			b.shutdownOnce.Do(func() { close(b.shutdown) })
		}
	}
	return b.Conn.Write(p)
}
func (b *closeACKBarrier) Read(p []byte) (int, error) {
	if b.pending.CompareAndSwap(true, false) {
		close(b.entered)
		<-b.release
	}
	return b.Conn.Read(p)
}
func (b *closeACKBarrier) Close() error {
	b.closeOnce.Do(func() { close(b.closed) })
	return b.Conn.Close()
}
func (b *closeACKBarrier) unblock() { b.releaseOnce.Do(func() { close(b.release) }) }
func TestWorkerShutdownWaitsForSessionCloseACK(t *testing.T) {
	f := startDNS(t, "udp", nil, false)
	g := launch(t, f, 1)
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
	barrier := &closeACKBarrier{Conn: g.control, entered: make(chan struct{}), release: make(chan struct{}), shutdown: make(chan struct{}), closed: make(chan struct{})}
	barrier.armed.Store(true)
	g.control = barrier
	defer barrier.unblock()
	if err = session.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-barrier.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("session Close ACK barrier not reached")
	}
	finished := make(chan struct{})
	go func() { g.Close(); close(finished) }()
	select {
	case <-g.stopping:
	case <-time.After(time.Second):
		t.Fatal("generation did not stop admission")
	}
	select {
	case <-barrier.closed:
		t.Fatal("control closed underneath pending ACK")
	case <-barrier.shutdown:
		t.Fatal("Shutdown bypassed the pending ACK")
	default:
	}
	if _, err := lease.OpenSession(context.Background(), node); err == nil {
		t.Fatal("draining worker accepted new session")
	}
	barrier.unblock()
	select {
	case <-barrier.shutdown:
	case <-time.After(3 * time.Second):
		t.Fatal("ordered Shutdown frame not sent")
	}
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("ordered shutdown did not reap child")
	}
	select {
	case <-session.closeDone:
	case <-time.After(time.Second):
		t.Fatal("pending Close cleanup not completed")
	}
	diagnostics := g.cmd.Stderr.(*workerDiagnostics)
	if code := diagnostics.verdict(); code != "" {
		assertWorkerDiagnostics(t, diagnostics)
	}
	observed, exit, signal := diagnostics.exitEvidence()
	if !observed || exit != 0 || signal != 0 {
		t.Fatalf("normal shutdown exit_observed=%t exit_code=%d signal=%d", observed, exit, signal)
	}
}

func TestWorkerTruncatedControlIsNotCleanEOF(t *testing.T) {
	f := startDNS(t, "udp", nil, false)
	p := dnsplan.Compile(domain.DNSSettings{Source: "saved", Enabled: true, RawYAML: fmt.Sprintf("nameserver: [%q]\ndefault-nameserver: [%q]\n", f.url, f.url)}, dnsplan.Options{})
	diagnostics := &workerDiagnostics{}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	g, err := Start(ctx, p, LaunchOptions{Executable: os.Getenv("CSP_DNS_TEST_BINARY"), Egress: EgressPolicy{AllowedDNS: []netip.AddrPort{f.ap}}, output: diagnostics, onExit: diagnostics.exitedWith})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Close() })
	// An incomplete frame is corruption, not the clean parent-lifetime EOF case.
	// This test owns the otherwise idle control channel and asserts the expected
	// abnormal exit directly; it does not alter the generic fixture verdict.
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], 16)
	if _, err := g.control.Write(header[:]); err != nil {
		t.Fatal(err)
	}
	half, ok := g.control.(interface{ CloseWrite() error })
	if !ok {
		t.Fatal("socketpair lacks half-close")
	}
	if err := half.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-g.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("truncated frame did not terminate child")
	}
	observed, exit, signal := diagnostics.exitEvidence()
	if !observed || exit != 1 || signal != 0 {
		t.Fatalf("truncation exit_observed=%t exit_code=%d signal=%d", observed, exit, signal)
	}
	// Race must remain dominant, and the ordinary launch oracle must still reject
	// this protocol-error exit. No captured result is rewritten as a normal exit.
	if diagnostics.verdict() != "worker_exit_unexpected" {
		t.Fatal("oracle accepted protocol-error exit or reported a race")
	}
}
