package publication_test

import (
	"context"

	"clash-sub-parser/internal/application/publication"
)

// previewArtifact keeps test callers on the in-memory preview path.
func previewArtifact(ctx context.Context, svc *publication.Service, query publication.PreviewQuery) (*publication.PreviewResult, error) {
	return svc.Preview(ctx, query)
}
