package policy_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"clash-sub-parser/internal/application/policy"
	"clash-sub-parser/internal/application/revision"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/resolver"
)

// These ports delegate authoritative reads but reject redundant projections.
type sourceOnlyPolicyRepo struct{ domain.PolicyRepository }

func (sourceOnlyPolicyRepo) ListEdgesByGroup(context.Context, string) ([]domain.GroupEdge, error) {
	return nil, errors.New("unexpected edge reread")
}
func (sourceOnlyPolicyRepo) ListAllSources(context.Context) (map[string][]domain.MemberSource, error) {
	return nil, errors.New("unexpected source reread")
}

type sourceOnlyFilterRepo struct{ domain.NodeFilterRepository }

func (sourceOnlyFilterRepo) ListGroupFilters(context.Context) (map[string]domain.NodeFilterSpec, error) {
	return nil, errors.New("unexpected lossy group filter reread")
}

type unavailableInventoryRepo struct{ domain.NodeRepository }

func (unavailableInventoryRepo) ListAll(context.Context, domain.NodeFilter) ([]domain.Node, error) {
	return nil, errors.New("unexpected inventory reread")
}

func TestPolicyReadPathsUseLoadedSources(t *testing.T) {
	ctx := context.Background()
	db := setupTestDB(t)
	seed, _ := setupTestService(t, db)
	child, err := seed.CreateGroup(ctx, policy.CreateGroupCommand{Name: "Child", GroupType: domain.GroupTypeSelect})
	if err != nil {
		t.Fatal(err)
	}
	pattern := "HK"
	inherit := false
	parent, err := seed.CreateGroup(ctx, policy.CreateGroupCommand{
		Name: "Parent", GroupType: domain.GroupTypeSelect, InheritGlobalFilter: &inherit,
		Sources: []domain.MemberSource{
			{Operation: domain.OperationAdd, Kind: domain.SourceKindRegex, Pattern: &pattern},
			{Operation: domain.OperationAdd, Kind: domain.SourceKindGroupRef, TargetGroupID: &child.ID, Position: 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	repo := sourceOnlyPolicyRepo{sqlite.NewPolicyRepository(db)}
	revisions := sqlite.NewRevisionRepository(db)
	svc := policy.NewService(repo, revisions, sqlite.NewNodeRepository(db), nil,
		sourceOnlyFilterRepo{sqlite.NewNodeFilterRepository(db)})
	got, err := svc.GetGroup(ctx, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Sources) != len(parent.Sources) || !reflect.DeepEqual(got.Edges, parent.Edges) {
		t.Fatalf("loaded source projection changed: got=%+v want=%+v", got, parent)
	}
	for i, source := range got.Sources {
		want := parent.Sources[i]
		if source.ID != want.ID || source.Position != want.Position || source.Kind != want.Kind ||
			!reflect.DeepEqual(source.Pattern, want.Pattern) || !reflect.DeepEqual(source.TargetGroupID, want.TargetGroupID) {
			t.Fatalf("source order/content changed: got=%+v want=%+v", source, want)
		}
	}
	list, err := svc.ListGroups(ctx, policy.ListGroupsQuery{Search: "Parent"})
	if err != nil || len(list.Items) != 1 || !reflect.DeepEqual(list.Items[0].Edges, got.Edges) {
		t.Fatalf("list did not preserve source projection: result=%+v err=%v", list, err)
	}
	svc.SetInputProvider(func(_ context.Context, rev string, draft *domain.NodeGroup) (*resolver.ResolveInput, error) {
		if rev != "" || draft != nil {
			t.Fatal("preview provider must load saved graph before overlay")
		}
		return &resolver.ResolveInput{Groups: []domain.NodeGroup{
			{ID: child.ID, Name: child.Name, GroupType: child.GroupType},
			{ID: parent.ID, Name: parent.Name, GroupType: parent.GroupType, InheritGlobalFilter: false, Sources: parent.Sources},
		}}, nil
	})
	if _, err := svc.PreviewGroup(ctx, policy.PreviewGroupCommand{GroupID: &parent.ID, Sources: parent.Sources}); err != nil {
		t.Fatal(err)
	}
	if result, err := svc.ValidateGraph(ctx); err != nil || !result.Valid {
		t.Fatalf("loaded graph validation failed: %+v, %v", result, err)
	}
	if _, err := svc.PreviewGroup(ctx, policy.PreviewGroupCommand{GroupID: &parent.ID}); err != nil {
		t.Fatal(err)
	}
	svc.SetInputProvider(nil)
	policyRev, err := svc.CreateRevision(ctx, policy.CreateRevisionCommand{})
	if err != nil {
		t.Fatal(err)
	}
	revSvc := revision.NewService(revisions, nil, revision.WithPolicyRepository(repo))
	rev, err := revSvc.Create(ctx, revision.CreateCommand{})
	if err != nil {
		t.Fatal(err)
	}
	if rev.ContentDigest != policyRev.ContentDigest {
		t.Fatalf("revision paths disagree: %s != %s", rev.ContentDigest, policyRev.ContentDigest)
	}
	if _, err := revSvc.Activate(ctx, rev.ID, revision.Action{}); err != nil {
		t.Fatal(err)
	}
}

func TestValidateGraphProviderOwnsInventoryAndFailsClosed(t *testing.T) {
	ctx := context.Background()
	db := setupTestDB(t)
	svc := policy.NewService(sourceOnlyPolicyRepo{sqlite.NewPolicyRepository(db)}, nil,
		unavailableInventoryRepo{}, nil)
	providerErr := errors.New("provider unavailable")
	for _, mode := range []string{"snapshot", "input"} {
		for _, state := range []string{"ready", "nil", "error"} {
			t.Run(mode+"/"+state, func(t *testing.T) {
				svc.SetSnapshotProvider(nil)
				svc.SetInputProvider(nil)
				if mode == "snapshot" {
					svc.SetSnapshotProvider(func(context.Context, string) (*resolver.ResolvedPolicySnapshot, error) {
						switch state {
						case "nil":
							return nil, nil
						case "error":
							return nil, providerErr
						default:
							return &resolver.ResolvedPolicySnapshot{}, nil
						}
					})
				} else {
					svc.SetInputProvider(func(context.Context, string, *domain.NodeGroup) (*resolver.ResolveInput, error) {
						switch state {
						case "nil":
							return nil, nil
						case "error":
							return nil, providerErr
						default:
							return &resolver.ResolveInput{}, nil
						}
					})
				}
				result, err := svc.ValidateGraph(ctx)
				switch state {
				case "ready":
					if err != nil || !result.Valid {
						t.Fatalf("provider result was not used: %+v %v", result, err)
					}
				case "nil":
					var de *domain.DomainError
					if !errors.As(err, &de) || de.Code != "validation_incomplete" {
						t.Fatalf("expected incomplete result, got %+v %v", result, err)
					}
				case "error":
					if !errors.Is(err, providerErr) {
						t.Fatalf("provider error was replaced: %v", err)
					}
				}
			})
		}
	}
}

func TestStandaloneValidationChecksEverySourceFilter(t *testing.T) {
	ctx := context.Background()
	db := setupTestDB(t)
	svc, _ := setupTestService(t, db)
	kind := domain.ProbeKindBaseline
	group, err := svc.CreateGroup(ctx, policy.CreateGroupCommand{
		Name: "Evidence pipeline", GroupType: domain.GroupTypeSelect,
		Sources: []domain.MemberSource{
			{Operation: domain.OperationAdd, Kind: domain.SourceKindFilter, FilterSpec: &domain.NodeFilterSpec{
				Conditions: []domain.FilterCondition{{Field: domain.FilterFieldProbeLatencyMS, Op: domain.FilterOpLTE, Value: "100", ProbeKind: &kind}},
			}},
			{Operation: domain.OperationRemove, Kind: domain.SourceKindFilter, Position: 1, FilterSpec: &domain.NodeFilterSpec{
				Conditions: []domain.FilterCondition{{Field: domain.FilterFieldDisplayName, Op: domain.FilterOpContains, Value: "notice"}},
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.ValidateGraph(ctx)
	var de *domain.DomainError
	if !errors.As(err, &de) || de.Code != "validation_incomplete" {
		t.Fatalf("later name filter hid earlier evidence dependency: %v", err)
	}
	_, err = svc.PreviewGroup(ctx, policy.PreviewGroupCommand{GroupID: &group.ID})
	if !errors.As(err, &de) || de.Code != "preview_input_unavailable" {
		t.Fatalf("missing provider must not start independent preview reads: %v", err)
	}
	svc.SetInputProvider(func(context.Context, string, *domain.NodeGroup) (*resolver.ResolveInput, error) {
		return &resolver.ResolveInput{Groups: []domain.NodeGroup{{ID: group.ID, Name: group.Name, GroupType: group.GroupType, Sources: group.Sources}}}, nil
	})
	preview, err := svc.PreviewGroup(ctx, policy.PreviewGroupCommand{GroupID: &group.ID, Sources: []domain.MemberSource{}})
	if err != nil || preview.NodeCount != 0 {
		t.Fatalf("explicit empty pipeline must not resurrect saved filters: %+v %v", preview, err)
	}
	stored, err := svc.GetGroup(ctx, group.ID)
	if err != nil || len(stored.Sources) != 2 {
		t.Fatalf("preview changed saved sources: %+v %v", stored, err)
	}
}
