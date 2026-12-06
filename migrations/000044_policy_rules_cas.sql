-- 000044_policy_rules_cas.sql

-- Mutable collection tokens are separate from immutable configuration revisions.
CREATE TABLE IF NOT EXISTS policy_rule_set_versions (
    revision_id TEXT PRIMARY KEY REFERENCES configuration_revisions(id) ON DELETE CASCADE,
    version INTEGER NOT NULL DEFAULT 1 CHECK (version > 0)
);

INSERT OR IGNORE INTO policy_rule_set_versions (revision_id, version)
SELECT id, 1 FROM configuration_revisions;

CREATE TABLE IF NOT EXISTS rule_category_set_version (
    singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
    version INTEGER NOT NULL DEFAULT 1 CHECK (version > 0)
);

INSERT OR IGNORE INTO rule_category_set_version (singleton, version) VALUES (1, 1);
