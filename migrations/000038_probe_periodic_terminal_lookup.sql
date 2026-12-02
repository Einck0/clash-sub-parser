-- Scheduling activity is execution history, not an observation. Seek only the
-- requested node/kind/current-revision histories, including NULL revisions.
CREATE INDEX idx_probe_items_periodic_terminal
ON probe_run_items(node_logical_id,kind,connection_revision)
WHERE state IN ('completed','skipped','failed','cancelled','expired');
