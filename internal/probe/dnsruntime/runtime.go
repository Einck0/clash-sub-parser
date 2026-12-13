package dnsruntime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsplan"
	"clash-sub-parser/internal/probe/queue"
	"github.com/metacubex/mihomo/adapter/outbound"
	C "github.com/metacubex/mihomo/constant"
)

// LaunchOptions is not user-editable configuration. Executable/Args allow the
// native test binary to exercise the SAME worker function without a local build.
// Production uses an empty Executable/Args and launches this CSP binary.
type LaunchOptions struct {
	Executable string
	Args       []string
	Egress     EgressPolicy
	// NodeCapacity is the single scheduler node limit, never a child limit.
	NodeCapacity int
	// Package-private observers are used only by native subprocess tests. The
	// production constructor leaves them nil and never emits raw worker output.
	output io.Writer
	onExit func(error)
}
type Generation struct {
	mu          sync.Mutex
	state       string
	leases      int
	plan        dnsplan.Status
	control     net.Conn
	controlLock chan struct{}
	// A slot owns one pending/live/closing child session until its close reply
	// is consumed or the generation exits. This also bounds cleanup goroutines.
	sessionSlots chan struct{}
	cmd          *exec.Cmd
	socket, dir  string
	done         chan struct{}
	stopping     chan struct{}
	closeOnce    sync.Once
}

func Start(ctx context.Context, p dnsplan.Plan, o LaunchOptions) (*Generation, error) {
	capacity := o.NodeCapacity
	if capacity == 0 {
		capacity = queue.DefaultConcurrency
	}
	if p.Status.State != "ready" {
		return nil, errors.New("dns_plan_not_ready")
	}
	if _, err := resourceCapacity(capacity, p); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "csp-dns-")
	if err != nil {
		return nil, errors.New("worker_directory_failed")
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		cleanup()
		return nil, errors.New("worker_control_failed")
	}
	parent := os.NewFile(uintptr(fds[0]), "parent")
	child := os.NewFile(uintptr(fds[1]), "child")
	control, err := net.FileConn(parent)
	parent.Close()
	if err != nil {
		child.Close()
		cleanup()
		return nil, errors.New("worker_control_failed")
	}
	exe := o.Executable
	if exe == "" {
		exe, err = os.Executable()
		if err != nil {
			control.Close()
			child.Close()
			cleanup()
			return nil, errors.New("worker_executable_failed")
		}
	}
	args := o.Args
	if len(args) == 0 {
		args = []string{WorkerCommand}
	}
	cmd := exec.Command(exe, args...)
	cmd.ExtraFiles = []*os.File{child}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if o.output != nil {
		cmd.Stdout, cmd.Stderr = o.output, o.output
	}
	// Do not inherit admin tokens, proxy variables, database paths or arbitrary
	// service environment. The worker needs only its control descriptor.
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "TMPDIR=" + dir}
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err = cmd.Start(); err != nil {
		control.Close()
		child.Close()
		cleanup()
		return nil, errors.New("worker_start_failed")
	}
	child.Close()
	g := &Generation{state: "starting", plan: p.Status, control: control, controlLock: make(chan struct{}, 1), sessionSlots: make(chan struct{}, capacity), cmd: cmd, socket: filepath.Join(dir, "stream.sock"), dir: dir, done: make(chan struct{}), stopping: make(chan struct{})}
	go func() {
		waitErr := cmd.Wait()
		if o.onExit != nil {
			o.onExit(waitErr)
		}
		control.Close()
		g.mu.Lock()
		if g.state != "closed" && g.state != "draining" {
			g.state = "failed"
		}
		g.mu.Unlock()
		cleanup()
		close(g.done)
	}()
	initCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	reply, err := g.call(initCtx, message{Op: "init", Plan: &p, Policy: o.Egress, Socket: g.socket, NodeCapacity: capacity})
	if err != nil || reply.Op != "ready" {
		g.Close()
		if err != nil {
			return nil, err
		}
		return nil, errors.New("worker_not_ready")
	}
	g.mu.Lock()
	if g.state == "starting" {
		g.state = "ready"
	}
	ready := g.state == "ready"
	g.mu.Unlock()
	if !ready {
		g.Close()
		return nil, errors.New("worker_exited")
	}
	return g, nil
}
func (g *Generation) call(ctx context.Context, m message) (message, error) {
	return g.callOwned(ctx, m, nil)
}

// discard releases Open ownership only when no successful result was delivered.
// For a canceled sent Open it runs AFTER the compensating Close is consumed.
func (g *Generation) callOwned(ctx context.Context, m message, discard func()) (message, error) {
	release := func() {
		if discard != nil {
			discard()
		}
	}
	if err := ctx.Err(); err != nil {
		release()
		return message{}, err
	}
	select {
	case <-g.stopping:
		release()
		return message{}, errors.New("worker_draining")
	default:
	}
	select {
	case g.controlLock <- struct{}{}:
	case <-g.stopping:
		release()
		return message{}, errors.New("worker_draining")
	case <-ctx.Done():
		release()
		return message{}, ctx.Err()
	case <-g.done:
		release()
		return message{}, errors.New("worker_exited")
	}
	// Select can choose a free lock concurrently with cancellation. Recheck
	// before encoding/sending; caller-owned node maps are encoded before return.
	if err := ctx.Err(); err != nil {
		<-g.controlLock
		release()
		return message{}, err
	}
	select {
	case <-g.stopping:
		<-g.controlLock
		release()
		return message{}, errors.New("worker_draining")
	default:
	}
	frame, err := encodeFrame(m)
	if err != nil {
		<-g.controlLock
		release()
		return message{}, err
	}
	type result struct {
		reply message
		err   error
	}
	completed := make(chan result)
	go func() {
		defer func() { <-g.controlLock }()
		if ctx.Err() != nil {
			release()
			return
		}
		// Once sent, the generation owns the entire response, independent of a
		// run's cancellation. Only a damaged/timed-out channel poisons the worker.
		reply, err := g.exchange(frame)
		if discard != nil && err != nil && reply.Code == "" {
			// A partial Open could already exist in the child. On channel
			// failure keep ownership until process exit proves it is gone.
			<-g.done
		}
		select {
		case completed <- result{reply, err}:
			if err != nil {
				release()
			}
		case <-ctx.Done():
			if m.Op == "open" && err == nil {
				// A canceled caller cannot own this late-created session. Retain
				// the control lock until its Close reply is consumed, before any
				// later RPC can observe an incorrectly paired response.
				closeFrame, _ := encodeFrame(message{Op: "close", Session: m.Session})
				closeReply, closeErr := g.exchange(closeFrame)
				if closeErr != nil && closeReply.Code == "" {
					<-g.done
				}
			}
			release()
		}
	}()
	select {
	case r := <-completed:
		return r.reply, r.err
	case <-ctx.Done():
		return message{}, ctx.Err()
	}
}

// exchange runs only under the generation-owned control lock. Its budget must
// never be shortened by an individual lease's request deadline.
func (g *Generation) exchange(frame []byte) (message, error) {
	return g.exchangeUntil(frame, time.Now().Add(20*time.Second))
}
func (g *Generation) exchangeUntil(frame []byte, deadline time.Time) (message, error) {
	_ = g.control.SetDeadline(deadline)
	fail := func() (message, error) {
		g.control.Close()
		g.mu.Lock()
		draining := g.state == "draining" || g.state == "closed"
		if !draining {
			g.state = "failed"
		}
		g.mu.Unlock()
		if !draining {
			_ = g.cmd.Process.Kill()
		}
		return message{}, errors.New("worker_control_failed")
	}
	if writeEncodedFrame(g.control, frame) != nil {
		return fail()
	}
	var reply message
	if readFrame(g.control, &reply) != nil {
		return fail()
	}
	if reply.Code != "" {
		return reply, replyError(reply)
	}
	return reply, nil
}
func (g *Generation) Status() (dnsplan.Status, string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.plan, g.state
}
func (g *Generation) PID() int              { return g.cmd.Process.Pid }
func (g *Generation) Done() <-chan struct{} { return g.done }
func (g *Generation) Acquire() (*Lease, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != "ready" {
		return nil, errors.New("dns_generation_not_ready")
	}
	g.leases++
	return &Lease{generation: g, done: make(chan struct{}), sessions: map[*Session]struct{}{}}, nil
}

// Retire rejects new runs, not later stages of existing leases (R1).
func (g *Generation) Retire() {
	g.mu.Lock()
	if g.state == "ready" {
		g.state = "retiring"
	}
	drain := g.state == "retiring" && g.leases == 0
	g.mu.Unlock()
	if drain {
		g.Close()
	}
}
func (g *Generation) Close() error {
	g.closeOnce.Do(func() {
		g.mu.Lock()
		g.state = "draining"
		close(g.stopping)
		g.mu.Unlock()
		// Never close control underneath a generation-owned exchange. Outstanding
		// replies (including async Session.Close) finish before Shutdown is sent.
		// New/queued calls are rejected; cleanup ownership lasts until g.done.
		deadline := time.Now().Add(20 * time.Second)
		timer := time.NewTimer(time.Until(deadline))
		select {
		case g.controlLock <- struct{}{}:
			select {
			case <-g.done:
			default:
				frame, _ := encodeFrame(message{Op: "shutdown"})
				_, _ = g.exchangeUntil(frame, deadline)
			}
			<-g.controlLock
		case <-g.done:
		case <-timer.C:
		}
		timer.Stop()
		g.control.Close()
		// Ordered Shutdown consumes its reply before EOF. Keep the exit grace
		// for core process teardown and Go's race-detector report, then kill only
		// a child that does not exit. The exit oracle still rejects unexpected kill.
		select {
		case <-g.done:
		case <-time.After(3 * time.Second):
			_ = g.cmd.Process.Kill()
			<-g.done
		}
		g.mu.Lock()
		g.state = "closed"
		g.mu.Unlock()
	})
	return nil
}

type Lease struct {
	mu         sync.Mutex
	generation *Generation
	closed     bool
	done       chan struct{}
	sessions   map[*Session]struct{}
}

func (l *Lease) OpenSession(ctx context.Context, node domain.Node) (*Session, error) {
	l.mu.Lock()
	closed := l.closed
	l.mu.Unlock()
	if closed {
		return nil, errors.New("lease_closed")
	}
	g := l.generation
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case g.sessionSlots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-l.done:
		return nil, errors.New("lease_closed")
	case <-g.stopping:
		return nil, errors.New("worker_draining")
	case <-g.done:
		return nil, errors.New("worker_exited")
	}
	var releaseOnce sync.Once
	released := make(chan struct{})
	release := func() { releaseOnce.Do(func() { <-g.sessionSlots; close(released) }) }
	// A concurrent lease close must not admit a newly acquired slot.
	l.mu.Lock()
	closed = l.closed
	l.mu.Unlock()
	if closed {
		release()
		return nil, errors.New("lease_closed")
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		release()
		return nil, errors.New("session_id_failed")
	}
	s := &Session{lease: l, id: hex.EncodeToString(id[:]), streams: map[net.Conn]struct{}{}, release: release, closeDone: make(chan struct{})}
	if _, err := g.callOwned(ctx, message{Op: "open", Session: s.id, Node: &node}, release); err != nil {
		// A cancelled Open can have a late successful ACK. Its caller still
		// owns the node slot until the generation has closed that orphan.
		<-released
		return nil, err
	}
	l.mu.Lock()
	closed = l.closed
	if !closed {
		l.sessions[s] = struct{}{}
	}
	l.mu.Unlock()
	if closed {
		// No Session escapes to the caller on this race. Keep ownership until
		// the late child has acknowledged Close (or its worker has exited).
		_ = s.CloseAndWait()
		return nil, errors.New("lease_closed")
	}
	return s, nil
}
func (l *Lease) Close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	close(l.done)
	ss := make([]*Session, 0, len(l.sessions))
	for s := range l.sessions {
		ss = append(ss, s)
	}
	l.mu.Unlock()
	for _, s := range ss {
		s.Close()
	}
	g := l.generation
	g.mu.Lock()
	g.leases--
	drain := g.state == "retiring" && g.leases == 0
	g.mu.Unlock()
	if drain {
		g.Close()
	}
	return nil
}

// Session implements mihomo.ProxyOutbound. The parent continues to own the HTTP
// transport/profile/body budget; this connection carries raw proxy-stream bytes.
type Session struct {
	mu        sync.Mutex
	lease     *Lease
	id        string
	closed    bool
	streams   map[net.Conn]struct{}
	release   func()
	closeDone chan struct{}
}

func (s *Session) DialContext(ctx context.Context, m *C.Metadata) (C.Conn, error) {
	if m == nil || m.Host == "" || m.DstPort == 0 {
		return nil, errors.New("invalid_destination")
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return nil, errors.New("session_closed")
	}
	deadline := time.Now().Add(maxDial)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	c, err := (&net.Dialer{Deadline: deadline}).DialContext(ctx, "unix", s.lease.generation.socket)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			return nil, context.DeadlineExceeded
		}
		return nil, &StageError{Stage: "control", Code: "worker_dial_failed"}
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		c.Close()
		return nil, errors.New("session_closed")
	}
	s.streams[c] = struct{}{}
	s.mu.Unlock()
	var streamID [16]byte
	if _, err := rand.Read(streamID[:]); err != nil {
		c.Close()
		s.mu.Lock()
		delete(s.streams, c)
		s.mu.Unlock()
		return nil, errors.New("stream_id_failed")
	}
	sc := &sessionConn{Conn: c, session: s, id: hex.EncodeToString(streamID[:])}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	timeout := time.Until(deadline)
	_ = c.SetDeadline(deadline)
	err = writeFrame(c, message{Op: "dial", Session: s.id, Stream: sc.id, Host: m.Host, Port: m.DstPort, Timeout: int64(timeout)})
	var reply message
	if err == nil {
		err = readFrame(c, &reply)
	}
	// stop must win before handing the successful net.Conn to a consumer whose
	// deferred mergedCancel runs immediately after DialContext returns (R2).
	detached := stop()
	if err != nil || !detached || ctx.Err() != nil || reply.Code != "" || reply.Op != "connected" {
		sc.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if reply.Code != "" {
			return nil, replyError(reply)
		}
		// A local IPC deadline can win the race with the context timer. Neither
		// that timeout nor a missing worker ACK is a remote supplier response.
		if !time.Now().Before(deadline) {
			return nil, context.DeadlineExceeded
		}
		return nil, &StageError{Stage: "control", Code: "worker_dial_failed"}
	}
	_ = c.SetDeadline(time.Time{})
	evidence := domain.SanitizeProbeDNSQueryEvidence(reply.Evidence)
	// A success may contain observed returns, but never a terminal failure.
	if evidence != nil {
		evidence.Stage, evidence.Code, evidence.Environment = "", "", false
	}
	return &ipcProxyConn{Conn: outbound.NewConn(sc, outbound.NewBase(outbound.BaseOption{Name: "probe-worker", Type: C.Direct})), stream: sc, evidence: evidence}, nil
}
func (s *Session) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	cs := make([]net.Conn, 0, len(s.streams))
	for c := range s.streams {
		cs = append(cs, c)
	}
	s.mu.Unlock()
	for _, c := range cs {
		c.Close()
	}
	// Cleanup is owned by the generation, not the caller's admission timeout.
	// Keep the slot until the complete Close exchange (or generation exit), so
	// at most maxSessions asynchronous cleanups can exist. Cancellation need not
	// wait behind another lease's control RPC and cannot abandon this child.
	go func() {
		defer close(s.closeDone)
		defer s.release()
		reply, err := s.lease.generation.call(context.Background(), message{Op: "close", Session: s.id})
		if err != nil && reply.Code == "" {
			<-s.lease.generation.done
		}
		s.lease.mu.Lock()
		delete(s.lease.sessions, s)
		s.lease.mu.Unlock()
	}()
	return nil
}

// CloseAndWait joins the generation-owned close ACK (or worker exit). The node
// scheduler must retain its slot until this returns, including on cancellation.
func (s *Session) CloseAndWait() error {
	err := s.Close()
	<-s.closeDone
	return err
}

type ipcProxyConn struct {
	C.Conn
	stream   *sessionConn
	evidence *domain.ProbeDNSQueryEvidence
}

// DNSQueryEvidence belongs to this exact connected stream, not its session or
// the next HTTP request to reuse it. No last-query state is stored on Session.
func (c *ipcProxyConn) DNSQueryEvidence() *domain.ProbeDNSQueryEvidence {
	return domain.SanitizeProbeDNSQueryEvidence(c.evidence)
}

func (c *ipcProxyConn) CloseWrite() error { return c.stream.CloseWrite() }

type sessionConn struct {
	net.Conn
	session *Session
	id      string
	once    sync.Once
}

func (c *sessionConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() {
		c.session.mu.Lock()
		delete(c.session.streams, c.Conn)
		closed := c.session.closed
		c.session.mu.Unlock()
		if !closed {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_, _ = c.session.lease.generation.call(ctx, message{Op: "close-stream", Session: c.session.id, Stream: c.id})
		}
	})
	return err
}
func (c *sessionConn) CloseWrite() error {
	if cw, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	return errors.New("half_close_unsupported")
}
