package inventory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
)

// MaintenanceOperation defines the submode for inventory maintenance.
type MaintenanceOperation string

const (
	OperationRefresh             MaintenanceOperation = "refresh"
	OperationProbe               MaintenanceOperation = "probe"
	OperationPreview             MaintenanceOperation = "preview"
	OperationPublish             MaintenanceOperation = "publish"
	OperationValidate            MaintenanceOperation = "validate"
	OperationDeleteRule          MaintenanceOperation = "delete-rule"
	OperationRestoreGroupFilters MaintenanceOperation = "restore-group-filters"
)

// IsValid checks if the operation is supported.
func (op MaintenanceOperation) IsValid() bool {
	switch op {
	case OperationRefresh, OperationProbe, OperationPreview, OperationPublish, OperationValidate, OperationDeleteRule, OperationRestoreGroupFilters:
		return true
	default:
		return false
	}
}

// ParseProbeKinds parses a comma-separated list of probe kinds with aliases.
func ParseProbeKinds(s string) ([]domain.ProbeKind, error) {
	if strings.TrimSpace(s) == "" {
		return []domain.ProbeKind{
			domain.ProbeKindBaseline,
			domain.ProbeKindStreaming,
			domain.ProbeKindAI,
			domain.ProbeKindIPRisk,
			domain.ProbeKindGeo,
			domain.ProbeKindSpeed,
		}, nil
	}

	parts := strings.Split(s, ",")
	seen := make(map[domain.ProbeKind]bool)
	var result []domain.ProbeKind

	for _, p := range parts {
		token := strings.ToLower(strings.TrimSpace(p))
		if token == "" {
			continue
		}
		var kind domain.ProbeKind
		switch token {
		case "alive", "baseline":
			kind = domain.ProbeKindBaseline
		case "media", "streaming":
			kind = domain.ProbeKindStreaming
		case "ai":
			kind = domain.ProbeKindAI
		case "ip_risk", "iprisk":
			kind = domain.ProbeKindIPRisk
		case "geo":
			kind = domain.ProbeKindGeo
		case "speed":
			kind = domain.ProbeKindSpeed
		default:
			return nil, fmt.Errorf("unsupported probe kind: %q (supported: alive, media, ai, ip_risk, geo, speed)", token)
		}

		if !seen[kind] {
			seen[kind] = true
			result = append(result, kind)
		}
	}

	if len(result) == 0 {
		return nil, fmt.Errorf("no valid probe kinds specified")
	}
	return result, nil
}

// MaintenanceConfig specifies parameters for the maintenance job.
type MaintenanceConfig struct {
	TargetDBPath                  string
	Operation                     MaintenanceOperation
	DryRun                        bool
	ReportDir                     string
	Kinds                         []domain.ProbeKind
	SnapshotPublish               bool
	SnapshotID                    string
	OmitUnavailableOptionalGroups bool
	FetchProxy                    string
	AliveTimeout                  time.Duration
	SpeedTimeout                  time.Duration
	SpeedMaxBytesPerNode          int64
	SpeedTotalBudget              int64
	GlobalTimeout                 time.Duration
	Dialer                        probe.NodeDialer
	FetchClient                   fetch.Client
	AllowConcurrentService        bool
}

// MaintenanceReport provides the structured top-level report for the maintenance run.
type MaintenanceReport struct {
	RunID          string          `json:"run_id"`
	Operation      string          `json:"operation"`
	Status         string          `json:"status"` // PASS, PARTIAL, BLOCKED, FAILED
	Summary        string          `json:"summary"`
	DryRun         bool            `json:"dry_run"`
	TargetDB       string          `json:"target_db"`
	ReportFilePath string          `json:"report_file_path,omitempty"`
	StartedAt      time.Time       `json:"started_at"`
	FinishedAt     time.Time       `json:"finished_at"`
	Elapsed        string          `json:"elapsed"`
	Refresh        *RefreshSummary `json:"refresh,omitempty"`
	Probe          *ProbeSummary   `json:"probe,omitempty"`
	Preview        *PreviewSummary `json:"preview,omitempty"`
	Publish        *PublishSummary `json:"publish,omitempty"`
}

// RefreshSummary summarizes subscription refreshes.
type RefreshSummary struct {
	TotalSources       int                   `json:"total_sources"`
	EnabledSources     int                   `json:"enabled_sources"`
	SuccessfulSources  int                   `json:"successful_sources"`
	FailedSources      int                   `json:"failed_sources"`
	TotalNodesParsed   int                   `json:"total_nodes_parsed"`
	TotalNodesValid    int                   `json:"total_nodes_valid"`
	TotalNodesRejected int                   `json:"total_nodes_rejected"`
	TotalNodesFiltered int                   `json:"total_nodes_filtered"`
	TotalNotices       int                   `json:"total_notices"`
	TotalConflicts     int                   `json:"total_conflicts"`
	Sources            []SourceRefreshResult `json:"sources"`
	Summary            string                `json:"summary,omitempty"`
}

// SourceRefreshResult records reconciliation outcome for one subscription.
type SourceRefreshResult struct {
	SubscriptionID string `json:"subscription_id"`
	Name           string `json:"name"`
	Status         string `json:"status"` // success, partial, failed, skipped
	ContentDigest  string `json:"content_digest,omitempty"`
	NodesParsed    int    `json:"nodes_parsed"`
	NodesValid     int    `json:"nodes_valid"`
	NodesRejected  int    `json:"nodes_rejected"`
	NodesFiltered  int    `json:"nodes_filtered"`
	NoticesCount   int    `json:"notices_count"`
	ConflictsCount int    `json:"conflicts_count"`
	Elapsed        string `json:"elapsed"`
	SafeError      string `json:"safe_error,omitempty"`
}

// ProbeSummary summarizes node probing tasks.
type ProbeSummary struct {
	RunID                  string           `json:"run_id"`
	TotalNodesTargeted     int              `json:"total_nodes_targeted"`
	TotalTasksScheduled    int              `json:"total_tasks_scheduled"`
	CompletedTasks         int              `json:"completed_tasks"`
	FailedTasks            int              `json:"failed_tasks"`
	SkippedTasks           int              `json:"skipped_tasks"`
	RestrictedTasks        int              `json:"restricted_tasks"`
	UnknownTasks           int              `json:"unknown_tasks"`
	CancelledTasks         int              `json:"cancelled_tasks"`
	BudgetNotExecutedTasks int              `json:"budget_not_executed_tasks"`
	StaleTasks             int              `json:"stale_tasks"`
	BodyBudgetLimit        int64            `json:"body_budget_limit"`
	ByteMetric             string           `json:"byte_metric"`
	AvailableNodes         int              `json:"available_nodes"`
	TotalBytesDownloaded   int64            `json:"total_bytes_downloaded"`
	KindsRequested         []string         `json:"kinds_requested"`
	Elapsed                string           `json:"elapsed"`
	Summary                string           `json:"summary,omitempty"`
	Rows                   []ProbeReportRow `json:"rows,omitempty"`
}

// ProbeReportRow records the specific status of a node under a capability kind.
type ProbeReportRow struct {
	ItemID             string                       `json:"item_id,omitempty"`
	ExecutionState     string                       `json:"execution_state,omitempty"`
	ExecutionReason    string                       `json:"execution_reason,omitempty"`
	Attempt            *domain.ProbeAttemptEvidence `json:"attempt,omitempty"`
	RawVerdict         domain.ProbeVerdict          `json:"raw_verdict,omitempty"`
	ResultError        string                       `json:"result_error,omitempty"`
	RiskSource         *domain.ProviderRef          `json:"risk_source,omitempty"`
	NodeID             string                       `json:"node_id"`
	Kind               string                       `json:"kind"`
	Status             string                       `json:"status"` // available, unavailable, skipped, cancelled, untested
	SkipReason         string                       `json:"skip_reason,omitempty"`
	ErrorCode          string                       `json:"error_code,omitempty"`
	SafeDetail         *domain.SafeDetail           `json:"safe_detail,omitempty"`
	LatencyMS          int64                        `json:"latency_ms,omitempty"`
	ConnectionRevision *int64                       `json:"connection_revision,omitempty"`
	Engine             string                       `json:"engine"`
	ObservedAt         string                       `json:"observed_at,omitempty"`
}

// PreviewSummary summarizes compilation preview and policy preflight.
type PreviewSummary struct {
	SnapshotID       string   `json:"snapshot_id,omitempty"`
	Target           string   `json:"target"`
	Allowed          bool     `json:"allowed"`
	NodeCount        int      `json:"node_count"`
	DiagnosticsCount int      `json:"diagnostics_count"`
	Diagnostics      []string `json:"diagnostics,omitempty"`
	ContentDigest    string   `json:"content_digest,omitempty"`
	BytesSize        int      `json:"bytes_size"`
	Status           string   `json:"status"` // success, blocked, failed
	Summary          string   `json:"summary,omitempty"`
}

// PublishSummary summarizes snapshot activation.
type PublishSummary struct {
	PublicationID string `json:"publication_id,omitempty"`
	State         string `json:"state,omitempty"`
	Target        string `json:"target,omitempty"`
	ContentDigest string `json:"content_digest,omitempty"`
	Size          int    `json:"size,omitempty"`
	ExportURL     string `json:"export_url,omitempty"`
	Summary       string `json:"summary,omitempty"`
}

// MaintenanceOrchestrator coordinates offline inventory validation and maintenance.
type MaintenanceOrchestrator struct {
	db           *sql.DB
	subRepo      domain.SubscriptionRepository
	nodeRepo     domain.NodeRepository
	obsRepo      domain.ProbeObservationRepository
	runRepo      domain.ProbeRunRepository
	invService   *Service
	probeRunner  probe.Runner
	probeService *probe.Service
	pubService   *publication.Service
	auditRepo    domain.AuditRepository
}

// NewMaintenanceOrchestrator constructs a new orchestrator.
func NewMaintenanceOrchestrator(
	db *sql.DB,
	subRepo domain.SubscriptionRepository,
	nodeRepo domain.NodeRepository,
	obsRepo domain.ProbeObservationRepository,
	runRepo domain.ProbeRunRepository,
	invService *Service,
	probeRunner probe.Runner,
	probeService *probe.Service,
	pubService *publication.Service,
	auditRepo domain.AuditRepository,
) *MaintenanceOrchestrator {
	return &MaintenanceOrchestrator{
		db:           db,
		subRepo:      subRepo,
		nodeRepo:     nodeRepo,
		obsRepo:      obsRepo,
		runRepo:      runRepo,
		invService:   invService,
		probeRunner:  probeRunner,
		probeService: probeService,
		pubService:   pubService,
		auditRepo:    auditRepo,
	}
}

// Run executes the maintenance workflow according to the provided configuration.
func (o *MaintenanceOrchestrator) Run(ctx context.Context, cfg MaintenanceConfig) (*MaintenanceReport, error) {
	if cfg.Operation == "" {
		cfg.Operation = OperationValidate
	}
	if !cfg.Operation.IsValid() {
		return nil, fmt.Errorf("invalid operation: %q", cfg.Operation)
	}

	if cfg.SnapshotID != "" && cfg.Operation != OperationPublish {
		return nil, fmt.Errorf("snapshot-id is only valid for standalone publish; validate selects its own preview")
	}

	if len(cfg.Kinds) == 0 {
		var err error
		cfg.Kinds, err = ParseProbeKinds("")
		if err != nil {
			return nil, err
		}
	}

	globalTimeout := cfg.GlobalTimeout
	if globalTimeout <= 0 {
		globalTimeout = 20 * time.Minute
	}
	runCtx, cancel := context.WithTimeout(ctx, globalTimeout)
	defer cancel()

	startedAt := domain.NowUTC()
	report := &MaintenanceReport{
		RunID:     domain.MustNewUUIDv7(),
		Operation: string(cfg.Operation),
		DryRun:    cfg.DryRun,
		TargetDB:  cfg.TargetDBPath,
		StartedAt: startedAt,
		Status:    "PASS",
	}

	var opErr error
	switch cfg.Operation {
	case OperationRefresh:
		opErr = o.executeRefresh(runCtx, cfg, report)
	case OperationProbe:
		opErr = o.executeProbe(runCtx, cfg, report)
	case OperationPreview:
		opErr = o.executePreview(runCtx, cfg, report)
	case OperationPublish:
		opErr = o.executePublish(runCtx, cfg, report)
	case OperationValidate:
		opErr = o.executeRefresh(runCtx, cfg, report)
		if opErr == nil {
			opErr = o.executeProbe(runCtx, cfg, report)
		}
		if opErr == nil {
			opErr = o.executePreview(runCtx, cfg, report)
		}
		if cfg.SnapshotPublish {
			if opErr == nil {
				opErr = runCtx.Err()
			}
			if opErr == nil {
				opErr = o.executePublish(runCtx, cfg, report)
			}
		}
	}
	if opErr == nil {
		opErr = runCtx.Err()
	}

	report.FinishedAt = domain.NowUTC()
	report.Elapsed = report.FinishedAt.Sub(startedAt).String()

	// Determine aggregate status; a missing operation completion cannot become
	// a successful validate/CLI report merely because preview succeeded.
	if opErr != nil {
		report.Status = "FAILED"
		report.Summary = "Maintenance operation could not produce its complete result"
	} else {
		o.evaluateOverallStatus(report)
	}

	if err := o.saveReportFile(report, cfg.ReportDir); err != nil {
		return report, errors.Join(opErr, fmt.Errorf("failed to save report file: %w", err))
	}

	return report, opErr
}

func (o *MaintenanceOrchestrator) evaluateOverallStatus(report *MaintenanceReport) {
	hasFailure := report.Status == "PARTIAL"
	if report.Operation == string(OperationValidate) && (report.Refresh == nil || report.Probe == nil || report.Preview == nil) {
		hasFailure = true
	}
	hasBlocked := false

	if report.Refresh != nil {
		if report.Refresh.FailedSources > 0 || !report.DryRun && (report.Refresh.SuccessfulSources != report.Refresh.EnabledSources || len(report.Refresh.Sources) != report.Refresh.EnabledSources) {
			hasFailure = true
		}
		for _, source := range report.Refresh.Sources {
			if source.Status != string(domain.FetchOutcomeSuccess) && source.Status != string(domain.FetchOutcomePartial) && !(report.DryRun && source.Status == "dry_run_inspected") {
				hasFailure = true
			}
		}
	}

	if report.Probe != nil {
		if !report.DryRun && report.Probe.CompletedTasks != report.Probe.TotalTasksScheduled {
			hasFailure = true
		}
		if report.Probe.FailedTasks > 0 || report.Probe.UnknownTasks > 0 || report.Probe.CancelledTasks > 0 || report.Probe.BudgetNotExecutedTasks > 0 || report.Probe.StaleTasks > 0 || report.Probe.RestrictedTasks > 0 || report.Probe.SkippedTasks > 0 || !report.DryRun && report.Probe.TotalNodesTargeted > 0 && report.Probe.AvailableNodes == 0 {
			hasFailure = true
		}
	}

	if report.Preview != nil {
		if report.Preview.Status == "failed" || report.Preview.Status == "skipped" {
			hasFailure = true
		} else if !report.DryRun && (!report.Preview.Allowed || report.Preview.Status != "success") {
			hasBlocked = true
		}
	}

	if report.Publish != nil {
		if report.Publish.State == "failed" {
			hasFailure = true
		}
		if report.Publish.State == "blocked" {
			hasBlocked = true
		}
	}

	if hasBlocked {
		report.Status = "BLOCKED"
		report.Summary = "Maintenance workflow encountered blocked publication policies"
	} else if hasFailure {
		report.Status = "PARTIAL"
		report.Summary = "Maintenance workflow completed with partial failures recorded"
	} else {
		report.Status = "PASS"
		report.Summary = "Maintenance workflow completed successfully"
	}
}

func (o *MaintenanceOrchestrator) executeRefresh(ctx context.Context, cfg MaintenanceConfig, report *MaintenanceReport) error {
	// The repository caps pages at 100; asking for 1000 still reads only one
	// page. Bulk refresh (including dry-run/validate) must visit every source.
	var subs []domain.Subscription
	for page := 1; ; page++ {
		items, total, err := o.subRepo.List(ctx, domain.SubscriptionFilter{
			Pagination: domain.Pagination{Page: page, PageSize: 100},
		})
		if err != nil {
			return fmt.Errorf("failed to list subscriptions: %w", err)
		}
		subs = append(subs, items...)
		if len(items) == 0 || page*100 >= total {
			break
		}
	}

	summary := &RefreshSummary{
		TotalSources: len(subs),
	}

	var enabledSubs []domain.Subscription
	for _, s := range subs {
		if s.Enabled && s.SourceKind != domain.SubscriptionSourceManual {
			enabledSubs = append(enabledSubs, s)
		}
	}
	summary.EnabledSources = len(enabledSubs)

	if cfg.DryRun {
		for _, s := range enabledSubs {
			summary.Sources = append(summary.Sources, SourceRefreshResult{
				SubscriptionID: s.ID,
				Name:           s.Name,
				Status:         "dry_run_inspected",
				Elapsed:        "0s",
			})
		}
		summary.Summary = fmt.Sprintf("dry run: %d enabled subscriptions inspected (no fetches performed)", len(enabledSubs))
		report.Refresh = summary
		return nil
	}

	if len(enabledSubs) == 0 {
		summary.Summary = "no enabled subscriptions found in database"
		report.Refresh = summary
		return nil
	}

	count := func(value *int) int {
		if value == nil {
			return 0
		}
		return *value
	}
	for _, s := range enabledSubs {
		start := time.Now()
		res, recErr := o.invService.ReconcileSubscription(ctx, s.ID)
		elapsed := time.Since(start).String()

		srcRes := SourceRefreshResult{
			SubscriptionID: s.ID,
			Name:           s.Name,
			Elapsed:        elapsed,
		}

		if res != nil {
			srcRes.ContentDigest = res.ContentDigest
			srcRes.NodesParsed = res.NodesParsed
			srcRes.NodesValid = res.NodesValid
			srcRes.NodesRejected = count(res.NodesRejected)
			srcRes.NodesFiltered = count(res.NodesFiltered)
			srcRes.NoticesCount = count(res.NodesNotices)
			srcRes.ConflictsCount = count(res.NodesConflicts)
			summary.TotalNodesParsed += srcRes.NodesParsed
			summary.TotalNodesValid += srcRes.NodesValid
			summary.TotalNodesRejected += srcRes.NodesRejected
			summary.TotalNodesFiltered += srcRes.NodesFiltered
			summary.TotalNotices += srcRes.NoticesCount
			summary.TotalConflicts += srcRes.ConflictsCount
		}

		if recErr != nil {
			srcRes.Status = "failed"
			srcRes.SafeError = domain.RedactSensitiveInfo(recErr.Error())
			summary.FailedSources++
		} else if res != nil {
			// Only committed, nonempty generations reach this branch.
			srcRes.Status = string(res.Outcome)
			if res.Outcome == domain.FetchOutcomeFailed {
				srcRes.SafeError = res.RedactedError
				summary.FailedSources++
			} else {
				summary.SuccessfulSources++
			}
		}

		summary.Sources = append(summary.Sources, srcRes)
	}

	summary.Summary = fmt.Sprintf("refreshed %d enabled sources (%d successful, %d failed, %d valid source entries; %d parser-rejected, %d filtered, %d notices, %d conflicts)",
		summary.EnabledSources, summary.SuccessfulSources, summary.FailedSources, summary.TotalNodesValid,
		summary.TotalNodesRejected, summary.TotalNodesFiltered, summary.TotalNotices, summary.TotalConflicts)
	report.Refresh = summary
	return nil
}

func (o *MaintenanceOrchestrator) executeProbe(ctx context.Context, cfg MaintenanceConfig, report *MaintenanceReport) error {
	nodes, total, err := o.nodeRepo.List(ctx, domain.NodeFilter{
		Scope:          domain.NodeScopeEnabledSubscriptions,
		ActiveOnly:     true,
		ExcludeNotices: true,
		Pagination:     domain.Pagination{Page: 1, PageSize: 10000},
	})
	if err != nil {
		return fmt.Errorf("failed to list nodes for probe: %w", err)
	}

	kindsStr := make([]string, len(cfg.Kinds))
	for i, k := range cfg.Kinds {
		kindsStr[i] = string(k)
	}

	executionKinds := domain.ProbeExecutionKinds(cfg.Kinds)
	summary := &ProbeSummary{
		TotalNodesTargeted:  total,
		TotalTasksScheduled: total * len(executionKinds),
		KindsRequested:      kindsStr,
	}

	if cfg.DryRun {
		summary.RunID = "dry-run"
		summary.Summary = fmt.Sprintf("dry run: planned %d probe tasks across %d nodes", summary.TotalTasksScheduled, total)
		report.Probe = summary
		return nil
	}

	if total == 0 || len(nodes) == 0 {
		summary.RunID = "none"
		summary.Summary = "no active nodes in inventory to probe"
		report.Probe = summary
		return nil
	}

	nodeIDs := make([]string, len(nodes))
	for i, n := range nodes {
		nodeIDs[i] = n.LogicalID
	}

	probeStart := time.Now()
	runCmd := probe.CreateRunCommand{
		ActorScope:     "maintenance",
		IdempotencyKey: "maintain-probe-" + report.RunID,
		ConfigRevision: "rev-maintenance",
		NodeLogicalIDs: nodeIDs,
		Kinds:          cfg.Kinds,
	}

	run, err := o.probeService.Create(ctx, runCmd)
	if err != nil {
		return fmt.Errorf("failed to create probe run: %w", err)
	}
	summary.RunID = run.ID

	completion, runErr := o.probeService.TriggerRunWithCompletion(ctx, run.ID, nodeIDs, cfg.Kinds, o.probeRunner)
	summary.Elapsed = time.Since(probeStart).String()
	report.Probe = summary
	if completion == nil {
		summary.Summary = "completion_unavailable: accepted run could not supply its complete operation result"
		return fmt.Errorf("probe completion_unavailable for run %s: %w", run.ID, runErr)
	}
	if runErr != nil || completion.Run.State != domain.ProbeRunStateSucceeded {
		summary.Summary = "probe execution incomplete"
		report.Status = "PARTIAL"
	}
	// This operation's committed facts were copied before retention. Receipt
	// identity or a newer current result is never a substitute for its report.
	if err := validateMaintenanceCompletion(completion, run.ID, nodeIDs); err != nil {
		summary.Summary = "completion_unavailable: accepted execution facts are incomplete"
		return err
	}
	executionKinds = completion.Run.Kinds
	summary.TotalNodesTargeted = completion.Run.TargetNodeCount
	summary.TotalTasksScheduled = len(completion.Items)
	obsList := completion.Observations
	itemMap := make(map[string]domain.ProbeItem, len(completion.Items))
	for _, item := range completion.Items {
		itemMap[item.ID] = item
	}
	obsMap := make(map[string]map[domain.ProbeKind]domain.ProbeObservation)
	var totalBodyBytes int64
	summary.ByteMetric = "application_response_body_excludes_headers_tls_transport_nic"
	for _, obs := range obsList {
		if _, ok := obsMap[obs.NodeLogicalID]; !ok {
			obsMap[obs.NodeLogicalID] = make(map[domain.ProbeKind]domain.ProbeObservation)
		}
		obsMap[obs.NodeLogicalID][obs.Kind] = obs
		obs.SyncEvidenceData()
		obsMap[obs.NodeLogicalID][obs.Kind] = obs
		if obs.Attempt != nil {
			totalBodyBytes += obs.Attempt.BodyBytes
			summary.BodyBudgetLimit = obs.Attempt.BudgetLimit
		}
	}
	summary.TotalBytesDownloaded = totalBodyBytes

	var rows []ProbeReportRow
	var availableNodesCount int
	var completedTasks int
	var failedTasks int
	var skippedTasks int

	for _, n := range nodes {
		nodeObs := obsMap[n.LogicalID]
		aliveObs, hasAlive := nodeObs[domain.ProbeKindBaseline]
		passedAlive := hasAlive && aliveObs.Verdict == domain.VerdictAvailable
		if passedAlive {
			availableNodesCount++
		}

		for _, kind := range executionKinds {
			item := itemMap[domain.ProbeItemID(run.ID, n.LogicalID, kind)]
			if obs, exists := nodeObs[kind]; exists {
				status := string(obs.Verdict)
				if obs.Verdict == domain.VerdictError {
					status = "fail"
				}
				if obs.Attempt != nil {
					status = obs.Attempt.Category
					if !obs.Attempt.Executed && obs.Attempt.Reason != "" {
						status = obs.Attempt.Reason
					}
				}
				if obs.ConnectionRevision == nil || item.ConnectionRevision == nil || *obs.ConnectionRevision != *item.ConnectionRevision {
					status = "stale"
				}
				if item.ResultError != "" {
					status = "fail"
				}
				switch status {
				case "available", "success":
					completedTasks++
				case "fail", "error":
					failedTasks++
				case "restricted":
					summary.RestrictedTasks++
				case "cancelled", "deadline_exceeded":
					summary.CancelledTasks++
				case "budget_not_executed":
					summary.BudgetNotExecutedTasks++
				case "dependency_skipped":
					skippedTasks++
				case "stale", "configuration_mismatch":
					summary.StaleTasks++
				default:
					summary.UnknownTasks++
				}
				errCode := item.ResultError
				if errCode == "" {
					if obs.SafeDetail != nil && obs.SafeDetail.Code != "" {
						errCode = obs.SafeDetail.Code
					} else if status == "fail" {
						errCode = "probe_failed"
					}
				}

				skipReason := ""
				if status == "dependency_skipped" {
					skipReason = "alive_gating_dependency_failed"
				}
				rows = append(rows, ProbeReportRow{
					ItemID: item.ID, ExecutionState: item.State, ExecutionReason: item.Reason,
					SkipReason:         skipReason,
					Attempt:            obs.Attempt,
					RawVerdict:         obs.Verdict,
					ResultError:        item.ResultError,
					RiskSource:         obs.RiskSource,
					NodeID:             n.LogicalID,
					Kind:               string(kind),
					Status:             status,
					ErrorCode:          errCode,
					SafeDetail:         obs.SafeDetail,
					LatencyMS:          obs.LatencyMS,
					ConnectionRevision: obs.ConnectionRevision,
					Engine:             "mihomo",
					ObservedAt:         obs.ObservedAt.Format(time.RFC3339),
				})
			} else {
				row := ProbeReportRow{NodeID: n.LogicalID, Kind: string(kind), Engine: "mihomo", ItemID: item.ID,
					ExecutionState: item.State, ExecutionReason: item.Reason, ConnectionRevision: item.ConnectionRevision, ErrorCode: item.Reason}
				switch {
				case item.State == "cancelled" || item.State == "expired":
					row.Status, row.SkipReason = "cancelled", "task_not_completed"
					if item.State == "expired" {
						row.Status = "deadline_exceeded"
					}
					summary.CancelledTasks++
				case item.State == "skipped" && item.Reason == "dependency_skipped":
					row.Status, row.SkipReason = "dependency_skipped", "alive_gating_dependency_failed"
					skippedTasks++
				case item.State == "skipped" && item.Reason == "budget_not_executed":
					row.Status, row.SkipReason = "budget_not_executed", item.Reason
					summary.BudgetNotExecutedTasks++
				case item.State == "skipped":
					row.Status, row.SkipReason = "skipped", item.Reason
					skippedTasks++
				case item.State == "failed":
					row.Status = "fail"
					failedTasks++
				default:
					row.Status, row.ErrorCode = "unknown", "execution_incomplete"
					summary.UnknownTasks++
				}
				rows = append(rows, row)
			}
		}
	}

	summary.CompletedTasks = completedTasks
	summary.FailedTasks = failedTasks
	summary.SkippedTasks = skippedTasks
	summary.AvailableNodes = availableNodesCount
	summary.Rows = rows
	summary.Summary = fmt.Sprintf("probed %d nodes: %d available, %d completed tasks, %d skipped, %d failed",
		total, availableNodesCount, completedTasks, skippedTasks, failedTasks)

	if skippedTasks+summary.RestrictedTasks+summary.UnknownTasks+summary.CancelledTasks+summary.BudgetNotExecutedTasks+summary.StaleTasks > 0 {
		report.Status = "PARTIAL"
	}
	report.Probe = summary
	return nil
}

func (o *MaintenanceOrchestrator) executePreview(ctx context.Context, cfg MaintenanceConfig, report *MaintenanceReport) error {
	summary := &PreviewSummary{
		Target: string(domain.TargetMihomo),
	}

	if cfg.DryRun {
		summary.Status = "dry_run_inspected"
		summary.Summary = "dry run: preview preflight inspected (no publication created)"
		report.Preview = summary
		return nil
	}

	if o.pubService == nil {
		summary.Status = "skipped"
		summary.Summary = "publication service not configured"
		report.Preview = summary
		return nil
	}

	prev, err := o.pubService.Preview(ctx, publication.PreviewQuery{
		Target:                         domain.TargetMihomo,
		PruneUnavailableOptionalGroups: cfg.OmitUnavailableOptionalGroups,
		OmitUnavailableOptionalGroups:  cfg.OmitUnavailableOptionalGroups,
	})
	if err != nil {
		summary.Allowed = false
		summary.Status = "failed"
		summary.Diagnostics = []string{domain.RedactSensitiveInfo(err.Error())}
		summary.Summary = "preview generation failed"
		report.Preview = summary
		return fmt.Errorf("preview generation failed: %w", err)
	}

	if prev == nil {
		summary.Status = "failed"
		summary.Summary = "preview returned no result"
		report.Preview = summary
		return fmt.Errorf("preview returned no result")
	}
	if prev != nil {
		// Preview only returns a successful artifact after its own preflight.
		allowed := prev.SnapshotID != "" && len(prev.Content) > 0
		nodeCount := prev.Manifest.NodeCount

		summary.SnapshotID = prev.SnapshotID
		summary.Target = string(prev.Target)
		summary.Allowed = allowed
		summary.NodeCount = nodeCount
		summary.DiagnosticsCount = len(prev.Diagnostics)
		summary.ContentDigest = prev.ContentDigest
		summary.BytesSize = len(prev.Content)

		diagStrs := make([]string, 0, len(prev.Diagnostics))
		for _, d := range prev.Diagnostics {
			diagStrs = append(diagStrs, fmt.Sprintf("[%s] %s: %s", d.Severity, d.Code, domain.RedactSensitiveInfo(d.Message)))
		}
		summary.Diagnostics = diagStrs

		if allowed {
			summary.Status = "success"
			summary.Summary = fmt.Sprintf("generated valid preview snapshot %s (%d nodes, %d bytes)",
				prev.SnapshotID, nodeCount, len(prev.Content))
		} else {
			summary.Status = "blocked"
			summary.Summary = "preview generated but policy preflight blocked publication"
		}
	}

	report.Preview = summary
	return nil
}

func (o *MaintenanceOrchestrator) executePublish(ctx context.Context, cfg MaintenanceConfig, report *MaintenanceReport) error {
	summary := &PublishSummary{
		Target: string(domain.TargetMihomo),
	}

	if !cfg.SnapshotPublish {
		summary.State = "skipped"
		summary.Summary = "publication activation not requested (run with --snapshot-publish to activate)"
		report.Publish = summary
		return nil
	}

	if cfg.DryRun {
		summary.State = "dry_run_inspected"
		summary.Summary = "dry run: no publication activated"
		report.Publish = summary
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if o.pubService == nil {
		summary.State = "failed"
		summary.Summary = "publication service not configured"
		report.Publish = summary
		return nil
	}

	snapshotID := strings.TrimSpace(cfg.SnapshotID)
	if cfg.Operation == OperationValidate {
		if !validateReadyToActivate(report) {
			summary.State = "blocked"
			summary.Summary = "required validation stages did not all complete successfully"
			report.Publish = summary
			return nil
		}
		snapshotID = report.Preview.SnapshotID
	}
	if snapshotID == "" {
		summary.State = "failed"
		summary.Summary = "standalone publish requires --snapshot-id"
		report.Publish = summary
		return nil
	}

	pubRes, err := o.pubService.Publish(ctx, publication.PublishCommand{
		Target:                         domain.TargetMihomo,
		SnapshotID:                     snapshotID,
		ActorKind:                      domain.ActorKindAdmin,
		RequestID:                      report.RunID,
		PruneUnavailableOptionalGroups: cfg.OmitUnavailableOptionalGroups,
		OmitUnavailableOptionalGroups:  cfg.OmitUnavailableOptionalGroups,
	})
	if err != nil {
		summary.State = "failed"
		summary.Summary = fmt.Sprintf("publication failed: %s", domain.RedactSensitiveInfo(err.Error()))
		report.Publish = summary
		return nil
	}

	exportURL := pubRes.ExportURL
	if idx := strings.Index(exportURL, "?token="); idx != -1 {
		exportURL = exportURL[:idx] + "?token=***"
	}

	summary.PublicationID = pubRes.Publication.ID
	summary.State = string(pubRes.Publication.State)
	summary.ContentDigest = pubRes.ContentDigest
	summary.Size = pubRes.Size
	summary.ExportURL = exportURL
	summary.Summary = fmt.Sprintf("activated immutable publication %s", pubRes.Publication.ID)

	report.Publish = summary
	return nil
}

func (o *MaintenanceOrchestrator) saveReportFile(report *MaintenanceReport, reportDir string) error {
	if reportDir == "" {
		reportDir = "./reports"
	}
	if err := os.MkdirAll(reportDir, 0700); err != nil {
		return fmt.Errorf("failed to create report directory %q: %w", reportDir, err)
	}
	if err := os.Chmod(reportDir, 0700); err != nil {
		return fmt.Errorf("failed to secure report directory: %w", err)
	}

	timestamp := report.StartedAt.Format("20060102T150405Z")
	filename := fmt.Sprintf("maintenance-report-%s.json", timestamp)
	filePath := filepath.Join(reportDir, filename)

	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal report json: %w", err)
	}

	f, err := os.OpenFile(filePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return fmt.Errorf("failed to open report file %q: %w", filePath, err)
	}
	defer f.Close()
	if err := f.Chmod(0600); err != nil {
		return fmt.Errorf("failed to secure report file: %w", err)
	}

	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("failed to write report file %q: %w", filePath, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("failed to close report file %q: %w", filePath, err)
	}

	report.ReportFilePath = filePath
	return nil
}
