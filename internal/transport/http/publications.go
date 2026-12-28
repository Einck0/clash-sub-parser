package http

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"clash-sub-parser/internal/application/publication"
	"clash-sub-parser/internal/compiler"
	"clash-sub-parser/internal/domain"
)

type publicationAdminHandler struct {
	service *publication.Service
}

func truncateSafe(value string, limit int) (string, bool) {
	runes := []rune(value)
	if len(runes) <= limit {
		return value, false
	}
	return string(runes[:limit]) + "…", true
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func setSafeManifestHeaders(w http.ResponseWriter, manifest *domain.PublicationManifest) {
	if manifest == nil {
		return
	}
	const maxExcludedItems = 64
	// The proxy's first response buffer holds the entire header block, not
	// just this field. Leave room in a 4 KiB buffer for the status line,
	// digests, userinfo, request ID and net/http's Date/Content-Length fields.
	const maxHeaderBytes = 2048

	truncated := len(manifest.Excluded) > maxExcludedItems
	excluded := make([]domain.ManifestExcludedNode, 0, minInt(len(manifest.Excluded), maxExcludedItems))
	for _, item := range manifest.Excluded {
		if len(excluded) >= maxExcludedItems {
			break
		}
		reason := domain.RedactSensitiveInfo(item.Reason)
		for _, marker := range []string{"http://", "https://", "server=", "server:", "url=", "url:", "password=", "password:", "token=", "token:", "secret=", "secret:"} {
			reason = strings.ReplaceAll(reason, marker, "[redacted]")
		}
		nodeID, nodeTrunc := truncateSafe(domain.RedactSensitiveInfo(item.NodeID), 128)
		code, codeTrunc := truncateSafe(item.Code, 80)
		safeReason, reasonTrunc := truncateSafe(reason, 240)
		if nodeTrunc || codeTrunc || reasonTrunc {
			truncated = true
		}
		// Management-only display names must not enter public subscription headers.
		excluded = append(excluded, domain.ManifestExcludedNode{
			NodeID: nodeID,
			Code:   code,
			Reason: safeReason,
		})
	}

	buildPayload := func(items []domain.ManifestExcludedNode, isTrunc bool) []byte {
		payload := struct {
			Target        domain.CompilerTarget         `json:"target"`
			IncludedCount int                           `json:"included_count"`
			ExcludedCount int                           `json:"excluded_count"`
			Truncated     bool                          `json:"truncated,omitempty"`
			Excluded      []domain.ManifestExcludedNode `json:"excluded"`
		}{
			Target:        manifest.Target,
			IncludedCount: manifest.NodeCount,
			ExcludedCount: manifest.ExcludedCount,
			Truncated:     isTrunc,
			Excluded:      items,
		}
		b, _ := json.Marshal(payload)
		return b
	}

	encoded := buildPayload(excluded, truncated)
	encodedHeader := base64.RawURLEncoding.EncodeToString(encoded)
	for len(encodedHeader) > maxHeaderBytes && len(excluded) > 0 {
		truncated = true
		excluded = excluded[:len(excluded)-1]
		encoded = buildPayload(excluded, true)
		encodedHeader = base64.RawURLEncoding.EncodeToString(encoded)
	}
	if len(encodedHeader) > maxHeaderBytes {
		encoded = buildPayload([]domain.ManifestExcludedNode{}, true)
		encodedHeader = base64.RawURLEncoding.EncodeToString(encoded)
	}
	w.Header().Set("X-Export-Manifest", encodedHeader)
}

type previewPublicationRequest struct {
	Target                         string `json:"target"`
	RevisionID                     string `json:"revision_id,omitempty"`
	PruneUnavailableOptionalGroups bool   `json:"prune_unavailable_optional_groups,omitempty"`
	OmitUnavailableOptionalGroups  bool   `json:"omit_unavailable_optional_groups,omitempty"`
}

// registerPublicationRoutes exposes generation diagnostics and immediate preview.
func registerPublicationRoutes(r chi.Router, service *publication.Service) {
	if service == nil {
		return
	}
	h := publicationAdminHandler{service: service}

	r.Route("/publications", func(sub chi.Router) {
		sub.Post("/preview", h.preview)
		sub.Post("/preflight", h.preflight)
		sub.Get("/preflight", h.preflight)
	})
}

func (h publicationAdminHandler) preview(w http.ResponseWriter, r *http.Request) {
	var body previewPublicationRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		WriteError(w, r, http.StatusUnprocessableEntity, "invalid_json", "Invalid JSON request body")
		return
	}

	target := domain.CompilerTarget(strings.TrimSpace(body.Target))
	if target == "" {
		WriteError(w, r, http.StatusUnprocessableEntity, "invalid_target", "Target compiler is required")
		return
	}

	query := publication.PreviewQuery{
		Target:                         target,
		RevisionID:                     strings.TrimSpace(body.RevisionID),
		PruneUnavailableOptionalGroups: body.PruneUnavailableOptionalGroups,
		OmitUnavailableOptionalGroups:  body.OmitUnavailableOptionalGroups,
		ActorKind:                      requestActorKind(r),
		RequestID:                      GetRequestID(r.Context()),
	}

	res, err := h.service.Preview(r.Context(), query)
	if err != nil {
		var capabilityErr *publication.CapabilityValidationError
		if errors.As(err, &capabilityErr) {
			// Capability diagnostics can contain user-controlled node/group names.
			// Redact a response copy without mutating the original diagnostics.
			diagnostics := make([]compiler.CapabilityDiagnostic, len(capabilityErr.Diagnostics))
			for i, diagnostic := range capabilityErr.Diagnostics {
				diagnostic.Message = sanitizeErrorMessage(diagnostic.Message)
				diagnostics[i] = diagnostic
			}
			w.Header().Set("Cache-Control", "no-store")
			resp := map[string]any{
				"code":       capabilityErr.Code,
				"message":    sanitizeErrorMessage(capabilityErr.Message),
				"request_id": GetRequestID(r.Context()),
				"details": map[string]any{
					"diagnostics": diagnostics,
				},
			}
			WriteJSON(w, http.StatusUnprocessableEntity, resp)
			return
		}
		if writePublicationPreflightError(w, r, err) {
			return
		}
		WriteDomainError(w, r, err)
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Query().Get("format") == "raw" {
		setSafeManifestHeaders(w, &res.Manifest)
		w.Header().Set("Content-Type", res.ContentType)
		w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=%q", res.Filename))
		w.Header().Set("ETag", fmt.Sprintf("%q", res.ContentDigest))
		w.Header().Set("X-Content-Digest", res.ContentDigest)
		w.Header().Set("X-Snapshot-Digest", res.SnapshotDigest)
		w.Header().Set("X-Export-Excluded-Count", fmt.Sprint(res.Manifest.ExcludedCount))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(res.Content)
		return
	}

	data := map[string]any{
		"target":          res.Target,
		"snapshot_digest": res.SnapshotDigest,
		"content_digest":  res.ContentDigest,
		"content":         string(res.Content),
		"content_type":    res.ContentType,
		"filename":        res.Filename,
		"manifest":        res.Manifest,
		"diagnostics":     res.Diagnostics,
	}
	if res.FilterCounts != nil {
		data["filter_counts"] = res.FilterCounts
	}
	WriteSuccess(w, r, http.StatusOK, data)
}

// writePublicationPreflightError keeps preview rejections (including raw format)
// in the same JSON envelope. Only the known filter diagnostic needs
// a fixed public message; never serialize an underlying repository error.
func writePublicationPreflightError(w http.ResponseWriter, r *http.Request, err error) bool {
	var preflightErr *publication.PreflightError
	if !errors.As(err, &preflightErr) {
		return false
	}
	diagnostics := make([]publication.PreflightDiagnostic, len(preflightErr.Result.Diagnostics))
	for i, d := range preflightErr.Result.Diagnostics {
		if d.Code == "filtered_nodes_empty" {
			d.Message = "Configured node filters left no exportable nodes; check filter conditions and probe observations"
			d.Target = ""
		} else {
			d.Message = sanitizeErrorMessage(d.Message)
		}
		diagnostics[i] = d
	}
	w.Header().Set("Cache-Control", "no-store")
	WriteJSON(w, http.StatusConflict, map[string]any{
		"code":            "publication_preflight_rejected",
		"message":         "Publication preflight rejected",
		"request_id":      GetRequestID(r.Context()),
		"policy_revision": preflightErr.Result.PolicyRevision,
		"diagnostics":     diagnostics,
	})
	return true
}
