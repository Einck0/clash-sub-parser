package http_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProbeSubmissionHTTPRejectsInvalidSemanticsAndConflictingRetry(t *testing.T) {
	router, runs, _, _ := newProbeRouter()
	post := func(key, body string) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/api/v1/probes/runs", strings.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+probeTestAdminToken)
		request.Header.Set("Idempotency-Key", key)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		return response
	}
	for _, tc := range []struct {
		name, body, code string
	}{
		{"empty selection", `{"target":"selected","node_logical_ids":[],"kinds":["baseline"]}`, "empty_probe_selection"},
		{"all plus IDs", `{"target":"all","node_logical_ids":["node"]}`, "invalid_probe_target"},
		{"unknown kind", `{"target":"selected","node_logical_ids":["node"],"kinds":["baseline","typo"]}`, "invalid_probe_kind"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := post(tc.name, tc.body)
			var problem struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &problem); err != nil {
				t.Fatal(err)
			}
			if response.Code != http.StatusUnprocessableEntity || problem.Code != tc.code {
				t.Fatalf("status=%d problem=%+v, want 422/%s", response.Code, problem, tc.code)
			}
		})
	}
	runs.mu.Lock()
	count := len(runs.data)
	runs.mu.Unlock()
	if count != 0 {
		t.Fatalf("invalid submission left %d runs", count)
	}
	body := `{"target":"selected","node_logical_ids":["node"],"kinds":["baseline"]}`
	first := post("http-fingerprint", body)
	if first.Code != http.StatusCreated {
		t.Fatalf("initial submit: %d %s", first.Code, first.Body.String())
	}
	retry := post("http-fingerprint", body)
	if retry.Code != http.StatusCreated {
		t.Fatalf("same-payload retry: %d %s", retry.Code, retry.Body.String())
	}
	var firstBody, retryBody struct {
		Data struct {
			RunID string `json:"run_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &firstBody); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(retry.Body.Bytes(), &retryBody); err != nil {
		t.Fatal(err)
	}
	if firstBody.Data.RunID == "" || firstBody.Data.RunID != retryBody.Data.RunID {
		t.Fatalf("retry identities differ: %+v %+v", firstBody, retryBody)
	}
	conflict := post("http-fingerprint", `{"target":"selected","node_logical_ids":["node"],"kinds":["geo"]}`)
	var problem struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(conflict.Body.Bytes(), &problem); err != nil {
		t.Fatal(err)
	}
	if conflict.Code != http.StatusConflict || problem.Code != "idempotency_payload_conflict" {
		t.Fatalf("different-payload retry: %d %s", conflict.Code, conflict.Body.String())
	}
	runs.mu.Lock()
	count = len(runs.data)
	runs.mu.Unlock()
	if count != 1 {
		t.Fatalf("idempotent/conflicting retries left %d runs", count)
	}
}
