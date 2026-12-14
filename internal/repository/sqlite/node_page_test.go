package sqlite

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

func TestNodePagesTieBreakAndMatchPolicyScope(t *testing.T) {
	db := setupNodeProjectionDB(t)
	ctx := context.Background()
	repo := NewNodeRepository(db)
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	var seed []domain.Node
	for _, id := range []string{"z", "b", "a"} {
		seed = append(seed, domain.Node{LogicalID: id, DisplayName: "same", Protocol: domain.ProtocolSS, Server: "192.0.2.1", Port: 443, Active: true, CreatedAt: now, UpdatedAt: now})
	}
	if err := repo.UpsertBatch(ctx, seed); err != nil {
		t.Fatal(err)
	}
	for _, order := range []string{"", "display_name"} {
		filter := domain.NodeFilter{SortBy: order, SortOrder: "desc", Pagination: domain.Pagination{Page: 1, PageSize: 2}}
		for i, want := range []string{"a", "z", ""} {
			filter.Pagination.Page = i + 1
			if want == "" {
				filter.Pagination.Page = int(^uint(0) >> 1)
			}
			page, total, err := repo.List(ctx, filter)
			models, viewTotal, viewErr := repo.ListReadModel(ctx, filter)
			if err != nil || viewErr != nil || total != 3 || viewTotal != 3 || len(page) != len(models) {
				t.Fatalf("page=%d totals=%d/%d err=%v/%v", filter.Pagination.Page, total, viewTotal, err, viewErr)
			}
			if want == "" {
				if len(page) != 0 {
					t.Fatal("overflow page wrapped to first page")
				}
				continue
			}
			if len(page) == 0 || page[0].LogicalID != want || models[0].Node.LogicalID != want {
				t.Fatalf("order=%s page=%d expected %s first", order, i+1, want)
			}
		}
	}
	filter := domain.NodeFilter{RiskBands: []domain.RiskBand{domain.RiskBandLow}}
	page, total, err := repo.List(ctx, filter)
	if err != nil || total != 0 || len(page) != 0 {
		t.Fatalf("unscored nodes leaked into low band: total=%d err=%v", total, err)
	}
}
