package dnsruntime

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"

	"clash-sub-parser/internal/domain"
	R "github.com/metacubex/mihomo/component/resolver"
)

// StageError is the only query diagnostic crossing the worker boundary. Error
// returns a fixed token even when constructed with untrusted fields. It never
// unwraps a raw core error into the parent process.
type StageError domain.ProbeDNSQueryEvidence

func (e *StageError) Error() string {
	if e == nil {
		return "worker_reply_invalid"
	}
	v := domain.SanitizeProbeDNSQueryEvidence((*domain.ProbeDNSQueryEvidence)(e))
	if v.Code == "" {
		return "worker_reply_invalid"
	}
	return v.Code
}
func EvidenceFromError(err error) *domain.ProbeDNSQueryEvidence {
	return errorEvidence(err, 0)
}
func errorEvidence(err error, depth int) *domain.ProbeDNSQueryEvidence {
	if err == nil || depth > 32 {
		return nil
	}
	if stage, ok := err.(*StageError); ok {
		if stage == nil {
			return nil
		}
		v := domain.SanitizeProbeDNSQueryEvidence((*domain.ProbeDNSQueryEvidence)(stage))
		if v.Code == "" {
			v.Stage, v.Code = "control", "worker_reply_invalid"
		}
		return v
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		children := joined.Unwrap()
		if len(children) == 0 || len(children) > 64 {
			return nil
		}
		var out, terminal *domain.ProbeDNSQueryEvidence
		allSame := true
		for _, child := range children {
			v := errorEvidence(child, depth+1)
			if v == nil {
				allSame = false
				continue
			}
			out = domain.MergeDNSObservations(out, v)
			if terminal == nil {
				terminal = v
			} else if terminal.Stage != v.Stage || terminal.Code != v.Code {
				allSame = false
			}
		}
		if out == nil {
			return nil
		}
		out.Stage, out.Code = "outbound_unknown", "outbound_dial_failed"
		if allSame && terminal != nil {
			out.Stage, out.Code = terminal.Stage, terminal.Code
		}
		return domain.SanitizeProbeDNSQueryEvidence(out)
	}
	if wrapped, ok := err.(interface{ Unwrap() error }); ok {
		return errorEvidence(wrapped.Unwrap(), depth+1)
	}
	return nil
}

// Both control and stream replies use this decoder. In particular a forged
// environment boolean or arbitrary Code string is never trusted.
func replyError(reply message) error {
	if reply.Code == "" {
		return nil
	}
	if reply.Evidence != nil {
		v := domain.SanitizeProbeDNSQueryEvidence(reply.Evidence)
		if v.Code == reply.Code && v.Code != "" && v.Stage != "dns_runtime" {
			return (*StageError)(v)
		}
		return &StageError{Stage: "control", Code: "worker_reply_invalid"}
	}
	stage := "control"
	if reply.Code == "outbound_dial_failed" {
		stage = "outbound_unknown"
	}
	if valid, _ := domain.DNSStageCode(stage, reply.Code); !valid {
		return &StageError{Stage: "control", Code: "worker_reply_invalid"}
	}
	return &StageError{Stage: stage, Code: reply.Code}
}
func evidenceReply(e *domain.ProbeDNSQueryEvidence) message {
	e = domain.SanitizeProbeDNSQueryEvidence(e)
	return message{Code: e.Code, Evidence: e}
}

// This recorder lives on one DialContext only. It is never a session/global
// "current query", and is sealed before a connected stream changes owners.
type lookupRecorderKey struct{}
type lookupRecorder struct {
	mu     sync.Mutex
	sealed bool
	facts  map[domain.ProbeDNSLookup]uint8
}

func newLookupRecorder(ctx context.Context) (context.Context, *lookupRecorder) {
	r := &lookupRecorder{facts: map[domain.ProbeDNSLookup]uint8{}}
	return context.WithValue(ctx, lookupRecorderKey{}, r), r
}

type lookupCause struct {
	owner       *lookupRecorder
	stage, code string
	cause       error
}

func (e *lookupCause) Error() string { return e.cause.Error() }
func (e *lookupCause) Unwrap() error { return e.cause }
func recordLookup(ctx context.Context, stage, method, code string, err error) error {
	r, _ := ctx.Value(lookupRecorderKey{}).(*lookupRecorder)
	if r == nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sealed {
		return err
	}
	fact := domain.ProbeDNSLookup{Stage: stage, Method: method, Code: code}
	if r.facts[fact] < 255 {
		r.facts[fact]++
	}
	if err == nil {
		return nil
	}
	return &lookupCause{owner: r, stage: stage, code: code, cause: err}
}
func (r *lookupRecorder) seal() *domain.ProbeDNSQueryEvidence {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sealed = true
	e := &domain.ProbeDNSQueryEvidence{}
	for fact, n := range r.facts {
		fact.Count = n
		e.Observed = append(e.Observed, fact)
	}
	return domain.SanitizeProbeDNSQueryEvidence(e)
}

// resolverObserver forwards every call once and preserves all result bytes and
// query names. Exchange/cache/connection methods remain delegated to Mihomo.
type resolverObserver struct{ R.Resolver }

func (r *resolverObserver) addresses(ctx context.Context, host, method string, fn func(context.Context, string) ([]netip.Addr, error)) ([]netip.Addr, error) {
	ips, err := fn(ctx, host)
	code := "address_returned"
	if err != nil {
		code = lookupCode(ctx, "node_address", err)
	} else if len(ips) == 0 {
		code = "node_dns_no_address"
	}
	return ips, recordLookup(ctx, "node_address", method, code, err)
}
func (r *resolverObserver) LookupIP(ctx context.Context, host string) ([]netip.Addr, error) {
	return r.addresses(ctx, host, "lookup_ip", r.Resolver.LookupIP)
}
func (r *resolverObserver) LookupIPv4(ctx context.Context, host string) ([]netip.Addr, error) {
	return r.addresses(ctx, host, "lookup_ipv4", r.Resolver.LookupIPv4)
}
func (r *resolverObserver) LookupIPv6(ctx context.Context, host string) ([]netip.Addr, error) {
	return r.addresses(ctx, host, "lookup_ipv6", r.Resolver.LookupIPv6)
}
func (r *resolverObserver) ResolveECH(ctx context.Context, host string) ([]byte, error) {
	b, err := r.Resolver.ResolveECH(ctx, host)
	code := "ech_material_returned"
	if err != nil {
		code = lookupCode(ctx, "ech", err)
	}
	return b, recordLookup(ctx, "ech", "resolve_ech", code, err)
}
func genericLookupCode(stage string) string {
	if stage == "ech" {
		return "ech_lookup_failed"
	}
	if stage == "bootstrap" {
		return "bootstrap_lookup_failed"
	}
	return "node_dns_lookup_failed"
}
func lookupCode(ctx context.Context, stage string, err error) string {
	if ctx.Err() != nil {
		return "dns_lookup_cancelled"
	}
	return lookupErrorCode(stage, err)
}
func lookupErrorCode(stage string, err error) string {
	// These are typed facts at the OUTER method return. Core batchExchange
	// wraps its first cause with a generic multi-%w annotation; do not inspect
	// that annotation's text or claim individual upstream/RCODE attribution.
	switch {
	case errors.Is(err, context.Canceled):
		return "dns_lookup_cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "dns_lookup_timeout"
	case errors.Is(err, errEgress):
		return "dns_egress_denied"
	case stage != "ech" && errors.Is(err, R.ErrIPNotFound):
		return "node_dns_no_address"
	}
	var network net.Error
	if errors.As(err, &network) && network.Timeout() {
		return "dns_lookup_timeout"
	}
	return genericLookupCode(stage)
}

// terminalCause requires every joined leaf to carry this dial's causal marker
// and the same terminal pair. Observed failures recovered by a successful dial,
// VLESS's %s string conversion, and mixed/foreign branches never prove causality.
func terminalCause(err error, owner *lookupRecorder, depth int) (stage, code string, ok bool) {
	if err == nil || depth > 32 {
		return "", "", false
	}
	if marker, yes := err.(*lookupCause); yes {
		return marker.stage, marker.code, marker.owner == owner
	}
	if joined, yes := err.(interface{ Unwrap() []error }); yes {
		children := joined.Unwrap()
		if len(children) == 0 || len(children) > 64 {
			return "", "", false
		}
		for _, child := range children {
			s, c, valid := terminalCause(child, owner, depth+1)
			if !valid || stage != "" && (stage != s || code != c) {
				return "", "", false
			}
			stage, code = s, c
		}
		return stage, code, true
	}
	if wrapped, yes := err.(interface{ Unwrap() error }); yes {
		return terminalCause(wrapped.Unwrap(), owner, depth+1)
	}
	return "", "", false
}
func dialEvidence(ctx context.Context, recorder *lookupRecorder, err error) *domain.ProbeDNSQueryEvidence {
	e := recorder.seal()
	if err == nil {
		return e
	}
	e.Stage, e.Code = "outbound_unknown", "outbound_dial_failed"
	if ctx.Err() == nil {
		if stage, code, ok := terminalCause(err, recorder, 0); ok {
			e.Stage, e.Code = stage, code
		}
	}
	return domain.SanitizeProbeDNSQueryEvidence(e)
}
func initializationEvidence(err error) *domain.ProbeDNSQueryEvidence {
	if e := EvidenceFromError(err); e != nil {
		return e
	}
	code := "dns_initialization_failed"
	if errors.Is(err, errEgress) {
		code = "dns_egress_denied"
	}
	return domain.SanitizeProbeDNSQueryEvidence(&domain.ProbeDNSQueryEvidence{Stage: "initialization", Code: code})
}
