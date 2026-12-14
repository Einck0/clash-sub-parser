package probe

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"clash-sub-parser/internal/domain"
)

const (
	defaultLeaseDuration    = 60 * time.Second
	defaultRunTimeout       = 10 * time.Minute
	defaultMaxTasks         = 512
	defaultSweepInterval    = 1 * time.Minute
	defaultFailureCooldown  = 5 * time.Minute
	defaultSweepQuota       = 512
	defaultRecoveryInterval = 30 * time.Second
)

// SweepSummary captures execution and node coverage metrics for an incremental sweep batch.
type SweepSummary struct {
	BatchID        string                 `json:"batch_id,omitempty"`
	BatchState     domain.ProbeBatchState `json:"batch_state,omitempty"`
	TotalNodes     int                    `json:"total_nodes"`
	DispatchedRuns int                    `json:"dispatched_runs"`
	ScheduledNodes int                    `json:"scheduled_nodes"`
	ScheduledTasks int                    `json:"scheduled_tasks"`
	SkippedNodes   int                    `json:"skipped_nodes"`
	NoDueTasks     bool                   `json:"no_due_tasks"`
	RunIDs         []string               `json:"run_ids,omitempty"`
}

type sweepSummaryCtxKey struct{}

func withSweepSummaryHook(ctx context.Context, fn func(SweepSummary)) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, sweepSummaryCtxKey{}, fn)
}

func notifySweepSummary(ctx context.Context, s SweepSummary) {
	if ctx == nil {
		return
	}
	if fn, ok := ctx.Value(sweepSummaryCtxKey{}).(func(SweepSummary)); ok && fn != nil {
		fn(s)
	}
}

// PeriodicCoordinatorOption configures PeriodicCoordinator options.
type PeriodicCoordinatorOption func(*PeriodicCoordinator)

// WithCoordinatorClock sets a deterministic clock function for testing.
func WithCoordinatorClock(clock func() time.Time) PeriodicCoordinatorOption {
	return func(c *PeriodicCoordinator) {
		c.clock = clock
	}
}

// WithCoordinatorSleep overrides the sleep channel generator for deterministic timer testing.
func WithCoordinatorSleep(sleep func(d time.Duration) <-chan time.Time) PeriodicCoordinatorOption {
	return func(c *PeriodicCoordinator) {
		c.sleep = sleep
	}
}

// WithCoordinatorOwner sets the unique instance owner identifier.
func WithCoordinatorOwner(owner string) PeriodicCoordinatorOption {
	return func(c *PeriodicCoordinator) {
		c.ownerID = owner
	}
}

// WithCoordinatorLeaseDuration configures lease duration for coordination.
func WithCoordinatorLeaseDuration(d time.Duration) PeriodicCoordinatorOption {
	return func(c *PeriodicCoordinator) {
		c.leaseDuration = d
	}
}

// WithCoordinatorRunTimeout sets the timeout applied to periodic probe runs.
func WithCoordinatorRunTimeout(d time.Duration) PeriodicCoordinatorOption {
	return func(c *PeriodicCoordinator) {
		c.runTimeout = d
	}
}

// WithCoordinatorMaxTasks sets the maximum number of probe tasks per single run chunk.
func WithCoordinatorMaxTasks(maxTasks int) PeriodicCoordinatorOption {
	return func(c *PeriodicCoordinator) {
		c.maxTasksPerRun = maxTasks
	}
}

// WithCoordinatorSweepInterval sets the lightweight sweep interval (default: one minute).
func WithCoordinatorSweepInterval(d time.Duration) PeriodicCoordinatorOption {
	return func(c *PeriodicCoordinator) {
		if d > 0 {
			c.sweepInterval = d
		}
	}
}

// WithCoordinatorFailureCooldown sets the cooldown period after a failed probe before retrying.
func WithCoordinatorFailureCooldown(d time.Duration) PeriodicCoordinatorOption {
	return func(c *PeriodicCoordinator) {
		if d > 0 {
			c.failureCooldown = d
		}
	}
}

// WithCoordinatorSweepQuota sets the maximum number of probe tasks scheduled in a single periodic sweep.
func WithCoordinatorSweepQuota(quota int) PeriodicCoordinatorOption {
	return func(c *PeriodicCoordinator) {
		if quota > 0 {
			c.sweepQuota = quota
		}
	}
}

// WithCoordinatorObservations sets the observation repository for incremental expiry checks.
func WithCoordinatorObservations(observations domain.ProbeObservationRepository) PeriodicCoordinatorOption {
	return func(c *PeriodicCoordinator) {
		c.observations = observations
	}
}

// WithCoordinatorSubscriptions sets the subscription repository for source-specific probe policies.
func WithCoordinatorSubscriptions(subscriptions domain.SubscriptionRepository) PeriodicCoordinatorOption {
	return func(c *PeriodicCoordinator) {
		c.subscriptions = subscriptions
	}
}

// WithCoordinatorNodeSources sets the node source repository for source-to-node association resolution.
func WithCoordinatorNodeSources(nodeSources domain.NodeSourceRepository) PeriodicCoordinatorOption {
	return func(c *PeriodicCoordinator) {
		c.nodeSources = nodeSources
	}
}

// WithCoordinatorSourceHistory sets the node source history repository for manual node confirmation checks.
func WithCoordinatorSourceHistory(sourceHistory domain.NodeSourceHistoryRepository) PeriodicCoordinatorOption {
	return func(c *PeriodicCoordinator) {
		c.sourceHistory = sourceHistory
	}
}

// PeriodicCoordinator supervises periodic probe scheduling, lease coordination,
// active node sharding, and graceful drain.
type PeriodicCoordinator struct {
	schedules       domain.ProbeScheduleRepository
	nodes           domain.NodeRepository
	runs            domain.ProbeRunRepository
	observations    domain.ProbeObservationRepository
	subscriptions   domain.SubscriptionRepository
	nodeSources     domain.NodeSourceRepository
	sourceHistory   domain.NodeSourceHistoryRepository
	runner          Runner
	ownerID         string
	leaseDuration   time.Duration
	runTimeout      time.Duration
	maxTasksPerRun  int
	sweepInterval   time.Duration
	failureCooldown time.Duration
	sweepQuota      int
	clock           func() time.Time
	sleep           func(d time.Duration) <-chan time.Time

	mu            sync.Mutex
	activeBatches map[string]context.CancelFunc
	wakeCh        chan struct{}
	ctx           context.Context
	cancel        context.CancelFunc
	wg            sync.WaitGroup
	started       bool
}

// NewPeriodicCoordinator creates a new PeriodicCoordinator.
func NewPeriodicCoordinator(
	schedules domain.ProbeScheduleRepository,
	nodes domain.NodeRepository,
	runs domain.ProbeRunRepository,
	runner Runner,
	opts ...PeriodicCoordinatorOption,
) *PeriodicCoordinator {
	c := &PeriodicCoordinator{
		schedules:       schedules,
		nodes:           nodes,
		runs:            runs,
		runner:          runner,
		ownerID:         "csp-instance-" + domain.MustNewUUIDv7(),
		leaseDuration:   defaultLeaseDuration,
		runTimeout:      defaultRunTimeout,
		maxTasksPerRun:  defaultMaxTasks,
		sweepInterval:   defaultSweepInterval,
		failureCooldown: defaultFailureCooldown,
		sweepQuota:      defaultSweepQuota,
		clock:           time.Now,
		sleep:           time.After,
		activeBatches:   make(map[string]context.CancelFunc),
		wakeCh:          make(chan struct{}, 1),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Start launches the periodic scheduling loop in a background goroutine.
func (c *PeriodicCoordinator) Start(parentCtx context.Context) {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	c.ctx, c.cancel = context.WithCancel(parentCtx)
	c.started = true
	c.wg.Add(1)
	_, recoverRuns := c.runs.(domain.ProbeRunRecovery)
	if recoverRuns {
		c.wg.Add(1)
	}
	c.mu.Unlock()

	go c.runLoop()
	if recoverRuns {
		go c.recoveryLoop()
	}
}

// Stop gracefully signals the scheduling loop to terminate and cancels active periodic tasks.
func (c *PeriodicCoordinator) Stop() {
	c.mu.Lock()
	if !c.started {
		c.mu.Unlock()
		return
	}
	c.cancel()
	// Cancel all active in-flight batch contexts
	for _, cancel := range c.activeBatches {
		cancel()
	}
	c.mu.Unlock()

	c.wg.Wait()
}

// Wake signals the loop to re-evaluate the schedule immediately.
func (c *PeriodicCoordinator) Wake() {
	select {
	case c.wakeCh <- struct{}{}:
	default:
	}
}

// CancelBatch cancels an in-flight batch execution context if running on this instance.
func (c *PeriodicCoordinator) CancelBatch(batchID string) {
	c.mu.Lock()
	if cancel, ok := c.activeBatches[batchID]; ok {
		cancel()
	}
	c.mu.Unlock()
}

// Recover handles startup inspection of legacy/abandoned batches and advances overdue schedules.
func (c *PeriodicCoordinator) Recover(ctx context.Context) error {
	if c.schedules == nil {
		return nil
	}
	now := c.clock().UTC()

	// 1. Recover unfinalized batches whose lease has expired
	page := 1
	for {
		batches, total, err := c.schedules.ListBatches(ctx, page, 50)
		if err != nil {
			return err
		}
		if len(batches) == 0 {
			break
		}
		for _, b := range batches {
			if !b.State.IsTerminal() {
				isExpired := b.LeaseUntil == nil || b.LeaseUntil.Before(now)
				if isExpired {
					if recovery, ok := c.runs.(domain.ProbeBatchRecovery); ok {
						if _, err := recovery.RecoverExpiredBatch(ctx, b.ID, now); err != nil {
							return err
						}
						continue
					}
					b.State = domain.ProbeBatchStateExpired
					b.RedactedError = "batch lease expired during startup recovery"
					_ = c.schedules.UpdateBatch(ctx, &b)

					for _, runID := range b.RunIDs {
						run, err := c.runs.GetByID(ctx, runID)
						if err == nil && !run.IsTerminal() {
							_ = run.TransitionTo(domain.ProbeRunStateExpired)
							_ = c.runs.UpdateState(ctx, run.ID, domain.ProbeRunStateExpired)
						}
					}
				}
			}
		}
		if page*50 >= total {
			break
		}
		page++
	}

	// 2. Advance schedule next_due_at if overdue or legacy far future to avoid delay
	sched, err := c.schedules.Get(ctx)
	if err == nil && sched != nil && sched.Enabled {
		sweepInterval := c.sweepInterval
		if sweepInterval <= 0 {
			sweepInterval = defaultSweepInterval
		}
		// If schedule next_due_at is nil, in the past (overdue), or set far into the future (legacy whole-interval schedule, e.g. 2 hours),
		// correct it to now so that incremental sweep takes effect immediately without waiting.
		if sched.NextDueAt == nil || sched.NextDueAt.Before(now) || sched.NextDueAt.After(now.Add(sweepInterval)) {
			sched.NextDueAt = &now
			_ = c.schedules.Update(ctx, sched)
		}
	}

	return nil
}

// recoveryLoop has its own lifecycle join and bounded cadence. A runner can
// occupy runLoop for an entire batch; orphan deadline recovery must continue.
func (c *PeriodicCoordinator) recoveryLoop() {
	defer c.wg.Done()
	recovery := c.runs.(domain.ProbeRunRecovery)
	for {
		select {
		case <-c.ctx.Done():
			return
		default:
		}
		scanCtx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
		_, err := recovery.RecoverExpiredRuns(scanCtx, c.clock().UTC())
		cancel()
		if err != nil && c.ctx.Err() == nil {
			slog.Warn("probe deadline recovery failed", "reason", "storage_unavailable")
		}
		select {
		case <-c.ctx.Done():
			return
		case <-c.sleep(defaultRecoveryInterval):
		}
	}
}

func (c *PeriodicCoordinator) runLoop() {
	defer c.wg.Done()

	for {
		select {
		case <-c.ctx.Done():
			return
		default:
		}

		sched, err := c.schedules.Get(c.ctx)
		if err != nil && c.ctx.Err() != nil {
			return
		}
		if err != nil {
			slog.Warn("probe schedule read failed", "reason", "storage_unavailable")
		} else if sched == nil {
			slog.Warn("probe schedule read returned no schedule", "reason", "missing_schedule")
		}
		if err != nil || sched == nil || !sched.Enabled {
			// An unavailable or unconfigured schedule pauses dispatch but does
			// not terminate supervision; a later check or wake can recover it.
			select {
			case <-c.ctx.Done():
				return
			case <-c.wakeCh:
				continue
			case <-c.sleep(30 * time.Second):
				continue
			}
		}

		now := c.clock().UTC()
		var delay time.Duration
		if sched.NextDueAt == nil || sched.NextDueAt.IsZero() {
			delay = 0
		} else if sched.NextDueAt.Before(now) || sched.NextDueAt.Equal(now) {
			delay = 0
		} else {
			delay = sched.NextDueAt.Sub(now)
		}

		if delay > 0 {
			select {
			case <-c.ctx.Done():
				return
			case <-c.wakeCh:
				continue
			case <-c.sleep(delay):
			}
		}

		select {
		case <-c.ctx.Done():
			return
		default:
		}

		if err := c.triggerWindow(); err != nil && c.ctx.Err() == nil {
			// A failed schedule update leaves the same due window in storage.
			// Never immediately spin on it; Wake still interrupts the retry wait.
			slog.Warn("probe schedule sweep failed", "reason", "sweep_failed")
			select {
			case <-c.ctx.Done():
				return
			case <-c.wakeCh:
			case <-c.sleep(c.sweepInterval):
			}
		}
	}
}

// TriggerWindow executes a single due window if schedule is enabled.
func (c *PeriodicCoordinator) TriggerWindow() error {
	return c.triggerWindow()
}

// TriggerImmediate forces an immediate periodic probe batch execution, deduplicating
// nodes that are already in the probe pool.
func (c *PeriodicCoordinator) TriggerImmediate(ctx context.Context) error {
	if ctx == nil {
		c.mu.Lock()
		ctx = c.ctx
		c.mu.Unlock()
		if ctx == nil {
			ctx = context.Background()
		}
	}

	var sched domain.ProbeSchedule
	if c.schedules == nil {
		sched = domain.DefaultProbeSchedule()
	} else {
		saved, err := c.schedules.Get(ctx)
		if err != nil {
			return fmt.Errorf("read schedule for immediate sweep: %w", err)
		}
		if saved == nil {
			return errors.New("missing schedule for immediate sweep")
		}
		sched = *saved
	}
	if len(sched.Kinds) == 0 {
		sched.Kinds = []domain.ProbeKind{domain.ProbeKindBaseline}
	}

	now := c.clock().UTC()
	windowAt := now.Truncate(time.Second)

	// Ensure manual trigger window does not collide with scheduled NextDueAt
	if sched.NextDueAt != nil && !sched.NextDueAt.IsZero() {
		if windowAt.Equal(sched.NextDueAt.UTC().Truncate(time.Second)) {
			windowAt = windowAt.Add(-time.Second)
		}
	}

	newBatch := &domain.ProbeBatch{
		ID:         domain.MustNewUUIDv7(),
		WindowAt:   windowAt,
		Generation: sched.Generation,
		Owner:      "",
		State:      domain.ProbeBatchStatePending,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if c.schedules != nil {
		for attempt := 0; attempt < 60; attempt++ {
			newBatch.WindowAt = windowAt
			if err := c.schedules.CreateBatch(ctx, newBatch); err != nil {
				if existing, getErr := c.schedules.GetBatchByWindow(ctx, sched.Generation, windowAt); getErr == nil && existing != nil {
					if existing.State.IsTerminal() {
						windowAt = windowAt.Add(-time.Second)
						newBatch.ID = domain.MustNewUUIDv7()
						continue
					}
					newBatch = existing
					break
				}
				return err
			}
			break
		}
		// Note: Manual refresh must NEVER modify sched.NextDueAt!
	}

	if newBatch.State.IsTerminal() {
		notifySweepSummary(ctx, SweepSummary{
			BatchID:        newBatch.ID,
			BatchState:     newBatch.State,
			TotalNodes:     newBatch.Counts.TotalNodes,
			DispatchedRuns: 0,
			ScheduledNodes: 0,
			ScheduledTasks: 0,
			SkippedNodes:   newBatch.Counts.SkippedNodes,
			NoDueTasks:     true,
			RunIDs:         []string{},
		})
		notifyTasksEnqueued(ctx)
		return nil
	}

	return c.executeBatch(ctx, newBatch, &sched, true)
}

func (c *PeriodicCoordinator) triggerWindow() error {
	c.mu.Lock()
	ctx := c.ctx
	c.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}

	sched, err := c.schedules.Get(ctx)
	if err != nil {
		return err
	}
	if sched == nil {
		return errors.New("missing schedule for periodic sweep")
	}
	if !sched.Enabled {
		return nil
	}

	now := c.clock().UTC()
	if sched.NextDueAt != nil && sched.NextDueAt.After(now) {
		// Not due yet; another instance may have already claimed/advanced this window
		return nil
	}

	var windowAt time.Time
	if sched.NextDueAt != nil && !sched.NextDueAt.IsZero() {
		windowAt = sched.NextDueAt.UTC().Truncate(time.Second)
	} else {
		windowAt = now.Truncate(time.Second)
	}

	// Advance next_due_at to the next lightweight sweep clock tick before execution
	// to prevent catch-up storms. NextDueAt reflects the next sweep, not the full interval.
	sweepInterval := c.sweepInterval
	if sweepInterval <= 0 {
		sweepInterval = defaultSweepInterval
	}
	nextDue := now.Add(sweepInterval)
	sched.NextDueAt = &nextDue
	if err := c.schedules.Update(ctx, sched); err != nil {
		return fmt.Errorf("failed to advance probe schedule next_due_at: %w", err)
	}

	// Find or create batch for (generation, windowAt)
	batch, err := c.schedules.GetBatchByWindow(ctx, sched.Generation, windowAt)
	if err != nil {
		if de, ok := domain.AsDomainError(err); ok && de.Category == domain.CategoryNotFound {
			newBatch := &domain.ProbeBatch{
				ID:         domain.MustNewUUIDv7(),
				WindowAt:   windowAt,
				Generation: sched.Generation,
				Owner:      "",
				State:      domain.ProbeBatchStatePending,
				CreatedAt:  now,
				UpdatedAt:  now,
			}
			if createErr := c.schedules.CreateBatch(ctx, newBatch); createErr != nil {
				// Duplicate / race from another instance
				existing, getErr := c.schedules.GetBatchByWindow(ctx, sched.Generation, windowAt)
				if getErr != nil {
					return fmt.Errorf("failed to create or get batch for window %s: %w", windowAt, createErr)
				}
				batch = existing
			} else {
				batch = newBatch
			}
		} else {
			return err
		}
	}

	if batch.State.IsTerminal() {
		return nil
	}

	c.mu.Lock()
	if _, active := c.activeBatches[batch.ID]; active {
		c.mu.Unlock()
		return nil
	}
	c.mu.Unlock()

	return c.executeBatch(ctx, batch, sched, false)
}

func (c *PeriodicCoordinator) executeBatch(parentCtx context.Context, batch *domain.ProbeBatch, sched *domain.ProbeSchedule, isManual bool) error {
	if c.nodes == nil {
		return domain.NewValidationError("missing_nodes_repository", "node repository is not configured")
	}
	if c.runner == nil {
		return domain.NewValidationError("missing_runner", "no probe runner configured")
	}

	// 1. CAS Lease Acquisition
	if c.schedules != nil {
		acquired, err := c.schedules.AcquireLease(parentCtx, batch.ID, c.ownerID, c.leaseDuration)
		if err != nil {
			return fmt.Errorf("failed to acquire lease for batch %s: %w", batch.ID, err)
		}
		if !acquired {
			// Another instance holds active lease; yield execution
			notifySweepSummary(parentCtx, SweepSummary{
				BatchID:    batch.ID,
				BatchState: batch.State,
				NoDueTasks: true,
			})
			notifyTasksEnqueued(parentCtx)
			return nil
		}
		batch.Owner = c.ownerID
	}

	batchCtx, batchCancel := context.WithCancel(parentCtx)
	defer batchCancel()

	c.mu.Lock()
	if _, active := c.activeBatches[batch.ID]; active {
		c.mu.Unlock()
		notifySweepSummary(parentCtx, SweepSummary{
			BatchID:    batch.ID,
			BatchState: batch.State,
			NoDueTasks: true,
		})
		notifyTasksEnqueued(parentCtx)
		return nil
	}
	c.activeBatches[batch.ID] = batchCancel
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.activeBatches, batch.ID)
		c.mu.Unlock()
	}()

	// 2. Heartbeat supervision goroutine
	leaseLost := make(chan struct{})
	if c.schedules != nil {
		heartbeatDone := make(chan struct{})
		defer func() {
			// A lease renewal may already be inside the repository. Join it
			// before dropping the batch from shutdown supervision.
			batchCancel()
			<-heartbeatDone
		}()
		go func() {
			defer close(heartbeatDone)
			ticker := time.NewTicker(c.leaseDuration / 3)
			defer ticker.Stop()
			for {
				select {
				case <-batchCtx.Done():
					return
				case <-ticker.C:
					hbErr := c.schedules.HeartbeatLease(batchCtx, batch.ID, c.ownerID, c.leaseDuration)
					if hbErr != nil {
						close(leaseLost)
						batchCancel()
						return
					}
				}
			}
		}()
	}

	// 3. Mark batch running
	if batch.CanTransitionTo(domain.ProbeBatchStateRunning) {
		_ = batch.TransitionTo(domain.ProbeBatchStateRunning)
		if c.schedules != nil {
			if err := c.schedules.UpdateBatch(batchCtx, batch); err != nil {
				_ = c.schedules.ReleaseLease(context.Background(), batch.ID, c.ownerID)
				return err
			}
		}
	}

	// 4. Read candidates in one snapshot so concurrent refreshes cannot shift page offsets.
	allActiveNodes, err := c.nodes.ListAll(batchCtx, domain.NodeFilter{
		Scope:          domain.NodeScopeEnabledSubscriptions,
		ActiveOnly:     true,
		ExcludeNotices: true,
	})
	if err != nil {
		select {
		case <-leaseLost:
			return domain.NewConflictError("lease_lost", "batch lease lost to another instance")
		default:
		}
		batch.RedactedError = "failed to list active nodes"
		_ = batch.TransitionTo(domain.ProbeBatchStateFailed)
		if c.schedules != nil {
			_ = c.schedules.UpdateBatch(context.Background(), batch)
			_ = c.schedules.ReleaseLease(context.Background(), batch.ID, c.ownerID)
		}
		return err
	}

	// Deterministic ordering by LogicalID
	sort.Slice(allActiveNodes, func(i, j int) bool {
		return allActiveNodes[i].LogicalID < allActiveNodes[j].LogicalID
	})

	batch.Counts.TotalNodes = len(allActiveNodes)

	// Filter nodes currently active in the probe pool
	var candidateNodes []domain.Node
	poolFilter, hasPoolFilter := c.runner.(interface{ IsNodeInPool(logicalID string) bool })
	for _, n := range allActiveNodes {
		if hasPoolFilter && poolFilter != nil && poolFilter.IsNodeInPool(n.LogicalID) {
			continue
		}
		candidateNodes = append(candidateNodes, n)
	}

	if len(candidateNodes) == 0 {
		select {
		case <-leaseLost:
			return domain.NewConflictError("lease_lost", "batch lease lost to another instance")
		default:
		}
		batch.Counts.SkippedNodes = len(allActiveNodes)
		notifySweepSummary(parentCtx, SweepSummary{
			BatchID:        batch.ID,
			BatchState:     domain.ProbeBatchStateSucceeded,
			TotalNodes:     len(allActiveNodes),
			DispatchedRuns: 0,
			ScheduledNodes: 0,
			ScheduledTasks: 0,
			SkippedNodes:   len(allActiveNodes),
			NoDueTasks:     true,
			RunIDs:         []string{},
		})
		notifyTasksEnqueued(parentCtx)
		_ = batch.TransitionTo(domain.ProbeBatchStateSucceeded)
		if c.schedules != nil {
			_ = c.schedules.UpdateBatch(context.Background(), batch)
			_ = c.schedules.ReleaseLease(context.Background(), batch.ID, c.ownerID)
		}
		return nil
	}

	// 5. Query latest observations and evaluate per-(node, kind) expiry with failure cooldown
	configuredKinds := sched.Kinds
	if len(configuredKinds) == 0 {
		configuredKinds = []domain.ProbeKind{domain.ProbeKindBaseline}
	}

	cooldown := c.failureCooldown
	if cooldown <= 0 {
		cooldown = defaultFailureCooldown
	}

	var nodePolicies map[string]nodePolicyResolution
	if !isManual {
		var err error
		nodePolicies, err = c.resolveNodePolicies(batchCtx, candidateNodes, sched)
		if err != nil {
			select {
			case <-leaseLost:
				return domain.NewConflictError("lease_lost", "batch lease lost to another instance")
			default:
			}
			batch.RedactedError = "failed to resolve node probe policies: " + domain.RedactSensitiveInfo(err.Error())
			_ = batch.TransitionTo(domain.ProbeBatchStateFailed)
			if c.schedules != nil {
				_ = c.schedules.UpdateBatch(context.Background(), batch)
				_ = c.schedules.ReleaseLease(context.Background(), batch.ID, c.ownerID)
			}
			return err
		}
	}

	var latestObsMap map[string]map[domain.ProbeKind]domain.ProbeObservation
	if c.observations != nil {
		nodeIDs := make([]string, len(candidateNodes))
		for i, n := range candidateNodes {
			nodeIDs[i] = n.LogicalID
		}
		obsMap, err := c.observations.ListLatestByNodes(batchCtx, nodeIDs, configuredKinds)
		if err != nil {
			select {
			case <-leaseLost:
				return domain.NewConflictError("lease_lost", "batch lease lost to another instance")
			default:
			}
			batch.RedactedError = "failed to query latest observations: " + domain.RedactSensitiveInfo(err.Error())
			_ = batch.TransitionTo(domain.ProbeBatchStateFailed)
			if c.schedules != nil {
				_ = c.schedules.UpdateBatch(context.Background(), batch)
				_ = c.schedules.ReleaseLease(context.Background(), batch.ID, c.ownerID)
			}
			return err
		}
		latestObsMap = obsMap
	}

	now := c.clock().UTC()
	var latestItems map[string]map[domain.ProbeKind]domain.ProbeItem
	if reader, ok := c.runs.(domain.ProbePeriodicItemRepository); ok && !isManual {
		latestItems, err = reader.ListLatestPeriodicItems(batchCtx, candidateNodes, configuredKinds, now)
		if err != nil {
			select {
			case <-leaseLost:
				return domain.NewConflictError("lease_lost", "batch lease lost to another instance")
			default:
			}
			batch.RedactedError = "failed to query periodic probe activity: " + domain.RedactSensitiveInfo(err.Error())
			_ = batch.TransitionTo(domain.ProbeBatchStateFailed)
			if c.schedules != nil {
				_ = c.schedules.UpdateBatch(context.Background(), batch)
				_ = c.schedules.ReleaseLease(context.Background(), batch.ID, c.ownerID)
			}
			return err
		}
	}
	// Terminal activity only delays automatic scheduling; it is never evidence
	// for node health, capability or risk. Manual entry points keep their rules.
	type nodeExpiredCandidate struct {
		node                domain.Node
		expiredKinds        []domain.ProbeKind
		hasUnobserved       bool
		hasRevisionMismatch bool
		oldestActivityAt    time.Time
	}

	acceptedRunIDs := make(map[string]bool, len(batch.RunIDs))
	for _, runID := range batch.RunIDs {
		acceptedRunIDs[runID] = true
	}
	var candidates []nodeExpiredCandidate
	for _, n := range candidateNodes {
		policy := nodePolicies[n.LogicalID]
		if !isManual && !policy.participates {
			continue
		}

		var expiredKinds []domain.ProbeKind
		hasUnobserved := false
		hasRevisionMismatch := false
		var oldestActivity time.Time
		hasAnyActivity := false

		var nodeObs map[domain.ProbeKind]domain.ProbeObservation
		if latestObsMap != nil {
			nodeObs = latestObsMap[n.LogicalID]
		}

		for _, k := range configuredKinds {
			nodeInterval := sched.IntervalFor(k)
			if !isManual {
				nodeInterval = policy.intervals[k]
			}
			obs, hasObs := nodeObs[k]
			revisionMismatch := hasObs && n.ConnectionRevision > 0 && (obs.ConnectionRevision == nil || *obs.ConnectionRevision != n.ConnectionRevision)
			// Invalid/future observations are retained as evidence, but cannot
			// start a scheduling interval or failure cooldown. The health view
			// also refuses those timestamps; terminal activity has the same
			// as-of bound at its repository boundary.
			validObservedTime := hasObs && !obs.ObservedAt.IsZero() && !obs.ObservedAt.After(now)
			var lastActivity time.Time
			hasActivity := validObservedTime && !revisionMismatch
			if hasActivity {
				lastActivity = obs.ObservedAt
				// Preserve the real observation's failure cooldown, even when
				// the configured interval is shorter or an item ended later.
				isFailure := obs.Verdict == domain.VerdictError || obs.Verdict == domain.VerdictUnknown
				if isFailure && now.Sub(obs.ObservedAt) < cooldown {
					continue
				}
			}
			item, hasItem := latestItems[n.LogicalID][k]
			// Rebuilding an already accepted batch must not drop one of its
			// own chunks and shift the remaining chunks' idempotency keys.
			if acceptedRunIDs[item.RunID] {
				hasItem = false
			}
			if hasItem {
				finished := item.UpdatedAt
				if item.FinishedAt != nil {
					finished = *item.FinishedAt
				}
				if !hasActivity || finished.After(lastActivity) {
					lastActivity = finished
				}
				hasActivity = true
			}
			if hasActivity && now.Sub(lastActivity) < nodeInterval {
				continue
			}

			expiredKinds = append(expiredKinds, k)
			if !validObservedTime && !hasItem {
				hasUnobserved = true
			}
			if revisionMismatch && !hasItem {
				hasRevisionMismatch = true
			}
			if hasActivity && (!hasAnyActivity || lastActivity.Before(oldestActivity)) {
				oldestActivity = lastActivity
				hasAnyActivity = true
			}
		}

		if len(expiredKinds) > 0 {
			candidates = append(candidates, nodeExpiredCandidate{
				node:                n,
				expiredKinds:        domain.ProbeExecutionKinds(expiredKinds),
				hasUnobserved:       hasUnobserved,
				hasRevisionMismatch: hasRevisionMismatch,
				oldestActivityAt:    oldestActivity,
			})
		}
	}

	// 6. Fair sorting & Quota budgeting to prevent bursts (e.g. 960 nodes * 5 kinds)
	// Sort candidates:
	// 1. Nodes without observations or applicable terminal activity first
	// 2. Revision-mismatched nodes without current activity second
	// 3. Oldest latest activity ascending (starvation prevention)
	// 4. LogicalID ascending (deterministic tie-breaker)
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].hasUnobserved != candidates[j].hasUnobserved {
			return candidates[i].hasUnobserved
		}
		if candidates[i].hasRevisionMismatch != candidates[j].hasRevisionMismatch {
			return candidates[i].hasRevisionMismatch
		}
		if !candidates[i].hasUnobserved && !candidates[i].hasRevisionMismatch {
			if !candidates[i].oldestActivityAt.Equal(candidates[j].oldestActivityAt) {
				return candidates[i].oldestActivityAt.Before(candidates[j].oldestActivityAt)
			}
		}
		return candidates[i].node.LogicalID < candidates[j].node.LogicalID
	})

	sweepQuota := c.sweepQuota
	if sweepQuota <= 0 {
		sweepQuota = defaultSweepQuota
	}

	maxTasksPerRun := c.maxTasksPerRun
	if maxTasksPerRun <= 0 {
		maxTasksPerRun = defaultMaxTasks
	}
	maxTasksPerRun = min(maxTasksPerRun, domain.MaxProbePlanItems)
	if runner, ok := c.runner.(*DefaultRunner); ok {
		maxTasksPerRun = min(maxTasksPerRun, runner.budget.MaxTasks)
	}

	var selectedCandidates []nodeExpiredCandidate
	accumulatedTasks := 0
	for _, cand := range candidates {
		if accumulatedTasks >= sweepQuota {
			break
		}
		remaining := sweepQuota - accumulatedTasks
		candKinds := cand.expiredKinds
		if len(candKinds) > remaining || len(candKinds) > maxTasksPerRun {
			// Accept a whole node plan, including its prerequisite. Do not
			// spend the last slot repeatedly on a baseline while starving the
			// due check that required it. Smaller complete plans may still fit.
			continue
		}
		cand.expiredKinds = candKinds
		selectedCandidates = append(selectedCandidates, cand)
		accumulatedTasks += len(candKinds)
	}

	batch.Counts.SkippedNodes = len(allActiveNodes) - len(selectedCandidates)

	if len(selectedCandidates) == 0 && len(candidates) > 0 {
		err := domain.NewValidationError("probe_plan_too_large", "periodic task budget cannot admit one complete node plan including baseline")
		batch.RedactedError = err.Error()
		_ = batch.TransitionTo(domain.ProbeBatchStateFailed)
		if c.schedules != nil {
			_ = c.schedules.UpdateBatch(context.Background(), batch)
			_ = c.schedules.ReleaseLease(context.Background(), batch.ID, c.ownerID)
		}
		return err
	}

	if len(selectedCandidates) == 0 {
		select {
		case <-leaseLost:
			return domain.NewConflictError("lease_lost", "batch lease lost to another instance")
		default:
		}
		notifySweepSummary(parentCtx, SweepSummary{
			BatchID:        batch.ID,
			BatchState:     domain.ProbeBatchStateSucceeded,
			TotalNodes:     len(allActiveNodes),
			DispatchedRuns: 0,
			ScheduledNodes: 0,
			ScheduledTasks: 0,
			SkippedNodes:   len(allActiveNodes),
			NoDueTasks:     true,
			RunIDs:         []string{},
		})
		notifyTasksEnqueued(parentCtx)
		_ = batch.TransitionTo(domain.ProbeBatchStateSucceeded)
		if c.schedules != nil {
			_ = c.schedules.UpdateBatch(context.Background(), batch)
			_ = c.schedules.ReleaseLease(context.Background(), batch.ID, c.ownerID)
		}
		return nil
	}

	// 7. Group selected candidates by expired kinds signature and partition into run chunks
	type candidateGroup struct {
		kinds []domain.ProbeKind
		nodes []domain.Node
	}

	groupMap := make(map[string]*candidateGroup)
	var groupKeys []string

	for _, cand := range selectedCandidates {
		kindNames := make([]string, len(cand.expiredKinds))
		for i, k := range cand.expiredKinds {
			kindNames[i] = string(k)
		}
		sort.Strings(kindNames)
		key := strings.Join(kindNames, ",")

		grp, exists := groupMap[key]
		if !exists {
			grp = &candidateGroup{
				kinds: cand.expiredKinds,
			}
			groupMap[key] = grp
			groupKeys = append(groupKeys, key)
		}
		grp.nodes = append(grp.nodes, cand.node)
	}
	sort.Strings(groupKeys)

	type runChunk struct {
		nodes []domain.Node
		kinds []domain.ProbeKind
	}
	var chunks []runChunk

	for _, key := range groupKeys {
		grp := groupMap[key]
		kindsCount := len(grp.kinds)
		if kindsCount == 0 {
			kindsCount = 1
		}
		nodesPerChunk := maxTasksPerRun / kindsCount

		for i := 0; i < len(grp.nodes); i += nodesPerChunk {
			end := i + nodesPerChunk
			if end > len(grp.nodes) {
				end = len(grp.nodes)
			}
			chunks = append(chunks, runChunk{
				nodes: grp.nodes[i:end],
				kinds: grp.kinds,
			})
		}
	}

	batch.Counts.DispatchedRuns = len(chunks)

	// Create and persist runs for each chunk. The selected node values are also
	// passed to the runner through submissionPlan. Passing only IDs here would
	// let a refresh between dispatch and execution silently replace the
	// connection snapshot (or remove a selected node from the work).
	runs := make([]*domain.ProbeRun, 0, len(chunks))
	newRuns := make([]bool, 0, len(chunks))
	plannedRuns := make([]bool, 0, len(chunks))
	runIDs := make([]string, 0, len(chunks))

	for chunkIdx, chunk := range chunks {
		nodeIDs := make([]string, len(chunk.nodes))
		for idx, n := range chunk.nodes {
			nodeIDs[idx] = n.LogicalID
		}
		_, fingerprint, err := normalizeSubmission(CreateRunCommand{
			Target:         "selected",
			NodeLogicalIDs: nodeIDs,
			Kinds:          chunk.kinds,
		})
		if err != nil {
			return fmt.Errorf("invalid periodic probe chunk %d: %w", chunkIdx, err)
		}

		idempotencyKey := fmt.Sprintf("periodic:%d:%s:%d", sched.Generation, batch.WindowAt.Format(time.RFC3339), chunkIdx)
		var run *domain.ProbeRun
		created := false
		planned := false
		existing, getErr := c.runs.GetByIdempotencyKey(batchCtx, "system:periodic-probe", idempotencyKey)
		if getErr == nil && existing != nil {
			if existing.RequestFingerprint == "" || existing.RequestFingerprint != fingerprint {
				return domain.NewConflictError("idempotency_key_conflict", "periodic idempotency key belongs to a different probe plan")
			}
			run = existing
		} else {
			runID := domain.MustNewUUIDv7()
			run = &domain.ProbeRun{
				RequestFingerprint: fingerprint,
				ID:                 runID,
				IdempotencyKey:     idempotencyKey,
				ActorScope:         "system:periodic-probe",
				State:              domain.ProbeRunStateQueued,
				DeadlineAt:         now.Add(c.runTimeout),
				CreatedAt:          now,
				UpdatedAt:          now,
			}

			if planner, ok := c.runs.(domain.ProbePlannedRunRepository); ok {
				err = planner.CreatePlanned(batchCtx, run, chunk.nodes, chunk.kinds)
				planned = err == nil
			} else {
				err = c.runs.Create(batchCtx, run)
			}
			if err == nil {
				created = true
			} else {
				select {
				case <-leaseLost:
					return domain.NewConflictError("lease_lost", "batch lease lost to another instance")
				default:
				}
				// The database owns uniqueness. Re-read the accepted run and
				// validate its fingerprint before treating it as this chunk.
				fallback, fErr := c.runs.GetByIdempotencyKey(batchCtx, "system:periodic-probe", idempotencyKey)
				if fErr == nil && fallback != nil && fallback.RequestFingerprint == fingerprint {
					run = fallback
				} else {
					batch.RedactedError = "failed to create probe run chunk"
					_ = batch.TransitionTo(domain.ProbeBatchStateFailed)
					if c.schedules != nil {
						_ = c.schedules.UpdateBatch(context.Background(), batch)
						_ = c.schedules.ReleaseLease(context.Background(), batch.ID, c.ownerID)
					}
					if fErr != nil {
						return fmt.Errorf("failed to create run for chunk %d: %w", chunkIdx, errors.Join(err, fErr))
					}
					return fmt.Errorf("failed to create run for chunk %d: %w", chunkIdx, err)
				}
			}
		}
		runs = append(runs, run)
		newRuns = append(newRuns, created)
		plannedRuns = append(plannedRuns, planned)
		runIDs = append(runIDs, run.ID)
	}

	batch.RunIDs = runIDs
	select {
	case <-leaseLost:
		return domain.NewConflictError("lease_lost", "batch lease lost to another instance")
	default:
	}
	if c.schedules != nil {
		if err := c.schedules.UpdateBatch(batchCtx, batch); err != nil {
			select {
			case <-leaseLost:
				return domain.NewConflictError("lease_lost", "batch lease lost to another instance")
			default:
			}
			_ = c.schedules.ReleaseLease(context.Background(), batch.ID, c.ownerID)
			return err
		}
	}

	notifySweepSummary(parentCtx, SweepSummary{
		BatchID:        batch.ID,
		BatchState:     batch.State,
		TotalNodes:     len(allActiveNodes),
		DispatchedRuns: len(chunks),
		ScheduledNodes: len(selectedCandidates),
		ScheduledTasks: accumulatedTasks,
		SkippedNodes:   batch.Counts.SkippedNodes,
		NoDueTasks:     false,
		RunIDs:         append([]string(nil), runIDs...),
	})

	// 8. Execute each run chunk
	var hasRunError bool
	var unconfirmedPlans []*domain.ProbeRun
	completedRuns := 0
	for _, r := range runs {
		if r.IsTerminal() {
			completedRuns++
			if r.State != domain.ProbeRunStateSucceeded {
				hasRunError = true
				batch.RedactedError = domain.RedactSensitiveInfo(fmt.Sprintf("accepted probe run %s ended with state %s", r.ID, r.State))
			}
		}
	}
	batch.Counts.CompletedRuns = completedRuns

	for chunkIdx, run := range runs {
		select {
		case <-leaseLost:
			// Lost lease; cease execution and do NOT overwrite state
			return domain.NewConflictError("lease_lost", "batch lease lost to another instance")
		case <-batchCtx.Done():
			select {
			case <-leaseLost:
				return domain.NewConflictError("lease_lost", "batch lease lost to another instance")
			default:
			}
			if batch.CanTransitionTo(domain.ProbeBatchStateCancelled) {
				_ = batch.TransitionTo(domain.ProbeBatchStateCancelled)
			}
			if c.schedules != nil {
				_ = c.schedules.UpdateBatch(context.Background(), batch)
				_ = c.schedules.ReleaseLease(context.Background(), batch.ID, c.ownerID)
			}
			return batchCtx.Err()
		default:
		}

		if run.IsTerminal() {
			continue
		}

		chunk := chunks[chunkIdx]
		nodeIDs := make([]string, len(chunk.nodes))
		for idx, n := range chunk.nodes {
			nodeIDs[idx] = n.LogicalID
		}

		// A newly accepted periodic run owns this immutable in-memory snapshot.
		// A run found after a coordinator restart is left to recovery rather
		// than silently rebuilding credentials from a newer inventory revision.
		runCtx := batchCtx
		if newRuns[chunkIdx] {
			plan := &submissionPlan{nodes: append([]domain.Node(nil), chunk.nodes...), kinds: append([]domain.ProbeKind(nil), chunk.kinds...), planned: plannedRuns[chunkIdx]}
			runCtx = context.WithValue(runCtx, submissionPlanKey{}, plan)
		} else if run.ProgressAvailable {
			unconfirmedPlans = append(unconfirmedPlans, run)
			continue
		}
		runErr := c.runner.Run(runCtx, run, nodeIDs, chunk.kinds)
		if runErr != nil {
			hasRunError = true
			batch.RedactedError = domain.RedactSensitiveInfo(runErr.Error())
		} else {
			completedRuns++
			batch.Counts.CompletedRuns = completedRuns
		}

		select {
		case <-leaseLost:
			return domain.NewConflictError("lease_lost", "batch lease lost to another instance")
		default:
		}
		if c.schedules != nil {
			_ = c.schedules.UpdateBatch(batchCtx, batch)
		}
	}

	// A foreign owner may finish while other chunks execute. Re-read its real
	// result before closing this batch; skipping a missing local snapshot is
	// never evidence of completion and must not manufacture a successful batch.
	for _, accepted := range unconfirmedPlans {
		id := accepted.ID
		current, err := readAcceptedRun(batchCtx, c.runs, accepted)
		if err == nil && current.IsTerminal() {
			completedRuns++
			batch.Counts.CompletedRuns = completedRuns
			if current.State == domain.ProbeRunStateSucceeded {
				continue
			}
			hasRunError = true
			batch.RedactedError = domain.RedactSensitiveInfo(fmt.Sprintf("accepted probe run %s ended with state %s", id, current.State))
		} else {
			hasRunError = true
			batch.RedactedError = domain.RedactSensitiveInfo(fmt.Sprintf("execution_owner_unconfirmed: completion of accepted probe run %s could not be confirmed by this coordinator", id))
		}
	}

	select {
	case <-leaseLost:
		return domain.NewConflictError("lease_lost", "batch lease lost to another instance")
	default:
	}

	targetState := domain.ProbeBatchStateSucceeded
	if hasRunError {
		targetState = domain.ProbeBatchStateFailed
	}

	if batch.CanTransitionTo(targetState) {
		_ = batch.TransitionTo(targetState)
	}
	if c.schedules != nil {
		_ = c.schedules.UpdateBatch(context.Background(), batch)
		_ = c.schedules.ReleaseLease(context.Background(), batch.ID, c.ownerID)
	}

	return nil
}

type nodePolicyResolution struct {
	participates bool
	intervals    map[domain.ProbeKind]time.Duration
}

func (c *PeriodicCoordinator) resolveNodePolicies(ctx context.Context, nodes []domain.Node, schedule *domain.ProbeSchedule) (map[string]nodePolicyResolution, error) {
	globalIntervals := make(map[domain.ProbeKind]time.Duration)
	for kind := range schedule.CompleteIntervals() {
		globalIntervals[kind] = schedule.IntervalFor(kind)
	}
	result := make(map[string]nodePolicyResolution, len(nodes))
	if len(nodes) == 0 {
		return result, nil
	}

	if c.subscriptions == nil || c.nodeSources == nil {
		for _, n := range nodes {
			result[n.LogicalID] = nodePolicyResolution{
				participates: true,
				intervals:    globalIntervals,
			}
		}
		return result, nil
	}

	nodeIDs := make([]string, len(nodes))
	for i, n := range nodes {
		nodeIDs[i] = n.LogicalID
	}

	sourcesByNode, err := c.nodeSources.ListByNodes(ctx, nodeIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to list node sources: %w", err)
	}

	subMap := make(map[string]*domain.Subscription)
	if reader, ok := c.subscriptions.(domain.ProbePolicySubscriptionReader); ok {
		subs, err := reader.ListProbePolicies(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to list probe policies: %w", err)
		}
		for i := range subs {
			subMap[subs[i].ID] = &subs[i]
		}
	} else {
		// Non-SQL repositories retain the existing port; SQLite supplies the
		// policy-only snapshot above instead of attaching presentation counts.
		const subPageSize = 100
		for subPage := 1; ; subPage++ {
			subs, total, err := c.subscriptions.List(ctx, domain.SubscriptionFilter{
				Pagination: domain.Pagination{Page: subPage, PageSize: subPageSize},
			})
			if err != nil {
				return nil, fmt.Errorf("failed to list subscriptions: %w", err)
			}
			for i := range subs {
				subMap[subs[i].ID] = &subs[i]
			}
			if len(subMap) >= total || len(subs) == 0 {
				break
			}
		}
	}

	for _, n := range nodes {
		sources := sourcesByNode[n.LogicalID]
		hasValidSource := false
		activeIntervals := make(map[domain.ProbeKind]time.Duration)

		for _, src := range sources {
			sub, ok := subMap[src.SubscriptionID]
			if !ok {
				continue
			}
			hasValidSource = true
			if !sub.Enabled {
				// Disabled subscription source: does not participate in automatic probing
				continue
			}
			policy := sub.Config.EffectiveProbePolicy()
			if policy.Mode == domain.ProbePolicyModeDisabled {
				// Explicitly disabled probing for this source
				continue
			}
			for kind, globalInterval := range globalIntervals {
				interval := globalInterval
				if policy.Mode == domain.ProbePolicyModeCustom && policy.IntervalSeconds != nil {
					// A subscription's explicit whole-policy override applies to
					// each kind. Inherit resolves each global kind separately.
					interval = time.Duration(*policy.IntervalSeconds) * time.Second
				}
				if previous, ok := activeIntervals[kind]; !ok || interval < previous {
					activeIntervals[kind] = interval
				}
			}
		}

		if hasValidSource {
			if len(activeIntervals) == 0 {
				// All sources are stopped/disabled: do not automatically schedule
				result[n.LogicalID] = nodePolicyResolution{participates: false}
			} else {
				result[n.LogicalID] = nodePolicyResolution{
					participates: true,
					intervals:    activeIntervals,
				}
			}
			continue
		}

		// Node has no valid source in node_sources.
		// "manual confirmed 无有效源继承全局，普通孤立不复活"
		isManualConfirmed := false
		if c.sourceHistory != nil {
			histories, err := c.sourceHistory.ListByNodeLogicalID(ctx, n.LogicalID)
			if err == nil {
				for _, h := range histories {
					if h.Cause == domain.CauseManualConfirmed {
						isManualConfirmed = true
						break
					}
				}
			}
		}

		if isManualConfirmed {
			result[n.LogicalID] = nodePolicyResolution{
				participates: true,
				intervals:    globalIntervals,
			}
		} else {
			result[n.LogicalID] = nodePolicyResolution{
				participates: false,
			}
		}
	}

	return result, nil
}
