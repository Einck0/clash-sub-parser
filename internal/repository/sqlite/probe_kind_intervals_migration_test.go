package sqlite_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/migrations"
)

func TestProbeKindIntervalsUpgrade39AndReopen(t *testing.T) {
	ctx := context.Background()
	cfg := sqlite.DefaultConfig(filepath.Join(t.TempDir(), "kind-cycles.db"))
	db, err := sqlite.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	runner := sqlite.NewMigrationRunner(db, migrations.FS)
	if err := runner.RunUpTo(ctx, 39); err != nil {
		t.Fatal(err)
	}
	stamp := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	if _, err := db.ExecContext(ctx, `UPDATE probe_schedules SET enabled=1,interval_seconds=7200,kinds='["geo","ip_risk"]',next_due_at=?,generation=8,updated_at=? WHERE id=1`, stamp.Format(time.RFC3339), stamp.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if err := runner.RunUpTo(ctx, 40); err != nil {
		t.Fatal(err)
	}
	repo := sqlite.NewProbeScheduleRepository(db)
	loaded, err := repo.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Enabled || loaded.Generation != 8 || len(loaded.Kinds) != 2 || loaded.Kinds[0] != domain.ProbeKindGeo || loaded.Kinds[1] != domain.ProbeKindIPRisk || loaded.NextDueAt == nil || !loaded.NextDueAt.Equal(stamp) || !loaded.UpdatedAt.Equal(stamp) {
		t.Fatalf("migration changed existing schedule fields: %+v", loaded)
	}
	for kind := range domain.DefaultProbeKindIntervals() {
		if loaded.KindIntervalsSeconds[kind] != 7200 {
			t.Fatalf("migration lost old configured interval for %s: %v", kind, loaded.KindIntervalsSeconds)
		}
	}
	loaded.KindIntervalsSeconds[domain.ProbeKindGeo] = 172800
	loaded.KindIntervalsSeconds[domain.ProbeKindIPRisk] = 86400
	if err := repo.Update(ctx, loaded); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := sqlite.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := sqlite.NewMigrationRunner(reopened, migrations.FS).RunUpTo(ctx, 40); err != nil {
		t.Fatal(err)
	}
	reloaded, err := sqlite.NewProbeScheduleRepository(reopened).Get(ctx)
	if err != nil || reloaded.KindIntervalsSeconds[domain.ProbeKindGeo] != 172800 || reloaded.KindIntervalsSeconds[domain.ProbeKindIPRisk] != 86400 || reloaded.KindIntervalsSeconds[domain.ProbeKindSpeed] != 7200 {
		t.Fatalf("reopen lost independent intervals: schedule=%+v err=%v", reloaded, err)
	}
}
