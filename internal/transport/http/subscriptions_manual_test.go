package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"clash-sub-parser/internal/domain"
)

func TestManualSubscriptionStrictDecode(t *testing.T) {
	valid := `{"name":"linuxdo-家宽","nodes":[{"name":"美国·梅萨","server":"proxy.synthetic.invalid","port":44445,"username":"synthetic-u","password":"synthetic-p"}]}`
	r := httptest.NewRequest("POST", "/api/v1/subscriptions/manual", strings.NewReader(valid))
	r.Header.Set("Idempotency-Key", "synthetic")
	r = r.WithContext(WithAuthContext(r.Context(), &AuthContext{ActorKind: ActorKindAdmin, Subject: "synthetic-admin", AuthMethod: AuthMethodBearer}))
	c, err := decodeManualSubscription(httptest.NewRecorder(), r)
	if err != nil || !c.Enabled || len(c.Nodes) != 1 || c.ActorSubject != "synthetic-admin" || c.ActorKind != domain.ActorKindAdmin {
		t.Fatalf("valid decode err=%v", err)
	}
	cases := []string{`null`, `[]`, `{"name":"a","name":"b","nodes":[]}`, `{"name":"a","unexpected":"synthetic-secret","nodes":[]}`, `{"name":"a","nodes":[null]}`, `{"name":"a","nodes":[{"name":"n","server":"proxy.synthetic.invalid","port":3.5}]}`, `{"name":"a","nodes":[{"name":"n","server":"proxy.synthetic.invalid","port":3,"tls":true}]}`, valid + `{}`, strings.Repeat(" ", 1<<20) + valid, `{"name":"a","actor_subject":"synthetic-secret","nodes":[]}`, `{"name":"a","ActorSubject":"synthetic-secret","nodes":[]}`}
	for i, body := range cases {
		r := httptest.NewRequest("POST", "/api/v1/subscriptions/manual", strings.NewReader(body))
		r.Header.Set("Idempotency-Key", "synthetic")
		r = r.WithContext(WithAuthContext(r.Context(), &AuthContext{ActorKind: ActorKindAdmin, Subject: "synthetic-admin", AuthMethod: AuthMethodBearer}))
		_, err := decodeManualSubscription(httptest.NewRecorder(), r)
		if err == nil {
			t.Fatalf("accepted case %d", i)
		}
		de, ok := domain.AsDomainError(err)
		if !ok || de.Category != domain.CategoryValidation {
			t.Fatalf("strict input case %d did not reach input validation", i)
		}
		if strings.Contains(err.Error(), "synthetic-secret") {
			t.Fatal("unsafe error echo")
		}
	}
}

func TestManualSubscriptionDecodeRejectsMissingOrInvalidAuthContext(t *testing.T) {
	body := `{"name":"Synthetic manual","nodes":[{"name":"Synthetic node","server":"proxy.synthetic.invalid","port":44445}]}`
	for i, auth := range []*AuthContext{
		nil,
		{ActorKind: ActorKindAdmin},
		{ActorKind: ActorKindAdmin, Subject: "   "},
		{ActorKind: ActorKindAnonymous, Subject: "synthetic-admin"},
	} {
		r := httptest.NewRequest("POST", "/api/v1/subscriptions/manual", strings.NewReader(body))
		r.Header.Set("Idempotency-Key", "synthetic")
		if auth != nil {
			r = r.WithContext(WithAuthContext(r.Context(), auth))
		}
		_, err := decodeManualSubscription(httptest.NewRecorder(), r)
		de, ok := domain.AsDomainError(err)
		if !ok || de.Category != domain.CategorySecurity {
			t.Fatalf("invalid auth context case %d must return a security rejection", i)
		}
		w := httptest.NewRecorder()
		r = httptest.NewRequest("POST", "/api/v1/subscriptions/manual", strings.NewReader(body))
		r.Header.Set("Idempotency-Key", "synthetic")
		if auth != nil {
			r = r.WithContext(WithAuthContext(r.Context(), auth))
		}
		(subscriptionHandler{}).createManual(w, r)
		if w.Result().StatusCode != http.StatusForbidden || w.Result().Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("invalid handler context case %d must return a non-cacheable 403", i)
		}
	}
}
