package policy_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"clash-sub-parser/internal/application/policy"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

type auditRecordFailure struct {
	domain.AuditRepository
	action string
	result domain.AuditResult
	err    error
}

func (r auditRecordFailure) Record(ctx context.Context, event *domain.AuditEvent) error {
	if event.Action == r.action && event.Result == r.result {
		return r.err
	}
	return r.AuditRepository.Record(ctx, event)
}

func newRulebookAuditService(t *testing.T, db *sql.DB, audit domain.AuditRepository) *policy.Service {
	t.Helper()
	return policy.NewService(
		sqlite.NewPolicyRepository(db),
		sqlite.NewRevisionRepository(db),
		sqlite.NewNodeRepository(db),
		audit,
		sqlite.NewNodeFilterRepository(db),
	)
}

func singleRulebookAuditPool(t *testing.T, db *sql.DB) {
	t.Helper()
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
}

func createRulebookAuditRevision(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	rev := &domain.ConfigurationRevision{ID: id, ContentDigest: "audit-fixture-" + id, State: domain.RevisionStateActive, CreatedAt: domain.NowUTC()}
	if err := sqlite.NewRevisionRepository(db).CreateActive(context.Background(), rev); err != nil {
		t.Fatalf("create active audit-test revision: %v", err)
	}
}

func createRulebookAuditRule(t *testing.T, svc *policy.Service, revisionID, requestID string) string {
	t.Helper()
	rule, err := svc.CreatePolicyRule(context.Background(), policy.CreatePolicyRuleCommand{
		RevisionID:    revisionID,
		Expression:    "DOMAIN-SUFFIX,audit-fixture.invalid",
		BuiltinTarget: "DIRECT",
		RequestID:     requestID,
		ActorKind:     domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("create audit-test rule: %v", err)
	}
	return rule.ID
}

func rulebookAuditEvents(t *testing.T, repo domain.AuditRepository, requestID string) []domain.AuditEvent {
	t.Helper()
	events, _, err := repo.List(context.Background(), domain.AuditFilter{Pagination: domain.Pagination{Page: 1, PageSize: 100}})
	if err != nil {
		t.Fatalf("list audit events: %v", err)
	}
	var matching []domain.AuditEvent
	for _, event := range events {
		if event.RequestID == requestID {
			matching = append(matching, event)
		}
	}
	return matching
}

func requireSingleRulebookAudit(t *testing.T, repo domain.AuditRepository, requestID, action string, result domain.AuditResult) {
	t.Helper()
	events := rulebookAuditEvents(t, repo, requestID)
	if len(events) != 1 || events[0].Action != action || events[0].Result != result {
		t.Fatalf("audit events for %q = %+v; want exactly one %s/%s", requestID, events, action, result)
	}
}

func TestRulebookDeleteFailureAuditsSurviveMutationRollback(t *testing.T) {
	db := setupTestDB(t)
	singleRulebookAuditPool(t, db)
	service, auditRepo := setupTestService(t, db)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	createRulebookAuditRevision(t, db, "audit-delete-revision")
	if _, err := db.ExecContext(ctx, `INSERT INTO admission_rules (id, revision_id, name, expression, action, position) VALUES ('audit-retired-admission', 'audit-delete-revision', 'legacy', 'country == US', 'allow', 0)`); err != nil {
		t.Fatalf("insert retired admission fixture: %v", err)
	}

	err := service.DeleteAdmissionRule(ctx, policy.DeleteRuleCommand{ID: "audit-retired-admission", RequestID: "audit-retired-delete", ActorKind: domain.ActorKindAdmin})
	if de, ok := domain.AsDomainError(err); !ok || de.Code != "admission_rules_retired" {
		t.Fatalf("retired admission delete error = %v, want admission_rules_retired", err)
	}
	var admissionRows int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM admission_rules WHERE id = 'audit-retired-admission'`).Scan(&admissionRows); err != nil || admissionRows != 1 {
		t.Fatalf("retired admission row count=%d, err=%v; want unchanged row", admissionRows, err)
	}
	requireSingleRulebookAudit(t, auditRepo, "audit-retired-delete", "admission_rule.delete", domain.AuditResultFailure)

	ruleID := createRulebookAuditRule(t, service, "audit-delete-revision", "audit-create-success")
	if err := service.DeletePolicyRule(ctx, policy.DeleteRuleCommand{ID: ruleID, RequestID: "audit-policy-delete-success", ActorKind: domain.ActorKindAdmin}); err != nil {
		t.Fatalf("successful policy delete: %v", err)
	}
	requireSingleRulebookAudit(t, auditRepo, "audit-policy-delete-success", "policy_rule.delete", domain.AuditResultSuccess)

	missingErr := service.DeletePolicyRule(ctx, policy.DeleteRuleCommand{ID: "missing-rulebook-policy", RequestID: "audit-policy-delete-missing", ActorKind: domain.ActorKindAdmin})
	if de, ok := domain.AsDomainError(missingErr); !ok || de.Code != "rule_not_found" {
		t.Fatalf("missing policy delete error = %v, want rule_not_found", missingErr)
	}
	requireSingleRulebookAudit(t, auditRepo, "audit-policy-delete-missing", "policy_rule.delete", domain.AuditResultFailure)

	invalidErr := service.DeleteRule(ctx, policy.DeleteRuleCommand{ID: "invalid-kind-rulebook-policy", Kind: "unsupported", RequestID: "audit-policy-delete-invalid", ActorKind: domain.ActorKindAdmin})
	if de, ok := domain.AsDomainError(invalidErr); !ok || de.Code != "invalid_rule_kind" {
		t.Fatalf("invalid policy delete error = %v, want invalid_rule_kind", invalidErr)
	}
	requireSingleRulebookAudit(t, auditRepo, "audit-policy-delete-invalid", "policy_rule.delete", domain.AuditResultFailure)

	mutationRuleID := createRulebookAuditRule(t, service, "audit-delete-revision", "audit-create-triggered")
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER audit_rule_delete_abort BEFORE DELETE ON policy_rules BEGIN SELECT RAISE(ABORT, 'fixture policy delete failure'); END`); err != nil {
		t.Fatalf("create mutation failure trigger: %v", err)
	}
	mutationErr := service.DeletePolicyRule(ctx, policy.DeleteRuleCommand{ID: mutationRuleID, RequestID: "audit-policy-delete-triggered", ActorKind: domain.ActorKindAdmin})
	if mutationErr == nil {
		t.Fatal("triggered policy delete unexpectedly succeeded")
	}
	var surviving int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM policy_rules WHERE id = ?`, mutationRuleID).Scan(&surviving); err != nil || surviving != 1 {
		t.Fatalf("triggered mutation row count=%d, err=%v; want preserved row", surviving, err)
	}
	requireSingleRulebookAudit(t, auditRepo, "audit-policy-delete-triggered", "policy_rule.delete", domain.AuditResultFailure)
}

func TestRulebookAuditWriteFailureIsObservableAndRollsBackSuccess(t *testing.T) {
	db := setupTestDB(t)
	singleRulebookAuditPool(t, db)
	auditRepo := sqlite.NewAuditRepository(db)
	service := newRulebookAuditService(t, db, auditRepo)
	ctx := context.Background()
	createRulebookAuditRevision(t, db, "audit-write-failure-revision")
	ruleID := createRulebookAuditRule(t, service, "audit-write-failure-revision", "audit-create-before-failure")
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER audit_success_insert_abort BEFORE INSERT ON audit_events WHEN NEW.request_id = 'audit-success-write-failure' AND NEW.action = 'policy_rule.delete' BEGIN SELECT RAISE(ABORT, 'fixture audit insert failure'); END`); err != nil {
		t.Fatalf("create audit failure trigger: %v", err)
	}
	err := service.DeletePolicyRule(ctx, policy.DeleteRuleCommand{ID: ruleID, RequestID: "audit-success-write-failure", ActorKind: domain.ActorKindAdmin})
	if err == nil {
		t.Fatal("audit storage failure was swallowed")
	}
	var remaining int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM policy_rules WHERE id = ?`, ruleID).Scan(&remaining); err != nil || remaining != 1 {
		t.Fatalf("audit failure did not roll back deletion: rows=%d err=%v", remaining, err)
	}
	if events := rulebookAuditEvents(t, auditRepo, "audit-success-write-failure"); len(events) != 0 {
		t.Fatalf("failed success audit unexpectedly persisted: %+v", events)
	}
}

func TestRulebookFailureAuditErrorJoinsOriginalDomainFailure(t *testing.T) {
	db := setupTestDB(t)
	singleRulebookAuditPool(t, db)
	baseAudit := sqlite.NewAuditRepository(db)
	auditErr := errors.New("rulebook failure audit unavailable")
	audit := auditRecordFailure{AuditRepository: baseAudit, action: "admission_rule.delete", result: domain.AuditResultFailure, err: auditErr}
	service := newRulebookAuditService(t, db, audit)
	createRulebookAuditRevision(t, db, "audit-join-revision")

	err := service.DeleteAdmissionRule(context.Background(), policy.DeleteRuleCommand{ID: "historical-admission", RequestID: "audit-join-failure", ActorKind: domain.ActorKindAdmin})
	if !errors.Is(err, auditErr) {
		t.Fatalf("returned error does not expose audit storage failure: %v", err)
	}
	if de, ok := domain.AsDomainError(err); !ok || de.Code != "admission_rules_retired" {
		t.Fatalf("joined error does not preserve original business domain failure first: %v", err)
	}
	if events := rulebookAuditEvents(t, baseAudit, "audit-join-failure"); len(events) != 0 {
		t.Fatalf("failing audit wrapper persisted an event: %+v", events)
	}
}

func TestRulebookStaleDeleteDoesNotWriteFailureAudit(t *testing.T) {
	db := setupTestDB(t)
	singleRulebookAuditPool(t, db)
	service, auditRepo := setupTestService(t, db)
	createRulebookAuditRevision(t, db, "audit-stale-revision")
	ruleID := createRulebookAuditRule(t, service, "audit-stale-revision", "audit-stale-seed")
	workspace, err := service.ListRules(context.Background(), policy.ListRulesQuery{Kind: "policy", Workspace: true})
	if err != nil || workspace.WorkspaceVersion == "" {
		t.Fatalf("read rulebook workspace: %v, %+v", err, workspace)
	}
	if _, err := service.CreatePolicyRule(policy.WithRulebookVersion(context.Background(), workspace.WorkspaceVersion), policy.CreatePolicyRuleCommand{
		RevisionID: "audit-stale-revision", Expression: "DOMAIN-SUFFIX,competing-write.invalid", BuiltinTarget: "DIRECT", RequestID: "audit-stale-competing-write", ActorKind: domain.ActorKindAdmin,
	}); err != nil {
		t.Fatalf("competing guarded create: %v", err)
	}
	err = service.DeletePolicyRule(policy.WithRulebookVersion(context.Background(), workspace.WorkspaceVersion), policy.DeleteRuleCommand{
		ID: ruleID, RequestID: "audit-stale-delete", ActorKind: domain.ActorKindAdmin,
	})
	if de, ok := domain.AsDomainError(err); !ok || de.Code != "rulebook_version_conflict" {
		t.Fatalf("stale delete error = %v, want rulebook_version_conflict", err)
	}
	if events := rulebookAuditEvents(t, auditRepo, "audit-stale-delete"); len(events) != 0 {
		t.Fatalf("CAS conflict generated an audit event: %+v", events)
	}
	var remaining int
	if err := db.QueryRow(`SELECT count(*) FROM policy_rules WHERE id = ?`, ruleID).Scan(&remaining); err != nil || remaining != 1 {
		t.Fatalf("CAS conflict changed rule row: rows=%d err=%v", remaining, err)
	}
}

func TestRulebookMutationAuditFailureCanBeMatchedBySentinel(t *testing.T) {
	db := setupTestDB(t)
	singleRulebookAuditPool(t, db)
	base := sqlite.NewAuditRepository(db)
	wantAuditErr := errors.New("policy delete audit failure")
	service := newRulebookAuditService(t, db, auditRecordFailure{AuditRepository: base, action: "policy_rule.delete", result: domain.AuditResultFailure, err: wantAuditErr})
	createRulebookAuditRevision(t, db, "audit-policy-join-revision")

	missingErr := service.DeletePolicyRule(context.Background(), policy.DeleteRuleCommand{ID: "missing-rule-for-join", RequestID: "audit-policy-join", ActorKind: domain.ActorKindAdmin})
	if !errors.Is(missingErr, wantAuditErr) {
		t.Fatalf("missing-rule error does not expose audit failure: %v", missingErr)
	}
	if de, ok := domain.AsDomainError(missingErr); !ok || de.Code != "rule_not_found" {
		t.Fatalf("audit join replaced original rule_not_found domain error: %v", missingErr)
	}
}
