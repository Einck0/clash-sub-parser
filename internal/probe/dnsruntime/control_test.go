package dnsruntime

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	C "github.com/metacubex/mihomo/constant"
)

// Delay one real worker reply, without replacing Init, ParseProxy or sessions.
// The channel is held after the full Open frame was sent, the precise ownership
// boundary where per-call cancellation used to kill the shared generation.
type replyBarrier struct {
	net.Conn
	nodeID    string
	blocked   atomic.Bool
	writes    atomic.Int32
	entered   chan struct{}
	release   chan struct{}
	lateClose chan string
	session   string
	once      sync.Once
}

func (b *replyBarrier) Write(p []byte) (int, error) {
	var m message
	if readFrame(bytes.NewReader(p), &m) == nil {
		b.writes.Add(1)
		if m.Op == "open" && m.Node != nil && m.Node.LogicalID == b.nodeID {
			b.session = m.Session
			b.blocked.Store(true)
		}
		if m.Op == "close" && m.Session == b.session {
			select {
			case b.lateClose <- m.Session:
			default:
			}
		}
	}
	return b.Conn.Write(p)
}
func (b *replyBarrier) Read(p []byte) (int, error) {
	if b.blocked.CompareAndSwap(true, false) {
		close(b.entered)
		<-b.release
	}
	return b.Conn.Read(p)
}
func (b *replyBarrier) unblock() { b.once.Do(func() { close(b.release) }) }

type observedDoneContext struct {
	context.Context
	entered chan struct{}
	once    sync.Once
}

func (c *observedDoneContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.entered) })
	return c.Context.Done()
}

func TestWorkerOpenCancellationIsLeaseLocal(t *testing.T) {
	f := startDNS(t, "udp", nil, false)
	g := launch(t, f, 1)
	a, err := g.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := g.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	node, _ := httpNode(t)
	existing, err := b.OpenSession(context.Background(), node)
	if err != nil {
		t.Fatal(err)
	}
	defer existing.Close()
	stream, err := existing.DialContext(context.Background(), &C.Metadata{Host: "target.remote.invalid", DstPort: 80})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	canceledNode := node
	canceledNode.Credentials.Username = "cancelled-fixture-user"
	canceledNode.LogicalID = domain.ComputeConnectionLogicalID(canceledNode.Protocol, canceledNode.Server, canceledNode.Port, canceledNode.Credentials.Transport, canceledNode.Credentials)
	barrier := &replyBarrier{Conn: g.control, nodeID: canceledNode.LogicalID, entered: make(chan struct{}), release: make(chan struct{}), lateClose: make(chan string, 1)}
	g.control = barrier
	// Unblock before any deferred Close can need the control lock, even on failure.
	defer barrier.unblock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	aResult := make(chan error, 1)
	go func() {
		s, err := a.OpenSession(ctx, canceledNode)
		if s != nil {
			s.Close()
		}
		aResult <- err
	}()
	select {
	case <-barrier.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("Open reply barrier not reached")
	}
	cancel()
	// A sent Open can still create a child. Its node owner must not receive
	// the cancellation until the delayed ACK and compensating Close join.
	select {
	case err := <-aResult:
		t.Fatalf("sent Open returned before orphan cleanup: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if len(g.sessionSlots) != 2 {
		t.Fatalf("canceled sent Open lost ownership: slots=%d", len(g.sessionSlots))
	}
	before := barrier.writes.Load()
	preCtx, preCancel := context.WithCancel(context.Background())
	preCancel()
	if _, err = a.OpenSession(preCtx, node); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancel result %v", err)
	}
	waitCtx, waitCancel := context.WithCancel(context.Background())
	observed := &observedDoneContext{Context: waitCtx, entered: make(chan struct{})}
	waiting := make(chan error, 1)
	go func() { _, err := a.OpenSession(observed, node); waiting <- err }()
	select {
	case <-observed.entered:
	case <-time.After(time.Second):
		t.Fatal("control-lock waiter not reached")
	}
	waitCancel()
	select {
	case err := <-waiting:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("lock cancel result %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("lock waiter did not cancel")
	}
	if barrier.writes.Load() != before {
		t.Fatal("pre-cancel/wait-lock cancellation sent a frame")
	}
	// B's already returned stream remains usable while A's response is delayed.
	_ = stream.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err = io.WriteString(stream, "GET /probe HTTP/1.1\r\nHost: target.remote.invalid\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(bufio.NewReader(stream), nil)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || string(body) != "worker-ok!" {
		t.Fatalf("other lease stream failed: %v", err)
	}
	type opened struct {
		s   *Session
		err error
	}
	next := make(chan opened, 1)
	go func() { s, err := b.OpenSession(context.Background(), node); next <- opened{s, err} }()
	barrier.unblock()
	select {
	case id := <-barrier.lateClose:
		if id == "" {
			t.Fatal("late session not identified")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("abandoned Open session was not closed")
	}
	select {
	case err := <-aResult:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel result after cleanup %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("canceled Open did not join its orphan cleanup")
	}
	select {
	case result := <-next:
		if result.err != nil {
			t.Fatal(result.err)
		}
		getThrough(t, result.s)
	case <-time.After(3 * time.Second):
		t.Fatal("other lease could not open a later session")
	}
	if _, state := g.Status(); state != "ready" {
		t.Fatalf("single cancellation changed generation state: %s", state)
	}
}

func TestWorkerBrokenControlInvalidatesGeneration(t *testing.T) {
	f := startDNS(t, "udp", nil, false)
	g := launch(t, f, 1)
	lease, err := g.Acquire()
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	g.cmd.Stderr.(*workerDiagnostics).allowKill()
	_ = g.control.Close()
	node, _ := httpNode(t)
	if session, err := lease.OpenSession(context.Background(), node); err == nil {
		session.Close()
		t.Fatal("broken control channel accepted an RPC")
	}
	select {
	case <-g.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("broken channel worker was not reaped")
	}
	if _, err := g.Acquire(); err == nil {
		t.Fatal("damaged generation accepted a lease")
	}
}
