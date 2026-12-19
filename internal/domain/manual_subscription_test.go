package domain_test

import (
	"encoding/json"
	"strings"
	"testing"

	"clash-sub-parser/internal/domain"
)

func TestManualSubscriptionValidationAndCredentialIdentity(t *testing.T) {
	base := domain.ManualSubscriptionCommand{Name: "linuxdo-家宽", RequestKey: "key", ActorKind: domain.ActorKindAdmin, ActorSubject: "synthetic-admin", Nodes: []domain.ManualHTTPNode{{Name: "US Mesa", Server: "proxy.synthetic.invalid", Port: 44445, Username: "u1", Password: "p1"}}}
	if err := base.Validate(); err != nil {
		t.Fatal(err)
	}
	other := base
	other.Nodes = append([]domain.ManualHTTPNode(nil), base.Nodes...)
	other.Nodes[0].Username = "u2"
	if err := other.Validate(); err != nil {
		t.Fatal(err)
	}
	dup := base
	dup.Nodes = append(append([]domain.ManualHTTPNode(nil), base.Nodes...), base.Nodes[0])
	if err := dup.Validate(); err == nil || !strings.Contains(err.Error(), "Duplicate") {
		t.Fatalf("duplicate error=%v", err)
	}
	cases := []domain.ManualHTTPNode{{Name: "n", Server: "https://proxy.synthetic.invalid", Port: 3}, {Name: "n", Server: "proxy.synthetic.invalid/path", Port: 3}, {Name: "n", Server: "proxy.synthetic.invalid", Port: 65536}, {Name: "n", Server: "proxy.synthetic.invalid", Port: 3, Username: "only"}, {Name: "n", Server: "proxy.synthetic.invalid", Port: 3, Username: "u\n", Password: "p"}}
	for _, node := range cases {
		c := base
		c.Nodes = []domain.ManualHTTPNode{node}
		if err := c.Validate(); err == nil {
			t.Fatal("accepted invalid row")
		}
	}
}

func TestManualSubscriptionRequiresVerifiedManagementScope(t *testing.T) {
	base := domain.ManualSubscriptionCommand{
		Name: "Synthetic manual", RequestKey: "synthetic-scope-key", ActorKind: domain.ActorKindAdmin, ActorSubject: "synthetic-admin",
		Nodes: []domain.ManualHTTPNode{{Name: "Synthetic node", Server: "proxy.synthetic.invalid", Port: 44445}},
	}
	for i, scope := range []struct {
		kind    domain.ActorKind
		subject string
	}{
		{kind: domain.ActorKindAdmin},
		{kind: domain.ActorKindAdmin, subject: " \t "},
		{kind: domain.ActorKindAdmin, subject: "synthetic\x00admin"},
		{kind: domain.ActorKindAdmin, subject: "synthetic\nadmin"},
		{kind: domain.ActorKindAnonymous, subject: "synthetic-admin"},
		{kind: domain.ActorKindSystem, subject: "synthetic-admin"},
		{subject: "synthetic-admin"},
	} {
		c := base
		c.ActorKind, c.ActorSubject = scope.kind, scope.subject
		de, ok := domain.AsDomainError(c.Validate())
		if !ok || de.Category != domain.CategorySecurity || de.Code != "manual_import_forbidden" || de.Message != "A valid management identity is required for manual import" {
			t.Fatalf("invalid management scope case %d did not return fixed security rejection", i)
		}
	}
	for _, subject := range []string{"synthetic-admin", " Synthetic-Admin "} {
		c := base
		c.ActorSubject = subject
		if err := c.Validate(); err != nil || c.ActorSubject != subject {
			t.Fatal("valid management subject must retain its original bytes")
		}
	}
	encoded, err := json.Marshal(base)
	if err != nil {
		t.Fatal("command serialization failed")
	}
	if strings.Contains(string(encoded), base.ActorSubject) || strings.Contains(string(encoded), "actor_subject") || strings.Contains(string(encoded), "ActorSubject") {
		t.Fatal("internal management subject must not be serialized")
	}
}
