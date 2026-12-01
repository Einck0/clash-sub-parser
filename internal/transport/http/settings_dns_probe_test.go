package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/dnsplan"
	"clash-sub-parser/internal/repository/sqlite"
	transporthttp "clash-sub-parser/internal/transport/http"
	CoreDNS "github.com/metacubex/mihomo/dns"
	D "github.com/miekg/dns"
	"gopkg.in/yaml.v3"
)

func TestDNSProbeCapabilityDoesNotChangeSaveDraftOrExportDocument(t *testing.T) {
	db := newCleanSQLiteDB(t)
	repo := sqlite.NewDNSSettingsRepository(db)
	router := transporthttp.NewRouter(transporthttp.RouterConfig{DNSSettingsRepository: repo})
	type response struct {
		Probe    domain.ProbeDNSStatus `json:"probe"`
		Revision int64                 `json:"revision"`
		RawYAML  string                `json:"raw_yaml"`
	}
	request := func(method, path string, value any) response {
		t.Helper()
		body, _ := json.Marshal(value)
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		var result struct {
			Data response `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.Data
	}
	path := "/api/v1/settings/dns"
	first := request(http.MethodGet, path, nil)
	if first.Probe.State != "not_started" || first.Probe.Source != "default" || first.Probe.Generation != nil {
		t.Fatal("default settings claimed a running generation")
	}
	raw := "nameserver: ['https://resolver.invalid/dns-query#named-route']\nprefer-h3: true\n"
	draft := request(http.MethodPost, path+"/validate", map[string]any{"enabled": true, "raw_yaml": raw})
	if draft.Probe.State != "unsupported" || draft.Probe.Source != "draft" || draft.Probe.SettingsRevision != 0 {
		t.Fatal("draft capability/source incorrect")
	}
	unchanged := request(http.MethodGet, path, nil)
	if unchanged.Revision != 0 || unchanged.Probe.State != "not_started" {
		t.Fatal("draft changed saved consumers")
	}
	saved := request(http.MethodPut, path, map[string]any{"enabled": true, "raw_yaml": raw, "expected_revision": 0})
	if saved.Revision != 1 || saved.Probe.SettingsRevision != 1 || saved.Probe.State != "unsupported" || saved.Probe.Source != "saved" {
		t.Fatal("unsupported client setting was not independently saved")
	}
	if !strings.Contains(saved.RawYAML, "prefer-h3: true") {
		t.Fatal("probe projection mutated export document")
	}
	read := request(http.MethodGet, path, nil)
	if read.RawYAML != saved.RawYAML || read.Probe.Generation != nil {
		t.Fatal("GET mutated YAML or fabricated runtime")
	}
	disabled := request(http.MethodPut, path, map[string]any{"enabled": false, "raw_yaml": raw, "expected_revision": 1})
	if disabled.Probe.State != "not_started" || disabled.Probe.NodeSource != "auto" || disabled.Revision != 2 {
		t.Fatal("outer disabled not represented as probe auto")
	}
	if !strings.Contains(disabled.RawYAML, "prefer-h3: true") || !strings.Contains(disabled.RawYAML, "enable: false") {
		t.Fatal("client disabled document not preserved")
	}
}

// Exercise both normalizers, actual SQLite, the live publication/facts/compiler
// export and the fixed core's policy selector. DNS peers are local test-owned
// UDP fixtures; no production configuration, worker or public DNS is consulted.
func TestDNSPolicyOrderSurvivesValidateSaveReadAndLiveExport(t *testing.T) {
	exportRouter, db, _ := setupDirectSubRouter(t, "", false, false)
	repo := sqlite.NewDNSSettingsRepository(db)
	router := transporthttp.NewRouter(transporthttp.RouterConfig{DNSSettingsRepository: repo})
	startDNS := func(answer string) string {
		t.Helper()
		pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		server := &D.Server{PacketConn: pc, Handler: D.HandlerFunc(func(w D.ResponseWriter, q *D.Msg) {
			r := new(D.Msg).SetReply(q)
			for _, question := range q.Question {
				if question.Qtype == D.TypeA {
					r.Answer = append(r.Answer, &D.A{Hdr: D.RR_Header{Name: question.Name, Rrtype: D.TypeA, Class: D.ClassINET, Ttl: 1}, A: net.ParseIP(answer)})
				}
			}
			_ = w.WriteMsg(r)
		})}
		go server.ActivateAndServe()
		t.Cleanup(func() { _ = server.Shutdown() })
		return pc.LocalAddr().String()
	}
	exact, suffix := startDNS("192.0.2.1"), startDNS("192.0.2.2")
	selected := func(stage, raw, want string) {
		t.Helper()
		plan := dnsplan.Compile(domain.DNSSettings{Source: "saved", Enabled: true, RawYAML: raw}, dnsplan.Options{})
		if plan.Status.State != "ready" {
			t.Fatalf("%s plan: %+v", stage, plan.Status.Diagnostics)
		}
		servers := func(entries []dnsplan.Endpoint) []CoreDNS.NameServer {
			var out []CoreDNS.NameServer
			for _, entry := range entries {
				if entry.Scheme != "udp" || entry.Host != "127.0.0.1" {
					t.Fatal("policy fixture attempted non-local DNS")
				}
				out = append(out, CoreDNS.NameServer{Net: "udp", Addr: net.JoinHostPort(entry.Host, strconv.Itoa(int(entry.Port)))})
			}
			return out
		}
		policies := func(entries []dnsplan.Policy) []CoreDNS.Policy {
			var out []CoreDNS.Policy
			for _, entry := range entries {
				out = append(out, CoreDNS.Policy{Domain: entry.Domain, NameServers: servers(entry.Servers)})
			}
			return out
		}
		// Client main and the worker's dedicated node resolver are independent
		// roles. Remove only node fields from an ordered YAML tree to exercise
		// the client's main policy without pretending the narrow worker owns it.
		var document yaml.Node
		if err := yaml.Unmarshal([]byte(raw), &document); err != nil {
			t.Fatal(err)
		}
		mapping := document.Content[0]
		var kept []*yaml.Node
		for i := 0; i+1 < len(mapping.Content); i += 2 {
			key := mapping.Content[i].Value
			if key != "proxy-server-nameserver" && key != "proxy-server-nameserver-policy" {
				kept = append(kept, mapping.Content[i], mapping.Content[i+1])
			}
		}
		mapping.Content = kept
		mainRaw, err := yaml.Marshal(&document)
		if err != nil {
			t.Fatal(err)
		}
		client := dnsplan.Compile(domain.DNSSettings{Source: "saved", Enabled: true, RawYAML: string(mainRaw)}, dnsplan.Options{})
		if client.Status.State != "ready" || len(plan.Main) != 0 || len(plan.Policy) != 0 {
			t.Fatalf("%s: client main/dedicated node roles not independent: %+v", stage, client.Status)
		}
		core := CoreDNS.NewResolver(CoreDNS.Config{Main: servers(client.Main), Default: servers(client.Bootstrap), ProxyServer: servers(plan.Node), Policy: policies(client.Policy), ProxyServerPolicy: policies(plan.NodePolicy)})
		defer core.Resolver.ResetConnection()
		defer core.ProxyResolver.ResetConnection()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		for role, r := range map[string]*CoreDNS.Resolver{"main": core.Resolver, "dedicated": core.ProxyResolver} {
			if r == nil {
				t.Fatalf("%s: missing %s resolver", stage, role)
			}
			ips, err := r.LookupIPv4(ctx, "example.test")
			if err != nil || len(ips) != 1 || ips[0].String() != want {
				t.Fatalf("%s/%s: selected %v, want %s, err=%v", stage, role, ips, want, err)
			}
		}
	}
	request := func(method, path string, payload any) domain.DNSSettings {
		t.Helper()
		body, _ := json.Marshal(payload)
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		var response struct {
			Data domain.DNSSettings `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response.Data
	}
	path := "/api/v1/settings/dns"
	// Second iteration updates the same persisted row and reverses the winner.
	for revision := int64(0); revision < 2; revision++ {
		ordered := fmt.Sprintf("  example.test: [%q]\n  '+.example.test': [%q]\n", exact, suffix)
		want := "192.0.2.2"
		if revision == 1 {
			ordered = fmt.Sprintf("  '+.example.test': [%q]\n  example.test: [%q]\n", suffix, exact)
			want = "192.0.2.1"
		}
		raw := fmt.Sprintf("nameserver: [%q]\ndefault-nameserver: [%q]\nproxy-server-nameserver: [%q]\nnameserver-policy:\n%sproxy-server-nameserver-policy:\n%s", exact, exact, exact, ordered, ordered)
		selected("submitted", raw, want)
		draft := request(http.MethodPost, path+"/validate", map[string]any{"enabled": true, "raw_yaml": raw})
		selected("validated", draft.RawYAML, want)
		before, err := repo.Get(context.Background())
		if err != nil || before.Revision != revision {
			t.Fatalf("draft wrote settings: %v", err)
		}
		saved := request(http.MethodPut, path, map[string]any{"enabled": true, "raw_yaml": draft.RawYAML, "expected_revision": revision})
		selected("saved", saved.RawYAML, want)
		read := request(http.MethodGet, path, nil)
		stored, err := repo.Get(context.Background())
		if err != nil || read.Revision != revision+1 || stored.RawYAML != saved.RawYAML || read.RawYAML != stored.RawYAML {
			t.Fatalf("persisted document/revision diverged: %v", err)
		}
		selected("SQLite/GET", read.RawYAML, want)
		w := httptest.NewRecorder()
		exportRouter.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/mihomo", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("live export: %d %s", w.Code, w.Body.String())
		}
		var exported struct {
			DNS yaml.Node `yaml:"dns"`
		}
		if err := yaml.Unmarshal(w.Body.Bytes(), &exported); err != nil || exported.DNS.Kind != yaml.MappingNode {
			t.Fatalf("exported DNS mapping: %v", err)
		}
		exportedYAML, err := yaml.Marshal(&exported.DNS)
		if err != nil {
			t.Fatal(err)
		}
		selected("live export", string(exportedYAML), want)
	}
}
