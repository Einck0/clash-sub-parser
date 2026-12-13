package sqlite

import (
	"context"
	"fmt"
	"strings"

	"clash-sub-parser/internal/domain"
)

// Attach only an unambiguous canonical source for the selected observation and
// node. Query after selection so duplicates cannot change ranking or pagination.
// Source is read-only metadata: neither runner identity nor evidence JSON can
// supply it, including when the canonical save failed after probe persistence.
func (r *probeObservationRepository) attachRiskSources(ctx context.Context, observations []domain.ProbeObservation) error {
	return attachProbeRiskSources(ctx, r.db, observations)
}

func attachProbeRiskSources(ctx context.Context, reader queryExecutor, observations []domain.ProbeObservation) error {
	byID := make(map[string]int)
	ids := make([]string, 0, len(observations))
	for i := range observations {
		observations[i].RiskSource = nil
		if observations[i].Kind == domain.ProbeKindIPRisk {
			byID[observations[i].ID] = i
			ids = append(ids, observations[i].ID)
		}
	}
	const chunkSize = 100
	for start := 0; start < len(ids); start += chunkSize {
		end := min(start+chunkSize, len(ids))
		placeholders := make([]string, end-start)
		args := make([]any, end-start)
		for i, id := range ids[start:end] {
			placeholders[i], args[i] = "?", id
		}
		// Count all links before checking node identity: a matching link plus a
		// conflicting wrong-node link is still ambiguous, not a single source.
		query := `SELECT probe_observation_id, COUNT(*), MIN(node_logical_id), MIN(provider), MIN(provider_schema_version)
			FROM ip_risk_observations
			WHERE probe_observation_id IN (` + strings.Join(placeholders, ",") + `)
			GROUP BY probe_observation_id;`
		rows, err := reader.QueryContext(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("failed to read probe risk sources: %w", err)
		}
		for rows.Next() {
			var id, nodeID, provider, schema string
			var count int
			if err := rows.Scan(&id, &count, &nodeID, &provider, &schema); err != nil {
				rows.Close()
				return fmt.Errorf("failed to scan probe risk source: %w", err)
			}
			obs := &observations[byID[id]]
			if count == 1 && nodeID == obs.NodeLogicalID && strings.TrimSpace(provider) != "" && strings.TrimSpace(schema) != "" {
				obs.RiskSource = &domain.ProviderRef{Provider: provider, SchemaVersion: schema}
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return fmt.Errorf("failed to iterate probe risk sources: %w", err)
		}
		if err := rows.Close(); err != nil {
			return fmt.Errorf("failed to close probe risk sources: %w", err)
		}
	}
	return nil
}
