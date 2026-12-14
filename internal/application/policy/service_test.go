package policy_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/application/policy"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/resolver"
	"clash-sub-parser/migrations"
)

func setupTestDB(t *testing.T) *sql.DB {
	t.Helper()
	cfg := sqlite.Config{
		Path:        fmt.Sprintf("file:test_policy_%d?mode=memory&cache=shared", time.Now().UnixNano()),
		BusyTimeout: 5 * time.Second,
		ForeignKeys: true,
		WALMode:     false,
	}

	db, err := sqlite.Open(cfg)
	if err != nil {
		t.Fatalf("failed to open test sqlite db: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})

	runner := sqlite.NewMigrationRunner(db, migrations.FS)
	if err := runner.Run(context.Background()); err != nil {
		t.Fatalf("failed to apply migrations on test db: %v", err)
	}

	return db
}

func setupTestService(t *testing.T, db *sql.DB) (*policy.Service, domain.AuditRepository) {
	t.Helper()
	policyRepo := sqlite.NewPolicyRepository(db)
	revRepo := sqlite.NewRevisionRepository(db)
	nodeRepo := sqlite.NewNodeRepository(db)
	auditRepo := sqlite.NewAuditRepository(db)
	filterRepo := sqlite.NewNodeFilterRepository(db)

	svc := policy.NewService(policyRepo, revRepo, nodeRepo, auditRepo, filterRepo)
	return svc, auditRepo
}

func insertTestNode(t *testing.T, db *sql.DB, logicalID string) {
	t.Helper()
	const query = `
	INSERT INTO nodes (logical_id, protocol, display_name, server, port, config_json, active, created_at, updated_at)
	VALUES (?, 'ss', 'Test Node', '198.51.100.1', 8388, '{}', 1, '2026-09-15T00:00:00Z', '2026-09-15T00:00:00Z');`
	if _, err := db.Exec(query, logicalID); err != nil {
		t.Fatalf("failed to insert test node %s: %v", logicalID, err)
	}
}

// 1. Cycle Detection: A -> B -> A must be strictly detected and rejected.
func TestPolicyValidation_DirectCycle(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	// Create Group A
	grpA, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "Group A",
		GroupType: domain.GroupTypeSelect,
		RequestID: "req-1",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("unexpected error creating Group A: %v", err)
	}

	// Create Group B
	grpB, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "Group B",
		GroupType: domain.GroupTypeSelect,
		RequestID: "req-2",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("unexpected error creating Group B: %v", err)
	}

	// Add Edge A -> B
	err = svc.SetGroupEdges(ctx, policy.SetGroupEdgesCommand{
		ParentGroupID: grpA.ID,
		Edges: []policy.EdgeInput{
			{ChildGroupID: &grpB.ID, Position: 0},
		},
		RequestID: "req-3",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("unexpected error adding edge A -> B: %v", err)
	}

	// Attempt to add Edge B -> A (causing A -> B -> A cycle)
	err = svc.SetGroupEdges(ctx, policy.SetGroupEdgesCommand{
		ParentGroupID: grpB.ID,
		Edges: []policy.EdgeInput{
			{ChildGroupID: &grpA.ID, Position: 0},
		},
		RequestID: "req-4",
		ActorKind: domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatalf("expected cycle_detected error for A -> B -> A, got nil")
	}

	domErr, ok := domain.AsDomainError(err)
	if !ok {
		t.Fatalf("expected DomainError, got %T: %v", err, err)
	}
	if domErr.Code != "cycle_detected" {
		t.Errorf("expected error code 'cycle_detected', got %s", domErr.Code)
	}
	if !strings.Contains(domErr.Message, grpA.ID) || !strings.Contains(domErr.Message, grpB.ID) {
		t.Errorf("expected error message to reference cyclic group IDs, got: %s", domErr.Message)
	}

	// Verify that illegal edge was NOT saved
	edgesB, err := svc.GetGroupEdges(ctx, grpB.ID)
	if err != nil {
		t.Fatalf("unexpected error fetching edges: %v", err)
	}
	if len(edgesB) != 0 {
		t.Errorf("expected 0 edges for Group B, got %d", len(edgesB))
	}
}

// 2. Transitive Cycle Detection: A -> B -> C -> A must be detected.
func TestPolicyValidation_TransitiveCycle(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	grpA, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "Group A",
		GroupType: domain.GroupTypeSelect,
		RequestID: "req-1",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	grpB, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "Group B",
		GroupType: domain.GroupTypeURLTest,
		RequestID: "req-2",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	grpC, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "Group C",
		GroupType: domain.GroupTypeFallback,
		RequestID: "req-3",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// A -> B
	if err := svc.SetGroupEdges(ctx, policy.SetGroupEdgesCommand{
		ParentGroupID: grpA.ID,
		Edges:         []policy.EdgeInput{{ChildGroupID: &grpB.ID, Position: 0}},
		RequestID:     "req-4",
		ActorKind:     domain.ActorKindAdmin,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// B -> C
	if err := svc.SetGroupEdges(ctx, policy.SetGroupEdgesCommand{
		ParentGroupID: grpB.ID,
		Edges:         []policy.EdgeInput{{ChildGroupID: &grpC.ID, Position: 0}},
		RequestID:     "req-5",
		ActorKind:     domain.ActorKindAdmin,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// C -> A (closes cycle A -> B -> C -> A)
	err = svc.SetGroupEdges(ctx, policy.SetGroupEdgesCommand{
		ParentGroupID: grpC.ID,
		Edges:         []policy.EdgeInput{{ChildGroupID: &grpA.ID, Position: 0}},
		RequestID:     "req-6",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatalf("expected cycle_detected error, got nil")
	}

	domErr, ok := domain.AsDomainError(err)
	if !ok || domErr.Code != "cycle_detected" {
		t.Fatalf("expected cycle_detected error, got %v", err)
	}

	// Ensure edges of C are empty
	edgesC, err := svc.GetGroupEdges(ctx, grpC.ID)
	if err != nil {
		t.Fatalf("unexpected error fetching edges: %v", err)
	}
	if len(edgesC) != 0 {
		t.Errorf("expected 0 edges for Group C, got %d", len(edgesC))
	}
}

// 3. Self-Loop Detection: A -> A must be strictly detected and rejected.
func TestPolicyValidation_SelfLoop(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	grpA, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "Group A",
		GroupType: domain.GroupTypeSelect,
		RequestID: "req-1",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	err = svc.SetGroupEdges(ctx, policy.SetGroupEdgesCommand{
		ParentGroupID: grpA.ID,
		Edges: []policy.EdgeInput{
			{ChildGroupID: &grpA.ID, Position: 0},
		},
		RequestID: "req-2",
		ActorKind: domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatalf("expected self_loop_forbidden error, got nil")
	}

	domErr, ok := domain.AsDomainError(err)
	if !ok || domErr.Code != "self_loop_forbidden" {
		t.Fatalf("expected self_loop_forbidden error, got %v", err)
	}
}

// 4. Missing Target Group: reference to non-existent group must be rejected.
func TestPolicyValidation_MissingTargetGroup(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	grpA, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "Group A",
		GroupType: domain.GroupTypeSelect,
		RequestID: "req-1",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	nonExistentID := domain.MustNewUUIDv7()
	err = svc.SetGroupEdges(ctx, policy.SetGroupEdgesCommand{
		ParentGroupID: grpA.ID,
		Edges: []policy.EdgeInput{
			{ChildGroupID: &nonExistentID, Position: 0},
		},
		RequestID: "req-2",
		ActorKind: domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatalf("expected missing_target_group error, got nil")
	}

	domErr, ok := domain.AsDomainError(err)
	if !ok || (domErr.Code != "missing_target_group" && domErr.Code != "target_group_not_found") {
		t.Fatalf("expected target_group_not_found/missing_target_group error, got %v", err)
	}
}

// MATCH ordering is user-controlled; only explicit validation warns about risks.
func TestPolicyValidation_MATCHRuleOrdering(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	grp, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "Proxy",
		GroupType: domain.GroupTypeSelect,
		RequestID: "req-1",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("unexpected error creating group: %v", err)
	}

	revID := domain.MustNewUUIDv7()

	// Valid rule at position 0: non-MATCH
	_, err = svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		RevisionID:    revID,
		TargetGroupID: grp.ID,
		Expression:    "DOMAIN-SUFFIX,google.com",
		Position:      0,
		RequestID:     "req-2",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("unexpected error creating rule: %v", err)
	}

	// MATCH rule at position 1 (terminal so far)
	_, err = svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		RevisionID:    revID,
		TargetGroupID: grp.ID,
		Expression:    "MATCH",
		Position:      1,
		RequestID:     "req-3",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("unexpected error adding terminal MATCH rule: %v", err)
	}

	// Saving a later rule must not implicitly relocate or reject MATCH.
	_, err = svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		RevisionID:    revID,
		TargetGroupID: grp.ID,
		Expression:    "IP-CIDR,1.1.1.1/32",
		Position:      2,
		RequestID:     "req-4",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("rule after MATCH must save: %v", err)
	}
}

// Multiple MATCH rules are permitted.
func TestPolicyValidation_MultipleMATCHRules(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	grp, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "Proxy",
		GroupType: domain.GroupTypeSelect,
		RequestID: "req-1",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("unexpected error creating group: %v", err)
	}

	revID := domain.MustNewUUIDv7()

	_, err = svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		RevisionID:    revID,
		TargetGroupID: grp.ID,
		Expression:    "MATCH",
		Position:      0,
		RequestID:     "req-2",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("unexpected error creating MATCH rule: %v", err)
	}

	// Attempt second MATCH rule
	_, err = svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		RevisionID:    revID,
		TargetGroupID: grp.ID,
		Expression:    "MATCH",
		Position:      1,
		RequestID:     "req-3",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("second MATCH must save: %v", err)
	}
}

// 7. PolicyRule Target Group Must Exist.
func TestPolicyValidation_PolicyRuleTargetGroupMustExist(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	revID := domain.MustNewUUIDv7()
	fakeGroupID := domain.MustNewUUIDv7()

	_, err := svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		RevisionID:    revID,
		TargetGroupID: fakeGroupID,
		Expression:    "MATCH",
		Position:      0,
		RequestID:     "req-1",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatalf("expected error for non-existent target group, got nil")
	}

	domErr, ok := domain.AsDomainError(err)
	if !ok || (domErr.Code != "target_group_not_found" && domErr.Code != "missing_target_group") {
		t.Fatalf("expected target_group_not_found error, got %v", err)
	}
}

// 8. Valid Graph Creation, Retrieval, and Revision Generation with Stable Digest.
func TestPolicyService_ValidGraphAndRevision(t *testing.T) {
	db := setupTestDB(t)
	svc, auditRepo := setupTestService(t, db)
	policyRepo := sqlite.NewPolicyRepository(db)
	ctx := context.Background()

	nodeLogicalID := "node_0123456789abcdef"
	insertTestNode(t, db, nodeLogicalID)

	// Create Subgroup Auto
	grpAuto, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "Auto",
		GroupType: domain.GroupTypeURLTest,
		Edges: []policy.EdgeInput{
			{NodeLogicalID: &nodeLogicalID, Position: 0},
		},
		RequestID: "req-create-auto",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("unexpected error creating Auto group: %v", err)
	}

	// Create Proxy group pointing to Auto and direct node
	grpProxy, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "Proxy",
		GroupType: domain.GroupTypeSelect,
		Edges: []policy.EdgeInput{
			{ChildGroupID: &grpAuto.ID, Position: 0},
			{NodeLogicalID: &nodeLogicalID, Position: 1},
		},
		RequestID: "req-create-proxy",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("unexpected error creating Proxy group: %v", err)
	}

	// List groups
	listResult, err := svc.ListGroups(ctx, policy.ListGroupsQuery{Page: 1, PageSize: 50})
	if err != nil {
		t.Fatalf("unexpected error listing groups: %v", err)
	}
	if listResult.Total < 2 {
		t.Errorf("expected at least 2 groups, got %d", listResult.Total)
	}

	// Create a ConfigurationRevision
	rev, err := svc.CreateRevision(ctx, policy.CreateRevisionCommand{
		State:     domain.RevisionStateActive,
		RequestID: "req-create-rev",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("unexpected error creating revision: %v", err)
	}
	if rev.ID == "" || rev.ContentDigest == "" {
		t.Errorf("expected valid revision ID and ContentDigest, got ID=%s Digest=%s", rev.ID, rev.ContentDigest)
	}
	if rev.State != domain.RevisionStateActive {
		t.Errorf("expected active state, got %s", rev.State)
	}

	// Admission rules are retired; CreateAdmissionRule must reject writes with admission_rules_retired
	_, err = svc.CreateAdmissionRule(ctx, policy.CreateAdmissionRuleCommand{
		RevisionID: rev.ID,
		Name:       "allow-hk",
		Expression: "country == 'HK'",
		Action:     domain.RuleActionAllow,
		Position:   0,
		RequestID:  "req-adm-1",
		ActorKind:  domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatalf("expected CreateAdmissionRule to fail with admission_rules_retired, got nil")
	}
	if domErr, ok := domain.AsDomainError(err); !ok || domErr.Code != "admission_rules_retired" {
		t.Fatalf("expected admission_rules_retired, got %v", err)
	}

	// Legacy admission rules already in repository remain read-only readable via ListRules
	legacyAdmRule := domain.AdmissionRule{
		ID:         "legacy-adm-1",
		RevisionID: rev.ID,
		Name:       "allow-hk",
		Expression: "country == 'HK'",
		Action:     domain.RuleActionAllow,
		Position:   0,
	}
	if err := policyRepo.CreateAdmissionRule(ctx, &legacyAdmRule); err != nil {
		t.Fatalf("failed to insert test legacy admission rule: %v", err)
	}

	// Add policy rules
	_, err = svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		RevisionID:    rev.ID,
		TargetGroupID: grpProxy.ID,
		Expression:    "DOMAIN-SUFFIX,google.com",
		Position:      0,
		RequestID:     "req-pol-1",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("unexpected error creating policy rule: %v", err)
	}

	_, err = svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		RevisionID:    rev.ID,
		TargetGroupID: grpProxy.ID,
		Expression:    "MATCH",
		Position:      1,
		RequestID:     "req-pol-2",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("unexpected error creating terminal MATCH rule: %v", err)
	}

	// List rules
	rulesResult, err := svc.ListRules(ctx, policy.ListRulesQuery{RevisionID: rev.ID})
	if err != nil {
		t.Fatalf("unexpected error listing rules: %v", err)
	}
	if len(rulesResult.PolicyRules) != 2 {
		t.Errorf("expected 2 policy rules, got %d", len(rulesResult.PolicyRules))
	}
	if len(rulesResult.AdmissionRules) != 1 {
		t.Errorf("expected 1 admission rule, got %d", len(rulesResult.AdmissionRules))
	}

	// Verify Audit Events
	audits, totalAudits, err := auditRepo.List(ctx, domain.AuditFilter{Pagination: domain.Pagination{Page: 1, PageSize: 50}})
	if err != nil {
		t.Fatalf("unexpected error querying audits: %v", err)
	}
	if totalAudits == 0 || len(audits) == 0 {
		t.Errorf("expected audit events to be recorded, got total=%d", totalAudits)
	}
}

// 9. UpdateGroup and DeleteGroup functionality and edge cases.
func TestPolicyService_UpdateAndDeleteGroup(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	grpA, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "Group A",
		GroupType: domain.GroupTypeSelect,
		RequestID: "req-1",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("failed to create group: %v", err)
	}

	// Update name and group_type
	newName := "Group A Updated"
	newType := domain.GroupTypeURLTest
	updated, err := svc.UpdateGroup(ctx, policy.UpdateGroupCommand{
		ID:        grpA.ID,
		Name:      &newName,
		GroupType: &newType,
		RequestID: "req-2",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("failed to update group: %v", err)
	}
	if updated.Name != newName || updated.GroupType != newType {
		t.Errorf("unexpected updated group: %#v", updated)
	}

	// Delete group
	err = svc.DeleteGroup(ctx, policy.DeleteGroupCommand{
		ID:        grpA.ID,
		RequestID: "req-3",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("failed to delete group: %v", err)
	}

	// Fetch deleted group must fail with not found
	_, err = svc.GetGroup(ctx, grpA.ID)
	if err == nil {
		t.Fatalf("expected error fetching deleted group, got nil")
	}
}

// 10. ValidateGraph API check.
func TestPolicyService_ValidateGraphAPI(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	// Empty graph is valid
	res, err := svc.ValidateGraph(ctx)
	if err != nil {
		t.Fatalf("unexpected error on empty graph: %v", err)
	}
	if !res.Valid {
		t.Errorf("expected empty graph to be valid")
	}

	// Insert valid group
	_, err = svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "DirectGroup",
		GroupType: domain.GroupTypeSelect,
		RequestID: "req-1",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("failed to create group: %v", err)
	}

	res2, err := svc.ValidateGraph(ctx)
	if err != nil || !res2.Valid {
		t.Errorf("expected valid graph, got res=%#v, err=%v", res2, err)
	}
}

func TestPolicyService_GlobalNodeFilter_CRUDAndAudit(t *testing.T) {
	db := setupTestDB(t)
	svc, auditRepo := setupTestService(t, db)
	ctx := context.Background()

	// 1. Initial global filter should default to empty conditions
	initial, err := svc.GetGlobalNodeFilter(ctx)
	if err != nil {
		t.Fatalf("GetGlobalNodeFilter failed: %v", err)
	}
	if len(initial.Spec.Conditions) != 0 {
		t.Fatalf("expected empty conditions initially, got %d", len(initial.Spec.Conditions))
	}

	// 2. Set global filter
	setCmd := policy.SetGlobalNodeFilterCommand{
		Spec: domain.NodeFilterSpec{
			Conditions: []domain.FilterCondition{
				{Field: domain.FilterFieldProtocol, Op: domain.FilterOpEquals, Value: "ss"},
			},
		},
		RequestID: "req-filter-1",
		ActorKind: domain.ActorKindAdmin,
	}
	saved, err := svc.SetGlobalNodeFilter(ctx, setCmd)
	if err != nil {
		t.Fatalf("SetGlobalNodeFilter failed: %v", err)
	}
	if len(saved.Spec.Conditions) != 1 || saved.Spec.Conditions[0].Value != "ss" {
		t.Fatalf("unexpected saved filter: %+v", saved)
	}

	// 3. Verify Get retrieves updated filter
	retrieved, err := svc.GetGlobalNodeFilter(ctx)
	if err != nil {
		t.Fatalf("GetGlobalNodeFilter failed: %v", err)
	}
	if len(retrieved.Spec.Conditions) != 1 || retrieved.Spec.Conditions[0].Value != "ss" {
		t.Fatalf("unexpected retrieved filter: %+v", retrieved)
	}

	// 4. Verify audit event was logged
	events, total, err := auditRepo.List(ctx, domain.AuditFilter{})
	if err != nil || total == 0 {
		t.Fatalf("expected audit events, got err=%v total=%d", err, total)
	}
	found := false
	for _, e := range events {
		if e.Action == "policy.global_filter.update" && e.Result == domain.AuditResultSuccess {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected policy.global_filter.update audit event")
	}
}

func TestPolicyService_GroupNodeFilter_CreateUpdateClear(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	// 1. Create group with filter
	filterSpec := &domain.NodeFilterSpec{
		Conditions: []domain.FilterCondition{
			{Field: domain.FilterFieldDisplayName, Op: domain.FilterOpContains, Value: "US"},
		},
	}
	grp, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:       "US-Group",
		GroupType:  domain.GroupTypeSelect,
		NodeFilter: filterSpec,
		RequestID:  "req-grp-1",
		ActorKind:  domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("CreateGroup failed: %v", err)
	}
	if grp.NodeFilter == nil || len(grp.NodeFilter.Conditions) != 1 {
		t.Fatalf("expected group to have filter, got %+v", grp.NodeFilter)
	}

	// 2. GetGroup retrieves the filter
	fetched, err := svc.GetGroup(ctx, grp.ID)
	if err != nil {
		t.Fatalf("GetGroup failed: %v", err)
	}
	if fetched.NodeFilter == nil || len(fetched.NodeFilter.Conditions) != 1 {
		t.Fatalf("expected fetched group to have filter, got %+v", fetched.NodeFilter)
	}

	// 3. ListGroups includes filter in views
	listRes, err := svc.ListGroups(ctx, policy.ListGroupsQuery{})
	if err != nil {
		t.Fatalf("ListGroups failed: %v", err)
	}
	if len(listRes.Items) != 1 || listRes.Items[0].NodeFilter == nil {
		t.Fatalf("expected ListGroups to include filter, got %+v", listRes.Items)
	}

	// 4. UpdateGroup omitting NodeFilter preserves existing filter
	newName := "US-Group-Renamed"
	updated, err := svc.UpdateGroup(ctx, policy.UpdateGroupCommand{
		ID:        grp.ID,
		Name:      &newName,
		RequestID: "req-grp-2",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("UpdateGroup failed: %v", err)
	}
	if updated.NodeFilter == nil || len(updated.NodeFilter.Conditions) != 1 {
		t.Fatalf("omitted NodeFilter in update should preserve existing filter, got %+v", updated.NodeFilter)
	}

	// 5. UpdateGroup with ClearNodeFilter clears filter
	cleared, err := svc.UpdateGroup(ctx, policy.UpdateGroupCommand{
		ID:              grp.ID,
		ClearNodeFilter: true,
		RequestID:       "req-grp-3",
		ActorKind:       domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("UpdateGroup with ClearNodeFilter failed: %v", err)
	}
	if cleared.NodeFilter != nil {
		t.Fatalf("expected NodeFilter to be cleared, got %+v", cleared.NodeFilter)
	}

	// Verify persistence also cleared
	fetchedCleared, err := svc.GetGroup(ctx, grp.ID)
	if err != nil {
		t.Fatalf("GetGroup failed: %v", err)
	}
	if fetchedCleared.NodeFilter != nil {
		t.Fatalf("persisted filter should be cleared, got %+v", fetchedCleared.NodeFilter)
	}
}

func TestPolicyService_FilterSpecValidationErrors(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	// 1. Invalid operator for display_name
	_, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "BadFilterGroup",
		GroupType: domain.GroupTypeSelect,
		NodeFilter: &domain.NodeFilterSpec{
			Conditions: []domain.FilterCondition{
				{Field: domain.FilterFieldDisplayName, Op: domain.FilterOpEquals, Value: "test"},
			},
		},
	})
	if err == nil {
		t.Fatalf("expected error for invalid op on display_name, got nil")
	}

	// 2. Negative latency
	_, err = svc.SetGlobalNodeFilter(ctx, policy.SetGlobalNodeFilterCommand{
		Spec: domain.NodeFilterSpec{
			Conditions: []domain.FilterCondition{
				{
					Field:     domain.FilterFieldProbeLatencyMS,
					Op:        domain.FilterOpLTE,
					Value:     "-10",
					ProbeKind: &[]domain.ProbeKind{domain.ProbeKindBaseline}[0],
				},
			},
		},
	})
	if err == nil {
		t.Fatalf("expected error for negative latency, got nil")
	}
}

func TestPolicy_AutoBootstrapActiveRevisionAndDeleteRules(t *testing.T) {
	db := setupTestDB(t)
	svc, auditRepo := setupTestService(t, db)
	policyRepo := sqlite.NewPolicyRepository(db)
	ctx := context.Background()

	grp, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "AutoBootstrapGroup",
		GroupType: domain.GroupTypeSelect,
		RequestID: "req-bootstrap-grp",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("CreateGroup failed: %v", err)
	}

	// Create policy rule on fresh DB without revision_id -> must auto-bootstrap active revision
	polRule, err := svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		TargetGroupID: grp.ID,
		Expression:    "DOMAIN-SUFFIX,example.com",
		Position:      0,
		RequestID:     "req-bootstrap-pol",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("expected CreatePolicyRule without revision_id to auto-bootstrap and succeed, got: %v", err)
	}
	if polRule.RevisionID == "" {
		t.Fatalf("expected auto-assigned revision_id, got empty")
	}

	// Create admission rule without revision_id -> must be rejected with admission_rules_retired
	_, err = svc.CreateAdmissionRule(ctx, policy.CreateAdmissionRuleCommand{
		Name:       "AllowHK",
		Expression: "country == 'HK'",
		Action:     domain.RuleActionAllow,
		Position:   0,
		RequestID:  "req-bootstrap-adm",
		ActorKind:  domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatalf("expected CreateAdmissionRule to fail with admission_rules_retired, got nil")
	}
	if domErr, ok := domain.AsDomainError(err); !ok || domErr.Code != "admission_rules_retired" {
		t.Fatalf("expected admission_rules_retired error, got: %v", err)
	}

	// Insert legacy admission rule directly in repository to verify read and delete behavior
	legacyAdm := domain.AdmissionRule{
		ID:         "legacy-adm-bootstrap",
		RevisionID: polRule.RevisionID,
		Name:       "AllowHK",
		Expression: "country == 'HK'",
		Action:     domain.RuleActionAllow,
		Position:   0,
	}
	if err := policyRepo.CreateAdmissionRule(ctx, &legacyAdm); err != nil {
		t.Fatalf("failed to insert legacy admission rule: %v", err)
	}

	// EnsureActiveRevision must be idempotent and return the existing active revision
	ensured, err := svc.EnsureActiveRevision(ctx)
	if err != nil || ensured == nil {
		t.Fatalf("EnsureActiveRevision failed: rev=%+v err=%v", ensured, err)
	}
	if ensured.ID != polRule.RevisionID {
		t.Fatalf("expected EnsureActiveRevision to return %s, got %s", polRule.RevisionID, ensured.ID)
	}

	// Delete policy rule
	if err := svc.DeleteRule(ctx, policy.DeleteRuleCommand{
		ID:        polRule.ID,
		RequestID: "req-del-pol",
		ActorKind: domain.ActorKindAdmin,
	}); err != nil {
		t.Fatalf("DeleteRule for policy rule failed: %v", err)
	}

	// Verify policy rule is removed while legacy admission rule remains readable
	listed, err := svc.ListRules(ctx, policy.ListRulesQuery{})
	if err != nil {
		t.Fatalf("ListRules failed: %v", err)
	}
	if len(listed.PolicyRules) != 0 {
		t.Fatalf("expected 0 policy rules after deletion, got %d", len(listed.PolicyRules))
	}
	if len(listed.AdmissionRules) != 1 {
		t.Fatalf("expected 1 admission rule remaining, got %d", len(listed.AdmissionRules))
	}

	// Attempting to delete legacy admission rule via DeleteAdmissionRule must fail with admission_rules_retired
	if err := svc.DeleteAdmissionRule(ctx, policy.DeleteRuleCommand{
		ID:        legacyAdm.ID,
		RequestID: "req-del-adm",
		ActorKind: domain.ActorKindAdmin,
	}); err == nil {
		t.Fatalf("expected DeleteAdmissionRule to fail with admission_rules_retired, got nil")
	} else if domErr, ok := domain.AsDomainError(err); !ok || domErr.Code != "admission_rules_retired" {
		t.Fatalf("expected admission_rules_retired error, got: %v", err)
	}

	// Legacy admission rule must still exist
	listedAfter, err := svc.ListRules(ctx, policy.ListRulesQuery{})
	if err != nil {
		t.Fatalf("ListRules failed: %v", err)
	}
	if len(listedAfter.AdmissionRules) != 1 {
		t.Fatalf("expected 1 admission rule remaining, got %d", len(listedAfter.AdmissionRules))
	}

	// Generic DeleteRule with empty kind must NOT fallback to delete admission rule
	err = svc.DeleteRule(ctx, policy.DeleteRuleCommand{
		ID:        legacyAdm.ID,
		RequestID: "req-del-adm-generic",
		ActorKind: domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatalf("expected DeleteRule without kind to fail on admission rule ID, got nil")
	}
	if domErr, ok := domain.AsDomainError(err); !ok || domErr.Category != domain.CategoryNotFound {
		t.Fatalf("expected NotFound error for generic delete of non-policy ID, got: %+v", err)
	}

	// Deleting already deleted policy rule returns NotFound with code rule_not_found
	err = svc.DeleteRule(ctx, policy.DeleteRuleCommand{
		ID:        polRule.ID,
		RequestID: "req-del-missing",
		ActorKind: domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatalf("expected error deleting non-existent rule, got nil")
	}
	domErr, ok := domain.AsDomainError(err)
	if !ok || domErr.Category != domain.CategoryNotFound || domErr.Code != "rule_not_found" {
		t.Fatalf("expected NotFound rule_not_found error, got: %+v (%v)", domErr, err)
	}

	// Verify audit events were recorded for rule deletions
	delPolEvents, _, err := auditRepo.List(ctx, domain.AuditFilter{
		Action:     "policy_rule.delete",
		Pagination: domain.Pagination{Page: 1, PageSize: 10},
	})
	if err != nil || len(delPolEvents) == 0 {
		t.Fatalf("expected policy_rule.delete audit events, got len=%d err=%v", len(delPolEvents), err)
	}
	delAdmEvents, _, err := auditRepo.List(ctx, domain.AuditFilter{
		Action:     "admission_rule.delete",
		Pagination: domain.Pagination{Page: 1, PageSize: 10},
	})
	if err != nil || len(delAdmEvents) == 0 {
		t.Fatalf("expected admission_rule.delete audit events, got len=%d err=%v", len(delAdmEvents), err)
	}
}

// 21. Policy rule creation auto-bootstraps active revision on fresh empty DB
func TestPolicyRuleCreate_BootstrapRevision(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	// Create a target group first
	grp, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "Proxy Group",
		GroupType: domain.GroupTypeSelect,
		RequestID: "req-grp",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("failed to create target group: %v", err)
	}

	// 1. Fresh DB has no active revision
	rule, err := svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		TargetGroupID: grp.ID,
		Expression:    "DOMAIN-SUFFIX,google.com",
		Position:      0,
		RequestID:     "req-rule-1",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("expected rule creation to succeed on fresh DB, got %v", err)
	}
	if rule.RevisionID == "" {
		t.Fatal("expected auto-bootstrapped revision ID on rule")
	}

	// 2. An existing draft revision with no active revision should NOT be overwritten; rule creation without revision_id should fail
	draftRev, err := svc.CreateRevision(ctx, policy.CreateRevisionCommand{
		State:     domain.RevisionStateDraft,
		RequestID: "req-draft",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("failed to create draft revision: %v", err)
	}
	// Archive the active revision so there's a draft but no active revision
	if _, err := db.ExecContext(ctx, "UPDATE configuration_revisions SET state = 'archived' WHERE id = ?", rule.RevisionID); err != nil {
		t.Fatalf("failed to archive revision: %v", err)
	}

	_, err = svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		TargetGroupID: grp.ID,
		Expression:    "DOMAIN-SUFFIX,apple.com",
		Position:      1,
		RequestID:     "req-rule-2",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatal("expected error when no active revision exists but revisions exist, got nil")
	}
	_ = draftRev

	_, err = svc.CreateAdmissionRule(ctx, policy.CreateAdmissionRuleCommand{
		Name: "deny", Expression: "DOMAIN-SUFFIX,apple.com", Action: domain.RuleActionAllow,
	})
	if err == nil {
		t.Fatal("admission rule also must reject implicit bootstrap with existing revisions")
	}

	// 3. Database query errors are propagated, not ignored
	failingRepo := &failingRevisionRepo{err: fmt.Errorf("database disk error")}
	failingSvc := policy.NewService(sqlite.NewPolicyRepository(db), failingRepo, sqlite.NewNodeRepository(db), sqlite.NewAuditRepository(db))
	_, err = failingSvc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		TargetGroupID: grp.ID,
		Expression:    "DOMAIN-SUFFIX,msn.com",
		Position:      2,
	})
	if err == nil || !strings.Contains(err.Error(), "database disk error") {
		t.Fatalf("expected database query error propagated, got %v", err)
	}
	_, err = failingSvc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		BuiltinTarget: "DIRECT",
		Expression:    "DOMAIN-SUFFIX,apple.com",
		Position:      3,
	})
	if err == nil || !strings.Contains(err.Error(), "database disk error") {
		t.Fatalf("expected policy rule query error propagated, got %v", err)
	}
}

func TestPolicyRevisionBootstrapAtomicRestartAndExistingDraft(t *testing.T) {
	ctx := context.Background()
	db := setupTestDB(t)
	newService := func() *policy.Service {
		return policy.NewService(sqlite.NewPolicyRepository(db), sqlite.NewRevisionRepository(db), sqlite.NewNodeRepository(db), sqlite.NewAuditRepository(db))
	}
	// A database-side failure after INSERT exercises transaction rollback, not just an application mock.
	_, err := db.ExecContext(ctx, `CREATE TRIGGER reject_bootstrap_activation BEFORE UPDATE OF state ON configuration_revisions
		WHEN NEW.state = 'active' BEGIN SELECT RAISE(ABORT, 'activation failed once'); END;`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = newService().EnsureActiveRevision(ctx); err == nil || !strings.Contains(err.Error(), "activation failed once") {
		t.Fatalf("expected activation failure propagated, got %v", err)
	}
	var count int
	if err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM configuration_revisions").Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed boot must not strand draft: count=%d err=%v", count, err)
	}
	if _, err = db.ExecContext(ctx, "DROP TRIGGER reject_bootstrap_activation"); err != nil {
		t.Fatal(err)
	}
	active, err := newService().EnsureActiveRevision(ctx)
	if err != nil || active == nil || active.State != domain.RevisionStateActive {
		t.Fatalf("restarted service failed recovery: active=%+v err=%v", active, err)
	}

	// A user draft with stored rules is not an interrupted bootstrap and must never be promoted.
	if _, err = db.ExecContext(ctx, "UPDATE configuration_revisions SET state='archived' WHERE id=?", active.ID); err != nil {
		t.Fatal(err)
	}
	draft, err := newService().CreateRevision(ctx, policy.CreateRevisionCommand{State: domain.RevisionStateDraft})
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO admission_rules (id, revision_id, name, expression, action, position)
		VALUES ('existing-rule', ?, 'existing', 'DOMAIN-SUFFIX,example.org', 'allow', 0)`, draft.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := newService().EnsureActiveRevision(ctx)
	if err != nil || got != nil {
		t.Fatalf("must not activate user draft: got=%+v err=%v", got, err)
	}
	if err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM admission_rules WHERE id='existing-rule' AND revision_id=?", draft.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("draft rule data lost: count=%d err=%v", count, err)
	}
}

func TestPolicyCreateRevisionActiveActivationFailureIsAtomic(t *testing.T) {
	ctx := context.Background()
	db := setupTestDB(t)
	svc, audit := setupTestService(t, db)
	original, err := svc.EnsureActiveRevision(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `CREATE TRIGGER reject_new_activation BEFORE UPDATE OF state ON configuration_revisions
		WHEN NEW.state = 'active' BEGIN SELECT RAISE(ABORT, 'explicit activation failed'); END;`)
	if err != nil {
		t.Fatal(err)
	}
	created, err := svc.CreateRevision(ctx, policy.CreateRevisionCommand{State: domain.RevisionStateActive, RequestID: "failed-explicit-activation"})
	if created != nil || err == nil || !strings.Contains(err.Error(), "explicit activation failed") {
		t.Fatalf("expected failed creation without active response: rev=%+v err=%v", created, err)
	}
	var count int
	if err = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM configuration_revisions").Scan(&count); err != nil || count != 1 {
		t.Fatalf("new revision must roll back: count=%d err=%v", count, err)
	}
	current, err := sqlite.NewRevisionRepository(db).GetActive(ctx)
	if err != nil || current.ID != original.ID {
		t.Fatalf("old active was changed: %+v err=%v", current, err)
	}
	events, _, err := audit.List(ctx, domain.AuditFilter{Action: "revision.create", Pagination: domain.Pagination{Page: 1, PageSize: 10}})
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.RequestID == "failed-explicit-activation" && event.Result == domain.AuditResultSuccess {
			t.Fatalf("activation failed but success audit recorded: %+v", event)
		}
	}
}

func TestPolicyRevisionBootstrapFailures(t *testing.T) {
	ctx := context.Background()
	for _, failure := range []string{"list", "activation"} {
		t.Run(failure, func(t *testing.T) {
			db := setupTestDB(t)
			repo := &bootstrapFailureRevisionRepo{RevisionRepository: sqlite.NewRevisionRepository(db), failure: failure}
			svc := policy.NewService(sqlite.NewPolicyRepository(db), repo, sqlite.NewNodeRepository(db), sqlite.NewAuditRepository(db))
			_, err := svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
				BuiltinTarget: "DIRECT",
				Expression:    "DOMAIN-SUFFIX,msn.com",
				Position:      0,
			})
			if err == nil || !strings.Contains(err.Error(), failure+" failed") {
				t.Fatalf("expected %s error propagated, got %v", failure, err)
			}
			_, total, err := repo.RevisionRepository.List(ctx, domain.RevisionFilter{})
			if err != nil {
				t.Fatal(err)
			}
			if failure == "list" && total != 0 {
				t.Fatalf("query failure must not create revisions; got %d", total)
			}
			if failure == "activation" {
				if total != 0 {
					t.Fatalf("failed activation must roll back revision creation; got %d", total)
				}
				restarted := policy.NewService(sqlite.NewPolicyRepository(db), sqlite.NewRevisionRepository(db), sqlite.NewNodeRepository(db), sqlite.NewAuditRepository(db))
				active, err := restarted.EnsureActiveRevision(ctx)
				if err != nil || active == nil || active.State != domain.RevisionStateActive {
					t.Fatalf("restart must retry bootstrap: active=%+v err=%v", active, err)
				}
			}
		})
	}
}

func TestPolicyRevisionBootstrapWithDefaultRulesSeed(t *testing.T) {
	ctx := context.Background()
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)

	// 1. Initial bootstrap with WithDefaultRulesSeed seeds exactly 470 rules
	active, err := svc.EnsureActiveRevision(ctx, policy.WithDefaultRulesSeed())
	if err != nil || active == nil {
		t.Fatalf("EnsureActiveRevision with seed failed: %v", err)
	}

	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM policy_rules WHERE revision_id=?", active.ID).Scan(&count); err != nil {
		t.Fatalf("query policy_rules count failed: %v", err)
	}
	if count != 470 {
		t.Fatalf("expected 470 rules seeded, got %d", count)
	}

	// 2. Second invocation is idempotent
	again, err := svc.EnsureActiveRevision(ctx, policy.WithDefaultRulesSeed())
	if err != nil || again == nil || again.ID != active.ID {
		t.Fatalf("second EnsureActiveRevision failed or returned different revision: %+v err=%v", again, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM policy_rules WHERE revision_id=?", active.ID).Scan(&count); err != nil || count != 470 {
		t.Fatalf("expected rule count to remain 470, got %d (err: %v)", count, err)
	}

	// 3. Deleting rules does not trigger auto-backfill on subsequent calls
	if _, err := db.ExecContext(ctx, "DELETE FROM policy_rules WHERE revision_id=?", active.ID); err != nil {
		t.Fatalf("clearing rules failed: %v", err)
	}
	rechecked, err := svc.EnsureActiveRevision(ctx, policy.WithDefaultRulesSeed())
	if err != nil || rechecked == nil {
		t.Fatalf("EnsureActiveRevision after clear failed: %v", err)
	}
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM policy_rules WHERE revision_id=?", active.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("cleared rules must NOT be resurrected by EnsureActiveRevision: count=%d", count)
	}
}

type bootstrapFailureRevisionRepo struct {
	domain.RevisionRepository
	failure string
}

func (r *bootstrapFailureRevisionRepo) List(ctx context.Context, filter domain.RevisionFilter) ([]domain.ConfigurationRevision, int, error) {
	if r.failure == "list" {
		return nil, 0, fmt.Errorf("list failed")
	}
	return r.RevisionRepository.List(ctx, filter)
}
func (r *bootstrapFailureRevisionRepo) CreateActive(ctx context.Context, rev *domain.ConfigurationRevision) error {
	if r.failure == "activation" {
		return fmt.Errorf("activation failed")
	}
	return r.RevisionRepository.CreateActive(ctx, rev)
}

func (r *bootstrapFailureRevisionRepo) CreateActiveWithSeed(ctx context.Context, rev *domain.ConfigurationRevision) error {
	if r.failure == "activation" {
		return fmt.Errorf("activation failed")
	}
	if seeder, ok := r.RevisionRepository.(interface {
		CreateActiveWithSeed(ctx context.Context, rev *domain.ConfigurationRevision) error
	}); ok {
		return seeder.CreateActiveWithSeed(ctx, rev)
	}
	return fmt.Errorf("underlying repository does not support atomic initial seeding")
}

type unsupportedRevisionRepo struct {
	domain.RevisionRepository
	createActiveCalled bool
}

func (u *unsupportedRevisionRepo) CreateActive(ctx context.Context, rev *domain.ConfigurationRevision) error {
	u.createActiveCalled = true
	return u.RevisionRepository.CreateActive(ctx, rev)
}

type spyPolicyRepo struct {
	domain.PolicyRepository
	backfillCalled bool
}

func (s *spyPolicyRepo) BackfillRules(ctx context.Context, revisionID string, fallbackDBPath string) (int, error) {
	s.backfillCalled = true
	return s.PolicyRepository.BackfillRules(ctx, revisionID, fallbackDBPath)
}

func TestPolicyRevisionBootstrap_UnsupportedRepo_FailsSafeWithoutWrites(t *testing.T) {
	ctx := context.Background()
	db := setupTestDB(t)

	// Wrap repos with spies; unsupportedRevisionRepo embeds domain.RevisionRepository,
	// so it intentionally does NOT implement CreateActiveWithSeed.
	baseRevRepo := sqlite.NewRevisionRepository(db)
	unsupportedRepo := &unsupportedRevisionRepo{RevisionRepository: baseRevRepo}
	spyPolRepo := &spyPolicyRepo{PolicyRepository: sqlite.NewPolicyRepository(db)}

	svc := policy.NewService(
		spyPolRepo,
		unsupportedRepo,
		sqlite.NewNodeRepository(db),
		sqlite.NewAuditRepository(db),
	)

	// Attempting bootstrap with WithDefaultRulesSeed on an unsupported repository must fail-safe
	rev, err := svc.EnsureActiveRevision(ctx, policy.WithDefaultRulesSeed())
	if err == nil || !strings.Contains(err.Error(), "does not support atomic initial seeding") {
		t.Fatalf("expected unsupported atomic initial seeding error, got rev=%+v err=%v", rev, err)
	}

	// Verify fail-safe: CreateActive was NEVER called
	if unsupportedRepo.createActiveCalled {
		t.Fatalf("unsupported repository must not have CreateActive called")
	}

	// Verify fail-safe: BackfillRules was NEVER called
	if spyPolRepo.backfillCalled {
		t.Fatalf("policy repository must not have BackfillRules called")
	}

	// Verify database remains completely clean (zero revisions, zero rules)
	var revCount int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM configuration_revisions;").Scan(&revCount); err != nil || revCount != 0 {
		t.Fatalf("expected 0 configuration revisions in DB, got %d (err: %v)", revCount, err)
	}

	var ruleCount int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM policy_rules;").Scan(&ruleCount); err != nil || ruleCount != 0 {
		t.Fatalf("expected 0 policy rules in DB, got %d (err: %v)", ruleCount, err)
	}
}

type failingRevisionRepo struct {
	err error
}

func (f *failingRevisionRepo) GetByID(ctx context.Context, id string) (*domain.ConfigurationRevision, error) {
	return nil, f.err
}
func (f *failingRevisionRepo) GetActive(ctx context.Context) (*domain.ConfigurationRevision, error) {
	return nil, f.err
}
func (f *failingRevisionRepo) List(ctx context.Context, filter domain.RevisionFilter) ([]domain.ConfigurationRevision, int, error) {
	return nil, 0, f.err
}
func (f *failingRevisionRepo) Create(ctx context.Context, rev *domain.ConfigurationRevision) error {
	return f.err
}
func (f *failingRevisionRepo) CreateActive(ctx context.Context, rev *domain.ConfigurationRevision) error {
	return f.err
}
func (f *failingRevisionRepo) SetActive(ctx context.Context, id string) error {
	return f.err
}

func TestPolicyService_ValidateGraph_DirectlyRoutedEmptyGroupAndUnroutedWarning(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	// 1. Create two groups: one routed, one unrouted
	routedGrp, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "RoutedEmpty",
		GroupType: domain.GroupTypeSelect,
		RequestID: "req-routed",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("failed to create routed group: %v", err)
	}

	unroutedGrp, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "UnroutedEmpty",
		GroupType: domain.GroupTypeSelect,
		RequestID: "req-unrouted",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("failed to create unrouted group: %v", err)
	}

	// 2. Add rule targeting RoutedEmpty
	rule, err := svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		TargetGroupID: routedGrp.ID,
		Expression:    "DOMAIN-SUFFIX,example.com",
		Position:      0,
		RequestID:     "req-rule-validate",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("failed to create policy rule: %v", err)
	}

	// 3. ValidateGraph
	strictEmptyPass := false
	_, err = svc.SetGlobalNodeFilter(ctx, policy.SetGlobalNodeFilterCommand{
		EmptyFallbackPass: &strictEmptyPass,
		RequestID:         "req-disable-pass",
		ActorKind:         domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("failed to set strict empty fallback pass: %v", err)
	}

	res, err := svc.ValidateGraph(ctx)
	if err != nil {
		t.Fatalf("ValidateGraph returned unexpected error: %v", err)
	}
	if res.Valid {
		t.Fatalf("expected Valid to be false due to empty_routed_group, got true")
	}
	if len(res.Errors) == 0 {
		t.Fatalf("expected non-empty Errors list")
	}

	var foundRoutedErr bool
	var foundUnroutedWarn bool
	for _, iss := range res.Issues {
		if iss.Code == "empty_routed_group" && iss.Severity == "error" && iss.RuleID == rule.ID {
			foundRoutedErr = true
			if iss.TargetGroupID != routedGrp.ID {
				t.Errorf("expected target_group_id %s, got %s", routedGrp.ID, iss.TargetGroupID)
			}
			if iss.TargetGroupName != "RoutedEmpty" {
				t.Errorf("expected target_group_name RoutedEmpty, got %s", iss.TargetGroupName)
			}
			if iss.Type != "DOMAIN-SUFFIX" || iss.Value != "example.com" {
				t.Errorf("expected type DOMAIN-SUFFIX and value example.com, got %s, %s", iss.Type, iss.Value)
			}
		}
		if iss.Code == "empty_group" && iss.Severity == "warning" && iss.TargetGroupID == unroutedGrp.ID {
			foundUnroutedWarn = true
		}
	}

	if !foundRoutedErr {
		t.Fatalf("expected empty_routed_group error issue for rule %s, got %+v", rule.ID, res.Issues)
	}
	if !foundUnroutedWarn {
		t.Fatalf("expected empty_group warning issue for unrouted group %s, got %+v", unroutedGrp.ID, res.Issues)
	}
}

func TestPolicyService_ValidateGraph_ExactRuleDeletion_VerificationCycle(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	// 1. Setup exact entities:
	// Parent group "选择节点" (01a0b9af-c116-7806-9740-66b8b070ba2f)
	// Target group "其他" (01a0b9af-c116-71ba-a125-31cefefe0d4b)
	otherGroupID := "01a0b9af-c116-71ba-a125-31cefefe0d4b"
	parentGroupID := "01a0b9af-c116-7806-9740-66b8b070ba2f"
	targetRuleID := "01a0b9af-c118-72f9-9949-d94b49fa6ec2"

	otherGrp, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		ID:        otherGroupID,
		Name:      "其他",
		GroupType: domain.GroupTypeSelect,
		RequestID: "req-create-other",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("failed to create group 其他: %v", err)
	}

	parentGrp, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		ID:        parentGroupID,
		Name:      "选择节点",
		GroupType: domain.GroupTypeSelect,
		Edges: []policy.EdgeInput{
			{ChildGroupID: &otherGroupID, Position: 0},
		},
		RequestID: "req-create-parent",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("failed to create group 选择节点: %v", err)
	}
	if parentGrp == nil || otherGrp == nil {
		t.Fatal("expected non-nil groups")
	}

	// Create rule PROCESS-NAME,tr.com.kliq.app -> 其他
	rule, err := svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		ID:            targetRuleID,
		TargetGroupID: otherGroupID,
		Expression:    "PROCESS-NAME,tr.com.kliq.app",
		Position:      20,
		RequestID:     "req-create-rule",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("failed to create rule: %v", err)
	}

	// 2. ValidateGraph before deletion: must fail due to empty_routed_group
	strictEmptyPass := false
	_, err = svc.SetGlobalNodeFilter(ctx, policy.SetGlobalNodeFilterCommand{
		EmptyFallbackPass: &strictEmptyPass,
		RequestID:         "req-disable-pass-predelete",
		ActorKind:         domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("failed to set strict empty fallback pass: %v", err)
	}

	preRes, err := svc.ValidateGraph(ctx)
	if err != nil {
		t.Fatalf("pre-delete ValidateGraph error: %v", err)
	}
	if preRes.Valid {
		t.Fatalf("expected pre-delete validation to be invalid due to empty_routed_group")
	}

	var foundTargetRuleIssue bool
	for _, iss := range preRes.Issues {
		if iss.RuleID == targetRuleID && iss.Code == "empty_routed_group" {
			foundTargetRuleIssue = true
			if iss.Type != "PROCESS-NAME" || iss.Value != "tr.com.kliq.app" {
				t.Errorf("expected type PROCESS-NAME and value tr.com.kliq.app, got %s, %s", iss.Type, iss.Value)
			}
			if iss.TargetGroupName != "其他" {
				t.Errorf("expected target_group_name 其他, got %s", iss.TargetGroupName)
			}
		}
	}
	if !foundTargetRuleIssue {
		t.Fatalf("expected issue for target rule %s in preRes, got %+v", targetRuleID, preRes.Issues)
	}

	// 3. Exact Deletion of target rule
	err = svc.DeleteRule(ctx, policy.DeleteRuleCommand{
		ID:        targetRuleID,
		Kind:      "policy",
		RequestID: "req-delete-target-rule",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("DeleteRule failed: %v", err)
	}

	// 4. Verify post-deletion state:
	// Rule count for targetRuleID is 0
	listRules, err := svc.ListRules(ctx, policy.ListRulesQuery{
		RevisionID: rule.RevisionID,
		Kind:       "policy",
	})
	if err != nil {
		t.Fatalf("ListRules failed: %v", err)
	}
	for _, r := range listRules.PolicyRules {
		if r.ID == targetRuleID {
			t.Fatalf("expected rule %s to be deleted, but still found", targetRuleID)
		}
	}

	// Group "其他" still exists intact!
	grpCheck, err := svc.GetGroup(ctx, otherGroupID)
	if err != nil || grpCheck == nil {
		t.Fatalf("group 其他 must still exist intact after rule deletion: %v", err)
	}
	if grpCheck.Name != "其他" {
		t.Errorf("group name mismatch: expected 其他, got %s", grpCheck.Name)
	}

	// 5. Re-run ValidateGraph: empty_routed_group error is gone!
	postRes, err := svc.ValidateGraph(ctx)
	if err != nil {
		t.Fatalf("post-delete ValidateGraph error: %v", err)
	}
	if !postRes.Valid {
		t.Fatalf("expected post-delete validation to be valid, got errors: %+v", postRes.Errors)
	}
	for _, iss := range postRes.Issues {
		if iss.Code == "empty_routed_group" {
			t.Fatalf("unexpected empty_routed_group remaining after deletion: %+v", iss)
		}
	}
}

func TestPolicyService_ListGroups_SearchAndPagination(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	groupsToCreate := []struct {
		name      string
		groupType domain.GroupType
	}{
		{"Alpha-Proxy", domain.GroupTypeSelect},
		{"Beta-Fallback", domain.GroupTypeFallback},
		{"Gamma-URLTest", domain.GroupTypeURLTest},
		{"Delta-Proxy", domain.GroupTypeSelect},
		{"Epsilon-LoadBalance", domain.GroupTypeLoadBalance},
		{"Zeta-Auto", domain.GroupTypeURLTest},
	}

	for i, g := range groupsToCreate {
		time.Sleep(2 * time.Millisecond)
		_, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
			Name:      g.name,
			GroupType: g.groupType,
			RequestID: fmt.Sprintf("req-create-%d", i),
			ActorKind: domain.ActorKindAdmin,
		})
		if err != nil {
			t.Fatalf("failed to create group %s: %v", g.name, err)
		}
	}

	// 1. Unfiltered query with pagination
	p1, err := svc.ListGroups(ctx, policy.ListGroupsQuery{Page: 1, PageSize: 2})
	if err != nil {
		t.Fatalf("ListGroups page 1 failed: %v", err)
	}
	if p1.Total != 6 {
		t.Fatalf("expected total 6, got %d", p1.Total)
	}
	if len(p1.Items) != 2 {
		t.Fatalf("expected 2 items on page 1, got %d", len(p1.Items))
	}
	// Sequential order (position ASC, created_at ASC, id ASC): Alpha-Proxy, Beta-Fallback
	if p1.Items[0].Name != "Alpha-Proxy" || p1.Items[1].Name != "Beta-Fallback" {
		t.Fatalf("expected Alpha-Proxy and Beta-Fallback, got %s and %s", p1.Items[0].Name, p1.Items[1].Name)
	}

	p2, err := svc.ListGroups(ctx, policy.ListGroupsQuery{Page: 2, PageSize: 2})
	if err != nil {
		t.Fatalf("ListGroups page 2 failed: %v", err)
	}
	if len(p2.Items) != 2 {
		t.Fatalf("expected 2 items on page 2, got %d", len(p2.Items))
	}
	// Sequential order (position ASC, created_at ASC, id ASC): Gamma-URLTest, Delta-Proxy
	if p2.Items[0].Name != "Gamma-URLTest" || p2.Items[1].Name != "Delta-Proxy" {
		t.Fatalf("expected Gamma-URLTest and Delta-Proxy, got %s and %s", p2.Items[0].Name, p2.Items[1].Name)
	}

	p3, err := svc.ListGroups(ctx, policy.ListGroupsQuery{Page: 3, PageSize: 2})
	if err != nil {
		t.Fatalf("ListGroups page 3 failed: %v", err)
	}
	if len(p3.Items) != 2 {
		t.Fatalf("expected 2 items on page 3, got %d", len(p3.Items))
	}
	// Sequential order (position ASC, created_at ASC, id ASC): Epsilon-LoadBalance, Zeta-Auto
	if p3.Items[0].Name != "Epsilon-LoadBalance" || p3.Items[1].Name != "Zeta-Auto" {
		t.Fatalf("expected Epsilon-LoadBalance and Zeta-Auto, got %s and %s", p3.Items[0].Name, p3.Items[1].Name)
	}

	// 2. Search by name (case-insensitive)
	searchProxy, err := svc.ListGroups(ctx, policy.ListGroupsQuery{Search: "proxy", Page: 1, PageSize: 50})
	if err != nil {
		t.Fatalf("ListGroups search=proxy failed: %v", err)
	}
	if searchProxy.Total != 2 {
		t.Fatalf("expected total 2 for search=proxy, got %d", searchProxy.Total)
	}
	if len(searchProxy.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(searchProxy.Items))
	}
	if searchProxy.Items[0].Name != "Alpha-Proxy" || searchProxy.Items[1].Name != "Delta-Proxy" {
		t.Fatalf("expected Alpha-Proxy and Delta-Proxy, got %v", searchProxy.Items)
	}

	// Search with uppercase
	searchAlpha, err := svc.ListGroups(ctx, policy.ListGroupsQuery{Search: "ALPHA"})
	if err != nil {
		t.Fatalf("ListGroups search=ALPHA failed: %v", err)
	}
	if searchAlpha.Total != 1 || len(searchAlpha.Items) != 1 || searchAlpha.Items[0].Name != "Alpha-Proxy" {
		t.Fatalf("expected 1 item Alpha-Proxy for search=ALPHA, got %+v", searchAlpha)
	}

	// 3. Search by group_type
	searchURLTest, err := svc.ListGroups(ctx, policy.ListGroupsQuery{Search: "urltest"})
	if err != nil {
		t.Fatalf("ListGroups search=urltest failed: %v", err)
	}
	if searchURLTest.Total != 2 {
		t.Fatalf("expected 2 urltest groups, got %d", searchURLTest.Total)
	}
	if searchURLTest.Items[0].Name != "Gamma-URLTest" || searchURLTest.Items[1].Name != "Zeta-Auto" {
		t.Fatalf("expected Gamma-URLTest and Zeta-Auto, got %v", searchURLTest.Items)
	}

	// 4. Combined search and pagination with accurate Total
	searchProxyP1, err := svc.ListGroups(ctx, policy.ListGroupsQuery{Search: "proxy", Page: 1, PageSize: 1})
	if err != nil {
		t.Fatalf("ListGroups search=proxy p1 failed: %v", err)
	}
	if searchProxyP1.Total != 2 || len(searchProxyP1.Items) != 1 || searchProxyP1.Items[0].Name != "Alpha-Proxy" {
		t.Fatalf("expected total=2, items=1 (Alpha-Proxy) on p1, got %+v", searchProxyP1)
	}

	searchProxyP2, err := svc.ListGroups(ctx, policy.ListGroupsQuery{Search: "proxy", Page: 2, PageSize: 1})
	if err != nil {
		t.Fatalf("ListGroups search=proxy p2 failed: %v", err)
	}
	if searchProxyP2.Total != 2 || len(searchProxyP2.Items) != 1 || searchProxyP2.Items[0].Name != "Delta-Proxy" {
		t.Fatalf("expected total=2, items=1 (Delta-Proxy) on p2, got %+v", searchProxyP2)
	}
}

func stringPtr(s string) *string {
	return &s
}

func TestPolicyService_PreviewGroup_InputProvider_ConsistentFacts_And_Errors(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	// 1. Error propagation: if inputProvider returns an error, PreviewGroup must return the error, not fallback.
	expectedErr := fmt.Errorf("database connection pool exhausted")
	svc.SetInputProvider(func(ctx context.Context, revID string, draft *domain.NodeGroup) (*resolver.ResolveInput, error) {
		return nil, expectedErr
	})

	patHK := "HK.*"
	_, err := svc.PreviewGroup(ctx, policy.PreviewGroupCommand{
		Name: stringPtr("Test Preview"),
		Sources: []domain.MemberSource{
			{Operation: domain.OperationAdd, Kind: domain.SourceKindRegex, Position: 0, Pattern: &patHK},
		},
	})
	if err == nil || !strings.Contains(err.Error(), "database connection pool exhausted") {
		t.Fatalf("expected inputProvider error to be propagated, got: %v", err)
	}

	// 2. Consistent facts: when inputProvider provides resolved input, PreviewGroup uses those exact nodes,
	// returning consistent candidate_count, member_count, excluded_count, and filter_counts.
	n1 := domain.Node{LogicalID: "node-hk-01", DisplayName: "HK 01", Protocol: domain.ProtocolHysteria2, Active: true}
	n2 := domain.Node{LogicalID: "node-us-02", DisplayName: "US 02", Protocol: domain.ProtocolHysteria2, Active: true}
	mockInput := resolver.ResolveInput{
		RevisionID: "rev-consistent-1",
		Nodes:      []domain.Node{n1, n2},
		DNS: resolver.DNSConfig{
			Enabled:     true,
			Nameservers: []string{"1.1.1.1"},
		},
	}
	svc.SetInputProvider(func(ctx context.Context, revID string, draft *domain.NodeGroup) (*resolver.ResolveInput, error) {
		input := mockInput
		input.Groups = []domain.NodeGroup{*draft}
		input.GroupSources = map[string][]domain.MemberSource{draft.ID: draft.Sources}
		return &input, nil
	})

	resp, err := svc.PreviewGroup(ctx, policy.PreviewGroupCommand{
		Name: stringPtr("Test HK Group"),
		Sources: []domain.MemberSource{
			{Operation: domain.OperationAdd, Kind: domain.SourceKindRegex, Position: 0, Pattern: &patHK},
		},
	})
	if err != nil {
		t.Fatalf("PreviewGroup failed: %v", err)
	}

	if resp.MemberCount != 1 || len(resp.Members) != 1 {
		t.Fatalf("expected 1 member, got member_count=%d, members=%+v", resp.MemberCount, resp.Members)
	}
	if *resp.Members[0].NodeLogicalID != n1.LogicalID {
		t.Errorf("expected member %s, got %s", n1.LogicalID, *resp.Members[0].NodeLogicalID)
	}
	if resp.CandidateCount != 2 {
		t.Errorf("expected candidate_count 2, got %d", resp.CandidateCount)
	}
	if resp.ExcludedCount != 1 {
		t.Errorf("expected excluded_count 1, got %d", resp.ExcludedCount)
	}
	if resp.FilterCounts == nil {
		t.Fatalf("expected FilterCounts to be present in response")
	}
	if resp.FilterCounts.Candidate != 2 || resp.FilterCounts.Kept != 1 || resp.FilterCounts.Excluded != 1 {
		t.Errorf("expected FilterCounts {2, 1, 1}, got %+v", resp.FilterCounts)
	}
}

// Removing an unpacked child's nodes affects direct node members, not group
// references. A broad child may remove every direct node without emptying the
// parent's recursively reachable destinations.
func TestPolicyService_PreviewGroup_RemoveGroupNodesPreservesReferences(t *testing.T) {
	for _, tc := range []struct {
		name        string
		cheapRegex  string
		wantDirect  int
		wantRemoved int
	}{
		{name: "broad cheap group", cheapRegex: ".*", wantDirect: 0, wantRemoved: 2},
		{name: "narrow cheap group", cheapRegex: "HK", wantDirect: 1, wantRemoved: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupTestDB(t)
			svc, _ := setupTestService(t, db)
			ctx := context.Background()
			cheapSources := []domain.MemberSource{{
				Operation: domain.OperationAdd, Kind: domain.SourceKindRegex, Pattern: &tc.cheapRegex,
			}}
			if tc.wantDirect == 0 {
				// A second ADD is a union; it does not narrow the preceding
				// match-all source (the reported saved-configuration shape).
				cheapSources = append(cheapSources, domain.MemberSource{
					Operation: domain.OperationAdd, Kind: domain.SourceKindFilter, Position: 1,
					FilterSpec: &domain.NodeFilterSpec{Conditions: []domain.FilterCondition{
						{Field: domain.FilterFieldDisplayName, Op: domain.FilterOpRegex, Value: "x1$"},
					}},
				})
			}
			cheap, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
				Name: "Cheap", GroupType: domain.GroupTypeSelect, Sources: cheapSources,
			})
			if err != nil {
				t.Fatal(err)
			}
			all := ".*"
			region, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
				Name: "Region", GroupType: domain.GroupTypeSelect,
				Sources: []domain.MemberSource{{
					Operation: domain.OperationAdd, Kind: domain.SourceKindRegex, Pattern: &all,
				}},
			})
			if err != nil {
				t.Fatal(err)
			}
			nodes := []domain.Node{
				{LogicalID: "node-hk-cheap", DisplayName: "HK x1", Protocol: domain.ProtocolHysteria2, Active: true},
				{LogicalID: "node-jp-premium", DisplayName: "JP x5", Protocol: domain.ProtocolHysteria2, Active: true},
			}
			svc.SetInputProvider(func(ctx context.Context, revID string, draft *domain.NodeGroup) (*resolver.ResolveInput, error) {
				return &resolver.ResolveInput{
					RevisionID: "rev-preview-group-removal",
					Nodes:      nodes,
					Groups: []domain.NodeGroup{
						{ID: cheap.ID, Name: cheap.Name, GroupType: cheap.GroupType, InheritGlobalFilter: true, Sources: cheap.Sources},
						{ID: region.ID, Name: region.Name, GroupType: region.GroupType, InheritGlobalFilter: true, Sources: region.Sources},
						*draft,
					},
				}, nil
			})
			resp, err := svc.PreviewGroup(ctx, policy.PreviewGroupCommand{
				Name: stringPtr("Select nodes"),
				Sources: []domain.MemberSource{
					{Operation: domain.OperationAdd, Kind: domain.SourceKindGroupRef, TargetGroupID: &cheap.ID},
					{Operation: domain.OperationAdd, Kind: domain.SourceKindGroupRef, TargetGroupID: &region.ID},
					{Operation: domain.OperationAdd, Kind: domain.SourceKindFilter, FilterSpec: &domain.NodeFilterSpec{
						Conditions: []domain.FilterCondition{{Field: domain.FilterFieldDisplayName, Op: domain.FilterOpNotRegex, Value: "notice"}},
					}},
					{Operation: domain.OperationRemove, Kind: domain.SourceKindGroupNodes, TargetGroupID: &cheap.ID},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			var direct, refs int
			for _, member := range resp.Members {
				switch member.Kind {
				case resolver.MemberKindNode:
					direct++
					if member.NodeLogicalID == nil || *member.NodeLogicalID != nodes[1].LogicalID {
						t.Fatalf("unexpected surviving direct member: %+v", member)
					}
				case resolver.MemberKindGroup:
					refs++
				}
			}
			if direct != tc.wantDirect || refs != 2 || resp.MemberCount != refs+direct {
				t.Fatalf("unexpected members: direct=%d refs=%d count=%d", direct, refs, resp.MemberCount)
			}
			if resp.NodeCount != 2 || resp.CandidateCount != 2 || resp.ExcludedCount != 0 {
				t.Fatalf("references must keep both destinations reachable: %+v", resp)
			}
			if resp.ExclusionSummary["group membership removed"] != tc.wantRemoved {
				t.Fatalf("expected %d direct removals, got %+v", tc.wantRemoved, resp.ExclusionSummary)
			}
			for _, diag := range resp.Diagnostics {
				if diag.Code == "empty_group" || diag.Code == "empty_routed_group" {
					t.Fatalf("reachable child references must not be diagnosed as empty: %+v", diag)
				}
			}
		})
	}
}

func TestPolicyService_PreviewGroup_Standalone_EvidenceFilterContract(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	// Ensure inputProvider is nil
	svc.SetInputProvider(nil)

	// A standalone service cannot evaluate evidence filters (like probe latency or subscription).
	// Calling PreviewGroup with probe condition on standalone service must return DomainError with Code "preview_incomplete".
	baselineProbe := domain.ProbeKindBaseline
	_, err := svc.PreviewGroup(ctx, policy.PreviewGroupCommand{
		Name: stringPtr("Evidence Filter Group"),
		Sources: []domain.MemberSource{
			{
				Operation: domain.OperationAdd,
				Kind:      domain.SourceKindFilter,
				Position:  0,
				FilterSpec: &domain.NodeFilterSpec{
					Conditions: []domain.FilterCondition{
						{Field: domain.FilterFieldProbeLatencyMS, Op: domain.FilterOpLTE, Value: "100", ProbeKind: &baselineProbe},
					},
				},
			},
		},
	})
	if err == nil {
		t.Fatalf("expected preview_incomplete error for evidence filter on standalone service, got nil")
	}
	var de *domain.DomainError
	if !errors.As(err, &de) || de.Code != "preview_incomplete" {
		t.Fatalf("expected DomainError with code 'preview_incomplete', got: %v", err)
	}
}

func TestPolicyService_ValidateGraph_SnapshotProviderUsesSnapshotInventory(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	group, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "Empty routed group",
		GroupType: domain.GroupTypeSelect,
	})
	if err != nil {
		t.Fatal(err)
	}
	rev, err := svc.CreateRevision(ctx, policy.CreateRevisionCommand{State: domain.RevisionStateActive})
	if err != nil {
		t.Fatal(err)
	}
	rule, err := svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		RevisionID:    rev.ID,
		TargetGroupID: group.ID,
		Expression:    "MATCH",
		Position:      0,
	})
	if err != nil {
		t.Fatal(err)
	}

	svc.SetSnapshotProvider(func(context.Context, string) (*resolver.ResolvedPolicySnapshot, error) {
		return &resolver.ResolvedPolicySnapshot{
			Nodes: []resolver.ResolvedNode{{LogicalID: "available-node", DisplayName: "Available node"}},
			Groups: []resolver.ResolvedGroup{{
				ID: group.ID, Name: group.Name, GroupType: group.GroupType,
				Members: []resolver.ResolvedGroupMember{}, AllNodeLogicalIDs: []string{},
			}},
		}, nil
	})

	result, err := svc.ValidateGraph(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, issue := range result.Issues {
		if issue.Code != "empty_routed_group" || issue.RuleID != rule.ID {
			continue
		}
		if strings.Contains(issue.Message, "当前有效库存为空") {
			t.Fatalf("snapshot inventory contains a node, but validation reported an empty inventory: %s", issue.Message)
		}
		return
	}
	t.Fatalf("expected empty_routed_group issue for rule %s, got %+v", rule.ID, result.Issues)
}

func TestPolicyService_ValidateGraph_WithInputProvider(t *testing.T) {
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	ctx := context.Background()

	// Set inputProvider that returns error
	svc.SetSnapshotProvider(nil)
	expectedErr := fmt.Errorf("underlying storage unavailable")
	svc.SetInputProvider(func(ctx context.Context, revID string, draft *domain.NodeGroup) (*resolver.ResolveInput, error) {
		return nil, expectedErr
	})

	_, err := svc.ValidateGraph(ctx)
	if err == nil || !strings.Contains(err.Error(), "underlying storage unavailable") {
		t.Fatalf("expected ValidateGraph to return provider error, got: %v", err)
	}
}

func TestPolicyService_AdmissionRulesRetired(t *testing.T) {
	ctx := context.Background()
	db := setupTestDB(t)
	policyRepo := sqlite.NewPolicyRepository(db)
	revRepo := sqlite.NewRevisionRepository(db)
	auditRepo := sqlite.NewAuditRepository(db)
	svc := policy.NewService(policyRepo, revRepo, sqlite.NewNodeRepository(db), auditRepo)

	// 1. Fresh DB: CreateAdmissionRule must fail immediately without creating revisions or table rows
	_, err := svc.CreateAdmissionRule(ctx, policy.CreateAdmissionRuleCommand{
		Name:       "RetiredRule",
		Expression: "country == 'US'",
		Action:     domain.RuleActionAllow,
		Position:   0,
		RequestID:  "req-adm-retired-1",
		ActorKind:  domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatalf("expected CreateAdmissionRule to fail, got nil")
	}
	domErr, ok := domain.AsDomainError(err)
	if !ok || domErr.Code != "admission_rules_retired" || domErr.Category != domain.CategoryValidation {
		t.Fatalf("expected validation error with code 'admission_rules_retired', got: %+v (%v)", domErr, err)
	}

	// Verify no revision was created
	_, revCount, err := revRepo.List(ctx, domain.RevisionFilter{})
	if err != nil {
		t.Fatalf("failed to list revisions: %v", err)
	}
	if revCount != 0 {
		t.Fatalf("expected 0 revisions after rejected CreateAdmissionRule, got %d", revCount)
	}

	// Verify no admission rule in table
	var admTableCount int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM admission_rules").Scan(&admTableCount); err != nil {
		t.Fatalf("failed to query admission_rules count: %v", err)
	}
	if admTableCount != 0 {
		t.Fatalf("expected 0 rows in admission_rules, got %d", admTableCount)
	}

	// 2. Active revision exists: CreateAdmissionRule still fails
	activeRev, err := svc.EnsureActiveRevision(ctx)
	if err != nil || activeRev == nil {
		t.Fatalf("EnsureActiveRevision failed: %v", err)
	}

	_, err = svc.CreateAdmissionRule(ctx, policy.CreateAdmissionRuleCommand{
		RevisionID: activeRev.ID,
		Name:       "RetiredRule2",
		Expression: "protocol == 'vless'",
		Action:     domain.RuleActionReject,
		Position:   0,
		RequestID:  "req-adm-retired-2",
		ActorKind:  domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatalf("expected CreateAdmissionRule with revision_id to fail, got nil")
	}
	domErr, ok = domain.AsDomainError(err)
	if !ok || domErr.Code != "admission_rules_retired" {
		t.Fatalf("expected admission_rules_retired, got %+v", domErr)
	}

	// 3. Seed a legacy admission rule directly in repository
	legacyAdm := domain.AdmissionRule{
		ID:         "legacy-adm-read-only",
		RevisionID: activeRev.ID,
		Name:       "LegacyRule",
		Expression: "country == 'HK'",
		Action:     domain.RuleActionAllow,
		Position:   0,
	}
	if err := policyRepo.CreateAdmissionRule(ctx, &legacyAdm); err != nil {
		t.Fatalf("failed to seed legacy admission rule: %v", err)
	}

	// Also seed a policy rule
	polRule, err := svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		RevisionID:    activeRev.ID,
		BuiltinTarget: "DIRECT",
		Expression:    "DOMAIN-SUFFIX,google.com",
		Position:      0,
		RequestID:     "req-pol-valid",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("failed to create policy rule: %v", err)
	}

	// ListRules returns both: legacy admission rule is read-only readable
	listRes, err := svc.ListRules(ctx, policy.ListRulesQuery{RevisionID: activeRev.ID})
	if err != nil {
		t.Fatalf("ListRules failed: %v", err)
	}
	if len(listRes.AdmissionRules) != 1 || listRes.AdmissionRules[0].ID != legacyAdm.ID {
		t.Fatalf("expected 1 legacy admission rule in list, got %+v", listRes.AdmissionRules)
	}
	if len(listRes.PolicyRules) != 1 || listRes.PolicyRules[0].ID != polRule.ID {
		t.Fatalf("expected 1 policy rule in list, got %+v", listRes.PolicyRules)
	}

	// 4. DeleteAdmissionRule must reject with admission_rules_retired (422) and preserve the rule
	err = svc.DeleteAdmissionRule(ctx, policy.DeleteRuleCommand{
		ID:        legacyAdm.ID,
		RequestID: "req-del-adm-reject",
		ActorKind: domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatalf("expected DeleteAdmissionRule to fail, got nil")
	}
	domErr, ok = domain.AsDomainError(err)
	if !ok || domErr.Code != "admission_rules_retired" || domErr.Category != domain.CategoryValidation {
		t.Fatalf("expected validation error admission_rules_retired, got %+v", err)
	}

	// 5. DeleteRule with explicit Kind: "admission" must also reject with admission_rules_retired
	err = svc.DeleteRule(ctx, policy.DeleteRuleCommand{
		ID:        legacyAdm.ID,
		Kind:      "admission",
		RequestID: "req-del-adm-kind",
		ActorKind: domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatalf("expected DeleteRule(kind=admission) to fail, got nil")
	}
	domErr, ok = domain.AsDomainError(err)
	if !ok || domErr.Code != "admission_rules_retired" || domErr.Category != domain.CategoryValidation {
		t.Fatalf("expected validation error admission_rules_retired, got %+v", err)
	}

	// 6. Generic DeleteRule with empty kind targeting legacy admission rule ID must NOT delete it
	// (Fallback from policy not-found to admission deletion is completely removed)
	err = svc.DeleteRule(ctx, policy.DeleteRuleCommand{
		ID:        legacyAdm.ID,
		Kind:      "",
		RequestID: "req-del-generic-no-fallback",
		ActorKind: domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatalf("expected generic DeleteRule on admission rule ID to fail, got nil")
	}
	domErr, ok = domain.AsDomainError(err)
	if !ok || domErr.Category != domain.CategoryNotFound || domErr.Code != "rule_not_found" {
		t.Fatalf("expected NotFound rule_not_found, got %+v (%v)", domErr, err)
	}

	// Verify legacy admission rule is STILL in table
	var admRemaining int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM admission_rules WHERE id = ?", legacyAdm.ID).Scan(&admRemaining); err != nil {
		t.Fatalf("failed to query admission_rules count: %v", err)
	}
	if admRemaining != 1 {
		t.Fatalf("expected legacy admission rule to remain in table, got count %d", admRemaining)
	}

	// 7. Generic DeleteRule with empty kind targeting policy rule ID deletes the policy rule
	err = svc.DeleteRule(ctx, policy.DeleteRuleCommand{
		ID:        polRule.ID,
		Kind:      "",
		RequestID: "req-del-pol-generic",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("expected generic DeleteRule on policy rule to succeed, got %v", err)
	}

	// Verify policy rule is gone, but legacy admission rule STILL remains
	listAfter, err := svc.ListRules(ctx, policy.ListRulesQuery{RevisionID: activeRev.ID})
	if err != nil {
		t.Fatalf("ListRules failed: %v", err)
	}
	if len(listAfter.PolicyRules) != 0 {
		t.Fatalf("expected 0 policy rules, got %d", len(listAfter.PolicyRules))
	}
	if len(listAfter.AdmissionRules) != 1 {
		t.Fatalf("expected 1 legacy admission rule to remain, got %d", len(listAfter.AdmissionRules))
	}

	// 8. DeleteRule with invalid kind returns invalid_rule_kind (CategoryValidation)
	err = svc.DeleteRule(ctx, policy.DeleteRuleCommand{
		ID:        "some-id",
		Kind:      "invalid_kind",
		RequestID: "req-del-invalid-kind",
		ActorKind: domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatalf("expected DeleteRule with invalid kind to fail, got nil")
	}
	domErr, ok = domain.AsDomainError(err)
	if !ok || domErr.Code != "invalid_rule_kind" || domErr.Category != domain.CategoryValidation {
		t.Fatalf("expected validation error invalid_rule_kind, got %+v (%v)", domErr, err)
	}
}

func TestPolicyService_CreatePolicyRule_CategorizedModeWithExistingMATCH(t *testing.T) {
	ctx := context.Background()
	db := setupTestDB(t)
	policyRepo := sqlite.NewPolicyRepository(db)
	revRepo := sqlite.NewRevisionRepository(db)
	auditRepo := sqlite.NewAuditRepository(db)
	svc := policy.NewService(policyRepo, revRepo, sqlite.NewNodeRepository(db), auditRepo)

	activeRev, err := svc.EnsureActiveRevision(ctx)
	if err != nil || activeRev == nil {
		t.Fatalf("EnsureActiveRevision failed: %v", err)
	}

	// 1. Create two categories: "Apps" (sort_order 1) and "Final" (sort_order 99)
	catApps, err := svc.CreateCategory(ctx, policy.CreateCategoryCommand{
		Name:      "Apps",
		SortOrder: 1,
	})
	if err != nil {
		t.Fatalf("CreateCategory Apps failed: %v", err)
	}

	catFinal, err := svc.CreateCategory(ctx, policy.CreateCategoryCommand{
		Name:      "Final",
		SortOrder: 99,
	})
	if err != nil {
		t.Fatalf("CreateCategory Final failed: %v", err)
	}

	// 2. Create the terminal MATCH rule in the Final category
	matchRule, err := svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		RevisionID:    activeRev.ID,
		CategoryID:    catFinal.ID,
		Category:      catFinal.Name,
		BuiltinTarget: "DIRECT",
		Expression:    "MATCH",
		Position:      0,
		RequestID:     "req-cat-match-1",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("failed to create terminal MATCH rule in Final category: %v", err)
	}
	if matchRule.ID == "" || matchRule.Expression != "MATCH" {
		t.Fatalf("unexpected match rule view: %+v", matchRule)
	}

	// The Apps category precedes Final in the persisted category-major order.
	newRule, err := svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		RevisionID:    activeRev.ID,
		CategoryID:    catApps.ID,
		Category:      catApps.Name,
		BuiltinTarget: "DIRECT",
		Expression:    "DOMAIN-SUFFIX,openai.com",
		Position:      0,
		RequestID:     "req-cat-new-rule",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("expected CreatePolicyRule in categorized mode with existing MATCH to succeed, got: %v", err)
	}
	if newRule.ID == "" || newRule.Expression != "DOMAIN-SUFFIX,openai.com" {
		t.Fatalf("unexpected new rule view: %+v", newRule)
	}

	// 4. Verify ListRules returns both rules
	listRes, err := svc.ListRules(ctx, policy.ListRulesQuery{RevisionID: activeRev.ID})
	if err != nil {
		t.Fatalf("ListRules failed: %v", err)
	}
	if len(listRes.PolicyRules) != 2 {
		t.Fatalf("expected 2 policy rules in list, got %d", len(listRes.PolicyRules))
	}

	// Resolver preserves that configured terminal position.
	res := resolver.New()
	rulesForResolve := make([]domain.PolicyRule, len(listRes.PolicyRules))
	for i, r := range listRes.PolicyRules {
		rulesForResolve[i] = domain.PolicyRule{
			ID:            r.ID,
			RevisionID:    r.RevisionID,
			CategoryID:    r.CategoryID,
			Category:      r.Category,
			BuiltinTarget: r.BuiltinTarget,
			Expression:    r.Expression,
			Position:      r.Position,
			Enabled:       r.Enabled,
		}
	}
	snap, err := res.Resolve(ctx, resolver.ResolveInput{
		PolicyRules: rulesForResolve,
	})
	if err != nil {
		t.Fatalf("resolver.Resolve failed: %v", err)
	}
	if len(snap.Rules) != 2 {
		t.Fatalf("expected 2 resolved rules, got %d", len(snap.Rules))
	}
	lastResolved := snap.Rules[len(snap.Rules)-1]
	if !lastResolved.IsTerminal || lastResolved.Expression != "MATCH" {
		t.Fatalf("expected terminal MATCH rule at end of resolved export, got: %+v", lastResolved)
	}

	// A second MATCH is also saved as configured.
	_, err = svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		RevisionID:    activeRev.ID,
		CategoryID:    catApps.ID,
		Category:      catApps.Name,
		BuiltinTarget: "DIRECT",
		Expression:    "MATCH",
		Position:      1,
		RequestID:     "req-duplicate-match",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("duplicate MATCH must save: %v", err)
	}
}

func TestPolicyService_RuleParameterValidationAndHistoricalReadback(t *testing.T) {
	ctx := context.Background()
	db := setupTestDB(t)
	policyRepo := sqlite.NewPolicyRepository(db)
	revRepo := sqlite.NewRevisionRepository(db)
	svc := policy.NewService(policyRepo, revRepo, sqlite.NewNodeRepository(db), sqlite.NewAuditRepository(db))

	group, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name:      "Rule Validation Target",
		GroupType: domain.GroupTypeSelect,
		RequestID: "req-rule-validation-group",
		ActorKind: domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("failed to create rule target group: %v", err)
	}
	active, err := svc.EnsureActiveRevision(ctx)
	if err != nil || active == nil {
		t.Fatalf("failed to create active revision: %v", err)
	}

	_, err = svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		RevisionID:    active.ID,
		TargetGroupID: group.ID,
		Expression:    "DOMAIN-SUFFIX,blocked.example,no-resolve",
		Position:      0,
		RequestID:     "req-rule-validation-create",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatal("expected DOMAIN-SUFFIX no-resolve create to be rejected")
	}
	if domErr, ok := domain.AsDomainError(err); !ok || domErr.Code != "unsupported_rule_parameter" {
		t.Fatalf("expected unsupported_rule_parameter from create, got %v", err)
	}
	createdRules, err := svc.ListRules(ctx, policy.ListRulesQuery{RevisionID: active.ID})
	if err != nil {
		t.Fatalf("failed to read rules after rejected create: %v", err)
	}
	if len(createdRules.PolicyRules) != 0 {
		t.Fatalf("rejected create persisted %d rules", len(createdRules.PolicyRules))
	}

	valid, err := svc.CreatePolicyRule(ctx, policy.CreatePolicyRuleCommand{
		RevisionID:    active.ID,
		TargetGroupID: group.ID,
		Expression:    "IP-CIDR,192.0.2.0/24,no-resolve",
		Position:      0,
		RequestID:     "req-rule-validation-ip",
		ActorKind:     domain.ActorKindAdmin,
	})
	if err != nil {
		t.Fatalf("expected legal IP no-resolve rule to save: %v", err)
	}
	if valid.Expression != "IP-CIDR,192.0.2.0/24,no-resolve" {
		t.Fatalf("unexpected saved IP expression: %q", valid.Expression)
	}

	invalidExpression := "DOMAIN-SUFFIX,changed.example,no-resolve"
	_, err = svc.UpdatePolicyRule(ctx, policy.UpdatePolicyRuleCommand{
		ID:         valid.ID,
		Expression: &invalidExpression,
		RequestID:  "req-rule-validation-update",
		ActorKind:  domain.ActorKindAdmin,
	})
	if err == nil {
		t.Fatal("expected DOMAIN-SUFFIX no-resolve update to be rejected")
	}
	if domErr, ok := domain.AsDomainError(err); !ok || domErr.Code != "unsupported_rule_parameter" {
		t.Fatalf("expected unsupported_rule_parameter from update, got %v", err)
	}

	readback, err := svc.ListRules(ctx, policy.ListRulesQuery{RevisionID: active.ID})
	if err != nil {
		t.Fatalf("failed to read saved rules: %v", err)
	}
	if len(readback.PolicyRules) != 1 || readback.PolicyRules[0].Expression != "IP-CIDR,192.0.2.0/24,no-resolve" {
		t.Fatalf("valid IP rule was not preserved after rejected update: %+v", readback.PolicyRules)
	}

	historical := &domain.PolicyRule{
		ID:            "legacy-invalid-rule",
		RevisionID:    active.ID,
		TargetGroupID: group.ID,
		Expression:    "DOMAIN-SUFFIX,legacy.example,no-resolve",
		Position:      1,
		Enabled:       true,
	}
	if err := policyRepo.CreatePolicyRule(ctx, historical); err != nil {
		t.Fatalf("failed to insert historical invalid rule fixture: %v", err)
	}

	historicalReadback, err := svc.ListRules(ctx, policy.ListRulesQuery{RevisionID: active.ID})
	if err != nil {
		t.Fatalf("failed to read historical invalid rule: %v", err)
	}
	if len(historicalReadback.PolicyRules) != 2 || historicalReadback.PolicyRules[1].Expression != historical.Expression {
		t.Fatalf("historical expression was rewritten or reordered: %+v", historicalReadback.PolicyRules)
	}

	validation, validationErr := svc.ValidateGraph(ctx)
	if validationErr == nil || validation == nil || validation.Valid {
		t.Fatalf("expected ValidateGraph to diagnose historical invalid rule, result=%+v err=%v", validation, validationErr)
	}
	if !strings.Contains(validationErr.Error(), "DOMAIN-SUFFIX rules do not support no-resolve") {
		t.Fatalf("unexpected historical validation error: %v", validationErr)
	}

	historicalAfterValidation, err := svc.ListRules(ctx, policy.ListRulesQuery{RevisionID: active.ID})
	if err != nil {
		t.Fatalf("failed to reread historical invalid rule: %v", err)
	}
	if historicalAfterValidation.PolicyRules[1].Expression != historical.Expression {
		t.Fatalf("validation rewrote historical expression: %q", historicalAfterValidation.PolicyRules[1].Expression)
	}

	// Quarantine is a safe correction path and must not require editing the stored value.
	disabled := false
	if _, err := svc.UpdatePolicyRule(ctx, policy.UpdatePolicyRuleCommand{ID: historical.ID, Enabled: &disabled}); err != nil {
		t.Fatalf("cannot quarantine historical invalid rule: %v", err)
	}
	stored, err := policyRepo.GetPolicyRule(ctx, historical.ID)
	if err != nil || stored.Enabled || stored.Expression != historical.Expression {
		t.Fatalf("quarantine rewrote historical record: %+v, %v", stored, err)
	}
	enabled := true
	if _, err := svc.UpdatePolicyRule(ctx, policy.UpdatePolicyRuleCommand{ID: historical.ID, Enabled: &enabled}); err == nil {
		t.Fatal("re-enabling historical invalid rule must fail")
	}
	if _, err := svc.UpdatePolicyRule(ctx, policy.UpdatePolicyRuleCommand{ID: historical.ID, Expression: &invalidExpression, Enabled: &disabled}); err == nil {
		t.Fatal("submitting an invalid expression must fail even when disabled")
	}
}
