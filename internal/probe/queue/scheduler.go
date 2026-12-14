package queue

import (
	"context"
	"errors"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"clash-sub-parser/internal/domain"
)

var (
	ErrInvalidConcurrency = errors.New("node concurrency is outside supported capacity")
	ErrCapacityExceeded   = errors.New("queue capacity exceeded")
	ErrSchedulerClosed    = errors.New("scheduler is closed")
)

const (
	DefaultConcurrency = 50
	MinConcurrency     = 1
	// MaxConcurrency is the common configurable node-capacity guard. The
	// deployed default still needs runtime resource acceptance; this is not
	// an assertion that every environment can run the maximum safely.
	MaxConcurrency   = 256
	DefaultQueueSize = 10000
)

type Config struct {
	// Context owns the scheduler lifetime; cancellation closes admission and
	// cancels producers/tasks. Drain still joins persistence and cleanup tails.
	Context        context.Context
	Concurrency    int
	RunConcurrency int
	QueueSize      int
	Clock          func() time.Time
}

// EnqueueMode identifies the producer, not a deduplication or replacement policy.
// All accepted plans execute once; run round-robin prevents either source starving.
type EnqueueMode int

const (
	EnqueueAutomatic EnqueueMode = iota
	EnqueueManual
)

// Task is one complete node lifetime. Execute must join every child, persist its
// item outcomes and finish session cleanup before returning. OnComplete is a
// producer notification (or the tail of a never-executed queued plan).
type Task struct {
	ID         string
	RunID      string
	LogicalID  string
	Kinds      []domain.ProbeKind
	Mode       EnqueueMode
	Context    context.Context
	OnAdmit    func() error
	Execute    func(context.Context) error
	OnComplete func(error)
	Finalize   func(error) error
}

type Scheduler struct {
	cfg                    Config
	explicitRunConcurrency bool
	mu                     sync.Mutex
	ctx                    context.Context
	cancel                 context.CancelFunc
	closed                 bool
	changed                chan struct{}
	dispatcherDone         chan struct{}
	queues                 map[string][]Task
	runOrder               []string
	runCursor              int
	queued                 int
	taskCount              int
	callbacks              int
	callbacksByRun         map[string]int
	activeByRun            map[string]int
	queuedNodes            map[string]int // waiters per identity across all runs
	probingNodes           map[string]int
	probingTasks           map[int64]Task
	nextExecID             int64
	cancelSequence         int64
	producerCancels        map[string]map[int64]context.CancelFunc
	runCancels             map[string]map[int64]context.CancelFunc
	cancelledRuns          map[string]bool
	releasedRuns           map[string]bool
	activeCount            atomic.Int32
	peakActive             atomic.Int32
	peakQueued             atomic.Int32
}

func NewScheduler(cfg Config) (*Scheduler, error) {
	if cfg.Concurrency == 0 {
		cfg.Concurrency = DefaultConcurrency
	}
	if cfg.Concurrency < MinConcurrency || cfg.Concurrency > MaxConcurrency {
		return nil, ErrInvalidConcurrency
	}
	explicit := cfg.RunConcurrency > 0
	if !explicit {
		cfg.RunConcurrency = (cfg.Concurrency + 1) / 2
	}
	if cfg.RunConcurrency > cfg.Concurrency {
		cfg.RunConcurrency = cfg.Concurrency
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = DefaultQueueSize
	}
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	parent := cfg.Context
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	s := &Scheduler{cfg: cfg, explicitRunConcurrency: explicit, ctx: ctx, cancel: cancel,
		changed: make(chan struct{}), dispatcherDone: make(chan struct{}),
		queues: make(map[string][]Task), callbacksByRun: make(map[string]int), activeByRun: make(map[string]int),
		queuedNodes: make(map[string]int), probingNodes: make(map[string]int), probingTasks: make(map[int64]Task),
		producerCancels: make(map[string]map[int64]context.CancelFunc), runCancels: make(map[string]map[int64]context.CancelFunc),
		cancelledRuns: make(map[string]bool), releasedRuns: make(map[string]bool)}
	go s.dispatch()
	return s, nil
}

// NodeCapacity is immutable and may size resources without taking queue locks.
func (s *Scheduler) NodeCapacity() int    { return s.cfg.Concurrency }
func (s *Scheduler) ActiveCount() int     { return int(s.activeCount.Load()) }
func (s *Scheduler) PeakActiveCount() int { return int(s.peakActive.Load()) }
func (s *Scheduler) PeakQueuedCount() int { return int(s.peakQueued.Load()) }
func (s *Scheduler) QueuedCount() int     { s.mu.Lock(); defer s.mu.Unlock(); return s.queued }
func (s *Scheduler) signalLocked()        { close(s.changed); s.changed = make(chan struct{}) }
func (s *Scheduler) activeCompetingRunsLocked() int {
	runs := len(s.queues)
	for run := range s.activeByRun {
		if _, ok := s.queues[run]; !ok {
			runs++
		}
	}
	return runs
}

func (s *Scheduler) nextEligibleLocked() (Task, bool) {
	limit := s.cfg.RunConcurrency
	if !s.explicitRunConcurrency && s.activeCompetingRunsLocked() <= 1 {
		limit = s.cfg.Concurrency
	}
	for n := 0; n < len(s.runOrder); n++ {
		i := (s.runCursor + n) % len(s.runOrder)
		run := s.runOrder[i]
		if s.activeByRun[run] >= limit {
			continue
		}
		q := s.queues[run]
		for j, t := range q {
			// Identity is checked before taking C. A waiter never reserves a
			// slot, and unrelated plans behind it can still make progress.
			if t.LogicalID != "" && s.probingNodes[t.LogicalID] > 0 {
				continue
			}
			// Pop the common FIFO head without moving the entire backlog or
			// retaining completed task closures in its backing array.
			if j == 0 {
				q[0] = Task{}
				q = q[1:]
			} else {
				q = slices.Delete(q, j, j+1)
			}
			s.dequeueLocked(t.LogicalID)
			if len(q) == 0 {
				delete(s.queues, run)
				s.runOrder = append(s.runOrder[:i], s.runOrder[i+1:]...)
				if len(s.runOrder) > 0 {
					s.runCursor = i % len(s.runOrder)
				} else {
					s.runCursor = 0
				}
			} else {
				s.queues[run] = q
				s.runCursor = (i + 1) % len(s.runOrder)
			}
			return t, true
		}
	}
	return Task{}, false
}

func (s *Scheduler) dispatch() {
	defer close(s.dispatcherDone)
	for {
		s.mu.Lock()
		if s.closed || s.ctx.Err() != nil {
			s.mu.Unlock()
			_ = s.Close()
			return
		}
		if s.activeCount.Load() < int32(s.cfg.Concurrency) {
			if task, ok := s.nextEligibleLocked(); ok {
				s.nextExecID++
				id := s.nextExecID
				s.activeByRun[task.RunID]++
				s.probingNodes[task.LogicalID]++
				s.probingTasks[id] = task
				n := s.activeCount.Add(1)
				for p := s.peakActive.Load(); n > p && !s.peakActive.CompareAndSwap(p, n); p = s.peakActive.Load() {
				}
				s.signalLocked()
				s.mu.Unlock()
				go s.processTask(task, id)
				continue
			}
		}
		wake := s.changed
		s.mu.Unlock()
		select {
		case <-wake:
		case <-s.ctx.Done():
			_ = s.Close()
			return
		}
	}
}

func (s *Scheduler) Submit(task Task) error { return s.submit(context.Background(), task, false) }
func (s *Scheduler) SubmitWithContext(ctx context.Context, task Task) error {
	if ctx == nil {
		ctx = context.Background()
	}
	return s.submit(ctx, task, true)
}
func (s *Scheduler) submit(ctx context.Context, task Task, wait bool) error {
	task.Kinds = append([]domain.ProbeKind(nil), task.Kinds...)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if task.Context != nil {
			if err := task.Context.Err(); err != nil {
				return err
			}
		}
		s.mu.Lock()
		if s.closed || s.ctx.Err() != nil {
			s.mu.Unlock()
			return ErrSchedulerClosed
		}
		if s.cancelledRuns[task.RunID] {
			s.mu.Unlock()
			return context.Canceled
		}
		if s.queued < s.cfg.QueueSize {
			// OnAdmit persists the plan while admission is serialized. Failure
			// admits no callback/slot; the producer owns any partial-write tail.
			if task.OnAdmit != nil {
				if err := task.OnAdmit(); err != nil {
					s.mu.Unlock()
					return err
				}
			}
			if s.ctx.Err() != nil {
				s.mu.Unlock()
				return ErrSchedulerClosed
			}
			s.enqueueTaskLocked(task)
			s.mu.Unlock()
			return nil
		}
		wake := s.changed
		s.mu.Unlock()
		if !wait {
			return ErrCapacityExceeded
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.ctx.Done():
			return ErrSchedulerClosed
		case <-wake:
		}
	}
}
func (s *Scheduler) enqueueTaskLocked(task Task) {
	s.taskCount++
	s.callbacks++
	s.callbacksByRun[task.RunID]++
	if len(s.queues[task.RunID]) == 0 {
		s.runOrder = append(s.runOrder, task.RunID)
	}
	s.queues[task.RunID] = append(s.queues[task.RunID], task)
	s.queuedNodes[task.LogicalID]++
	s.queued++
	for p := s.peakQueued.Load(); int32(s.queued) > p && !s.peakQueued.CompareAndSwap(p, int32(s.queued)); p = s.peakQueued.Load() {
	}
	s.signalLocked()
}
func (s *Scheduler) dequeueLocked(id string) {
	s.queued--
	s.queuedNodes[id]--
	if s.queuedNodes[id] == 0 {
		delete(s.queuedNodes, id)
	}
}

func (s *Scheduler) processTask(task Task, id int64) {
	parent := task.Context
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	s.mu.Lock()
	seq := s.cancelSequence
	s.cancelSequence++
	if s.runCancels[task.RunID] == nil {
		s.runCancels[task.RunID] = make(map[int64]context.CancelFunc)
	}
	s.runCancels[task.RunID][seq] = cancel
	if s.closed || s.ctx.Err() != nil || s.cancelledRuns[task.RunID] {
		cancel()
	}
	s.mu.Unlock()
	err := ctx.Err()
	if err == nil && task.Execute != nil {
		err = task.Execute(ctx)
	}
	if task.Finalize != nil {
		err = errors.Join(err, task.Finalize(err))
	}
	cancel()
	s.mu.Lock()
	delete(s.runCancels[task.RunID], seq)
	if len(s.runCancels[task.RunID]) == 0 {
		delete(s.runCancels, task.RunID)
	}
	delete(s.probingTasks, id)
	s.probingNodes[task.LogicalID]--
	if s.probingNodes[task.LogicalID] == 0 {
		delete(s.probingNodes, task.LogicalID)
	}
	s.activeByRun[task.RunID]--
	if s.activeByRun[task.RunID] == 0 {
		delete(s.activeByRun, task.RunID)
	}
	s.activeCount.Add(-1)
	s.taskCount--
	s.signalLocked()
	s.mu.Unlock()
	// Execute includes cleanup. Notification runs outside locks and may call
	// Wait/Close; Drain additionally joins these callbacks.
	s.complete(task, err)
}
func (s *Scheduler) finishPending(task Task, err error) {
	if task.Finalize != nil {
		err = errors.Join(err, task.Finalize(err))
	}
	s.complete(task, err)
}

func (s *Scheduler) complete(task Task, err error) {
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.callbacks--
		s.callbacksByRun[task.RunID]--
		if s.callbacksByRun[task.RunID] == 0 {
			delete(s.callbacksByRun, task.RunID)
		}
		s.cleanupRunLocked(task.RunID)
		s.signalLocked()
	}()
	if task.OnComplete != nil {
		task.OnComplete(err)
	}
}
func (s *Scheduler) CancelRun(runID string) {
	s.mu.Lock()
	s.cancelledRuns[runID] = true
	// Finalizers read the producer's cause, so stop it before waking workers.
	for _, cancel := range s.producerCancels[runID] {
		cancel()
	}
	for _, cancel := range s.runCancels[runID] {
		cancel()
	}
	pending := s.queues[runID]
	delete(s.queues, runID)
	for i, run := range s.runOrder {
		if run == runID {
			s.runOrder = append(s.runOrder[:i], s.runOrder[i+1:]...)
			break
		}
	}
	for _, task := range pending {
		s.dequeueLocked(task.LogicalID)
	}
	s.taskCount -= len(pending)
	s.cleanupRunLocked(runID)
	s.signalLocked()
	s.mu.Unlock()
	for _, task := range pending {
		go s.finishPending(task, context.Canceled)
	}
}
func (s *Scheduler) ReleaseRun(runID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releasedRuns[runID] = true
	s.cleanupRunLocked(runID)
	s.signalLocked()
}
func (s *Scheduler) cleanupRunLocked(runID string) {
	if s.releasedRuns[runID] && len(s.queues[runID]) == 0 && s.activeByRun[runID] == 0 && s.callbacksByRun[runID] == 0 && len(s.producerCancels[runID]) == 0 && len(s.runCancels[runID]) == 0 {
		delete(s.cancelledRuns, runID)
		delete(s.releasedRuns, runID)
	}
}

// Wait joins execution, not callbacks: callbacks may reenter it. Producers must
// stop submitting before Wait; Drain is the external close-and-join boundary.
func (s *Scheduler) Wait() {
	for {
		s.mu.Lock()
		if s.taskCount == 0 {
			s.mu.Unlock()
			return
		}
		wake := s.changed
		s.mu.Unlock()
		<-wake
	}
}
func (s *Scheduler) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	// Preserve scheduler loss as the producer cause before waking any workers.
	for _, producers := range s.producerCancels {
		for _, cancel := range producers {
			cancel()
		}
	}
	s.cancel()
	var pending []Task
	for _, q := range s.queues {
		pending = append(pending, q...)
	}
	s.queues = make(map[string][]Task)
	s.runOrder = nil
	clear(s.queuedNodes)
	s.queued = 0
	s.taskCount -= len(pending)
	for _, m := range s.runCancels {
		for _, cancel := range m {
			cancel()
		}
	}
	s.signalLocked()
	s.mu.Unlock()
	for _, task := range pending {
		go s.finishPending(task, ErrSchedulerClosed)
	}
	return nil
}
func (s *Scheduler) Drain(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	_ = s.Close()
	for {
		s.mu.Lock()
		if s.callbacks == 0 && s.taskCount == 0 {
			s.mu.Unlock()
			select {
			case <-s.dispatcherDone:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		wake := s.changed
		s.mu.Unlock()
		select {
		case <-wake:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

type PoolTask struct {
	ItemID        string             `json:"item_id"`
	RunID         string             `json:"run_id"`
	NodeLogicalID string             `json:"node_logical_id"`
	SelectedKinds []domain.ProbeKind `json:"selected_kinds"`
	State         string             `json:"state"`
}
type PoolQueueSnapshot struct {
	Unit               string     `json:"unit"`
	ObservedAt         time.Time  `json:"observed_at"`
	ActiveTaskCount    int        `json:"active_task_count"`
	QueuedTaskCount    int        `json:"queued_task_count"`
	CallbackCount      int        `json:"callback_count"`
	WorkerLimit        int        `json:"worker_limit"`
	PerRunLimit        int        `json:"per_run_limit"`
	QueueLimit         int        `json:"queue_limit"`
	Closed             bool       `json:"closed"`
	Tasks              []PoolTask `json:"tasks"`
	DrainingRunIDs     []string   `json:"draining_run_ids"`
	ProbingNodeIDs     []string   `json:"probing_node_ids"`
	QueuedNodeIDs      []string   `json:"queued_node_ids"`
	ProbingCount       int        `json:"probing_count"`
	QueuedWaitingCount int        `json:"queued_waiting_count"`
	QueueNodesCount    int        `json:"queue_nodes_count"`
}

func (s *Scheduler) SnapshotNodePool() PoolQueueSnapshot {
	s.mu.Lock()
	snap := PoolQueueSnapshot{Unit: "node_lifecycle", ObservedAt: s.cfg.Clock().UTC(), ActiveTaskCount: int(s.activeCount.Load()), QueuedTaskCount: s.queued, CallbackCount: s.callbacks, WorkerLimit: s.cfg.Concurrency, PerRunLimit: s.cfg.RunConcurrency, QueueLimit: s.cfg.QueueSize, Closed: s.closed, Tasks: make([]PoolTask, 0, len(s.probingTasks)+s.queued)}
	add := func(t Task, state string) {
		snap.Tasks = append(snap.Tasks, PoolTask{ItemID: t.ID, RunID: t.RunID, NodeLogicalID: t.LogicalID, SelectedKinds: append([]domain.ProbeKind(nil), t.Kinds...), State: state})
	}
	for _, t := range s.probingTasks {
		add(t, "running")
	}
	for id := range s.probingNodes {
		if id != "" {
			snap.ProbingNodeIDs = append(snap.ProbingNodeIDs, id)
		}
	}
	seen := make(map[string]bool, len(s.queuedNodes))
	for _, run := range s.runOrder {
		for _, t := range s.queues[run] {
			add(t, "queued")
			if t.LogicalID != "" && s.probingNodes[t.LogicalID] == 0 && !seen[t.LogicalID] {
				seen[t.LogicalID] = true
				snap.QueuedNodeIDs = append(snap.QueuedNodeIDs, t.LogicalID)
			}
		}
	}
	for run := range s.cancelledRuns {
		if s.callbacksByRun[run] > 0 || s.activeByRun[run] > 0 || len(s.queues[run]) > 0 || len(s.producerCancels[run]) > 0 || len(s.runCancels[run]) > 0 {
			snap.DrainingRunIDs = append(snap.DrainingRunIDs, run)
		}
	}
	s.mu.Unlock()

	sort.Strings(snap.ProbingNodeIDs)
	sort.Slice(snap.Tasks, func(i, j int) bool {
		a, b := snap.Tasks[i], snap.Tasks[j]
		if a.RunID != b.RunID {
			return a.RunID < b.RunID
		}
		return a.ItemID < b.ItemID
	})
	sort.Strings(snap.DrainingRunIDs)
	snap.ProbingCount = len(snap.ProbingNodeIDs)
	snap.QueuedWaitingCount = len(snap.QueuedNodeIDs)
	snap.QueueNodesCount = snap.ProbingCount + snap.QueuedWaitingCount
	return snap
}
func (s *Scheduler) GetNodePoolState(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.probingNodes[id] > 0 {
		return "probing"
	}
	if s.queuedNodes[id] > 0 {
		return "queued"
	}
	return "idle"
}
func (s *Scheduler) IsNodeInPool(id string) bool { return s.GetNodePoolState(id) != "idle" }
