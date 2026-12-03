package dnsruntime

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	C "github.com/metacubex/mihomo/constant"
)

// Hold propagation into a newly derived context, not the parent's cancellation.
// This reproduces the interval in context.cancelCtx.cancel between closing the
// parent's Done and walking all children; another child's Close may already
// have freed the global stream slot during that interval.
type delayedChildCancellation struct {
	context.Context
	registered chan struct{}
	release    chan struct{}
	once       sync.Once
}

func (*delayedChildCancellation) Value(any) any { return nil }
func (c *delayedChildCancellation) AfterFunc(f func()) func() bool {
	c.once.Do(func() { close(c.registered) })
	return context.AfterFunc(c.Context, func() {
		<-c.release
		f()
	})
}

type forbiddenCapacityOutbound struct {
	entered chan struct{}
	calls   atomic.Int32
}

func (p *forbiddenCapacityOutbound) DialContext(context.Context, *C.Metadata) (C.Conn, error) {
	p.calls.Add(1)
	p.entered <- struct{}{}
	return nil, errors.New("unexpected controlled outbound admission")
}
func (*forbiddenCapacityOutbound) Close() error { return nil }

func TestWorkerCapacityAdmissionChecksParentBeforeChildCancellation(t *testing.T) {
	for _, stop := range []string{"session_close", "session_parent_cancel", "worker_shutdown"} {
		t.Run(stop, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			parent, cancelParent := context.WithCancel(ctx)
			defer cancelParent()
			held := &delayedChildCancellation{Context: parent, registered: make(chan struct{}), release: make(chan struct{})}
			workerCtx := ctx
			var sessionCtx context.Context = held
			sessionCancel := cancelParent
			if stop == "worker_shutdown" {
				// Delay the worker -> session hop instead of session -> stream.
				workerCtx = parent
				sessionCtx, sessionCancel = context.WithCancel(held)
			}
			releaseChild := sync.OnceFunc(func() { close(held.release) })
			defer releaseChild()
			entered := make(chan struct{}, 1)
			proxy := &forbiddenCapacityOutbound{entered: entered}
			s := &workerSession{proxy: proxy, ctx: sessionCtx, cancel: sessionCancel, streams: map[string]workerStream{}}
			w := &worker{ctx: workerCtx, sessions: map[string]*workerSession{"node": s}, streams: make(chan struct{}, 1)}
			// Reserve the one slot as an established sibling. The capacity size
			// is immaterial here; the separate loopback test establishes 128.
			w.streams <- struct{}{}
			peer, workerConn := net.Pipe()
			defer peer.Close()
			defer workerConn.Close()
			admitted, continueDial, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			releaseDial := sync.OnceFunc(func() { close(continueDial) })
			defer func() {
				releaseChild()
				releaseDial()
				peer.Close()
				s.close()
			}()
			go func() {
				defer close(done)
				w.dial(workerConn, sync.OnceFunc(func() {
					close(admitted)
					<-continueDial
				}))
			}()
			_ = peer.SetDeadline(time.Now().Add(4 * time.Second))
			if err := writeFrame(peer, message{Op: "dial", Session: "node", Stream: "waiting", Host: "uncontacted.invalid", Port: 80, Timeout: int64(4 * time.Second)}); err != nil {
				t.Fatal(err)
			}
			capacitySignal(t, ctx, held.registered, "worker child context registered")
			// Make admission ready, but hold the worker at its existing admission
			// callback before it decides whether the outbound is still allowed.
			<-w.streams
			capacitySignal(t, ctx, admitted, "waiter acquired reclaimed slot")
			s.mu.Lock()
			stream, ok := s.streams["waiting"]
			if !ok {
				s.mu.Unlock()
				t.Fatal("waiter absent from session ownership")
			}
			// Keep the direct per-stream close behind the same barrier, so the
			// old ctx.Err-only guard deterministically sees an uncancelled child.
			// Production reaches this state while parent cancellation is walking
			// sibling children, before close() reaches its explicit stream loop.
			originalCancel := stream.cancel
			stream.cancel = func() { <-held.release; originalCancel() }
			s.streams["waiting"] = stream
			s.mu.Unlock()
			stopped := make(chan struct{})
			go func() {
				defer close(stopped)
				if stop == "session_close" {
					s.close()
				} else {
					cancelParent()
				}
			}()
			capacitySignal(t, ctx, parent.Done(), "session parent cancelled")
			releaseDial()
			// The fixed path reaches removal before closing the pipe. Session
			// close holds its mutex, so inspect actual outbound entry alongside
			// completion only after releasing the held cancellation below.
			if stop != "session_close" {
				select {
				case <-done:
				case <-entered:
					t.Fatal("cancelled session authorized an outbound while child cancellation lagged")
				case <-ctx.Done():
					t.Fatal("admission did not finish after parent cancellation")
				}
			} else {
				// remove() takes the session mutex held by close(). A probe of
				// the released capacity is the observable exit barrier before it.
				select {
				case w.streams <- struct{}{}:
					<-w.streams
				case <-entered:
					t.Fatal("closing session authorized an outbound while child cancellation lagged")
				case <-ctx.Done():
					t.Fatal("cancelled admission did not release its slot")
				}
			}
			releaseChild()
			capacitySignal(t, ctx, stopped, "session stop completed")
			capacitySignal(t, ctx, done, "worker dial completed")
			if proxy.calls.Load() != 0 {
				t.Fatal("parent-cancelled capacity waiter contacted outbound")
			}
		})
	}
}
