package sqlite_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/migrations"
)

func TestCurrentAttemptUpgradeSealed35AndReopen(t *testing.T) {
	ctx := context.Background()
	cfg := sqlite.DefaultConfig(filepath.Join(t.TempDir(), "attempt-upgrade.db"))
	db, err := sqlite.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.NewMigrationRunner(db, migrations.FS).RunUpTo(ctx, 35); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	for _, id := range []string{"legacy-attempt", "legacy-time"} {
		if err := sqlite.NewNodeRepository(db).UpsertBatch(ctx, []domain.Node{{LogicalID: id, DisplayName: id, Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 8388, Active: true, CreatedAt: base, UpdatedAt: base}}); err != nil {
			t.Fatal(err)
		}
	}
	// Use the actual historical columns, never a current-schema write adapter.
	if _, err := db.ExecContext(ctx, `INSERT INTO probe_runs(id,idempotency_key,actor_scope,config_revision,state,deadline_at,created_at,updated_at) VALUES('legacy-run','legacy-run','test','','succeeded',?,?,?)`, base.Add(time.Hour).Format(time.RFC3339), base.Format(time.RFC3339), base.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	evidence := map[string]string{}
	for _, fixture := range []struct {
		id, node      string
		start, finish time.Time
		attempt       bool
	}{
		{"older-start-late-finish", "legacy-attempt", base.Add(100*time.Millisecond + time.Nanosecond), base.Add(3 * time.Second), true},
		{"newer-start-early-finish", "legacy-attempt", base.Add(100*time.Millisecond + 2*time.Nanosecond), base.Add(2 * time.Second), true},
		{"whole-second", "legacy-time", time.Time{}, base, false},
		{"fractional-second", "legacy-time", time.Time{}, base.Add(time.Nanosecond), false},
	} {
		obs := domain.ProbeObservation{}
		if fixture.attempt {
			obs.Attempt = &domain.ProbeAttemptEvidence{Executed: true, Category: "success", StartedAt: fixture.start, FinishedAt: fixture.finish}
			obs.SyncEvidenceData()
		}
		evidence[fixture.id] = obs.EvidenceData
		if _, err := db.ExecContext(ctx, `INSERT INTO probe_observations(id,probe_run_id,node_logical_id,kind,verdict,observed_at,connection_revision,evidence_data) VALUES(?,'legacy-run',?,'baseline','available',?,1,?)`, fixture.id, fixture.node, fixture.finish.Format(time.RFC3339Nano), obs.EvidenceData); err != nil {
			t.Fatal(err)
		}
	}
	if err := sqlite.CheckSubscriptionStorageReady(ctx, db); err != nil {
		t.Fatalf("fixture is not a sealed ready schema 35: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	verify := func(db *sql.DB) {
		t.Helper()
		if err := sqlite.CheckSubscriptionStorageReady(ctx, db); err != nil {
			t.Fatal(err)
		}
		version, err := sqlite.NewMigrationRunner(db, migrations.FS).LatestVersion(ctx)
		if err != nil || version != 42 {
			t.Fatalf("version=%d err=%v", version, err)
		}
		repo := sqlite.NewProbeObservationRepository(db)
		latest, err := repo.ListLatestByNodes(ctx, []string{"legacy-attempt", "legacy-time"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if latest["legacy-attempt"][domain.ProbeKindBaseline].ID != "newer-start-early-finish" || latest["legacy-time"][domain.ProbeKindBaseline].ID != "fractional-second" {
			t.Fatalf("legacy nanosecond/whole-second ranking lost: %+v", latest)
		}
		var count int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM probe_observations`).Scan(&count); err != nil || count != len(evidence) {
			t.Fatalf("migration lost observations: count=%d err=%v", count, err)
		}
		for id, want := range evidence {
			var got string
			if err := db.QueryRowContext(ctx, `SELECT evidence_data FROM probe_observations WHERE id=?`, id).Scan(&got); err != nil || got != want {
				t.Fatalf("migration changed immutable evidence for %s: %q != %q err=%v", id, got, want, err)
			}
		}
		var stamp string
		if err := db.QueryRowContext(ctx, `SELECT created_at FROM probe_runs WHERE id='legacy-run'`).Scan(&stamp); err != nil || stamp != "2026-11-01T12:00:00.000000000Z" {
			t.Fatalf("legacy run timestamp not canonical: %s err=%v", stamp, err)
		}
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&count); err != nil || count != 0 {
			t.Fatalf("FK violations=%d err=%v", count, err)
		}
	}
	for _, stage := range []string{"upgrade", "reopen"} {
		upgraded, err := sqlite.OpenAndMigrate(ctx, cfg)
		if err != nil {
			t.Fatalf("%s sealed database: %v", stage, err)
		}
		verify(upgraded)
		if err := upgraded.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
