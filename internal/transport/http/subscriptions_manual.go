package http

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"clash-sub-parser/internal/domain"
)

// Decode object tokens instead of maps: duplicate keys and nulls are not omissions.
func manualObject(raw []byte, fields map[string]any, row int) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return domain.ManualInputError(row, "object", "Expected a JSON object")
	}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok {
			return domain.ManualInputError(row, "object", "Invalid JSON object")
		}
		target, exists := fields[name]
		if !exists {
			return domain.ManualInputError(row, "object", "Unknown or duplicate field")
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return domain.ManualInputError(row, name, "Field cannot be null")
		}
		if err := json.Unmarshal(value, target); err != nil {
			return domain.ManualInputError(row, name, "Invalid field type")
		}
		delete(fields, name)
	}
	if _, err := d.Token(); err != nil {
		return domain.ManualInputError(row, "object", "Invalid JSON object")
	}
	if d.Decode(new(any)) != io.EOF {
		return domain.ManualInputError(row, "object", "Expected one JSON object")
	}
	return nil
}

func decodeManualSubscription(w http.ResponseWriter, r *http.Request) (domain.ManualSubscriptionCommand, error) {
	c := domain.ManualSubscriptionCommand{Enabled: true, RequestKey: r.Header.Get("Idempotency-Key"), RequestID: GetRequestID(r.Context()), ActorKind: requestActorKind(r)}
	if auth := GetAuthContext(r.Context()); auth != nil {
		c.ActorSubject = auth.Subject
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		return c, domain.ManualInputError(0, "body", "Request body exceeds the limit or cannot be read")
	}
	var rows []json.RawMessage
	if err := manualObject(raw, map[string]any{"name": &c.Name, "enabled": &c.Enabled, "nodes": &rows}, 0); err != nil {
		return c, err
	}
	c.Nodes = make([]domain.ManualHTTPNode, len(rows))
	for i, raw := range rows {
		n := &c.Nodes[i]
		if err := manualObject(raw, map[string]any{"name": &n.Name, "server": &n.Server, "port": &n.Port, "username": &n.Username, "password": &n.Password}, i+1); err != nil {
			return c, err
		}
	}
	return c, c.Validate()
}

func (h subscriptionHandler) createManual(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	c, err := decodeManualSubscription(w, r)
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}
	if h.inventory == nil {
		WriteDomainError(w, r, domain.NewInternalError("manual_import_unavailable", "Manual import service is unavailable"))
		return
	}
	result, err := h.inventory.CreateManualSubscription(r.Context(), c)
	if err != nil {
		WriteDomainError(w, r, err)
		return
	}
	WriteSuccess(w, r, http.StatusCreated, result)
}
