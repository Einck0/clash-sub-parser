package probe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsruntime"
	"clash-sub-parser/internal/probe/iprisk"
	"clash-sub-parser/internal/probe/platform"
	"clash-sub-parser/internal/probe/queue"
)

// Use real HTTP/1 keepalive pools, with all original origins sent to one owned
// loopback peer. The shared slots model worker streams; Close, not EOF/body
// completion, releases a slot. This makes retention visible without waiting for
// a production idle timeout or making any supplier request.
type taskIdleTransport struct {
	base   *http.Transport
	slots  *taskSlotPool
	dialMu sync.Mutex
	closed bool
}

// HTTP CloseIdleConnections cancels unused background dials without joining
// them. Track reservations until their DialContext failure or actual Conn.Close,
// and wake on ownership changes rather than sampling immediately after cleanup.
type taskSlotPool struct {
	mu         sync.Mutex
	used       int
	limit      int
	peak       int
	rejected   int
	firstError error
	changed    chan struct{}
}

func newTaskSlotPool(limit int) *taskSlotPool {
	return &taskSlotPool{limit: limit, changed: make(chan struct{})}
}

func (p *taskSlotPool) acquire() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.used >= p.limit {
		p.rejected++
		return errors.New("controlled stream capacity full")
	}
	p.used++
	if p.used > p.peak {
		p.peak = p.used
	}
	close(p.changed)
	p.changed = make(chan struct{})
	return nil
}

func (p *taskSlotPool) release() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.used--
	close(p.changed)
	p.changed = make(chan struct{})
}

func (p *taskSlotPool) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.used
}

func (p *taskSlotPool) recordError(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.firstError == nil {
		p.firstError = err
	}
}

func (p *taskSlotPool) diagnostic() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return fmt.Sprintf("used=%d peak=%d limit=%d rejected=%d first_transport_error=%v", p.used, p.peak, p.limit, p.rejected, p.firstError)
}

func (p *taskSlotPool) wait(ctx context.Context, want int) error {
	for {
		p.mu.Lock()
		used, changed := p.used, p.changed
		p.mu.Unlock()
		if used == want {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return fmt.Errorf("stream slots=%d want=%d: %w", p.count(), want, ctx.Err())
		}
	}
}

func (t *taskIdleTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	copy := req.Clone(req.Context())
	u := *req.URL
	u.Scheme = "http"
	copy.URL = &u
	resp, err := t.base.RoundTrip(copy)
	if err != nil {
		t.slots.recordError(err)
	}
	if resp != nil {
		resp.Request = req
	}
	return resp, err
}
func (t *taskIdleTransport) CloseIdleConnections() { t.base.CloseIdleConnections() }

type taskSlotConn struct {
	net.Conn
	slots        *taskSlotPool
	sessionSlots *taskSlotPool
	once         sync.Once
}

func (c *taskSlotConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() {
		c.slots.release()
		if c.sessionSlots != nil {
			c.sessionSlots.release()
		}
	})
	return err
}

func taskLoopbackDialer(address string, slots *taskSlotPool, dials, cleanups *atomic.Int32) NodeDialer {
	return func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
		dials.Add(1)
		sessionSlots := newTaskSlotPool(slots.limit)
		transport := &taskIdleTransport{slots: slots}
		transport.base = &http.Transport{
			IdleConnTimeout: time.Hour, MaxIdleConnsPerHost: 5,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				// Linearize callback admission with this session's cleanup. A
				// late HTTP dial must not reserve a new slot after final cleanup;
				// already admitted dials remain counted until they really exit.
				transport.dialMu.Lock()
				if transport.closed {
					transport.dialMu.Unlock()
					return nil, net.ErrClosed
				}
				err := slots.acquire()
				if err == nil {
					if err = sessionSlots.acquire(); err != nil {
						slots.release()
					}
				}
				transport.dialMu.Unlock()
				if err != nil {
					return nil, err
				}
				c, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
				if err != nil {
					slots.release()
					sessionSlots.release()
					return nil, err
				}
				// Success racing cancellation still transfers the counted conn
				// to net/http. Only its actual Close releases the reservation.
				return &taskSlotConn{Conn: c, slots: slots, sessionSlots: sessionSlots}, nil
			},
		}
		return &http.Client{Transport: transport}, func() error {
			transport.dialMu.Lock()
			transport.closed = true
			transport.dialMu.Unlock()
			cleanups.Add(1)
			// All children have joined before the node releases its slot. Check
			// task idle cleanup BEFORE final session cleanup can hide retained
			// pools. Allow already-admitted background dials to finish closing;
			// cancellation of the session itself is not proof of Conn.Close.
			drainCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			drainErr := sessionSlots.wait(drainCtx, 0)
			transport.CloseIdleConnections()
			if drainErr != nil {
				return fmt.Errorf("node %s retained task streams before session cleanup (%s): %w", node.LogicalID, slots.diagnostic(), drainErr)
			}
			return nil
		}, nil
	}
}

// Reproduce the ownership race deterministically: the TCP dial has succeeded,
// but net/http receives it only after request cancellation and idle cleanup.
// Cleanup is not a join, and the slot must remain counted until Transport closes
// that late successful connection. This is the timing the old len(channel)
// assertion could sample after all runner cleanup callbacks had returned.
func TestTaskIdleFixtureCountsLateDialUntilTransportClose(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	slots := newTaskSlotPool(1)
	entered, cancelled, returnDial := make(chan struct{}), make(chan struct{}), make(chan struct{})
	releaseDial := sync.OnceFunc(func() { close(returnDial) })
	defer releaseDial()
	transport := &http.Transport{DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
		if err := slots.acquire(); err != nil {
			return nil, err
		}
		c, err := (&net.Dialer{}).DialContext(dialCtx, "tcp", server.Listener.Addr().String())
		if err != nil {
			slots.release()
			return nil, err
		}
		close(entered)
		select {
		case <-dialCtx.Done():
			close(cancelled)
		case <-ctx.Done():
		}
		select {
		case <-returnDial:
		case <-ctx.Done():
		}
		return &taskSlotConn{Conn: c, slots: slots}, nil
	}}
	defer transport.CloseIdleConnections()
	requestCtx, stopRequest := context.WithCancel(ctx)
	defer stopRequest()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		resp, err := (&http.Client{Transport: transport}).Do(req)
		if resp != nil {
			resp.Body.Close()
		}
		result <- err
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("controlled dial did not establish loopback connection")
	}
	stopRequest()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("request cancellation=%v", err)
		}
	case <-ctx.Done():
		t.Fatal("cancelled request did not return")
	}
	transport.CloseIdleConnections()
	select {
	case <-cancelled:
	case <-ctx.Done():
		t.Fatal("idle cleanup did not cancel unused dial")
	}
	if slots.count() != 1 {
		t.Fatal("cleanup prematurely released a still-owned successful connection")
	}
	releaseDial()
	if err := slots.wait(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 0 {
		t.Fatal("cancelled request unexpectedly reached the HTTP handler")
	}
}

type taskPublicSettings struct {
	domain.IPRiskProviderSettingsRepository
}

func (taskPublicSettings) Get(context.Context, string, string) (*domain.IPRiskProviderSettings, error) {
	s := iprisk.PublicScamalyticsSettings()
	return &s, nil
}

type taskRiskRows struct {
	domain.IPRiskObservationRepository
	mu   sync.Mutex
	rows []domain.IPRiskObservation
}

func (r *taskRiskRows) Create(_ context.Context, row *domain.IPRiskObservation) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows = append(r.rows, *row)
	return nil
}

func TestRunnerCompletedTasksReleaseIdleStreamsBeforeLaterRisk(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var riskRequests, speedRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/generate_204":
			w.WriteHeader(http.StatusNoContent)
		case r.Host == "api.ip.sb":
			_, _ = io.WriteString(w, `{"ip":"192.0.2.1","country_code":"US"}`)
		case r.Host == "scamalytics.com":
			riskRequests.Add(1)
			_, _ = io.WriteString(w, "<h1>192.0.2.1 Fraud Risk</h1><pre>\n\"ip\":\"192.0.2.1\",\n\"score\":\"7\",\n</pre>")
		case r.URL.Path == "/__down":
			speedRequests.Add(1)
			_, _ = io.WriteString(w, strings.Repeat("x", 64))
		default:
			_, _ = io.WriteString(w, `{"country":"US"}`)
		}
	}))
	defer server.Close()
	const nodeCount = 13
	nodes := &memoryNodeRepo{}
	for i := 0; i < nodeCount; i++ {
		nodes.nodes = append(nodes.nodes, domain.Node{LogicalID: fmt.Sprintf("node_%016x", i+1), Protocol: domain.ProtocolHTTP, Active: true, ConnectionRevision: 1})
	}
	runs := &memoryRuns{items: map[string]domain.ProbeRun{}}
	observations := newMemoryObsRepo()
	riskRows := &taskRiskRows{}
	const nodeConcurrency = 4
	scheduler, err := queue.NewScheduler(queue.Config{Concurrency: nodeConcurrency})
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.Close()
	// Bound simultaneous node plans using the worker's finite HTTP-chain
	// envelope (baseline, geo, media/AI fanout, risk and speed), including
	// connection-close/dial overlap. This is independent of total run nodes.
	// Per-session drain below still catches retained task pools before final
	// cleanup, rather than relying on an undersized global pool to fail first.
	slots := newTaskSlotPool(nodeConcurrency * dnsruntime.StreamsPerNode)
	defer func() { t.Logf("controlled streams: %s", slots.diagnostic()) }()
	var dials, cleanups atomic.Int32
	runner := NewDefaultRunner(nodes, observations, scheduler, runs,
		WithNodeDialer(taskLoopbackDialer(server.Listener.Addr().String(), slots, &dials, &cleanups)),
		WithIPRiskRuntime(iprisk.NewPublicRegistry(), nil, &requestBudgetFixture{}),
		WithIPRiskProviderSettingsRepository(taskPublicSettings{}), WithIPRiskObservationRepository(riskRows),
		WithSpeedBudget(64, time.Second))
	run := &domain.ProbeRun{ID: "mixed-idle-retention", State: domain.ProbeRunStateQueued, CreatedAt: time.Now().UTC(), DeadlineAt: time.Now().Add(15 * time.Second)}
	if err := runs.Create(ctx, run); err != nil {
		t.Fatal(err)
	}
	kinds := []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindGeo, domain.ProbeKindAI, domain.ProbeKindStreaming, domain.ProbeKindIPRisk, domain.ProbeKindSpeed}
	if err := runner.Run(ctx, run, nil, kinds); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, nodeCount)
	for _, node := range nodes.nodes {
		ids = append(ids, node.LogicalID)
	}
	rows, err := observations.ListLatestByNodes(ctx, ids, kinds)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		for _, kind := range kinds {
			obs, ok := rows[id][kind]
			if !ok || obs.Attempt == nil || !obs.Attempt.Executed {
				t.Fatalf("%s/%s did not execute", id, kind)
			}
			if kind == domain.ProbeKindBaseline && obs.Verdict != domain.VerdictAvailable {
				t.Fatalf("fresh baseline gate failed: %+v", obs)
			}
			if kind == domain.ProbeKindIPRisk && (obs.Verdict != domain.VerdictAvailable || obs.RiskScore != "7") {
				t.Fatalf("idle pools crowded successful risk: %+v", obs)
			}
			wire, err := json.Marshal(obs.Attempt.Responses)
			if err != nil {
				t.Fatal(err)
			}
			var responses []platform.ResponseEvidence
			if err := json.Unmarshal(wire, &responses); err != nil {
				t.Fatal(err)
			}
			if len(responses) == 0 {
				t.Fatalf("missing responses for %s/%s", id, kind)
			}
			for _, response := range responses {
				if response.Status == 0 {
					t.Fatalf("local transport lost request for %s/%s: %+v (%s)", id, kind, response, slots.diagnostic())
				}
			}
		}
	}
	if err := slots.wait(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if riskRequests.Load() != nodeCount || speedRequests.Load() != nodeCount || dials.Load() != nodeCount || cleanups.Load() != nodeCount || slots.count() != 0 {
		t.Fatalf("risk=%d speed=%d sessions=%d cleanups=%d remaining slots=%d", riskRequests.Load(), speedRequests.Load(), dials.Load(), cleanups.Load(), slots.count())
	}
	riskRows.mu.Lock()
	defer riskRows.mu.Unlock()
	if len(riskRows.rows) != nodeCount {
		t.Fatalf("canonical risk rows=%d", len(riskRows.rows))
	}
	for _, row := range riskRows.rows {
		if row.Provider != "scamalytics" || row.ProviderSchemaVersion != iprisk.PublicScamalyticsSchema || row.Score == nil || *row.Score != 7 {
			t.Fatalf("wrong public risk provenance: %+v", row)
		}
	}
}

func TestRunnerTaskIdleCleanupPreservesInflightSibling(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	entered, respond := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/generate_204" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		close(entered)
		select {
		case <-respond:
			_, _ = io.WriteString(w, `{"ip":"192.0.2.1","country_code":"US"}`)
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	release := sync.OnceFunc(func() { close(respond) })
	defer release()
	node := domain.Node{LogicalID: "inflight-sibling", Protocol: domain.ProtocolHTTP, Active: true, ConnectionRevision: 1}
	nodes := &memoryNodeRepo{nodes: []domain.Node{node}}
	var dials, cleanups atomic.Int32
	slots := newTaskSlotPool(4)
	runner := NewDefaultRunner(nodes, newMemoryObsRepo(), nil, &memoryRuns{items: map[string]domain.ProbeRun{}}, WithNodeDialer(taskLoopbackDialer(server.Listener.Addr().String(), slots, &dials, &cleanups)))
	pool := newNodeSessionPool(ctx)
	defer pool.closeAll()
	session := pool.sessionFor(node)
	// The node owns this session until its complete plan finishes.
	run := &domain.ProbeRun{ID: "inflight-idle-cleanup", CreatedAt: time.Now().UTC()}
	geoDone := make(chan error, 1)
	go func() {
		verdict, err := runner.executeTaskWithVerdict(ctx, run, node, domain.ProbeKindGeo, session)
		if err == nil && verdict != domain.VerdictAvailable {
			err = fmt.Errorf("geo sibling verdict=%s", verdict)
		}
		geoDone <- err
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if verdict, err := runner.executeTaskWithVerdict(ctx, run, node, domain.ProbeKindBaseline, session); err != nil || verdict != domain.VerdictAvailable {
		t.Fatalf("baseline=%s err=%v", verdict, err)
	}
	if err := slots.wait(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if slots.count() != 1 || cleanups.Load() != 0 || dials.Load() != 1 {
		t.Fatalf("idle baseline retained or active sibling closed: slots=%d cleanups=%d dials=%d", slots.count(), cleanups.Load(), dials.Load())
	}
	release()
	select {
	case err := <-geoDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := slots.wait(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if slots.count() != 0 || cleanups.Load() != 0 {
		t.Fatal("completed sibling retained idle stream or closed retained session")
	}
	if err := session.close(); err != nil {
		t.Fatal(err)
	}
	if cleanups.Load() != 1 {
		t.Fatalf("session cleanup=%d", cleanups.Load())
	}
}
