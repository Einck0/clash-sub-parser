-- Public Scamalytics pages need no commercial credential. All other credential
-- references and provider settings retain the schema-2 validation contract.
-- MigrationRunner owns the transaction. The four provider FKs use NO ACTION:
-- defer their checks until the same parent name and exact rows are restored.
-- Do not disable foreign_keys, rename the old parent, or touch child guards.
PRAGMA defer_foreign_keys = ON;

-- Preserve the ordinary table's rowids as well as all declared fields; gaps
-- left by deleted settings need not be renumbered by the rebuild.
CREATE TEMP TABLE ip_risk_provider_settings_snapshot_v41 AS
SELECT rowid AS original_rowid, provider, schema_version, enabled, secret_reference, max_concurrency,
       requests_per_minute, daily_request_budget, per_request_timeout_ms,
       max_response_bytes, created_at, updated_at
FROM ip_risk_provider_settings;

DROP TABLE ip_risk_provider_settings;

CREATE TABLE ip_risk_provider_settings (
    provider TEXT NOT NULL CHECK (
        length(provider) > 0 AND length(provider) <= 64 AND
        provider NOT LIKE '%?%' AND
        provider NOT LIKE '%=%' AND
        provider NOT LIKE '%:%' AND
        provider NOT LIKE '%/%' AND
        provider NOT LIKE '%.%.%.%' AND
        lower(provider) NOT LIKE '%api_key%' AND
        lower(provider) NOT LIKE '%apikey%'
    ),
    schema_version TEXT NOT NULL CHECK (
        length(schema_version) > 0 AND length(schema_version) <= 64 AND
        schema_version NOT LIKE '%?%' AND
        schema_version NOT LIKE '%=%' AND
        schema_version NOT LIKE '%:%' AND
        schema_version NOT LIKE '%/%' AND
        schema_version NOT LIKE '%.%.%.%' AND
        lower(schema_version) NOT LIKE '%api_key%' AND
        lower(schema_version) NOT LIKE '%apikey%'
    ),
    enabled INTEGER NOT NULL DEFAULT 0 CHECK (enabled IN (0, 1)),
    secret_reference TEXT NOT NULL CHECK (
        secret_reference LIKE 'secret://%' OR secret_reference LIKE 'vault://%' OR
        (provider = 'scamalytics' AND schema_version = 'public-v1' AND secret_reference = '')
    ),
    max_concurrency INTEGER NOT NULL CHECK (max_concurrency > 0),
    requests_per_minute INTEGER NOT NULL CHECK (requests_per_minute > 0),
    daily_request_budget INTEGER NOT NULL CHECK (daily_request_budget > 0),
    per_request_timeout_ms INTEGER NOT NULL CHECK (per_request_timeout_ms > 0),
    max_response_bytes INTEGER NOT NULL CHECK (max_response_bytes > 0),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (provider, schema_version)
);

INSERT INTO ip_risk_provider_settings (
    rowid, provider, schema_version, enabled, secret_reference, max_concurrency,
    requests_per_minute, daily_request_budget, per_request_timeout_ms,
    max_response_bytes, created_at, updated_at
)
SELECT original_rowid, provider, schema_version, enabled, secret_reference, max_concurrency,
       requests_per_minute, daily_request_budget, per_request_timeout_ms,
       max_response_bytes, created_at, updated_at
FROM temp.ip_risk_provider_settings_snapshot_v41;

DROP TABLE temp.ip_risk_provider_settings_snapshot_v41;

CREATE INDEX idx_ip_risk_provider_settings_enabled
    ON ip_risk_provider_settings(enabled, provider, schema_version);
-- Leave deferred checks enabled until COMMIT validates the final relationships.
-- SQLite resets defer_foreign_keys automatically at COMMIT or ROLLBACK.
