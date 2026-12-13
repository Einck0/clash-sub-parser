package dnsruntime

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	M "clash-sub-parser/internal/probe/mihomo"
	C "github.com/metacubex/mihomo/constant"
	"github.com/metacubex/mihomo/log"
	"github.com/metacubex/sing/common"
)

// ServeInherited must be dispatched before normal serve flag parsing or opening
// the database. FD 3 is an inherited socketpair, never a public listening port.
// Returning causes the worker entry point to exit: process exit is the final
// join for Mihomo's background refresh/singleflight work.
func ServeInherited() int {
	f := os.NewFile(3, "probe-control")
	if f == nil {
		return 2
	}
	c, err := net.FileConn(f)
	f.Close()
	if err != nil {
		return 2
	}
	defer c.Close()
	return serveWorker(c)
}

type workerSession struct {
	proxy    M.ProxyOutbound
	ctx      context.Context
	cancel   context.CancelFunc
	mu       sync.Mutex
	closed   bool
	streams  map[string]workerStream
	streamWG sync.WaitGroup
}

type workerStream struct {
	conn   net.Conn
	cancel context.CancelFunc
}

func (s *workerSession) add(id string, c net.Conn, cancel context.CancelFunc) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || id == "" {
		return false
	}
	if _, exists := s.streams[id]; exists {
		return false
	}
	s.streamWG.Add(1)
	s.streams[id] = workerStream{c, cancel}
	return true
}
func (s *workerSession) remove(id string) {
	s.mu.Lock()
	delete(s.streams, id)
	s.mu.Unlock()
	s.streamWG.Done()
}
func (s *workerSession) closeStream(id string) {
	s.mu.Lock()
	stream, ok := s.streams[id]
	s.mu.Unlock()
	if ok {
		stream.cancel()
		stream.conn.Close()
	}
}
func (s *workerSession) close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.cancel()
	for _, stream := range s.streams {
		stream.cancel()
		stream.conn.Close()
	}
	s.mu.Unlock()
	// ACK only after all handlers and proxy cleanup finish. A stuck cleanup
	// trips the parent's bounded control exchange and reaps this generation.
	s.streamWG.Wait()
	_ = s.proxy.Close()
}

type worker struct {
	ctx      context.Context
	mu       sync.Mutex
	sessions map[string]*workerSession
	streams  chan struct{}
	listener net.Listener
	gateway  *gateway
}

func serveWorker(control net.Conn) int {
	log.SetLevel(log.SILENT)
	_ = control.SetReadDeadline(time.Now().Add(15 * time.Second))
	var init message
	if readFrame(control, &init) != nil || init.Op != "init" || init.Plan == nil {
		return 2
	}
	_ = control.SetReadDeadline(time.Time{})
	// Detect EOF during initialization too. A parent disappearing must never leave
	// a bootstrap worker continuing network activity until a second command.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	incoming := make(chan message, 1)
	readEnded := make(chan error, 1)
	go func() {
		defer cancel()
		defer close(incoming)
		for {
			var m message
			if err := readFrame(control, &m); err != nil {
				readEnded <- err
				return
			}
			select {
			case incoming <- m:
			case <-ctx.Done():
				readEnded <- ctx.Err()
				return
			}
		}
	}()
	// A clean frame-boundary EOF is a parent-lifetime signal. Truncated/invalid
	// frames remain abnormal. On a failed ACK, wait for the read side to classify
	// the peer departure instead of turning a normal EOF race into exit 1.
	peerExit := func() int {
		if errors.Is(<-readEnded, io.EOF) {
			return 0
		}
		return 1
	}
	writeFailureExit := func() int {
		_ = control.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
		select {
		case err := <-readEnded:
			if errors.Is(err, io.EOF) {
				return 0
			}
			return 1
		case <-time.After(300 * time.Millisecond):
			return 1
		}
	}
	capacity := init.NodeCapacity
	resources, err := resourceCapacity(capacity, *init.Plan)
	if err != nil {
		return 2
	}
	initCtx, initCancel := context.WithTimeout(ctx, 15*time.Second)
	g, err := installPlan(initCtx, *init.Plan, init.Policy, resources)
	initCancel()
	if err != nil {
		if ctx.Err() != nil {
			return peerExit()
		}
		_ = writeFrame(control, evidenceReply(initializationEvidence(err)))
		return 1
	}
	defer g.close()
	if ctx.Err() != nil {
		return peerExit()
	}
	listener, err := net.Listen("unix", init.Socket)
	if err != nil {
		_ = writeFrame(control, message{Code: "ipc_listen_failed"})
		return 1
	}
	defer listener.Close()
	defer os.Remove(init.Socket)
	if os.Chmod(init.Socket, 0600) != nil {
		return 1
	}
	w := &worker{ctx: ctx, sessions: map[string]*workerSession{}, streams: make(chan struct{}, resources.Streams), listener: listener, gateway: g}
	defer func() {
		// Stop admission for every session before closing any one session's
		// streams, including the explicit shutdown path.
		cancel()
		w.mu.Lock()
		for _, s := range w.sessions {
			s.close()
		}
		w.mu.Unlock()
	}()
	go w.accept()
	if writeFrame(control, message{Op: "ready"}) != nil {
		return writeFailureExit()
	}
	for {
		select {
		case <-ctx.Done():
			return peerExit()
		case m, ok := <-incoming:
			if !ok {
				return peerExit()
			}
			reply := message{Op: "ok"}
			switch m.Op {
			case "open":
				w.mu.Lock()
				full := len(w.sessions) >= capacity
				_, exists := w.sessions[m.Session]
				w.mu.Unlock()
				if full || exists || m.Session == "" || m.Node == nil {
					reply.Code = "session_admission_failed"
					break
				}
				proxy, err := M.ParseProxy(*m.Node)
				if err != nil {
					reply.Code = "node_build_failed"
					break
				}
				sessionCtx, sessionCancel := context.WithCancel(ctx)
				w.mu.Lock()
				w.sessions[m.Session] = &workerSession{proxy: proxy, ctx: sessionCtx, cancel: sessionCancel, streams: map[string]workerStream{}}
				w.mu.Unlock()
			case "close-stream":
				w.mu.Lock()
				s := w.sessions[m.Session]
				w.mu.Unlock()
				if s != nil {
					s.closeStream(m.Stream)
				}
			case "close":
				w.mu.Lock()
				s := w.sessions[m.Session]
				delete(w.sessions, m.Session)
				w.mu.Unlock()
				if s != nil {
					s.close()
				}
			case "shutdown":
				if writeFrame(control, reply) != nil {
					return writeFailureExit()
				}
				return 0
			default:
				reply.Code = "ipc_invalid_operation"
			}
			if writeFrame(control, reply) != nil {
				return writeFailureExit()
			}
		}
	}
}
func (w *worker) accept() {
	for {
		c, err := w.listener.Accept()
		if err != nil {
			return
		}
		admitted := make(chan struct{})
		go w.dial(c, sync.OnceFunc(func() { close(admitted) }))
		// At most one accepted stream waits for capacity. The control loop stays
		// independent so close-stream/session/shutdown can cancel that wait.
		<-admitted
	}
}
func (w *worker) dial(c net.Conn, admitted func()) {
	defer admitted()
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	var m message
	if readFrame(c, &m) != nil || m.Op != "dial" || m.Host == "" || m.Port == 0 {
		return
	}
	w.mu.Lock()
	s := w.sessions[m.Session]
	w.mu.Unlock()
	if s == nil {
		_ = writeFrame(c, message{Code: "session_closed"})
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	if !s.add(m.Stream, c, cancel) {
		_ = writeFrame(c, message{Code: "session_closed"})
		return
	}
	defer func() { c.Close(); s.remove(m.Stream) }()
	timeout := time.Duration(m.Timeout)
	if timeout <= 0 || timeout > maxDial {
		timeout = maxDial
	}
	timer := time.AfterFunc(timeout, cancel)
	defer timer.Stop()
	_ = c.SetDeadline(time.Time{})
	// Pump the IPC input while Dial is pending, so peer EOF cancels real DNS and
	// the outbound dial. Bytes after the success frame are not stolen by a cancel
	// watcher. The pipe gives bounded backpressure rather than an unbounded queue.
	input, output := io.Pipe()
	defer input.Close()
	defer output.Close()
	var connected atomic.Bool
	pumpDone := make(chan struct{})
	defer func() {
		c.Close()
		input.Close()
		output.Close()
		<-pumpDone
	}()
	go func() {
		defer close(pumpDone)
		_, err := io.Copy(output, c)
		output.CloseWithError(err)
		if !connected.Load() {
			cancel()
		}
	}()
	// Register the stream and watch peer EOF before waiting. Completed HTTP
	// tasks close idle streams asynchronously; a new dial must wait for their
	// slots instead of being misreported as a failed remote connection. There
	// are maxStreams active handlers plus at most one admission waiter.
	select {
	case w.streams <- struct{}{}:
		defer func() { <-w.streams }()
	case <-ctx.Done():
		return
	}
	admitted()
	// Parent cancellation closes its Done before propagating to every child.
	// An earlier sibling can already release capacity while this child's Err
	// is still nil; both lifetime owners must still authorize the outbound.
	if ctx.Err() != nil || s.ctx.Err() != nil || w.ctx.Err() != nil {
		return
	}
	dialCtx, recorder := newLookupRecorder(ctx)
	conn, err := s.proxy.DialContext(dialCtx, &C.Metadata{Host: m.Host, DstPort: m.Port, NetWork: C.TCP})
	evidence := dialEvidence(ctx, recorder, err)
	if err != nil {
		_ = writeFrame(c, evidenceReply(evidence))
		return
	}
	defer conn.Close()
	// Stop the DIAL budget before success. The returned stream belongs to the
	// session/IPC peer, not to a deadline on the now completed Dial (R2).
	if !timer.Stop() || ctx.Err() != nil {
		return
	}
	connected.Store(true)
	stopClose := context.AfterFunc(ctx, func() { conn.Close() })
	defer stopClose()
	if writeFrame(c, message{Op: "connected", Evidence: evidence}) != nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := io.Copy(conn, input)
		if err != nil {
			conn.Close()
			return
		}
		if cw, ok := common.Cast[interface{ CloseWrite() error }](conn); ok {
			_ = cw.CloseWrite()
		} else {
			conn.Close()
		}
	}()
	_, _ = io.Copy(c, conn)
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
	// Closing input also unblocks a peer-to-outbound writer after the remote EOF.
	conn.Close()
	input.Close()
	c.Close()
	<-done
}
