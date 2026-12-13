package domain_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"clash-sub-parser/internal/domain"
)

func TestDNSUnavailableRoleAllowlist(t *testing.T) {
	input := &domain.ProbeDNSQueryEvidence{Stage: "target_address", Code: "dns_role_unavailable", Environment: false}
	for _, method := range []string{"lookup_ip", "lookup_ipv4", "lookup_ipv6", "resolve_ech", "exchange"} {
		input.Observed = append(input.Observed, domain.ProbeDNSLookup{Stage: "target_address", Method: method, Code: "dns_role_unavailable", Count: 1})
	}
	input.Observed = append(input.Observed,
		domain.ProbeDNSLookup{Stage: "node_address", Method: "lookup_ipv4", Code: "dns_role_unavailable", Count: 1},
		domain.ProbeDNSLookup{Stage: "target_address", Method: "lookup_ipv4", Code: "address_returned", Count: 1},
		domain.ProbeDNSLookup{Stage: "target_address", Method: "SECRET", Code: "dns_role_unavailable", Count: 1},
	)
	got := domain.SanitizeProbeDNSQueryEvidence(input)
	if !got.Environment || got.Stage != "target_address" || got.Code != "dns_role_unavailable" || len(got.Observed) != 5 {
		t.Fatalf("unavailable role or method allowlist lost: %+v", got)
	}
	invalid := domain.SanitizeProbeDNSQueryEvidence(&domain.ProbeDNSQueryEvidence{Stage: "node_address", Code: "dns_role_unavailable", Environment: true})
	if invalid.Environment || invalid.Stage != "" || invalid.Code != "" {
		t.Fatalf("unavailable role wrongly attributed to node DNS: %+v", invalid)
	}
}

func TestDNSQueryAllowlistBoundsAndLeaseSeparation(t *testing.T) {
	input := &domain.ProbeDNSQueryEvidence{Stage: "node_address", Code: "node_dns_no_address", Environment: true, Observed: []domain.ProbeDNSLookup{
		{Stage: "node_address", Method: "lookup_ipv4", Code: "node_dns_no_address", Count: 200},
		{Stage: "node_address", Method: "lookup_ipv4", Code: "node_dns_no_address", Count: 200},
		{Stage: "ech", Method: "resolve_ech", Code: "ech_material_returned", Count: 1},
		{Stage: "ech", Method: "https://secret.test/query", Code: "ech_material_returned", Count: 1},
		{Stage: "node_address", Method: "lookup_ipv4", Code: "192.0.2.100-secret", Count: 1},
	}}
	got := domain.SanitizeProbeDNSQueryEvidence(input)
	if got.Environment || len(got.Observed) != 2 || got.Observed[1].Count != 255 {
		t.Fatal("allowlist/saturation lost")
	}
	if got.Observed[0].Code != "ech_material_returned" {
		t.Fatal("material changed to ECH acceptance")
	}
	detail := domain.SanitizeSafeDetail(map[string]any{"dns_query": input, "dns_source": "saved", "dns_revision": int64(7)})
	if detail.DNS == nil || detail.DNS.SettingsRevision != 7 || detail.DNSQuery == nil || detail.DNSQuery.Environment {
		t.Fatal("provenance and query facts not independent")
	}
	b, _ := json.Marshal(detail)
	if strings.Contains(string(b), "secret") || strings.Contains(string(b), "192.0.2") {
		t.Fatal("unsafe lookup diagnostic persisted")
	}
	input.Observed[0].Code = "secret"
	if !reflect.DeepEqual(got, detail.DNSQuery) {
		t.Fatal("mutable input changed persisted snapshot")
	}
	tooMany := &domain.ProbeDNSQueryEvidence{Observed: make([]domain.ProbeDNSLookup, 65)}
	if len(domain.SanitizeProbeDNSQueryEvidence(tooMany).Observed) != 0 {
		t.Fatal("oversized observation list admitted")
	}
	unknown := domain.SanitizeProbeDNSQueryEvidence(&domain.ProbeDNSQueryEvidence{Stage: "ech", Code: "ech_record_missing", Environment: true})
	if unknown.Code != "" || unknown.Environment {
		t.Fatal("unsupported inference admitted")
	}
}
