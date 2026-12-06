package http

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"clash-sub-parser/internal/compiler"
	"clash-sub-parser/internal/domain"
)

// SuccessResponse defines the standard success envelope {"data": ...}.
type SuccessResponse[T any] struct {
	Data T `json:"data"`
}

// ErrorResponse defines the standard error envelope {"code": "...", "message": "...", "request_id": "..."}.
type ErrorResponse struct {
	Code            string         `json:"code"`
	Message         string         `json:"message"`
	RequestID       string         `json:"request_id"`
	Details         map[string]any `json:"details,omitempty"`
	CyclePath       []string       `json:"cycle_path,omitempty"`
	CurrentRevision *int64         `json:"current_revision,omitempty"`
	CurrentVersion  *int64         `json:"current_version,omitempty"`
	ExpectedVersion *int64         `json:"expected_version,omitempty"`
	Scope           string         `json:"scope,omitempty"`
	Field           string         `json:"field,omitempty"`
}

// PaginatedData holds standard pagination items and metadata.
type PaginatedData[T any] struct {
	Items    []T `json:"items"`
	Page     int `json:"page"`
	PageSize int `json:"page_size"`
	Total    int `json:"total"`
}

const (
	DefaultPageSize = 50
	MaxPageSize     = 100
)

// WriteJSON sends a JSON response with the given status code.
func WriteJSON(w http.ResponseWriter, statusCode int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(payload)
}

// WriteSuccess writes a standard {"data": ...} response.
func WriteSuccess(w http.ResponseWriter, r *http.Request, statusCode int, data any) {
	WriteJSON(w, statusCode, SuccessResponse[any]{Data: data})
}

// sanitizeErrorMessage redacts sensitive information and scrubs internal database or runtime artifacts.
func sanitizeErrorMessage(msg string) string {
	redacted := domain.RedactSensitiveInfo(msg)

	// Clean database details if they appear
	if strings.Contains(redacted, "sqlite3:") || strings.Contains(redacted, "SQL logic error") {
		return "A database constraint or integrity error occurred"
	}
	return redacted
}

// WriteError writes a standard {"code": "...", "message": "...", "request_id": "..."} response.
// Message is automatically redacted to prevent secret leaks.
func WriteError(w http.ResponseWriter, r *http.Request, statusCode int, code, message string) {
	reqID := GetRequestID(r.Context())
	if reqID == "" {
		reqID = r.Header.Get(RequestIDHeader)
	}

	sanitizedMsg := sanitizeErrorMessage(message)

	WriteJSON(w, statusCode, ErrorResponse{
		Code:      code,
		Message:   sanitizedMsg,
		RequestID: reqID,
	})
}

// WriteDomainError maps domain errors to standard HTTP status codes and responses.
func WriteDomainError(w http.ResponseWriter, r *http.Request, err error) {
	var domErr *domain.DomainError
	if errors.As(err, &domErr) {
		statusCode := http.StatusInternalServerError
		switch domErr.Category {
		case domain.CategoryValidation:
			statusCode = http.StatusUnprocessableEntity
		case domain.CategoryNotFound:
			statusCode = http.StatusNotFound
		case domain.CategoryConflict:
			statusCode = http.StatusConflict
		case domain.CategoryUnauthorized:
			statusCode = http.StatusUnauthorized
		case domain.CategoryForbidden, domain.CategorySecurity:
			statusCode = http.StatusForbidden
		case domain.CategoryInternal:
			statusCode = http.StatusInternalServerError
		}
		reqID := GetRequestID(r.Context())
		if reqID == "" {
			reqID = r.Header.Get(RequestIDHeader)
		}
		details := make(map[string]any)
		// Only these admission conflicts expose accepted-run correlation data.
		// Other domain details can contain credentials or internal diagnostics.
		if domErr.Category == domain.CategoryConflict && (domErr.Code == "execution_owner_unconfirmed" || domErr.Code == "execution_start_failed") {
			if id := domErr.Details["run_id"]; domain.ValidateUUIDv7(id) == nil {
				details["run_id"] = id
			}
			if state := domain.ProbeRunState(domErr.Details["state"]); state.IsValid() {
				details["state"] = string(state)
			}
			if deadline, err := time.Parse(time.RFC3339Nano, domErr.Details["deadline_at"]); err == nil {
				details["deadline_at"] = deadline.UTC().Format(time.RFC3339Nano)
			}
		}
		if len(domErr.CyclePath) > 0 || domErr.CurrentRevision != nil || domErr.CurrentVersion != nil || domErr.ExpectedVersion != nil || domErr.Scope != "" || domErr.Field != "" {
			if len(domErr.CyclePath) > 0 {
				details["cycle_path"] = domErr.CyclePath
			}
			if domErr.CurrentRevision != nil {
				details["current_revision"] = *domErr.CurrentRevision
			}
			if domErr.CurrentVersion != nil {
				details["current_version"] = *domErr.CurrentVersion
			}
			if domErr.ExpectedVersion != nil {
				details["expected_version"] = *domErr.ExpectedVersion
			}
			if domErr.Scope != "" {
				details["scope"] = domErr.Scope
			}
			if domErr.Field != "" {
				details["field"] = domErr.Field
			}
		}
		WriteJSON(w, statusCode, ErrorResponse{
			Code:            domErr.Code,
			Message:         sanitizeErrorMessage(domErr.Message),
			RequestID:       reqID,
			Details:         details,
			CyclePath:       domErr.CyclePath,
			CurrentRevision: domErr.CurrentRevision,
			CurrentVersion:  domErr.CurrentVersion,
			ExpectedVersion: domErr.ExpectedVersion,
			Scope:           domErr.Scope,
			Field:           domErr.Field,
		})
		return
	}

	var capErr *compiler.CapabilityError
	if errors.As(err, &capErr) && capErr != nil {
		WriteError(w, r, http.StatusUnprocessableEntity, "unsupported_target_capability", sanitizeErrorMessage(capErr.Error()))
		return
	}

	// Unknown error: treat as internal server error and avoid leaking raw error details
	WriteError(w, r, http.StatusInternalServerError, "internal_error", "An internal error occurred")
}

// WritePaginated writes a paginated items envelope inside the data wrapper.
func WritePaginated[T any](w http.ResponseWriter, r *http.Request, items []T, page, pageSize, total int) {
	if items == nil {
		items = make([]T, 0)
	}
	WriteSuccess(w, r, http.StatusOK, PaginatedData[T]{
		Items:    items,
		Page:     page,
		PageSize: pageSize,
		Total:    total,
	})
}

// ParsePagination extracts page and page_size from request query parameters.
// Defaults: page = 1, page_size = 50. Maximum page_size = 100.
// If page_size > 100, returns a validation domain error.
func ParsePagination(r *http.Request) (int, int, error) {
	return ParsePaginationWithLimit(r, MaxPageSize)
}

// ParsePaginationWithLimit extracts page and page_size from request query parameters with a custom max limit.
// Defaults: page = 1, page_size = DefaultPageSize. If maxLimit <= 0, MaxPageSize is used.
// If page_size > maxLimit, returns a validation domain error.
func ParsePaginationWithLimit(r *http.Request, maxLimit int) (int, int, error) {
	if maxLimit <= 0 {
		maxLimit = MaxPageSize
	}

	page := 1
	pageSize := DefaultPageSize

	q := r.URL.Query()
	if pageStr := q.Get("page"); pageStr != "" {
		p, err := strconv.Atoi(pageStr)
		if err != nil || p < 1 {
			return 0, 0, domain.NewValidationError("invalid_page", "page must be a positive integer greater than or equal to 1")
		}
		page = p
	}

	if pageSizeStr := q.Get("page_size"); pageSizeStr != "" {
		ps, err := strconv.Atoi(pageSizeStr)
		if err != nil || ps < 1 {
			return 0, 0, domain.NewValidationError("invalid_page_size", "page_size must be a positive integer")
		}
		if ps > maxLimit {
			return 0, 0, domain.NewValidationError("invalid_page_size", fmt.Sprintf("page_size exceeds maximum allowed limit of %d", maxLimit))
		}
		pageSize = ps
	}

	return page, pageSize, nil
}
