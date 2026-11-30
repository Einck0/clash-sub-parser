package http_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"clash-sub-parser/internal/domain"
	transporthttp "clash-sub-parser/internal/transport/http"
)

func TestWriteDomainErrorExposesOnlySafeProbeAdmissionDetails(t *testing.T) {
	runID := domain.MustNewUUIDv7()
	const deadline = "2026-12-01T03:04:05.123456789Z"
	privateDetails := map[string]string{
		"run_id": runID, "state": "queued", "deadline_at": deadline,
		"token": "fixture-private-token", "connection": "fixture-private-connection",
		"sql": "fixture-private-query", "cycle_path": "fixture-private-cycle",
	}
	want := map[string]any{"run_id": runID, "state": "queued", "deadline_at": deadline}
	for _, tc := range []struct {
		name     string
		category domain.ErrorCategory
		code     string
		details  map[string]string
		want     map[string]any
	}{
		{"foreign owner", domain.CategoryConflict, "execution_owner_unconfirmed", privateDetails, want},
		{"start failure", domain.CategoryConflict, "execution_start_failed", privateDetails, want},
		{"other conflict remains private", domain.CategoryConflict, "other_conflict", privateDetails, nil},
		{"wrong category remains private", domain.CategoryValidation, "execution_owner_unconfirmed", privateDetails, nil},
		{"malformed metadata remains private", domain.CategoryConflict, "execution_owner_unconfirmed", map[string]string{
			"run_id": "fixture-private-run", "state": "fixture-private-state", "deadline_at": "fixture-private-time",
		}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := &domain.DomainError{Category: tc.category, Code: tc.code, Message: "Probe could not start", Details: tc.details}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/probes/runs", nil)
			req.Header.Set(transporthttp.RequestIDHeader, "probe-details-request")
			w := httptest.NewRecorder()
			transporthttp.WriteDomainError(w, req, fmt.Errorf("wrapped: %w", err))
			wantStatus := http.StatusConflict
			if tc.category == domain.CategoryValidation {
				wantStatus = http.StatusUnprocessableEntity
			}
			var response transporthttp.ErrorResponse
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if w.Code != wantStatus || response.Code != tc.code || response.RequestID != "probe-details-request" || !reflect.DeepEqual(response.Details, tc.want) {
				t.Fatalf("safe admission metadata lost: status=%d response=%+v want details=%v", w.Code, response, tc.want)
			}
			if strings.Contains(w.Body.String(), "fixture-private") {
				t.Fatalf("private domain details escaped: %s", w.Body.String())
			}
		})
	}
}

func TestWriteDomainErrorRetainsExistingStructuredConflictFields(t *testing.T) {
	revision := int64(7)
	err := domain.NewConflictError("revision_conflict", "Revision changed")
	err.CyclePath, err.CurrentRevision, err.Field = []string{"a", "b", "a"}, &revision, "revision"
	err.Details = map[string]string{"token": "fixture-private-token", "field": "fixture-private-field"}
	w := httptest.NewRecorder()
	transporthttp.WriteDomainError(w, httptest.NewRequest(http.MethodPost, "/", nil), err)
	var response transporthttp.ErrorResponse
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusConflict || response.Field != "revision" || response.CurrentRevision == nil || *response.CurrentRevision != revision || !reflect.DeepEqual(response.CyclePath, err.CyclePath) {
		t.Fatalf("existing conflict contract lost: %+v", response)
	}
	want := map[string]any{"cycle_path": []any{"a", "b", "a"}, "current_revision": float64(7), "field": "revision"}
	if !reflect.DeepEqual(response.Details, want) || strings.Contains(w.Body.String(), "fixture-private") {
		t.Fatalf("existing structured fields were replaced by private details: %+v", response)
	}
}
