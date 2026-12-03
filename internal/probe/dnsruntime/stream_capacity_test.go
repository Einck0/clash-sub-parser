package dnsruntime

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/metacubex/mihomo/adapter/outbound"
	C "github.com/metacubex/mihomo/constant"
)

// Observe only the first IPC frame and worker-side close. These barriers let the
// fixture distinguish queued admission from an unstarted dial, without sleeps.
type capacityPeer struct {
	net.Conn
	frameRead, closed   chan struct{}
	first               []byte
	readOnce, closeOnce sync.Once
}

func (c *capacityPeer) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if c.first != nil {
		c.first = append(c.first, b[:n]...)
		if len(c.first) >= 4 && len(c.first) >= 4+int(binary.BigEndian.Uint32(c.first[:4])) {
			c.readOnce.Do(func() { close(c.frameRead) })
			c.first = nil
		}
	}
	return n, err
}
func (c *capacityPeer) Close() error {
	err := c.Conn.Close()
	c.closeOnce.Do(func() { close(c.closed) })
	return err
}

type capacityListener struct {
	net.Listener
	accepted chan *capacityPeer
}

func (l *capacityListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	p := &capacityPeer{Conn: c, frameRead: make(chan struct{}), closed: make(chan struct{}), first: make([]byte, 0, 256)}
	l.accepted <- p
	return p, nil
}

type capacityOutbound struct {
	address string
	calls   atomic.Int32
}

func (p *capacityOutbound) DialContext(ctx context.Context, _ *C.Metadata) (C.Conn, error) {
	p.calls.Add(1)
	c, err := (&net.Dialer{}).DialContext(ctx, "tcp", p.address)
	if err != nil {
		return nil, err
	}
	return outbound.NewConn(c, outbound.NewBase(outbound.BaseOption{Name: "loopback-capacity", Type: C.Direct})), nil
}
func (*capacityOutbound) Close() error { return nil }

func capacitySignal(t *testing.T, ctx context.Context, ch <-chan struct{}, name string) {
	t.Helper()
	select {
	case <-ch:
	case <-ctx.Done():
		t.Fatalf("%s: %v", name, ctx.Err())
	}
}

func TestWorkerStreamCapacityWaitsForReclamation(t *testing.T) {
	const maxStreams = 2 // Exercise the guard, not thousands of normal-node streams.
	for _, action := range []string{"reclaim", "peer_cancel", "dial_deadline", "session_close", "parent_cancel"} {
		t.Run(action, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			target, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer target.Close()
			go func() {
				for {
					c, err := target.Accept()
					if err != nil {
						return
					}
					go func() {
						defer c.Close()
						stop := context.AfterFunc(ctx, func() { c.Close() })
						defer stop()
						_, _ = io.Copy(c, c)
					}()
				}
			}()
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			listener := &capacityListener{Listener: ln, accepted: make(chan *capacityPeer, maxStreams+1)}
			defer listener.Close()
			proxy := &capacityOutbound{address: target.Addr().String()}
			sessionCtx, sessionCancel := context.WithCancel(ctx)
			s := &workerSession{proxy: proxy, ctx: sessionCtx, cancel: sessionCancel, streams: map[string]workerStream{}}
			defer s.close()
			w := &worker{ctx: ctx, sessions: map[string]*workerSession{"node": s}, streams: make(chan struct{}, maxStreams), listener: listener}
			acceptDone := make(chan struct{})
			go func() { defer close(acceptDone); w.accept() }()
			defer func() {
				listener.Close()
				s.close()
				capacitySignal(t, ctx, acceptDone, "accept loop stopped")
			}()

			open := func(id int, timeout time.Duration) (net.Conn, *capacityPeer) {
				t.Helper()
				c, err := (&net.Dialer{}).DialContext(ctx, "tcp", ln.Addr().String())
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { c.Close() })
				_ = c.SetDeadline(time.Now().Add(15 * time.Second))
				if err := writeFrame(c, message{Op: "dial", Session: "node", Stream: fmt.Sprint(id), Host: "controlled.invalid", Port: 80, Timeout: int64(timeout)}); err != nil {
					t.Fatal(err)
				}
				select {
				case peer := <-listener.accepted:
					return c, peer
				case <-ctx.Done():
					t.Fatal(ctx.Err())
					return nil, nil
				}
			}
			connected := func(c net.Conn) {
				t.Helper()
				var reply message
				if err := readFrame(c, &reply); err != nil || reply.Op != "connected" || reply.Code != "" {
					t.Fatalf("connected ACK: %+v, %v", reply, err)
				}
			}
			streams := make([]net.Conn, maxStreams)
			for i := range streams {
				streams[i], _ = open(i, 10*time.Second)
				connected(streams[i])
			}
			if len(w.streams) != maxStreams || proxy.calls.Load() != maxStreams {
				t.Fatalf("fixture not saturated: slots=%d remote dials=%d", len(w.streams), proxy.calls.Load())
			}
			timeout := 10 * time.Second
			if action == "dial_deadline" {
				timeout = 200 * time.Millisecond
			}
			queued, peer := open(maxStreams, timeout)
			// Before the fix, accept closes the 129th connection without reading
			// its frame. This barrier therefore cannot pass under close-on-full.
			select {
			case <-peer.frameRead:
			case <-peer.closed:
				select {
				case <-peer.frameRead: // its dial budget may have expired after registration
				default:
					t.Fatal("129th stream was dropped instead of waiting for capacity")
				}
			case <-ctx.Done():
				t.Fatal("129th stream was not registered for bounded admission")
			}
			if proxy.calls.Load() != maxStreams {
				t.Fatal("capacity waiter contacted the target before admission")
			}
			switch action {
			case "reclaim":
				streams[0].Close()
				connected(queued)
				if proxy.calls.Load() != maxStreams+1 {
					t.Fatal("reclaimed slot did not admit queued stream")
				}
				// Reclamation must leave already active siblings alive.
				if _, err := streams[1].Write([]byte("ping")); err != nil {
					t.Fatal(err)
				}
				var ping [4]byte
				if _, err := io.ReadFull(streams[1], ping[:]); err != nil || string(ping[:]) != "ping" {
					t.Fatalf("sibling interrupted: %q %v", ping, err)
				}
			case "peer_cancel":
				queued.Close()
				capacitySignal(t, ctx, peer.closed, "cancelled capacity waiter closed")
			case "dial_deadline":
				capacitySignal(t, ctx, peer.closed, "capacity wait honored dial budget")
			case "session_close":
				s.close()
				capacitySignal(t, ctx, peer.closed, "session close cancelled capacity wait")
			case "parent_cancel":
				sessionCancel()
				capacitySignal(t, ctx, peer.closed, "parent cancellation cancelled capacity wait")
			}
			if action != "reclaim" && proxy.calls.Load() != maxStreams {
				t.Fatal("cancelled capacity waiter was sent to remote target")
			}
		})
	}
}
