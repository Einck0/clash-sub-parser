package publication_test

import (
	"context"

	"clash-sub-parser/internal/application/publication"
)

// previewAndPublish follows the real two-step caller journey. Publication
// service itself must never create an implicit preview during activation.
func previewAndPublish(ctx context.Context, svc *publication.Service, cmd publication.PublishCommand) (*publication.PublishResult, error) {
	if cmd.SnapshotID == "" {
		preview, err := svc.Preview(ctx, publication.PreviewQuery{Target: cmd.Target, RevisionID: cmd.RevisionID, Snapshot: cmd.Snapshot, PruneUnavailableOptionalGroups: cmd.PruneUnavailableOptionalGroups, OmitUnavailableOptionalGroups: cmd.OmitUnavailableOptionalGroups, ActorKind: cmd.ActorKind, RequestID: cmd.RequestID})
		if err != nil {
			return nil, err
		}
		cmd.SnapshotID = preview.SnapshotID
	}
	return svc.Publish(ctx, cmd)
}
