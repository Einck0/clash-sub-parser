-- A refresh receipt outlives the replaceable fetch slots, not the subscription.
CREATE TABLE subscription_refresh_receipts (
    request_key TEXT PRIMARY KEY,
    subscription_id TEXT NOT NULL REFERENCES subscriptions(id) ON DELETE CASCADE,
    admission_id TEXT NOT NULL,
    -- UTC Unix nanoseconds; never truncate the promised replay window.
    created_at INTEGER NOT NULL,
    result_json TEXT
);
CREATE INDEX idx_refresh_receipt_age ON subscription_refresh_receipts(created_at);
CREATE INDEX idx_refresh_receipt_subscription ON subscription_refresh_receipts(subscription_id);
