package probe

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsruntime"
	"clash-sub-parser/internal/probe/profiles"
	"clash-sub-parser/internal/probe/queue"
	D "github.com/miekg/dns"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == dnsruntime.WorkerCommand {
		os.Exit(dnsruntime.ServeInherited())
	}
	os.Exit(m.Run())
}

type runnerDNSRepo struct {
	mu       sync.Mutex
	settings domain.DNSSettings
	err      error
	reads    int
}

func (r *runnerDNSRepo) Get(context.Context) (*domain.DNSSettings, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reads++
	s := r.settings
	return &s, r.err
}
func (r *runnerDNSRepo) Update(context.Context, *domain.DNSSettings, int64) error { return nil }

// Real Service and PeriodicCoordinator both consume the SAME DefaultRunner;
// network peers are loopback-only DNS and HTTP CONNECT fixtures, not providers.
func TestDNSRuntimeManualAndPeriodicConsumeSavedRevision(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	var queries atomic.Int32
	packet, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &D.Server{PacketConn: packet, Handler: D.HandlerFunc(func(w D.ResponseWriter, r *D.Msg) {
		msg := new(D.Msg)
		msg.SetReply(r)
		for _, q := range r.Question {
			if q.Name != "proxy.node.test." {
				msg.Rcode = D.RcodeRefused
				continue
			}
			queries.Add(1)
			if q.Qtype == D.TypeA {
				msg.Answer = append(msg.Answer, &D.A{Hdr: D.RR_Header{Name: q.Name, Rrtype: D.TypeA, Class: D.ClassINET, Ttl: 1}, A: net.ParseIP("127.0.0.1")})
			}
		}
		_ = w.WriteMsg(msg)
	})}
	go func() { _ = server.ActivateAndServe() }()
	defer server.Shutdown()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var accepted atomic.Int32
	requestEntered, respond := make(chan struct{}), make(chan struct{})
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				r := bufio.NewReader(c)
				request, e := http.ReadRequest(r)
				if e != nil || request.Method != "CONNECT" {
					return
				}
				request.Body.Close()
				_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
				request, e = http.ReadRequest(r)
				if e != nil {
					return
				}
				request.Body.Close()
				if accepted.Add(1) == 1 {
					close(requestEntered)
					select {
					case <-respond:
					case <-ctx.Done():
						return
					}
				}
				_, _ = io.WriteString(c, "HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n")
			}()
		}
	}()
	node := domain.Node{LogicalID: "dns-node", Protocol: domain.ProtocolHTTP, Server: "proxy.node.test", Port: int(netip.MustParseAddrPort(ln.Addr().String()).Port()), Active: true, ConnectionRevision: 1}
	wgNode := domain.Node{LogicalID: "dns-role-unavailable-node", Protocol: domain.ProtocolWireGuard, Server: "127.0.0.1", Port: 9, Active: true, ConnectionRevision: 1, Credentials: domain.InboundProtocolCredential{LocalAddress: []string{"10.254.0.2/32"}, PrivateKey: "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=", PublicKey: "AgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgI="}}
	nodes := &memoryNodeRepo{nodes: []domain.Node{node, wgNode}}
	observations := newMemoryObsRepo()
	runs := &memoryRuns{items: map[string]domain.ProbeRun{}}
	sched, err := queue.NewScheduler(queue.Config{Concurrency: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer sched.Drain(context.Background())
	manager := dnsruntime.NewManager(dnsruntime.LaunchOptions{})
	defer manager.Close(context.Background())
	dir := t.TempDir()
	resolv, hosts := filepath.Join(dir, "resolv"), filepath.Join(dir, "hosts")
	if err := os.WriteFile(resolv, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hosts, nil, 0600); err != nil {
		t.Fatal(err)
	}
	repo := &runnerDNSRepo{settings: domain.DNSSettings{Source: "saved", Enabled: true, Revision: 1, RawYAML: fmt.Sprintf("nameserver: ['https://unselected.invalid/dns-query#NamedClientRoute']\nproxy-server-nameserver: ['udp://%s#DIRECT']\ndefault-nameserver: ['udp://%s#DIRECT']\n", packet.LocalAddr(), packet.LocalAddr())}}
	cfg := dnsruntime.SnapshotConfig{ResolvPath: resolv, HostsPath: hosts, Egress: dnsruntime.EgressPolicy{AllowedDNS: []netip.AddrPort{netip.MustParseAddrPort(packet.LocalAddr().String())}}}
	runner := NewDefaultRunner(nodes, observations, sched, runs, WithDNSRuntime(manager, cfg.Loader(repo)))
	service := NewService(runs, WithRunner(runner), WithNodeRepository(nodes), WithObservationRepository(observations), WithScheduler(sched))
	defer service.Shutdown(context.Background())
	manual := &domain.ProbeRun{ID: "manual-dns", State: domain.ProbeRunStateQueued, DeadlineAt: time.Now().Add(time.Minute)}
	if err := runs.Create(ctx, manual); err != nil {
		t.Fatal(err)
	}
	manualDone := make(chan error, 1)
	go func() {
		manualDone <- service.TriggerRun(ctx, manual.ID, []string{node.LogicalID, wgNode.LogicalID}, []domain.ProbeKind{domain.ProbeKindBaseline}, nil)
	}()
	select {
	case <-requestEntered:
	case err := <-manualDone:
		t.Fatalf("manual run stopped before reaching controlled proxy: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if manager.Status(domain.ProbeDNSStatus{State: "not_started", Source: "saved", SettingsRevision: 1}).State != "ready" {
		t.Fatal("executing run has no live generation evidence")
	}
	repo.mu.Lock()
	repo.settings.Revision = 2
	repo.mu.Unlock()
	if manager.Status(domain.ProbeDNSStatus{State: "not_started", Source: "saved", SettingsRevision: 2}).State != "not_started" {
		t.Fatal("saving newer revision fabricated runtime readiness")
	}
	close(respond)
	if err := <-manualDone; err != nil {
		t.Fatal(err)
	}
	first := latestDNSObservation(t, observations, node.LogicalID)
	if first.Verdict != domain.VerdictAvailable || first.Attempt == nil || !first.Attempt.Executed || first.Attempt.DNS == nil || first.Attempt.DNS.SettingsRevision != 1 || first.Attempt.DNS.Generation == "" {
		t.Fatalf("manual did not execute worker snapshot: %+v", first)
	}
	assertUnavailableRole := func(expectedRevision int64) {
		t.Helper()
		obs := latestDNSObservation(t, observations, wgNode.LogicalID)
		if obs.Verdict != domain.VerdictError || obs.Attempt == nil || obs.Attempt.Category != "environment" || obs.Attempt.DNSQuery == nil || obs.Attempt.DNSQuery.Code != "dns_role_unavailable" || obs.Attempt.DNS == nil || obs.Attempt.DNS.SettingsRevision != expectedRevision {
			t.Fatalf("per-item role failure was lost or changed run admission: %+v", obs)
		}
		if health, latency := domain.EvaluateBaselineHealth(&obs, 1, time.Now(), time.Hour); health != domain.BaselineUnknown || latency {
			t.Fatalf("unavailable role fabricated connectivity: %s latency=%t", health, latency)
		}
	}
	assertUnavailableRole(1)
	now := time.Now().UTC()
	schedules := newMemoryScheduleRepo(domain.ProbeSchedule{Enabled: true, KindIntervalsSeconds: testKindIntervals(300), NextDueAt: &now, Generation: 1, Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}})
	coordinator := NewPeriodicCoordinator(schedules, nodes, runs, runner)
	if err := coordinator.TriggerWindow(); err != nil {
		t.Fatal(err)
	}
	second := latestDNSObservation(t, observations, node.LogicalID)
	if second.Attempt == nil || second.Attempt.DNS == nil || second.Attempt.DNS.SettingsRevision != 2 || second.Attempt.DNS.Generation == first.Attempt.DNS.Generation || second.Verdict != domain.VerdictAvailable {
		t.Fatalf("periodic did not consume new settings: %+v", second)
	}
	assertUnavailableRole(2)
	if accepted.Load() != 2 || queries.Load() < 2 {
		t.Fatal("run did not use actual DNS and proxy sockets")
	}

	// A saved unsupported document does not become a bad-node result and does
	// not silently reuse the earlier worker's DNS plan.
	repo.mu.Lock()
	repo.settings.Revision = 3
	repo.settings.RawYAML = "respect-rules: true\nnameserver: ['https://invalid.example/dns-query']\n"
	repo.mu.Unlock()
	rejected := &domain.ProbeRun{ID: "invalid-dns", State: domain.ProbeRunStateQueued, DeadlineAt: time.Now().Add(time.Minute)}
	_ = runs.Create(ctx, rejected)
	if err := service.TriggerRun(ctx, rejected.ID, []string{node.LogicalID}, []domain.ProbeKind{domain.ProbeKindBaseline}, nil); err == nil {
		t.Fatal("unsupported configuration executed")
	}
	failed := latestDNSObservation(t, observations, node.LogicalID)
	if failed.Verdict != domain.VerdictSkipped || failed.Attempt.Executed || failed.Attempt.DNS.SettingsRevision != 3 || accepted.Load() != 2 {
		t.Fatal("environment failure fabricated an executed observation")
	}
	if failed.Attempt.Profile != profiles.BaselineVersion || failed.Attempt.Source != "csp-runner" || failed.Attempt.ContractSource != "" {
		t.Fatalf("DNS prerequisite skip claims an executed contract: %+v", failed.Attempt)
	}
	health, _ := domain.EvaluateBaselineHealth(&failed, 1, time.Now(), time.Hour)
	if health != domain.BaselineUnknown {
		t.Fatal("DNS environment poisoned node health")
	}
	repo.mu.Lock()
	repo.err = errors.New("synthetic database secret")
	repo.mu.Unlock()
	readFailed := &domain.ProbeRun{ID: "read-failed-dns", State: domain.ProbeRunStateQueued, DeadlineAt: time.Now().Add(time.Minute)}
	_ = runs.Create(ctx, readFailed)
	if err := service.TriggerRun(ctx, readFailed.ID, []string{node.LogicalID}, []domain.ProbeKind{domain.ProbeKindBaseline}, nil); err == nil {
		t.Fatal("settings read failure fell back")
	}
	if latestDNSObservation(t, observations, node.LogicalID).Attempt.Reason != "dns_settings_unavailable" || accepted.Load() != 2 {
		t.Fatal("read failure escaped to transport")
	}
}
func latestDNSObservation(t *testing.T, repo *memoryObsRepo, node string) domain.ProbeObservation {
	t.Helper()
	m, err := repo.ListLatestByNodes(context.Background(), []string{node}, []domain.ProbeKind{domain.ProbeKindBaseline})
	if err != nil {
		t.Fatal(err)
	}
	return m[node][domain.ProbeKindBaseline]
}

func TestDNSRunnerExplicitDialerBypassesRuntimeAndSurvivesTimeoutOption(t *testing.T) {
	var calls atomic.Int32
	runner := NewDefaultRunner(nil, nil, nil, nil, WithNodeDialer(func(context.Context, domain.Node) (*http.Client, func() error, error) {
		calls.Add(1)
		return &http.Client{}, nil, nil
	}), WithTaskTimeout(time.Second))
	if runner.dialer == nil {
		t.Fatal("explicit substitute lost")
	}
	_, _, _ = runner.dialer(context.Background(), domain.Node{})
	if calls.Load() != 1 {
		t.Fatal("timeout option replaced explicit dialer")
	}
}
func TestServiceShutdownJoinsProducerPersistenceTail(t *testing.T) {
	runs := &memoryRuns{items: map[string]domain.ProbeRun{"shutdown-dns": {ID: "shutdown-dns", State: domain.ProbeRunStateQueued, DeadlineAt: time.Now().Add(time.Minute)}}}
	service := NewService(runs)
	entered, tail, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- service.Execute(context.Background(), "shutdown-dns", func(ctx context.Context) error {
			close(entered)
			<-ctx.Done()
			close(tail)
			<-release
			return ctx.Err()
		})
	}()
	<-entered
	stopCtx, stop := context.WithCancel(context.Background())
	stop()
	if err := service.Shutdown(stopCtx); err == nil {
		t.Fatal("shutdown claimed completed producer tail")
	}
	<-tail
	if _, _, err := service.admitExecution(context.Background(), "shutdown-dns"); err == nil {
		t.Fatal("shutdown reopened producer admission")
	}
	close(release)
	<-done
	if err := service.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
}
