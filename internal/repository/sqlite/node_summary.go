package sqlite

import (
	"context"
	"fmt"
	"strings"
	"time"

	"clash-sub-parser/internal/domain"
)

// A raw probe score/band predicate is independent of the risk policy. Only
// these four policy-derived fields require ranking canonical observations.
func hasRiskPolicyFilter(filter domain.NodeFilter) bool {
	return len(filter.RiskDecisions) > 0 || len(filter.RiskBands) > 0 || len(filter.RiskProviders) > 0 || len(filter.RiskStatuses) > 0
}

// Keep aggregation and pagination on the same predicate builder; never count a
// fetched page or interpret missing observations as healthy/unhealthy.
func readModelPredicates(filter domain.NodeFilter, prefix string) ([]string, []any) {
	where, args := buildNodeFilterPredicates(filter, prefix)
	appendValues := func(column string, values []string) {
		if len(values) == 0 {
			return
		}
		marks := make([]string, len(values))
		for i, value := range values {
			marks[i] = "?"
			args = append(args, value)
		}
		where = append(where, prefix+column+" IN ("+strings.Join(marks, ",")+")")
	}
	decisions := make([]string, len(filter.RiskDecisions))
	for i, value := range filter.RiskDecisions {
		decisions[i] = string(value)
	}
	bands := make([]string, len(filter.RiskBands))
	for i, value := range filter.RiskBands {
		bands[i] = string(value)
	}
	statuses := make([]string, len(filter.RiskStatuses))
	for i, value := range filter.RiskStatuses {
		statuses[i] = string(value)
	}
	appendValues("risk_decision", decisions)
	appendValues("risk_band", bands)
	appendValues("risk_provider", filter.RiskProviders)
	appendValues("risk_status", statuses)
	return where, args
}

func (r *nodeRepository) SummarizeNodes(ctx context.Context, filter domain.NodeFilter, activeIDs []string) (*domain.NodeHealthSummary, error) {
	filter.HealthStatuses = nil
	now := domain.NowUTC()
	if filter.Now != nil && !filter.Now.IsZero() {
		now = filter.Now.UTC()
	}
	filter.Now = &now
	// A health facet needs only node identity, not connections or risk
	// summaries. Evaluate the full risk projection only to filter on it.
	cte := "WITH node_eval AS (SELECT * FROM nodes)"
	var args []any
	if hasRiskPolicyFilter(filter) {
		policy, err := r.resolveTargetRiskPolicy(ctx, filter.RiskPolicyRevisions)
		if err != nil {
			return nil, err
		}
		cte, args = riskProjection(policy, now)
	}
	where, predicateArgs := readModelPredicates(filter, "node_eval.")
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = " WHERE " + strings.Join(where, " AND ")
	}
	args = append(args, now.Format(time.RFC3339Nano)) // currentBaselineHealthSQL clock
	args = append(args, predicateArgs...)
	activeSQL := "0"
	if len(activeIDs) > 0 {
		marks := make([]string, len(activeIDs))
		for i, id := range activeIDs {
			marks[i] = "?"
			args = append(args, id)
		}
		activeSQL = "logical_id IN (" + strings.Join(marks, ",") + ")"
	}
	query := fmt.Sprintf(`%s, matched_health AS MATERIALIZED (
	 SELECT node_eval.logical_id, %s AS health FROM node_eval %s
	) SELECT COUNT(*), COALESCE(SUM(health='healthy'),0),
	 COALESCE(SUM(health='unhealthy'),0), COALESCE(SUM(health='unknown'),0),
	 COALESCE(SUM(%s),0) FROM matched_health`, cte, currentBaselineHealthSQL("node_eval."), whereSQL, activeSQL)
	result := &domain.NodeHealthSummary{Scope: filter.Scope, ObservedAt: now}
	var probing int
	if err := r.db.QueryRowContext(ctx, query, args...).Scan(&result.All, &result.Healthy, &result.Unhealthy, &result.Unknown, &probing); err != nil {
		return nil, err
	}
	result.Probing = &probing
	return result, nil
}
