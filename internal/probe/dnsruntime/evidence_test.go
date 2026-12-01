package dnsruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"reflect"
	"strings"
	"sync"
	"testing"

	"clash-sub-parser/internal/domain"
	R "github.com/metacubex/mihomo/component/resolver"
)

type observedResolverFixture struct {
	R.Resolver
	lookup func(context.Context, string) ([]netip.Addr, error)
	ech    func(context.Context, string) ([]byte, error)
}

func (r *observedResolverFixture) LookupIP(c context.Context, h string) ([]netip.Addr, error) {
	return r.lookup(c, h)
}
func (r *observedResolverFixture) LookupIPv4(c context.Context, h string) ([]netip.Addr, error) {
	return r.lookup(c, h)
}
func (r *observedResolverFixture) LookupIPv6(c context.Context, h string) ([]netip.Addr, error) {
	return r.lookup(c, h)
}
func (r *observedResolverFixture) ResolveECH(c context.Context, h string) ([]byte, error) {
	return r.ech(c, h)
}

func hasLookup(e *domain.ProbeDNSQueryEvidence, stage, code string) bool {
	if e != nil {
		for _, v := range e.Observed {
			if v.Stage == stage && v.Code == code && v.Count > 0 {
				return true
			}
		}
	}
	return false
}

func TestEvidenceObserverPreservesResultsAndCausalIdentity(t *testing.T) {
	ips := []netip.Addr{netip.MustParseAddr("192.0.2.1")}
	material := []byte("synthetic-secret-not-valid-ECH")
	calls := 0
	fixture := &observedResolverFixture{lookup: func(_ context.Context, h string) ([]netip.Addr, error) {
		if h != "private.node.test" {
			t.Fatal("query rewritten")
		}
		calls++
		return ips, nil
	}, ech: func(_ context.Context, h string) ([]byte, error) {
		if h != "private.node.test" {
			t.Fatal("ECH identity rewritten")
		}
		calls++
		return material, nil
	}}
	observer := &resolverObserver{Resolver: fixture}
	ctx, rec := newLookupRecorder(context.Background())
	for _, fn := range []func(context.Context, string) ([]netip.Addr, error){observer.LookupIP, observer.LookupIPv4, observer.LookupIPv6} {
		got, err := fn(ctx, "private.node.test")
		if err != nil || !reflect.DeepEqual(got, ips) {
			t.Fatal("address result altered")
		}
	}
	b, err := observer.ResolveECH(ctx, "private.node.test")
	if err != nil || !reflect.DeepEqual(b, material) || calls != 4 {
		t.Fatal("method called more than once or bytes altered")
	}
	e := dialEvidence(ctx, rec, nil)
	if e.Code != "" || e.Environment || len(e.Observed) != 4 || !hasLookup(e, "ech", "ech_material_returned") {
		t.Fatal("success fabricated validity or lost facts")
	}
	fixture.lookup = func(context.Context, string) ([]netip.Addr, error) { return nil, R.ErrIPNotFound }
	_, late := observer.LookupIP(ctx, "private.node.test")
	if late != R.ErrIPNotFound || !reflect.DeepEqual(e, rec.seal()) {
		t.Fatal("late lookup changed sealed evidence")
	}
	_, unbound := observer.LookupIP(context.Background(), "private.node.test")
	if unbound != R.ErrIPNotFound {
		t.Fatal("background lookup acquired a marker")
	}

	ctx, a := newLookupRecorder(context.Background())
	cause := recordLookup(ctx, "node_address", "lookup_ipv4", "dns_lookup_timeout", context.DeadlineExceeded)
	if !errors.Is(cause, context.DeadlineExceeded) {
		t.Fatal("marker broke errors.Is")
	}
	_, other := newLookupRecorder(context.Background())
	foreign := &lookupCause{owner: other, stage: "node_address", code: "dns_lookup_timeout", cause: context.DeadlineExceeded}
	for _, tc := range []struct {
		name  string
		err   error
		stage string
		env   bool
	}{
		{"wrapped", fmt.Errorf("private endpoint: %w", cause), "node_address", true},
		{"joined-same", errors.Join(cause, cause), "node_address", true},
		{"joined-unknown", errors.Join(cause, errors.New("secret transport")), "outbound_unknown", false},
		{"foreign", foreign, "outbound_unknown", false},
		{"vless-string-loss", fmt.Errorf("%s", cause), "outbound_unknown", false},
		{"recovered", nil, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := dialEvidence(ctx, a, tc.err)
			if got.Stage != tc.stage || got.Environment != tc.env {
				t.Fatalf("wrong causal result: %+v", got)
			}
		})
	}
}

func TestEvidenceConcurrentDialReturnAndSeal(t *testing.T) {
	// Two same-name waiters have independent recorders even when one returns on
	// cancellation and the other receives material (as with a shared core query).
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	r := &resolverObserver{Resolver: &observedResolverFixture{lookup: func(ctx context.Context, _ string) ([]netip.Addr, error) {
		entered <- struct{}{}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
			return []netip.Addr{netip.MustParseAddr("192.0.2.1")}, nil
		}
	}}}
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, ar := newLookupRecorder(base)
	b, br := newLookupRecorder(context.Background())
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _, _ = r.LookupIPv4(a, "same.private.test") }()
	go func() { defer wg.Done(); _, _ = r.LookupIPv4(b, "same.private.test") }()
	<-entered
	<-entered
	cancel()
	// Seal A before completion too: either the canceled return is captured or it
	// is not observed. It can never be replaced with B's successful return.
	ae := ar.seal()
	close(release)
	wg.Wait()
	be := br.seal()
	if !reflect.DeepEqual(ae, ar.seal()) || hasLookup(ae, "node_address", "address_returned") || !hasLookup(be, "node_address", "address_returned") || hasLookup(be, "node_address", "dns_lookup_cancelled") {
		t.Fatal("cross-dial or late attribution")
	}
}

func TestEvidenceDecoderAndFixedErrorsRejectSecrets(t *testing.T) {
	secret := "https://private.test/dns?token=synthetic-secret"
	for _, tc := range []struct {
		m    message
		code string
		env  bool
	}{
		{message{Code: secret}, "worker_reply_invalid", false},
		{message{Code: "node_dns_no_address", Evidence: &domain.ProbeDNSQueryEvidence{Stage: "node_address", Code: "node_dns_no_address", Environment: true}}, "node_dns_no_address", false},
		{message{Code: "dns_lookup_timeout", Evidence: &domain.ProbeDNSQueryEvidence{Stage: "ech", Code: "dns_lookup_timeout", Environment: false}}, "dns_lookup_timeout", true},
		{message{Code: "dns_lookup_timeout", Evidence: &domain.ProbeDNSQueryEvidence{Stage: secret, Code: "dns_lookup_timeout", Environment: true}}, "worker_reply_invalid", false},
		{message{Code: "ech_lookup_failed", Evidence: &domain.ProbeDNSQueryEvidence{Stage: "ech", Code: "ech_lookup_failed", Observed: []domain.ProbeDNSLookup{{Stage: "ech", Method: "resolve_ech", Code: secret, Count: 255}}}}, "ech_lookup_failed", false},
		{message{Code: "node_build_failed"}, "node_build_failed", false},
	} {
		wire, err := encodeFrame(tc.m)
		if err != nil {
			t.Fatal(err)
		}
		var reply message
		if err = readFrame(strings.NewReader(string(wire)), &reply); err != nil {
			t.Fatal(err)
		}
		got := replyError(reply)
		evidence := EvidenceFromError(got)
		if got.Error() != tc.code || evidence.Environment != tc.env {
			t.Fatal("unsafe decoder classification")
		}
		b, _ := json.Marshal(evidence)
		if strings.Contains(string(b), "private.test") || strings.Contains(got.Error(), "synthetic-secret") {
			t.Fatal("secret crossed decoder")
		}
	}
	if mixed := EvidenceFromError(errors.Join(&StageError{Stage: "ech", Code: "dns_lookup_timeout"}, errors.New("unknown sibling"))); mixed == nil || mixed.Environment || mixed.Stage != "outbound_unknown" {
		t.Fatal("parent joined error promoted an unknown sibling")
	}
	if (&StageError{Code: secret, Stage: secret}).Error() != "worker_reply_invalid" {
		t.Fatal("Error leaked arbitrary text")
	}
	if got := lookupCode(context.Background(), "node_address", R.ErrIPNotFound); got != "node_dns_no_address" {
		t.Fatal("no address promoted to infrastructure")
	}
	if got := lookupCode(context.Background(), "ech", errors.New("no ECH config found in DNS records")); got != "ech_lookup_failed" {
		t.Fatal("invented missing-record sentinel")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if lookupCode(cancelled, "ech", context.DeadlineExceeded) != "dns_lookup_cancelled" {
		t.Fatal("control deadline overridden")
	}
}
