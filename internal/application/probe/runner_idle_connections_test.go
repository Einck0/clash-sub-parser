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
	"clash-sub-parser/internal/probe/iprisk"
	"clash-sub-parser/internal/probe/platform"
	"clash-sub-parser/internal/probe/queue"
)

// Use real HTTP/1 keepalive pools, with all original origins sent to one owned
// loopback peer. The shared slots model worker streams; Close, not EOF/body
// completion, releases a slot. This makes retention visible without waiting for
// a production idle timeout or making any supplier request.
type taskIdleTransport struct{ base *http.Transport }

func (t *taskIdleTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	copy := req.Clone(req.Context())
	u := *req.URL
	u.Scheme = "http"
	copy.URL = &u
	resp, err := t.base.RoundTrip(copy)
	if resp != nil {
		resp.Request = req
	}
	return resp, err
}
func (t *taskIdleTransport) CloseIdleConnections() { t.base.CloseIdleConnections() }

type taskSlotConn struct {
	net.Conn
	slots chan struct{}
	once  sync.Once
}

func (c *taskSlotConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() { <-c.slots })
	return err
}

func taskLoopbackDialer(address string, slots chan struct{}, dials, cleanups *atomic.Int32) NodeDialer {
	return func(context.Context, domain.Node) (*http.Client, func() error, error) {
		dials.Add(1)
		transport := &taskIdleTransport{base: &http.Transport{
			IdleConnTimeout: time.Hour, MaxIdleConnsPerHost: 5,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				select {
				case slots <- struct{}{}:
				default:
					return nil, errors.New("controlled stream capacity full")
				}
				c, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
				if err != nil {
					<-slots
					return nil, err
				}
				return &taskSlotConn{Conn: c, slots: slots}, nil
			},
		}}
		return &http.Client{Transport: transport}, func() error {
			cleanups.Add(1)
			transport.CloseIdleConnections()
			return nil
		}, nil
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
	scheduler, err := queue.NewScheduler(queue.Config{Concurrency: 4, NodeTTL: time.Nanosecond})
	if err != nil {
		t.Fatal(err)
	}
	defer scheduler.Close()
	// Exactly baseline+geo for all 13 nodes fill this smaller shared fixture.
	// Media is serial by task, so genuine in-flight fanout fits. Sessions stay
	// retained until speed: before the fix their completed pools cannot free
	// slots for the new risk origin, independent of the media execution order.
	slots := make(chan struct{}, 2*nodeCount)
	var dials, cleanups atomic.Int32
	runner := NewDefaultRunner(nodes, observations, scheduler, runs,
		WithNodeDialer(taskLoopbackDialer(server.Listener.Addr().String(), slots, &dials, &cleanups)),
		WithStageConcurrency(StageConcurrency{Alive: 1, Media: 1, Speed: 1}),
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
					t.Fatalf("local capacity lost request for %s/%s: %+v", id, kind, response)
				}
			}
		}
	}
	if riskRequests.Load() != nodeCount || speedRequests.Load() != nodeCount || dials.Load() != nodeCount || cleanups.Load() != nodeCount || len(slots) != 0 {
		t.Fatalf("risk=%d speed=%d sessions=%d cleanups=%d remaining slots=%d", riskRequests.Load(), speedRequests.Load(), dials.Load(), cleanups.Load(), len(slots))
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
	slots := make(chan struct{}, 4)
	runner := NewDefaultRunner(nodes, newMemoryObsRepo(), nil, &memoryRuns{items: map[string]domain.ProbeRun{}}, WithNodeDialer(taskLoopbackDialer(server.Listener.Addr().String(), slots, &dials, &cleanups)))
	pool := newNodeSessionPool(ctx)
	defer pool.closeAll()
	session := pool.sessionFor(node)
	session.retain(3) // baseline + geo + later speed retain the same session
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
	if len(slots) != 1 || cleanups.Load() != 0 || dials.Load() != 1 {
		t.Fatalf("idle baseline retained or active sibling closed: slots=%d cleanups=%d dials=%d", len(slots), cleanups.Load(), dials.Load())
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
	if len(slots) != 0 || cleanups.Load() != 0 {
		t.Fatal("completed sibling retained idle stream or closed retained session")
	}
	session.release(3)
	if cleanups.Load() != 1 {
		t.Fatalf("session cleanup=%d", cleanups.Load())
	}
}
