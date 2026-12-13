package inventory

import (
	"context"

	"clash-sub-parser/internal/domain"
)

// SummarizeNodes deliberately does not derive inventory counts from a loaded
// page or from scheduler activity. Legacy integrations may not support facets.
func (s *Service) SummarizeNodes(ctx context.Context, filter domain.NodeFilter, activeIDs []string) (*domain.NodeHealthSummary, error) {
	repo, ok := s.nodes.(domain.NodeSummaryRepository)
	if !ok {
		return nil, nil
	}
	return repo.SummarizeNodes(ctx, filter, activeIDs)
}
