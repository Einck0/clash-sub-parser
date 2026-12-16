package main

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"clash-sub-parser/internal/application/subscription"
)

func TestRefreshCanonicalFixtureMatchesGoDTOAndCLIConsumer(t *testing.T) {
	body, err := os.ReadFile("../../test/fixtures/refresh-canonical.json")
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeRefreshSuccess(body)
	if err != nil {
		t.Fatal(err)
	}
	if got.ParsedCount != 7 || got.ValidCount != 3 || got.Outcome != "partial" {
		t.Fatalf("canonical counters not decoded: %+v", got)
	}
	encoded, err := json.Marshal(struct {
		Data *subscription.ReconcileSummary `json:"data"`
	}{got})
	if err != nil {
		t.Fatal(err)
	}
	var expected, actual any
	if err := json.Unmarshal(body, &expected); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, &actual); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(expected, actual) {
		t.Fatalf("Go encoding diverged from shared TS/CLI fixture: %s", encoded)
	}
}

func TestRefreshConsumerRejectsLegacyAndUnconfirmedSuccess(t *testing.T) {
	for _, body := range []string{
		`{"data":{"outcome":"success","nodes_parsed":7,"nodes_valid":3}}`,
		`{"data":{"outcome":"success","parsed_count":null,"valid_count":0}}`,
		`{"data":{"outcome":"unknown","parsed_count":0,"valid_count":0}}`,
	} {
		if _, err := decodeRefreshSuccess([]byte(body)); err == nil {
			t.Fatalf("accepted malformed or unconfirmed response: %s", body)
		}
	}
}
