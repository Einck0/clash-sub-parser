package inventory_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/fetch"
	"clash-sub-parser/internal/repository/sqlite"
)

type readbackFailingNodeRepository struct {
	domain.NodeRepository
	failReadModel bool
	err           error
}

func (r *readbackFailingNodeRepository) GetReadModel(ctx context.Context, logicalID, policyRevisionID string) (*domain.NodeReadModel, error) {
	if r.failReadModel {
		return nil, r.err
	}
	return r.NodeRepository.GetReadModel(ctx, logicalID, policyRevisionID)
}

func TestConnectionEditPreservesSharedSourceFactsAndMemberships(t *testing.T) {
	ctx := context.Background()
	db, subs, fetches, nodes, sources := setupTestEnv(t)
	fetcher := newMockFetcher()
	now := domain.NowUTC()
	for _, fixture := range []struct {
		id, prefix, raw string
	}{
		{"source-a", "A ", "First"}, {"source-b", "B ", "Second"},
	} {
		url := "https://" + fixture.id + ".example/feed"
		fetcher.setResponse(url, &fetch.Response{StatusCode: 200, Body: []byte(strings.Replace(clashYAMLSharedNode, "Shared Node Alpha", fixture.raw, 1)), ContentDigest: fixture.id + "-initial"})
		if err := subs.Create(ctx, &domain.Subscription{ID: fixture.id, Name: fixture.id, SourceURLSecretRef: url, Prefix: fixture.prefix, Enabled: true, Revision: fixture.id, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	inv := inventory.NewService(db, subs, fetches, nodes, sources, fetcher)
	for _, id := range []string{"source-a", "source-b"} {
		if _, err := inv.ReconcileSubscription(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	list, err := nodes.ListAll(ctx, domain.NodeFilter{})
	if err != nil || len(list) != 1 {
		t.Fatalf("shared node setup: nodes=%+v err=%v", list, err)
	}
	node := list[0]
	originalRevision := node.ConnectionRevision
	var headRevision int64
	if err := db.QueryRowContext(ctx, `SELECT connection_revision FROM node_connection_heads WHERE logical_id=?`, node.LogicalID).Scan(&headRevision); err != nil || headRevision != originalRevision {
		t.Fatalf("head revision=%d node revision=%d err=%v", headRevision, originalRevision, err)
	}
	var versionCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM node_connection_versions WHERE node_logical_id=?`, node.LogicalID).Scan(&versionCount); err != nil {
		t.Fatal(err)
	}
	beforeMemberships, err := sources.ListByNode(ctx, node.LogicalID)
	if err != nil || len(beforeMemberships) != 2 {
		t.Fatalf("memberships before edit=%+v err=%v", beforeMemberships, err)
	}
	originalSourceKeys := map[string]string{}
	for _, sourceID := range []string{"source-a", "source-b"} {
		var raw, sourceKey string
		if err := db.QueryRowContext(ctx, `SELECT raw_name, source_key FROM subscription_entries WHERE subscription_id=? AND node_logical_id=? ORDER BY rowid DESC LIMIT 1`, sourceID, node.LogicalID).Scan(&raw, &sourceKey); err != nil {
			t.Fatal(err)
		}
		wantRaw := "First"
		if sourceID == "source-b" {
			wantRaw = "Second"
		}
		if raw != wantRaw || !strings.HasSuffix(sourceKey, "|"+wantRaw) {
			t.Fatalf("source facts %s: raw=%q key=%q", sourceID, raw, sourceKey)
		}
		originalSourceKeys[sourceID] = sourceKey
	}
	var entryID string
	if err := db.QueryRowContext(ctx, `SELECT id FROM subscription_entries WHERE subscription_id='source-a' AND node_logical_id=? ORDER BY rowid DESC LIMIT 1`, node.LogicalID).Scan(&entryID); err != nil {
		t.Fatal(err)
	}
	kind := domain.EntryKindProxy
	if _, err := inv.OverrideEntryKind(ctx, entryID, &kind, "retain classification", "fixture"); err != nil {
		t.Fatal(err)
	}
	name := "My chosen name"
	revision := originalRevision
	if _, err := inv.UpdateNodeConnection(ctx, inventory.UpdateNodeConnectionCommand{LogicalID: node.LogicalID, Patch: inventory.NodePatchRequest{DisplayName: &name, ExpectedConnectionRevision: &revision, ExpectedDisplayName: &node.DisplayName}}); err != nil {
		t.Fatal(err)
	}
	updated, err := nodes.GetByLogicalID(ctx, node.LogicalID)
	if err != nil || updated.DisplayName != name || updated.ConnectionRevision != originalRevision {
		t.Fatalf("edited node=%+v err=%v", updated, err)
	}
	var editedHead int64
	if err := db.QueryRowContext(ctx, `SELECT connection_revision FROM node_connection_heads WHERE logical_id=?`, node.LogicalID).Scan(&editedHead); err != nil || editedHead != headRevision {
		t.Fatalf("rename changed head=%d original=%d err=%v", editedHead, headRevision, err)
	}
	var override string
	if err := db.QueryRowContext(ctx, `SELECT override_value_json FROM node_overrides WHERE node_logical_id=? AND field_path='display_name'`, node.LogicalID).Scan(&override); err != nil || override != `"My chosen name"` {
		t.Fatalf("display override=%q err=%v", override, err)
	}
	if got, err := sources.ListByNode(ctx, node.LogicalID); err != nil || !reflect.DeepEqual(got, beforeMemberships) {
		t.Fatalf("memberships after edit=%+v err=%v want=%+v", got, err, beforeMemberships)
	}
	for _, id := range []string{"source-a", "source-b"} {
		url := "https://" + id + ".example/feed"
		fetcher.setResponse(url, &fetch.Response{StatusCode: 200, Body: []byte(strings.Replace(clashYAMLSharedNode, "Shared Node Alpha", map[string]string{"source-a": "First", "source-b": "Second"}[id], 1)), ContentDigest: id + "-refresh"})
		if _, err := inv.ReconcileSubscription(ctx, id); err != nil {
			t.Fatal(err)
		}
		var raw, sourceKey, kind, anchor string
		if err := db.QueryRowContext(ctx, `SELECT raw_name, source_key, COALESCE(user_kind_override,''), COALESCE(override_anchor,'') FROM subscription_entries WHERE subscription_id=? AND node_logical_id=? ORDER BY rowid DESC LIMIT 1`, id, node.LogicalID).Scan(&raw, &sourceKey, &kind, &anchor); err != nil {
			t.Fatal(err)
		}
		wantRaw := map[string]string{"source-a": "First", "source-b": "Second"}[id]
		if raw != wantRaw || sourceKey != originalSourceKeys[id] || (id == "source-a" && (kind != "proxy" || anchor != sourceKey)) {
			t.Fatalf("refresh changed source %s facts: raw=%q key=%q kind=%q anchor=%q", id, raw, sourceKey, kind, anchor)
		}
		updated, err := nodes.GetByLogicalID(ctx, node.LogicalID)
		if err != nil || updated.DisplayName != name || updated.ConnectionRevision != originalRevision {
			t.Fatalf("refresh changed effective node: %+v err=%v", updated, err)
		}
	}
	beforeDelete, err := sources.ListByNode(ctx, node.LogicalID)
	if err != nil || len(beforeDelete) != 2 {
		t.Fatalf("memberships before deletion=%+v err=%v", beforeDelete, err)
	}
	beforeDeleteIDs := map[string]bool{}
	for _, membership := range beforeDelete {
		beforeDeleteIDs[membership.SubscriptionID] = true
	}
	if !beforeDeleteIDs["source-a"] || !beforeDeleteIDs["source-b"] {
		t.Fatalf("memberships before deletion changed owners=%+v", beforeDelete)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM node_overrides WHERE node_logical_id=? AND field_path='display_name'`, node.LogicalID); err != nil {
		t.Fatal(err)
	}
	if err := subs.Delete(ctx, "source-a"); err != nil {
		t.Fatal(err)
	}
	remaining, err := sources.ListByNode(ctx, node.LogicalID)
	if err != nil || len(remaining) != 1 || remaining[0].SubscriptionID != "source-b" {
		t.Fatalf("source deletion memberships=%+v err=%v", remaining, err)
	}
	var raw string
	if err := db.QueryRowContext(ctx, `SELECT raw_name FROM subscription_entries WHERE subscription_id='source-b' AND node_logical_id=? ORDER BY rowid DESC LIMIT 1`, node.LogicalID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if raw != "Second" {
		t.Fatalf("remaining source raw name=%q", raw)
	}
	final, err := nodes.GetByLogicalID(ctx, node.LogicalID)
	if err != nil || final.DisplayName != "B Second" || final.ConnectionRevision != originalRevision {
		t.Fatalf("remaining source effective node=%+v err=%v", final, err)
	}
	var finalHead int64
	if err := db.QueryRowContext(ctx, `SELECT connection_revision FROM node_connection_heads WHERE logical_id=?`, node.LogicalID).Scan(&finalHead); err != nil || finalHead != headRevision {
		t.Fatalf("source deletion changed head=%d original=%d err=%v", finalHead, headRevision, err)
	}
	var finalVersions int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM node_connection_versions WHERE node_logical_id=?`, node.LogicalID).Scan(&finalVersions); err != nil || finalVersions != versionCount {
		t.Fatalf("connection versions after source deletion=%d err=%v want=%d", finalVersions, err, versionCount)
	}
}

func TestConnectionEditCommittedReadbackFailureIsMarkedAfterCommit(t *testing.T) {
	ctx := context.Background()
	db, subs, fetches, baseNodes, sources := setupTestEnv(t)
	base := sqlite.NewNodeRepository(db)
	if err := baseNodes.UpsertBatch(ctx, []domain.Node{{LogicalID: "readback-node", DisplayName: "Before", Protocol: domain.ProtocolSS, Server: "192.0.2.10", Port: 8388, Active: true}}); err != nil {
		t.Fatal(err)
	}
	original, err := base.GetByLogicalID(ctx, "readback-node")
	if err != nil {
		t.Fatal(err)
	}
	var auditBefore int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE action='node.connection.update'`).Scan(&auditBefore); err != nil {
		t.Fatal(err)
	}
	readbackErr := errors.New("sensitive sentinel: database password and internal details")
	failing := &readbackFailingNodeRepository{NodeRepository: base, failReadModel: true, err: readbackErr}
	inv := inventory.NewService(db, subs, fetches, failing, sources, nil)
	name := "Committed name"
	result, err := inv.UpdateNodeConnection(ctx, inventory.UpdateNodeConnectionCommand{LogicalID: original.LogicalID, Patch: inventory.NodePatchRequest{DisplayName: &name, ExpectedConnectionRevision: &original.ConnectionRevision, ExpectedDisplayName: &original.DisplayName}})
	var domainErr *domain.DomainError
	if result != nil || !errors.As(err, &domainErr) || domainErr.Category != domain.CategoryInternal || domainErr.Code != "node_connection_committed_readback_failed" {
		t.Fatalf("readback result=%+v err=%T %v", result, err, err)
	}
	if domainErr.Message != "Connection saved, but node details could not be read; reload node details" || len(domainErr.Details) != 0 || strings.Contains(domainErr.Error(), "sensitive sentinel") {
		t.Fatalf("unsafe readback error=%v", domainErr)
	}
	var auditAfter int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE action='node.connection.update'`).Scan(&auditAfter); err != nil || auditAfter != auditBefore+1 {
		t.Fatalf("committed edit audit count=%d before=%d err=%v", auditAfter, auditBefore, err)
	}
	committed, err := base.GetByLogicalID(ctx, original.LogicalID)
	if err != nil || committed.DisplayName != name || committed.ConnectionRevision != original.ConnectionRevision {
		t.Fatalf("committed readback state=%+v err=%v", committed, err)
	}
	failing.failReadModel = false
	detail, err := inv.GetNodeDetail(ctx, original.LogicalID)
	if err != nil || detail == nil || detail.Node.DisplayName != name {
		t.Fatalf("normal follow-up read detail=%+v err=%v", detail, err)
	}
	server := "192.0.2.11"
	currentRevision := committed.ConnectionRevision
	failing.failReadModel = true
	_, err = inv.UpdateNodeConnection(ctx, inventory.UpdateNodeConnectionCommand{LogicalID: original.LogicalID, Patch: inventory.NodePatchRequest{Server: &server, ExpectedConnectionRevision: &currentRevision, ExpectedDisplayName: &name}})
	var editErr *domain.DomainError
	if !errors.As(err, &editErr) || editErr.Code != "node_connection_committed_readback_failed" || editErr.Message != "Connection saved, but node details could not be read; reload node details" || len(editErr.Details) != 0 {
		t.Fatalf("connection edit readback error=%T %v", err, err)
	}
	final, err := base.GetByLogicalID(ctx, original.LogicalID)
	if err != nil || final.Server != server || final.ConnectionRevision != original.ConnectionRevision+1 {
		t.Fatalf("real connection edit state=%+v err=%v", final, err)
	}
}

func TestConnectionEditRollbackDoesNotUseCommittedReadbackMarker(t *testing.T) {
	ctx := context.Background()
	db, subs, fetches, nodes, sources := setupTestEnv(t)
	if err := nodes.UpsertBatch(ctx, []domain.Node{{LogicalID: "rollback-node", DisplayName: "Before", Protocol: domain.ProtocolSS, Server: "192.0.2.20", Port: 8388, Active: true}}); err != nil {
		t.Fatal(err)
	}
	before, err := nodes.GetByLogicalID(ctx, "rollback-node")
	if err != nil {
		t.Fatal(err)
	}
	var versionsBefore, overridesBefore int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM node_connection_versions WHERE node_logical_id=?`, before.LogicalID).Scan(&versionsBefore); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM node_overrides WHERE node_logical_id=?`, before.LogicalID).Scan(&overridesBefore); err != nil {
		t.Fatal(err)
	}
	inv := inventory.NewService(db, subs, fetches, nodes, sources, nil)
	staleName := "Not current"
	server := "192.0.2.21"
	if _, err := inv.UpdateNodeConnection(ctx, inventory.UpdateNodeConnectionCommand{LogicalID: before.LogicalID, Patch: inventory.NodePatchRequest{Server: &server, ExpectedDisplayName: &staleName}}); err == nil {
		t.Fatal("stale connection edit unexpectedly succeeded")
	} else {
		var conflict *domain.DomainError
		if !errors.As(err, &conflict) || conflict.Code != "node_connection_conflict" || conflict.Code == "node_connection_committed_readback_failed" {
			t.Fatalf("stale guard error=%T %v", err, err)
		}
	}
	unchanged, err := nodes.GetByLogicalID(ctx, before.LogicalID)
	if err != nil || unchanged.DisplayName != before.DisplayName || unchanged.Server != before.Server || unchanged.ConnectionRevision != before.ConnectionRevision {
		t.Fatalf("stale guard mutated node before=%+v after=%+v err=%v", before, unchanged, err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER rollback_node_write BEFORE UPDATE OF display_name ON nodes BEGIN SELECT RAISE(ABORT, 'fixture rollback'); END`); err != nil {
		t.Fatal(err)
	}
	inv = inventory.NewService(db, subs, fetches, nodes, sources, nil)
	name := "Should roll back"
	_, err = inv.UpdateNodeConnection(ctx, inventory.UpdateNodeConnectionCommand{LogicalID: before.LogicalID, Patch: inventory.NodePatchRequest{DisplayName: &name, ExpectedConnectionRevision: &before.ConnectionRevision, ExpectedDisplayName: &before.DisplayName}})
	if err == nil {
		t.Fatal("expected transaction failure")
	}
	var rollbackDomainErr *domain.DomainError
	if errors.As(err, &rollbackDomainErr) && rollbackDomainErr.Code == "node_connection_committed_readback_failed" {
		t.Fatal("rollback was marked as committed readback failure")
	}
	after, err := nodes.GetByLogicalID(ctx, before.LogicalID)
	if err != nil || after.DisplayName != before.DisplayName || after.Server != before.Server || after.ConnectionRevision != before.ConnectionRevision {
		t.Fatalf("rollback mutated node before=%+v after=%+v err=%v", before, after, err)
	}
	var versionsAfter, overridesAfter int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM node_connection_versions WHERE node_logical_id=?`, before.LogicalID).Scan(&versionsAfter)
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM node_overrides WHERE node_logical_id=?`, before.LogicalID).Scan(&overridesAfter)
	if versionsAfter != versionsBefore || overridesAfter != overridesBefore {
		t.Fatalf("rollback changed versions/overrides: %d/%d -> %d/%d", versionsBefore, overridesBefore, versionsAfter, overridesAfter)
	}
}
