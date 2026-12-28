package publication_test

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

type dummyAuditRepo struct{}

func (d *dummyAuditRepo) Record(ctx context.Context, event *domain.AuditEvent) error {
	return nil
}

func (d *dummyAuditRepo) List(ctx context.Context, filter domain.AuditFilter) ([]domain.AuditEvent, int, error) {
	return nil, 0, nil
}

func newCleanSQLiteDB(t *testing.T) *sql.DB {
	t.Helper()
	cfg := sqlite.Config{
		Path:            fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name()),
		BusyTimeout:     time.Second,
		ForeignKeys:     true,
		WALMode:         false,
		MaxOpenConns:    1,
		MaxIdleConns:    1,
		ConnMaxLifetime: 0,
	}
	db, err := sqlite.OpenAndMigrate(context.Background(), cfg)
	if err != nil {
		t.Fatalf("OpenAndMigrate error: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestPreviewManifestUsesInMemoryDataWithoutFrozenReferences(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	facts := &domain.ConsistentFacts{
		AsOf: now,
		Revision: &domain.ConfigurationRevision{
			ID:    "revision-preview-manifest",
			State: domain.RevisionStateActive,
		},
		Nodes: []domain.Node{{
			LogicalID:   "node-preview-1",
			Protocol:    domain.ProtocolSS,
			DisplayName: "Preview Node",
			Server:      "preview.example.com",
			Port:        8388,
			Active:      true,
			Credentials: domain.InboundProtocolCredential{Method: "aes-128-gcm", Password: "preview-secret"},
		}},
	}
	loader := &memoryFactsLoader{facts: facts}
	svc := publication.NewService(&mockAuditRepo{}, publication.WithConsistentFactsLoader(loader))

	preview, err := svc.Preview(ctx, publication.PreviewQuery{Target: domain.TargetSingBox})
	if err != nil {
		t.Fatalf("preview failed: %v", err)
	}
	if preview.Manifest.Target != domain.TargetSingBox || preview.Manifest.NodeCount != 1 {
		t.Fatalf("unexpected preview manifest: %+v", preview.Manifest)
	}
	if len(preview.Manifest.Included) != 1 || preview.Manifest.Included[0].NodeID != "node-preview-1" {
		t.Fatalf("preview manifest lost included node: %+v", preview.Manifest.Included)
	}
	if len(preview.Manifest.PayloadIDs) != 0 {
		t.Fatalf("preview must not create frozen payload references: %+v", preview.Manifest.PayloadIDs)
	}
	if len(preview.Content) == 0 {
		t.Fatal("preview content is empty")
	}
}

func TestLiveArtifactUsesSameSyntheticFactsAndSubscriptionLink(t *testing.T) {
	ctx := context.Background()
	linkRepo := newMemorySubscriptionLinkRepo()
	const token = "live-preview-token-1234567890"
	if err := linkRepo.Create(ctx, &domain.SubscriptionLink{
		ID:        "link-preview-live",
		Target:    domain.TargetSingBox,
		Token:     token,
		TokenHash: publication.HashToken(token),
		State:     domain.SubscriptionLinkStateActive,
	}); err != nil {
		t.Fatal(err)
	}
	facts := &domain.ConsistentFacts{
		AsOf:     time.Now().UTC(),
		Revision: &domain.ConfigurationRevision{ID: "revision-live", State: domain.RevisionStateActive},
		Nodes: []domain.Node{{
			LogicalID:   "node-live-1",
			Protocol:    domain.ProtocolSS,
			DisplayName: "Live Node",
			Server:      "live.example.com",
			Port:        8388,
			Active:      true,
			Credentials: domain.InboundProtocolCredential{Method: "aes-128-gcm", Password: "live-secret"},
		}},
	}
	svc := publication.NewService(&mockAuditRepo{}, publication.WithSubscriptionLinkRepository(linkRepo), publication.WithConsistentFactsLoader(&memoryFactsLoader{facts: facts}))

	artifact, err := svc.GenerateLiveArtifact(ctx, "link-preview-live", token)
	if err != nil {
		t.Fatalf("live artifact failed: %v", err)
	}
	if artifact.Target != domain.TargetSingBox || len(artifact.Content) == 0 {
		t.Fatalf("unexpected live artifact: %+v", artifact)
	}
	if artifact.Manifest == nil || artifact.Manifest.NodeCount != 1 || len(artifact.Manifest.Included) != 1 {
		t.Fatalf("live artifact lost manifest data: %+v", artifact.Manifest)
	}
	if len(artifact.ExcludedNodes) != 0 {
		t.Fatalf("unexpected excluded nodes: %+v", artifact.ExcludedNodes)
	}
}
