package iprisk_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/iprisk"
	"clash-sub-parser/internal/probe/platform"
)

type publicRoundTripper func(*http.Request) (*http.Response, error)

func (f publicRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestPublicProviderOneOrdinaryGETAndNoCredentialProjection(t *testing.T) {
	body := `<h1>192.0.2.1 Fraud Risk</h1><pre>` + "\n" + `"ip":"192.0.2.1",` + "\n" + `"score":"0",` + "\n...\n" + `</pre><table><tr><th>Server</th><td>Yes</td></tr></table>`
	count := 0
	client := &http.Client{Transport: publicRoundTripper(func(req *http.Request) (*http.Response, error) {
		count++
		if req.Method != "GET" || req.URL.String() != "https://scamalytics.com/ip/192.0.2.1" || req.Header.Get("User-Agent") != "CSP/1.0" || req.Header.Get("Cookie") != "" || req.Header.Get("Authorization") != "" {
			t.Fatal("wrong public request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header), Request: req}, nil
	})}
	provider := iprisk.PublicScamalytics{}
	got, err := provider.Probe(context.Background(), client, iprisk.ProbeInput{IP: "192.0.2.1"})
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(body))
	if count != 1 || got.Score == nil || *got.Score != 0 || got.EvidenceDigest != "sha256:"+hex.EncodeToString(hash[:]) || got.ProviderSchemaVersion != "public-v1" || got.NetworkClass != domain.NetworkClassUnknown || len(got.AnonymizerTraits) != 1 || got.AnonymizerTraits[0] != domain.TraitHosting {
		t.Fatalf("candidate=%+v calls=%d", got, count)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "192.0.2.1") || strings.Contains(string(encoded), "<h1>") || got.Confidence != nil || got.RawSummary != "" {
		t.Fatal("public candidate retained unneeded private data")
	}
	if provider.ValidateCredentials(nil) != nil || provider.ValidateCredentials([]byte("not-used")) == nil {
		t.Fatal("public credential contract")
	}
}

func TestPublicProviderRestrictionsStopWithoutRetryOrRedirect(t *testing.T) {
	for _, status := range []int{301, 302, 401, 402, 403, 429, 451, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			count := 0
			client := &http.Client{Transport: publicRoundTripper(func(req *http.Request) (*http.Response, error) {
				count++
				header := make(http.Header)
				header.Set("Location", "https://scamalytics.com/login")
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("")), Header: header, Request: req}, nil
			})}
			got, err := (iprisk.PublicScamalytics{}).Probe(context.Background(), client, iprisk.ProbeInput{IP: "192.0.2.1"})
			verdict, reason, typed := platform.PublicPageFailure(err)
			if count != 1 || got != nil || !typed {
				t.Fatalf("count=%d candidate=%+v error=%v", count, got, err)
			}
			wantVerdict, wantReason := domain.VerdictRestricted, "access_restricted"
			if status == 429 {
				wantReason = "rate_limited"
			}
			if status == 503 {
				wantVerdict, wantReason = domain.VerdictError, "unexpected_status"
			}
			if verdict != wantVerdict || reason != wantReason {
				t.Fatalf("verdict=%s reason=%s", verdict, reason)
			}
		})
	}
}

func TestPublicProviderSizeBoundAndInvalidIdentity(t *testing.T) {
	count := 0
	client := &http.Client{Transport: publicRoundTripper(func(req *http.Request) (*http.Response, error) {
		count++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", 256*1024+1))), Request: req}, nil
	})}
	got, err := (iprisk.PublicScamalytics{}).Probe(context.Background(), client, iprisk.ProbeInput{IP: "192.0.2.1"})
	if got != nil || err != iprisk.ErrResponseTooLarge || count != 1 {
		t.Fatalf("size bound got=%+v error=%v calls=%d", got, err, count)
	}
	_, err = (iprisk.PublicScamalytics{}).Probe(context.Background(), client, iprisk.ProbeInput{IP: "192.0.2.1/../192.0.2.2"})
	if err == nil || count != 1 {
		t.Fatal("invalid IP reached transport")
	}
}
