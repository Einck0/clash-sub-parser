package domain_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"clash-sub-parser/internal/domain"
)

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
