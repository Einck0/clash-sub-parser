package probe

import (
	"context"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

func TestSubmissionSnapshotOwnsMutableCredentials(t *testing.T) {
	node := domain.Node{LogicalID: "snapshot-node", Active: true, Credentials: domain.InboundProtocolCredential{
		LocalAddress: []string{"192.0.2.1/32"}, Reserved: []uint8{1}, DNS: []string{"192.0.2.53"}, ALPN: []string{"h2"}, Transport: map[string]string{"path": "/accepted"},
	}}
	nodes := &memoryNodeRepo{nodes: []domain.Node{node}}
	runs := &memoryRuns{items: make(map[string]domain.ProbeRun)}
	service := NewService(runs, WithNodeRepository(nodes))
	run, err := service.Create(context.Background(), CreateRunCommand{Target: "selected", IdempotencyKey: "owned-credentials", NodeLogicalIDs: []string{node.LogicalID}})
	if err != nil {
		t.Fatal(err)
	}
	node.Credentials.LocalAddress[0] = "192.0.2.2/32"
	node.Credentials.Reserved[0] = 2
	node.Credentials.DNS[0] = "192.0.2.54"
	node.Credentials.ALPN[0] = "http/1.1"
	node.Credentials.Transport["path"] = "/changed"
	if err := service.Execute(context.Background(), run.ID, func(ctx context.Context) error {
		plan, ok := ctx.Value(submissionPlanKey{}).(*submissionPlan)
		if !ok || len(plan.nodes) != 1 {
			t.Fatal("missing accepted snapshot")
		}
		got := plan.nodes[0].Credentials
		if got.LocalAddress[0] != "192.0.2.1/32" || got.Reserved[0] != 1 || got.DNS[0] != "192.0.2.53" || got.ALPN[0] != "h2" || got.Transport["path"] != "/accepted" {
			t.Fatal("repository-owned credential collections mutated accepted work")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestLegacySubmissionRemainsReadableButCannotReplayUnknownPayload(t *testing.T) {
	for _, state := range []domain.ProbeRunState{domain.ProbeRunStateQueued, domain.ProbeRunStateRunning, domain.ProbeRunStateSucceeded} {
		t.Run(string(state), func(t *testing.T) {
			now := time.Now().UTC()
			runs := &memoryRuns{items: map[string]domain.ProbeRun{"legacy": {
				ID: "legacy", ActorScope: "default", IdempotencyKey: "legacy", State: state, CreatedAt: now, DeadlineAt: now.Add(time.Hour),
			}}}
			service := NewService(runs)
			_, err := service.Create(context.Background(), CreateRunCommand{IdempotencyKey: "legacy", NodeLogicalIDs: []string{"today-node"}, Kinds: []domain.ProbeKind{domain.ProbeKindGeo}})
			if de, ok := domain.AsDomainError(err); !ok || de.Code != "idempotency_payload_unavailable" {
				t.Fatalf("unverifiable legacy request was reused: %v", err)
			}
			read, err := service.Get(context.Background(), "legacy")
			if err != nil || read.State != state || read.ProgressAvailable || read.RequestFingerprint != "" || len(runs.items) != 1 || len(service.active) != 0 {
				t.Fatalf("legacy read/history rewritten: %+v %v", read, err)
			}
		})
	}
}
