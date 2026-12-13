-- Application request limits only; supplier account allowance is not inferred.
CREATE TABLE ip_risk_request_counters (
    provider TEXT NOT NULL,
    schema_version TEXT NOT NULL,
    minute_window INTEGER NOT NULL,
    minute_used INTEGER NOT NULL CHECK (minute_used >= 0),
    day_window INTEGER NOT NULL,
    day_used INTEGER NOT NULL CHECK (day_used >= 0),
    PRIMARY KEY (provider, schema_version),
    FOREIGN KEY (provider, schema_version) REFERENCES ip_risk_provider_settings(provider, schema_version)
);
CREATE TABLE ip_risk_request_leases (
    id TEXT PRIMARY KEY,
    provider TEXT NOT NULL,
    schema_version TEXT NOT NULL,
    expires_at_ms INTEGER NOT NULL,
    FOREIGN KEY (provider, schema_version) REFERENCES ip_risk_provider_settings(provider, schema_version)
);
CREATE INDEX idx_ip_risk_request_leases_provider ON ip_risk_request_leases(provider, schema_version, expires_at_ms);
