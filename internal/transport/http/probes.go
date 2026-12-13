package http

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"clash-sub-parser/internal/application/probe"
	"clash-sub-parser/internal/domain"
)

type probeHandler struct {
	service      *probe.Service
	runs         domain.ProbeRunRepository
	observations domain.ProbeObservationRepository
	audit        domain.AuditRepository
}

type createProbeRunRequest struct {
	Target         string             `json:"target"`
	ConfigRevision string             `json:"config_revision"`
	Deadline       *time.Time         `json:"deadline"`
	NodeLogicalIDs []string           `json:"node_logical_ids"`
	Kinds          []domain.ProbeKind `json:"kinds"`
	ManualSpeed    bool               `json:"manual_speed"`
}

func registerProbeRoutes(r chi.Router, service *probe.Service, runs domain.ProbeRunRepository, observations domain.ProbeObservationRepository, audit domain.AuditRepository) {
	if service == nil || runs == nil || observations == nil {
		return
	}
	h := probeHandler{service: service, runs: runs, observations: observations, audit: audit}
	r.Post("/probes/runs", h.create)
	r.Get("/probes/runs", h.list)
	r.Get("/probes/runs/{run_id}", h.get)
	r.Post("/probes/runs/{run_id}/cancel", h.cancel)
	r.Get("/probes/runs/{run_id}/observations", h.runObservations)
	r.Get("/probes/runs/{run_id}/items", h.runItems)
	r.Get("/probes/runs/{run_id}/observations/{observation_id}", h.runObservation)
	r.Get("/nodes/{logical_id}/observations", h.nodeObservations)

	// Node probe pool status & periodic schedule management routes
	r.Get("/probes/pool", h.getPoolStatus)
	r.Get("/probes/schedule", h.getSchedule)
	r.Put("/probes/schedule", h.updateSchedule)
	r.Post("/probes/schedule/trigger", h.triggerSchedule)
	r.Get("/probes/batches", h.listBatches)
	r.Get("/probes/batches/{batch_id}", h.getBatch)
	r.Post("/probes/batches/{batch_id}/cancel", h.cancelBatch)
}

func (h probeHandler) create(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		WriteDomainError(w, r, domain.NewValidationError("missing_idempotency_key", "Idempotency-Key header is required"))
		return
	}
	var body createProbeRunRequest
	if err := decodeJSON(w, r, &body); err != nil {
		return
	}
	deadline := time.Time{}
	if body.Deadline != nil {
		deadline = body.Deadline.UTC()
	}
	actor := "default"
	if auth := GetAuthContext(r.Context()); auth != nil && strings.TrimSpace(auth.Subject) != "" {
		actor = auth.Subject
	}
	_, existingErr := h.runs.GetByIdempotencyKey(r.Context(), actor, key)
	alreadyExists := existingErr == nil
	run, err := h.service.Create(r.Context(), probe.CreateRunCommand{
		ActorScope: actor, IdempotencyKey: key, ConfigRevision: body.ConfigRevision,
		Deadline: deadline, NodeLogicalIDs: body.NodeLogicalIDs, Kinds: body.Kinds, ManualSpeed: body.ManualSpeed, Target: body.Target,
	})
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}
	if !alreadyExists {
		h.recordAudit(r, "probe_run.create", domain.AuditResultSuccess, "run_id="+run.ID)
	}
	// Producer ownership is decided synchronously; execution stays asynchronous.
	// A foreign persisted plan must never get a fake 201 start.
	if !run.IsTerminal() {
		if err := h.service.StartRun(r.Context(), run.ID, body.NodeLogicalIDs, body.Kinds); err != nil {
			WriteDomainError(w, r, err)
			return
		}
	}
	if current, err := h.service.Get(r.Context(), run.ID); err == nil {
		run = current
	}
	respPayload := map[string]any{
		"run_id": run.ID, "state": run.State, "deadline_at": run.DeadlineAt,
	}
	if poolStatus, poolErr := h.service.GetPoolStatus(r.Context()); poolErr == nil && poolStatus != nil {
		respPayload["pool_status"] = poolStatus
	}
	WriteSuccess(w, r, http.StatusCreated, respPayload)
}

func (h probeHandler) getPoolStatus(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("view") == "activity" {
		WriteSuccess(w, r, http.StatusOK, h.service.GetPoolActivity())
		return
	}
	status, err := h.service.GetPoolStatus(r.Context())
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}
	WriteSuccess(w, r, http.StatusOK, status)
}

func (h probeHandler) triggerSchedule(w http.ResponseWriter, r *http.Request) {
	status, err := h.service.TriggerScheduleNow(r.Context())
	if err != nil {
		h.recordAudit(r, "probe_schedule.trigger", domain.AuditResultFailure, "failed to trigger schedule: "+err.Error())
		WriteDomainError(w, r, err)
		return
	}
	h.recordAudit(r, "probe_schedule.trigger", domain.AuditResultSuccess,
		fmt.Sprintf("queue_nodes=%d probing=%d queued=%d scheduled_nodes=%d no_due_tasks=%v",
			status.QueueNodesCount, status.ProbingCount, status.QueuedWaitingCount, status.ScheduledNodes, status.NoDueTasks))
	WriteSuccess(w, r, http.StatusOK, status)
}

func (h probeHandler) list(w http.ResponseWriter, r *http.Request) {
	page, pageSize, err := ParsePagination(r)
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}
	var state *domain.ProbeRunState
	if value := strings.TrimSpace(r.URL.Query().Get("state")); value != "" {
		parsed, parseErr := domain.ParseProbeRunState(value)
		if parseErr != nil {
			WriteDomainError(w, r, parseErr)
			return
		}
		state = &parsed
	}
	items, total, err := h.runs.List(r.Context(), state, page, pageSize)
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}
	for i := range items {
		h.service.AnnotateExecution(&items[i])
	}
	WritePaginated(w, r, items, page, pageSize, total)
}

func (h probeHandler) get(w http.ResponseWriter, r *http.Request) {
	run, err := h.service.Get(r.Context(), chi.URLParam(r, "run_id"))
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}
	WriteSuccess(w, r, http.StatusOK, run)
}

func (h probeHandler) cancel(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "run_id")
	if err := h.service.Cancel(r.Context(), id); err != nil {
		h.recordAudit(r, "probe_run.cancel", domain.AuditResultFailure, "run_id="+id)
		WriteDomainError(w, r, err)
		return
	}
	h.recordAudit(r, "probe_run.cancel", domain.AuditResultSuccess, "run_id="+id)
	WriteSuccess(w, r, http.StatusOK, map[string]any{"run_id": id, "state": domain.ProbeRunStateCancelled})
}

func (h probeHandler) getSchedule(w http.ResponseWriter, r *http.Request) {
	sched, err := h.service.GetSchedule(r.Context())
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}
	WriteSuccess(w, r, http.StatusOK, sched)
}

func (h probeHandler) updateSchedule(w http.ResponseWriter, r *http.Request) {
	var req domain.UpdateProbeScheduleRequest
	if err := decodeJSON(w, r, &req); err != nil {
		return
	}
	updated, err := h.service.UpdateSchedule(r.Context(), req)
	if err != nil {
		h.recordAudit(r, "probe_schedule.update", domain.AuditResultFailure, "failed to update schedule: "+err.Error())
		WriteDomainError(w, r, err)
		return
	}
	h.recordAudit(r, "probe_schedule.update", domain.AuditResultSuccess,
		fmt.Sprintf("enabled=%v kind_intervals_seconds=%v generation=%d", updated.Enabled, updated.KindIntervalsSeconds, updated.Generation))
	WriteSuccess(w, r, http.StatusOK, updated)
}

func (h probeHandler) listBatches(w http.ResponseWriter, r *http.Request) {
	page, pageSize, err := ParsePagination(r)
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}
	batches, total, err := h.service.ListBatches(r.Context(), page, pageSize)
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}
	WritePaginated(w, r, batches, page, pageSize, total)
}

func (h probeHandler) getBatch(w http.ResponseWriter, r *http.Request) {
	batchID := chi.URLParam(r, "batch_id")
	batch, err := h.service.GetBatch(r.Context(), batchID)
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}
	WriteSuccess(w, r, http.StatusOK, batch)
}

func (h probeHandler) cancelBatch(w http.ResponseWriter, r *http.Request) {
	batchID := chi.URLParam(r, "batch_id")
	if err := h.service.CancelBatch(r.Context(), batchID); err != nil {
		h.recordAudit(r, "probe_batch.cancel", domain.AuditResultFailure, "batch_id="+batchID)
		WriteDomainError(w, r, err)
		return
	}
	h.recordAudit(r, "probe_batch.cancel", domain.AuditResultSuccess, "batch_id="+batchID)
	if batch, err := h.service.GetBatch(r.Context(), batchID); err == nil && batch != nil {
		WriteSuccess(w, r, http.StatusOK, batch)
		return
	}
	WriteSuccess(w, r, http.StatusOK, map[string]any{
		"id":    batchID,
		"state": domain.ProbeBatchStateCancelled,
	})
}

func (h probeHandler) recordAudit(r *http.Request, action string, result domain.AuditResult, summary string) {
	if h.audit == nil {
		return
	}
	actor := domain.ActorKindAnonymous
	if auth := GetAuthContext(r.Context()); auth != nil && auth.ActorKind == ActorKindAdmin {
		actor = domain.ActorKindAdmin
	}
	_ = h.audit.Record(r.Context(), &domain.AuditEvent{
		ID:              domain.MustNewUUIDv7(),
		ActorKind:       actor,
		RequestID:       GetRequestID(r.Context()),
		Action:          action,
		Result:          result,
		RedactedSummary: domain.RedactSensitiveInfo(summary),
		CreatedAt:       domain.NowUTC(),
	})
}

func (h probeHandler) runItems(w http.ResponseWriter, r *http.Request) {
	page, pageSize, err := ParsePagination(r)
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}
	id := chi.URLParam(r, "run_id")
	if _, err := h.runs.GetByID(r.Context(), id); err != nil {
		WriteDomainError(w, r, err)
		return
	}
	ledger, ok := h.runs.(domain.ProbeItemRepository)
	if !ok {
		WriteDomainError(w, r, domain.NewConflictError("progress_unavailable", "item progress is unavailable"))
		return
	}
	var items []domain.ProbeItem
	var total int
	nodeIDs := r.URL.Query()["node_logical_id"]
	if len(nodeIDs) > 100 {
		WriteDomainError(w, r, domain.NewValidationError("too_many_item_targets", "read at most 100 node targets per page"))
		return
	}
	if len(nodeIDs) > 0 {
		filtered, ok := h.runs.(domain.ProbeFilteredItemRepository)
		if !ok {
			WriteDomainError(w, r, domain.NewConflictError("progress_unavailable", "filtered item progress is unavailable"))
			return
		}
		items, total, err = filtered.ListItemsForNodes(r.Context(), id, nodeIDs, page, pageSize)
	} else {
		items, total, err = ledger.ListItems(r.Context(), id, page, pageSize)
	}
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}
	WritePaginated(w, r, items, page, pageSize, total)
}

func (h probeHandler) runObservation(w http.ResponseWriter, r *http.Request) {
	observation, err := h.observations.GetByID(r.Context(), chi.URLParam(r, "observation_id"))
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}
	if observation.ProbeRunID != chi.URLParam(r, "run_id") {
		WriteDomainError(w, r, domain.NewNotFoundError("observation_not_found", "observation not found in this run"))
		return
	}
	WriteSuccess(w, r, http.StatusOK, observation)
}

func (h probeHandler) runObservations(w http.ResponseWriter, r *http.Request) {
	page, pageSize, err := ParsePagination(r)
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}
	items, err := h.observations.ListByRun(r.Context(), chi.URLParam(r, "run_id"))
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}
	WritePaginated(w, r, paginateObservations(items, page, pageSize), page, pageSize, len(items))
}

func (h probeHandler) nodeObservations(w http.ResponseWriter, r *http.Request) {
	page, pageSize, err := ParsePagination(r)
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}
	logicalID := chi.URLParam(r, "logical_id")
	if pager, ok := h.observations.(domain.ProbeObservationNodePager); ok {
		items, total, err := pager.ListByNodePaginated(r.Context(), logicalID, page, pageSize)
		if err != nil {
			WriteDomainError(w, r, err)
			return
		}
		WritePaginated(w, r, items, page, pageSize, total)
		return
	}
	items, err := h.observations.ListByNode(r.Context(), logicalID, math.MaxInt32)
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}
	WritePaginated(w, r, paginateObservations(items, page, pageSize), page, pageSize, len(items))
}

func paginateObservations(items []domain.ProbeObservation, page, pageSize int) []domain.ProbeObservation {
	start := (page - 1) * pageSize
	if start >= len(items) {
		return []domain.ProbeObservation{}
	}
	end := start + pageSize
	if end > len(items) {
		end = len(items)
	}
	return items[start:end]
}

func decodeJSON(w http.ResponseWriter, r *http.Request, destination any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		WriteDomainError(w, r, domain.NewValidationError("invalid_json", "request body must be valid JSON"))
		return err
	}
	return nil
}
