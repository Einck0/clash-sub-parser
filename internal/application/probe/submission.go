package probe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	"clash-sub-parser/internal/domain"
)

// A submission is resolved once, before it is accepted. The producer consumes
// these node values, not a second inventory query after the HTTP response.
// Restart recovery expires interrupted runs at their deadline/lease; it must
// not recreate a different plan from refreshed inventory.
type submissionPlan struct {
	nodes   []domain.Node
	kinds   []domain.ProbeKind
	planned bool
}
type submissionPlanKey struct{}

func normalizeSubmission(cmd CreateRunCommand) (CreateRunCommand, string, error) {
	if cmd.ManualSpeed && (len(cmd.NodeLogicalIDs) != 1 || strings.TrimSpace(cmd.NodeLogicalIDs[0]) == "" || cmd.NodeLogicalIDs[0] != strings.TrimSpace(cmd.NodeLogicalIDs[0]) || len(cmd.Kinds) != 1 || cmd.Kinds[0] != domain.ProbeKindSpeed) {
		return cmd, "", domain.NewValidationError("invalid_speed_target", "speed testing requires exactly one explicit node and kinds [speed]")
	}
	seen := make(map[string]bool)
	ids := make([]string, 0, len(cmd.NodeLogicalIDs))
	for _, id := range cmd.NodeLogicalIDs {
		if id == "" || id != strings.TrimSpace(id) {
			return cmd, "", domain.NewValidationError("invalid_probe_target", "node IDs must be non-empty and unpadded")
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	cmd.NodeLogicalIDs = ids
	switch cmd.Target {
	case "": // Compatibility: omitted target retains the legacy fleet contract.
		if len(ids) == 0 {
			cmd.Target = "all"
		} else {
			cmd.Target = "selected"
		}
	case "all":
		if len(ids) != 0 {
			return cmd, "", domain.NewValidationError("invalid_probe_target", "all must not include node IDs")
		}
	case "selected":
		if len(ids) == 0 {
			return cmd, "", domain.NewValidationError("empty_probe_selection", "select at least one node")
		}
	default:
		return cmd, "", domain.NewValidationError("invalid_probe_target", "target must be selected or all")
	}
	seenKinds := make(map[domain.ProbeKind]bool)
	kinds := make([]domain.ProbeKind, 0, len(cmd.Kinds))
	for _, kind := range cmd.Kinds {
		if !kind.IsValid() {
			return cmd, "", domain.NewValidationError("invalid_probe_kind", "unknown probe kind")
		}
		if !seenKinds[kind] {
			kinds = append(kinds, kind)
			seenKinds[kind] = true
		}
	}
	if len(kinds) == 0 {
		kinds = []domain.ProbeKind{domain.ProbeKindBaseline}
	}
	cmd.Kinds = kinds
	// Order/duplicates do not change the requested work. An omitted deadline is
	// stable on retry; hashing its freshly generated default would break retries.
	canonicalIDs := append([]string{}, ids...)
	canonicalKinds := append([]domain.ProbeKind{}, kinds...)
	sort.Strings(canonicalIDs)
	sort.Slice(canonicalKinds, func(i, j int) bool { return canonicalKinds[i] < canonicalKinds[j] })
	deadline := ""
	if !cmd.Deadline.IsZero() {
		deadline = cmd.Deadline.UTC().Format(time.RFC3339Nano)
	}
	payload, err := json.Marshal(struct {
		Target      string
		IDs         []string
		Kinds       []domain.ProbeKind
		Revision    string
		Deadline    string
		ManualSpeed bool
	}{cmd.Target, canonicalIDs, canonicalKinds, strings.TrimSpace(cmd.ConfigRevision), deadline, cmd.ManualSpeed})
	if err != nil {
		return cmd, "", err
	}
	digest := sha256.Sum256(payload)
	return cmd, hex.EncodeToString(digest[:]), nil
}

// Legacy headers remain readable, but lack enough information to prove that a
// retry asks for the original work. Never turn an unknown request into a replay
// using today's inventory or silently call a different payload equivalent.
func reuseSubmission(existing *domain.ProbeRun, fingerprint string, now time.Time) (*domain.ProbeRun, error) {
	if existing.IsTerminal() && now.Sub(existing.CreatedAt) >= IdempotencyTTL {
		return nil, domain.NewConflictError("idempotency_key_expired",
			fmt.Sprintf("idempotency key %s expired after 24 hours", existing.IdempotencyKey))
	}
	if existing.RequestFingerprint == "" {
		return nil, domain.NewConflictError("idempotency_payload_unavailable", "this legacy request cannot be compared; use a new idempotency key")
	}
	if existing.RequestFingerprint != fingerprint {
		return nil, domain.NewConflictError("idempotency_payload_conflict", "this idempotency key belongs to a different probe request")
	}
	return existing, nil
}

func (s *Service) prepareSubmission(ctx context.Context, cmd CreateRunCommand) (*submissionPlan, error) {
	nodes := s.resolveNodesRepo()
	if nodes == nil {
		if cmd.ManualSpeed {
			return nil, domain.NewValidationError("speed_unavailable", "speed testing requires a node repository")
		}
		return nil, nil // run-only integrations supply their own workload
	}
	scope := domain.NodeScopeEnabledSubscriptions
	maxTasks := domain.MaxProbePlanItems
	s.mu.RLock()
	if runner, ok := s.runner.(*DefaultRunner); ok && runner != nil {
		if runner.scope != "" {
			scope = runner.scope
		}
		if runner.budget.MaxTasks < maxTasks {
			maxTasks = runner.budget.MaxTasks
		}
	}
	s.mu.RUnlock()
	targets, err := nodes.ListAll(ctx, domain.NodeFilter{Scope: scope, ActiveOnly: true, LogicalIDs: cmd.NodeLogicalIDs, ExcludeNotices: true})
	if err != nil {
		return nil, err
	}
	if cmd.Target == "selected" && len(targets) != len(cmd.NodeLogicalIDs) {
		code := "invalid_probe_target"
		message := "some selected nodes are missing, inactive, or outside the current inventory; refresh the list"
		if cmd.ManualSpeed {
			code = "invalid_speed_target"
			message = "speed testing requires one active eligible node"
		}
		return nil, domain.NewValidationError(code, message)
	}
	if cmd.ManualSpeed && (len(targets) != 1 || targets[0].LogicalID != cmd.NodeLogicalIDs[0]) {
		return nil, domain.NewValidationError("invalid_speed_target", "speed testing requires one active eligible node")
	}
	if len(targets) == 0 {
		return nil, domain.NewValidationError("no_probe_targets", "there are no eligible nodes to probe")
	}
	executionKinds := domain.ProbeExecutionKinds(cmd.Kinds)
	if len(targets) > maxTasks/len(executionKinds) {
		return nil, domain.NewValidationError("probe_plan_too_large", "too many probe items; select fewer nodes or probe kinds")
	}
	// Node contains transport maps/slices. Own those too: a repository or a
	// refresh must not mutate the accepted connection through a shared backing
	// value while the producer is waiting to start.
	snapshot := slices.Clone(targets)
	for i := range snapshot {
		credentials := &snapshot[i].Credentials
		credentials.LocalAddress = slices.Clone(credentials.LocalAddress)
		credentials.Reserved = slices.Clone(credentials.Reserved)
		credentials.DNS = slices.Clone(credentials.DNS)
		credentials.ALPN = slices.Clone(credentials.ALPN)
		credentials.Transport = maps.Clone(credentials.Transport)
	}
	return &submissionPlan{nodes: snapshot, kinds: executionKinds}, nil
}
