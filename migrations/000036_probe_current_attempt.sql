-- Only connectivity/baseline current results follow connection + attempt start.
-- Other capabilities keep their completion-based selection and risk semantics.
ALTER TABLE probe_observations ADD COLUMN attempted_at TEXT NOT NULL DEFAULT '';
UPDATE probe_observations SET attempted_at = CASE
    WHEN kind = 'baseline' AND json_valid(evidence_data) THEN
        COALESCE(NULLIF(NULLIF(json_extract(evidence_data, '$.attempt.started_at'),
            '0001-01-01T00:00:00Z'), ''), observed_at)
    ELSE observed_at END;

-- Go's UTC RFC3339 has either no fraction or 1..9 fraction digits. Pad, do not
-- use strftime(%f): it rounds/truncates the authoritative attempt to milliseconds.
-- A whole-second trailing Z otherwise sorts AFTER a later fractional timestamp.
UPDATE probe_observations SET attempted_at =
    substr(attempted_at, 1, 19) || '.' ||
    substr((CASE WHEN substr(attempted_at, 20, 1) = '.'
        THEN substr(attempted_at, 21, length(attempted_at) - 21) ELSE '' END) ||
        '000000000', 1, 9) || 'Z'
WHERE attempted_at GLOB '????-??-??T??:??:??*Z';
UPDATE probe_observations SET observed_at =
    substr(observed_at, 1, 19) || '.' ||
    substr((CASE WHEN substr(observed_at, 20, 1) = '.'
        THEN substr(observed_at, 21, length(observed_at) - 21) ELSE '' END) ||
        '000000000', 1, 9) || 'Z'
WHERE kind = 'baseline' AND observed_at GLOB '????-??-??T??:??:??*Z';
UPDATE probe_runs SET created_at =
    substr(created_at, 1, 19) || '.' ||
    substr((CASE WHEN substr(created_at, 20, 1) = '.'
        THEN substr(created_at, 21, length(created_at) - 21) ELSE '' END) ||
        '000000000', 1, 9) || 'Z'
WHERE created_at GLOB '????-??-??T??:??:??*Z';

CREATE INDEX idx_probe_obs_current_attempt ON probe_observations(
    node_logical_id, kind, connection_revision DESC,
    attempted_at DESC, observed_at DESC, id DESC
);
