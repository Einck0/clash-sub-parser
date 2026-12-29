package http

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"clash-sub-parser/internal/application/inventory"
	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
)

var speedThresholdPattern = regexp.MustCompile(`^([0-9]+(\.[0-9]*)?|\.[0-9]+)([eE][+-]?[0-9]+)?$`)

type nodeHandler struct {
	service      *inventory.Service
	probeService *probe.Service
}

func registerNodeRoutes(r chi.Router, service *inventory.Service, probeService *probe.Service) {
	if service == nil {
		return
	}
	h := nodeHandler{service: service, probeService: probeService}
	r.Get("/nodes", h.list)
	r.Get("/nodes/{logical_id}", h.get)
	r.Get("/nodes/{logical_id}/source-history", h.getSourceHistory)
	r.Patch("/nodes/{logical_id}", h.patchConnection)
	r.Patch("/nodes/{logical_id}/connection", h.patchConnection)
}

// NodeDetailResponse represents the response envelope for single node details with provenance sources.
type NodeDetailResponse struct {
	Node          inventory.NodeView    `json:"node"`
	Sources       []domain.NodeSource   `json:"sources"`
	IPRiskSummary *domain.IPRiskSummary `json:"ip_risk_summary,omitempty"`
}

// Repeated parameters and the existing comma-separated form share validation
// and stable deduplication. Never discard a bad member of an enum selection.
func nodeQuerySet[T ~string](params []string, parse func(string) (T, error)) ([]T, error) {
	var values []T
	seen := make(map[T]bool)
	for _, param := range params {
		for _, part := range strings.Split(param, ",") {
			value, err := parse(strings.TrimSpace(part))
			if err != nil {
				return nil, err
			}
			if !seen[value] && value != "" {
				values = append(values, value)
				seen[value] = true
			}
		}
	}
	return values, nil
}

func (h nodeHandler) list(w http.ResponseWriter, r *http.Request) {
	page := 1
	pageSize := DefaultPageSize

	q := r.URL.Query()
	if pageStr := q.Get("page"); pageStr != "" {
		p, err := strconv.Atoi(pageStr)
		if err != nil || p < 1 {
			WriteDomainError(w, r, domain.NewValidationError("invalid_page", "page must be a positive integer greater than or equal to 1"))
			return
		}
		page = p
	}

	if pageSizeStr := q.Get("page_size"); pageSizeStr != "" {
		ps, err := strconv.Atoi(pageSizeStr)
		if err != nil || ps < 1 {
			WriteDomainError(w, r, domain.NewValidationError("invalid_page_size", "page_size must be a positive integer"))
			return
		}
		// Enforce upper boundary: page_size > 100 is truncated to 100
		if ps > MaxPageSize {
			ps = MaxPageSize
		}
		pageSize = ps
	}

	scopeStr := strings.TrimSpace(q.Get("scope"))
	var scope domain.NodeScope
	if scopeStr == "" {
		scope = domain.NodeScopeEnabledSubscriptions
	} else {
		parsed, err := domain.ParseNodeScope(scopeStr)
		if err != nil {
			WriteError(w, r, http.StatusBadRequest, "invalid_node_scope", err.Error())
			return
		}
		scope = parsed
	}

	filter := domain.NodeFilter{
		Pagination: domain.Pagination{
			Page:     page,
			PageSize: pageSize,
		},
		SortBy:    strings.TrimSpace(q.Get("sort_by")),
		SortOrder: strings.TrimSpace(q.Get("sort_order")),
		Scope:     scope,
	}

	for _, key := range []string{"sort_by", "sort_order"} {
		if len(q[key]) > 1 {
			WriteError(w, r, http.StatusBadRequest, "invalid_"+key, key+" must be a single value")
			return
		}
	}
	switch filter.SortBy {
	case "", "created_at", "display_name", "latency_ms", "speed_kib_s":
	default:
		WriteError(w, r, http.StatusBadRequest, "invalid_sort_by", "sort_by must be created_at, display_name, latency_ms, or speed_kib_s")
		return
	}
	filter.SortOrder = strings.ToLower(filter.SortOrder)
	if filter.SortOrder != "" && filter.SortOrder != "asc" && filter.SortOrder != "desc" {
		WriteError(w, r, http.StatusBadRequest, "invalid_sort_order", "sort_order must be asc or desc")
		return
	}

	text := func(raw string) (string, error) { return raw, nil }
	filter.SubscriptionIDs, _ = nodeQuerySet(q["subscription_id"], text)
	if len(filter.SubscriptionIDs) == 0 {
		filter.SubscriptionIDs, _ = nodeQuerySet(q["sub"], text)
	}

	if activeOnlyStr := q.Get("active_only"); activeOnlyStr == "true" || activeOnlyStr == "1" {
		filter.ActiveOnly = true
	}

	search := strings.TrimSpace(q.Get("search"))
	if search == "" {
		search = strings.TrimSpace(q.Get("search_text"))
	}
	filter.SearchText = search

	var err error
	if filter.Protocols, err = nodeQuerySet(q["protocol"], domain.ParseProtocol); err != nil {
		WriteError(w, r, http.StatusBadRequest, "invalid_protocol", err.Error())
		return
	}
	if filter.NetworkClasses, err = nodeQuerySet(q["network_class"], domain.ParseNetworkClass); err != nil {
		WriteError(w, r, http.StatusBadRequest, "invalid_network_class", err.Error())
		return
	}
	filter.Countries, err = nodeQuerySet(q["exit_region"], func(raw string) (string, error) {
		cond := domain.FilterCondition{Field: domain.FilterFieldExitRegion, Op: domain.FilterOpEquals, Value: raw}
		return raw, cond.Validate()
	})
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "invalid_exit_region", "exit_region must be an uppercase alpha-2 code")
		return
	}
	filter.IPRiskBands, err = nodeQuerySet(q["ip_risk_band"], func(band string) (string, error) {
		if !domain.IsValidIPRiskBand(band) {
			return "", domain.NewValidationError("invalid_ip_risk_band", "ip_risk_band must be low, medium, high, or unknown")
		}
		return band, nil
	})
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "invalid_ip_risk_band", err.Error())
		return
	}
	if values, present := q["ip_risk_score_max"]; present {
		if len(values) != 1 {
			WriteError(w, r, http.StatusBadRequest, "invalid_ip_risk_score_max", "ip_risk_score_max must be a single integer between 0 and 100")
			return
		}
		score, ok := domain.ParseIPRiskScoreInt(values[0])
		if !ok {
			WriteError(w, r, http.StatusBadRequest, "invalid_ip_risk_score_max", "ip_risk_score_max must be an integer between 0 and 100")
			return
		}
		filter.IPRiskScoreMax = &score
	}

	if values, present := q["latency_max_ms"]; present {
		latency, err := strconv.ParseUint(q.Get("latency_max_ms"), 10, 63)
		if len(values) != 1 || err != nil {
			WriteError(w, r, http.StatusBadRequest, "invalid_latency_max_ms", "latency_max_ms must be a single non-negative integer")
			return
		}
		maxMS := int64(latency)
		filter.LatencyMaxMS = &maxMS
	}
	if values, present := q["speed_status"]; present {
		status := strings.ToLower(strings.TrimSpace(q.Get("speed_status")))
		if len(values) != 1 || (status != domain.SpeedStatusMeasured && status != domain.SpeedStatusUnmeasured) {
			WriteError(w, r, http.StatusBadRequest, "invalid_speed_status", "speed_status must be measured or unmeasured")
			return
		}
		filter.SpeedStatus = status
	}

	if values, present := q["speed_min_kib_s"]; present {
		if len(values) != 1 {
			WriteError(w, r, http.StatusBadRequest, "invalid_speed_min_kib_s", "speed_min_kib_s must be a single finite non-negative number")
			return
		}
		decimal := speedThresholdPattern.FindStringSubmatch(values[0])
		speed, err := strconv.ParseFloat(values[0], 64)
		// ParseFloat can round a nonzero significand to zero without an error.
		if decimal == nil || err != nil || math.IsNaN(speed) || math.IsInf(speed, 0) || speed < 0 ||
			(speed == 0 && strings.ContainsAny(decimal[1], "123456789")) {
			WriteError(w, r, http.StatusBadRequest, "invalid_speed_min_kib_s", "speed_min_kib_s must be a single finite non-negative number")
			return
		}
		filter.SpeedMinKiBS = &speed
	}

	if filter.RiskDecisions, err = nodeQuerySet(q["risk_decision"], domain.ParseRiskAction); err != nil {
		WriteError(w, r, http.StatusBadRequest, "invalid_risk_decision", err.Error())
		return
	}
	if filter.RiskBands, err = nodeQuerySet(q["risk_band"], domain.ParseRiskBand); err != nil {
		WriteError(w, r, http.StatusBadRequest, "invalid_risk_band", err.Error())
		return
	}
	if filter.RiskStatuses, err = nodeQuerySet(q["risk_status"], domain.ParseIPRiskStatus); err != nil {
		WriteError(w, r, http.StatusBadRequest, "invalid_risk_status", err.Error())
		return
	}
	filter.RiskProviders, _ = nodeQuerySet(q["risk_provider"], text)
	filter.RiskPolicyRevisions, _ = nodeQuerySet(q["policy_revision"], text)
	if len(filter.RiskPolicyRevisions) > 1 {
		WriteError(w, r, http.StatusBadRequest, "invalid_policy_revision", "choose one policy_revision")
		return
	}
	filter.HealthStatuses, err = nodeQuerySet(q["health_status"], func(raw string) (string, error) {
		status := strings.ToLower(raw)
		if status != "healthy" && status != "unhealthy" && status != "unknown" {
			return "", domain.NewValidationError("invalid_health_status", fmt.Sprintf("invalid health_status '%s'", status))
		}
		return status, nil
	})
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "invalid_health_status", err.Error())
		return
	}

	includeSummary := q.Get("include_summary") == "true" || q.Get("include_summary") == "1"
	var summary *domain.NodeHealthSummary
	var activeIDs []string
	if includeSummary {
		now := domain.NowUTC()
		filter.Now = &now
		if h.probeService != nil {
			activity := h.probeService.GetPoolActivity()
			activeIDs = append(append([]string{}, activity.ProbingNodeIDs...), activity.QueuedNodeIDs...)
		}
		var err error
		summary, err = h.service.SummarizeNodes(r.Context(), filter, activeIDs)
		if err != nil {
			WriteDomainError(w, r, err)
			return
		}
		if summary != nil && h.probeService == nil {
			summary.Probing = nil
		}
	}
	writePage := func(items []inventory.NodeView, total int) {
		if items == nil {
			items = []inventory.NodeView{}
		}
		if !includeSummary {
			WritePaginated(w, r, items, page, pageSize, total)
			return
		}
		WriteSuccess(w, r, http.StatusOK, struct {
			PaginatedData[inventory.NodeView]
			Summary *domain.NodeHealthSummary `json:"summary"`
		}{PaginatedData[inventory.NodeView]{Items: items, Page: page, PageSize: pageSize, Total: total}, summary})
	}

	if state := q.Get("probe_state"); state != "" {
		if state != "active" {
			WriteError(w, r, http.StatusBadRequest, "invalid_probe_state", "probe_state must be active")
			return
		}
		if h.probeService == nil {
			WriteError(w, r, http.StatusServiceUnavailable, "probe_unavailable", "probe service unavailable")
			return
		}
		if !includeSummary {
			activity := h.probeService.GetPoolActivity()
			activeIDs = append(append([]string{}, activity.ProbingNodeIDs...), activity.QueuedNodeIDs...)
		}
		filter.LogicalIDs = activeIDs
		if len(filter.LogicalIDs) == 0 {
			writePage([]inventory.NodeView{}, 0)
			return
		}
	}

	items, total, err := h.service.ListNodesReadModel(r.Context(), filter)
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}

	writePage(items, total)
}

func (h nodeHandler) get(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	logicalID := chi.URLParam(r, "logical_id")
	if strings.TrimSpace(logicalID) == "" {
		WriteDomainError(w, r, domain.NewValidationError("missing_logical_id", "logical_id is required"))
		return
	}

	detail, err := h.service.GetNodeDetailWithRisk(r.Context(), logicalID, "")
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}

	sources := detail.Sources
	if sources == nil {
		sources = make([]domain.NodeSource, 0)
	}

	nodeView := detail.ToNodeView()
	resp := NodeDetailResponse{
		Node:          nodeView,
		Sources:       sources,
		IPRiskSummary: detail.IPRiskSummary,
	}

	WriteSuccess(w, r, http.StatusOK, resp)
}

func (h nodeHandler) getSourceHistory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	logicalID := chi.URLParam(r, "logical_id")
	if logicalID == "" {
		logicalID = chi.URLParam(r, "id")
	}
	logicalID = strings.TrimSpace(logicalID)
	if logicalID == "" {
		WriteDomainError(w, r, domain.NewValidationError("missing_logical_id", "node logical_id is required"))
		return
	}

	data, err := h.service.GetNodeSourceHistory(r.Context(), logicalID)
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}

	WriteSuccess(w, r, http.StatusOK, data)
}

func (h nodeHandler) patchConnection(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	logicalID := strings.TrimSpace(chi.URLParam(r, "logical_id"))
	if logicalID == "" {
		WriteDomainError(w, r, domain.NewValidationError("missing_logical_id", "logical_id is required"))
		return
	}

	var body inventory.NodePatchRequest
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		WriteDomainError(w, r, domain.NewValidationError("invalid_json", "request body must be valid JSON"))
		return
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		WriteDomainError(w, r, domain.NewValidationError("invalid_json", "request body must contain one JSON object"))
		return
	}

	detail, err := h.service.UpdateNodeConnection(r.Context(), inventory.UpdateNodeConnectionCommand{
		LogicalID: logicalID,
		Patch:     body,
		RequestID: GetRequestID(r.Context()),
		ActorKind: requestActorKind(r),
	})
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}

	sources := detail.Sources
	if sources == nil {
		sources = make([]domain.NodeSource, 0)
	}
	nodeView := detail.ToNodeView()
	resp := NodeDetailResponse{
		Node:          nodeView,
		Sources:       sources,
		IPRiskSummary: detail.IPRiskSummary,
	}

	WriteSuccess(w, r, http.StatusOK, resp)
}
