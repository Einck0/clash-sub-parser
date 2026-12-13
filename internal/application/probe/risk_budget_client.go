package probe

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"net/http"
	"sync"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/probe/iprisk"
	"clash-sub-parser/internal/probe/platform"
)

var errRiskOperationClosed = errors.New("risk operation closed")

// Counts are admitted attempts at the node RoundTripper, not remote billing.
// Identity lookups never use this transport. The underlying node transport must
// honor request cancellation, as required by the ordinary runner client.
type riskBudgetClient struct {
	mu       sync.Mutex
	wg       sync.WaitGroup
	base     http.RoundTripper
	budget   domain.IPRiskRequestBudget
	settings domain.IPRiskProviderSettings
	clock    func() time.Time
	ctx      context.Context
	cancel   context.CancelFunc
	closed   bool
	inflight int // RoundTrip stacks, independently of response-body ownership.
	cleanup  context.Context
	calls    map[*riskBudgetCall]struct{}
	state    riskBudgetState
}

type riskBudgetState struct {
	admitted, delegated, responses, completed           int
	exhausted, reserveFailed, releaseFailed, incomplete bool
	responseFailure                                     string
	bodyDigests                                         map[string]struct{} // EOF evidence only; never retain raw provider bytes.
}

func (s riskBudgetState) storageError() error {
	if s.reserveFailed || s.releaseFailed {
		return errProbeRiskBudget
	}
	return nil
}

func newRiskBudgetClient(ctx context.Context, base http.RoundTripper, budget domain.IPRiskRequestBudget, settings domain.IPRiskProviderSettings, clock func() time.Time) *riskBudgetClient {
	ctx, cancel := context.WithCancel(ctx)
	return &riskBudgetClient{base: base, budget: budget, settings: settings, clock: clock, ctx: ctx, cancel: cancel, calls: make(map[*riskBudgetCall]struct{})}
}

type riskBudgetCall struct {
	op         *riskBudgetClient
	ctx        context.Context
	cancel     context.CancelFunc
	stop       func() bool
	cancelDone chan struct{}
	lease      string
	body       io.ReadCloser
	// cleaning is protected by op.mu. A call remains tracked until release ends.
	cleaning bool
	once     sync.Once
	closeErr error
}

func (t *riskBudgetClient) RoundTrip(req *http.Request) (*http.Response, error) {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		closeRiskRequest(req)
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		return nil, errRiskOperationClosed
	}
	if err := t.ctx.Err(); err != nil {
		t.mu.Unlock()
		closeRiskRequest(req)
		return nil, err
	}
	// Keep request values/earlier deadlines, while enforcing the operation's
	// deadline and cancellation even for adapter-created background contexts.
	var ctx context.Context
	var cancel context.CancelFunc
	if deadline, ok := t.ctx.Deadline(); ok {
		ctx, cancel = context.WithDeadline(req.Context(), deadline)
	} else {
		ctx, cancel = context.WithCancel(req.Context())
	}
	call := &riskBudgetCall{op: t, ctx: ctx, cancel: cancel, cancelDone: make(chan struct{})}
	call.stop = context.AfterFunc(t.ctx, func() { defer close(call.cancelDone); cancel() })
	t.calls[call] = struct{}{}
	t.inflight++
	t.wg.Add(2) // One RoundTrip stack and one lease/body cleanup; Add is gated.
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		t.inflight--
		t.mu.Unlock()
		t.wg.Done()
	}()

	lease, err := t.budget.Reserve(ctx, t.settings, t.clock().UTC())
	if err != nil || lease == "" {
		t.mu.Lock()
		if ctx.Err() != nil {
			t.state.responseFailure = platform.ResponseReason(ctx.Err())
		} else if de, ok := domain.AsDomainError(err); ok && de.Code == "risk_request_budget_exhausted" {
			t.state.exhausted = true
		} else {
			t.state.reserveFailed = true
		}
		t.mu.Unlock()
		closeRiskRequest(req)
		call.finish(nil, "")
		if err != nil {
			return nil, err
		}
		return nil, errProbeRiskBudget
	}
	call.lease = lease
	t.mu.Lock()
	t.state.admitted++
	closed := t.closed
	opErr := t.ctx.Err()
	callErr := ctx.Err()
	delegating := !closed && callErr == nil && opErr == nil
	if delegating {
		t.state.delegated++
	}
	t.mu.Unlock()
	if !delegating {
		closeRiskRequest(req)
		if callErr == nil {
			callErr = opErr
		}
		if callErr == nil {
			callErr = errRiskOperationClosed
		}
		call.finish(callErr, "")
		return nil, callErr
	}
	resp, err := t.base.RoundTrip(req.WithContext(ctx))
	if err != nil {
		// A defensive response+error must not strand an owned body.
		if resp != nil && resp.Body != nil {
			t.mu.Lock()
			call.body = resp.Body
			t.mu.Unlock()
		}
		call.finish(err, "")
		return nil, err
	}
	if resp == nil || resp.Body == nil {
		err := errors.New("risk transport returned no response body")
		call.finish(err, "")
		return nil, err
	}
	t.mu.Lock()
	call.body = resp.Body
	t.state.responses++
	closed = t.closed
	t.mu.Unlock()
	if callErr := ctx.Err(); closed || callErr != nil {
		if callErr == nil {
			callErr = errRiskOperationClosed
		}
		call.finish(callErr, "")
		return nil, callErr
	}
	resp.Body = &riskBudgetBody{call: call, hash: sha256.New()}
	return resp, nil
}

func closeRiskRequest(req *http.Request) {
	if req.Body != nil {
		_ = req.Body.Close()
	}
}

type riskBudgetBody struct {
	call *riskBudgetCall
	hash hash.Hash
}

func (b *riskBudgetBody) Read(p []byte) (int, error) {
	n, err := b.call.body.Read(p)
	_, _ = b.hash.Write(p[:n])
	if err != nil {
		var digest string
		if err == io.EOF {
			digest = "sha256:" + hex.EncodeToString(b.hash.Sum(nil))
		}
		b.call.finish(err, digest)
	}
	return n, err
}

func (b *riskBudgetBody) Close() error { b.call.finish(nil, ""); return b.call.closeErr }

// finish closes the actual body before releasing concurrency. EOF followed by
// Close, read errors, cancellation and operation cleanup all share this once.
func (c *riskBudgetCall) finish(readErr error, digest string) {
	c.once.Do(func() {
		if digest != "" && c.ctx.Err() != nil {
			readErr = c.ctx.Err()
		}
		c.cancel()
		if !c.stop() {
			<-c.cancelDone
		}
		if c.body != nil {
			c.closeErr = c.body.Close()
		}
		t := c.op
		t.mu.Lock()
		c.cleaning = true
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			if errors.Is(readErr, iprisk.ErrResponseTooLarge) {
				t.state.responseFailure = "risk_response_too_large"
			} else {
				t.state.responseFailure = platform.ResponseReason(readErr)
			}
		} else if c.closeErr != nil {
			t.state.responseFailure = "transport_error"
		} else if digest != "" {
			t.state.completed++
			if t.state.bodyDigests == nil {
				t.state.bodyDigests = make(map[string]struct{})
			}
			t.state.bodyDigests[digest] = struct{}{}
		}
		cleanup := t.cleanup
		t.mu.Unlock()
		if c.lease != "" {
			var done context.CancelFunc
			if cleanup == nil {
				cleanup, done = context.WithTimeout(context.WithoutCancel(c.ctx), 2*time.Second)
			}
			if err := t.budget.Release(cleanup, c.lease); err != nil {
				t.mu.Lock()
				t.state.releaseFailed = true
				t.mu.Unlock()
			}
			if done != nil {
				done()
			}
		}
		t.mu.Lock()
		delete(t.calls, c)
		t.mu.Unlock()
		t.wg.Done()
	})
}

// Finish owns all operations it admitted, including bodies already returned to
// the adapter. Close entry before canceling/waiting: no Add/Wait race or late
// request can outlive the returned snapshot. Cleanup releases run in parallel
// under one deadline, rather than N independent two-second serial deadlines.
func (t *riskBudgetClient) Finish() riskBudgetState {
	cleanup, done := context.WithTimeout(context.WithoutCancel(t.ctx), 2*time.Second)
	defer done()
	t.mu.Lock()
	t.closed = true
	t.cleanup = cleanup
	if t.inflight > 0 {
		t.state.incomplete = true
	}
	var bodies []*riskBudgetCall
	for c := range t.calls {
		if !c.cleaning {
			t.state.incomplete = true
		}
		if c.body != nil {
			bodies = append(bodies, c)
		}
	}
	t.mu.Unlock()
	t.cancel()
	var closing sync.WaitGroup
	for _, c := range bodies {
		closing.Add(1)
		go func(c *riskBudgetCall) { defer closing.Done(); c.finish(context.Canceled, "") }(c)
	}
	// Native node transport cancellation and bounded budget storage are the
	// termination contract. Do not detach unfinished cleanup on a timer.
	t.wg.Wait()
	closing.Wait()
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.state
}
