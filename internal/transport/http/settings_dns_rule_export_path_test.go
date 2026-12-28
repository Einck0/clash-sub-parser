package http_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"clash-sub-parser/internal/repository/sqlite"
	transporthttp "clash-sub-parser/internal/transport/http"
	"gopkg.in/yaml.v3"
)

// This regression follows the same isolated SQLite -> settings -> live Mihomo
// path as the DNS probe/export integration fixture. It checks both preview and
// persisted consumers after changing the ordered rule list in place.
func TestDNSRuleExportPathValidateSavePreviewAndMihomo(t *testing.T) {
	exportRouter, db, _ := setupDirectSubRouter(t, "", false, false)
	settingsRouter := transporthttp.NewRouter(transporthttp.RouterConfig{
		DNSSettingsRepository: sqlite.NewDNSSettingsRepository(db),
	})

	request := func(router http.Handler, method, path string, payload any) (int, []byte) {
		t.Helper()
		var body []byte
		if raw, ok := payload.([]byte); ok {
			body = raw
		} else if payload != nil {
			var err error
			body, err = json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec.Code, rec.Body.Bytes()
	}
	getData := func(method, path string, payload any) map[string]any {
		t.Helper()
		status, body := request(settingsRouter, method, path, payload)
		if status != http.StatusOK {
			t.Fatalf("%s %s: status %d: %s", method, path, status, body)
		}
		var envelope struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil {
			t.Fatal(err)
		}
		return envelope.Data
	}

	path := "/api/v1/settings/dns"
	for revision := int64(0); revision < 2; revision++ {
		first, second := "DOMAIN,alpha.example", "DOMAIN-SUFFIX,beta.example"
		if revision == 1 {
			first, second = second, first
		}
		raw := "enhanced-mode: fake-ip\nfake-ip-filter-mode: rule\nnameserver: [127.0.0.1:15353]\nfake-ip-filter:\n" +
			"  - " + first + ",real-ip\n  - " + second + ",fake-ip\n  - MATCH,fake-ip\n" +
			"fallback-filter:\n  geoip: true\n  custom: { retained: true, nested: { marker: rule-export-proof } }\n"

		assertDNS := func(stage, document string) {
			t.Helper()
			var root yaml.Node
			if err := yaml.Unmarshal([]byte(document), &root); err != nil {
				t.Fatalf("%s YAML: %v", stage, err)
			}
			if root.Kind != yaml.DocumentNode || len(root.Content) == 0 || root.Content[0] == nil {
				t.Fatalf("%s YAML has no document mapping", stage)
			}
			rootMap := root.Content[0]
			if rootMap.Kind != yaml.MappingNode {
				t.Fatalf("%s YAML root is %v, want mapping", stage, rootMap.Kind)
			}
			dns := mappingValue(rootMap, "dns")
			if dns == nil {
				dns = rootMap
			}
			if got := scalarValue(mappingValue(dns, "enhanced-mode")); got != "fake-ip" {
				t.Errorf("%s enhanced-mode = %q", stage, got)
			}
			if got := scalarValue(mappingValue(dns, "fake-ip-filter-mode")); got != "rule" {
				t.Errorf("%s fake-ip-filter-mode = %q", stage, got)
			}
			filters := mappingValue(dns, "fake-ip-filter")
			if filters == nil || filters.Kind != yaml.SequenceNode || len(filters.Content) != 3 {
				t.Fatalf("%s fake-ip-filter missing/invalid: %#v", stage, filters)
			}
			if got := []string{filters.Content[0].Value, filters.Content[1].Value, filters.Content[2].Value}; got[0] != first+",real-ip" || got[1] != second+",fake-ip" || got[2] != "MATCH,fake-ip" {
				t.Errorf("%s rule order = %v", stage, got)
			}
			custom := mappingValue(mappingValue(dns, "fallback-filter"), "custom")
			if scalarValue(mappingValue(custom, "retained")) != "true" ||
				scalarValue(mappingValue(mappingValue(custom, "nested"), "marker")) != "rule-export-proof" {
				t.Errorf("%s lost unknown nested DNS keys: %#v", stage, custom)
			}
		}

		validated := getData(http.MethodPost, path+"/validate", map[string]any{
			"enabled": true, "raw_yaml": raw,
		})
		validatedRaw, ok := validated["raw_yaml"].(string)
		if !ok || validatedRaw == "" {
			t.Fatal("validate did not return normalized DNS YAML")
		}
		assertDNS("validate", validatedRaw)
		saved := getData(http.MethodPut, path, map[string]any{
			"enabled": true, "raw_yaml": validatedRaw, "expected_revision": revision,
		})
		if saved["revision"] != float64(revision+1) {
			t.Fatalf("saved revision = %v, want %d", saved["revision"], revision+1)
		}
		assertDNS("saved", saved["raw_yaml"].(string))
		read := getData(http.MethodGet, path, nil)
		if read["revision"] != float64(revision+1) || read["raw_yaml"] != saved["raw_yaml"] {
			t.Fatalf("GET did not read back saved revision/document: %#v", read)
		}

		assertDNS("GET settings", read["raw_yaml"].(string))

		status, preview := request(exportRouter, http.MethodPost,
			"/api/v1/publications/preview?format=raw", []byte(`{"target":"mihomo"}`))
		if status != http.StatusOK {
			t.Fatalf("raw Mihomo preview: status %d: %s", status, preview)
		}
		assertDNS("raw preview", string(preview))

		status, exported := request(exportRouter, http.MethodGet, "/mihomo", nil)
		if status != http.StatusOK {
			t.Fatalf("GET /mihomo: status %d: %s", status, exported)
		}
		assertDNS("GET /mihomo", string(exported))
	}
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node != nil && node.Kind == yaml.DocumentNode && len(node.Content) > 0 {
		node = node.Content[0]
	}
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func scalarValue(node *yaml.Node) string {
	if node == nil || node.Kind != yaml.ScalarNode {
		return ""
	}
	return node.Value
}
