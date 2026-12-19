package publication_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/resolver"
	transporthttp "clash-sub-parser/internal/transport/http"
)

func TestAdminPreviewRejectionAuditsOnceWithCallerIdentity(t *testing.T) {
	node := *testValidSSNode(hkNodeID, "Synthetic edge", "192.0.2.1", 8388)
	groupID := domain.MustNewUUIDv7()
	secretLabel := "http://synthetic-user:synthetic-password@192.0.2.8"
	filter := domain.NodeFilterSpec{Conditions: []domain.FilterCondition{{Field: domain.FilterFieldDisplayName, Op: domain.FilterOpContains, Value: "never-match"}}}
	sources := []domain.MemberSource{{ID: domain.MustNewUUIDv7(), GroupID: groupID, Kind: domain.SourceKindManualNode, Operation: domain.OperationAdd, NodeLogicalID: &node.LogicalID, FilterSpec: &filter}}
	off := false
	facts := &domain.ConsistentFacts{
		Revision: &domain.ConfigurationRevision{ID: domain.MustNewUUIDv7(), State: domain.RevisionStateActive}, AsOf: domain.NowUTC(),
		Nodes: []domain.Node{node}, GlobalEmptyFallbackPass: &off,
		Groups:       []domain.NodeGroup{{ID: groupID, Name: secretLabel, GroupType: domain.GroupTypeSelect, InheritGlobalFilter: true, Sources: sources}},
		GroupSources: map[string][]domain.MemberSource{groupID: sources},
		PolicyRules:  []domain.PolicyRule{{ID: domain.MustNewUUIDv7(), TargetGroupID: groupID, Expression: "MATCH", Enabled: true}},
	}
	pubs, audit := newMockPublicationRepo(), &mockAuditRepo{}
	svc := publication.NewService(pubs, audit, publication.WithConsistentFactsLoader(&memoryFactsLoader{facts: facts}))
	const token = "synthetic-preview-admin"
	router := transporthttp.NewRouter(transporthttp.RouterConfig{AdminToken: token, PublicationService: svc, AuditRepository: audit})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target":"mihomo"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Request-ID", "synthetic-preview-rejection")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("preview must reject before draft creation: status=%d", rec.Code)
	}
	if len(pubs.publications) != 0 || len(audit.events) != 1 {
		t.Fatalf("rejection must create no draft and one audit: drafts=%d audits=%d", len(pubs.publications), len(audit.events))
	}
	event := audit.events[0]
	if event.Action != "publication.preview" || event.Result != domain.AuditResultFailure || event.ActorKind != domain.ActorKindAdmin || event.RequestID != "synthetic-preview-rejection" {
		t.Fatalf("rejection audit lost caller identity: %+v", event)
	}
	for _, value := range []string{secretLabel, "synthetic-password", "192.0.2.8", token} {
		if strings.Contains(event.RedactedSummary, value) {
			t.Fatal("preview rejection audit leaked user-controlled diagnostic input")
		}
	}
}

const capabilityPrivateLabel = "Blocked https://fixture-user:fixture-password@192.0.2.8/feed?token=fixture-query-token Bearer fixture-bearer-token"

// A populated parent with an empty child is a pure capability rejection:
// no filter exhaustion or risk policy can take the 409 preflight path instead.
func previewCapabilityFacts(emptyChild bool) *domain.ConsistentFacts {
	node := *testValidSSNode(hkNodeID, "Synthetic edge", "192.0.2.1", 8388)
	parentID, childID := domain.MustNewUUIDv7(), domain.MustNewUUIDv7()
	sources := []domain.MemberSource{{ID: domain.MustNewUUIDv7(), GroupID: parentID, Kind: domain.SourceKindManualNode, Operation: domain.OperationAdd, NodeLogicalID: &node.LogicalID}}
	if emptyChild {
		sources = append(sources, domain.MemberSource{ID: domain.MustNewUUIDv7(), GroupID: parentID, Kind: domain.SourceKindGroupRef, Operation: domain.OperationAdd, TargetGroupID: &childID, Position: 1})
	}
	off := false
	facts := &domain.ConsistentFacts{
		Revision: &domain.ConfigurationRevision{ID: domain.MustNewUUIDv7(), State: domain.RevisionStateActive}, AsOf: domain.NowUTC(),
		Nodes: []domain.Node{node}, GlobalEmptyFallbackPass: &off,
		Groups:       []domain.NodeGroup{{ID: parentID, Name: "Synthetic parent", GroupType: domain.GroupTypeSelect, Sources: sources}},
		GroupSources: map[string][]domain.MemberSource{parentID: sources},
		PolicyRules:  []domain.PolicyRule{{ID: domain.MustNewUUIDv7(), TargetGroupID: parentID, Expression: "MATCH", Enabled: true}},
	}
	if emptyChild {
		facts.Groups = append(facts.Groups, domain.NodeGroup{ID: childID, Name: capabilityPrivateLabel, GroupType: domain.GroupTypeSelect})
		facts.GroupSources[childID] = []domain.MemberSource{}
	}
	return facts
}

func previewCapabilitySnapshot() *resolver.ResolvedPolicySnapshot {
	snapshot := buildSampleSnapshot()
	childID := domain.MustNewUUIDv7()
	snapshot.Groups[0].Members = append(snapshot.Groups[0].Members, resolver.ResolvedGroupMember{Kind: resolver.MemberKindGroup, TargetID: childID, DisplayName: capabilityPrivateLabel, Position: 2})
	snapshot.Groups = append(snapshot.Groups, resolver.ResolvedGroup{ID: childID, Name: capabilityPrivateLabel, GroupType: domain.GroupTypeSelect, EmptyFallbackPass: false, Position: 1})
	return snapshot
}

func assertPreviewRejectionAudit(t *testing.T, audit *mockAuditRepo, actor domain.ActorKind, requestID string) {
	t.Helper()
	if len(audit.events) != 1 {
		t.Fatalf("preview rejection must audit exactly once, got %d events", len(audit.events))
	}
	event := audit.events[0]
	if event.Action != "publication.preview" || event.Result != domain.AuditResultFailure || event.ActorKind != actor || event.RequestID != requestID {
		t.Fatalf("preview rejection audit lost action/result/caller identity: %+v", event)
	}
	if event.RedactedSummary != "publication preview rejected by admission checks" {
		t.Fatal("preview rejection audit must use the fixed safe admission summary")
	}
	for _, value := range []string{capabilityPrivateLabel, "fixture-user", "fixture-password", "fixture-query-token", "fixture-bearer-token", "192.0.2.8", "synthetic-preview-admin", "required_nonempty", "has no proxies"} {
		if strings.Contains(event.RedactedSummary, value) {
			t.Fatal("preview rejection audit leaked a name, endpoint, credential or diagnostic")
		}
	}
}

func assertFailedPreviewDraft(t *testing.T, pubs *mockPublicationRepo, snapshotID string) {
	t.Helper()
	if snapshotID == "" || len(pubs.publications) != 1 {
		t.Fatalf("capability rejection must identify its unique failed draft: id=%q count=%d", snapshotID, len(pubs.publications))
	}
	draft, ok := pubs.publications[snapshotID]
	if !ok {
		t.Fatal("returned snapshot ID does not identify the persisted failed draft")
	}
	if draft.State != domain.PublicationStateDraft || len(draft.Content) != 0 || draft.ContentDigest != "" || draft.ContentType != "" || draft.Filename != "" {
		t.Fatal("capability rejection activated a publication or produced usable draft content")
	}
}

func TestAdminPreviewCapabilityRejectionAuditsOnceWithFailedDraft(t *testing.T) {
	for _, endpoint := range []string{"/api/v1/publications/preview", "/api/v1/publications/preview?format=raw"} {
		t.Run(endpoint, func(t *testing.T) {
			pubs, audit := newMockPublicationRepo(), &mockAuditRepo{}
			svc := publication.NewService(pubs, audit, publication.WithConsistentFactsLoader(&memoryFactsLoader{facts: previewCapabilityFacts(true)}))
			const token = "synthetic-preview-admin"
			const requestID = "synthetic-capability-rejection"
			router := transporthttp.NewRouter(transporthttp.RouterConfig{AdminToken: token, PublicationService: svc, AuditRepository: audit})
			req := httptest.NewRequest(http.MethodPost, endpoint, strings.NewReader(`{"target":"mihomo"}`))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Request-ID", requestID)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("pure capability rejection must return 422, got %d", rec.Code)
			}
			var response struct {
				Code      string `json:"code"`
				RequestID string `json:"request_id"`
				Details   struct {
					SnapshotID string `json:"snapshot_id"`
				} `json:"details"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if response.Code != "required_nonempty" || response.RequestID != requestID {
				t.Fatalf("capability rejection lost code or request identity: %+v", response)
			}
			assertFailedPreviewDraft(t, pubs, response.Details.SnapshotID)
			assertPreviewRejectionAudit(t, audit, domain.ActorKindAdmin, requestID)
		})
	}
}

func TestInternalPreviewCapabilityRejectionAuditsOnceWithFailedDraft(t *testing.T) {
	pubs, audit := newMockPublicationRepo(), &mockAuditRepo{}
	svc := publication.NewService(pubs, audit)
	const requestID = "synthetic-internal-capability-rejection"
	result, err := svc.Preview(context.Background(), publication.PreviewQuery{Target: domain.TargetMihomo, Snapshot: previewCapabilitySnapshot(), ActorKind: domain.ActorKindSystem, RequestID: requestID})
	var capability *publication.CapabilityValidationError
	if result != nil || !errors.As(err, &capability) || capability.Code != "required_nonempty" {
		t.Fatalf("internal preview must preserve CapabilityValidationError: result_present=%t error_type=%T", result != nil, err)
	}
	assertFailedPreviewDraft(t, pubs, capability.SnapshotID)
	assertPreviewRejectionAudit(t, audit, domain.ActorKindSystem, requestID)
}

func TestReadOnlyPreflightCapabilityRejectionDoesNotAuditOrCreateDraft(t *testing.T) {
	for _, internal := range []bool{false, true} {
		t.Run(fmt.Sprintf("internal_snapshot=%t", internal), func(t *testing.T) {
			pubs, audit := newMockPublicationRepo(), &mockAuditRepo{}
			svc := publication.NewService(pubs, audit, publication.WithConsistentFactsLoader(&memoryFactsLoader{facts: previewCapabilityFacts(true)}))
			cmd := publication.PreflightCommand{Target: domain.TargetMihomo, ActorKind: domain.ActorKindAdmin, RequestID: "synthetic-readonly-preflight"}
			if internal {
				cmd.Snapshot = previewCapabilitySnapshot()
			}
			result, err := svc.Preflight(context.Background(), cmd)
			if err != nil || result == nil || result.Allowed {
				t.Fatalf("read-only preflight must report admission denial: result=%v error=%v", result, err)
			}
			found := false
			for _, diagnostic := range result.Diagnostics {
				if diagnostic.Code == "required_nonempty" {
					found = true
				}
			}
			if !found {
				t.Fatal("preflight fixture did not reach capability rejection")
			}
			if len(pubs.publications) != 0 || len(audit.events) != 0 {
				t.Fatal("read-only preflight must not persist drafts or rejection audits")
			}
		})
	}
}

func TestSuccessfulPreviewDoesNotAuditRejection(t *testing.T) {
	t.Run("authenticated facts preview", func(t *testing.T) {
		pubs, audit := newMockPublicationRepo(), &mockAuditRepo{}
		svc := publication.NewService(pubs, audit, publication.WithConsistentFactsLoader(&memoryFactsLoader{facts: previewCapabilityFacts(false)}))
		const token = "synthetic-preview-admin"
		router := transporthttp.NewRouter(transporthttp.RouterConfig{AdminToken: token, PublicationService: svc, AuditRepository: audit})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/publications/preview", strings.NewReader(`{"target":"mihomo"}`))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Request-ID", "synthetic-preview-success")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || len(pubs.publications) != 1 || len(audit.events) != 0 {
			t.Fatalf("successful preview must create a draft without rejection audit: status=%d drafts=%d audits=%d", rec.Code, len(pubs.publications), len(audit.events))
		}
	})
	t.Run("internal snapshot preview", func(t *testing.T) {
		pubs, audit := newMockPublicationRepo(), &mockAuditRepo{}
		svc := publication.NewService(pubs, audit)
		result, err := svc.Preview(context.Background(), publication.PreviewQuery{Target: domain.TargetMihomo, Snapshot: buildSampleSnapshot(), ActorKind: domain.ActorKindSystem, RequestID: "synthetic-internal-preview-success"})
		if err != nil || result == nil || len(pubs.publications) != 1 || len(audit.events) != 0 {
			t.Fatalf("successful internal preview must create a draft without rejection audit: result_present=%t error_type=%T drafts=%d audits=%d", result != nil, err, len(pubs.publications), len(audit.events))
		}
	})
}

func TestPreviewAuditsWrappedAdmissionErrorsButNotInternalErrors(t *testing.T) {
	preflight := &publication.PreflightError{Result: publication.PreflightResult{Allowed: false}}
	capability := &publication.CapabilityValidationError{Code: "required_nonempty", Message: capabilityPrivateLabel}
	for _, tc := range []struct {
		name      string
		cause     error
		rejection bool
	}{
		{name: "wrapped preflight", cause: preflight, rejection: true},
		{name: "wrapped capability", cause: capability, rejection: true},
		{name: "unrelated internal error", cause: errors.New("synthetic facts storage failure")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pubs, audit := newMockPublicationRepo(), &mockAuditRepo{}
			wrapped := fmt.Errorf("synthetic loader context: %w", tc.cause)
			svc := publication.NewService(pubs, audit, publication.WithConsistentFactsLoader(&memoryFactsLoader{err: wrapped}))
			const requestID = "synthetic-wrapped-preview-error"
			result, err := svc.Preview(context.Background(), publication.PreviewQuery{Target: domain.TargetMihomo, ActorKind: domain.ActorKindSystem, RequestID: requestID})
			if result != nil || err != wrapped || !errors.Is(err, tc.cause) || len(pubs.publications) != 0 {
				t.Fatal("Preview must preserve the original wrapped error and not create a draft on loader failure")
			}
			if tc.rejection {
				assertPreviewRejectionAudit(t, audit, domain.ActorKindSystem, requestID)
			} else if len(audit.events) != 0 {
				t.Fatal("unrelated internal failure must not be audited as an admission rejection")
			}
		})
	}
}
