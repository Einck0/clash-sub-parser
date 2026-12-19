package inventory

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/parser"
	"clash-sub-parser/internal/repository/sqlite"
)

func (s *Service) CreateManualSubscription(ctx context.Context, c domain.ManualSubscriptionCommand) (domain.ManualSubscriptionResult, error) {
	if err := c.Validate(); err != nil {
		return domain.ManualSubscriptionResult{}, err
	}
	content, err := json.Marshal(struct {
		Name    string                  `json:"name"`
		Enabled bool                    `json:"enabled"`
		Nodes   []domain.ManualHTTPNode `json:"nodes"`
	}{c.Name, c.Enabled, c.Nodes})
	if err != nil {
		return domain.ManualSubscriptionResult{}, domain.NewValidationError("invalid_manual_subscription", "Invalid manual subscription")
	}
	digestBytes := sha256.Sum256(content)
	contentDigest := hex.EncodeToString(digestBytes[:])
	// Scope an intent to the verified management identity, not its session or credentials.
	keyBytes := sha256.Sum256([]byte(string(c.ActorKind) + "\x00" + c.ActorSubject + "\x00" + c.RequestKey))
	keyDigest := hex.EncodeToString(keyBytes[:])
	if s.db == nil {
		return domain.ManualSubscriptionResult{}, domain.NewInternalError("manual_import_unavailable", "Manual import service is unavailable")
	}
	var result domain.ManualSubscriptionResult
	err = sqlite.WithTx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		// Acquire the writer before observing the replay key, including across service instances.
		if _, err := tx.ExecContext(ctx, `UPDATE subscription_manual_receipts SET imported_count=imported_count WHERE request_key_digest=?`, keyDigest); err != nil {
			return err
		}
		var oldDigest, oldID string
		var oldCount int
		lookupErr := tx.QueryRowContext(ctx, `SELECT content_digest,subscription_id,imported_count FROM subscription_manual_receipts WHERE request_key_digest=?`, keyDigest).Scan(&oldDigest, &oldID, &oldCount)
		if lookupErr == nil {
			if oldDigest != contentDigest {
				return domain.NewConflictError("idempotency_conflict", "Idempotency-Key was already used with different content")
			}
			result = domain.ManualSubscriptionResult{ID: oldID, SourceKind: domain.SubscriptionSourceManual, ImportedCount: oldCount}
			return nil
		}
		if !errors.Is(lookupErr, sql.ErrNoRows) {
			return lookupErr
		}
		id, err := domain.NewUUIDv7()
		if err != nil {
			return err
		}
		rev, err := domain.NewUUIDv7()
		if err != nil {
			return err
		}
		now := domain.NowUTC()
		nowText := now.Format(time.RFC3339Nano)
		config := domain.SubscriptionConfig{ProbePolicy: &domain.SubscriptionProbePolicy{Mode: domain.ProbePolicyModeDisabled}}
		configJSON, _ := json.Marshal(config)
		_, err = tx.ExecContext(ctx, `INSERT INTO subscriptions(id,name,source_url_secret_ref,source_kind,enabled,prefix,refresh_interval_seconds,refresh_user_agent_policy,refresh_fetch_route,refresh_timeout_seconds,refresh_max_response_bytes,config_json,revision,is_primary,userinfo,created_at,updated_at) VALUES(?,?,?,'manual',?, '',86400,'','inherit',30,10485760,?,?,0,'',?,?)`, id, c.Name, "", boolInt(c.Enabled), string(configJSON), rev, nowText, nowText)
		if err != nil {
			return fmt.Errorf("create manual subscription: %w", err)
		}
		fetchID, err := domain.NewUUIDv7()
		if err != nil {
			return err
		}
		payloadID := "payload_" + domain.MustNewUUIDv7()
		// The empty payload represents the internal import generation; credentials remain only in parsed node entries.
		sum := sha256.Sum256([]byte("manual-import\x00" + contentDigest))
		generationDigest := hex.EncodeToString(sum[:])
		if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_fetches(id,subscription_id,started_at,finished_at,outcome,content_digest,redacted_error,nodes_parsed,nodes_valid,reason_code,http_status,nodes_rejected,nodes_filtered,nodes_notices,nodes_conflicts,source_revision) VALUES(?,?,?,?,'success',?,'',?,?, '',NULL,0,0,0,0,?)`, fetchID, id, nowText, nowText, generationDigest, len(c.Nodes), len(c.Nodes), rev); err != nil {
			return fmt.Errorf("create manual import receipt: %w", err)
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_payloads(id,subscription_id,fetch_id,content_digest,body_blob,http_status,headers_json,pinned,created_at) VALUES(?,?,?,? ,x'',0,'{}',0,?)`, payloadID, id, fetchID, generationDigest, nowText); err != nil {
			return fmt.Errorf("create empty import payload: %w", err)
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_payload_evidence(payload_id,subscription_id,source_identity,fetch_id,content_digest,original_created_at,captured_at,http_status,evidence_kind,quality,pinned) VALUES(?,?,?,?,?,?,?,0,'manual_import','observed',0)`, payloadID, id, "sub:"+id, fetchID, generationDigest, nowText, nowText); err != nil {
			return err
		}
		type prepared struct {
			node      parser.NormalizedNode
			creds     domain.InboundProtocolCredential
			entryID   string
			logicalID string
		}
		preparedNodes := make([]prepared, 0, len(c.Nodes))
		seen := map[string]bool{}
		for i, input := range c.Nodes {
			raw := map[string]any{"name": input.Name, "type": "http", "server": input.Server, "port": input.Port}
			if input.Username != "" {
				raw["username"] = input.Username
				raw["password"] = input.Password
			}
			normalized, creds, err := parser.ExtractProxyMap(raw)
			if err != nil {
				return domain.ManualInputError(i+1, "server", "HTTP node could not be normalized")
			}
			identity := domain.ComputeConnectionLogicalID(normalized.Node.Protocol, normalized.Node.Server, normalized.Node.Port, normalized.Transport, creds)
			if seen[identity] {
				return domain.ManualInputError(i+1, "server", "Duplicate HTTP connection in this batch")
			}
			seen[identity] = true
			preparedNodes = append(preparedNodes, prepared{node: normalized, creds: creds, entryID: domain.MustNewUUIDv7(), logicalID: identity})
		}
		for i, p := range preparedNodes {
			logical := p.logicalID
			var active int
			var revision int64
			current, e := sqlite.GetNodeByLogicalIDTx(ctx, tx, logical)
			if e != nil {
				de, ok := domain.AsDomainError(e)
				if !ok || de.Category != domain.CategoryNotFound {
					return e
				}
				revision = 1
				active = 1
			} else {
				revision = current.ConnectionRevision
				active = boolInt(current.Active)
				if domain.ComputeConnectionLogicalID(current.Protocol, current.Server, current.Port, current.Credentials.Transport, current.Credentials) != logical || current.Protocol != domain.ProtocolHTTP {
					logical = computeScopedLogicalID(id, p.logicalID)
					current, e = sqlite.GetNodeByLogicalIDTx(ctx, tx, logical)
					if e != nil {
						de, ok := domain.AsDomainError(e)
						if !ok || de.Category != domain.CategoryNotFound {
							return e
						}
						revision = 1
						active = 1
					} else {
						revision = current.ConnectionRevision
						active = boolInt(current.Active)
					}
				} else {
					revision = current.ConnectionRevision
					active = boolInt(current.Active)
				}
			}
			configBytes, _ := json.Marshal(p.creds)
			effective, _ := json.Marshal(map[string]any{"server": p.node.Node.Server, "port": p.node.Node.Port, "credentials": p.creds})
			fingerprint := domain.ComputeConnectionFingerprint(p.node.Node.Server, p.node.Node.Port, p.creds)
			if _, err = tx.ExecContext(ctx, `INSERT INTO nodes(logical_id,protocol,display_name,server,port,config_json,active,connection_revision,created_at,updated_at) VALUES(?,'http',?,?,?,?,?,?,?,?) ON CONFLICT(logical_id) DO NOTHING`, logical, p.node.Node.DisplayName, p.node.Node.Server, p.node.Node.Port, string(configBytes), active, revision, nowText, nowText); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO node_connection_versions(node_logical_id,connection_revision,effective_config_json,config_fingerprint,created_at) VALUES(?,?,?,?,?) ON CONFLICT(node_logical_id,connection_revision) DO NOTHING`, logical, revision, string(effective), fingerprint, nowText); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO node_connection_heads(logical_id,connection_revision,updated_at) VALUES(?,?,?) ON CONFLICT(logical_id) DO NOTHING`, logical, revision, nowText); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO node_sources(node_logical_id,subscription_id,last_seen_fetch_id) VALUES(?,?,?) ON CONFLICT(node_logical_id,subscription_id) DO UPDATE SET last_seen_fetch_id=excluded.last_seen_fetch_id`, logical, id, fetchID); err != nil {
				return err
			}
			rawConfig, _ := json.Marshal(map[string]any{"type": "http", "server": p.node.Node.Server, "port": p.node.Node.Port, "username": p.creds.Username, "password": p.creds.Password})
			sourceKey := fmt.Sprintf("http|%s|%d|%s", p.node.Node.Server, p.node.Node.Port, p.node.Node.DisplayName)
			if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_entries(id,payload_id,subscription_id,ordinal,source_key,raw_name,protocol,server,port,entry_kind,classification_reason,classification_version,source_provenance_json,parsed_config_json,warnings_json,node_logical_id,created_at) VALUES(?,?,?,?,?,?, 'http',?,?, 'proxy','manual_http','manual-v1','{}',?,'[]',?,?)`, p.entryID, payloadID, id, i+1, sourceKey, p.node.Node.DisplayName, p.node.Node.Server, p.node.Node.Port, string(rawConfig), logical, nowText); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `UPDATE node_connection_versions SET source_entry_id=? WHERE node_logical_id=? AND connection_revision=? AND source_entry_id IS NULL`, p.entryID, logical, revision); err != nil {
				return err
			}
			if err = sqlite.PruneConnectionVersionsTx(ctx, tx, logical); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO node_connection_provenance(node_logical_id,connection_revision,origin_payload_id,created_at) VALUES(?,?,?,?) ON CONFLICT DO NOTHING`, logical, revision, payloadID, nowText); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO node_source_observations(node_logical_id,source_identity,subscription_id,raw_name,protocol,source_key,observed_at) VALUES(?,? ,?,?, 'http',?,?) ON CONFLICT DO NOTHING`, logical, "sub:"+id, id, p.node.Node.DisplayName, sourceKey, nowText); err != nil {
				return err
			}
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_current_state(subscription_id,source_revision,applied_payload_id,applied_fetch_id,last_attempt_fetch_id,last_attempt_status,applied_at) VALUES(?,?,?,?,?,'success',?)`, id, rev, payloadID, fetchID, fetchID, nowText); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO audit_events(id,actor_kind,request_id,action,result,redacted_summary,created_at) VALUES(?,?,?,'subscription.manual.create','success','',?)`, domain.MustNewUUIDv7(), string(c.ActorKind), c.RequestID, nowText); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO subscription_manual_receipts(request_key_digest,content_digest,subscription_id,imported_count) VALUES(?,?,?,?)`, keyDigest, contentDigest, id, len(c.Nodes)); err != nil {
			return err
		}
		result = domain.ManualSubscriptionResult{ID: id, SourceKind: domain.SubscriptionSourceManual, ImportedCount: len(c.Nodes)}
		return nil
	})
	if err != nil {
		return domain.ManualSubscriptionResult{}, err
	}
	return result, nil
}

// requireRemoteSubscriptionSource keeps raw-source reads lightweight and rejects
// manual sources before accessing original payloads, including direct callers.
func (s *Service) requireRemoteSubscriptionSource(ctx context.Context, id string) error {
	var kind domain.SubscriptionSourceKind
	if s.db != nil {
		err := s.db.QueryRowContext(ctx, `SELECT source_kind FROM subscriptions WHERE id=?`, id).Scan(&kind)
		if errors.Is(err, sql.ErrNoRows) {
			return domain.NewNotFoundError("subscription_not_found", "subscription not found")
		}
		if err != nil {
			return err
		}
	} else if s.subscriptions != nil {
		sub, err := s.subscriptions.GetByID(ctx, id)
		if err != nil {
			return err
		}
		kind = sub.SourceKind
	} else {
		return domain.NewInternalError("inventory_unavailable", "inventory service repository not available")
	}
	if kind == domain.SubscriptionSourceManual {
		return domain.NewValidationError("manual_source_remote_operation", "Manual subscriptions have no original remote configuration")
	}
	return nil
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
