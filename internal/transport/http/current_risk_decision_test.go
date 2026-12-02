package http_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/application/iprisk"
	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
	"clash-sub-parser/internal/repository/sqlite/sqlitetest"
)

// riskFactsWithClock only fixes the evaluation instant supplied to the real
// transactional loader. It does not replace SQLite facts or add a second read.
type riskFactsWithClock struct {
	domain.ConsistentFactsLoader
	asOf *time.Time
}

func (l riskFactsWithClock) LoadConsistentFacts(ctx context.Context, revisionID string, target domain.CompilerTarget, _ time.Time) (*domain.ConsistentFacts, error) {
	return l.ConsistentFactsLoader.LoadConsistentFacts(ctx, revisionID, target, *l.asOf)
}

// One real SQLite history crosses every live canonical decision consumer. A
// refused public lookup has no canonical row; the prior zero remains history.
func TestPublicRiskCurrentEvidenceAcrossLiveConsumers(t *testing.T) {
	ctx := context.Background()
	db := newCleanSQLiteDB(t)
	revisionID, nodeID := seedSamplePolicyData(t, db)
	nodes := sqlite.NewNodeRepository(db)
	nodeSummary, ok := nodes.(domain.NodeSummaryRepository)
	if !ok {
		t.Fatal("SQLite node repository must implement the node summary port")
	}
	observations := sqlite.NewIPRiskObservationRepository(db)
	probes := sqlite.NewProbeObservationRepository(db)
	policies := sqlite.NewRiskPolicyRevisionRepository(db)
	groups := sqlite.NewPolicyRepository(db)
	bindings := sqlite.NewRiskPolicyGroupBindingRepository(db)
	loader := sqlite.NewConsistentFactsLoader(db)
	now := time.Now().UTC()
	base := now.Add(-2 * time.Hour).Truncate(time.Second)
	if err := sqlite.NewIPRiskProviderSettingsRepository(db).Upsert(ctx, &domain.IPRiskProviderSettings{
		Provider: "scamalytics", SchemaVersion: "public-v1", Enabled: true,
		MaxConcurrency: 1, RequestsPerMinute: 60, DailyRequestBudget: 100,
		PerRequestTimeout: time.Second, MaxResponseBytes: 4096,
	}); err != nil {
		t.Fatal(err)
	}
	var groupID string
	if err := db.QueryRowContext(ctx, `SELECT id FROM node_groups LIMIT 1`).Scan(&groupID); err != nil {
		t.Fatal(err)
	}
	policy := domain.RiskPolicy{
		RevisionID: domain.MustNewUUIDv7(),
		ProviderSelection: domain.RiskProviderSelection{Mode: domain.RiskFusionSingleProvider,
			Providers: []domain.ProviderRef{{Provider: "scamalytics", SchemaVersion: "public-v1"}}},
		MaxObservationAge: 24 * time.Hour,
		ScoreBands: []domain.ScoreBand{
			{Min: 0, Max: 49, Band: domain.RiskBandLow, Action: domain.RiskActionAllow},
			{Min: 50, Max: 100, Band: domain.RiskBandHigh, Action: domain.RiskActionBlock},
		},
		UnknownAction: domain.RiskActionBlock,
	}
	if err := policies.Create(ctx, &domain.RiskPolicyRevision{RiskPolicy: policy, CreatedAt: base}); err != nil {
		t.Fatal(err)
	}
	if err := policies.SetActive(ctx, policy.RevisionID, true); err != nil {
		t.Fatal(err)
	}
	if err := bindings.Set(ctx, &domain.RiskPolicyGroupBinding{GroupID: groupID, PolicyRevisionID: policy.RevisionID, CreatedAt: base, UpdatedAt: base}); err != nil {
		t.Fatal(err)
	}
	svc := iprisk.NewService(observations, policies, iprisk.WithBindingRepository(bindings), iprisk.WithGroupRepository(groups))
	_, publisher := setupPublicationTestRouter(t, db, publication.WithConsistentFactsLoader(riskFactsWithClock{loader, &now}))
	usePolicy := func(next domain.RiskPolicy) {
		t.Helper()
		next.RevisionID = domain.MustNewUUIDv7()
		if err := policies.Create(ctx, &domain.RiskPolicyRevision{RiskPolicy: next, CreatedAt: base}); err != nil {
			t.Fatal(err)
		}
		if err := policies.SetActive(ctx, next.RevisionID, true); err != nil {
			t.Fatal(err)
		}
		if err := bindings.Set(ctx, &domain.RiskPolicyGroupBinding{GroupID: groupID, PolicyRevisionID: next.RevisionID, CreatedAt: base, UpdatedAt: base}); err != nil {
			t.Fatal(err)
		}
		policy = next
	}
	score := 0
	addZero := func(at time.Time) domain.IPRiskObservation {
		t.Helper()
		obs := domain.IPRiskObservation{ID: domain.MustNewUUIDv7(), NodeLogicalID: nodeID,
			Provider: "scamalytics", ProviderSchemaVersion: "public-v1", Status: domain.IPRiskStatusAvailable,
			ObservedAt: at, ExpiresAt: at.Add(24 * time.Hour), Score: &score, NetworkClass: domain.NetworkClassResidential,
			ExitIdentityDigest: "sha256:" + strings.Repeat("a", 64), EvidenceDigest: "sha256:" + strings.Repeat("b", 64)}
		if err := sqlitetest.SaveRiskObservation(t, db, observations, &obs); err != nil {
			t.Fatal(err)
		}
		return obs
	}
	addAttempt := func(id string, at time.Time, verdict domain.ProbeVerdict, riskScore string) {
		t.Helper()
		node, err := nodes.GetByLogicalID(ctx, nodeID)
		if err != nil {
			t.Fatal(err)
		}
		obs := domain.ProbeObservation{ID: id, ProbeRunID: "canonical-risk-fixture", NodeLogicalID: nodeID,
			Kind: domain.ProbeKindIPRisk, Verdict: verdict, ObservedAt: at,
			ConnectionRevision: &node.ConnectionRevision, RiskScore: riskScore,
			NetworkClass: domain.NetworkClassResidential, RedactedSummary: "public lookup evidence"}
		if verdict == domain.VerdictRestricted {
			obs.RedactedSummary = "access_restricted"
		}
		if err := probes.Create(ctx, &obs); err != nil {
			t.Fatal(err)
		}
	}
	type checkOptions struct {
		current bool
		// Detail/group have no injected clock. Exact-cutoff checks separately
		// assert their actual wall-clock result rather than pretending it is asOf.
		wallKnown *bool
	}
	check := func(stage string, known bool, options ...checkOptions) {
		t.Helper()
		expected := func(scored bool) (domain.RiskAction, domain.RiskBand, int) {
			action, band := policy.EffectiveUnknownAction(), domain.RiskBandUnknown
			if scored {
				action, band = domain.RiskActionAllow, domain.RiskBandLow
			}
			admitted := 0
			if action == domain.RiskActionAllow {
				admitted = 1
			}
			return action, band, admitted
		}
		wantDecision, wantBand, wantAllowed := expected(known)
		wallDecision, wallBand, wallAllowed := wantDecision, wantBand, wantAllowed
		wantCurrent := 0
		if known || len(options) > 0 && options[0].current {
			wantCurrent = 1
		}
		if len(options) > 0 && options[0].wallKnown != nil {
			wallDecision, wallBand, wallAllowed = expected(*options[0].wallKnown)
		}
		detail, err := nodes.GetReadModel(ctx, nodeID, policy.RevisionID)
		if err != nil || detail == nil || detail.IPRiskSummary == nil || detail.IPRiskSummary.Decision != wallDecision || detail.IPRiskSummary.RiskBand != wallBand {
			t.Fatalf("%s detail: %+v %v", stage, detail, err)
		}
		// Unfiltered fast page and risk-filtered CTE page must agree.
		for _, filter := range []domain.NodeFilter{
			{Pagination: domain.Pagination{PageSize: 50}, Now: &now},
			{Pagination: domain.Pagination{PageSize: 50}, Now: &now, RiskBands: []domain.RiskBand{wantBand}},
		} {
			page, total, err := nodes.ListReadModel(ctx, filter)
			if err != nil || total != 1 || len(page) != 1 || page[0].IPRiskSummary == nil || page[0].IPRiskSummary.Decision != wantDecision || page[0].IPRiskSummary.RiskBand != wantBand {
				t.Fatalf("%s page: total=%d rows=%+v err=%v", stage, total, page, err)
			}
		}
		filter := domain.NodeFilter{Pagination: domain.Pagination{PageSize: 50}, Now: &now, RiskDecisions: []domain.RiskAction{domain.RiskActionAllow}}
		page, total, err := nodes.ListReadModel(ctx, filter)
		if err != nil || total != wantAllowed || len(page) != wantAllowed {
			t.Fatalf("%s filtered allow: total=%d rows=%d err=%v", stage, total, len(page), err)
		}
		all, err := nodes.ListAll(ctx, filter)
		if err != nil || len(all) != wantAllowed {
			t.Fatalf("%s ListAll: rows=%d err=%v", stage, len(all), err)
		}
		facet, err := nodeSummary.SummarizeNodes(ctx, filter, nil)
		if err != nil || facet.All != wantAllowed {
			t.Fatalf("%s facet: %+v %v", stage, facet, err)
		}
		single, err := svc.EvaluateNode(ctx, iprisk.EvaluateNodeInput{NodeLogicalID: nodeID, EvaluatedAt: now})
		if err != nil || single.Decision.Decision != wantDecision || single.Summary.RiskBand != wantBand {
			t.Fatalf("%s single: %+v %v", stage, single, err)
		}
		batch, err := svc.EvaluateBatch(ctx, iprisk.EvaluateBatchInput{NodeLogicalIDs: []string{nodeID}, EvaluatedAt: now})
		if err != nil || batch.DecisionMap[nodeID].Decision != wantDecision || batch.SummaryMap[nodeID].RiskBand != wantBand || len(batch.AdmittedNodeIDs) != wantAllowed {
			t.Fatalf("%s batch: %+v %v", stage, batch, err)
		}
		group, err := svc.EvaluateGroupMembers(ctx, groupID)
		if err != nil || len(group.AdmittedMembers) != wallAllowed || len(group.ExcludedMembers) != 1-wallAllowed {
			t.Fatalf("%s group: %+v %v", stage, group, err)
		}
		facts, err := loader.LoadConsistentFacts(ctx, revisionID, domain.TargetSingBox, now)
		if err != nil || len(facts.RiskObservations) != wantCurrent {
			t.Fatalf("%s facts: %+v %v", stage, facts, err)
		}
		// Consume exactly the transaction's qualified facts, as new publications do.
		fromFacts, err := svc.EvaluateBatch(ctx, iprisk.EvaluateBatchInput{NodeLogicalIDs: []string{nodeID},
			Policy: &facts.ActiveRiskPolicy.RiskPolicy, EvaluatedAt: facts.AsOf,
			Observations: facts.RiskObservations, DisableObservationLookup: true})
		if err != nil || fromFacts.DecisionMap[nodeID].Decision != wantDecision || fromFacts.SummaryMap[nodeID].RiskBand != wantBand {
			t.Fatalf("%s facts evaluation: %+v %v", stage, fromFacts, err)
		}
		_, previewErr := publisher.Preview(ctx, publication.PreviewQuery{Target: domain.TargetSingBox})
		if wantAllowed == 1 && previewErr != nil {
			t.Fatalf("%s new publication preview failed: %v", stage, previewErr)
		}
		if wantAllowed == 0 {
			de, ok := domain.AsDomainError(previewErr)
			if !ok || de.Code != "publication_preflight_rejected" {
				t.Fatalf("%s must reject new publication for risk, got %v", stage, previewErr)
			}
		}
	}

	initial := addZero(base)
	// A newer unlinked canonical history row cannot drive a live decision.
	unlinked := initial
	high := 99
	unlinked.ID, unlinked.ProbeObservationID, unlinked.Score = domain.MustNewUUIDv7(), nil, &high
	unlinked.ObservedAt = base.Add(time.Second)
	if err := observations.Create(ctx, &unlinked); err != nil {
		t.Fatal(err)
	}
	check("zero score with newer unlinked history", true)

	// Reviewer A: public observations legitimately have nil confidence. A
	// positive minimum requires unknown, including allow-unknown's unknown band.
	originalPolicy, originalNow := policy, now
	minimumConfidence := policy
	minimumConfidence.MinimumConfidence = 50
	usePolicy(minimumConfidence)
	check("A nil public confidence below required evidence", false, checkOptions{current: true})
	minimumConfidence.UnknownAction = domain.RiskActionAllow
	usePolicy(minimumConfidence)
	check("A allow unknown never becomes low", false, checkOptions{current: true})

	// Reviewer B: the 24h collection expiry cannot replace a shorter policy age.
	shortAge := originalPolicy
	shortAge.MaxObservationAge = time.Hour
	usePolicy(shortAge)
	check("B two-hour sample exceeds one-hour policy age", false, checkOptions{current: true})
	shortAge.UnknownAction = domain.RiskActionAllow
	usePolicy(shortAge)
	check("B allow unknown never becomes low", false, checkOptions{current: true})
	shortAge.UnknownAction = domain.RiskActionBlock
	usePolicy(shortAge)
	wallExpired := false // actual clock is already two hours after the sample
	now = initial.ObservedAt.Add(time.Hour)
	check("age equals limit remains valid at asOf", true, checkOptions{current: true, wallKnown: &wallExpired})
	now = now.Add(time.Nanosecond)
	check("one nanosecond past age limit is unknown", false, checkOptions{current: true})

	// Expiry is an independent >= cutoff, even with a much larger max age.
	longAge := originalPolicy
	longAge.MaxObservationAge = 48 * time.Hour
	usePolicy(longAge)
	now = initial.ExpiresAt
	wallCurrent := true // actual clock remains before collection expiry
	check("expires_at independently rejects at equality", false, checkOptions{current: true, wallKnown: &wallCurrent})
	now = originalNow
	usePolicy(originalPolicy)
	check("original policy and state chain restored", true)
	unchanged, err := observations.GetByID(ctx, initial.ID)
	if err != nil || unchanged.Confidence != nil || !unchanged.ObservedAt.Equal(initial.ObservedAt) || !unchanged.ExpiresAt.Equal(initial.ExpiresAt) {
		t.Fatalf("policy evaluation must not manufacture confidence or rewrite historical times: %+v %v", unchanged, err)
	}

	frozenFacts, err := loader.LoadConsistentFacts(ctx, revisionID, domain.TargetSingBox, now)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := publisher.Preview(ctx, publication.PreviewQuery{Target: domain.TargetSingBox})
	if err != nil {
		t.Fatal(err)
	}
	published, err := publisher.Publish(ctx, publication.PublishCommand{Target: domain.TargetSingBox, SnapshotID: preview.SnapshotID})
	if err != nil {
		t.Fatal(err)
	}
	before, err := publisher.ResolveAndServe(ctx, published.Publication.ID, published.RawToken)
	if err != nil {
		t.Fatal(err)
	}
	addAttempt("refused-403", base.Add(time.Minute), domain.VerdictRestricted, "")
	check("403 within TTL", false)
	history, err := observations.GetByID(ctx, initial.ID)
	if err != nil || history.Score == nil || *history.Score != 0 {
		t.Fatalf("historical zero was lost: %+v %v", history, err)
	}
	after, err := publisher.ResolveAndServe(ctx, published.Publication.ID, published.RawToken)
	if err != nil || !bytes.Equal(before.Content, after.Content) || before.ContentDigest != after.ContentDigest {
		t.Fatalf("immutable publication changed after refusal: %v", err)
	}
	replay, err := svc.EvaluateBatch(ctx, iprisk.EvaluateBatchInput{NodeLogicalIDs: []string{nodeID}, Policy: &policy,
		EvaluatedAt: frozenFacts.AsOf, Observations: frozenFacts.RiskObservations, DisableObservationLookup: true})
	if err != nil || replay.DecisionMap[nodeID].Decision != domain.RiskActionAllow {
		t.Fatalf("frozen facts were replaced by live refusal: %+v %v", replay, err)
	}
	// A future attempt cannot change a past evaluation instant.
	past, err := svc.EvaluateNode(ctx, iprisk.EvaluateNodeInput{NodeLogicalID: nodeID, EvaluatedAt: base.Add(time.Second)})
	if err != nil || past.Decision.Decision != domain.RiskActionAllow {
		t.Fatalf("asOf selection read a later refusal: %+v %v", past, err)
	}

	addAttempt("transport-failure", base.Add(time.Minute+time.Second), domain.VerdictError, "")
	check("failed attempt without canonical", false)
	addZero(base.Add(2 * time.Minute))
	check("recovered zero", true)
	versions := sqlite.NewNodeConnectionVersionRepository(db)
	if err := versions.Save(ctx, &domain.NodeConnectionVersion{NodeLogicalID: nodeID, ConnectionRevision: 2,
		EffectiveConfigJSON: `{"server":"tokyo.example.com","port":443,"credentials":{"password":"synthetic-new-password"}}`,
		ConfigFingerprint:   "risk-head-two", CreatedAt: base.Add(3 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if err := versions.SetHead(ctx, nodeID, 2, base.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	check("new revision without score", false)
	addZero(base.Add(4 * time.Minute))
	check("new revision zero", true)
	addAttempt("unprojected-zero", base.Add(4*time.Minute+time.Second), domain.VerdictAvailable, "0")
	check("scored probe without exact canonical link", false)
	addZero(base.Add(4*time.Minute + 2*time.Second))
	check("canonical link restored", true)
	addAttempt("type-only", base.Add(5*time.Minute), domain.VerdictAvailable, "")
	check("type only", false)
	// Even if a type-only attempt gets a canonical projection, it has no score.
	typeOnlyID := "type-only"
	typed := initial
	typed.ID, typed.ProbeObservationID, typed.Score, typed.ObservedAt = domain.MustNewUUIDv7(), &typeOnlyID, nil, base.Add(5*time.Minute)
	typed.Status = domain.IPRiskStatusUnknown
	if err := observations.Create(ctx, &typed); err != nil {
		t.Fatal(err)
	}
	check("canonical type only", false)

	last := addZero(base.Add(6 * time.Minute))
	// Both probes have the exact same instant; the existing ID order decides.
	addAttempt("zz-refused-same-instant", last.ObservedAt, domain.VerdictRestricted, "")
	check("equal-time refusal wins by ID", false)
	// Permitting unknown changes admission, never the unknown band.
	allowUnknown := policy
	allowUnknown.RevisionID, allowUnknown.UnknownAction = domain.MustNewUUIDv7(), domain.RiskActionAllow
	if err := policies.Create(ctx, &domain.RiskPolicyRevision{RiskPolicy: allowUnknown, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	for _, filter := range []domain.NodeFilter{
		{RiskPolicyRevisions: []string{allowUnknown.RevisionID}, Pagination: domain.Pagination{PageSize: 50}, Now: &now},
		{RiskPolicyRevisions: []string{allowUnknown.RevisionID}, Pagination: domain.Pagination{PageSize: 50}, Now: &now, RiskDecisions: []domain.RiskAction{domain.RiskActionAllow}},
	} {
		page, total, err := nodes.ListReadModel(ctx, filter)
		if err != nil || total != 1 || len(page) != 1 || page[0].IPRiskSummary.RiskBand != domain.RiskBandUnknown {
			t.Fatalf("allow unknown page must stay unknown: %+v total=%d err=%v", page, total, err)
		}
	}
	allowed, err := svc.EvaluateNode(ctx, iprisk.EvaluateNodeInput{NodeLogicalID: nodeID, Policy: &allowUnknown, EvaluatedAt: now})
	if err != nil || allowed.Decision.Decision != domain.RiskActionAllow || allowed.Summary.RiskBand != domain.RiskBandUnknown {
		t.Fatalf("allow unknown must stay unknown: %+v %v", allowed, err)
	}
	rows, total, err := observations.List(ctx, domain.IPRiskObservationFilter{NodeLogicalID: nodeID})
	if err != nil || total != 7 || len(rows) != 7 {
		t.Fatalf("history must retain all seven canonical rows, got %d/%d: %v", len(rows), total, err)
	}
}
