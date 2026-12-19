-- Manual imports use the same adopted-generation ledger, never a synthetic URL.
ALTER TABLE subscriptions ADD COLUMN source_kind TEXT NOT NULL DEFAULT 'remote'
    CHECK (source_kind IN ('remote','manual'));
CREATE TRIGGER subscriptions_source_kind_immutable
BEFORE UPDATE OF source_kind ON subscriptions WHEN NEW.source_kind != OLD.source_kind
BEGIN SELECT RAISE(ABORT, 'subscription source kind is immutable'); END;
CREATE TABLE subscription_manual_receipts (
    request_key_digest TEXT PRIMARY KEY,
    content_digest TEXT NOT NULL,
    subscription_id TEXT NOT NULL REFERENCES subscriptions(id) ON DELETE CASCADE,
    imported_count INTEGER NOT NULL CHECK (imported_count > 0)
);
