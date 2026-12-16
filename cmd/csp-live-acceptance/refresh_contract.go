package main

import (
	"encoding/json"
	"fmt"

	"clash-sub-parser/internal/application/subscription"
)

// decodeRefreshSuccess consumes the same canonical DTO encoded by management HTTP.
// Missing counts or an unknown outcome are not an observed successful refresh.
func decodeRefreshSuccess(body []byte) (*subscription.ReconcileSummary, error) {
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(envelope.Data, &fields); err != nil {
		return nil, err
	}
	for _, key := range []string{"parsed_count", "valid_count"} {
		if len(fields[key]) == 0 || string(fields[key]) == "null" {
			return nil, fmt.Errorf("refresh response missing %s", key)
		}
	}
	var summary subscription.ReconcileSummary
	if err := json.Unmarshal(envelope.Data, &summary); err != nil {
		return nil, err
	}
	if summary.Outcome != "success" && summary.Outcome != "partial" {
		return nil, fmt.Errorf("refresh response has unknown outcome")
	}
	return &summary, nil
}
