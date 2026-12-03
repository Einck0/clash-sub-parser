// Package probe provides the application service and state machine for probe runs.
package probe

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/queue"
)

const (
	// DefaultRunTimeout is the default deadline duration if not specified.
	DefaultRunTimeout = 10 * time.Minute
	// IdempotencyTTL is the duration within which identical submissions return the existing run.
	IdempotencyTTL = 24 * time.Hour
	// DefaultProbeFreshnessTTL defines the baseline freshness window used for health determination.
	DefaultProbeFreshnessTTL = time.Hour
)

// ScheduleTriggerResult embeds domain.ProbePoolStatus to preserve 100% backward compatibility
// while providing explicit incremental sweep feedback for manual status refresh.
type ScheduleTriggerResult struct {
	domain.ProbePoolStatus
	BatchID        string                 `json:"batch_id,omitempty"`
	BatchState     domain.ProbeBatchState `json:"batch_state,omitempty"`
	DispatchedRuns int                    `json:"dispatched_runs"`
	ScheduledNodes int                    `json:"scheduled_nodes"`
	ScheduledTasks int                    `json:"scheduled_tasks"`
	SkippedNodes   int                    `json:"skipped_nodes"`
	NoDueTasks     bool                   `json:"no_due_tasks"`
	RunIDs         []string               `json:"run_ids,omitempty"`
}

// CreateRunCommand specifies parameters for scheduling a probe run.
type CreateRunCommand struct {
	ActorScope     string
	IdempotencyKey string
	ConfigRevision string
	Deadline       time.Time
	NodeLogicalIDs []string
	Kinds          []domain.ProbeKind
	ManualSpeed    bool
	Target         string // selected or all; empty preserves legacy callers
}

type runController struct {
	done        chan struct{} // closed only after the producer's persistence tail
	ctx         context.Context
	cancel      context.CancelFunc
	deadlineAt  time.Time
	executing   bool // guarded by Service.mu: at most one producer per run
	startFailed bool // local diagnostic when failure persistence was unavailable
	plan        *submissionPlan
}

// Service orchestrates probe run lifecycle, state transitions, idempotency, and cancellation.
type Service struct {
	runs         domain.ProbeRunRepository
	nodes        domain.NodeRepository
	observations domain.ProbeObservationRepository
	scheduler    *queue.Scheduler
	audit        domain.AuditRepository
	schedules    domain.ProbeScheduleRepository
	coordinator  *PeriodicCoordinator
	clock        func() time.Time
	mu           sync.RWMutex
	createMu     sync.Mutex
	active       map[string]*runController
	stopping     bool
	runner       Runner
}

// Option configures Service dependencies.
type Option func(*Service)

// WithRunner sets a default Runner for probe execution.
func WithRunner(r Runner) Option {
	return func(s *Service) {
		s.runner = r
	}
}

// WithNodeRepository sets the node repository for computing node pool and inventory status metrics.
func WithNodeRepository(nodes domain.NodeRepository) Option {
	return func(s *Service) {
		s.nodes = nodes
	}
}

// WithObservationRepository sets the probe observation repository for computing node health metrics.
func WithObservationRepository(observations domain.ProbeObservationRepository) Option {
	return func(s *Service) {
		s.observations = observations
	}
}

// WithScheduler sets the queue scheduler for real-time node probe pool introspection.
func WithScheduler(scheduler *queue.Scheduler) Option {
	return func(s *Service) {
		s.scheduler = scheduler
	}
}

// WithScheduleRepository sets the probe schedule repository for periodic probe coordination.
func WithScheduleRepository(schedules domain.ProbeScheduleRepository) Option {
	return func(s *Service) {
		s.schedules = schedules
	}
}

// WithCoordinator sets the periodic probe coordinator.
func WithCoordinator(coordinator *PeriodicCoordinator) Option {
	return func(s *Service) {
		s.coordinator = coordinator
	}
}

// WithAudit sets an audit repository for probe run events.
func WithAudit(audit domain.AuditRepository) Option {
	return func(s *Service) {
		s.audit = audit
	}
}

// WithClock sets a custom clock function for deterministic time testing.
func WithClock(clock func() time.Time) Option {
	return func(s *Service) {
		s.clock = clock
	}
}

// NewService constructs a new probe application service.
func NewService(runs domain.ProbeRunRepository, opts ...Option) *Service {
	s := &Service{
		runs:   runs,
		clock:  time.Now,
		active: make(map[string]*runController),
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Create validates and initiates a probe run with 24h idempotency enforcement.
func (s *Service) Create(ctx context.Context, cmd CreateRunCommand) (*domain.ProbeRun, error) {
	s.createMu.Lock()
	defer s.createMu.Unlock()
	s.mu.RLock()
	stopping := s.stopping
	s.mu.RUnlock()
	if stopping {
		return nil, errors.New("probe service stopping")
	}
	key := strings.TrimSpace(cmd.IdempotencyKey)
	if key == "" {
		return nil, domain.NewValidationError("missing_idempotency_key", "idempotency_key is required")
	}

	actor := strings.TrimSpace(cmd.ActorScope)
	if actor == "" {
		actor = "default"
	}

	var fingerprint string
	var normalizeErr error
	cmd, fingerprint, normalizeErr = normalizeSubmission(cmd)
	if normalizeErr != nil {
		return nil, normalizeErr
	}

	now := s.clock().UTC()
	deadline := cmd.Deadline
	if deadline.IsZero() {
		deadline = now.Add(DefaultRunTimeout)
	}

	// 24-hour Idempotency key evaluation
	existing, err := s.runs.GetByIdempotencyKey(ctx, actor, key)
	if err == nil && existing != nil {
		return reuseSubmission(existing, fingerprint, now)
	}
	if err != nil {
		if de, ok := domain.AsDomainError(err); ok {
			if de.Category != domain.CategoryNotFound {
				return nil, err
			}
		} else {
			return nil, err
		}
	}

	if !deadline.After(now) {
		return nil, domain.NewValidationError("invalid_deadline", "deadline must be in the future")
	}
	plan, err := s.prepareSubmission(ctx, cmd)
	if err != nil {
		// Another acceptor can commit while this one resolves mutable
		// inventory. A retry must still return the accepted snapshot even if
		// its targets were removed in that interval.
		if existing, readErr := s.runs.GetByIdempotencyKey(ctx, actor, key); readErr == nil && existing != nil {
			return reuseSubmission(existing, fingerprint, now)
		}
		return nil, err
	}

	runID := domain.MustNewUUIDv7()
	run := domain.ProbeRun{
		RequestFingerprint: fingerprint,
		ID:                 runID,
		IdempotencyKey:     key,
		ActorScope:         actor,
		ConfigRevision:     strings.TrimSpace(cmd.ConfigRevision),
		State:              domain.ProbeRunStateQueued,
		DeadlineAt:         deadline,
		CreatedAt:          now,
		UpdatedAt:          now,
	}

	if creator, ok := s.runs.(domain.ProbePlannedRunRepository); ok && plan != nil {
		err = creator.CreatePlanned(ctx, &run, plan.nodes, plan.kinds)
		if err == nil {
			plan.planned = true
		}
	} else {
		err = s.runs.Create(ctx, &run)
	}
	if err != nil {
		// The database owns uniqueness, not createMu (which only serializes
		// this Service). A competing acceptor may have committed since lookup.
		if de, ok := domain.AsDomainError(err); ok && de.Code == "probe_run_exists" {
			existing, readErr := s.runs.GetByIdempotencyKey(ctx, actor, key)
			if readErr != nil {
				return nil, errors.Join(err, readErr)
			}
			return reuseSubmission(existing, fingerprint, now)
		}
		return nil, err
	}

	runCtx, cancel := context.WithDeadline(context.Background(), deadline)
	s.mu.Lock()
	s.active[runID] = &runController{
		ctx:        runCtx,
		cancel:     cancel,
		deadlineAt: deadline,
		plan:       plan,
	}
	s.mu.Unlock()

	return &run, nil
}

// Get returns the probe run by ID.
func (s *Service) Get(ctx context.Context, id string) (*domain.ProbeRun, error) {
	run, err := s.runs.GetByID(ctx, id)
	if err == nil {
		s.AnnotateExecution(run)
	}
	return run, err
}

// AnnotateExecution exposes only local ownership knowledge. A missing local
// snapshot cannot prove that a foreign producer stopped, so it never mutates SQL.
func (s *Service) AnnotateExecution(run *domain.ProbeRun) {
	// Plan presence, not payload comparability, requires an execution snapshot.
	// Upgraded runs may have a real plan but no submission fingerprint; legacy
	// runs without a plan still must not acquire invented execution history.
	if run == nil || run.IsTerminal() || !run.ProgressAvailable {
		return
	}
	s.mu.RLock()
	ctrl := s.active[run.ID]
	if ctrl == nil || ctrl.plan == nil {
		run.ExecutionNote = "execution_owner_unconfirmed"
	} else if ctrl.startFailed {
		run.ExecutionNote = "execution_start_failed"
	}
	s.mu.RUnlock()
}

// Cancel stops an executing owner before terminal persistence, or directly
// cancels an unstarted/foreign run whose lifecycle this service cannot join.
func (s *Service) Cancel(ctx context.Context, id string) error {
	// Serialize local cancellation snapshots as well as execution admission.
	// Otherwise two queued snapshots can cancel twice, with the second caller
	// reintroducing a tombstone after the first already released the controller.
	s.mu.Lock()
	run, err := s.runs.GetByID(ctx, id)
	if err != nil {
		s.mu.Unlock()
		return err
	}

	if run.IsTerminal() {
		s.mu.Unlock()
		if run.State == domain.ProbeRunStateCancelled {
			return nil
		}
		return domain.NewConflictError("terminal_state",
			fmt.Sprintf("cannot cancel probe run %s in terminal state %s", id, run.State))
	}

	wasQueued := run.State == domain.ProbeRunStateQueued
	ctrl := s.active[id]
	var producerDone <-chan struct{}
	if ctrl != nil && ctrl.executing {
		// The owner must persist known item reasons before the run terminal
		// trigger closes pending work. Cancelling the run row first would turn
		// established baseline dependencies into generic cancelled items.
		producerDone = ctrl.done
	} else {
		if err := run.TransitionTo(domain.ProbeRunStateCancelled); err != nil {
			s.mu.Unlock()
			return err
		}
		if err := s.runs.UpdateState(ctx, id, domain.ProbeRunStateCancelled); err != nil {
			s.mu.Unlock()
			return err
		}
	}

	releaseAdmission := false
	if ctrl != nil {
		// Only a service-owned, not-yet-executing controller proves that no
		// producer can submit. Periodic runners have no Service controller;
		// a queued snapshot can already be stale while they read their nodes.
		releaseAdmission = wasQueued && !ctrl.executing
		ctrl.cancel()
		if releaseAdmission {
			delete(s.active, id)
		}
	}
	s.mu.Unlock()

	if sched := s.resolveScheduler(); sched != nil {
		sched.CancelRun(id)
		if ctrl != nil {
			// The cancelled producer can finish before CancelRun installs its
			// tombstone. Reconcile after admission cancellation, not from the
			// earlier executing snapshot. No controller still means that a
			// direct periodic producer may be alive: never release it here.
			s.mu.RLock()
			releaseAdmission = releaseAdmission || s.active[id] != ctrl
			s.mu.RUnlock()
		}
		if releaseAdmission {
			sched.ReleaseRun(id)
		}
	}

	if producerDone != nil {
		// Join outside Service.mu: executeAdmitted owns controller cleanup and
		// closes done only after its persistence tail and admission release.
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-producerDone:
		}
		current, err := readAcceptedRun(ctx, s.runs, run)
		if err != nil {
			return err
		}
		if current.State == domain.ProbeRunStateCancelled {
			return nil
		}
		if !current.IsTerminal() {
			return domain.NewInternalError("cancel_not_persisted", "probe producer stopped without persisting its terminal result")
		}
		return domain.NewConflictError("terminal_state",
			fmt.Sprintf("cannot cancel probe run %s in terminal state %s", id, current.State))
	}
	return nil
}

// Execute marks the run running and executes the provided workload with cancellation and deadline supervision.
func (s *Service) admitExecution(ctx context.Context, id string) (*domain.ProbeRun, *runController, error) {
	// Serialize execution admission, not the workload. HTTP idempotent retries
	// can both arrive before the first producer has changed the persisted state.
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		return nil, nil, errors.New("probe service stopping")
	}
	if ctrl := s.active[id]; ctrl != nil && ctrl.executing {
		s.mu.Unlock()
		return nil, nil, nil
	}
	run, err := s.runs.GetByID(ctx, id)
	if err != nil {
		s.mu.Unlock()
		return nil, nil, err
	}
	if run.IsTerminal() {
		ctrl := s.active[id]
		release := ctrl != nil && !ctrl.executing
		if release {
			ctrl.cancel()
			delete(s.active, id)
		}
		s.mu.Unlock()
		if release {
			if sched := s.resolveScheduler(); sched != nil {
				sched.ReleaseRun(id)
			}
		}
		return nil, nil, nil
	}
	ctrl := s.active[id]
	if run.ProgressAvailable && (ctrl == nil || ctrl.plan == nil) {
		// A persisted plan cannot reconstruct its credentials/connection
		// snapshot. Do not take over another producer or alter its lifecycle.
		s.mu.Unlock()
		err := domain.NewConflictError("execution_owner_unconfirmed", "this instance cannot launch the accepted snapshot; another instance may still be executing it")
		err.Details = map[string]string{"run_id": run.ID, "state": string(run.State), "deadline_at": run.DeadlineAt.UTC().Format(time.RFC3339Nano)}
		return nil, nil, err
	}
	if ctrl == nil {
		runCtx, cancel := context.WithDeadline(context.Background(), run.DeadlineAt)
		ctrl = &runController{ctx: runCtx, cancel: cancel, deadlineAt: run.DeadlineAt}
		s.active[id] = ctrl
	}
	if run.State == domain.ProbeRunStateQueued {
		startCtx, startCancel := context.WithDeadline(ctx, ctrl.deadlineAt)
		startErr := s.runs.UpdateState(startCtx, id, domain.ProbeRunStateRunning)
		startCancel()
		if startErr != nil {
			// No producer launched. Keep the sole snapshot unless a terminal
			// outcome is confirmed; expose admission failure directly to HTTP.
			ctrl.startFailed = true
			persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			state := domain.ProbeRunStateFailed
			if !ctrl.deadlineAt.After(s.clock().UTC()) {
				state = domain.ProbeRunStateExpired
			}
			failure := domain.NewInternalError("execution_start_failed", "the accepted probe could not start; inspect this run before retrying")
			persistErr := updateRunOutcome(persistCtx, s.runs, id, state, failure)
			current, readErr := readAcceptedRun(persistCtx, s.runs, run)
			cancel()
			release := readErr == nil && current.IsTerminal()
			if release {
				ctrl.cancel()
				delete(s.active, id)
				run = current
			}
			s.mu.Unlock()
			if release {
				if sched := s.resolveScheduler(); sched != nil {
					sched.ReleaseRun(id)
				}
			}
			failure.Details = map[string]string{"run_id": id, "state": string(run.State), "deadline_at": run.DeadlineAt.UTC().Format(time.RFC3339Nano)}
			return nil, nil, errors.Join(failure, startErr, persistErr, readErr)
		}
		run.State = domain.ProbeRunStateRunning
	}
	ctrl.startFailed = false
	ctrl.executing = true
	ctrl.done = make(chan struct{})
	s.mu.Unlock()
	return run, ctrl, nil
}

// Execute performs synchronous admission and waits for the admitted workload.
func (s *Service) Execute(ctx context.Context, id string, fn func(context.Context) error) error {
	run, ctrl, err := s.admitExecution(ctx, id)
	if err != nil || ctrl == nil {
		return err
	}
	return s.executeAdmitted(ctx, run, ctrl, fn)
}

func (s *Service) executeAdmitted(ctx context.Context, run *domain.ProbeRun, ctrl *runController, fn func(context.Context) error) error {
	id := run.ID
	releaseAdmission := true
	defer func() {
		ctrl.cancel()
		s.mu.Lock()
		if s.active[id] == ctrl {
			delete(s.active, id)
		}
		s.mu.Unlock()
		if sched := s.resolveScheduler(); sched != nil && releaseAdmission {
			sched.ReleaseRun(id)
		}
		if ctrl.done != nil {
			close(ctrl.done)
		}
	}()

	// Keep caller context values (enqueue hook, speed admission, trace), while
	// retaining the service-owned deadline and explicit cancellation channel.
	deadlineCtx, deadlineCancel := context.WithDeadline(ctx, ctrl.deadlineAt)
	defer deadlineCancel()
	execCtx, execCancel := context.WithCancel(deadlineCtx)
	if ctrl.plan != nil {
		execCtx = context.WithValue(execCtx, submissionPlanKey{}, ctrl.plan)
	}
	stop := context.AfterFunc(ctrl.ctx, func() {
		// Both contexts have the same deadline. Let deadlineCtx expire itself;
		// cancelling it here would nondeterministically relabel a timeout as a
		// user cancellation when the controller's timer wins the race.
		if errors.Is(ctrl.ctx.Err(), context.Canceled) {
			execCancel()
		}
	})
	defer func() { stop(); execCancel() }()
	if errors.Is(ctrl.ctx.Err(), context.Canceled) {
		execCancel()
	}
	execErr := fn(execCtx)
	if de, ok := domain.AsDomainError(execErr); ok && de.Code == "probe_plan_exists" {
		releaseAdmission = false // the plan owner still owns cancellation admission
		return execErr
	}

	// A disconnected caller must not prevent terminal persistence. A runner may
	// already have persisted cancellation/expiration; never replace that fact.
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	current, err := readAcceptedRun(persistCtx, s.runs, run)
	if err != nil {
		return errors.Join(execErr, err)
	}
	if current.IsTerminal() {
		return execErr
	}
	state := domain.ProbeRunStateSucceeded
	switch {
	case errors.Is(execErr, context.DeadlineExceeded), errors.Is(deadlineCtx.Err(), context.DeadlineExceeded), errors.Is(ctrl.ctx.Err(), context.DeadlineExceeded):
		state = domain.ProbeRunStateExpired
	case errors.Is(execErr, context.Canceled), execCtx.Err() != nil:
		state = domain.ProbeRunStateCancelled
	case execErr != nil:
		state = domain.ProbeRunStateFailed
	}
	return errors.Join(execErr, updateRunOutcome(persistCtx, s.runs, id, state, execErr))
}

// ExecuteTasks runs a set of probe tasks through a bounded sliding window queue.
func (s *Service) ExecuteTasks(ctx context.Context, id string, tasks []queue.Task, sched *queue.Scheduler) error {
	if sched == nil {
		return errors.New("scheduler cannot be nil")
	}

	return s.Execute(ctx, id, func(runCtx context.Context) error {
		defer sched.ReleaseRun(id)
		var wg sync.WaitGroup
		var firstErr error
		var errMu sync.Mutex

		for _, task := range tasks {
			task.RunID = id
			task.Context = runCtx

			origExecute := task.Execute
			origComplete := task.OnComplete

			wg.Add(1)
			task.Execute = func(tCtx context.Context) error {
				if origExecute != nil {
					return origExecute(tCtx)
				}
				return nil
			}
			task.OnComplete = func(err error) {
				defer wg.Done()
				if err != nil {
					errMu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					errMu.Unlock()
				}
				if origComplete != nil {
					origComplete(err)
				}
			}

			if err := sched.Submit(task); err != nil {
				wg.Done()
				// Earlier accepted tasks still own callbacks/resources. Cancel and
				// join them before closing this run or releasing admission state.
				sched.CancelRun(id)
				wg.Wait()
				return err
			}
		}

		// Wait for run completion or context done
		done := make(chan struct{})
		go func() {
			wg.Wait()
			close(done)
		}()

		select {
		case <-runCtx.Done():
			sched.CancelRun(id)
			<-done
			return runCtx.Err()
		case <-done:
			return firstErr
		}
	})
}

// ExpireStaleRuns finds active runs past their deadline and transitions them to expired.
func (s *Service) ExpireStaleRuns(ctx context.Context) (int, error) {
	if recovery, ok := s.runs.(domain.ProbeRunRecovery); ok {
		count, err := recovery.RecoverExpiredRuns(ctx, s.clock().UTC())
		if err != nil {
			return 0, err
		}
		sched := s.resolveScheduler()
		s.mu.Lock()
		var expiredControllers = make(map[string]*runController)
		for id, ctrl := range s.active {
			if !ctrl.deadlineAt.After(s.clock().UTC()) {
				ctrl.cancel()
				if !ctrl.executing {
					delete(s.active, id)
				} else {
					expiredControllers[id] = ctrl
				}
			}
		}
		s.mu.Unlock()
		if sched != nil {
			for id, ctrl := range expiredControllers {
				sched.CancelRun(id)
				s.mu.RLock()
				finished := s.active[id] != ctrl
				s.mu.RUnlock()
				if finished {
					sched.ReleaseRun(id)
				}
			}
		}
		return int(count), nil
	}
	active, err := s.runs.ListActive(ctx)
	if err != nil {
		return 0, err
	}

	now := s.clock().UTC()
	expiredCount := 0

	for _, run := range active {
		if now.After(run.DeadlineAt) {
			if err := s.runs.UpdateState(ctx, run.ID, domain.ProbeRunStateExpired); err == nil {
				expiredCount++
				s.mu.Lock()
				if ctrl, ok := s.active[run.ID]; ok {
					ctrl.cancel()
					delete(s.active, run.ID)
				}
				s.mu.Unlock()
			}
		}
	}

	return expiredCount, nil
}

// Runner returns the configured Runner if any.
func (s *Service) Runner() Runner {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.runner
}

// SetRunner sets or replaces the Runner.
func (s *Service) SetRunner(r Runner) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runner = r
}

// StartRun admits a producer before returning to HTTP. Execution failures after
// admission are recorded by executeAdmitted; admission failures are never lost
// behind a timer or an asynchronous HTTP goroutine.
func (s *Service) StartRun(ctx context.Context, runID string, nodeIDs []string, kinds []domain.ProbeKind) error {
	run, ctrl, err := s.admitExecution(ctx, runID)
	if err != nil || ctrl == nil {
		return err
	}
	go func() {
		_ = s.executeAdmitted(context.WithoutCancel(ctx), run, ctrl, s.runWorkload(runID, nodeIDs, kinds, nil))
	}()
	return nil
}

func (s *Service) runWorkload(runID string, nodeIDs []string, kinds []domain.ProbeKind, runner Runner) func(context.Context) error {
	return func(execCtx context.Context) error {
		if runner == nil {
			runner = s.Runner()
		}
		if runner == nil {
			return errors.New("probe runner is required")
		}
		run, err := s.runs.GetByID(execCtx, runID)
		if err != nil {
			return err
		}
		if plan, ok := execCtx.Value(submissionPlanKey{}).(*submissionPlan); ok {
			nodeIDs = make([]string, len(plan.nodes))
			for i, node := range plan.nodes {
				nodeIDs[i] = node.LogicalID
			}
			kinds = plan.kinds
		}
		return runner.Run(execCtx, run, nodeIDs, kinds)
	}
}

// TriggerRun waits for the producer; callers needing only admission use StartRun.
func (s *Service) TriggerRun(ctx context.Context, runID string, nodeIDs []string, kinds []domain.ProbeKind, runner Runner) error {
	return s.Execute(ctx, runID, s.runWorkload(runID, nodeIDs, kinds, runner))
}

// SetCoordinator configures or updates the periodic probe coordinator.
func (s *Service) SetCoordinator(coordinator *PeriodicCoordinator) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.coordinator = coordinator
}

// GetSchedule returns the current probe schedule configuration.
func (s *Service) GetSchedule(ctx context.Context) (*domain.ProbeSchedule, error) {
	s.mu.RLock()
	repo := s.schedules
	s.mu.RUnlock()
	if repo == nil {
		return nil, domain.NewNotFoundError("probe_schedule_not_available", "probe schedule repository not configured")
	}
	return repo.Get(ctx)
}

// UpdateSchedule updates probe schedule parameters and re-arms the periodic coordinator.
func (s *Service) UpdateSchedule(ctx context.Context, req domain.UpdateProbeScheduleRequest) (*domain.ProbeSchedule, error) {
	s.mu.RLock()
	repo := s.schedules
	coord := s.coordinator
	s.mu.RUnlock()

	if repo == nil {
		return nil, domain.NewNotFoundError("probe_schedule_not_available", "probe schedule repository not configured")
	}

	current, err := repo.Get(ctx)
	if err != nil {
		return nil, err
	}

	updated := *current
	updated.KindIntervalsSeconds = current.CompleteIntervals()
	changed := false

	if req.Enabled != nil && *req.Enabled != updated.Enabled {
		updated.Enabled = *req.Enabled
		changed = true
	}
	for kind, seconds := range req.KindIntervalsSeconds {
		if previous, ok := updated.KindIntervalsSeconds[kind]; !ok || previous != seconds {
			updated.KindIntervalsSeconds[kind] = seconds
			changed = true
		}
	}
	if req.Kinds != nil {
		updated.Kinds = *req.Kinds
		changed = true
	}

	if err := updated.Validate(); err != nil {
		return nil, err
	}

	now := s.clock().UTC()
	if changed {
		updated.Generation++
		if updated.Enabled {
			// Trigger immediate lightweight sweep upon enabling or configuration change
			updated.NextDueAt = &now
		} else {
			updated.NextDueAt = nil
		}
	} else if updated.Enabled && (updated.NextDueAt == nil || updated.NextDueAt.Before(now)) {
		updated.NextDueAt = &now
	}

	if err := repo.Update(ctx, &updated); err != nil {
		return nil, err
	}

	if coord != nil {
		coord.Wake()
	}

	return &updated, nil
}

// ListBatches returns paginated probe execution batches.
func (s *Service) ListBatches(ctx context.Context, page, pageSize int) ([]domain.ProbeBatch, int, error) {
	s.mu.RLock()
	repo := s.schedules
	s.mu.RUnlock()
	if repo == nil {
		return nil, 0, domain.NewNotFoundError("probe_schedule_not_available", "probe schedule repository not configured")
	}
	return repo.ListBatches(ctx, page, pageSize)
}

// GetBatch returns a specific probe batch by ID.
func (s *Service) GetBatch(ctx context.Context, id string) (*domain.ProbeBatch, error) {
	s.mu.RLock()
	repo := s.schedules
	s.mu.RUnlock()
	if repo == nil {
		return nil, domain.NewNotFoundError("probe_schedule_not_available", "probe schedule repository not configured")
	}
	return repo.GetBatchByID(ctx, id)
}

// CancelBatch cancels an in-flight periodic probe batch and cascades cancellation to all associated runs.
func (s *Service) CancelBatch(ctx context.Context, id string) error {
	s.mu.RLock()
	repo := s.schedules
	coord := s.coordinator
	s.mu.RUnlock()

	if repo == nil {
		return domain.NewNotFoundError("probe_schedule_not_available", "probe schedule repository not configured")
	}

	batch, err := repo.GetBatchByID(ctx, id)
	if err != nil {
		return err
	}

	if batch.State.IsTerminal() {
		if batch.State == domain.ProbeBatchStateCancelled {
			return nil
		}
		return domain.NewConflictError("terminal_state",
			fmt.Sprintf("cannot cancel probe batch %s in terminal state %s", id, batch.State))
	}

	if err := batch.TransitionTo(domain.ProbeBatchStateCancelled); err != nil {
		return err
	}

	if err := repo.UpdateBatch(ctx, batch); err != nil {
		return err
	}

	if coord != nil {
		coord.CancelBatch(id)
	}

	for _, runID := range batch.RunIDs {
		_ = s.Cancel(ctx, runID)
	}

	return nil
}

// SetNodeRepository sets or replaces the node repository used for pool status metrics.
func (s *Service) SetNodeRepository(nodes domain.NodeRepository) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nodes = nodes
}

// SetObservationRepository sets or replaces the probe observation repository used for pool status metrics.
func (s *Service) SetObservationRepository(observations domain.ProbeObservationRepository) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.observations = observations
}

// SetScheduler sets or replaces the queue scheduler used for pool status introspection.
func (s *Service) SetScheduler(scheduler *queue.Scheduler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scheduler = scheduler
}

func (s *Service) resolveScheduler() *queue.Scheduler {
	s.mu.RLock()
	sched := s.scheduler
	runner := s.runner
	s.mu.RUnlock()
	if sched != nil {
		return sched
	}
	if dr, ok := runner.(*DefaultRunner); ok && dr != nil {
		return dr.scheduler
	}
	if sp, ok := runner.(interface{ Scheduler() *queue.Scheduler }); ok && sp != nil {
		return sp.Scheduler()
	}
	return nil
}

func (s *Service) resolveNodesRepo() domain.NodeRepository {
	s.mu.RLock()
	nodes := s.nodes
	runner := s.runner
	coord := s.coordinator
	s.mu.RUnlock()
	if nodes != nil {
		return nodes
	}
	if dr, ok := runner.(*DefaultRunner); ok && dr != nil && dr.nodes != nil {
		return dr.nodes
	}
	if coord != nil && coord.nodes != nil {
		return coord.nodes
	}
	return nil
}

func (s *Service) resolveObservationsRepo() domain.ProbeObservationRepository {
	s.mu.RLock()
	obs := s.observations
	runner := s.runner
	s.mu.RUnlock()
	if obs != nil {
		return obs
	}
	if dr, ok := runner.(*DefaultRunner); ok && dr != nil && dr.observations != nil {
		return dr.observations
	}
	return nil
}

// GetNodePoolState returns the real-time probe pool state ("probing", "queued", or "idle") for a node.
func (s *Service) GetNodePoolState(logicalID string) string {
	sched := s.resolveScheduler()
	if sched == nil {
		return "idle"
	}
	return sched.GetNodePoolState(logicalID)
}

func classifyNodeHealthFromObservations(obsByKind map[domain.ProbeKind]domain.ProbeObservation) string {
	if len(obsByKind) == 0 {
		return "unknown"
	}
	var (
		hasAvailable bool
		hasDegraded  bool
		hasUnhealthy bool
	)
	mapVerdict := func(verdict domain.ProbeVerdict) string {
		switch strings.ToLower(strings.TrimSpace(string(verdict))) {
		case string(domain.VerdictAvailable), "healthy":
			return "healthy"
		case string(domain.VerdictRestricted), string(domain.VerdictStale), "degraded":
			return "degraded"
		case string(domain.VerdictError), "unreachable", "unhealthy":
			return "unhealthy"
		default:
			return "unknown"
		}
	}
	for _, obs := range obsByKind {
		switch mapVerdict(obs.Verdict) {
		case "healthy":
			hasAvailable = true
		case "degraded":
			hasDegraded = true
		case "unhealthy":
			hasUnhealthy = true
		}
	}
	if baselineObs, hasBaseline := obsByKind[domain.ProbeKindBaseline]; hasBaseline {
		status := mapVerdict(baselineObs.Verdict)
		if status != "unknown" {
			return status
		}
	}
	if hasUnhealthy && !hasAvailable {
		return "unhealthy"
	}
	if hasDegraded {
		return "degraded"
	}
	if hasAvailable {
		return "healthy"
	}
	return "unknown"
}

// GetPoolActivity is the lightweight polling view. It snapshots only live queue
// membership; it does not scan inventory or compute saved health statistics.
func (s *Service) GetPoolActivity() queue.PoolQueueSnapshot {
	if sched := s.resolveScheduler(); sched != nil {
		return sched.SnapshotNodePool()
	}
	return queue.PoolQueueSnapshot{Unit: "node_lifecycle", Tasks: []queue.PoolTask{}, ProbingNodeIDs: []string{}, QueuedNodeIDs: []string{}}
}

// GetPoolStatus aggregates real-time node probe pool counts and active node health statistics.
func (s *Service) GetPoolStatus(ctx context.Context) (*domain.ProbePoolStatus, error) {
	status := &domain.ProbePoolStatus{
		ProbingNodeIDs: []string{},
		QueuedNodeIDs:  []string{},
		UpdatedAt:      s.clock().UTC(),
	}

	if sched := s.resolveScheduler(); sched != nil {
		snap := sched.SnapshotNodePool()
		if snap.ProbingNodeIDs != nil {
			status.ProbingNodeIDs = snap.ProbingNodeIDs
		}
		if snap.QueuedNodeIDs != nil {
			status.QueuedNodeIDs = snap.QueuedNodeIDs
		}
		status.ProbingCount = snap.ProbingCount
		status.QueuedWaitingCount = snap.QueuedWaitingCount
		status.QueueNodesCount = snap.QueueNodesCount
	}

	nodesRepo := s.resolveNodesRepo()
	if nodesRepo == nil {
		return status, nil
	}

	status.Scope = "enabled_subscriptions"
	_, inventoryTotal, err := nodesRepo.List(ctx, domain.NodeFilter{
		Scope:          domain.NodeScopeEnabledSubscriptions,
		ExcludeNotices: true,
		Pagination:     domain.Pagination{Page: 1, PageSize: 1},
	})
	if err != nil {
		return nil, err
	}
	status.InventoryTotal = inventoryTotal

	activeNodes, err := nodesRepo.ListAll(ctx, domain.NodeFilter{
		Scope:          domain.NodeScopeEnabledSubscriptions,
		ActiveOnly:     true,
		ExcludeNotices: true,
	})
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(activeNodes))
	activeIDs := make([]string, 0, len(activeNodes))
	dedupedNodes := make([]domain.Node, 0, len(activeNodes))
	for _, n := range activeNodes {
		if n.LogicalID == "" {
			continue
		}
		if _, exists := seen[n.LogicalID]; !exists {
			seen[n.LogicalID] = struct{}{}
			activeIDs = append(activeIDs, n.LogicalID)
			dedupedNodes = append(dedupedNodes, n)
		}
	}

	status.TotalCount = len(activeIDs)
	status.CandidateTotal = len(activeIDs)
	if status.TotalCount == 0 {
		return status, nil
	}

	obsRepo := s.resolveObservationsRepo()
	if obsRepo == nil {
		status.UndeterminedCount = status.TotalCount
		return status, nil
	}

	latestByNode, err := obsRepo.ListLatestByNodes(ctx, activeIDs, nil)
	if err != nil {
		return nil, err
	}

	now := s.clock().UTC()
	for _, n := range dedupedNodes {
		nodeObs := latestByNode[n.LogicalID]
		cat := domain.ClassifyNodeHealth(nodeObs, n.ConnectionRevision, now, 0)
		switch cat {
		case domain.HealthCategoryHealthy:
			status.HealthyCount++
			status.AvailableCount++
		case domain.HealthCategoryUnhealthy:
			status.UnavailableCount++
		default:
			// Missing or invalid current-revision baseline evidence is unknown; counted in UndeterminedCount, UntestedCount stays 0.
			status.UndeterminedCount++
		}
	}

	return status, nil
}

// TriggerScheduleNow triggers an immediate periodic deduplicated node pool enqueue
// across active nodes and returns the updated ProbePoolStatus.
func (s *Service) TriggerScheduleNow(ctx context.Context) (*ScheduleTriggerResult, error) {
	s.mu.RLock()
	coord := s.coordinator
	schedRepo := s.schedules
	runner := s.runner
	runs := s.runs
	clock := s.clock
	s.mu.RUnlock()

	if coord == nil {
		coord = NewPeriodicCoordinator(
			schedRepo,
			s.resolveNodesRepo(),
			runs,
			runner,
			WithCoordinatorObservations(s.resolveObservationsRepo()),
			WithCoordinatorClock(clock),
		)
	}

	enqueuedCh := make(chan struct{})
	doneCh := make(chan error, 1)
	var summaryMu sync.Mutex
	var sweepSummary SweepSummary

	bgCtx := WithTasksEnqueuedHook(context.Background(), func() {
		close(enqueuedCh)
	})
	bgCtx = withSweepSummaryHook(bgCtx, func(summary SweepSummary) {
		summaryMu.Lock()
		sweepSummary = summary
		summaryMu.Unlock()
	})

	go func() {
		doneCh <- coord.TriggerImmediate(bgCtx)
	}()

	select {
	case <-enqueuedCh:
		select {
		case err := <-doneCh:
			if err != nil {
				return nil, err
			}
		default:
		}
	case err := <-doneCh:
		if err != nil {
			return nil, err
		}
	case <-time.After(2 * time.Second):
	}

	poolStatus, err := s.GetPoolStatus(ctx)
	if err != nil {
		return nil, err
	}

	summaryMu.Lock()
	summary := sweepSummary
	summaryMu.Unlock()

	return &ScheduleTriggerResult{
		ProbePoolStatus: *poolStatus,
		BatchID:         summary.BatchID,
		BatchState:      summary.BatchState,
		DispatchedRuns:  summary.DispatchedRuns,
		ScheduledNodes:  summary.ScheduledNodes,
		ScheduledTasks:  summary.ScheduledTasks,
		SkippedNodes:    summary.SkippedNodes,
		NoDueTasks:      summary.NoDueTasks,
		RunIDs:          summary.RunIDs,
	}, nil
}
