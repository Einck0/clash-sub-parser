-- Empty system setting resolves to the built-in Clash Verge UA. Never copy it
-- into subscriptions: inherited requests must follow future settings changes.
ALTER TABLE settings ADD COLUMN subscription_fetch_user_agent TEXT NOT NULL DEFAULT '';
UPDATE subscriptions SET refresh_user_agent_policy = ''
 WHERE lower(trim(refresh_user_agent_policy, char(9,10,11,12,13,32))) = 'default';

-- Do not derive structured diagnostics from historical free-form error text.
ALTER TABLE subscription_fetches ADD COLUMN reason_code TEXT NOT NULL DEFAULT '';
ALTER TABLE subscription_fetches ADD COLUMN http_status INTEGER CHECK (http_status BETWEEN 100 AND 599);
-- NULL preserves unrecorded historical facts; new attempts write explicit zeros.
ALTER TABLE subscription_fetches ADD COLUMN nodes_filtered INTEGER CHECK (nodes_filtered >= 0);
ALTER TABLE subscription_fetches ADD COLUMN nodes_notices INTEGER CHECK (nodes_notices >= 0);
ALTER TABLE subscription_fetches ADD COLUMN nodes_conflicts INTEGER CHECK (nodes_conflicts >= 0);
