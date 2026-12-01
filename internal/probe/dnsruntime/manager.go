package dnsruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsplan"
)

// Snapshot is private execution input, not a DTO. Plan and egress are frozen
// together before admission; API YAML never supplies deployment permissions.
type Snapshot struct {
	Plan   dnsplan.Plan
	Egress EgressPolicy
}
type SnapshotLoader func(context.Context) (Snapshot, error)

// AdmissionError is safe to persist. It describes infrastructure, not node health.
type AdmissionError struct {
	Code   string
	Status domain.ProbeDNSStatus
	Cause  *domain.ProbeDNSQueryEvidence
}

func (e *AdmissionError) Error() string { return e.Code }
func (e *AdmissionError) Unwrap() error {
	if e.Cause == nil {
		return nil
	}
	return (*StageError)(domain.SanitizeProbeDNSQueryEvidence(e.Cause))
}

// Manager owns all worker reservations, including workers still initializing or
// draining. A reservation is freed only after Start has failed/reaped or Close
// has returned. There is no validation-only process pool.
type Manager struct {
	mu             sync.Mutex
	ctx            context.Context
	cancel         context.CancelFunc
	closed         bool
	changed        chan struct{}
	entries        map[string]*managedGeneration
	waiting        map[string]int
	failures       map[string]initializationFailure
	latestRevision int64
	launch         LaunchOptions
	start          func(context.Context, dnsplan.Plan, LaunchOptions) (*Generation, error)
	backoff        time.Duration
}
type managedGeneration struct {
	key, id, state string
	fingerprint    string
	status         domain.ProbeDNSStatus
	generation     *Generation
	refs           int
}
type initializationFailure struct {
	cause       *domain.ProbeDNSQueryEvidence
	fingerprint string
	until       time.Time
	status      domain.ProbeDNSStatus
}

func NewManager(launch LaunchOptions) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{ctx: ctx, cancel: cancel, changed: make(chan struct{}), entries: map[string]*managedGeneration{}, waiting: map[string]int{}, failures: map[string]initializationFailure{}, launch: launch, start: Start, backoff: 5 * time.Second}
}
func (m *Manager) signalLocked() { close(m.changed); m.changed = make(chan struct{}) }
func snapshotKey(s Snapshot) string {
	b, _ := json.Marshal(struct {
		Plan   dnsplan.Plan
		Egress EgressPolicy
	}{s.Plan, s.Egress})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
func statusKey(s domain.ProbeDNSStatus) string {
	return s.Source + "/" + stringRevision(s.SettingsRevision)
}
func stringRevision(r int64) string { return strconv.FormatInt(r, 10) }
func unavailable(s domain.ProbeDNSStatus, code string) *AdmissionError {
	s.State = "unavailable"
	s.Generation = nil
	s.Diagnostics = append(append([]domain.ProbeDNSDiagnostic{}, s.Diagnostics...), domain.ProbeDNSDiagnostic{Code: code, Field: "runtime"})
	return &AdmissionError{Code: code, Status: s}
}

// Acquire rereads queued inputs after a capacity/build wait. Only the successful
// admission freezes a run; an old run's lease is never changed by a later save.
// The caller owns its deadline. Initialization is additionally bounded by Start.
func (m *Manager) Acquire(ctx context.Context, load SnapshotLoader) (*RunLease, error) {
	if load == nil {
		return nil, unavailable(domain.ProbeDNSStatus{Source: "unknown"}, "dns_settings_unavailable")
	}
	var waitingKey string
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if waitingKey != "" {
			m.waiting[waitingKey]--
			if m.waiting[waitingKey] == 0 {
				delete(m.waiting, waitingKey)
				for _, e := range m.entries {
					if statusKey(e.status) == waitingKey && e.state == "ready" && e.refs == 0 {
						m.drainLocked(e)
					}
				}
			}
			m.signalLocked()
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		select {
		case <-m.ctx.Done():
			return nil, unavailable(domain.ProbeDNSStatus{Source: "unknown"}, "dns_runtime_closed")
		default:
		}
		snapshot, err := load(ctx)
		if err != nil {
			return nil, err
		}
		status := snapshot.Plan.Evidence(false)
		if status.State != "not_started" {
			return nil, &AdmissionError{Code: "dns_configuration_" + status.State, Status: status}
		}
		key, sk := snapshotKey(snapshot), statusKey(status)
		m.mu.Lock()
		if waitingKey != sk {
			if waitingKey != "" {
				m.waiting[waitingKey]--
				if m.waiting[waitingKey] == 0 {
					delete(m.waiting, waitingKey)
				}
			}
			waitingKey = sk
			m.waiting[sk]++
			m.signalLocked()
		}
		if m.closed {
			m.mu.Unlock()
			return nil, unavailable(status, "dns_runtime_closed")
		}
		if status.SettingsRevision > m.latestRevision {
			m.latestRevision = status.SettingsRevision
		}
		// A loader racing a newer admission must not make the older revision current.
		if status.SettingsRevision < m.latestRevision {
			changed := m.changed
			m.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-m.ctx.Done():
				return nil, unavailable(status, "dns_runtime_closed")
			case <-changed:
			case <-time.After(10 * time.Millisecond):
			}
			continue
		}
		if e := m.entries[key]; e != nil && e.state == "ready" {
			_, state := e.generation.Status()
			if state == "ready" {
				lease, err := e.generation.Acquire()
				if err == nil {
					e.refs++
					m.mu.Unlock()
					return newRunLease(lease, m, e), nil
				}
			}
			m.memoFailureLocked(e)
			m.drainLocked(e)
		}
		now := time.Now()
		for k, f := range m.failures {
			if !now.Before(f.until) {
				delete(m.failures, k)
			}
		}
		if f, ok := m.failures[key]; ok {
			m.mu.Unlock()
			return nil, &AdmissionError{Code: "dns_runtime_unavailable", Status: f.status, Cause: f.cause}
		}
		for existingKey, e := range m.entries {
			if existingKey != key && e.state == "ready" && e.refs == 0 {
				m.drainLocked(e)
			}
		}
		if m.entries[key] != nil || len(m.entries) >= 2 {
			changed := m.changed
			m.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-m.ctx.Done():
				return nil, unavailable(status, "dns_runtime_closed")
			case <-changed:
			}
			continue
		}
		e := &managedGeneration{key: key, id: domain.MustNewUUIDv7(), state: "building", fingerprint: snapshot.Plan.Status.Fingerprint, status: status}
		m.entries[key] = e
		for _, old := range m.entries {
			if old != e && old.state == "ready" {
				old.state = "retiring"
				if old.refs == 0 {
					m.drainLocked(old)
				}
			}
		}
		m.signalLocked()
		changed := m.changed
		m.mu.Unlock()
		// The manager, not the canceled caller, owns the initialization/reap
		// tail. Reservation remains counted until this goroutine completes.
		go m.build(ctx, snapshot, e)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-m.ctx.Done():
			return nil, unavailable(status, "dns_runtime_closed")
		case <-changed:
		}
	}
}

func (m *Manager) build(ctx context.Context, snapshot Snapshot, e *managedGeneration) {
	launch := m.launch
	launch.Egress = snapshot.Egress
	buildCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(m.ctx, cancel)
	g, err := m.start(buildCtx, snapshot.Plan, launch)
	stop()
	cancel()
	m.mu.Lock()
	if err != nil {
		delete(m.entries, e.key)
		if ctx.Err() == nil && !m.closed {
			m.memoFailureLocked(e)
			failure := m.failures[e.key]
			failure.cause = EvidenceFromError(err)
			m.failures[e.key] = failure
		}
		m.signalLocked()
		m.mu.Unlock()
		return
	}
	e.generation = g
	if m.closed || ctx.Err() != nil || e.status.SettingsRevision < m.latestRevision {
		m.drainLocked(e)
		m.mu.Unlock()
		return
	}
	e.state = "ready"
	e.status.State = "ready"
	e.status.Generation = &e.id
	m.signalLocked()
	m.mu.Unlock()
	go func() {
		<-g.Done()
		m.mu.Lock()
		if m.entries[e.key] == e {
			if e.state != "draining" && !m.closed {
				m.memoFailureLocked(e)
			}
			delete(m.entries, e.key)
			m.signalLocked()
		}
		m.mu.Unlock()
	}()
}

func (m *Manager) memoFailureLocked(e *managedGeneration) {
	if len(m.failures) >= 32 {
		for key := range m.failures {
			delete(m.failures, key)
			break
		}
	}
	m.failures[e.key] = initializationFailure{fingerprint: e.fingerprint, until: time.Now().Add(m.backoff), status: unavailable(e.status, "dns_runtime_unavailable").Status}
}

// drainLocked preserves the reservation while the child is exiting/reaping.
func (m *Manager) drainLocked(e *managedGeneration) {
	if e.state == "draining" || e.generation == nil {
		return
	}
	e.state = "draining"
	go func() {
		_ = e.generation.Close()
		m.mu.Lock()
		if m.entries[e.key] == e {
			delete(m.entries, e.key)
			m.signalLocked()
		}
		m.mu.Unlock()
	}()
}

// RunLease is explicit run/session identity, independent of scheduler context
// values. Closing it affects only this run; the last reference reaps the worker.
type RunLease struct {
	lease   *Lease
	Status  domain.ProbeDNSStatus
	manager *Manager
	entry   *managedGeneration
	once    sync.Once
}

func newRunLease(lease *Lease, m *Manager, e *managedGeneration) *RunLease {
	status := e.status
	id := e.id
	status.Generation = &id
	return &RunLease{lease: lease, manager: m, entry: e, Status: status}
}
func (l *RunLease) OpenSession(ctx context.Context, node domain.Node) (*Session, error) {
	return l.lease.OpenSession(ctx, node)
}
func (l *RunLease) Close() error {
	l.once.Do(func() {
		_ = l.lease.Close()
		m := l.manager
		m.mu.Lock()
		l.entry.refs--
		if l.entry.refs == 0 {
			m.drainLocked(l.entry)
		}
		m.signalLocked()
		m.mu.Unlock()
	})
	return nil
}

// Status overlays observed runtime facts only. It cannot load settings, resolve,
// create workers, or mistake a different saved revision for the active one.
func (m *Manager) Status(plan domain.ProbeDNSStatus) domain.ProbeDNSStatus {
	return m.status(plan, "")
}

// StatusForPlan additionally compares the trusted system snapshot fingerprint.
// Prefer this for settings responses that compile the current snapshot: a
// same-revision run with older system hosts/DNS must not certify the new plan.
func (m *Manager) StatusForPlan(plan dnsplan.Plan) domain.ProbeDNSStatus {
	return m.status(plan.Evidence(false), plan.Status.Fingerprint)
}
func (m *Manager) status(plan domain.ProbeDNSStatus, fingerprint string) domain.ProbeDNSStatus {
	if plan.State != "not_started" {
		return plan
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	sk := statusKey(plan)
	for _, e := range m.entries {
		if statusKey(e.status) != sk || fingerprint != "" && e.fingerprint != fingerprint {
			continue
		}
		if e.state == "ready" && e.refs > 0 {
			_, state := e.generation.Status()
			if state == "ready" {
				plan.State = "ready"
				id := e.id
				plan.Generation = &id
				return plan
			}
		}
		if e.state == "building" {
			plan.State = "pending"
		}
	}
	if m.waiting[sk] > 0 {
		plan.State = "pending"
	}
	if plan.State == "not_started" {
		for _, failure := range m.failures {
			if statusKey(failure.status) == sk && (fingerprint == "" || failure.fingerprint == fingerprint) && time.Now().Before(failure.until) {
				return failure.status
			}
		}
	}
	return plan
}

// Close stops admission and waits for ALL reservations, not merely active leases.
// A timeout is reported, never reported as a successful process reap.
func (m *Manager) Close(ctx context.Context) error {
	m.mu.Lock()
	m.closed = true
	m.cancel()
	for _, e := range m.entries {
		m.drainLocked(e)
	}
	m.signalLocked()
	for len(m.entries) > 0 {
		changed := m.changed
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
		m.mu.Lock()
	}
	m.mu.Unlock()
	return nil
}

// IsAdmissionError deliberately does not match arbitrary core error strings.
func IsAdmissionError(err error) bool { var e *AdmissionError; return errors.As(err, &e) }
