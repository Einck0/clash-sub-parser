package dnsruntime

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsplan"
)

func managerFixture(t *testing.T) (*Manager, SnapshotLoader, *atomic.Int64, *atomic.Int32) {
	t.Helper()
	f := startDNS(t, "udp", nil, false)
	var revision atomic.Int64
	revision.Store(1)
	var starts atomic.Int32
	m := NewManager(LaunchOptions{})
	m.start = func(ctx context.Context, p dnsplan.Plan, o LaunchOptions) (*Generation, error) {
		starts.Add(1)
		diagnostics := &workerDiagnostics{}
		o.output = diagnostics
		o.onExit = diagnostics.exitedWith
		// Register the assertion before manager cleanup, which runs first (LIFO).
		// Each launched generation is explicitly joined by test cleanup below.
		g, err := Start(ctx, p, o)
		if err != nil {
			assertWorkerDiagnostics(t, diagnostics)
			return nil, err
		}
		t.Cleanup(func() { _ = g.Close(); assertWorkerDiagnostics(t, diagnostics) })
		return g, nil
	}
	load := func(ctx context.Context) (Snapshot, error) {
		p := dnsplan.Compile(domain.DNSSettings{Source: "saved", Enabled: true, Revision: revision.Load(), RawYAML: fmt.Sprintf("nameserver: [%q]\ndefault-nameserver: [%q]\n", f.url, f.url)}, dnsplan.Options{})
		return Snapshot{Plan: p, Egress: EgressPolicy{AllowedDNS: []netip.AddrPort{f.ap}}}, ctx.Err()
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := m.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	return m, load, &revision, &starts
}
func waitManager(t *testing.T, m *Manager, predicate func() bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		m.mu.Lock()
		ok := predicate()
		changed := m.changed
		m.mu.Unlock()
		if ok {
			return
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal("manager state wait timed out")
		}
	}
}
func TestManagerSharesRunLeasesAndCoalescesWaitingRevision(t *testing.T) {
	m, load, rev, starts := managerFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	a, err := m.Acquire(ctx, load)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := m.Acquire(ctx, load)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if starts.Load() != 1 || a.Status.Generation == nil || *a.Status.Generation != *b.Status.Generation {
		t.Fatal("same snapshot did not share worker")
	}
	snapshot, _ := load(ctx)
	if m.StatusForPlan(snapshot.Plan).State != "ready" {
		t.Fatal("live matching generation is not ready")
	}
	changedPlan := snapshot.Plan
	changedPlan.Status.Fingerprint = "different-trusted-system-snapshot"
	if m.StatusForPlan(changedPlan).State == "ready" {
		t.Fatal("same saved revision certified a different system snapshot")
	}
	rev.Store(2)
	c, err := m.Acquire(ctx, load)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if starts.Load() != 2 || *a.Status.Generation == *c.Status.Generation {
		t.Fatal("different revisions share DNS globals")
	}
	// Retiring forbids NEW leases but the existing lease can still open a node.
	node, _ := httpNode(t)
	session, err := a.OpenSession(ctx, node)
	if err != nil {
		t.Fatal(err)
	}
	getThrough(t, session)
	rev.Store(3)
	type outcome struct {
		lease *RunLease
		err   error
	}
	got := make(chan outcome, 1)
	go func() { l, e := m.Acquire(ctx, load); got <- outcome{l, e} }()
	waitManager(t, m, func() bool { return m.waiting["saved/3"] > 0 })
	m.mu.Lock()
	live := len(m.entries)
	m.mu.Unlock()
	if live != 2 || starts.Load() != 2 {
		t.Fatalf("third worker admitted: reservations=%d starts=%d", live, starts.Load())
	}
	rev.Store(4)
	_ = a.Close()
	if starts.Load() != 2 {
		t.Fatal("one reference release reaped another run's worker")
	}
	_ = b.Close()
	var d *RunLease
	select {
	case result := <-got:
		if result.err != nil {
			t.Fatal(result.err)
		}
		d = result.lease
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	defer d.Close()
	if d.Status.SettingsRevision != 4 || starts.Load() != 3 {
		t.Fatal("waiting revision was not coalesced to current saved settings")
	}
	_ = c.Close()
	_ = d.Close()
	waitManager(t, m, func() bool { return len(m.entries) == 0 })
	snapshot, _ = load(ctx)
	if m.Status(snapshot.Plan.Evidence(false)).State != "not_started" {
		t.Fatal("exited generation still ready")
	}
}
func TestManagerWaitCancellationAndShutdown(t *testing.T) {
	m, load, rev, starts := managerFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	a, err := m.Acquire(ctx, load)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	rev.Store(2)
	b, err := m.Acquire(ctx, load)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	rev.Store(3)
	waitCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { _, err := m.Acquire(waitCtx, load); done <- err }()
	waitManager(t, m, func() bool { return m.waiting["saved/3"] > 0 })
	snapshot, _ := load(ctx)
	if m.Status(snapshot.Plan.Evidence(false)).State != "pending" {
		t.Fatal("waiting not represented")
	}
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if starts.Load() != 2 {
		t.Fatal("cancelled admission started a third worker")
	}
	if err := m.Close(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-a.entry.generation.Done():
	default:
		t.Fatal("shutdown did not reap first worker")
	}
	select {
	case <-b.entry.generation.Done():
	default:
		t.Fatal("shutdown did not reap second worker")
	}
	if _, err := m.Acquire(ctx, load); err == nil {
		t.Fatal("closed manager reopened")
	}
}
func TestManagerInitializationFailureMemoAndBuildingCap(t *testing.T) {
	m := NewManager(LaunchOptions{})
	defer m.Close(context.Background())
	var starts atomic.Int32
	m.start = func(context.Context, dnsplan.Plan, LaunchOptions) (*Generation, error) {
		starts.Add(1)
		return nil, errors.New("synthetic secret must not escape")
	}
	var rev int64 = 1
	load := func(context.Context) (Snapshot, error) {
		s := domain.DefaultDNSSettings()
		s.Source = "saved"
		s.Revision = rev
		s.Enabled = false
		return Snapshot{Plan: dnsplan.Compile(s, dnsplan.Options{})}, nil
	}
	for i := 0; i < 4; i++ {
		_, err := m.Acquire(context.Background(), load)
		if err == nil || err.Error() != "dns_runtime_unavailable" {
			t.Fatalf("unsafe/missing initialization failure: %v", err)
		}
	}
	if starts.Load() != 1 {
		t.Fatal("initialization failure storm")
	}
	failedSnapshot, _ := load(context.Background())
	if m.StatusForPlan(failedSnapshot.Plan).State != "unavailable" {
		t.Fatal("failed initialization reported as runnable")
	}
	rev++
	_, _ = m.Acquire(context.Background(), load)
	if starts.Load() != 2 {
		t.Fatal("new revision did not bypass old failure memo")
	}

	m2 := NewManager(LaunchOptions{})
	defer m2.Close(context.Background())
	entered := make(chan struct{}, 3)
	m2.start = func(ctx context.Context, _ dnsplan.Plan, _ LaunchOptions) (*Generation, error) {
		entered <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	var current atomic.Int64
	current.Store(1)
	dynamic := func(ctx context.Context) (Snapshot, error) {
		s := domain.DefaultDNSSettings()
		s.Source = "saved"
		s.Revision = current.Load()
		s.Enabled = false
		return Snapshot{Plan: dnsplan.Compile(s, dnsplan.Options{})}, ctx.Err()
	}
	done := make(chan error, 3)
	for i := int64(1); i <= 2; i++ {
		current.Store(i)
		go func() { _, e := m2.Acquire(context.Background(), dynamic); done <- e }()
		<-entered
	}
	current.Store(3)
	go func() { _, e := m2.Acquire(context.Background(), dynamic); done <- e }()
	waitManager(t, m2, func() bool { return m2.waiting["saved/3"] > 0 })
	select {
	case <-entered:
		t.Fatal("building workers did not consume capacity")
	default:
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m2.Close(ctx); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := <-done; err == nil {
			t.Fatal("shutdown admission succeeded")
		}
	}
}
