package probe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/iprisk"
)

// In-process fixtures only: no supplier protocol or account billing assertion.
type requestBudgetFixture struct {
	mu                       sync.Mutex
	used, attempts, releases int
	active                   map[string]bool
	reserveErr, releaseErr   error
	onRelease                func(context.Context)
	onReserve                func()
}

func (b *requestBudgetFixture) Reserve(ctx context.Context, s domain.IPRiskProviderSettings, _ time.Time) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.attempts++
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if b.reserveErr != nil {
		return "", b.reserveErr
	}
	if b.used >= s.DailyRequestBudget || b.used >= s.RequestsPerMinute || len(b.active) >= s.MaxConcurrency {
		return "", domain.NewConflictError("risk_request_budget_exhausted", "application budget exhausted")
	}
	b.used++
	if b.active == nil {
		b.active = make(map[string]bool)
	}
	id := fmt.Sprintf("lease-%d", b.used)
	b.active[id] = true
	if b.onReserve != nil {
		b.onReserve()
	}
	return id, nil
}
func (b *requestBudgetFixture) Release(ctx context.Context, id string) error {
	if b.onRelease != nil {
		b.onRelease(ctx)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.releases++
	if b.releaseErr != nil {
		return b.releaseErr
	}
	delete(b.active, id)
	return nil
}
func (b *requestBudgetFixture) counts() (used, attempts, releases, active int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used, b.attempts, b.releases, len(b.active)
}

func requestBudgetSettings() domain.IPRiskProviderSettings {
	return domain.IPRiskProviderSettings{Provider: "scamalytics", SchemaVersion: "v1", Enabled: true, SecretReference: "secret://controlled/risk", MaxConcurrency: 1, RequestsPerMinute: 20, DailyRequestBudget: 20, PerRequestTimeout: time.Second, MaxResponseBytes: 100}
}

type riskBudgetRoundTripper func(*http.Request) (*http.Response, error)

func (f riskBudgetRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type riskTrackedBody struct {
	reader io.Reader
	closed atomic.Int32
}

func (b *riskTrackedBody) Read(p []byte) (int, error) { return b.reader.Read(p) }
func (b *riskTrackedBody) Close() error               { b.closed.Add(1); return nil }

func riskRequest(ctx context.Context) *http.Request {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://internal-risk.invalid/score", nil)
	return req
}
func riskResponse(req *http.Request, body io.ReadCloser) *http.Response {
	return &http.Response{StatusCode: 200, Request: req, Header: make(http.Header), Body: body}
}

func TestRiskBudgetLeaseLastsThroughResponseBody(t *testing.T) {
	for _, end := range []string{"eof_then_close", "explicit_close"} {
		t.Run(end, func(t *testing.T) {
			budget := &requestBudgetFixture{}
			var bodies []*riskTrackedBody
			base := riskBudgetRoundTripper(func(req *http.Request) (*http.Response, error) {
				body := &riskTrackedBody{reader: strings.NewReader("40")}
				bodies = append(bodies, body)
				return riskResponse(req, body), nil
			})
			op := newRiskBudgetClient(context.Background(), base, budget, requestBudgetSettings(), time.Now)
			first, err := op.RoundTrip(riskRequest(context.Background()))
			if err != nil {
				t.Fatal(err)
			}
			if _, _, releases, active := budget.counts(); releases != 0 || active != 1 {
				t.Fatal("headers freed concurrency")
			}
			deniedBody := &riskTrackedBody{reader: strings.NewReader("request")}
			denied := riskRequest(context.Background())
			denied.Body = deniedBody
			if _, err := op.RoundTrip(denied); err == nil || deniedBody.closed.Load() != 1 || len(bodies) != 1 {
				t.Fatal("second request reached node transport or stranded request body")
			}
			if end == "eof_then_close" {
				if _, err := io.ReadAll(first.Body); err != nil {
					t.Fatal(err)
				}
			}
			if err := first.Body.Close(); err != nil {
				t.Fatal(err)
			}
			if _, _, releases, active := budget.counts(); releases != 1 || active != 0 || bodies[0].closed.Load() != 1 {
				t.Fatal("body completion did not release exactly once")
			}
			third, err := op.RoundTrip(riskRequest(context.Background()))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.ReadAll(third.Body); err != nil {
				t.Fatal(err)
			}
			_ = third.Body.Close()
			state := op.Finish()
			used, attempts, releases, active := budget.counts()
			wantComplete := 1 // the third response was consumed through EOF
			if end == "eof_then_close" {
				wantComplete++
			}
			if used != 2 || attempts != 3 || releases != 2 || active != 0 || state.admitted != 2 || state.delegated != 2 || state.responses != 2 || state.completed != wantComplete || !state.exhausted || state.incomplete {
				t.Fatalf("incorrect request/body ledger: %+v counts=%d/%d/%d/%d", state, used, attempts, releases, active)
			}
		})
	}
}

type riskReadFailure struct{ err error }

func (b riskReadFailure) Read([]byte) (int, error) { return 0, b.err }

func TestRiskBudgetTransportReadAndSizeFailuresCleanBeforeRelease(t *testing.T) {
	for _, mode := range []string{"transport", "read", "oversize"} {
		t.Run(mode, func(t *testing.T) {
			failure := errors.New("controlled transport failure")
			body := &riskTrackedBody{reader: strings.NewReader("too long")}
			if mode == "read" {
				body.reader = riskReadFailure{err: failure}
			}
			budget := &requestBudgetFixture{onRelease: func(context.Context) {
				if mode != "transport" && body.closed.Load() != 1 {
					t.Error("concurrency released before body closed")
				}
			}}
			base := &http.Client{Transport: riskBudgetRoundTripper(func(req *http.Request) (*http.Response, error) {
				if mode == "transport" {
					return nil, failure
				}
				return riskResponse(req, body), nil
			})}
			bounded := iprisk.BoundedClient(base, 2)
			op := newRiskBudgetClient(context.Background(), bounded.Transport, budget, requestBudgetSettings(), time.Now)
			resp, err := op.RoundTrip(riskRequest(context.Background()))
			if mode == "transport" {
				if !errors.Is(err, failure) {
					t.Fatalf("transport cause lost: %v", err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				data, readErr := io.ReadAll(resp.Body)
				err = readErr
				if mode == "oversize" && string(data) != "to" {
					t.Fatal("response limit exposed its overflow byte")
				}
				if mode == "read" && !errors.Is(err, failure) || mode == "oversize" && !errors.Is(err, iprisk.ErrResponseTooLarge) {
					t.Fatalf("body cause lost: %v", err)
				}
				_ = resp.Body.Close()
			}
			state := op.Finish()
			used, _, releases, active := budget.counts()
			if used != 1 || releases != 1 || active != 0 || state.incomplete {
				t.Fatalf("cleanup missing: %+v counts=%d/%d/%d", state, used, releases, active)
			}
			if mode == "oversize" && state.responseFailure != "risk_response_too_large" || mode == "read" && state.responseFailure != "transport_error" {
				t.Fatalf("wrong safe read reason: %+v", state)
			}
		})
	}
}

func TestRiskBudgetOperationClosesOpenBodiesAndRejectsLateEntry(t *testing.T) {
	budget := &requestBudgetFixture{}
	body := &riskTrackedBody{reader: strings.NewReader("40")}
	var delegated atomic.Int32
	op := newRiskBudgetClient(context.Background(), riskBudgetRoundTripper(func(req *http.Request) (*http.Response, error) { delegated.Add(1); return riskResponse(req, body), nil }), budget, requestBudgetSettings(), time.Now)
	if _, err := op.RoundTrip(riskRequest(context.Background())); err != nil {
		t.Fatal(err)
	}
	state := op.Finish()
	if !state.incomplete || body.closed.Load() != 1 {
		t.Fatalf("premature return accepted: %+v", state)
	}
	lateBody := &riskTrackedBody{reader: strings.NewReader("late")}
	late := riskRequest(context.Background())
	late.Body = lateBody
	if _, err := op.RoundTrip(late); !errors.Is(err, errRiskOperationClosed) {
		t.Fatalf("late entry admitted: %v", err)
	}
	used, attempts, releases, active := budget.counts()
	if used != 1 || attempts != 1 || releases != 1 || active != 0 || delegated.Load() != 1 || lateBody.closed.Load() != 1 {
		t.Fatal("operation leaked lease/body or admitted late HTTP")
	}
}

func TestRiskBudgetMergesContextAndWaitsForActiveRoundTrip(t *testing.T) {
	type key struct{}
	for _, finish := range []bool{false, true} {
		t.Run(fmt.Sprint(finish), func(t *testing.T) {
			parent, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			started, returned := make(chan struct{}), make(chan error, 1)
			budget := &requestBudgetFixture{}
			op := newRiskBudgetClient(parent, riskBudgetRoundTripper(func(req *http.Request) (*http.Response, error) {
				deadline, ok := req.Context().Deadline()
				parentDeadline, _ := parent.Deadline()
				if !ok || deadline.After(parentDeadline) || req.Context().Value(key{}) != "request-value" {
					t.Error("request values or query deadline lost")
				}
				close(started)
				<-req.Context().Done()
				return nil, req.Context().Err()
			}), budget, requestBudgetSettings(), time.Now)
			go func() {
				_, err := op.RoundTrip(riskRequest(context.WithValue(context.Background(), key{}, "request-value")))
				returned <- err
			}()
			<-started
			var state riskBudgetState
			if finish {
				state = op.Finish()
			} else {
				cancel()
			}
			if err := <-returned; !errors.Is(err, context.Canceled) {
				t.Fatalf("query cancellation lost: %v", err)
			}
			if !finish {
				state = op.Finish()
			}
			if state.incomplete != finish {
				t.Fatalf("active request completion incorrectly scoped: %+v", state)
			}
			used, _, releases, active := budget.counts()
			if used != 1 || releases != 1 || active != 0 {
				t.Fatal("in-flight transport retained lease")
			}
		})
	}
}

func TestRiskBudgetParallelCleanupSharesDeadline(t *testing.T) {
	deadlines := make(chan time.Time, 2)
	unblock := make(chan struct{})
	budget := &requestBudgetFixture{onRelease: func(ctx context.Context) {
		deadline, _ := ctx.Deadline()
		deadlines <- deadline
		select {
		case <-unblock:
		case <-ctx.Done():
		}
	}}
	settings := requestBudgetSettings()
	settings.MaxConcurrency = 2
	op := newRiskBudgetClient(context.Background(), riskBudgetRoundTripper(func(req *http.Request) (*http.Response, error) {
		return riskResponse(req, &riskTrackedBody{reader: strings.NewReader("40")}), nil
	}), budget, settings, time.Now)
	for i := 0; i < 2; i++ {
		if _, err := op.RoundTrip(riskRequest(context.Background())); err != nil {
			t.Fatal(err)
		}
	}
	finished := make(chan riskBudgetState, 1)
	go func() { finished <- op.Finish() }()
	var unblockOnce sync.Once
	resume := func() { unblockOnce.Do(func() { close(unblock) }) }
	defer resume()
	first := <-deadlines
	var second time.Time
	select {
	case second = <-deadlines:
	case <-time.After(time.Second):
		resume()
		<-finished
		t.Fatal("cleanup serialized leases instead of entering release in parallel")
	}
	resume()
	state := <-finished
	if first.IsZero() || !first.Equal(second) || !state.incomplete {
		t.Fatalf("cleanup did not share one deadline: %+v", state)
	}
	if _, _, releases, active := budget.counts(); releases != 2 || active != 0 {
		t.Fatal("parallel cleanup leaked leases")
	}
}

func TestRiskBudgetCancellationAfterReservationIsConservative(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	budget := &requestBudgetFixture{onReserve: cancel}
	var delegated atomic.Int32
	op := newRiskBudgetClient(ctx, riskBudgetRoundTripper(func(*http.Request) (*http.Response, error) {
		delegated.Add(1)
		return nil, errors.New("unexpected transport")
	}), budget, requestBudgetSettings(), time.Now)
	body := &riskTrackedBody{reader: strings.NewReader("request")}
	req := riskRequest(context.Background())
	req.Body = body
	if _, err := op.RoundTrip(req); !errors.Is(err, context.Canceled) {
		t.Fatalf("lost cancellation between admission and delegation: %v", err)
	}
	state := op.Finish()
	used, _, releases, active := budget.counts()
	if used != 1 || releases != 1 || active != 0 || delegated.Load() != 0 || state.delegated != 0 || body.closed.Load() != 1 {
		t.Fatalf("cancelled admission refunded or delegated: %+v counts=%d/%d/%d", state, used, releases, active)
	}
}

type internalBudgetProvider func(context.Context, *http.Client) (*iprisk.NormalizedRiskCandidate, error)

func (internalBudgetProvider) Name() string                     { return "scamalytics" }
func (internalBudgetProvider) SchemaVersion() string            { return "v1" }
func (internalBudgetProvider) ValidateCredentials([]byte) error { return nil }
func (p internalBudgetProvider) Probe(ctx context.Context, client *http.Client, _ iprisk.ProbeInput) (*iprisk.NormalizedRiskCandidate, error) {
	return p(ctx, client)
}
func internalBudgetCandidate() *iprisk.NormalizedRiskCandidate {
	score := 40
	digest := sha256.Sum256([]byte("40"))
	return &iprisk.NormalizedRiskCandidate{Provider: "scamalytics", ProviderSchemaVersion: "v1", Status: domain.IPRiskStatusAvailable, Score: &score, NetworkClass: domain.NetworkClassUnknown, EvidenceDigest: "sha256:" + hex.EncodeToString(digest[:])}
}

func TestCollectRiskRequiresCompletedSupplierHTTPAndCountsEachRequest(t *testing.T) {
	for _, mode := range []string{"two_requests", "one_budget", "swallowed_denial", "zero_http", "reserve_failure", "release_failure", "only_transport_failure", "closed_unread", "open_body", "cancel_open_body", "background_inflight"} {
		t.Run(mode, func(t *testing.T) {
			budget := &requestBudgetFixture{}
			settings := requestBudgetSettings()
			if mode == "one_budget" || mode == "swallowed_denial" {
				settings.DailyRequestBudget = 1
			}
			if mode == "reserve_failure" {
				budget.reserveErr = errors.New("opaque secret in storage error")
			}
			if mode == "release_failure" {
				budget.releaseErr = errors.New("opaque secret in release error")
			}
			requestCtx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var queries, identities atomic.Int32
			var supplierBody *riskTrackedBody
			started, backgroundDone := make(chan struct{}), make(chan struct{})
			client := &http.Client{Transport: riskBudgetRoundTripper(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host == "cloudflare.com" {
					identities.Add(1)
					return riskResponse(req, io.NopCloser(strings.NewReader("ip=198.51.100.9\n"))), nil
				}
				queries.Add(1)
				if mode == "only_transport_failure" {
					return nil, errors.New("controlled transport failure")
				}
				if mode == "background_inflight" {
					close(started)
					<-req.Context().Done()
					return nil, req.Context().Err()
				}
				supplierBody = &riskTrackedBody{reader: strings.NewReader("40")}
				return riskResponse(req, supplierBody), nil
			})}
			var retained *http.Client
			provider := internalBudgetProvider(func(ctx context.Context, c *http.Client) (*iprisk.NormalizedRiskCandidate, error) {
				retained = c
				if mode == "zero_http" {
					return internalBudgetCandidate(), nil
				}
				if mode == "background_inflight" {
					go func() {
						defer close(backgroundDone)
						resp, _ := c.Do(riskRequest(context.Background()))
						if resp != nil {
							_ = resp.Body.Close()
						}
					}()
					<-started
					return internalBudgetCandidate(), nil
				}
				n := 1
				if mode == "two_requests" || mode == "one_budget" || mode == "swallowed_denial" {
					n = 2
				}
				for i := 0; i < n; i++ {
					resp, err := c.Do(riskRequest(ctx))
					if err != nil {
						if mode == "swallowed_denial" || mode == "only_transport_failure" {
							return internalBudgetCandidate(), nil
						}
						return nil, err
					}
					if mode == "closed_unread" {
						_ = resp.Body.Close()
						return internalBudgetCandidate(), nil
					}
					if mode == "open_body" || mode == "cancel_open_body" {
						if mode == "cancel_open_body" {
							cancel()
						}
						return internalBudgetCandidate(), nil
					}
					_, err = io.ReadAll(resp.Body)
					_ = resp.Body.Close()
					if err != nil {
						return nil, err
					}
				}
				return internalBudgetCandidate(), nil
			})
			runner := &DefaultRunner{riskBudget: budget, clock: time.Now}
			candidate, cap, err := runner.collectRisk(requestCtx, domain.Node{LogicalID: "node_aaaaaaaaaaaaaaaa"}, client, "", &riskExecution{provider: provider, settings: settings, credential: []byte("opaque-credential")})
			if mode == "background_inflight" {
				<-backgroundDone
			}
			if identities.Load() != 1 {
				t.Fatal("identity path was not exercised separately")
			}
			used, attempts, releases, active := budget.counts()
			switch mode {
			case "two_requests":
				if candidate == nil || cap.Verdict != domain.VerdictAvailable || err != nil || used != 2 || queries.Load() != 2 || releases != 2 {
					t.Fatalf("per-HTTP positive lost: cap=%+v err=%v counts=%d/%d/%d", cap, err, used, queries.Load(), releases)
				}
			case "release_failure":
				if candidate == nil || cap.Verdict != domain.VerdictAvailable || !errors.Is(err, errProbeRiskBudget) || used != 1 || releases != 1 || active != 1 {
					t.Fatalf("valid response lost or release failure hidden: %+v %v", cap, err)
				}
			case "reserve_failure":
				if candidate != nil || cap.Reason != "risk_budget_storage_failed" || !errors.Is(err, errProbeRiskBudget) || used != 0 || queries.Load() != 0 {
					t.Fatalf("reserve failure confused with response: %+v %v", cap, err)
				}
			case "one_budget", "swallowed_denial":
				if candidate != nil || cap.Verdict != domain.VerdictSkipped || cap.Reason != "risk_request_budget_exhausted" || err != nil || used != 1 || queries.Load() != 1 || attempts != 2 {
					t.Fatalf("denied request reached node transport or fabricated score: %+v %v counts=%d/%d/%d", cap, err, used, queries.Load(), attempts)
				}
			default:
				wantReason := "risk_candidate_unverified"
				if mode == "only_transport_failure" {
					wantReason = "transport_error"
				}
				if mode == "cancel_open_body" {
					wantReason = "cancelled"
				}
				if candidate != nil || cap.Verdict == domain.VerdictAvailable || cap.Reason != wantReason || err != nil {
					t.Fatalf("unverified candidate accepted: %+v %v", cap, err)
				}
				if mode == "zero_http" && (used != 0 || attempts != 0 || queries.Load() != 0) {
					t.Fatal("zero-HTTP candidate charged supplier budget")
				}
			}
			if mode == "only_transport_failure" && (cap.Verdict != domain.VerdictError || cap.FailureStage != "risk_score" || cap.RiskScore != "") {
				t.Fatalf("successful identity must not certify failed score query: %+v", cap)
			}
			if supplierBody != nil && supplierBody.closed.Load() != 1 {
				t.Fatal("supplier response body not closed exactly once")
			}
			if mode != "release_failure" && active != 0 {
				t.Fatal("operation left active budget leases")
			}
			if err != nil && strings.Contains(err.Error(), "opaque secret") {
				t.Fatal("storage details leaked")
			}
			// A provider retaining the client cannot start new HTTP after return.
			before := queries.Load()
			if _, err := retained.Do(riskRequest(context.Background())); err == nil || queries.Load() != before {
				t.Fatal("retained provider client admitted late request")
			}
		})
	}
}
