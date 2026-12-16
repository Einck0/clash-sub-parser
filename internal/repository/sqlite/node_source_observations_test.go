package sqlite_test

import (
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/repository/sqlite/sqlitetest"
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestGenerationReplacementPreservesImmutableOriginsPinsAndUnknownObservation(t *testing.T) {
	ctx := context.Background()
	db, _ := setupTestDB(t)
	subID := "observation-sub"
	retentionCreateTestSubscription(t, db, subID, "Synthetic")
	now := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	retentionInsertTestFetch(t, db, "observation-fetch", subID, now, domain.FetchOutcomeSuccess)
	retentionInsertTestPayload(t, db, "observation-payload", subID, "observation-fetch", now, true)
	if _, err := db.ExecContext(ctx, `INSERT INTO nodes(logical_id,protocol,display_name,server,port,config_json,active,created_at,updated_at,connection_revision)VALUES('observation-node','ss','Renamed','192.0.2.1',8388,'{}',1,?,?,1)`, now.Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	nodeID := "observation-node"
	retentionInsertTestEntry(t, db, "observation-entry", "observation-payload", subID, "synthetic-key", "Original Raw Name", domain.EntryKindProxy, &nodeID)
	if _, err := db.ExecContext(ctx, `INSERT INTO node_connection_versions(node_logical_id,connection_revision,effective_config_json,config_fingerprint,source_entry_id,created_at)VALUES(?,1,'{}','synthetic','observation-entry',?)`, nodeID, now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO node_connection_heads(logical_id,connection_revision,updated_at)VALUES(?,1,?)`, nodeID, now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.NewNodeSourceRepository(db).Upsert(ctx, &domain.NodeSource{NodeLogicalID: nodeID, SubscriptionID: subID, LastSeenFetchID: "observation-fetch"}); err != nil {
		t.Fatal(err)
	}
	// A separate legacy entry has no verified current source. It must retain
	// only an unknown observation, never become a manual/current facts member.
	const unknownID = "unknown-observation-node"
	if _, err := db.ExecContext(ctx, `INSERT INTO nodes(logical_id,protocol,display_name,server,port,config_json,active,created_at,updated_at)VALUES(?,'ss','Unknown','192.0.2.2',8388,'{}',1,?,?)`, unknownID, now.Format(time.RFC3339), now.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	unknownNodeID := unknownID
	retentionInsertTestEntry(t, db, "unknown-observation-entry", "observation-payload", subID, "unknown-key", "Unknown Raw Name", domain.EntryKindProxy, &unknownNodeID)
	rev := &domain.ConfigurationRevision{ID: "frozen-facts-revision", State: domain.RevisionStateActive, ContentDigest: "synthetic", CreatedAt: now}
	if err := sqlite.NewRevisionRepository(db).Create(ctx, rev); err != nil {
		t.Fatal(err)
	}
	sqlitetest.AdoptSourceFixture(t, db, subID, "observation-fetch")
	facts, err := sqlite.NewConsistentFactsLoader(db).LoadConsistentFacts(ctx, rev.ID, domain.TargetSingBox, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(facts.Nodes) != 1 || facts.Nodes[0].LogicalID != nodeID || len(facts.NodePayloadEvidence[unknownID]) != 0 {
		t.Fatalf("facts must admit only the current source member: nodes=%+v", facts.Nodes)
	}
	frozen := facts.NodePayloadEvidence[nodeID]
	if len(frozen) != 1 || frozen[0].PayloadID != "observation-payload" || frozen[0].ContentDigest != "sha256:digest" {
		t.Fatalf("facts did not capture original evidence: %+v", frozen)
	}
	if err := sqlite.WithTx(ctx, db, func(ctx context.Context, tx *sql.Tx) error { return sqlite.ReplaceCurrentPayloadTx(ctx, tx, subID) }); err != nil {
		t.Fatal(err)
	}
	nodeRepo := sqlite.NewNodeRepository(db)
	node, err := nodeRepo.GetByLogicalID(ctx, nodeID)
	if err != nil {
		t.Fatal(err)
	}
	node.Server = "192.0.2.3"
	if err := nodeRepo.UpsertBatch(ctx, []domain.Node{*node}); err != nil {
		t.Fatal(err)
	}
	// A fresh applied generation keeps membership after replacement. Merely
	// deleting the payload while keeping applied_fetch would be corrupt state,
	// not proof that an old successful fetch is still current.
	if _, err := db.ExecContext(ctx, `UPDATE node_sources SET last_seen_fetch_id='replacement-fetch' WHERE subscription_id=?`, subID); err != nil {
		t.Fatal(err)
	}
	sqlitetest.AdoptSourceFixture(t, db, subID, "replacement-fetch")
	currentFacts, err := sqlite.NewConsistentFactsLoader(db).LoadConsistentFacts(ctx, rev.ID, domain.TargetSingBox, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(currentFacts.Nodes) != 1 || currentFacts.Nodes[0].ConnectionRevision != 2 || currentFacts.Nodes[0].Server != node.Server || len(currentFacts.NodePayloadEvidence[nodeID]) != 0 {
		t.Fatalf("new head must not inherit an old revision's origin: nodes=%+v evidence=%+v", currentFacts.Nodes, currentFacts.NodePayloadEvidence[nodeID])
	}
	if len(facts.NodePayloadEvidence[nodeID]) != 1 || facts.NodePayloadEvidence[nodeID][0].PayloadID != "observation-payload" || facts.NodePayloadEvidence[nodeID][0].ContentDigest != "sha256:digest" {
		t.Fatalf("previous facts changed after refresh/head update: %+v", facts.NodePayloadEvidence[nodeID])
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM subscription_payloads WHERE id='observation-payload'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("old full generation retained: %d %v", count, err)
	}
	var origin, digest, rawName, state, cause string
	if err := db.QueryRowContext(ctx, `SELECT p.origin_payload_id,e.content_digest FROM node_connection_provenance p JOIN subscription_payload_evidence e ON e.payload_id=p.origin_payload_id WHERE p.node_logical_id=? AND p.connection_revision=1`, nodeID).Scan(&origin, &digest); err != nil || origin != "observation-payload" || digest != "sha256:digest" {
		t.Fatalf("immutable origin lost: %s %s %v", origin, digest, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT raw_name FROM node_source_observations WHERE node_logical_id=?`, nodeID).Scan(&rawName); err != nil || rawName != "Original Raw Name" {
		t.Fatalf("historical matching raw name lost: %s %v", rawName, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT relation_state,cause FROM node_source_history WHERE node_logical_id=?`, unknownID).Scan(&state, &cause); err != nil || state != "unknown" || cause != "unresolved" {
		t.Fatalf("entry observation must not invent validation/removal: %s %s %v", state, cause, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM node_source_history WHERE node_logical_id=?`, nodeID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("a current source must not gain synthetic unknown history: %d %v", count, err)
	}
	// Historical ID pin operations and metadata reads work without a payload shell.
	payloads := sqlite.NewSubscriptionPayloadRepository(db)
	p, err := payloads.GetByID(ctx, "observation-payload")
	if err != nil || p == nil || !p.Pinned || len(p.BodyBlob) != 0 {
		t.Fatalf("pinned evidence lost: %v", err)
	}
	if err := payloads.Pin(ctx, p.ID, false); err != nil {
		t.Fatal(err)
	}
	var source sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT source_entry_id FROM node_connection_versions WHERE node_logical_id=? AND connection_revision=1`, nodeID).Scan(&source); err != sql.ErrNoRows {
		t.Fatalf("unleased old full configuration retained: %v", err)
	}
	// Publication may finish from previously captured complete facts after a
	// refresh prunes the version. It must persist those original bytes/origins,
	// not reload current credentials or require the full historical secret row.
	pub := &domain.Publication{ID: "frozen-after-prune", RevisionID: rev.ID, Target: domain.TargetSingBox, Content: []byte("synthetic frozen artifact"), ContentDigest: "synthetic", TokenHash: "draft:frozen-after-prune", State: domain.PublicationStateDraft, CreatedAt: now}
	pubRepo := sqlite.NewPublicationRepository(db)
	if err := pubRepo.(domain.PublicationEvidenceWriter).CreateWithEvidence(ctx, pub, frozen); err != nil {
		t.Fatalf("publication from frozen evidence after prune: %v", err)
	}
	var content string
	if err := db.QueryRowContext(ctx, `SELECT content FROM publications WHERE id=?`, pub.ID).Scan(&content); err != nil || content != string(pub.Content) {
		t.Fatalf("frozen artifact changed: %q %v", content, err)
	}
	refs, err := sqlite.NewPublicationPayloadRefRepository(db).ListPayloadIDsByPublication(ctx, pub.ID)
	if err != nil || len(refs) != 1 || refs[0] != "observation-payload" {
		t.Fatalf("frozen publication origin changed: %v %v", refs, err)
	}
}

func TestPublicationFrozenEvidenceAtomicConflictRollback(t *testing.T) {
	ctx := context.Background()
	db, _ := setupTestDB(t)
	rev := &domain.ConfigurationRevision{ID: "evidence-revision", State: domain.RevisionStateActive, ContentDigest: "synthetic", CreatedAt: domain.NowUTC()}
	if err := sqlite.NewRevisionRepository(db).Create(ctx, rev); err != nil {
		t.Fatal(err)
	}
	writer := sqlite.NewPublicationRepository(db).(domain.PublicationEvidenceWriter)
	evidence := domain.PayloadEvidence{PayloadID: "historical-id", SourceIdentity: "sub:deleted", FetchID: "old-fetch", ContentDigest: "old-digest", OriginalCreatedAt: "2026-11-10T00:00:00Z", CapturedAt: "2026-11-10T00:00:00Z", HTTPStatus: 200, EvidenceKind: "payload_origin", Quality: "observed"}
	pub := &domain.Publication{ID: "evidence-pub", RevisionID: rev.ID, Target: domain.TargetSingBox, Content: []byte("immutable synthetic bytes"), ContentDigest: "synthetic", TokenHash: "draft:synthetic", State: domain.PublicationStateDraft, CreatedAt: domain.NowUTC()}
	if err := writer.CreateWithEvidence(ctx, pub, []domain.PayloadEvidence{evidence}); err != nil {
		t.Fatal(err)
	}
	conflict := evidence
	conflict.ContentDigest = "new-digest"
	second := *pub
	second.ID = "failed-evidence-pub"
	second.TokenHash = "draft:failed"
	if err := writer.CreateWithEvidence(ctx, &second, []domain.PayloadEvidence{conflict}); err == nil {
		t.Fatal("conflicting origin must fail whole draft transaction")
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM publications WHERE id=?`, second.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed refs left successful draft: %d %v", count, err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER fail_evidence_ref BEFORE INSERT ON publication_payload_refs BEGIN SELECT RAISE(ABORT,'synthetic ref failure'); END`); err != nil {
		t.Fatal(err)
	}
	second.ID = "failed-ref-pub"
	if err := writer.CreateWithEvidence(ctx, &second, []domain.PayloadEvidence{evidence}); err == nil {
		t.Fatal("reference write error was ignored")
	}
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM publications WHERE id=?`, second.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("ref failure left a draft: %d %v", count, err)
	}
}
