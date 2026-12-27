package http

import (
	"encoding/json"
	"net/http"
	"strings"

	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/domain"
)

// preflight evaluates publication preflight diagnostics for a target compiler without creating a publication.
func (h publicationAdminHandler) preflight(w http.ResponseWriter, r *http.Request) {
	// Preflight must evaluate the same optional-group projection as preview.
	var body previewPublicationRequest
	if r.Method == http.MethodPost {
		if r.Body != nil && r.ContentLength != 0 {
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				WriteError(w, r, http.StatusUnprocessableEntity, "invalid_json", "Invalid JSON request body")
				return
			}
		}
	} else {
		query := r.URL.Query()
		body.Target = query.Get("target")
		body.RevisionID = query.Get("revision_id")
		for _, option := range []struct {
			name string
			flag *bool
		}{
			{"prune_unavailable_optional_groups", &body.PruneUnavailableOptionalGroups},
			{"omit_unavailable_optional_groups", &body.OmitUnavailableOptionalGroups},
		} {
			if values, ok := query[option.name]; ok {
				if len(values) != 1 || (values[0] != "true" && values[0] != "false") {
					WriteError(w, r, http.StatusBadRequest, "invalid_query", option.name+" must be true or false")
					return
				}
				*option.flag = values[0] == "true"
			}
		}
	}

	target := strings.TrimSpace(body.Target)
	if target == "" {
		WriteError(w, r, http.StatusUnprocessableEntity, "invalid_target", "Target compiler is required")
		return
	}

	cmd := publication.PreflightCommand{
		Target:                         domain.CompilerTarget(target),
		RevisionID:                     strings.TrimSpace(body.RevisionID),
		PruneUnavailableOptionalGroups: body.PruneUnavailableOptionalGroups,
		OmitUnavailableOptionalGroups:  body.OmitUnavailableOptionalGroups,
		ActorKind:                      requestActorKind(r),
		RequestID:                      GetRequestID(r.Context()),
	}

	res, err := h.service.Preflight(r.Context(), cmd)
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}

	WriteSuccess(w, r, http.StatusOK, res)
}
