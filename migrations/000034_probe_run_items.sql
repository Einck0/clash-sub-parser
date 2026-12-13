ALTER TABLE subscription_fetches ADD COLUMN nodes_rejected INTEGER CHECK(nodes_rejected IS NULL OR nodes_rejected>=0);
ALTER TABLE subscription_fetches ADD COLUMN source_revision TEXT;

-- Observations are immutable evidence, not children of retained run history.
-- Preserve the IP-risk links while rebuilding the old CASCADE-run foreign key.
CREATE TEMP TABLE probe_risk_links_v34 AS SELECT id,probe_observation_id FROM ip_risk_observations WHERE probe_observation_id IS NOT NULL;
CREATE TABLE probe_observations_v34 (
 id TEXT PRIMARY KEY, probe_run_id TEXT NOT NULL, node_logical_id TEXT NOT NULL,
 kind TEXT NOT NULL, verdict TEXT NOT NULL, evidence_digest TEXT NOT NULL DEFAULT '',
 observed_at TEXT NOT NULL, latency_ms INTEGER NOT NULL DEFAULT 0,
 redacted_summary TEXT NOT NULL DEFAULT '', credential_version INTEGER,
 connection_revision INTEGER, evidence_data TEXT NOT NULL DEFAULT '',
 FOREIGN KEY(node_logical_id) REFERENCES nodes(logical_id) ON DELETE CASCADE
);
INSERT INTO probe_observations_v34 SELECT id,probe_run_id,node_logical_id,kind,verdict,evidence_digest,observed_at,latency_ms,redacted_summary,credential_version,connection_revision,evidence_data FROM probe_observations;
-- MigrationRunner executes this file in one write transaction: suspend only the
-- UPDATE guard during the implicit FK SET NULL and exact link restoration. DDL
-- rollback restores the guard on failure; other connections never see it absent.
-- The DELETE guard stays active throughout, and neither provider facts nor links
-- may be changed after this transaction commits.
DROP TRIGGER ip_risk_observations_no_update;
DROP TABLE probe_observations;
ALTER TABLE probe_observations_v34 RENAME TO probe_observations;
UPDATE ip_risk_observations SET probe_observation_id=(SELECT probe_observation_id FROM probe_risk_links_v34 l WHERE l.id=ip_risk_observations.id) WHERE id IN (SELECT id FROM probe_risk_links_v34);
DROP TABLE probe_risk_links_v34;
CREATE TRIGGER ip_risk_observations_no_update
BEFORE UPDATE ON ip_risk_observations
BEGIN
    SELECT RAISE(ABORT, 'ip risk observations are append-only');
END;
CREATE INDEX idx_probe_obs_run ON probe_observations(probe_run_id);
CREATE INDEX idx_probe_obs_node ON probe_observations(node_logical_id,observed_at DESC);
CREATE INDEX idx_probe_obs_kind_verdict ON probe_observations(kind,verdict);
CREATE INDEX idx_probe_obs_latest_lookup ON probe_observations(node_logical_id,kind,observed_at DESC,id DESC);
CREATE INDEX idx_probe_obs_node_kind_observed_id ON probe_observations(node_logical_id,kind,observed_at DESC,id DESC);

-- Explicit plan marker: old runs remain unplanned; never guess historical targets.
CREATE TABLE probe_run_plans (
    run_id TEXT PRIMARY KEY REFERENCES probe_runs(id) ON DELETE CASCADE,
    source TEXT NOT NULL CHECK (source IN ('manual','periodic','maintenance','unknown')),
    kinds TEXT NOT NULL,
    target_node_count INTEGER NOT NULL CHECK (target_node_count >= 0)
);
CREATE TABLE probe_run_items (
    id TEXT PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES probe_runs(id) ON DELETE CASCADE,
    node_logical_id TEXT NOT NULL,
    kind TEXT NOT NULL,
    connection_revision INTEGER,
    state TEXT NOT NULL CHECK (state IN ('pending','queued','running','completed','skipped','failed','cancelled','expired')),
    reason TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    queued_at TEXT,
    started_at TEXT,
    finished_at TEXT,
    observation_id TEXT REFERENCES probe_observations(id) ON DELETE SET NULL,
    verdict TEXT,
    UNIQUE(run_id,node_logical_id,kind)
);
CREATE INDEX idx_probe_run_items_phase ON probe_run_items(run_id,state);
CREATE INDEX idx_probe_run_items_observation ON probe_run_items(observation_id);

-- SQL-level terminal monotonicity also protects cancellation/recovery interleavings.
CREATE TRIGGER probe_item_forward_guard BEFORE UPDATE OF state ON probe_run_items
WHEN (OLD.state='queued' AND NEW.state='pending')
 OR (OLD.state='running' AND NEW.state IN ('pending','queued'))
 OR (NEW.state='completed' AND (OLD.state<>'running' OR NEW.observation_id IS NULL OR NEW.verdict IS NULL))
BEGIN SELECT RAISE(ABORT, 'probe item transition is invalid'); END;

CREATE TRIGGER probe_item_terminal_guard BEFORE UPDATE OF state ON probe_run_items
WHEN OLD.state IN ('completed','skipped','failed','cancelled','expired') AND NEW.state <> OLD.state
BEGIN SELECT RAISE(ABORT, 'probe item is terminal'); END;

CREATE TRIGGER probe_run_finish_items AFTER UPDATE OF state ON probe_runs
WHEN NEW.state IN ('succeeded','failed','cancelled','expired')
BEGIN
 UPDATE probe_run_items SET
 state = CASE NEW.state WHEN 'succeeded' THEN 'skipped' ELSE NEW.state END,
 reason = CASE NEW.state WHEN 'succeeded' THEN 'not_scheduled' WHEN 'failed' THEN 'run_failed' WHEN 'cancelled' THEN 'cancelled' ELSE 'deadline_exceeded' END,
 finished_at = NEW.updated_at, updated_at = NEW.updated_at
 WHERE run_id = NEW.id AND state IN ('pending','queued','running');
END;

-- Evidence and completion commit together. Non-executed items produce no observation.
CREATE TRIGGER probe_observation_finish_item AFTER INSERT ON probe_observations
BEGIN
 UPDATE probe_run_items SET state='completed', reason='', observation_id=NEW.id,
 verdict=NEW.verdict, finished_at=NEW.observed_at, updated_at=NEW.observed_at
 WHERE run_id=NEW.probe_run_id AND node_logical_id=NEW.node_logical_id AND kind=NEW.kind
 AND connection_revision IS NEW.connection_revision AND state='running';
END;
