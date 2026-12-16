package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"testing"

	"clash-sub-parser/internal/domain"
)

// This wrapper deliberately exposes only reads, even when backed by *sql.Tx.
// A future accidental write-capability requirement must fail at compile time.
type policyReadSnapshot struct{ readQuery }

var _ func(context.Context, readQuery, string, string) ([]domain.PolicyRule, error) = readPolicyRules

func TestPolicyRulesAcceptReadOnlyFactsBoundary(t *testing.T) {
	db := setupTestDB(t)
	db.SetMaxOpenConns(1)
	defer db.Close()
	ctx := context.Background()
	for _, query := range []string{
		`INSERT INTO configuration_revisions(id,state,content_digest,created_at) VALUES('read-interface','draft','synthetic',CURRENT_TIMESTAMP)`,
		`INSERT INTO rule_categories(id,name,sort_order) VALUES('read-interface-category','Read interface category',-100)`,
		`INSERT INTO policy_rules(id,revision_id,category_id,category,name,builtin_target,expression,position,enabled) VALUES('read-first','read-interface','read-interface-category','Read interface category','first','DIRECT','DOMAIN,fixture.invalid',10,1)`,
		`INSERT INTO policy_rules(id,revision_id,category,name,builtin_target,expression,position,enabled) VALUES('read-last','read-interface','','last','DIRECT','MATCH',0,1)`,
	} {
		if _, err := db.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	reader := policyReadSnapshot{readQuery: tx}
	rules, err := readPolicyRules(ctx, reader, "read-interface", "")
	if err != nil || len(rules) != 2 || rules[0].ID != "read-first" || rules[1].ID != "read-last" {
		t.Fatalf("read-only policy order: %+v %v", rules, err)
	}
	filtered, err := readPolicyRules(ctx, reader, "read-interface", "read-interface-category")
	if err != nil || len(filtered) != 1 || !reflect.DeepEqual(filtered[0], rules[0]) {
		t.Fatalf("read-only category filter: %+v %v", filtered, err)
	}
	facts := &ConsistentFacts{}
	if err := loadPolicyRules(ctx, reader, "read-interface", facts); err != nil || !reflect.DeepEqual(facts.PolicyRules, rules) {
		t.Fatalf("facts read boundary changed rules: %+v %v", facts.PolicyRules, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	// Query failures still propagate through both direct and facts consumers;
	// there is no fallback to a fresh database handle or an empty rule list.
	if _, err := readPolicyRules(ctx, reader, "read-interface", ""); !errors.Is(err, sql.ErrTxDone) {
		t.Fatalf("direct reader swallowed ended snapshot: %v", err)
	}
	if err := loadPolicyRules(ctx, reader, "read-interface", &ConsistentFacts{}); !errors.Is(err, sql.ErrTxDone) {
		t.Fatalf("facts reader swallowed ended snapshot: %v", err)
	}
}
