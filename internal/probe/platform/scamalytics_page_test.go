package platform_test

import (
	"os"
	"strings"
	"testing"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/platform"
)

// Reduced from the ordinary 2026-12-02 public example archived with its URL
// and upstream commit provenance in tmp/csp-public-risk-175219/risk/. Only the
// address and selectable findings vary. This is HTML, not an invented API.
func publicPage(score, rows string) string {
	return `<h1>192.0.2.1 Fraud Risk</h1><div><b>IP Fraud Risk API</b><pre>` + "\n" +
		`"ip":"192.0.2.1",` + "\n" + score + "\n" + `"risk":"low",` + "\n...\n" + `</pre></div><table>` + rows + `</table>`
}
func publicRow(key, value string) string {
	return `<tr><th>` + key + `</th><td><div class="risk">` + value + `</div></td></tr>`
}

func TestPublicScamalyticsObservedPageExcerpt(t *testing.T) {
	body, err := os.ReadFile("testdata/scamalytics-public-example.html")
	if err != nil {
		t.Fatal(err)
	}
	got, err := platform.ParseScamalyticsPage(body, "8.8.8.8")
	if err != nil || got.Score == nil || *got.Score != 0 || got.NetworkClass != domain.NetworkClassDatacenter || len(got.AnonymizerTraits) != 1 || got.AnonymizerTraits[0] != domain.TraitHosting {
		t.Fatalf("observed public page finding=%+v error=%v", got, err)
	}
}

func TestPublicScamalyticsCanonicalIPv6AndAmbiguousExamples(t *testing.T) {
	page := strings.ReplaceAll(publicPage(`"score":"0",`, ""), "192.0.2.1", "2001:0db8:0000:0000:0000:0000:0000:0001")
	got, err := platform.ParseScamalyticsPage([]byte(page), "2001:db8::1")
	if err != nil || got.Score == nil || *got.Score != 0 {
		t.Fatalf("IPv6 finding=%+v error=%v", got, err)
	}
	page = publicPage(`"score":"0",`, "") + publicPage("\"score\":\"0\",\n\"score\":\"100\",", "")
	if got, err := platform.ParseScamalyticsPage([]byte(page), "192.0.2.1"); got != nil || err == nil {
		t.Fatal("ambiguous repeated example produced a score")
	}
}

func TestPublicPageFailureDoesNotAcceptAdapterFreeText(t *testing.T) {
	_, _, ok := platform.PublicPageFailure(&platform.PublicPageError{Verdict: domain.VerdictRestricted, Reason: "credential-or-address-sentinel"})
	if ok {
		t.Fatal("arbitrary adapter text passed into fixed public reasons")
	}
}

func TestPublicScamalyticsExplicitScoreAndIndependentTypes(t *testing.T) {
	for _, tc := range []struct {
		name, score, rows string
		wantScore         *int
		class             domain.NetworkClass
		traits            string
	}{
		{"zero_is_not_residential", `"score":"0",`, "", intValue(0), domain.NetworkClassUnknown, ""},
		{"real_sample_datacenter_server", `"score":"0",`, publicRow("Connection type", "n/a") + publicRow("Datacenter", "Yes") + publicRow("Server", "Yes") + publicRow("Anonymizing VPN", "No"), intValue(0), domain.NetworkClassDatacenter, "hosting"},
		{"score_and_vpn_independent", `"score":100,`, publicRow("Anonymizing VPN", "Yes") + publicRow("Server", "Yes"), intValue(100), domain.NetworkClassUnknown, "vpn,hosting"},
		{"residential_and_server_trait", `"score":"5",`, publicRow("Connection type", "Residential") + publicRow("Server", "Yes"), intValue(5), domain.NetworkClassResidential, "hosting"},
		{"type_without_score", "", publicRow("Datacenter", "Yes"), nil, domain.NetworkClassDatacenter, "hosting"},
		{"invalid_score_retains_explicit_vpn", `"score":"101",`, publicRow("Anonymizing VPN", "Yes"), nil, domain.NetworkClassUnknown, "vpn"},
		{"explicit_residential_not_score_inference", `"score":"100",`, publicRow("Connection type", "Residential"), intValue(100), domain.NetworkClassResidential, ""},
		{"negative_flags_do_not_imply_residential", `"score":"5",`, publicRow("Datacenter", "No") + publicRow("Server", "No"), intValue(5), domain.NetworkClassUnknown, ""},
		{"residential_proxy_is_not_home_broadband", `"score":"5",`, publicRow("Residential Proxy", "Yes"), intValue(5), domain.NetworkClassUnknown, "residential_proxy"},
		{"deduplicated_proxy", `"score":"5",`, publicRow("Web Proxy", "Yes") + publicRow("Public Proxy", "Yes") + publicRow("Tor Exit Node", "Yes"), intValue(5), domain.NetworkClassUnknown, "tor,proxy"},
		{"unknown_connection_type", `"score":"15",`, publicRow("Connection type", "future-provider-category"), intValue(15), domain.NetworkClassUnknown, ""},
		{"conflicting_network_fields", `"score":"15",`, publicRow("Connection type", "Residential") + publicRow("Datacenter", "Yes"), intValue(15), domain.NetworkClassUnknown, "hosting"},
		{"duplicate_field_not_evidence", `"score":"15",`, publicRow("Server", "Yes") + publicRow("Server", "No"), intValue(15), domain.NetworkClassUnknown, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := platform.ParseScamalyticsPage([]byte(publicPage(tc.score, tc.rows)), "192.0.2.1")
			if err != nil {
				t.Fatal(err)
			}
			if (got.Score == nil) != (tc.wantScore == nil) || (got.Score != nil && *got.Score != *tc.wantScore) || got.NetworkClass != tc.class {
				t.Fatalf("finding=%+v", got)
			}
			traits := make([]string, len(got.AnonymizerTraits))
			for i, v := range got.AnonymizerTraits {
				traits[i] = string(v)
			}
			if strings.Join(traits, ",") != tc.traits {
				t.Fatalf("traits=%v want=%s", traits, tc.traits)
			}
		})
	}
}
func intValue(n int) *int { return &n }

func TestPublicScamalyticsRejectsRestrictionIdentityAndAmbiguousScore(t *testing.T) {
	valid := publicPage(`"score":"0",`, publicRow("Server", "Yes"))
	for _, tc := range []struct{ name, body, reason string }{
		{"challenge_even_with_score", valid + `<div class="cf-chl">Verify you are human</div>`, "access_restricted"},
		{"login_even_with_score", valid + `<form action="/login"><input type="password"></form>`, "access_restricted"},
		{"payment_even_with_score", valid + `<p>Payment required</p>`, "access_restricted"},
		{"limited_even_with_score", valid + `<p>Too many requests</p>`, "rate_limited"},
		{"wrong_page", strings.ReplaceAll(valid, "192.0.2.1", "192.0.2.2"), "contract_drift"},
		{"wrong_example_identity", strings.Replace(valid, `"ip":"192.0.2.1"`, `"ip":"192.0.2.2"`, 1), "risk_identity_mismatch"},
		{"no_findings", publicPage("", ""), "contract_drift"},
		{"decimal", publicPage(`"score":12.5,`, ""), "contract_drift"},
		{"duplicate_score", publicPage("\"score\":\"0\",\n\"score\":\"1\",", ""), "contract_drift"},
		{"comment_is_not_type", publicPage("", `<!-- <tr><th>Server</th><td>Yes</td></tr> -->`), "contract_drift"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := platform.ParseScamalyticsPage([]byte(tc.body), "192.0.2.1")
			_, reason, typed := platform.PublicPageFailure(err)
			if got != nil || !typed || reason != tc.reason {
				t.Fatalf("got=%+v err=%v reason=%s", got, err, reason)
			}
		})
	}
	// Public pages can link to pricing/login; links alone are not a gate.
	got, err := platform.ParseScamalyticsPage([]byte(valid+`<a href="/login">Login</a><a href="/ip/api/pricing">API pricing</a>`), "192.0.2.1")
	if err != nil || got.Score == nil || *got.Score != 0 {
		t.Fatalf("navigation rejected: %+v %v", got, err)
	}
}
