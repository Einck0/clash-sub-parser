package probe

import (
	"context"
	"errors"
	"net/http"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsruntime"
	"clash-sub-parser/internal/probe/mihomo"
	"clash-sub-parser/internal/probe/platform"
	"clash-sub-parser/internal/probe/queue"
)

// WithDNSRuntime installs the service-owned manager shared by manual and periodic
// producers. WithNodeDialer remains an explicit fixture/experiment override.
func WithDNSRuntime(manager *dnsruntime.Manager, load dnsruntime.SnapshotLoader) DefaultRunnerOption {
	return func(r *DefaultRunner) { r.dnsManager = manager; r.dnsLoader = load }
}
func runtimeNodeDialer(lease *dnsruntime.RunLease, lifetime context.Context) NodeDialer {
	return func(ctx context.Context, node domain.Node) (*http.Client, func() error, error) {
		openCtx, cancel := context.WithCancel(ctx)
		stopOpen := context.AfterFunc(lifetime, cancel)
		defer func() { stopOpen(); cancel() }()
		if lifetime.Err() != nil {
			cancel()
		}
		session, err := lease.OpenSession(openCtx, node)
		if err != nil {
			return nil, nil, err
		}
		pc, err := mihomo.NewProxyClientFromOutbound(session, 5*time.Second, "probe-worker")
		if err != nil {
			_ = session.CloseAndWait()
			return nil, nil, ErrClientBuildFailed
		}
		// A node's run lifetime, not just its HTTP request deadline, closes idle and
		// active streams. Lease.Close remains the final owner if cancellation races.
		stop := context.AfterFunc(lifetime, func() { _ = session.Close() })
		return pc.Client, func() error {
			stop()
			return errors.Join(pc.Close(), session.CloseAndWait())
		}, nil
	}
}
func dnsAttempt(status domain.ProbeDNSStatus) *domain.ProbeDNSAttempt {
	d := &domain.ProbeDNSAttempt{Source: status.Source, SettingsRevision: status.SettingsRevision, NodeSource: status.NodeSource, BootstrapSource: status.BootstrapSource, State: status.State}
	if status.Generation != nil {
		d.Generation = *status.Generation
	}
	return d
}

// Configuration/read/admission failures are explicit non-executed results. The
// current baseline becomes unknown (never unhealthy), rather than showing the
// previous successful attempt as this request's result.
func (r *DefaultRunner) recordDNSNotExecuted(ctx context.Context, run *domain.ProbeRun, nodes []domain.Node, kinds []domain.ProbeKind, cause error) error {
	reason := "dns_runtime_unavailable"
	status := domain.ProbeDNSStatus{State: "unavailable", Source: "unknown"}
	var admission *dnsruntime.AdmissionError
	if errors.As(cause, &admission) {
		reason = admission.Code
		status = admission.Status
	}
	queryEvidence := dnsruntime.EvidenceFromError(cause)
	stage := "dns_config"
	if queryEvidence != nil {
		reason, stage = queryEvidence.Code, queryEvidence.Stage
	}
	if errors.Is(cause, queue.ErrSchedulerClosed) {
		reason, stage = "scheduler_closed", "control"
		queryEvidence = nil
	}
	if errors.Is(cause, context.Canceled) {
		reason, stage = "cancelled", "control"
		queryEvidence = nil
	}
	if errors.Is(cause, context.DeadlineExceeded) {
		reason, stage = "deadline_exceeded", "control"
		queryEvidence = nil
	}
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	meter, _ := ctx.Value(runMeterKey{}).(*runMeter)
	var result error
	for _, node := range nodes {
		for _, kind := range kinds {
			markSaved := func() {
				if meter != nil {
					meter.mu.Lock()
					if meter.seen != nil {
						meter.seen[node.LogicalID+"/"+string(kind)] = true
					}
					meter.mu.Unlock()
				}
			}
			if ledger, ok := r.runs.(domain.ProbeItemRepository); ok {
				state := "skipped"
				if reason == "cancelled" {
					state = "cancelled"
				}
				if reason == "deadline_exceeded" {
					state = "expired"
				}
				err := ledger.TransitionItem(persistCtx, domain.ProbeItemID(run.ID, node.LogicalID, kind), state, reason)
				if de, ok := domain.AsDomainError(err); err != nil && (!ok || de.Code != "item_terminal_or_out_of_order") {
					result = errors.Join(result, err)
					continue
				}
				if kind != domain.ProbeKindBaseline {
					markSaved()
					continue
				}
			}
			now := r.clock().UTC()
			prof := profileForKind(kind)
			obs := &domain.ProbeObservation{ID: domain.MustNewUUIDv7(), ProbeRunID: run.ID, NodeLogicalID: node.LogicalID, Kind: kind, Verdict: domain.VerdictSkipped, ObservedAt: now, RedactedSummary: "reason=" + reason,
				Attempt:    &domain.ProbeAttemptEvidence{Executed: false, Category: "environment", Reason: reason, RawVerdict: domain.VerdictSkipped, ConfigFingerprint: nodeFingerprint(node), ConfigRevision: run.ConfigRevision, Profile: prof.Version, Contract: prof.Contract, Engine: mihomo.CoreVersion(), Source: "csp-runner", AttemptID: run.ID + "/" + node.LogicalID + "/" + string(kind), StartedAt: run.CreatedAt, FinishedAt: now, DNS: dnsAttempt(status), DNSQuery: queryEvidence},
				SafeDetail: &domain.SafeDetail{Stage: stage, Code: reason, DNS: dnsAttempt(status), DNSQuery: queryEvidence}}
			if node.ConnectionRevision > 0 {
				rev := node.ConnectionRevision
				obs.ConnectionRevision = &rev
			}
			obs.EvidenceDigest = domain.ComputeProbeEvidenceDigest(run.ID, node.LogicalID, prof.Version, obs.Verdict, 0, reason)
			obs.SyncEvidenceData()
			if err := r.observations.Create(persistCtx, obs); err != nil {
				result = errors.Join(result, err)
			} else {
				markSaved()
			}
		}
	}
	return result
}

// aggregateDNSFailures never uses ResponseRecorder's last error as a substitute
// for the other requests. Every executed failure must prove infrastructure, with
// no completed HTTP response or unknown transport sibling, to set environment.
func aggregateDNSFailures(rows []platform.ResponseEvidence, dialErr, controlErr error) (*domain.ProbeDNSQueryEvidence, bool) {
	var observations *domain.ProbeDNSQueryEvidence
	allEnvironment, allCausal, sameTerminal := true, true, true
	var terminal *domain.ProbeDNSQueryEvidence
	count := 0
	include := func(e *domain.ProbeDNSQueryEvidence, failed bool) {
		count++
		if e != nil {
			observations = domain.MergeDNSObservations(observations, e)
		}
		if !failed || e == nil || e.Code == "" {
			allEnvironment, allCausal = false, false
			return
		}
		allEnvironment = allEnvironment && e.Environment
		if terminal == nil {
			terminal = e
		} else if terminal.Stage != e.Stage || terminal.Code != e.Code {
			sameTerminal = false
		}
	}
	for _, row := range rows {
		include(domain.SanitizeProbeDNSQueryEvidence(row.DNSQuery), row.Status == 0 && row.Reason != "" && row.Reason != "budget_not_executed" && row.Reason != "not_scheduled" && row.Reason != "cancelled" && row.Reason != "deadline_exceeded")
	}
	if dialErr != nil {
		include(dnsruntime.EvidenceFromError(dialErr), true)
	}
	if observations == nil {
		return nil, false
	}
	if count == 0 || controlErr != nil {
		return observations, false
	}
	if allCausal && sameTerminal && terminal != nil {
		observations.Stage, observations.Code = terminal.Stage, terminal.Code
	} else if allEnvironment {
		observations.Stage, observations.Code = "dns_runtime", "dns_environment_failed"
	} else if allCausal {
		observations.Stage, observations.Code = "outbound_unknown", "outbound_dial_failed"
	}
	return domain.SanitizeProbeDNSQueryEvidence(observations), allEnvironment
}

// A uniform per-response reason is meaningful; completion order of unlike
// failures is not. Control precedence and platform verdicts remain with runner.
func uniformResponseFailure(rows []platform.ResponseEvidence) string {
	reason := ""
	for _, row := range rows {
		if row.Status != 0 || row.Reason == "" {
			return ""
		}
		if reason != "" && row.Reason != reason {
			return ""
		}
		reason = row.Reason
	}
	return reason
}
