-- Retain only IDs, never artifacts or credentials. A publication may have
-- reused an existing origin, and an expired draft may already have lost its
-- reference. Neither an unknown evidence kind nor an unreferenced generic
-- origin establishes exclusive ownership.
CREATE TEMP TABLE retired_publication_payload_ids (payload_id TEXT PRIMARY KEY NOT NULL);
INSERT INTO retired_publication_payload_ids (payload_id)
    SELECT payload_id FROM publication_payload_refs
    UNION
    SELECT payload_id FROM subscription_payload_evidence WHERE evidence_kind = 'publication';

DROP TABLE publication_payload_refs;
DROP TABLE publications;

-- A source entry also covers any version whose source_entry_id points at it.
-- Detached historical versions have a separate provenance record. Keep pins,
-- manual imports, unknown evidence and every current or applied generation.
DELETE FROM subscription_payload_evidence
WHERE payload_id IN (SELECT payload_id FROM retired_publication_payload_ids)
  AND evidence_kind IN ('publication', 'payload_origin')
  AND quality = 'observed' AND pinned = 0
  AND payload_id NOT IN (SELECT origin_payload_id FROM node_connection_provenance)
  AND payload_id NOT IN (SELECT payload_id FROM subscription_entries)
  AND payload_id NOT IN (SELECT applied_payload_id FROM subscription_current_state WHERE applied_payload_id IS NOT NULL)
  AND NOT EXISTS (SELECT 1 FROM subscription_payloads p WHERE p.id = subscription_payload_evidence.payload_id);

DROP TABLE temp.retired_publication_payload_ids;
