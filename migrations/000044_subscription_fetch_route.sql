-- A fixed endpoint is not equivalent to dynamic inheritance. Abort this version
-- in its migration transaction without exposing or rewriting any legacy value.
CREATE TEMP TABLE subscription_route_guard (
    legacy_count INTEGER NOT NULL CONSTRAINT manual_subscription_proxy_migration_required CHECK (legacy_count = 0)
);
INSERT INTO subscription_route_guard SELECT COUNT(*) FROM subscriptions WHERE refresh_fetch_proxy_ref IS NOT '';
DROP TABLE temp.subscription_route_guard;

ALTER TABLE subscriptions ADD COLUMN refresh_fetch_route TEXT NOT NULL DEFAULT 'inherit'
    CHECK (refresh_fetch_route IN ('inherit', 'direct', 'proxy'));
ALTER TABLE subscriptions DROP COLUMN refresh_fetch_proxy_ref;
