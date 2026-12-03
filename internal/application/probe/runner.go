package probe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsruntime"
	"clash-sub-parser/internal/probe/identity"
	"clash-sub-parser/internal/probe/iprisk"
	"clash-sub-parser/internal/probe/mihomo"
	"clash-sub-parser/internal/probe/platform"
	"clash-sub-parser/internal/probe/profiles"
	"clash-sub-parser/internal/probe/queue"
)

// Runner defines the execution contract to run probe tasks for a ProbeRun.
type Runner interface {
	Run(ctx context.Context, run *domain.ProbeRun, nodeIDs []string, kinds []domain.ProbeKind) error
}

// NodeDialer supplies an explicit HTTP client substitute for isolated worker sessions.
type NodeDialer func(ctx context.Context, node domain.Node) (*http.Client, func() error, error)

// DefaultRunnerOption configures DefaultRunner parameters.
// StageConcurrency defines per-stage concurrency bounds for the probe pipeline,
// aligned with upstream subs-check defaults (alive: 50, media: 20, speed: 8).
type StageConcurrency struct {
	Alive int
	Media int
	Speed int
}

// DefaultStageConcurrency matches upstream subs-check configuration defaults.
var DefaultStageConcurrency = StageConcurrency{
	Alive: 50,
	Media: 20,
	Speed: 8,
}

// WithStageConcurrency configures independent stage concurrency limits.
func WithStageConcurrency(sc StageConcurrency) DefaultRunnerOption {
	return func(r *DefaultRunner) {
		r.stageConcurrency = sc
	}
}

type DefaultRunnerOption func(*DefaultRunner)

// WithNodeDialer supplies an explicit test/experiment substitute for worker IPC.
func WithNodeDialer(dialer NodeDialer) DefaultRunnerOption {
	return func(r *DefaultRunner) {
		r.dialer = dialer
	}
}

// WithRunnerClock configures a deterministic clock for testing.
func WithRunnerClock(clock func() time.Time) DefaultRunnerOption {
	return func(r *DefaultRunner) {
		r.clock = clock
	}
}

// DefaultRunner coordinates bounded worker-backed probing and observation persistence.
type RunBudget struct {
	MaxTasks         int
	MaxResponseBytes int64
	MaxTotalBytes    int64 // application response bodies across ALL stages
	TaskTimeout      time.Duration
}

// MaxResponseBytes bounds one task; MaxTotalBytes bounds all response bodies.
var DefaultRunBudget = RunBudget{MaxTasks: 10000, MaxResponseBytes: 16 << 20, MaxTotalBytes: 128 << 20, TaskTimeout: 5 * time.Second}

var errResponseTooLarge = errors.New("probe response exceeds per-task byte limit")

func readBoundedResponse(body io.Reader, limit int64) ([]byte, error) {
	if limit < 0 {
		limit = 0
	}
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return data, err
	}
	if int64(len(data)) > limit {
		return data[:limit], errResponseTooLarge
	}
	return data, nil
}

func WithRunBudget(budget RunBudget) DefaultRunnerOption {
	return func(r *DefaultRunner) {
		if budget.MaxTotalBytes == 0 {
			budget.MaxTotalBytes = DefaultRunBudget.MaxTotalBytes
		}
		r.budget = budget
	}
}

// WithSettingsRepository loads the current timeout once at the start of each run.
func WithSettingsRepository(repo domain.SettingsRepository) DefaultRunnerOption {
	return func(r *DefaultRunner) {
		r.settingsRepo = repo
	}
}

// WithTaskTimeout overrides the task execution timeout.
func WithTaskTimeout(timeout time.Duration) DefaultRunnerOption {
	return func(r *DefaultRunner) {
		if timeout > 0 {
			r.budget.TaskTimeout = timeout
		}
	}
}

// WithIPRiskRuntime supplies explicitly installed adapters and their shared ports.
// An empty registry never admits scoring, even with valid persisted settings.
func WithIPRiskRuntime(registry *iprisk.Registry, credentials iprisk.CredentialResolver, budget domain.IPRiskRequestBudget) DefaultRunnerOption {
	return func(r *DefaultRunner) {
		r.riskRegistry, r.riskCredentials, r.riskBudget = registry, credentials, budget
	}
}

// WithIPRiskProviderSettingsRepository supplies deployment state for risk admission.
// A persisted enabled row alone does not establish an executable API provider.
func WithIPRiskProviderSettingsRepository(repo domain.IPRiskProviderSettingsRepository) DefaultRunnerOption {
	return func(r *DefaultRunner) { r.riskProviders = repo }
}

// WithIPRiskObservationRepository configures an optional IP risk repository for recording 1:N risk observations.
func WithIPRiskObservationRepository(repo domain.IPRiskObservationRepository) DefaultRunnerOption {
	return func(r *DefaultRunner) { r.riskObs = repo }
}

// WithNodeScope configures the node scope for selecting target nodes (default: enabled_subscriptions).
func WithNodeScope(scope domain.NodeScope) DefaultRunnerOption {
	return func(r *DefaultRunner) { r.scope = scope }
}

// WithSpeedBudget overrides the default speed probe per-node byte and deadline limits.
func WithSpeedBudget(maxBytesPerNode int64, deadline time.Duration) DefaultRunnerOption {
	return func(r *DefaultRunner) {
		r.speedBudget = &profiles.SpeedBudget{
			OptInRequired:      true,
			MaxBytesPerRequest: maxBytesPerNode,
			Deadline:           deadline,
		}
	}
}

// WithBodyBudget supplies one experiment allocation shared by multiple runs/sides.
func WithBodyBudget(b *platform.BodyBudget) DefaultRunnerOption {
	return func(r *DefaultRunner) { r.bodyBudget = b }
}

type runMeterKey struct{}
type runMeter struct {
	taskTimeout time.Duration
	budget      *platform.BodyBudget
	cancel      context.CancelFunc
	mu          sync.Mutex
	seen        map[string]bool
	baseline    map[string]domain.ProbeVerdict // persisted node-local gate results; independent of health projection
	geoCountry  map[string]string
	geoIP       map[string]string // same-run, in-memory only; never persisted
}

func (m *runMeter) setGeoIdentity(nodeLogicalID, country, ip string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.geoCountry == nil {
		m.geoCountry = make(map[string]string)
	}
	m.geoCountry[nodeLogicalID] = strings.ToUpper(strings.TrimSpace(country))
	if m.geoIP == nil {
		m.geoIP = make(map[string]string)
	}
	m.geoIP[nodeLogicalID] = ip
}

func (m *runMeter) getGeoIP(nodeLogicalID string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.geoIP[nodeLogicalID]
}

func (m *runMeter) getGeoCountry(nodeLogicalID string) (string, bool) {
	if m == nil {
		return "", false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.geoCountry == nil {
		return "", false
	}
	country, ok := m.geoCountry[nodeLogicalID]
	return country, ok && country != ""
}

func isValidCountry(code string) bool {
	code = strings.TrimSpace(code)
	if len(code) != 2 {
		return false
	}
	c0, c1 := code[0], code[1]
	return ((c0 >= 'A' && c0 <= 'Z') || (c0 >= 'a' && c0 <= 'z')) &&
		((c1 >= 'A' && c1 <= 'Z') || (c1 >= 'a' && c1 <= 'z'))
}

func nodeFingerprint(node domain.Node) string {
	data, _ := json.Marshal(struct {
		LogicalID   string
		Revision    int64
		Protocol    domain.Protocol
		Server      string
		Port        int
		Credentials domain.InboundProtocolCredential
	}{node.LogicalID, node.ConnectionRevision, node.Protocol, node.Server, node.Port, node.Credentials})
	h := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(h[:])
}

// WithPlatforms restricts an explicitly selected comparison suite; nil preserves production suites.
func WithPlatforms(names []string) DefaultRunnerOption {
	return func(r *DefaultRunner) {
		r.platformSelection = make(map[string]bool)
		for _, name := range names {
			r.platformSelection[name] = true
		}
	}
}
func (r *DefaultRunner) platformEnabled(name string) bool {
	return r.platformSelection == nil || r.platformSelection[name]
}

type DefaultRunner struct {
	platformSelection map[string]bool
	bodyBudget        *platform.BodyBudget
	budget            RunBudget
	stageConcurrency  StageConcurrency
	speedBudget       *profiles.SpeedBudget
	nodes             domain.NodeRepository
	observations      domain.ProbeObservationRepository
	riskObs           domain.IPRiskObservationRepository
	riskProviders     domain.IPRiskProviderSettingsRepository
	riskRegistry      *iprisk.Registry
	riskCredentials   iprisk.CredentialResolver
	riskBudget        domain.IPRiskRequestBudget
	scheduler         *queue.Scheduler
	runs              domain.ProbeRunRepository
	settingsRepo      domain.SettingsRepository
	dialer            NodeDialer // nil means the mandatory DNS runtime, never in-process fallback
	dnsManager        *dnsruntime.Manager
	dnsLoader         dnsruntime.SnapshotLoader
	clock             func() time.Time
	scope             domain.NodeScope
}

// NewDefaultRunner constructs a DefaultRunner.
func NewDefaultRunner(
	nodes domain.NodeRepository,
	observations domain.ProbeObservationRepository,
	scheduler *queue.Scheduler,
	runs domain.ProbeRunRepository,
	opts ...DefaultRunnerOption,
) *DefaultRunner {
	r := &DefaultRunner{
		nodes:            nodes,
		observations:     observations,
		scheduler:        scheduler,
		runs:             runs,
		clock:            time.Now,
		budget:           DefaultRunBudget,
		stageConcurrency: DefaultStageConcurrency,
		scope:            domain.NodeScopeEnabledSubscriptions,
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

type tasksEnqueuedCtxKey struct{}

// WithTasksEnqueuedHook attaches a one-shot callback to ctx that is invoked as
// soon as DefaultRunner.Run has finished submitting initial tasks to the queue scheduler.
func WithTasksEnqueuedHook(ctx context.Context, fn func()) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if fn == nil {
		return ctx
	}
	var once sync.Once
	return context.WithValue(ctx, tasksEnqueuedCtxKey{}, func() {
		once.Do(fn)
	})
}

func notifyTasksEnqueued(ctx context.Context) {
	if ctx == nil {
		return
	}
	if fn, ok := ctx.Value(tasksEnqueuedCtxKey{}).(func()); ok && fn != nil {
		fn()
	}
}

// Scheduler returns the underlying queue scheduler used by this runner.
func (r *DefaultRunner) Scheduler() *queue.Scheduler {
	if r == nil {
		return nil
	}
	return r.scheduler
}

// IsNodeInPool returns true if the node is currently probing or queued in the node pool.
func (r *DefaultRunner) IsNodeInPool(logicalID string) bool {
	if r == nil || r.scheduler == nil {
		return false
	}
	return r.scheduler.IsNodeInPool(logicalID)
}

// Sentinel errors for fatal probe dial configuration issues and legacy failure classification.
var (
	ErrCredentialsUnavailable    = domain.ErrCredentialsUnavailable
	ErrProbeDialingNotConfigured = errors.New("probe dialing not configured")
	ErrSpeedProbeOptInRequired   = errors.New("speed probe opt-in required")
	ErrTargetUnresolvable        = errors.New("target_unresolvable")
	ErrPrivateTargetRejected     = errors.New("private_target_rejected")
	ErrUnsafeTLSRejected         = errors.New("unsafe_tls_rejected")
	ErrUnsafeOptionRejected      = errors.New("unsafe_option_rejected")
	ErrClientBuildFailed         = domain.ErrClientBuildFailed
)

func defaultNodeDialer(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
	return nil, nil, ErrProbeDialingNotConfigured
}

func profileForKind(kind domain.ProbeKind) profiles.Profile {
	switch kind {
	case domain.ProbeKindBaseline:
		return profiles.Baseline()
	case domain.ProbeKindGeo:
		return profiles.Geo()
	case domain.ProbeKindStreaming:
		return profiles.Streaming()
	case domain.ProbeKindAI:
		return profiles.AI()
	case domain.ProbeKindSpeed:
		return profiles.Speed()
	case domain.ProbeKindIPRisk:
		return profiles.IPRisk()
	default:
		return profiles.Baseline()
	}
}

func probeURLForKind(kind domain.ProbeKind) string {
	switch kind {
	case domain.ProbeKindBaseline:
		return "http://cp.cloudflare.com/generate_204"
	case domain.ProbeKindGeo:
		return "https://api.ip.sb/geoip"
	case domain.ProbeKindStreaming:
		return "https://www.netflix.com"
	case domain.ProbeKindAI:
		return "https://api.openai.com"
	case domain.ProbeKindSpeed:
		return platform.DefaultSpeedTestURL
	case domain.ProbeKindIPRisk:
		return "https://cloudflare.com/cdn-cgi/trace"
	default:
		return "http://cp.cloudflare.com/generate_204"
	}
}

// Run executes all node probing tasks for a ProbeRun.
func (r *DefaultRunner) Run(ctx context.Context, run *domain.ProbeRun, nodeIDs []string, kinds []domain.ProbeKind) (runErr error) {
	if run == nil {
		return domain.NewValidationError("nil_run", "probe run is nil")
	}

	defer func() {
		// This producer owns its persistence tail. Do not launch DB work that
		// outlives producer/scheduler shutdown and races database Close.
		if r.runs != nil {
			pruneCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = r.runs.PruneHistory(pruneCtx, 100)
		}
	}()
	if r.scheduler == nil {
		return errors.New("scheduler is nil")
	}
	if run.IsTerminal() {
		return nil
	}
	ctx, producerCancel := r.scheduler.ProducerContext(ctx, run.ID)
	defer func() {
		runErr = producerContextError(ctx, runErr)
		producerCancel()
	}()
	prepared, _ := ctx.Value(submissionPlanKey{}).(*submissionPlan)
	if _, hasLedger := r.runs.(domain.ProbeItemRepository); hasLedger && prepared == nil {
		current, err := r.runs.GetByID(ctx, run.ID)
		if err != nil {
			return err
		}
		if current.IsTerminal() {
			if !current.ProgressAvailable {
				// An unplanned direct producer cancelled before entry has no
				// admitted items, and this return confirms its producer stopped.
				r.scheduler.ReleaseRun(run.ID)
			}
			return r.finishRun(ctx, run, current.State, nil)
		}
		if current.ProgressAvailable {
			// Only the accepting producer owns the connection snapshot. A
			// duplicate/restarted producer must not query new inventory, fail
			// this run, or release the owner's cancellation tombstone.
			return domain.NewConflictError("probe_plan_exists", "probe run already has an execution plan")
		}
	}
	releaseAdmission := true
	defer func() {
		producerCancel()
		if releaseAdmission {
			r.scheduler.ReleaseRun(run.ID)
		}
	}()
	if r.budget.MaxTasks <= 0 || r.budget.MaxResponseBytes <= 0 || r.budget.MaxTotalBytes <= 0 || r.budget.TaskTimeout <= 0 {
		return errors.New("invalid probe run budget")
	}

	if run.State == domain.ProbeRunStateQueued {
		if err := run.TransitionTo(domain.ProbeRunStateRunning); err != nil {
			return err
		}
		if err := r.runs.UpdateState(ctx, run.ID, domain.ProbeRunStateRunning); err != nil {
			return r.finishRun(ctx, run, domain.ProbeRunStateFailed, err)
		}
	}

	targetScope := r.scope
	if targetScope == "" {
		targetScope = domain.NodeScopeEnabledSubscriptions
	}

	var targetNodes []domain.Node
	if prepared != nil {
		targetNodes = prepared.nodes
		kinds = prepared.kinds
	} else if len(nodeIDs) > 0 {
		chunk, err := r.nodes.ListAll(ctx, domain.NodeFilter{
			Scope:          targetScope,
			ActiveOnly:     true,
			LogicalIDs:     nodeIDs,
			ExcludeNotices: true,
		})
		if err != nil {
			return r.finishRun(ctx, run, domain.ProbeRunStateFailed, err)
		}
		chunkMap := make(map[string]domain.Node, len(chunk))
		for _, n := range chunk {
			chunkMap[n.LogicalID] = n
		}
		for _, id := range nodeIDs {
			if n, ok := chunkMap[id]; ok {
				targetNodes = append(targetNodes, n)
				delete(chunkMap, id)
			}
		}
	} else {
		// One statement snapshot: paging across separate statements can splice
		// heads/membership from different refreshes. The tasks below capture full
		// domain.Node values and do not reread historical configuration by revision.
		var err error
		targetNodes, err = r.nodes.ListAll(ctx, domain.NodeFilter{Scope: targetScope, ActiveOnly: true, ExcludeNotices: true})
		if err != nil {
			return r.finishRun(ctx, run, domain.ProbeRunStateFailed, err)
		}
	}

	if len(targetNodes) == 0 {
		return r.finishRun(ctx, run, domain.ProbeRunStateFailed, errors.New("no target nodes available to probe"))
	}

	validKinds := domain.ProbeExecutionKinds(kinds)
	// Bound the complete node × profile expansion before changing run state or dispatching.
	taskCount := len(targetNodes) * len(validKinds)
	if taskCount > r.budget.MaxTasks {
		return r.finishRun(ctx, run, domain.ProbeRunStateFailed, fmt.Errorf("probe run task budget exceeded: %d > %d", taskCount, r.budget.MaxTasks))
	}
	if ledger, ok := r.runs.(domain.ProbeItemRepository); ok && (prepared == nil || !prepared.planned) {
		if err := ledger.PlanItems(ctx, run.ID, probePlanSource(run), targetNodes, validKinds); err != nil {
			if de, ok := domain.AsDomainError(err); ok && de.Code == "probe_plan_exists" {
				releaseAdmission = false
				return err // another producer owns it; caller must not finalize its run
			}
			return r.finishRun(ctx, run, domain.ProbeRunStateFailed, err)
		}
	}
	deadline := r.clock().UTC().Add(30 * time.Minute)
	if !run.DeadlineAt.IsZero() && run.DeadlineAt.Before(deadline) {
		deadline = run.DeadlineAt
	}
	runCtx, deadlineCancel := context.WithDeadline(ctx, deadline)
	defer deadlineCancel()
	runCtx, cancel := context.WithCancel(runCtx)
	defer cancel()
	bodyBudget := r.bodyBudget
	if bodyBudget == nil {
		bodyBudget = platform.NewBodyBudget(r.budget.MaxTotalBytes)
	}
	// Freeze timeout with the run allocation: one settings read, not one per task.
	taskTimeout := r.budget.TaskTimeout
	if r.settingsRepo != nil {
		if settings, err := r.settingsRepo.Get(runCtx); err == nil && settings.ProbeTimeoutSeconds > 0 {
			taskTimeout = time.Duration(settings.ProbeTimeoutSeconds) * time.Second
		}
	}
	meter := &runMeter{
		taskTimeout: taskTimeout,
		budget:      bodyBudget,
		cancel:      cancel,
		seen:        make(map[string]bool),
		baseline:    make(map[string]domain.ProbeVerdict),
		geoCountry:  make(map[string]string),
	}
	runCtx = context.WithValue(runCtx, runMeterKey{}, meter)
	defer func() {
		runErr = errors.Join(runErr, r.recordNotExecuted(ctx, run, targetNodes, validKinds, runCtx, bodyBudget))
		if run.IsTerminal() {
			return
		}
		state := domain.ProbeRunStateSucceeded
		if runErr != nil {
			state = domain.ProbeRunStateFailed
		}
		runErr = r.finishRun(runCtx, run, state, runErr)
	}()

	var dnsLease *dnsruntime.RunLease
	if r.dialer == nil {
		var err error
		if r.dnsManager == nil {
			err = &dnsruntime.AdmissionError{Code: "dns_runtime_unavailable", Status: domain.ProbeDNSStatus{State: "unavailable", Source: "unknown"}}
		} else {
			dnsLease, err = r.dnsManager.Acquire(runCtx, r.dnsLoader)
		}
		if err != nil {
			err = producerContextError(runCtx, err)
			return errors.Join(err, r.recordDNSNotExecuted(runCtx, run, targetNodes, validKinds, err))
		}
		defer dnsLease.Close()
	}
	pool := newNodeSessionPool(runCtx)
	pool.dnsLease = dnsLease
	defer pool.closeAll()

	// Classify probe kinds into pipeline stages:
	// Stage 1 (Alive): Baseline
	// Stage 2:
	//   Stage 2a (Geo): Geo (if selected, barrier completes before media/AI/IP-risk)
	//   Stage 2b (Media/AI): Streaming, AI, IPRisk
	// Stage 3 (Speed): Speed
	var (
		stage2Geo   bool
		stage2Other []domain.ProbeKind
		stage3Kinds []domain.ProbeKind
	)
	for _, k := range validKinds {
		switch k {
		case domain.ProbeKindBaseline:
			// Exactly one baseline is always the first stage of the plan.
		case domain.ProbeKindSpeed:
			stage3Kinds = append(stage3Kinds, k)
		case domain.ProbeKindGeo:
			stage2Geo = true
		default:
			stage2Other = append(stage2Other, k)
		}
	}
	stage2Count := 0
	if stage2Geo {
		stage2Count++
	}
	stage2Count += len(stage2Other)

	var (
		taskErrMu          sync.Mutex
		taskFatalErr       error
		taskOperationalErr error
		hasSystemicDialErr bool
		fatalDialNodes     = make(map[string]struct{})
	)

	recordTaskErr := func(nodeLogicalID string, err error) {
		if err == nil {
			return
		}
		taskErrMu.Lock()
		if taskFatalErr == nil {
			taskFatalErr = err
		}
		if errors.Is(err, ErrProbeDialingNotConfigured) {
			hasSystemicDialErr = true
		}
		if isFatalDialError(err) {
			fatalDialNodes[nodeLogicalID] = struct{}{}
		} else if taskOperationalErr == nil {
			// Probe verdicts are evidence; errors returned here mean that the
			// runner could not execute or persist that evidence reliably.
			taskOperationalErr = err
		}
		taskErrMu.Unlock()
	}

	checkTaskFailure := func() (bool, error) {
		taskErrMu.Lock()
		defer taskErrMu.Unlock()
		if taskOperationalErr != nil {
			return true, taskOperationalErr
		}
		if hasSystemicDialErr || (len(targetNodes) > 0 && len(fatalDialNodes) == len(targetNodes)) {
			return true, taskFatalErr
		}
		return false, nil
	}

	handleCancelOrDeadline := func(done chan struct{}) error {
		r.scheduler.CancelRun(run.ID)
		<-done
		// Preserve the first stop cause after draining. The deferred persistence
		// tail records known item reasons before finishRun seals the run.
		return context.Cause(runCtx)
	}

	enqueueMode := queue.EnqueueManualPreemptFront
	if run.ActorScope == "system:periodic-probe" {
		enqueueMode = queue.EnqueuePeriodicDedupe
	}

	var enqueuedOnce sync.Once
	triggerNotify := func() {
		enqueuedOnce.Do(func() {
			notifyTasksEnqueued(ctx)
		})
	}

	// ---------------------------------------------------------
	// Stage 1: Alive (Baseline)
	// ---------------------------------------------------------
	{
		var (
			stage1WG        sync.WaitGroup
			stage1SubmitErr error
		)
		stage1Limit := r.stageConcurrency.Alive
		if stage1Limit <= 0 {
			stage1Limit = DefaultStageConcurrency.Alive
		}
		stage1Sem := make(chan struct{}, stage1Limit)

		for _, node := range targetNodes {
			n := node
			k := domain.ProbeKindBaseline
			s := pool.sessionFor(n)
			stage1WG.Add(1)
			select {
			case stage1Sem <- struct{}{}:
			case <-runCtx.Done():
				stage1WG.Done()
				stage1SubmitErr = runCtx.Err()
				break
			}
			if stage1SubmitErr != nil {
				break
			}

			task := queue.Task{
				ID:        domain.MustNewUUIDv7(),
				RunID:     run.ID,
				LogicalID: n.LogicalID,
				Kind:      k,
				Mode:      enqueueMode,
				Context:   runCtx,
				Execute: func(tCtx context.Context) error {
					_, err := r.executeTaskWithVerdict(tCtx, run, n, k, s)
					if err != nil {
						recordTaskErr(n.LogicalID, err)
					}
					return err
				},
				OnComplete: func(_ error) {
					<-stage1Sem
					stage1WG.Done()
				},
			}

			if err := r.submitTask(runCtx, task, recordTaskErr); err != nil {
				<-stage1Sem
				stage1WG.Done()
				stage1SubmitErr = err
				break
			}
		}
		triggerNotify()

		stage1Done := make(chan struct{})
		go func() {
			stage1WG.Wait()
			close(stage1Done)
		}()

		select {
		case <-runCtx.Done():
			return handleCancelOrDeadline(stage1Done)
		case <-stage1Done:
			if runCtx.Err() != nil {
				return handleCancelOrDeadline(stage1Done)
			}
			if stage1SubmitErr != nil {
				return stage1SubmitErr
			}
			if failed, taskErr := checkTaskFailure(); failed {
				return taskErr
			}
		}
	}

	// Dispatch and dependency cleanup share the same persisted baseline gate.
	// A node-local failure blocks dependencies even when health stays unknown.
	// Run interruption without a result never admits work; saved health is unused.
	var eligibleNodes []domain.Node
	for _, n := range targetNodes {
		meter.mu.Lock()
		passed := meter.baseline[n.LogicalID] == domain.VerdictAvailable
		meter.mu.Unlock()
		if passed {
			eligibleNodes = append(eligibleNodes, n)
		} else {
			_ = pool.sessionFor(n).close()
		}
	}

	if len(eligibleNodes) == 0 || (stage2Count == 0 && len(stage3Kinds) == 0) {
		return nil
	}

	// Retain sessions for all tasks across subsequent stages (Stage 2 + Stage 3)
	tasksPerNode := stage2Count + len(stage3Kinds)
	for _, n := range eligibleNodes {
		pool.sessionFor(n).retain(tasksPerNode)
	}

	// ---------------------------------------------------------
	// Stage 2: Media / AI (Geo, Streaming, AI, IPRisk)
	// ---------------------------------------------------------
	stage2Limit := r.stageConcurrency.Media
	if stage2Limit <= 0 {
		stage2Limit = DefaultStageConcurrency.Media
	}

	// Stage 2a: Geo barrier (completes before selected media/AI/IP-risk)
	if stage2Geo {
		var (
			stage2aWG        sync.WaitGroup
			stage2aSubmitErr error
		)
		stage2aSem := make(chan struct{}, stage2Limit)

		for _, node := range eligibleNodes {
			n := node
			k := domain.ProbeKindGeo
			s := pool.sessionFor(n)
			stage2aWG.Add(1)
			select {
			case stage2aSem <- struct{}{}:
			case <-runCtx.Done():
				s.release(tasksPerNode)
				stage2aWG.Done()
				stage2aSubmitErr = runCtx.Err()
				break
			}
			if stage2aSubmitErr != nil {
				break
			}

			task := queue.Task{
				ID:        domain.MustNewUUIDv7(),
				RunID:     run.ID,
				LogicalID: n.LogicalID,
				Kind:      k,
				Mode:      enqueueMode,
				Context:   runCtx,
				Execute: func(tCtx context.Context) error {
					err := r.executeTask(tCtx, run, n, k, s)
					if err != nil {
						recordTaskErr(n.LogicalID, err)
					}
					return err
				},
				OnComplete: func(_ error) {
					<-stage2aSem
					s.release(1)
					stage2aWG.Done()
				},
			}

			if err := r.submitTask(runCtx, task, recordTaskErr); err != nil {
				<-stage2aSem
				s.release(tasksPerNode)
				stage2aWG.Done()
				stage2aSubmitErr = err
				break
			}
		}
		triggerNotify()

		stage2aDone := make(chan struct{})
		go func() {
			stage2aWG.Wait()
			close(stage2aDone)
		}()

		select {
		case <-runCtx.Done():
			return handleCancelOrDeadline(stage2aDone)
		case <-stage2aDone:
			if runCtx.Err() != nil {
				return handleCancelOrDeadline(stage2aDone)
			}
			if stage2aSubmitErr != nil {
				return stage2aSubmitErr
			}
			if failed, taskErr := checkTaskFailure(); failed {
				return taskErr
			}
		}
	}

	// Stage 2b: Other Stage 2 kinds (Streaming, AI, IPRisk)
	if len(stage2Other) > 0 {
		var (
			stage2bWG        sync.WaitGroup
			stage2bSubmitErr error
		)
		stage2bSem := make(chan struct{}, stage2Limit)

		for _, node := range eligibleNodes {
			session := pool.sessionFor(node)
			remainingForNode := len(stage2Other) + len(stage3Kinds)
			for idx, kind := range stage2Other {
				n := node
				k := kind
				s := session
				stage2bWG.Add(1)
				select {
				case stage2bSem <- struct{}{}:
				case <-runCtx.Done():
					s.release(remainingForNode - idx)
					stage2bWG.Done()
					stage2bSubmitErr = runCtx.Err()
					break
				}
				if stage2bSubmitErr != nil {
					break
				}

				task := queue.Task{
					ID:        domain.MustNewUUIDv7(),
					RunID:     run.ID,
					LogicalID: n.LogicalID,
					Kind:      k,
					Mode:      enqueueMode,
					Context:   runCtx,
					Execute: func(tCtx context.Context) error {
						err := r.executeTask(tCtx, run, n, k, s)
						if err != nil {
							recordTaskErr(n.LogicalID, err)
						}
						return err
					},
					OnComplete: func(_ error) {
						<-stage2bSem
						s.release(1)
						stage2bWG.Done()
					},
				}

				if err := r.submitTask(runCtx, task, recordTaskErr); err != nil {
					<-stage2bSem
					s.release(remainingForNode - idx)
					stage2bWG.Done()
					stage2bSubmitErr = err
					break
				}
			}
			if stage2bSubmitErr != nil {
				break
			}
		}
		triggerNotify()

		stage2bDone := make(chan struct{})
		go func() {
			stage2bWG.Wait()
			close(stage2bDone)
		}()

		select {
		case <-runCtx.Done():
			return handleCancelOrDeadline(stage2bDone)
		case <-stage2bDone:
			if runCtx.Err() != nil {
				return handleCancelOrDeadline(stage2bDone)
			}
			if stage2bSubmitErr != nil {
				return stage2bSubmitErr
			}
			if failed, taskErr := checkTaskFailure(); failed {
				return taskErr
			}
		}
	}

	// ---------------------------------------------------------
	// Stage 3: Speed (Opt-in throughput test, after Stage 2 finishes)
	// ---------------------------------------------------------
	if len(stage3Kinds) > 0 {
		var (
			stage3WG        sync.WaitGroup
			stage3SubmitErr error
		)
		stage3Limit := r.stageConcurrency.Speed
		if stage3Limit <= 0 {
			stage3Limit = DefaultStageConcurrency.Speed
		}
		stage3Sem := make(chan struct{}, stage3Limit)

		for _, node := range eligibleNodes {
			session := pool.sessionFor(node)
			for idx, kind := range stage3Kinds {
				n := node
				k := kind
				s := session
				stage3WG.Add(1)
				select {
				case stage3Sem <- struct{}{}:
				case <-runCtx.Done():
					s.release(len(stage3Kinds) - idx)
					stage3WG.Done()
					stage3SubmitErr = runCtx.Err()
					break
				}
				if stage3SubmitErr != nil {
					break
				}

				task := queue.Task{
					ID:        domain.MustNewUUIDv7(),
					RunID:     run.ID,
					LogicalID: n.LogicalID,
					Kind:      k,
					Mode:      enqueueMode,
					Context:   runCtx,
					Execute: func(tCtx context.Context) error {
						err := r.executeTask(tCtx, run, n, k, s)
						if err != nil {
							recordTaskErr(n.LogicalID, err)
						}
						return err
					},
					OnComplete: func(_ error) {
						<-stage3Sem
						s.release(1)
						stage3WG.Done()
					},
				}

				if err := r.submitTask(runCtx, task, recordTaskErr); err != nil {
					<-stage3Sem
					s.release(len(stage3Kinds) - idx)
					stage3WG.Done()
					stage3SubmitErr = err
					break
				}
			}
			if stage3SubmitErr != nil {
				break
			}
		}
		triggerNotify()

		stage3Done := make(chan struct{})
		go func() {
			stage3WG.Wait()
			close(stage3Done)
		}()

		select {
		case <-runCtx.Done():
			return handleCancelOrDeadline(stage3Done)
		case <-stage3Done:
			if runCtx.Err() != nil {
				return handleCancelOrDeadline(stage3Done)
			}
			if stage3SubmitErr != nil {
				return stage3SubmitErr
			}
			if failed, taskErr := checkTaskFailure(); failed {
				return taskErr
			}
		}
	}

	return nil
}

type nodeSession struct {
	dnsLease      *dnsruntime.RunLease
	node          domain.Node
	sessionCtx    context.Context
	sessionCancel context.CancelFunc

	dialOnce sync.Once
	client   *http.Client
	cleanup  func() error
	dialErr  error
	dialed   bool

	mu           sync.Mutex
	pendingTasks int

	closeOnce sync.Once
	closeErr  error
}

func (s *nodeSession) retain(n int) {
	if s == nil || n <= 0 {
		return
	}
	s.mu.Lock()
	s.pendingTasks += n
	s.mu.Unlock()
}

func (s *nodeSession) release(n int) {
	if s == nil || n <= 0 {
		return
	}
	s.mu.Lock()
	s.pendingTasks -= n
	shouldClose := s.pendingTasks <= 0
	if s.pendingTasks < 0 {
		s.pendingTasks = 0
	}
	s.mu.Unlock()
	if shouldClose {
		_ = s.close()
	}
}

func (s *nodeSession) getOrCreateClient(ctx context.Context, dialer NodeDialer) (*http.Client, error) {
	if s == nil {
		return nil, errors.New("nil node session")
	}
	s.dialOnce.Do(func() {
		dialCtx := s.sessionCtx
		if s.dnsLease != nil {
			dialer = runtimeNodeDialer(s.dnsLease, s.sessionCtx)
			dialCtx = ctx
		} else if dialer == nil {
			dialer = defaultNodeDialer
		}
		client, cleanup, err := dialer(dialCtx, s.node)
		if err == nil && client != nil && client.CheckRedirect == nil {
			client = cloneClient(client)
			client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			}
		}
		s.client = client
		s.cleanup = cleanup
		s.dialErr = err
		s.dialed = true
	})
	if !s.dialed {
		return nil, context.Canceled
	}
	return s.client, s.dialErr
}

func (s *nodeSession) close() error {
	if s == nil {
		return nil
	}
	s.closeOnce.Do(func() {
		if s.sessionCancel != nil {
			s.sessionCancel()
		}
		s.dialOnce.Do(func() {})
		if s.cleanup != nil {
			s.closeErr = s.cleanup()
		}
	})
	return s.closeErr
}

type nodeSessionPool struct {
	dnsLease *dnsruntime.RunLease
	runCtx   context.Context
	mu       sync.Mutex
	sessions map[string]*nodeSession
}

func newNodeSessionPool(runCtx context.Context) *nodeSessionPool {
	if runCtx == nil {
		runCtx = context.Background()
	}
	return &nodeSessionPool{
		runCtx:   runCtx,
		sessions: make(map[string]*nodeSession),
	}
}

func (p *nodeSessionPool) sessionFor(node domain.Node) *nodeSession {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s, ok := p.sessions[node.LogicalID]; ok {
		return s
	}
	sessionCtx, sessionCancel := context.WithCancel(p.runCtx)
	s := &nodeSession{
		dnsLease:      p.dnsLease,
		node:          node,
		sessionCtx:    sessionCtx,
		sessionCancel: sessionCancel,
	}
	p.sessions[node.LogicalID] = s
	return s
}

func (p *nodeSessionPool) closeAll() {
	if p == nil {
		return
	}
	p.mu.Lock()
	sessions := make([]*nodeSession, 0, len(p.sessions))
	for _, s := range p.sessions {
		sessions = append(sessions, s)
	}
	p.mu.Unlock()

	for _, s := range sessions {
		_ = s.close()
	}
}

func cloneClient(client *http.Client) *http.Client {
	copy := *client
	return &copy
}

// classifyDialFailure intentionally never formats the underlying error: runtime errors may
// contain server names, socket addresses or authentication material.
func classifyDialFailure(err error) string {
	switch {
	case errors.Is(err, ErrUnsafeTLSRejected):
		return "unsafe_tls_rejected"
	case errors.Is(err, ErrUnsafeOptionRejected):
		return "unsafe_option_rejected"
	case errors.Is(err, ErrPrivateTargetRejected):
		return "private_target_rejected"
	case errors.Is(err, ErrTargetUnresolvable):
		return "target_unresolvable"
	case errors.Is(err, ErrCredentialsUnavailable):
		return "credentials_unavailable"
	case errors.Is(err, ErrProbeDialingNotConfigured):
		return "probe_dialing_not_configured"
	case errors.Is(err, ErrClientBuildFailed):
		return "client_build_failed"
	default:
		return "client_build_failed"
	}
}

func isFatalDialError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrTargetUnresolvable) || errors.Is(err, ErrPrivateTargetRejected) {
		return false
	}
	return errors.Is(err, ErrCredentialsUnavailable) || errors.Is(err, ErrProbeDialingNotConfigured) || errors.Is(err, ErrClientBuildFailed)
}

func (r *DefaultRunner) recordNotExecuted(parent context.Context, run *domain.ProbeRun, nodes []domain.Node, kinds []domain.ProbeKind, runCtx context.Context, budget *platform.BodyBudget) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 5*time.Second)
	defer cancel()
	meter, _ := runCtx.Value(runMeterKey{}).(*runMeter)
	seen := make(map[string]bool)
	baseline := make(map[string]domain.ProbeVerdict)
	if meter != nil {
		meter.mu.Lock()
		for key, value := range meter.seen {
			seen[key] = value
		}
		for key, value := range meter.baseline {
			baseline[key] = value
		}
		meter.mu.Unlock()
	}
	limit, used := budget.Snapshot()
	for _, node := range nodes {
		for _, kind := range kinds {
			if seen[node.LogicalID+"/"+string(kind)] {
				continue
			}
			reason := "not_scheduled"
			if verdict, done := baseline[node.LogicalID]; kind != domain.ProbeKindBaseline && done && verdict != domain.VerdictAvailable {
				reason = "dependency_skipped"
			} else if used >= limit {
				reason = "budget_not_executed"
			} else if errors.Is(context.Cause(runCtx), queue.ErrSchedulerClosed) {
				reason = "scheduler_closed"
			} else if errors.Is(context.Cause(runCtx), context.DeadlineExceeded) {
				reason = "deadline_exceeded"
			} else if runCtx.Err() != nil {
				reason = "cancelled"
			}
			if ledger, ok := r.runs.(domain.ProbeItemRepository); ok {
				state := "skipped"
				if reason == "deadline_exceeded" {
					state = "expired"
				} else if reason == "cancelled" {
					state = "cancelled"
				}
				err := ledger.TransitionItem(ctx, domain.ProbeItemID(run.ID, node.LogicalID, kind), state, reason)
				// Dedupe/preemption or cancellation may already have terminalized this
				// item. Only a known transition conflict is harmless; I/O is not.
				if de, ok := domain.AsDomainError(err); err != nil && (!ok || de.Code != "item_terminal_or_out_of_order") {
					return err
				}
				if kind != domain.ProbeKindBaseline {
					continue
				}
			}
			now := r.clock().UTC()
			prof := profileForKind(kind)
			obs := &domain.ProbeObservation{ID: domain.MustNewUUIDv7(), ProbeRunID: run.ID, NodeLogicalID: node.LogicalID, Kind: kind, Verdict: domain.VerdictSkipped, ObservedAt: now, RedactedSummary: "reason=" + reason,
				Attempt: &domain.ProbeAttemptEvidence{Executed: false, Category: reason, Reason: reason, RawVerdict: domain.VerdictSkipped, ConfigFingerprint: nodeFingerprint(node), ConfigRevision: run.ConfigRevision, Profile: prof.Version, Contract: prof.Contract, Engine: mihomo.CoreVersion(), Source: "csp-runner", AttemptID: run.ID + "/" + node.LogicalID + "/" + string(kind), StartedAt: run.CreatedAt, FinishedAt: now, BudgetLimit: limit, BudgetUsed: used}}
			obs.EvidenceDigest = domain.ComputeProbeEvidenceDigest(run.ID, node.LogicalID, prof.Version, obs.Verdict, 0, reason)
			if node.ConnectionRevision > 0 {
				rev := node.ConnectionRevision
				obs.ConnectionRevision = &rev
			}
			obs.SyncEvidenceData()
			if err := r.observations.Create(ctx, obs); err != nil {
				return fmt.Errorf("persist unexecuted probe evidence: %w", err)
			}
		}
	}
	return nil
}

func (r *DefaultRunner) executeTask(ctx context.Context, run *domain.ProbeRun, node domain.Node, kind domain.ProbeKind, session *nodeSession) error {
	_, err := r.executeTaskWithVerdict(ctx, run, node, kind, session)
	return err
}

func (r *DefaultRunner) executeTaskWithVerdict(ctx context.Context, run *domain.ProbeRun, node domain.Node, kind domain.ProbeKind, session *nodeSession) (domain.ProbeVerdict, error) {
	// Scheduler owns cancellation but intentionally creates a fresh context.
	// Restore only our frozen run allocation from the session, not arbitrary values.
	if session != nil {
		if meter := session.sessionCtx.Value(runMeterKey{}); meter != nil {
			ctx = context.WithValue(ctx, runMeterKey{}, meter)
		}
	}
	prof := profileForKind(kind)
	if kind == domain.ProbeKindSpeed && r.speedBudget != nil {
		if r.speedBudget.MaxBytesPerRequest > 0 {
			prof.SpeedBudget.MaxBytesPerRequest = r.speedBudget.MaxBytesPerRequest
		}
		if r.speedBudget.Deadline > 0 {
			prof.SpeedBudget.Deadline = r.speedBudget.Deadline
		}
	}
	start := r.clock()
	timeout := r.budget.TaskTimeout
	if meter, ok := ctx.Value(runMeterKey{}).(*runMeter); ok {
		timeout = meter.taskTimeout
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	if kind == domain.ProbeKindSpeed && prof.SpeedBudget.Deadline > 0 {
		speedDeadline := prof.SpeedBudget.Deadline
		if speedDeadline+2*time.Second < timeout {
			timeout = speedDeadline + 2*time.Second
		}
	}
	taskCtx, taskCancel := context.WithTimeout(ctx, timeout)
	defer taskCancel()
	ctx = taskCtx

	var preparedRisk *riskExecution
	if kind == domain.ProbeKindIPRisk {
		var reason string
		var err error
		preparedRisk, reason, err = r.prepareRiskProvider(ctx)
		if reason != "" || err != nil {
			return domain.VerdictSkipped, r.recordRiskNotExecuted(ctx, run, node, reason, err)
		}
		defer clear(preparedRisk.credential)
	}

	var (
		result          profiles.Result
		latency         int64
		geoCountry      string
		geoIP           string
		failureReason   string
		platformsMap    map[string]domain.PlatformCapability
		speedCap        domain.PlatformCapability
		speedThroughput *float64
		ipRiskScore     string
		ipRiskCap       domain.PlatformCapability
		riskProjection  *domain.IPRiskObservation
		riskCollectErr  error
	)
	if kind == domain.ProbeKindSpeed {
		result.OptIn = true
	}

	var (
		client  *http.Client
		dialErr error
	)
	if session != nil {
		client, dialErr = session.getOrCreateClient(ctx, r.dialer)
	} else {
		var cleanup func() error
		dialer := r.dialer
		if dialer == nil {
			dialer = defaultNodeDialer
		}
		client, cleanup, dialErr = dialer(ctx, node)
		if cleanup != nil {
			defer cleanup()
		}
		if dialErr == nil && client != nil && client.CheckRedirect == nil {
			client = cloneClient(client)
			client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
		}
	}

	recorder := &platform.ResponseRecorder{}
	meter, _ := ctx.Value(runMeterKey{}).(*runMeter)
	if meter == nil {
		meter = &runMeter{budget: platform.NewBodyBudget(r.budget.MaxTotalBytes)}
	}
	if client != nil {
		// The run's frozen task deadline owns timeout policy. A shared client's
		// construction-time timeout must not silently cap later settings edits.
		client = cloneClient(client)
		client.Timeout = timeout
		client = platform.BudgetClient(client, ctx, meter.budget, recorder, meter.cancel)
		// A session spans later tasks (including speed), but completed tasks
		// must not keep worker stream slots occupied by idle HTTP connections.
		// The shared transport leaves in-flight sibling requests untouched.
		defer client.CloseIdleConnections()
	}

	if dialErr != nil {
		failureReason = classifyDialFailure(dialErr)
		result.NetworkError = true
		latency = r.clock().Sub(start).Milliseconds()
	} else if client == nil {
		failureReason = "client_build_failed"
		result.NetworkError = true
		latency = r.clock().Sub(start).Milliseconds()
	} else if kind == domain.ProbeKindStreaming {
		reqStart := r.clock()
		var (
			wg  sync.WaitGroup
			nf  domain.PlatformCapability
			yt  domain.PlatformCapability
			dis domain.PlatformCapability
		)
		platformsMap = map[string]domain.PlatformCapability{}
		if r.platformEnabled("netflix") {
			wg.Add(1)
			go func() { defer wg.Done(); nf = platform.CheckNetflix(ctx, client) }()
		}
		if r.platformEnabled("youtube") {
			wg.Add(1)
			go func() { defer wg.Done(); yt = platform.CheckYoutube(ctx, client) }()
		}
		if r.platformEnabled("disney") {
			wg.Add(1)
			go func() { defer wg.Done(); dis = platform.CheckDisney(ctx, client) }()
		}
		wg.Wait()
		latency = r.clock().Sub(reqStart).Milliseconds()
		if r.platformEnabled("netflix") {
			platformsMap["netflix"] = nf
		}
		if r.platformEnabled("youtube") {
			platformsMap["youtube"] = yt
		}
		if r.platformEnabled("disney") {
			platformsMap["disney"] = dis
		}
		result.ContractMatched = true
		result.ContractVersion = prof.Contract
	} else if kind == domain.ProbeKindAI {
		reqStart := r.clock()
		var (
			wg     sync.WaitGroup
			oai    domain.PlatformCapability
			claude domain.PlatformCapability
			gem    domain.PlatformCapability
			ag     domain.PlatformCapability
		)
		platformsMap = map[string]domain.PlatformCapability{}
		if r.platformEnabled("openai") {
			wg.Add(1)
			go func() { defer wg.Done(); oai = platform.CheckOpenAI(ctx, client) }()
		}
		if r.platformEnabled("claude") {
			wg.Add(1)
			go func() { defer wg.Done(); claude = platform.CheckClaude(ctx, client) }()
		}
		if r.platformEnabled("gemini") {
			wg.Add(1)
			go func() { defer wg.Done(); gem = platform.CheckGemini(ctx, client) }()
		}
		if r.platformEnabled("antigravity") {
			wg.Add(1)
			go func() { defer wg.Done(); ag = platform.CheckAntigravity(ctx, client) }()
		}
		wg.Wait()
		latency = r.clock().Sub(reqStart).Milliseconds()
		if r.platformEnabled("openai") {
			platformsMap["openai"] = oai
		}
		if r.platformEnabled("claude") {
			platformsMap["claude"] = claude
		}
		if r.platformEnabled("gemini") {
			platformsMap["gemini"] = gem
		}
		if r.platformEnabled("antigravity") {
			platformsMap["antigravity"] = ag
		}
		result.ContractMatched = true
		result.ContractVersion = prof.Contract
	} else if kind == domain.ProbeKindSpeed {
		reqStart := r.clock()
		limitBytes := uint64(platform.DefaultDownloadMB * 1024 * 1024)
		if prof.SpeedBudget.MaxBytesPerRequest > 0 {
			limitBytes = uint64(prof.SpeedBudget.MaxBytesPerRequest)
		}
		deadline := platform.DefaultSpeedTimeout
		if prof.SpeedBudget.Deadline > 0 {
			deadline = prof.SpeedBudget.Deadline
		}
		var speedErr error
		speedCap, speedErr = platform.CheckSpeed(ctx, client, nil, "", limitBytes, deadline)
		latency = r.clock().Sub(reqStart).Milliseconds()
		if latency <= 0 && speedCap.LatencyMS != nil {
			latency = *speedCap.LatencyMS
		}
		var actualBytes int64
		if idx := strings.Index(speedCap.Summary, "bytes_read="); idx != -1 {
			_, _ = fmt.Sscanf(speedCap.Summary[idx:], "bytes_read=%d", &actualBytes)
		}
		speedThroughput = speedCap.Throughput
		if actualBytes > 0 {
			result.BytesRead = actualBytes
			if latency > 0 {
				kbps := (float64(actualBytes) / 1024.0) * 1000.0 / float64(latency)
				speedThroughput = &kbps
				throughputKbps := (actualBytes * 8) / latency
				budgetTag := ""
				if strings.Contains(speedCap.Summary, "[speed_budget_limited]") {
					budgetTag = " [speed_budget_limited]"
				}
				speedCap.Summary = fmt.Sprintf("%.1f KB/s (read %d bytes in %d ms) bytes_read=%d throughput_kbps=%d%s",
					kbps, actualBytes, latency, actualBytes, throughputKbps, budgetTag)
			}
		}
		if speedErr != nil {
			failureReason = speedCap.Reason
			if errors.Is(speedErr, context.DeadlineExceeded) || (ctx.Err() == context.DeadlineExceeded) {
				result.DeadlineExceeded = true
			} else {
				result.NetworkError = true
			}
		} else if speedCap.Verdict != domain.VerdictAvailable && speedCap.Reason != "" {
			failureReason = speedCap.Reason
		}
		result.ContractMatched = (speedCap.Verdict == domain.VerdictAvailable)
		result.ContractVersion = prof.Contract
		if speedCap.Verdict == domain.VerdictAvailable {
			result.StatusCode = http.StatusOK
		} else if idx := strings.Index(speedCap.Summary, "HTTP "); idx != -1 {
			var code int
			if _, err := fmt.Sscanf(speedCap.Summary[idx:], "HTTP %d", &code); err == nil {
				result.StatusCode = code
			}
		}
	} else if kind == domain.ProbeKindIPRisk {
		reqStart := r.clock()
		// Geo, when explicitly selected, has already completed for this node.
		// Reuse its validated identity only within this run/session; IP-risk-only
		// runs still resolve their own exit identity before scoring.
		riskProjection, ipRiskCap, riskCollectErr = r.collectRisk(ctx, node, client, meter.getGeoIP(node.LogicalID), preparedRisk)
		latency = r.clock().Sub(reqStart).Milliseconds()
		if latency <= 0 && ipRiskCap.LatencyMS != nil {
			latency = *ipRiskCap.LatencyMS
		}
		ipRiskScore = ipRiskCap.RiskScore
		if ipRiskCap.Verdict == domain.VerdictAvailable {
			if _, ok := platform.ParseRiskScore(ipRiskScore); ok {
				result.ContractMatched = true
				result.StatusCode = http.StatusOK
			} else {
				ipRiskCap.Verdict = domain.VerdictError
				ipRiskCap.Reason = "contract_drift"
				ipRiskCap.Summary = "Score Unavailable"
				ipRiskScore = ""
				result.ContractMatched = false
				failureReason = "contract_drift"
			}
		} else {
			result.ContractMatched = false
			failureReason = ipRiskCap.Reason
			if ipRiskCap.Verdict == domain.VerdictError {
				result.NetworkError = true
			}
		}
	} else {
		reqURL := probeURLForKind(kind)
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
		if reqErr != nil {
			failureReason = "request_build_failed"
			result.NetworkError = true
			latency = r.clock().Sub(start).Milliseconds()
		} else {
			req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; CSP-Probe/1.0)")
			reqStart := r.clock()
			req = req.WithContext(ctx)
			resp, doErr := client.Do(req)

			if doErr != nil {
				latency = r.clock().Sub(reqStart).Milliseconds()
				if errors.Is(doErr, context.DeadlineExceeded) || (ctx.Err() == context.DeadlineExceeded) {
					failureReason = "timeout"
					result.DeadlineExceeded = true
				} else {
					var dnsErr *net.DNSError
					if errors.As(doErr, &dnsErr) {
						failureReason = "dns_error"
						result.DNSError = true
					} else {
						failureReason = "transport_error"
						result.NetworkError = true
					}
				}
			} else if resp == nil || resp.Body == nil {
				latency = r.clock().Sub(reqStart).Milliseconds()
				failureReason = "transport_error"
				result.NetworkError = true
			} else {
				readLimit := r.budget.MaxResponseBytes
				var body []byte
				var readErr error
				if kind == domain.ProbeKindBaseline {
					if readLimit > 64<<10 {
						readLimit = 64 << 10
					}
					body, readErr = io.ReadAll(io.LimitReader(resp.Body, readLimit))
				} else {
					body, readErr = readBoundedResponse(resp.Body, readLimit)
				}
				_ = resp.Body.Close()
				latency = r.clock().Sub(reqStart).Milliseconds()

				if readErr != nil {
					if errors.Is(readErr, context.DeadlineExceeded) || (ctx.Err() == context.DeadlineExceeded) {
						failureReason = "timeout"
						result.DeadlineExceeded = true
						result.BytesRead = int64(len(body))
					} else {
						failureReason = "transport_error"
						result.NetworkError = true
						result.BytesRead = int64(len(body))
					}
				} else {
					result.StatusCode = resp.StatusCode
					result.Body = body
					result.BytesRead = int64(len(body))
					result.ContractVersion = prof.Contract

					switch kind {
					case domain.ProbeKindBaseline:
						result.ContractMatched = resp.StatusCode >= 200 && resp.StatusCode < 300
					case domain.ProbeKindGeo:
						if resp.StatusCode == http.StatusOK {
							if cand, err := identity.ExtractCandidate(body); err == nil {
								result.ContractMatched = true
								geoCountry = cand.NormalizedCountryCode()
								geoIP = cand.NormalizedIP()
							}
						}
					default:
						result.ContractMatched = false
					}
				}
			}
		}
	}

	// Freeze the control state at completion of the work, before persistence.
	// A later cancellation must not erase a node result already obtained.
	var runStopErr error
	if session != nil {
		runStopErr = session.sessionCtx.Err()
	}
	controlErr := ctx.Err()
	if controlErr == nil {
		controlErr = runStopErr
	}
	responses, responseErr := recorder.Snapshot()
	var bodyBytes int64
	for _, response := range responses {
		bodyBytes += response.Bytes
	}
	// Keep actual status/body observations even if reading or a later stage failed.
	if result.StatusCode == 0 && len(responses) > 0 {
		result.StatusCode = responses[0].Status
	}
	var eval profiles.Evaluation
	if dialErr != nil || client == nil {
		eval.Verdict = domain.VerdictError
		eval.Reason = failureReason
	} else if kind == domain.ProbeKindSpeed {
		eval.Verdict = speedCap.Verdict
		eval.Reason = speedCap.Reason
	} else if kind == domain.ProbeKindIPRisk {
		eval.Verdict = ipRiskCap.Verdict
		eval.Reason = ipRiskCap.Reason
	} else {
		eval = prof.Evaluate(result)
		if kind == domain.ProbeKindGeo && eval.Verdict == domain.VerdictAvailable && geoCountry != "" {
			meter.setGeoIdentity(node.LogicalID, geoCountry, geoIP)
		}
		if kind == domain.ProbeKindAI || kind == domain.ProbeKindStreaming {
			exitCountry, hasExit := meter.getGeoCountry(node.LogicalID)
			for name, p := range platformsMap {
				if hasExit && exitCountry != "" {
					p.ExitRegion = exitCountry
				}
				if p.Verdict == domain.VerdictAvailable && (p.RegionSource == "service" || p.RegionSource == "cdn_trace") {
					serviceCountry := strings.ToUpper(strings.TrimSpace(p.Region))
					normExit := strings.ToUpper(strings.TrimSpace(exitCountry))
					if isValidCountry(serviceCountry) && isValidCountry(normExit) {
						if serviceCountry != normExit {
							p.Verdict = domain.VerdictAbnormal
							p.Reason = "region_mismatch"
						}
					}
				}
				platformsMap[name] = p
			}
			eval.Verdict, eval.Reason = domain.AggregatePlatformVerdicts(platformsMap)
		}
	}
	if failureReason != "" {
		eval.Reason = failureReason
	}
	if eval.Verdict == "" {
		eval.Verdict = domain.VerdictError
		if eval.Reason == "" {
			eval.Reason = "detection_failed"
		}
	}
	rawVerdict := eval.Verdict
	if ctx.Err() == nil {
		if reason := uniformResponseFailure(responses); reason != "" && reason != "budget_not_executed" && reason != "deadline_exceeded" && reason != "timeout" && reason != "transport_error" {
			eval.Reason = reason
		}
	}
	hasExecutedResponses := false
	for _, resp := range responses {
		if resp.Reason != "budget_not_executed" && resp.Reason != "not_scheduled" {
			hasExecutedResponses = true
			break
		}
	}
	if platformsMap != nil {
		// Each detector classifies its own request interruption. A sibling's
		// budget/cancel/timeout must not erase completed restriction or error
		// evidence, just as it must not erase a completed positive verdict.
		eval.Verdict, eval.Reason = domain.AggregatePlatformVerdicts(platformsMap)
	} else if errors.Is(responseErr, platform.ErrBodyBudget) {
		eval.Verdict = domain.VerdictSkipped
		eval.Reason = "budget_not_executed"
	} else if controlErr != nil {
		if errors.Is(controlErr, context.DeadlineExceeded) {
			eval.Verdict = domain.VerdictSkipped
			if hasExecutedResponses {
				eval.Verdict = domain.VerdictError
			}
			eval.Reason = "deadline_exceeded"
		} else {
			eval.Verdict = domain.VerdictSkipped
			eval.Reason = "cancelled"
		}
	}
	queryEvidence, dnsEnvironment := aggregateDNSFailures(responses, dialErr, controlErr)
	// A detector's completed result is independent evidence too. Never replace
	// available/restricted/abnormal or skipped outcomes with DNS infrastructure.
	if dnsEnvironment && eval.Verdict != domain.VerdictError {
		dnsEnvironment = false
		queryEvidence.Stage, queryEvidence.Code, queryEvidence.Environment = "", "", false
	}
	if dnsEnvironment {
		eval.Verdict, eval.Reason = domain.VerdictError, queryEvidence.Code
	}
	now := r.clock().UTC()
	if riskProjection != nil && eval.Verdict == domain.VerdictAvailable {
		now = riskProjection.ObservedAt
	}
	category := string(eval.Verdict)
	if eval.Verdict == domain.VerdictError {
		category = "fail"
	}
	if eval.Reason == "budget_not_executed" || eval.Reason == "cancelled" || eval.Reason == "deadline_exceeded" {
		category = eval.Reason
	}
	if dnsEnvironment {
		category = "environment"
	}
	limit, used := meter.budget.Snapshot()
	// A queued older baseline can start after a newer request has already
	// completed or been rejected. Use the same accepted-attempt clock as
	// nonexecution; keep actual task start above for latency and time budgets.
	attemptStartedAt := start.UTC()
	if kind == domain.ProbeKindBaseline && !run.CreatedAt.IsZero() {
		attemptStartedAt = run.CreatedAt.UTC()
	}
	attempt := &domain.ProbeAttemptEvidence{Executed: hasExecutedResponses, Category: category, Reason: eval.Reason, RawVerdict: rawVerdict, Status: result.StatusCode, BodyBytes: bodyBytes, ConfigFingerprint: nodeFingerprint(node), ConfigRevision: run.ConfigRevision, Profile: prof.Version, Contract: prof.Contract, ContractSource: "csp-runner", Engine: mihomo.CoreVersion(), Source: "csp-runner", AttemptID: run.ID + "/" + node.LogicalID + "/" + string(kind), StartedAt: attemptStartedAt, FinishedAt: now, BudgetLimit: limit, BudgetUsed: used, Responses: responses, DNSQuery: queryEvidence}
	if session != nil && session.dnsLease != nil {
		attempt.DNS = dnsAttempt(session.dnsLease.Status)
	}
	if kind == domain.ProbeKindBaseline {
		attempt.ContractSource = profiles.BaselineSource
		attempt.LegacyContract = profiles.LegacyBaselineContract
	}
	summary := fmt.Sprintf("profile=%s version=%s verdict=%s reason=%s status=%d latency_ms=%d",
		prof.Kind, prof.Version, eval.Verdict, eval.Reason, result.StatusCode, latency)
	if kind == domain.ProbeKindGeo && geoCountry != "" {
		summary = fmt.Sprintf("%s country=%s", summary, geoCountry)
	}
	if kind == domain.ProbeKindSpeed {
		if speedCap.Summary != "" {
			summary = fmt.Sprintf("%s %s", summary, speedCap.Summary)
		}
		if speedThroughput != nil {
			summary = fmt.Sprintf("%s throughput_kib_per_second=%.1f", summary, *speedThroughput)
		}
	}
	if kind == domain.ProbeKindIPRisk && ipRiskCap.Summary != "" {
		summary = fmt.Sprintf("%s summary=%s", summary, ipRiskCap.Summary)
	}
	if dialErr != nil {
		summary += " error=" + failureReason
	}
	obsSubTier := ""
	obsRegion := geoCountry
	if kind == domain.ProbeKindStreaming {
		if nf, ok := platformsMap["netflix"]; ok && nf.SubTier != "" {
			obsSubTier = nf.SubTier
			if nf.Region != "" {
				obsRegion = nf.Region
			}
		}
		if obsRegion == "" {
			if yt, ok := platformsMap["youtube"]; ok && yt.Region != "" {
				obsRegion = yt.Region
			} else if dis, ok := platformsMap["disney"]; ok && dis.Region != "" {
				obsRegion = dis.Region
			}
		}
		if obsSubTier == "" {
			if yt, ok := platformsMap["youtube"]; ok && yt.SubTier != "" {
				obsSubTier = yt.SubTier
			} else if dis, ok := platformsMap["disney"]; ok && dis.SubTier != "" {
				obsSubTier = dis.SubTier
			}
		}
	} else if kind == domain.ProbeKindAI {
		if oai, ok := platformsMap["openai"]; ok && oai.SubTier != "" {
			obsSubTier = oai.SubTier
			if oai.Region != "" {
				obsRegion = oai.Region
			}
		}
		if obsRegion == "" {
			if gem, ok := platformsMap["gemini"]; ok && gem.Region != "" {
				obsRegion = gem.Region
			} else if cl, ok := platformsMap["claude"]; ok && cl.Region != "" {
				obsRegion = cl.Region
			}
		}
		if obsSubTier == "" {
			if gem, ok := platformsMap["gemini"]; ok && gem.SubTier != "" {
				obsSubTier = gem.SubTier
			} else if ag, ok := platformsMap["antigravity"]; ok && ag.SubTier != "" {
				obsSubTier = ag.SubTier
			} else if cl, ok := platformsMap["claude"]; ok && cl.SubTier != "" {
				obsSubTier = cl.SubTier
			}
		}
	}

	var safeDetail *domain.SafeDetail
	if eval.Verdict != domain.VerdictAvailable || dialErr != nil || failureReason != "" {
		code := eval.Reason
		if code == "" {
			code = failureReason
		}
		stage := string(kind)
		if dialErr != nil {
			stage = "dial"
			if code == "" {
				code = "dial_failed"
			}
		}
		if queryEvidence != nil && queryEvidence.Code != "" && controlErr == nil {
			stage, code = queryEvidence.Stage, queryEvidence.Code
		}
		rawMap := map[string]any{
			"dns_query":             queryEvidence,
			"stage":                 stage,
			"code":                  code,
			"transport":             string(node.Protocol),
			"status":                result.StatusCode,
			"elapsed_ms":            int(latency),
			"configured_timeout_ms": int(timeout.Milliseconds()),
		}
		if attempt.DNS != nil {
			rawMap["dns_source"] = attempt.DNS.Source
			rawMap["dns_revision"] = attempt.DNS.SettingsRevision
			rawMap["dns_generation"] = attempt.DNS.Generation
			rawMap["dns_state"] = attempt.DNS.State
			rawMap["dns_node_source"] = attempt.DNS.NodeSource
			rawMap["dns_bootstrap_source"] = attempt.DNS.BootstrapSource
		}
		if coreVer := mihomo.CoreVersion(); coreVer != "" {
			rawMap["core"] = coreVer
		}
		sd := domain.SanitizeSafeDetail(rawMap)
		safeDetail = &sd
	}

	if kind == domain.ProbeKindIPRisk && eval.Verdict != domain.VerdictAvailable {
		ipRiskScore = ""
	}
	obs := &domain.ProbeObservation{
		Attempt:         attempt,
		ID:              domain.MustNewUUIDv7(),
		ProbeRunID:      run.ID,
		NodeLogicalID:   node.LogicalID,
		Kind:            kind,
		Verdict:         eval.Verdict,
		EvidenceDigest:  domain.ComputeProbeEvidenceDigest(run.ID, node.LogicalID, prof.Version, eval.Verdict, result.StatusCode, eval.Reason),
		ObservedAt:      now,
		LatencyMS:       latency,
		RedactedSummary: summary,
		Region:          obsRegion,
		SubTier:         obsSubTier,
		Throughput:      speedThroughput,
		RiskScore:       ipRiskScore,
		Platforms:       platformsMap,
		SafeDetail:      safeDetail,
	}

	if node.ConnectionRevision > 0 {
		revision := node.ConnectionRevision
		obs.ConnectionRevision = &revision
	}
	// Preserve type-only evidence only when this attempt's result survived
	// cancellation/budget evaluation. A restriction must not expose old types.
	riskAccepted := riskProjection != nil && ((eval.Verdict == domain.VerdictAvailable && riskProjection.Score != nil) ||
		(eval.Verdict == domain.VerdictUnknown && riskProjection.Score == nil && eval.Reason == "risk_score_unavailable"))
	if riskAccepted {
		obs.NetworkClass = riskProjection.NetworkClass
		obs.AnonymizerTraits = riskProjection.AnonymizerTraits
	}
	obs.SyncEvidenceData()
	persistCtx, persistCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer persistCancel()
	if meter.seen != nil {
		meter.mu.Lock()
		// The check executed even if persistence fails. Do not replace lost
		// evidence with a fabricated not-executed observation during cleanup.
		meter.seen[node.LogicalID+"/"+string(kind)] = true
		meter.mu.Unlock()
	}
	if ledger, ok := r.runs.(domain.ProbeItemRepository); ok && !attempt.Executed && (failureReason == "" || eval.Reason == "budget_not_executed" || eval.Reason == "cancelled" || eval.Reason == "deadline_exceeded") {
		state := "skipped"
		if eval.Reason == "cancelled" {
			state = "cancelled"
		} else if eval.Reason == "deadline_exceeded" {
			state = "expired"
		}
		if err := ledger.TransitionItem(persistCtx, domain.ProbeItemID(run.ID, node.LogicalID, kind), state, eval.Reason); err != nil {
			return eval.Verdict, errors.Join(err, riskCollectErr)
		}
		if kind != domain.ProbeKindBaseline {
			return eval.Verdict, riskCollectErr
		}
	}
	var persistErr error
	if riskAccepted {
		// Both projections use the one accepted response and current attempt.
		obs.EvidenceDigest = riskProjection.EvidenceDigest
		persistErr = r.persistRiskObservation(persistCtx, obs, riskProjection)
	} else {
		persistErr = r.persistObservation(persistCtx, obs)
	}
	if persistErr != nil || riskCollectErr != nil {
		return eval.Verdict, errors.Join(persistErr, riskCollectErr)
	}
	if meter.seen != nil {
		meter.mu.Lock()
		// Gate results and canonical health answer different questions. A live
		// run's node-local build/DNS/task-timeout failure blocks dependencies
		// even when it cannot establish unhealthy connectivity. Budget stops
		// and control cancellation without a result keep their own attribution.
		if kind == domain.ProbeKindBaseline && meter.baseline != nil && runStopErr == nil &&
			!errors.Is(controlErr, context.Canceled) && !errors.Is(responseErr, platform.ErrBodyBudget) {
			meter.baseline[node.LogicalID] = eval.Verdict
		}
		meter.mu.Unlock()
	}
	if dialErr != nil && isFatalDialError(dialErr) {
		return eval.Verdict, dialErr
	}
	return eval.Verdict, nil
}
