-- Scheduling activity outlives display/idempotency history without retaining
-- runs or inventing observations. One authentic terminal item per extant
-- node/kind bounds storage independently of run count and revision churn.
-- Keep ordinary row storage: recovery fingerprints every protected table in rowid order.
CREATE TABLE probe_periodic_activity (
    node_logical_id TEXT NOT NULL REFERENCES nodes(logical_id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('baseline','geo','streaming','ai','speed','ip_risk')),
    id TEXT NOT NULL,
    run_id TEXT NOT NULL,
    connection_revision INTEGER,
    state TEXT NOT NULL CHECK (state IN ('completed','skipped','failed','cancelled','expired')),
    updated_at TEXT NOT NULL,
    finished_at TEXT,
    activity_at TEXT NOT NULL,
    PRIMARY KEY(node_logical_id,kind)
);
