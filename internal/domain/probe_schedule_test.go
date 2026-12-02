package domain_test

import (
	"encoding/json"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

func TestProbeScheduleDefaultsAndValidation(t *testing.T) {
	def := domain.DefaultProbeSchedule()
	if def.Enabled {
		t.Fatal("expected default schedule to be disabled")
	}
	for kind := range domain.DefaultProbeKindIntervals() {
		if def.IntervalFor(kind) != 24*time.Hour || def.KindIntervalsSeconds[kind] != 86400 {
			t.Fatalf("expected %s default 86400s, got %v", kind, def.KindIntervalsSeconds)
		}
	}
	if len(def.KindIntervalsSeconds) != 6 {
		t.Fatalf("expected all six default intervals, got %v", def.KindIntervalsSeconds)
	}
	if len(def.Kinds) != 1 || def.Kinds[0] != domain.ProbeKindBaseline {
		t.Fatalf("expected default kind baseline, got %+v", def.Kinds)
	}
	if err := def.Validate(); err != nil {
		t.Fatalf("default schedule should be valid: %v", err)
	}

	tests := []struct {
		name      string
		schedule  domain.ProbeSchedule
		wantError bool
	}{
		{
			name:     "omitted intervals use independent day defaults",
			schedule: domain.ProbeSchedule{Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}},
		},
		{
			name:      "zero is not omission",
			schedule:  domain.ProbeSchedule{Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, KindIntervalsSeconds: map[domain.ProbeKind]int{domain.ProbeKindAI: 0}},
			wantError: true,
		},
		{
			name:      "unknown interval kind",
			schedule:  domain.ProbeSchedule{Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, KindIntervalsSeconds: map[domain.ProbeKind]int{"unknown": 86400}},
			wantError: true,
		},
		{
			name:     "inclusive bounds on different kinds",
			schedule: domain.ProbeSchedule{Kinds: []domain.ProbeKind{domain.ProbeKindBaseline}, KindIntervalsSeconds: map[domain.ProbeKind]int{domain.ProbeKindBaseline: 60, domain.ProbeKindIPRisk: 604800}},
		},
		{
			name: "valid custom schedule",
			schedule: domain.ProbeSchedule{
				Enabled:              true,
				KindIntervalsSeconds: map[domain.ProbeKind]int{domain.ProbeKindBaseline: 900},
				Kinds:                []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindGeo},
			},
			wantError: false,
		},
		{
			name: "interval too short (< 60s)",
			schedule: domain.ProbeSchedule{
				KindIntervalsSeconds: map[domain.ProbeKind]int{domain.ProbeKindBaseline: 30},
				Kinds:                []domain.ProbeKind{domain.ProbeKindBaseline},
			},
			wantError: true,
		},
		{
			name: "interval too long (> 7 days)",
			schedule: domain.ProbeSchedule{
				KindIntervalsSeconds: map[domain.ProbeKind]int{domain.ProbeKindBaseline: 700000},
				Kinds:                []domain.ProbeKind{domain.ProbeKindBaseline},
			},
			wantError: true,
		},
		{
			name: "empty kinds",
			schedule: domain.ProbeSchedule{
				Kinds: []domain.ProbeKind{},
			},
			wantError: true,
		},
		{
			name: "invalid kind",
			schedule: domain.ProbeSchedule{
				Kinds: []domain.ProbeKind{"invalid_kind"},
			},
			wantError: true,
		},
		{
			name: "duplicate kind",
			schedule: domain.ProbeSchedule{
				Kinds: []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindBaseline},
			},
			wantError: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.schedule.Validate()
			if tc.wantError && err == nil {
				t.Errorf("expected error, got nil")
			}
			if !tc.wantError && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func TestProbeScheduleOmittedKindDefaultsAndCopy(t *testing.T) {
	schedule := domain.ProbeSchedule{KindIntervalsSeconds: map[domain.ProbeKind]int{domain.ProbeKindBaseline: 172800}}
	if schedule.IntervalFor(domain.ProbeKindBaseline) != 48*time.Hour {
		t.Fatal("configured cycle not applied")
	}
	for kind := range domain.DefaultProbeKindIntervals() {
		if kind != domain.ProbeKindBaseline && schedule.IntervalFor(kind) != 24*time.Hour {
			t.Fatalf("omitted kind %s did not default to one day", kind)
		}
	}
	copy := schedule.CompleteIntervals()
	copy[domain.ProbeKindBaseline] = 60
	if schedule.KindIntervalsSeconds[domain.ProbeKindBaseline] != 172800 || len(schedule.KindIntervalsSeconds) != 1 || len(copy) != 6 {
		t.Fatal("completing a configuration mutated its source")
	}
}

func TestProbeBatchStateLifecycle(t *testing.T) {
	batch := domain.ProbeBatch{
		ID:         "0191e4a0-0000-7000-8000-000000000001",
		WindowAt:   domain.NowUTC(),
		Generation: 1,
		State:      domain.ProbeBatchStatePending,
	}

	// Pending -> Running: valid
	if !batch.CanTransitionTo(domain.ProbeBatchStateRunning) {
		t.Fatal("expected pending -> running to be valid")
	}
	if err := batch.TransitionTo(domain.ProbeBatchStateRunning); err != nil {
		t.Fatalf("unexpected transition error: %v", err)
	}

	// Running -> Succeeded: valid
	if !batch.CanTransitionTo(domain.ProbeBatchStateSucceeded) {
		t.Fatal("expected running -> succeeded to be valid")
	}
	if err := batch.TransitionTo(domain.ProbeBatchStateSucceeded); err != nil {
		t.Fatalf("unexpected transition error: %v", err)
	}

	// Succeeded is terminal -> cannot transition to Running or Failed
	if !batch.State.IsTerminal() {
		t.Fatal("expected succeeded state to be terminal")
	}
	if batch.CanTransitionTo(domain.ProbeBatchStateRunning) {
		t.Fatal("expected transition from terminal state to be rejected")
	}
	if err := batch.TransitionTo(domain.ProbeBatchStateRunning); err == nil {
		t.Fatal("expected conflict error when transitioning from terminal state")
	}
}

func TestProbeScheduleJSONRoundtrip(t *testing.T) {
	due := domain.NowUTC().Add(time.Hour)
	schedule := domain.ProbeSchedule{
		Enabled:              true,
		KindIntervalsSeconds: map[domain.ProbeKind]int{domain.ProbeKindBaseline: 1800, domain.ProbeKindSpeed: 86400},
		Kinds:                []domain.ProbeKind{domain.ProbeKindBaseline, domain.ProbeKindSpeed},
		NextDueAt:            &due,
		Generation:           3,
		UpdatedAt:            domain.NowUTC(),
	}

	data, err := json.Marshal(schedule)
	if err != nil {
		t.Fatalf("failed to marshal schedule: %v", err)
	}

	var decoded domain.ProbeSchedule
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("failed to unmarshal schedule: %v", err)
	}

	if decoded.Enabled != schedule.Enabled ||
		decoded.IntervalFor(domain.ProbeKindBaseline) != schedule.IntervalFor(domain.ProbeKindBaseline) ||
		decoded.IntervalFor(domain.ProbeKindSpeed) != schedule.IntervalFor(domain.ProbeKindSpeed) ||
		len(decoded.Kinds) != 2 ||
		decoded.Generation != schedule.Generation {
		t.Fatalf("decoded schedule mismatch: %+v vs %+v", decoded, schedule)
	}
}
