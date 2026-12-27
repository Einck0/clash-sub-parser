package domain_test

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
)

func TestFilterConditionSetValidationAndMatching(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	rev := int64(4)
	baseline := domain.ProbeKindBaseline
	geo := domain.ProbeKindGeo
	streaming := domain.ProbeKindStreaming
	cases := []struct {
		name      string
		condition domain.FilterCondition
		node      domain.Node
		sources   []domain.NodeSource
		observed  map[domain.ProbeKind]domain.ProbeObservation
		wantIn    bool
		wantNotIn bool
	}{
		{
			name:      "protocol set",
			condition: domain.FilterCondition{Field: domain.FilterFieldProtocol, Values: []string{"ss", "trojan"}},
			node:      domain.Node{Protocol: domain.ProtocolSS}, wantIn: true, wantNotIn: false,
		},
		{
			name:      "source set intersects",
			condition: domain.FilterCondition{Field: domain.FilterFieldSourceSubscriptions, Values: []string{"0191e4a0-0000-7000-8000-000000000010", "0191e4a0-0000-7000-8000-000000000020"}},
			sources:   []domain.NodeSource{{SubscriptionID: "0191e4a0-0000-7000-8000-000000000020"}}, wantIn: true, wantNotIn: false,
		},
		{
			name:      "source set does not intersect",
			condition: domain.FilterCondition{Field: domain.FilterFieldSourceSubscriptions, Values: []string{"0191e4a0-0000-7000-8000-000000000010", "0191e4a0-0000-7000-8000-000000000020"}},
			sources:   []domain.NodeSource{{SubscriptionID: "0191e4a0-0000-7000-8000-000000000030"}}, wantIn: false, wantNotIn: true,
		},
		{
			name:      "health set",
			condition: domain.FilterCondition{Field: domain.FilterFieldHealthStatus, Values: []string{"healthy", "unknown"}},
			node:      domain.Node{ConnectionRevision: rev}, wantIn: true, wantNotIn: false,
		},
		{
			name:      "region set uses current successful geo evidence",
			condition: domain.FilterCondition{Field: domain.FilterFieldExitRegion, Values: []string{"JP", "US"}},
			node:      domain.Node{ConnectionRevision: rev},
			observed:  map[domain.ProbeKind]domain.ProbeObservation{domain.ProbeKindGeo: {Kind: domain.ProbeKindGeo, Verdict: domain.VerdictAvailable, Region: "US", ConnectionRevision: &rev, ObservedAt: now}},
			wantIn:    true, wantNotIn: false,
		},
		{
			name:      "missing region fails both positive and exclusion sets",
			condition: domain.FilterCondition{Field: domain.FilterFieldExitRegion, Values: []string{"JP", "US"}},
			node:      domain.Node{ConnectionRevision: rev}, wantIn: false, wantNotIn: false,
		},
		{
			name:      "probe result set",
			condition: domain.FilterCondition{Field: domain.FilterFieldProbeVerdict, ProbeKind: &baseline, Values: []string{"available", "restricted"}},
			node:      domain.Node{ConnectionRevision: rev},
			observed:  map[domain.ProbeKind]domain.ProbeObservation{baseline: {Kind: baseline, Verdict: domain.VerdictAvailable, ConnectionRevision: &rev, ObservedAt: now}},
			wantIn:    true, wantNotIn: false,
		},
		{
			name:      "missing probe evidence fails exclusion set",
			condition: domain.FilterCondition{Field: domain.FilterFieldProbeVerdict, ProbeKind: &geo, Values: []string{"available", "restricted"}},
			node:      domain.Node{ConnectionRevision: rev}, wantIn: false, wantNotIn: false,
		},
		{
			name:      "risk band set",
			condition: domain.FilterCondition{Field: domain.FilterFieldIPRiskBand, Values: []string{"low", "medium"}},
			node:      domain.Node{ConnectionRevision: rev},
			observed:  map[domain.ProbeKind]domain.ProbeObservation{domain.ProbeKindIPRisk: {Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, ConnectionRevision: &rev, ObservedAt: now, RiskScore: "10"}},
			wantIn:    true, wantNotIn: false,
		},
		{
			name:      "platform verdict set",
			condition: domain.FilterCondition{Field: domain.FilterFieldPlatformVerdict, ProbeKind: &streaming, Platform: "netflix", Values: []string{"available", "restricted"}},
			node:      domain.Node{ConnectionRevision: rev},
			observed:  map[domain.ProbeKind]domain.ProbeObservation{streaming: {Kind: streaming, ConnectionRevision: &rev, ObservedAt: now, Platforms: map[string]domain.PlatformCapability{"netflix": {Verdict: domain.VerdictAvailable}}}},
			wantIn:    true, wantNotIn: false,
		},
		{
			name:      "missing platform evidence fails exclusion set",
			condition: domain.FilterCondition{Field: domain.FilterFieldPlatformVerdict, ProbeKind: &streaming, Platform: "netflix", Values: []string{"available", "restricted"}},
			node:      domain.Node{ConnectionRevision: rev},
			observed:  map[domain.ProbeKind]domain.ProbeObservation{streaming: {Kind: streaming, ConnectionRevision: &rev, ObservedAt: now, Platforms: map[string]domain.PlatformCapability{}}},
			wantIn:    false, wantNotIn: false,
		},
		{
			name:      "network class current class set",
			condition: domain.FilterCondition{Field: domain.FilterFieldNetworkClass, Values: []string{"residential", "datacenter"}},
			node:      domain.Node{ConnectionRevision: rev},
			observed:  map[domain.ProbeKind]domain.ProbeObservation{domain.ProbeKindIPRisk: {Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, ConnectionRevision: &rev, ObservedAt: now, NetworkClass: "residential"}},
			wantIn:    true, wantNotIn: false,
		},
		{
			name:      "missing network class is unknown",
			condition: domain.FilterCondition{Field: domain.FilterFieldNetworkClass, Values: []string{"residential", "datacenter"}},
			node:      domain.Node{ConnectionRevision: rev}, wantIn: false, wantNotIn: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.condition
			in.Op = domain.FilterOpIn
			if err := in.Validate(); err != nil {
				t.Fatalf("in condition should validate: %v", err)
			}
			gotIn, reason := domain.MatchesCondition(in, tc.node, tc.sources, tc.observed, now)
			if gotIn != tc.wantIn {
				t.Errorf("in match = %t, want %t (reason: %s)", gotIn, tc.wantIn, reason)
			}
			notIn := tc.condition
			notIn.Op = domain.FilterOpNotIn
			if err := notIn.Validate(); err != nil {
				t.Fatalf("not_in condition should validate: %v", err)
			}
			gotNotIn, reason := domain.MatchesCondition(notIn, tc.node, tc.sources, tc.observed, now)
			if gotNotIn != tc.wantNotIn {
				t.Errorf("not_in match = %t, want %t (reason: %s)", gotNotIn, tc.wantNotIn, reason)
			}
		})
	}
}

func TestFilterConditionSetValidationRejectsMalformedSetsAndMixedValue(t *testing.T) {
	validID := "0191e4a0-0000-7000-8000-000000000010"
	geo := domain.ProbeKindGeo
	streaming := domain.ProbeKindStreaming
	freshness := 60
	for _, tc := range []struct {
		name string
		c    domain.FilterCondition
	}{
		{name: "empty set", c: domain.FilterCondition{Field: domain.FilterFieldProtocol, Op: domain.FilterOpIn}},
		{name: "empty member", c: domain.FilterCondition{Field: domain.FilterFieldProtocol, Op: domain.FilterOpIn, Values: []string{"ss", " "}}},
		{name: "invalid member", c: domain.FilterCondition{Field: domain.FilterFieldProtocol, Op: domain.FilterOpIn, Values: []string{"ss", "invalid"}}},
		{name: "invalid source member", c: domain.FilterCondition{Field: domain.FilterFieldSourceSubscriptions, Op: domain.FilterOpNotIn, Values: []string{validID, "not-uuid"}}},
		{name: "invalid network class", c: domain.FilterCondition{Field: domain.FilterFieldNetworkClass, Op: domain.FilterOpIn, Values: []string{"residential", "unknown-ish"}}},
		{name: "mixed scalar and set", c: domain.FilterCondition{Field: domain.FilterFieldProtocol, Op: domain.FilterOpIn, Value: "ss", Values: []string{"ss", "trojan"}}},
		{name: "scalar op with set", c: domain.FilterCondition{Field: domain.FilterFieldProtocol, Op: domain.FilterOpEquals, Value: "ss", Values: []string{"ss"}}},
		{name: "set op on scalar-only threshold", c: domain.FilterCondition{Field: domain.FilterFieldIPRiskScore, Op: domain.FilterOpIn, Values: []string{"40"}}},
		{name: "set op on display name", c: domain.FilterCondition{Field: domain.FilterFieldDisplayName, Op: domain.FilterOpNotIn, Values: []string{"HK"}}},
		{name: "wrong probe context on protocol", c: domain.FilterCondition{Field: domain.FilterFieldProtocol, Op: domain.FilterOpIn, Values: []string{"ss"}, ProbeKind: &geo}},
		{name: "unexpected freshness", c: domain.FilterCondition{Field: domain.FilterFieldProbeVerdict, Op: domain.FilterOpIn, Values: []string{"available"}, ProbeKind: &geo, FreshnessSeconds: &freshness}},
		{name: "wrong platform for kind", c: domain.FilterCondition{Field: domain.FilterFieldPlatformVerdict, Op: domain.FilterOpIn, Values: []string{"available"}, ProbeKind: &streaming, Platform: "openai"}},
		{name: "missing probe kind", c: domain.FilterCondition{Field: domain.FilterFieldPlatformVerdict, Op: domain.FilterOpIn, Values: []string{"available"}, Platform: "netflix"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.c.Validate(); err == nil {
				t.Fatalf("accepted invalid set condition: %+v", tc.c)
			}
		})
	}
}

func TestFilterConditionSetJSONRejectsMixedOrInvalidValues(t *testing.T) {
	for _, raw := range []string{
		`{"field":"protocol","op":"in","value":"ss","values":["ss"]}`,
		`{"field":"protocol","op":"in","values":[]}`,
		`{"field":"protocol","op":"in","values":["ss",3]}`,
		`{"field":"protocol","op":"in","values":null}`,
	} {
		var condition domain.FilterCondition
		if err := json.Unmarshal([]byte(raw), &condition); err == nil {
			t.Errorf("accepted invalid set JSON %s", raw)
		}
	}
}

func TestFilterConditionSetStableDeduplicationAndLegacyScalarSemantics(t *testing.T) {
	condition := domain.FilterCondition{Field: domain.FilterFieldProtocol, Op: domain.FilterOpIn, Values: []string{"ss", "trojan", "ss"}}
	spec := &domain.NodeFilterSpec{Conditions: []domain.FilterCondition{condition}}
	spec.NormalizeForSave()
	if got, want := spec.Conditions[0].Values, []string{"ss", "trojan"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("normalized values = %#v, want stable unique values %#v", got, want)
	}
	legacy := domain.FilterCondition{Field: domain.FilterFieldProtocol, Op: domain.FilterOpEquals, Value: "ss"}
	matched, reason := domain.MatchesCondition(legacy, domain.Node{Protocol: domain.ProtocolSS}, nil, nil, time.Now())
	if !matched {
		t.Fatalf("legacy scalar equals semantics changed: %s", reason)
	}
}

func TestNetworkClassValidEvidenceDoesNotRequireScore(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	revision := int64(4)
	node := domain.Node{ConnectionRevision: revision}
	for _, class := range []string{"residential", "datacenter", "mobile", "business", "unknown"} {
		for _, verdict := range []domain.ProbeVerdict{domain.VerdictAvailable, domain.VerdictUnknown} {
			t.Run(class+"/"+string(verdict), func(t *testing.T) {
				latest := map[domain.ProbeKind]domain.ProbeObservation{domain.ProbeKindIPRisk: {
					Kind: domain.ProbeKindIPRisk, Verdict: verdict, ConnectionRevision: &revision,
					ObservedAt: now.Add(-365 * 24 * time.Hour), NetworkClass: domain.NetworkClass(class),
				}}
				for _, op := range []domain.FilterOp{domain.FilterOpIn, domain.FilterOpNotIn} {
					condition := domain.FilterCondition{Field: domain.FilterFieldNetworkClass, Op: op, Values: []string{class}}
					matched, reason := domain.MatchesFilter(&domain.NodeFilterSpec{Conditions: []domain.FilterCondition{condition}}, node, nil, latest, now)
					if matched != (op == domain.FilterOpIn) {
						t.Errorf("%s: matched = %t: %s", op, matched, reason)
					}
				}
			})
		}
	}
}

func TestNetworkClassInvalidEvidenceFailsClosedAcrossClasses(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	current, old := int64(8), int64(7)
	for _, tc := range []struct {
		name string
		obs  *domain.ProbeObservation
	}{
		{name: "missing"},
		{name: "old connection revision", obs: &domain.ProbeObservation{Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, ConnectionRevision: &old, ObservedAt: now, NetworkClass: "residential"}},
		{name: "future timestamp", obs: &domain.ProbeObservation{Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, ConnectionRevision: &current, ObservedAt: now.Add(time.Second), NetworkClass: "residential"}},
		{name: "failed latest observation", obs: &domain.ProbeObservation{Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictError, ConnectionRevision: &current, ObservedAt: now, NetworkClass: "residential"}},
		{name: "invalid class", obs: &domain.ProbeObservation{Kind: domain.ProbeKindIPRisk, Verdict: domain.VerdictAvailable, ConnectionRevision: &current, ObservedAt: now, NetworkClass: "residential-ish"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			latest := map[domain.ProbeKind]domain.ProbeObservation{}
			if tc.obs != nil {
				latest[domain.ProbeKindIPRisk] = *tc.obs
			}
			node := domain.Node{ConnectionRevision: current}
			for _, class := range []string{"residential", "datacenter", "mobile", "business", "unknown"} {
				for _, op := range []domain.FilterOp{domain.FilterOpIn, domain.FilterOpNotIn} {
					condition := domain.FilterCondition{Field: domain.FilterFieldNetworkClass, Op: op, Values: []string{class}}
					matched, _ := domain.MatchesCondition(condition, node, nil, latest, now)
					want := (class == "unknown") == (op == domain.FilterOpIn)
					if matched != want {
						t.Errorf("invalid evidence %s %s = %t, want %t", op, class, matched, want)
					}
				}
			}
		})
	}
}
