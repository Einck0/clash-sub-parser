package inventory_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"clash-sub-parser/internal/application/subscription"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/repository/sqlite"
)

func manualSyntheticCommand() domain.ManualSubscriptionCommand {
	c := domain.ManualSubscriptionCommand{Name: "linuxdo-家宽", Enabled: true, RequestKey: "synthetic-batch", ActorKind: domain.ActorKindAdmin, ActorSubject: "synthetic-admin"}
	for i, label := range []string{"美国·梅萨", "美国·洛杉矶", "美国·纽约", "美国·芝加哥", "墨西哥·坎昆"} {
		c.Nodes = append(c.Nodes, domain.ManualHTTPNode{Name: label, Server: "proxy.synthetic.invalid", Port: 44445, Username: fmt.Sprintf("synthetic-user-%d", i), Password: fmt.Sprintf("synthetic-password-%d", i)})
	}
	return c
}

func TestManualImportAtomicReplayMembershipAndNoNetwork(t *testing.T) {
	db, repo, svc, fetcher := setupOriginalTestDB(t)
	fetcher.onFetch = func(string) { t.Error("manual creation must not fetch") }
	ctx := context.Background()
	c := manualSyntheticCommand()
	result, err := svc.CreateManualSubscription(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if result.ImportedCount != 5 || result.SourceKind != domain.SubscriptionSourceManual {
		t.Fatalf("unexpected result: %+v", result)
	}
	again, err := svc.CreateManualSubscription(ctx, c)
	if err != nil || again != result {
		t.Fatalf("replay=%+v err=%v", again, err)
	}
	changed := c
	changed.Name = "different"
	if _, err := svc.CreateManualSubscription(ctx, changed); err == nil {
		t.Fatal("different content accepted")
	}
	sub, err := repo.GetByID(ctx, result.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sub.NodeCount != 5 || sub.SourceKind != domain.SubscriptionSourceManual || sub.SourceURLSecretRef != "" || sub.Config.EffectiveProbePolicy().Mode != domain.ProbePolicyModeDisabled {
		t.Fatalf("unsafe/incorrect metadata: %+v", sub)
	}
	schedules, err := sqlite.NewSubscriptionRepository(db).ListRefreshSchedules(ctx, 100, 0)
	if err != nil || len(schedules) != 0 {
		t.Fatalf("scheduled manual source: %d %v", len(schedules), err)
	}
	var count, intended, bodySize, status int
	if err := db.QueryRow(`SELECT count(*),count(DISTINCT logical_id) FROM nodes`).Scan(&count, &intended); err != nil || count != 5 || intended != 5 {
		t.Fatalf("identity counts=%d/%d err=%v", count, intended, err)
	}
	if err := db.QueryRow(`SELECT length(body_blob),http_status FROM subscription_payloads WHERE subscription_id=?`, result.ID).Scan(&bodySize, &status); err != nil || bodySize != 0 || status != 0 {
		t.Fatalf("invented remote payload=%d/%d err=%v", bodySize, status, err)
	}
	var originals int
	if err := db.QueryRow(`SELECT count(*) FROM subscription_original_configs`).Scan(&originals); err != nil || originals != 0 {
		t.Fatal("manual source created original response")
	}
	service := subscription.NewService(repo, sqlite.NewAuditRepository(db), subscription.WithReconciler(svc))
	if _, err := service.RefreshKeyed(ctx, result.ID, "", domain.ActorKindAdmin, "refresh"); err == nil {
		t.Fatal("manual refresh accepted")
	}
	// Direct inventory callers must be rejected before attempt admission or network.
	var beforeSequence, beforeFetches int
	if err := db.QueryRow(`SELECT attempt_sequence FROM subscription_current_state WHERE subscription_id=?`, result.ID).Scan(&beforeSequence); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM subscription_fetches WHERE subscription_id=?`, result.ID).Scan(&beforeFetches); err != nil {
		t.Fatal(err)
	}
	_, directErr := svc.RefreshSubscription(ctx, result.ID, domain.RefreshRequest{KeyDigest: "synthetic-direct-refresh"})
	if de, ok := domain.AsDomainError(directErr); !ok || de.Code != "manual_source_remote_operation" {
		t.Fatalf("direct refresh error=%v", directErr)
	}
	_, rawErr := svc.GetOriginalConfig(ctx, result.ID)
	if de, ok := domain.AsDomainError(rawErr); !ok || de.Code != "manual_source_remote_operation" {
		t.Fatalf("direct original error=%v", rawErr)
	}
	var afterSequence, afterFetches int
	if err := db.QueryRow(`SELECT attempt_sequence FROM subscription_current_state WHERE subscription_id=?`, result.ID).Scan(&afterSequence); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM subscription_fetches WHERE subscription_id=?`, result.ID).Scan(&afterFetches); err != nil {
		t.Fatal(err)
	}
	if beforeSequence != afterSequence || beforeFetches != afterFetches {
		t.Fatal("rejected direct operation mutated import facts")
	}
	_, err = service.Toggle(ctx, subscription.ToggleSubscriptionCommand{ID: sub.ID, Revision: sub.Revision, Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	disabled, err := repo.GetByID(ctx, sub.ID)
	if err != nil || disabled.NodeCount != 0 || disabled.SourceNodeCount != 5 {
		t.Fatalf("disabled membership incorrect %v", err)
	}
	encoded, _ := json.Marshal(result)
	for _, n := range c.Nodes {
		if strings.Contains(string(encoded), n.Password) {
			t.Fatal("password in response")
		}
	}
	second := manualSyntheticCommand()
	second.RequestKey = "synthetic-second-source"
	second.Name = "Synthetic shared source"
	shared, err := svc.CreateManualSubscription(ctx, second)
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.Delete(ctx, result.ID); err != nil {
		t.Fatal(err)
	}
	surviving, err := repo.GetByID(ctx, shared.ID)
	if err != nil || surviving.NodeCount != 5 {
		t.Fatalf("shared deletion lost membership: %v", err)
	}
	if _, err = sqlite.NewNodeResetRepository(db).ExecuteReset(ctx, false); err != nil {
		t.Fatal(err)
	}
	reset, err := repo.GetByID(ctx, shared.ID)
	if err != nil || reset.NodeCount != 0 || reset.SourceKind != domain.SubscriptionSourceManual {
		t.Fatalf("manual reset incorrect: %v", err)
	}
	replayed, err := svc.CreateManualSubscription(ctx, second)
	if err != nil || replayed != shared {
		t.Fatalf("reset replay changed receipt: %v", err)
	}
	reset, err = repo.GetByID(ctx, shared.ID)
	if err != nil || reset.NodeCount != 0 {
		t.Fatal("reset replay resurrected nodes")
	}
}

func TestManualImportRollsBackEveryRowAndConcurrentReplay(t *testing.T) {
	db, _, svc, _ := setupOriginalTestDB(t)
	ctx := context.Background()
	c := manualSyntheticCommand()
	if _, err := db.Exec(`CREATE TRIGGER fail_manual_entry BEFORE INSERT ON subscription_entries WHEN NEW.ordinal=3 BEGIN SELECT RAISE(ABORT,'synthetic write failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateManualSubscription(ctx, c); err == nil {
		t.Fatal("write fault accepted")
	}
	for _, table := range []string{"subscriptions", "subscription_fetches", "subscription_payloads", "subscription_entries", "nodes", "node_sources", "node_connection_versions", "node_connection_heads", "subscription_manual_receipts", "audit_events"} {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("partial commit table=%s count=%d err=%v", table, n, err)
		}
	}
	if _, err := db.Exec(`DROP TRIGGER fail_manual_entry`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan domain.ManualSubscriptionResult, 2)
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); r, e := svc.CreateManualSubscription(ctx, c); results <- r; errs <- e }()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	var id string
	for r := range results {
		if id != "" && r.ID != id {
			t.Fatal("concurrent replay created second subscription")
		}
		id = r.ID
	}
}

func TestManualImportReplayUsesExactManagementSubjectScope(t *testing.T) {
	db, _, svc, _ := setupOriginalTestDB(t)
	ctx := context.Background()
	base := manualSyntheticCommand()
	first, err := svc.CreateManualSubscription(ctx, base)
	if err != nil {
		t.Fatal("first scoped import failed")
	}
	other := base
	other.ActorSubject = "synthetic-other-admin"
	second, err := svc.CreateManualSubscription(ctx, other)
	if err != nil || second.ID == first.ID {
		t.Fatal("distinct subjects with the same key/content must create independent subscriptions")
	}
	for _, pair := range []struct {
		command domain.ManualSubscriptionCommand
		result  domain.ManualSubscriptionResult
	}{{base, first}, {other, second}} {
		pair.command.RequestID = "synthetic-new-request"
		replay, err := svc.CreateManualSubscription(ctx, pair.command)
		if err != nil || replay != pair.result {
			t.Fatal("same subject must replay original result despite a changed request ID")
		}
		digestBytes := sha256.Sum256([]byte(string(pair.command.ActorKind) + "\x00" + pair.command.ActorSubject + "\x00" + pair.command.RequestKey))
		expectedDigest := hex.EncodeToString(digestBytes[:])
		var storedDigest string
		if err := db.QueryRow(`SELECT request_key_digest FROM subscription_manual_receipts WHERE subscription_id=?`, pair.result.ID).Scan(&storedDigest); err != nil || storedDigest != expectedDigest {
			t.Fatal("receipt key must be the once-hashed role/NUL/subject/NUL/key tuple")
		}
	}
	changed := base
	changed.Name = "Synthetic changed content"
	if _, err := svc.CreateManualSubscription(ctx, changed); err == nil {
		t.Fatal("same subject/key with different content must conflict")
	}
	for _, subject := range []string{"Synthetic-admin", " synthetic-admin "} {
		c := base
		c.ActorSubject = subject
		r, err := svc.CreateManualSubscription(ctx, c)
		if err != nil || r.ID == first.ID || r.ID == second.ID {
			t.Fatal("management subjects must not be trimmed or case-folded")
		}
	}
	// Management identity is independent from the proxy account and content digest.
	for i, subject := range []string{"synthetic-admin", "synthetic-other-admin"} {
		c := manualSyntheticCommand()
		c.ActorSubject, c.RequestKey = subject, "synthetic-independent-content-key"
		c.Name = fmt.Sprintf("Synthetic content %d", i)
		if _, err := svc.CreateManualSubscription(ctx, c); err != nil {
			t.Fatal("different content under distinct management subjects must not conflict")
		}
	}
	for _, table := range []string{"subscriptions", "subscription_manual_receipts", "audit_events"} {
		var count int
		if err := db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil || count != 6 {
			t.Fatalf("scoped creations/replays/conflict changed write count in %s: count=%d", table, count)
		}
	}
}

func TestManualImportRejectsInvalidManagementScopeBeforeDatabaseAccess(t *testing.T) {
	db, _, svc, _ := setupOriginalTestDB(t)
	ctx := context.Background()
	base := manualSyntheticCommand()
	if _, err := svc.CreateManualSubscription(ctx, base); err != nil {
		t.Fatal("valid scope fixture failed")
	}
	invalid := []domain.ManualSubscriptionCommand{}
	for _, subject := range []string{"", "   ", "synthetic\x00admin"} {
		c := base
		c.ActorSubject = subject
		invalid = append(invalid, c)
	}
	c := base
	c.ActorKind = domain.ActorKindAnonymous
	invalid = append(invalid, c)
	for i, c := range invalid {
		result, err := svc.CreateManualSubscription(ctx, c)
		de, ok := domain.AsDomainError(err)
		if !ok || de.Category != domain.CategorySecurity || result.ID != "" {
			t.Fatalf("invalid scope case %d wrote or replayed a receipt", i)
		}
	}
	for _, table := range []string{"subscriptions", "subscription_manual_receipts", "audit_events"} {
		var count int
		if err := db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil || count != 1 {
			t.Fatalf("invalid scope changed %s write count", table)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// A closed DB would fail any attempted read/write before scope validation.
	for i, c := range invalid {
		_, err := svc.CreateManualSubscription(ctx, c)
		de, ok := domain.AsDomainError(err)
		if !ok || de.Category != domain.CategorySecurity {
			t.Fatalf("invalid scope case %d accessed the database before validation", i)
		}
	}
}
