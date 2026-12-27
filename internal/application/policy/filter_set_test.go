package policy_test

import (
	"testing"

	"clash-sub-parser/internal/application/policy"
	"clash-sub-parser/internal/domain"
)

func TestRequiresEvidenceForSetFilterFields(t *testing.T) {
	for _, tc := range []struct {
		name       string
		condition  domain.FilterCondition
		wantSource bool
		wantObs    bool
	}{
		{name: "source set", condition: domain.FilterCondition{Field: domain.FilterFieldSourceSubscriptions, Op: domain.FilterOpIn, Values: []string{"0191e4a0-0000-7000-8000-000000000010"}}, wantSource: true},
		{name: "network class set", condition: domain.FilterCondition{Field: domain.FilterFieldNetworkClass, Op: domain.FilterOpNotIn, Values: []string{"datacenter", "unknown"}}, wantObs: true},
		{name: "region set", condition: domain.FilterCondition{Field: domain.FilterFieldExitRegion, Op: domain.FilterOpIn, Values: []string{"JP", "US"}}, wantObs: true},
		{name: "platform set", condition: domain.FilterCondition{Field: domain.FilterFieldPlatformVerdict, Op: domain.FilterOpIn, Values: []string{"available"}, ProbeKind: probeKind(domain.ProbeKindStreaming), Platform: "netflix"}, wantObs: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := &domain.NodeFilterSpec{Conditions: []domain.FilterCondition{tc.condition}}
			if got := policy.RequiresEvidence(spec); !got {
				t.Fatalf("RequiresEvidence = false for %+v", tc.condition)
			}
			sources, observations := spec.EvidenceDependencies()
			if sources != tc.wantSource || observations != tc.wantObs {
				t.Fatalf("dependencies = sources:%t observations:%t, want sources:%t observations:%t", sources, observations, tc.wantSource, tc.wantObs)
			}
		})
	}
}

func probeKind(kind domain.ProbeKind) *domain.ProbeKind { return &kind }
