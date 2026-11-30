-- Preserve the meaning of an idempotent request so a reused key cannot
-- silently return a run created for a different target or probe kind.
ALTER TABLE probe_runs ADD COLUMN request_fingerprint TEXT NOT NULL DEFAULT '';
-- Safe execution diagnostics survive restart independently of health verdicts.
ALTER TABLE probe_runs ADD COLUMN failure_reason TEXT NOT NULL DEFAULT '';
-- A later normalized result write can fail after an observation was committed.
-- Keep this diagnosis on its exact item without reopening its terminal state.
ALTER TABLE probe_run_items ADD COLUMN result_error TEXT NOT NULL DEFAULT '';
