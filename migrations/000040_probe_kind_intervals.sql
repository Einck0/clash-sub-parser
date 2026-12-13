-- Each detection kind has an independent interval. Generation zero is the
-- untouched seeded schedule; configured schedules retain the user's old choice.
-- Rebuild only the singleton settings table. No inventory or evidence changes.
CREATE TABLE probe_schedules_by_kind (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    enabled INTEGER NOT NULL DEFAULT 0,
    kind_intervals_seconds TEXT NOT NULL DEFAULT '{"baseline":86400,"geo":86400,"streaming":86400,"ai":86400,"speed":86400,"ip_risk":86400}',
    kinds TEXT NOT NULL DEFAULT '["baseline"]',
    next_due_at TEXT,
    generation INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL
);

INSERT INTO probe_schedules_by_kind (id, enabled, kind_intervals_seconds, kinds, next_due_at, generation, updated_at)
SELECT id, enabled,
       json_object('baseline', seconds, 'geo', seconds, 'streaming', seconds,
                   'ai', seconds, 'speed', seconds, 'ip_risk', seconds),
       kinds, next_due_at, generation, updated_at
FROM (
    SELECT *, CASE WHEN generation = 0 AND interval_seconds = 3600
                   THEN 86400 ELSE interval_seconds END AS seconds
    FROM probe_schedules
);

DROP TABLE probe_schedules;
ALTER TABLE probe_schedules_by_kind RENAME TO probe_schedules;
