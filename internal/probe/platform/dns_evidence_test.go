package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsruntime"
)

type dnsEvidenceTransport func(*http.Request) (*http.Response, error)

func (f dnsEvidenceTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestResponseDNSStageEvidenceIsRequestScopedAndSafe(t *testing.T) {
	errStage := &dnsruntime.StageError{Stage: "node_address", Code: "dns_lookup_timeout", Observed: []domain.ProbeDNSLookup{{Stage: "node_address", Method: "lookup_ipv4", Code: "dns_lookup_timeout", Count: 1}}}
	client := &http.Client{Transport: dnsEvidenceTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/failure" {
			return nil, fmt.Errorf("private://secret?key=synthetic-secret: %w", errStage)
		}
		return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader("denied")), Header: make(http.Header), Request: req}, nil
	})}
	recorder := &ResponseRecorder{}
	client = BudgetClient(client, context.Background(), NewBodyBudget(1000), recorder, nil)
	var wg sync.WaitGroup
	for _, path := range []string{"/failure", "/success"} {
		wg.Add(1)
		go func(path string) {
			defer wg.Done()
			r, _ := client.Get("http://private.test" + path + "?token=synthetic-secret")
			if r != nil {
				_, _ = io.Copy(io.Discard, r.Body)
				r.Body.Close()
			}
		}(path)
	}
	wg.Wait()
	rows, _ := recorder.Snapshot()
	if len(rows) != 2 {
		t.Fatal("lost responses")
	}
	for _, row := range rows {
		if row.Status == 403 {
			if row.Reason != "" || row.DNSQuery != nil {
				t.Fatal("last DNS failure assigned to HTTP sibling")
			}
		} else {
			if row.Reason != "dns_lookup_timeout" || row.DNSQuery == nil || !row.DNSQuery.Environment || row.DNSQuery.Stage != "node_address" {
				t.Fatalf("typed error lost: %+v", row)
			}
			row.DNSQuery.Observed[0].Code = "synthetic-secret" // snapshot must be independent
		}
	}
	rows, _ = recorder.Snapshot()
	b, _ := json.Marshal(rows)
	for _, secret := range []string{"private.test", "private://", "synthetic-secret"} {
		if strings.Contains(string(b), secret) {
			t.Fatal("raw secret or mutable snapshot escaped")
		}
	}
	if ResponseReason(errors.Join(errStage, context.Canceled)) != "cancelled" || ResponseReason(errors.Join(errStage, context.DeadlineExceeded)) != "deadline_exceeded" || ResponseReason(errors.Join(errStage, ErrBodyBudget)) != "budget_not_executed" {
		t.Fatal("DNS masked request control")
	}
}
