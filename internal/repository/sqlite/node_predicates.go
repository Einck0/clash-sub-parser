package sqlite

import (
	"fmt"
	"strings"
	"time"

	"clash-sub-parser/internal/domain"
)

// Adopted pointers, not fetch/payload timestamps, define current inventory.
// A state row with NULL pointers is an intentional empty generation (e.g. reset).
// Only absent state may recover the source-revision-matched original slot.
const adoptedSnapshotCandidatesSubquery = `SELECT s.id AS subscription_id,
 CASE WHEN c.subscription_id IS NOT NULL THEN c.applied_fetch_id ELSE o.fetch_id END AS fetch_id,
 CASE WHEN c.subscription_id IS NOT NULL THEN c.applied_payload_id ELSE
   (SELECT p.id FROM subscription_payloads p WHERE p.subscription_id=s.id AND p.fetch_id=o.fetch_id
    AND (SELECT COUNT(*) FROM subscription_payloads p2 WHERE p2.subscription_id=s.id AND p2.fetch_id=o.fetch_id)=1)
 END AS payload_id,
 CASE WHEN c.subscription_id IS NOT NULL THEN c.source_revision ELSE o.source_revision END AS source_revision
 FROM subscriptions s
 LEFT JOIN subscription_current_state c ON c.subscription_id=s.id
 LEFT JOIN subscription_original_configs o ON c.subscription_id IS NULL AND o.subscription_id=s.id AND o.source_revision=s.revision`

const adoptedSnapshotsSubquery = `SELECT a.subscription_id,a.fetch_id,a.payload_id,a.source_revision
 FROM (` + adoptedSnapshotCandidatesSubquery + `) a
 JOIN subscription_fetches f ON f.id=a.fetch_id AND f.subscription_id=a.subscription_id
 JOIN subscription_payloads p ON p.id=a.payload_id AND p.subscription_id=a.subscription_id AND p.fetch_id=f.id
 WHERE f.outcome IN ('success','partial')
 AND (f.source_revision IS NULL OR f.source_revision=a.source_revision)`

const currentUsefulPayloadsSubquery = `SELECT payload_id AS id FROM (` + adoptedSnapshotsSubquery + `)`

const confirmedNoticeExclusionSubquery = `SELECT se1.node_logical_id FROM subscription_entries se1
WHERE se1.node_logical_id IS NOT NULL
  AND se1.payload_id IN (` + currentUsefulPayloadsSubquery + `)
  AND COALESCE(
      (SELECT seo.user_kind_override
       FROM subscription_entry_overrides seo
       WHERE seo.subscription_id = se1.subscription_id
         AND ((se1.override_anchor != '' AND seo.override_anchor = se1.override_anchor) OR (se1.source_key != '' AND seo.override_anchor = se1.source_key))
       ORDER BY seo.override_at DESC, seo.rowid DESC
       LIMIT 1),
      se1.entry_kind
  ) = 'notice'
  AND NOT EXISTS (
      SELECT 1 FROM subscription_entries se2
      WHERE se2.node_logical_id = se1.node_logical_id
        AND se2.payload_id IN (` + currentUsefulPayloadsSubquery + `)
        AND (
            SELECT seo2.user_kind_override
            FROM subscription_entry_overrides seo2
            WHERE seo2.subscription_id = se2.subscription_id
              AND ((se2.override_anchor != '' AND seo2.override_anchor = se2.override_anchor) OR (se2.source_key != '' AND seo2.override_anchor = se2.source_key))
            ORDER BY seo2.override_at DESC, seo2.rowid DESC
            LIMIT 1
        ) = 'proxy'
  )`

// Enabled inventory classification must ignore disabled subscriptions on both
// sides: neither a disabled notice nor a disabled explicit proxy may affect a
// currently enabled shared node. Keep the unscoped query above for legacy asset
// classification and disabled subscriptions' retained source counts.
// Materialize the current payload set before reading entries, then resolve each
// current enabled entry's override once. CROSS JOIN keeps payloads as the outer
// loop so the existing (payload_id, ordinal) index avoids scanning retained
// history. A plain proxy entry is not an explicit proxy override: only the latter
// rescues a shared node from another current entry's notice classification.
const enabledNoticeExclusionSubquery = `WITH
current_payloads AS MATERIALIZED (` + currentUsefulPayloadsSubquery + `),
resolved_entries AS MATERIALIZED (
    SELECT se.node_logical_id, se.entry_kind,
           (SELECT seo.user_kind_override
            FROM subscription_entry_overrides seo
            WHERE seo.subscription_id = se.subscription_id
              AND ((se.override_anchor != '' AND seo.override_anchor = se.override_anchor)
                   OR (se.source_key != '' AND seo.override_anchor = se.source_key))
            ORDER BY seo.override_at DESC, seo.rowid DESC
            LIMIT 1) AS explicit_kind
    FROM current_payloads cp
    CROSS JOIN subscription_entries se ON se.payload_id = cp.id
    JOIN subscriptions s ON s.id = se.subscription_id AND s.enabled = 1
    WHERE se.node_logical_id IS NOT NULL
)
SELECT node_logical_id
FROM resolved_entries
GROUP BY node_logical_id
HAVING MAX(CASE WHEN COALESCE(explicit_kind, entry_kind) = 'notice' THEN 1 ELSE 0 END) = 1
   AND MAX(CASE WHEN explicit_kind = 'proxy' THEN 1 ELSE 0 END) = 0`

// Aliases ns and s must identify the source and its subscription respectively.
const currentEnabledSourcePredicate = `s.enabled = 1
  AND ns.last_seen_fetch_id != ''
  AND ns.last_seen_fetch_id = (
      SELECT a.fetch_id FROM (` + adoptedSnapshotsSubquery + `) a
      WHERE a.subscription_id = s.id
  )`

const enabledSubscriptionsInventorySubquery = `SELECT DISTINCT ns.node_logical_id
FROM node_sources ns
JOIN subscriptions s ON ns.subscription_id = s.id
WHERE ` + currentEnabledSourcePredicate + `
UNION
SELECT n.logical_id
FROM nodes n
WHERE n.active = 1
  AND EXISTS (SELECT 1 FROM node_source_history h WHERE h.node_logical_id = n.logical_id AND h.cause = 'manual_confirmed')`

func nodeFilterTime(filter domain.NodeFilter) time.Time {
	if filter.Now != nil && !filter.Now.IsZero() {
		return filter.Now.UTC()
	}
	return domain.NowUTC()
}

// Sorting and threshold predicates must classify exactly the same observation.
func nodeSortMetricSQL(filter domain.NodeFilter, prefix string) (string, []any) {
	var metric string
	switch filter.SortBy {
	case "latency_ms":
		metric = currentBaselineLatencySQL(prefix)
	case "speed_kib_s":
		metric = currentSpeedSQL(prefix)
	default:
		return "", nil
	}
	return metric, []any{nodeFilterTime(filter).Format(time.RFC3339Nano)}
}

// Project the exact sort key alongside the selected page. ORDER BY the alias
// to avoid evaluating a second correlated observation lookup for each node.
func nodePageOrder(filter domain.NodeFilter, prefix string) (metric string, args []any, orderBy string) {
	metric, args = nodeSortMetricSQL(filter, prefix)
	if metric == "" {
		return "NULL", nil, nodeOrderBy(filter, prefix, "")
	}
	return metric, args, nodeOrderBy(filter, prefix, "sort_value")
}

func nodeSortDestination(model *domain.NodeReadModel, sortBy string) any {
	if sortBy == "speed_kib_s" {
		return &model.SortSpeedKiBS
	}
	return &model.SortLatencyMS
}

// buildNodeFilterPredicates constructs standard WHERE clauses and arguments for node queries.
// colPrefix can be "n." or "" or any table alias.
func buildNodeFilterPredicates(filter domain.NodeFilter, colPrefix string) ([]string, []any) {
	where := make([]string, 0)
	args := make([]any, 0)

	// Scope E: current enabled subscription inventory
	if filter.Scope == domain.NodeScopeEnabledSubscriptions {
		where = append(where, fmt.Sprintf("%slogical_id IN (%s)", colPrefix, enabledSubscriptionsInventorySubquery))
		where = append(where, fmt.Sprintf("%slogical_id NOT IN (%s)", colPrefix, enabledNoticeExclusionSubquery))
	} else if filter.ExcludeNotices {
		where = append(where, fmt.Sprintf("%slogical_id NOT IN (%s)", colPrefix, confirmedNoticeExclusionSubquery))
	}

	if filter.ActiveOnly {
		where = append(where, fmt.Sprintf("%sactive = 1", colPrefix))
	}

	if len(filter.LogicalIDs) > 0 {
		placeholders := make([]string, len(filter.LogicalIDs))
		for i, id := range filter.LogicalIDs {
			placeholders[i] = "?"
			args = append(args, id)
		}
		where = append(where, fmt.Sprintf("%slogical_id IN (%s)", colPrefix, strings.Join(placeholders, ",")))
	}

	if len(filter.Protocols) > 0 {
		placeholders := make([]string, len(filter.Protocols))
		for i, p := range filter.Protocols {
			placeholders[i] = "?"
			args = append(args, string(p))
		}
		where = append(where, fmt.Sprintf("%sprotocol IN (%s)", colPrefix, strings.Join(placeholders, ",")))
	}

	if filter.SearchText != "" {
		where = append(where, fmt.Sprintf("(instr(lower(%sdisplay_name), lower(?)) > 0 OR instr(lower(%slogical_id), lower(?)) > 0)", colPrefix, colPrefix))
		args = append(args, filter.SearchText, filter.SearchText)
	}

	ids := filter.SubscriptionIDs
	if filter.SubscriptionID != "" {
		ids = append([]string{filter.SubscriptionID}, ids...)
	}
	if len(ids) > 0 {
		// A shared node may have several selected sources. A semi-join keeps
		// counts and page boundaries on logical nodes, not matching sources.
		marks := make([]string, len(ids))
		for i, id := range ids {
			marks[i] = "?"
			args = append(args, id)
		}
		source := `SELECT ns.node_logical_id FROM node_sources ns JOIN subscriptions s ON s.id = ns.subscription_id WHERE ns.subscription_id IN (` + strings.Join(marks, ",") + `)`
		if filter.Scope == domain.NodeScopeEnabledSubscriptions {
			source += ` AND ` + currentEnabledSourcePredicate
		}
		where = append(where, colPrefix+"logical_id IN ("+source+")")
	}

	nowStr := nodeFilterTime(filter).Format(time.RFC3339Nano)
	if filter.LatencyMaxMS != nil {
		// Only a healthy baseline can have a displayable latency. Apply the
		// bound after ranking so an earlier fast success cannot resurface.
		where = append(where, currentBaselineLatencySQL(colPrefix)+" <= ?")
		args = append(args, nowStr, *filter.LatencyMaxMS)
	}
	if len(filter.HealthStatuses) > 0 {
		healthSubquery := currentBaselineHealthSQL(colPrefix)

		placeholders := make([]string, len(filter.HealthStatuses))
		for i := range filter.HealthStatuses {
			placeholders[i] = "?"
		}
		where = append(where, fmt.Sprintf("%s IN (%s)", healthSubquery, strings.Join(placeholders, ",")))
		args = append(args, nowStr)
		for _, hs := range filter.HealthStatuses {
			args = append(args, strings.ToLower(strings.TrimSpace(hs)))
		}
	}

	if len(filter.NetworkClasses) > 0 {
		args = append(args, nowStr)
		marks := make([]string, len(filter.NetworkClasses))
		for i, class := range filter.NetworkClasses {
			marks[i] = "?"
			args = append(args, string(class))
		}
		where = append(where, "COALESCE("+currentProbeAttributeSQL(colPrefix, domain.ProbeKindIPRisk)+", 'unknown') IN ("+strings.Join(marks, ",")+")")
	}
	if len(filter.Countries) > 0 {
		args = append(args, nowStr)
		marks := make([]string, len(filter.Countries))
		for i, country := range filter.Countries {
			marks[i] = "?"
			args = append(args, country)
		}
		where = append(where, currentProbeAttributeSQL(colPrefix, domain.ProbeKindGeo)+" IN ("+strings.Join(marks, ",")+")")
	}
	if len(filter.IPRiskBands) > 0 || filter.IPRiskScoreMax != nil {
		scoreSQL := currentIPRiskScoreSQL(colPrefix)
		args = append(args, nowStr)
		clauses := make([]string, 0, 2)
		if len(filter.IPRiskBands) > 0 {
			placeholders := make([]string, len(filter.IPRiskBands))
			for i, band := range filter.IPRiskBands {
				placeholders[i] = "?"
				args = append(args, band)
			}
			clauses = append(clauses, "CASE WHEN score IS NULL THEN 'unknown' WHEN score < 25 THEN 'low' WHEN score < 65 THEN 'medium' ELSE 'high' END IN ("+strings.Join(placeholders, ",")+")")
		}
		if filter.IPRiskScoreMax != nil {
			clauses = append(clauses, "score <= ?")
			args = append(args, *filter.IPRiskScoreMax)
		}
		// The observation is read once even when both score and band are used.
		where = append(where, "EXISTS (WITH risk_score AS MATERIALIZED (SELECT "+scoreSQL+" AS score) SELECT 1 FROM risk_score WHERE "+strings.Join(clauses, " AND ")+")")
	}

	// The minimum already requires a measured speed. Its intersection with
	// unmeasured is empty, even for a minimum of zero.
	switch {
	case filter.SpeedStatus == domain.SpeedStatusUnmeasured && filter.SpeedMinKiBS != nil:
		where = append(where, "0")
	case filter.SpeedMinKiBS != nil:
		where = append(where, currentSpeedSQL(colPrefix)+" >= ?")
		args = append(args, nowStr, *filter.SpeedMinKiBS)
	case filter.SpeedStatus == domain.SpeedStatusMeasured:
		where = append(where, currentSpeedSQL(colPrefix)+" IS NOT NULL")
		args = append(args, nowStr)
	case filter.SpeedStatus == domain.SpeedStatusUnmeasured:
		where = append(where, currentSpeedSQL(colPrefix)+" IS NULL")
		args = append(args, nowStr)
	}

	return where, args
}

const baselineHealthExpr = `csp_baseline_health(verdict, connection_revision, (
	SELECT COALESCE(h.connection_revision, n.connection_revision)
	FROM nodes n LEFT JOIN node_connection_heads h ON h.logical_id = n.logical_id
	WHERE n.logical_id = latest_baseline.node_logical_id
), observed_at, ?, evidence_data)`

func currentBaselineHealthSQL(colPrefix string) string {
	return `COALESCE((` + latestBaselineCTE(colPrefix) + `
		SELECT ` + baselineHealthExpr + ` FROM latest_baseline), 'unknown')`
}

func currentBaselineLatencySQL(colPrefix string) string {
	return `(` + latestBaselineCTE(colPrefix) + `
		SELECT CASE WHEN ` + baselineHealthExpr + ` = 'healthy' AND latency_ms > 0
		THEN latency_ms END FROM latest_baseline)`
}

// Use the same ordered baseline observation for health labels and latency
// selection. Invalid latest evidence cannot expose an older successful sample.
func latestBaselineCTE(colPrefix string) string {
	return `WITH latest_baseline AS MATERIALIZED (
		SELECT node_logical_id, verdict, connection_revision, observed_at, evidence_data, latency_ms
		FROM probe_observations po
		WHERE po.node_logical_id = ` + colPrefix + `logical_id AND po.kind = 'baseline'
		ORDER BY ` + probeObservationOrderSQL("po") + ` LIMIT 1
	)`
}

// currentSpeedSQL chooses the latest observation before validating it, so an
// unsuccessful measurement cannot fall back to an earlier success.
func currentSpeedSQL(colPrefix string) string {
	return `(
		WITH latest_speed AS MATERIALIZED (
			SELECT node_logical_id, verdict, connection_revision, observed_at, evidence_data
			FROM probe_observations po
			WHERE po.node_logical_id = ` + colPrefix + `logical_id AND po.kind = 'speed'
			ORDER BY observed_at DESC, id DESC LIMIT 1
		)
		SELECT CASE WHEN verdict = 'available'
			AND connection_revision > 0
			AND connection_revision = (
				SELECT COALESCE(h.connection_revision, n.connection_revision)
				FROM nodes n LEFT JOIN node_connection_heads h ON h.logical_id = n.logical_id
				WHERE n.logical_id = latest_speed.node_logical_id
			)
			THEN csp_speed_kib_s(CAST(evidence_data AS BLOB), CAST(observed_at AS TEXT), ?) END
		FROM latest_speed
	)`
}

// Rank before interpreting evidence. Use the same ordering as hydration and
// the effective connection head, including when filtering a risk-policy CTE.
func currentProbeAttributeSQL(colPrefix string, kind domain.ProbeKind) string {
	return `(
		WITH latest_attribute AS MATERIALIZED (
			SELECT node_logical_id, kind, verdict, connection_revision, observed_at, evidence_data
			FROM probe_observations po
			WHERE po.node_logical_id = ` + colPrefix + `logical_id AND po.kind = '` + string(kind) + `'
			ORDER BY ` + probeObservationOrderSQL("po") + ` LIMIT 1
		)
		SELECT csp_probe_attribute(a.kind, a.verdict, a.connection_revision,
			COALESCE(attr_head.connection_revision, attr_node.connection_revision), a.observed_at, ?, CAST(a.evidence_data AS TEXT))
		FROM latest_attribute a JOIN nodes attr_node ON attr_node.logical_id = a.node_logical_id
		LEFT JOIN node_connection_heads attr_head ON attr_head.logical_id = a.node_logical_id
	)`
}

// Keep the latest-attempt gate separate from the shared score decoder.
// csp_risk_score applies the same typed evidence and token rules as the view.
func currentIPRiskScoreSQL(colPrefix string) string {
	return `(
		WITH latest_risk AS MATERIALIZED (
			SELECT node_logical_id, verdict, connection_revision, observed_at, evidence_data
			FROM probe_observations po
			WHERE po.node_logical_id = ` + colPrefix + `logical_id AND po.kind = 'ip_risk'
			ORDER BY csp_probe_order_time(po.observed_at) DESC, po.id DESC LIMIT 1
		)
		SELECT CASE WHEN verdict = 'available'
			AND connection_revision > 0
			AND connection_revision = (
				SELECT COALESCE(h.connection_revision, n.connection_revision)
				FROM nodes n LEFT JOIN node_connection_heads h ON h.logical_id = n.logical_id
				WHERE n.logical_id = latest_risk.node_logical_id
			)
			AND julianday(observed_at) IS NOT NULL
			AND csp_probe_order_time(observed_at) > '0001-01-01T00:00:00.000000000Z'
			AND csp_probe_order_time(observed_at) <= csp_probe_order_time(?)
			THEN csp_risk_score(CAST(evidence_data AS TEXT)) END
		FROM latest_risk
	)`
}
