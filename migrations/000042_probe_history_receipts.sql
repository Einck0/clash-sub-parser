-- Short-lived submission identity is independent of retained execution history.
-- No plans, items, target lists or observations are copied here.
-- A receipt is written only for retired terminal runs admitted or completed
-- within the last 24 hours (completion protects a late producer's unwind).
-- Replay expiry still uses the original admission time.
CREATE TABLE probe_run_receipts (
 id TEXT PRIMARY KEY,
 actor_scope TEXT NOT NULL,
 idempotency_key TEXT NOT NULL,
 request_fingerprint TEXT NOT NULL,
 config_revision TEXT NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('succeeded','failed','cancelled','expired')),
 deadline_at TEXT NOT NULL,
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 failure_reason TEXT NOT NULL,
 UNIQUE(actor_scope,idempotency_key)
);
CREATE INDEX idx_probe_run_receipts_created ON probe_run_receipts(created_at);
