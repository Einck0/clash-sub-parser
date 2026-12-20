package publication

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"clash-sub-parser/internal/application/iprisk"
	"clash-sub-parser/internal/compiler"
	"clash-sub-parser/internal/domain"
	"clash-sub-parser/internal/resolver"
	"gopkg.in/yaml.v3"
)

// Service coordinates publication creation, export token generation, active revocation,
// and deterministic client export delivery.
type Service struct {
	pubRepo      domain.PublicationRepository
	auditRepo    domain.AuditRepository
	policyRepo   domain.PolicyRepository
	revisionRepo domain.RevisionRepository
	nodeRepo     domain.NodeRepository
	resolver     resolver.Resolver

	ipriskSvc   *iprisk.Service
	riskPolicy  domain.RiskPolicyRevisionRepository
	riskBinding domain.RiskPolicyGroupBindingRepository
	riskObs     domain.IPRiskObservationRepository

	nodeFilterRepo domain.NodeFilterRepository
	sourceRepo     domain.NodeSourceRepository
	obsRepo        domain.ProbeObservationRepository
	payloadRefRepo domain.PublicationPayloadRefRepository

	subLinkRepo    domain.SubscriptionLinkRepository
	factsLoader    domain.ConsistentFactsLoader
	dnsRepo        domain.DNSSettingsRepository
	chainRepo      domain.ProxyChainRepository
	chainSubRepo   domain.SubscriptionRepository
	concurrencySem chan struct{}
}

// Option configures optional Service dependencies.
type Option func(*Service)

// WithPayloadRefRepository sets the publication payload ref repository.
func WithPayloadRefRepository(repo domain.PublicationPayloadRefRepository) Option {
	return func(s *Service) {
		s.payloadRefRepo = repo
	}
}

// WithPolicyRepository sets the policy repository for resolving snapshots.
func WithPolicyRepository(repo domain.PolicyRepository) Option {
	return func(s *Service) {
		s.policyRepo = repo
	}
}

// WithRevisionRepository sets the revision repository for resolving snapshots.
func WithRevisionRepository(repo domain.RevisionRepository) Option {
	return func(s *Service) {
		s.revisionRepo = repo
	}
}

// WithNodeRepository sets the node repository for resolving snapshots.
func WithNodeRepository(repo domain.NodeRepository) Option {
	return func(s *Service) {
		s.nodeRepo = repo
	}
}

// WithResolver sets the deterministic policy resolver implementation.
func WithResolver(res resolver.Resolver) Option {
	return func(s *Service) {
		s.resolver = res
	}
}

// WithIPRiskService sets the IP risk decision service for preflight evaluation and recomputation.
func WithIPRiskService(svc *iprisk.Service) Option {
	return func(s *Service) {
		s.ipriskSvc = svc
	}
}

// WithRiskPolicyRepository sets the risk policy revision repository.
func WithRiskPolicyRepository(repo domain.RiskPolicyRevisionRepository) Option {
	return func(s *Service) {
		s.riskPolicy = repo
	}
}

// WithRiskBindingRepository sets the risk policy group binding repository.
func WithRiskBindingRepository(repo domain.RiskPolicyGroupBindingRepository) Option {
	return func(s *Service) {
		s.riskBinding = repo
	}
}

// WithRiskObservationRepository sets the risk observation repository.
func WithRiskObservationRepository(repo domain.IPRiskObservationRepository) Option {
	return func(s *Service) {
		s.riskObs = repo
	}
}

// WithNodeFilterRepository sets the node filter repository for snapshot resolution.
func WithNodeFilterRepository(repo domain.NodeFilterRepository) Option {
	return func(s *Service) {
		s.nodeFilterRepo = repo
	}
}

// WithNodeSourceRepository sets the node source repository for snapshot resolution.
func WithNodeSourceRepository(repo domain.NodeSourceRepository) Option {
	return func(s *Service) {
		s.sourceRepo = repo
	}
}

// WithProbeObservationRepository sets the probe observation repository for snapshot resolution.
func WithProbeObservationRepository(repo domain.ProbeObservationRepository) Option {
	return func(s *Service) {
		s.obsRepo = repo
	}
}

// WithSubscriptionLinkRepository sets the subscription link repository for live subscriptions.
func WithSubscriptionLinkRepository(repo domain.SubscriptionLinkRepository) Option {
	return func(s *Service) {
		s.subLinkRepo = repo
	}
}

// WithConsistentFactsLoader sets the transactional consistent facts loader.
func WithConsistentFactsLoader(loader domain.ConsistentFactsLoader) Option {
	return func(s *Service) {
		s.factsLoader = loader
	}
}

// WithDNSSettingsRepository sets the DNS settings repository.
func WithDNSSettingsRepository(repo domain.DNSSettingsRepository) Option {
	return func(s *Service) {
		s.dnsRepo = repo
	}
}

// WithProxyChainRepository sets the proxy chain repository for snapshot resolution.
func WithProxyChainRepository(repo domain.ProxyChainRepository) Option {
	return func(s *Service) {
		s.chainRepo = repo
	}
}

// WithChainSubscriptionRepository sets the subscription repository used to validate chain targets.
func WithChainSubscriptionRepository(repo domain.SubscriptionRepository) Option {
	return func(s *Service) {
		s.chainSubRepo = repo
	}
}

// WithConcurrencyLimit sets the bounded concurrency for live artifact compilation.
func WithConcurrencyLimit(limit int) Option {
	return func(s *Service) {
		if limit > 0 {
			s.concurrencySem = make(chan struct{}, limit)
		}
	}
}

// SetNodeFilterRepository allows dynamic configuration of the node filter repository.
func (s *Service) SetNodeFilterRepository(repo domain.NodeFilterRepository) {
	s.nodeFilterRepo = repo
}

// SetNodeSourceRepository allows dynamic configuration of the node source repository.
func (s *Service) SetNodeSourceRepository(repo domain.NodeSourceRepository) {
	s.sourceRepo = repo
}

// SetProbeObservationRepository allows dynamic configuration of the probe observation repository.
func (s *Service) SetProbeObservationRepository(repo domain.ProbeObservationRepository) {
	s.obsRepo = repo
}

// SetSubscriptionLinkRepository allows dynamic configuration of the subscription link repository.
func (s *Service) SetSubscriptionLinkRepository(repo domain.SubscriptionLinkRepository) {
	s.subLinkRepo = repo
}

// SetConsistentFactsLoader allows dynamic configuration of the consistent facts loader.
func (s *Service) SetConsistentFactsLoader(loader domain.ConsistentFactsLoader) {
	s.factsLoader = loader
}

// SetDNSSettingsRepository allows dynamic configuration of the DNS settings repository.
func (s *Service) SetDNSSettingsRepository(repo domain.DNSSettingsRepository) {
	s.dnsRepo = repo
}

// SetProxyChainRepository allows dynamic configuration of the proxy chain repository.
func (s *Service) SetProxyChainRepository(repo domain.ProxyChainRepository) {
	s.chainRepo = repo
}

// SetChainSubscriptionRepository allows dynamic configuration of the chain subscription repository.
func (s *Service) SetChainSubscriptionRepository(repo domain.SubscriptionRepository) {
	s.chainSubRepo = repo
}

// NewService constructs a new publication application service.
func NewService(pubRepo domain.PublicationRepository, auditRepo domain.AuditRepository, opts ...Option) *Service {
	s := &Service{
		pubRepo:   pubRepo,
		auditRepo: auditRepo,
		resolver:  resolver.New(),
	}
	for _, opt := range opts {
		opt(s)
	}
	if s.concurrencySem == nil {
		s.concurrencySem = make(chan struct{}, 16)
	}
	if s.ipriskSvc == nil && s.riskPolicy != nil && s.riskObs != nil {
		ipriskOpts := make([]iprisk.Option, 0)
		if s.riskBinding != nil {
			ipriskOpts = append(ipriskOpts, iprisk.WithBindingRepository(s.riskBinding))
		}
		if s.nodeRepo != nil {
			ipriskOpts = append(ipriskOpts, iprisk.WithNodeRepository(s.nodeRepo))
		}
		if s.policyRepo != nil {
			ipriskOpts = append(ipriskOpts, iprisk.WithGroupRepository(s.policyRepo))
		}
		if s.auditRepo != nil {
			ipriskOpts = append(ipriskOpts, iprisk.WithAuditRepository(s.auditRepo))
		}
		s.ipriskSvc = iprisk.NewService(s.riskObs, s.riskPolicy, ipriskOpts...)
	}
	return s
}

func manifestForArtifact(target domain.CompilerTarget, snapshot *resolver.ResolvedPolicySnapshot, excluded []domain.ManifestExcludedNode) *domain.PublicationManifest {
	manifest := &domain.PublicationManifest{Target: target, Excluded: append([]domain.ManifestExcludedNode(nil), excluded...)}
	manifest.ExcludedCount = len(manifest.Excluded)
	if snapshot == nil {
		return manifest
	}
	manifest.NodeCount = len(snapshot.Nodes)
	manifest.ConfigurationRevision = snapshot.RevisionID
	manifest.RulesDigest = snapshot.RiskDecisionDigest
	manifest.Included = make([]domain.ManifestIncludedNode, 0, len(snapshot.Nodes))
	for _, node := range snapshot.Nodes {
		manifest.Included = append(manifest.Included, domain.ManifestIncludedNode{NodeID: node.LogicalID, ConnectionRevision: node.ConnectionRevision})
	}
	manifest.ExcludedCount = len(manifest.Excluded)
	return manifest
}

// Preflight evaluates whether a resolved snapshot can be published safely, returning actionable diagnostics.
func (s *Service) Preflight(ctx context.Context, cmd PreflightCommand) (result *PreflightResult, err error) {
	defer func() {
		if result != nil {
			result.Target = cmd.Target
			redactPreflightResult(result)
		}
	}()
	if !isValidTarget(cmd.Target) {
		return nil, domain.NewValidationError("unsupported_target", fmt.Sprintf("unsupported compiler target: %s", cmd.Target))
	}

	if cmd.Snapshot == nil {
		if s.factsLoader == nil {
			return nil, domain.NewInternalError("missing_loader", "consistent facts loader not configured")
		}
		facts, err := s.factsLoader.LoadConsistentFacts(ctx, cmd.RevisionID, cmd.Target, domain.NowUTC())
		if err != nil {
			return nil, err
		}
		_, snapshot, err := s.buildArtifactPipeline(ctx, facts, cmd.Target, artifactPipelineConfig{pruneUnavailableOptionalGroups: cmd.PruneUnavailableOptionalGroups || cmd.OmitUnavailableOptionalGroups})
		if err != nil {
			var rejected *PreflightError
			if errors.As(err, &rejected) {
				return &rejected.Result, nil
			}
			var capability *CapabilityValidationError
			if errors.As(err, &capability) {
				result := s.evaluatePreflightFromSnapshot(ctx, snapshot, cmd.Target, facts.ActiveRiskPolicy, facts.RiskObservations, facts.AsOf)
				result.Allowed = false
				if cmd.Target != domain.TargetMihomo {
					for _, d := range capability.Diagnostics {
						result.Diagnostics = append(result.Diagnostics, PreflightDiagnostic{Severity: resolver.DiagnosticSeverityError, Code: d.Code, Message: d.Message, Target: d.Target})
					}
				}
				return &result, nil
			}
			if de, ok := domain.AsDomainError(err); ok && (de.Code == "filtered_nodes_empty" || de.Code == "no_compatible_nodes") {
				result := s.evaluatePreflightFromSnapshot(ctx, snapshot, cmd.Target, facts.ActiveRiskPolicy, facts.RiskObservations, facts.AsOf)
				result.Allowed = false
				result.Diagnostics = append(result.Diagnostics, PreflightDiagnostic{Severity: resolver.DiagnosticSeverityError, Code: de.Code, Message: de.Message, Target: string(cmd.Target)})
				return &result, nil
			}
			return nil, err
		}
		return &PreflightResult{Allowed: true, Target: cmd.Target, SnapshotDigest: snapshot.SnapshotDigest, Diagnostics: projectionWarnings(snapshot)}, nil
	}
	snapshot, err := publicationDiagnosticSnapshot(cmd.Snapshot, cmd.Target)
	if err != nil {
		return nil, err
	}

	// 目标不兼容节点在进入校验前就投影排除，剩余节点和拓扑仍须严格可用
	projected, _, projectionErr := projectExportSnapshot(snapshot, cmd.Target)
	projected, err = publicationDiagnosticSnapshot(projected, cmd.Target)
	if err != nil {
		return nil, err
	}
	if projectionErr != nil {
		domainErr, ok := domain.AsDomainError(projectionErr)
		if !ok {
			return nil, projectionErr
		}
		preflight := s.evaluatePreflight(ctx, projected, cmd.Target)
		preflight.Allowed = false
		preflight.Diagnostics = append(preflight.Diagnostics, PreflightDiagnostic{Severity: resolver.DiagnosticSeverityError, Code: domainErr.Code, Message: domainErr.Message, Target: string(cmd.Target)})
		return &preflight, nil
	}
	snapshot = projected
	snapshot, err = publicationDiagnosticSnapshot(snapshot, cmd.Target)
	if err != nil {
		return nil, err
	}

	optInPrune := cmd.PruneUnavailableOptionalGroups || cmd.OmitUnavailableOptionalGroups
	if optInPrune {
		prunedSnap, err := prunePublicationOptionalGroups(snapshot)
		if err != nil {
			return nil, err
		}
		snapshot = prunedSnap
	}

	preflight := s.evaluatePreflight(ctx, snapshot, cmd.Target)
	preflight.Target = cmd.Target
	if preflight.Allowed {
		if _, err := compiler.Compile(ctx, snapshot, cmd.Target); err != nil {
			var capErr *compiler.CapabilityError
			if errors.As(err, &capErr) {
				return nil, domain.NewValidationError("unsupported_target_capability", capErr.Error())
			}
			return nil, err
		}
	}
	return &preflight, nil
}

// Publish activates an immutable snapshot draft as an active publication.
func (s *Service) Publish(ctx context.Context, cmd PublishCommand) (*PublishResult, error) {
	if !isValidTarget(cmd.Target) {
		return nil, domain.NewValidationError("unsupported_target", fmt.Sprintf("unsupported compiler target: %s", cmd.Target))
	}

	snapshotID := strings.TrimSpace(cmd.SnapshotID)
	if snapshotID == "" {
		return nil, domain.NewValidationError("snapshot_required", "snapshot_id is required; preview the configuration before activation")
	}

	pub, err := s.pubRepo.GetByID(ctx, snapshotID)
	if err != nil {
		s.recordAudit(ctx, cmd.ActorKind, cmd.RequestID, "publication.create", domain.AuditResultFailure, fmt.Sprintf("failed to load snapshot: %v", err))
		return nil, err
	}

	if pub.Target != cmd.Target {
		return nil, domain.NewValidationError("snapshot_target_mismatch", fmt.Sprintf("snapshot target %s does not match requested target %s", pub.Target, cmd.Target))
	}

	if pub.State != domain.PublicationStateDraft {
		return nil, domain.NewConflictError("snapshot_not_draft", fmt.Sprintf("snapshot state %s cannot transition to active", pub.State))
	}

	if len(pub.Content) == 0 {
		return nil, domain.NewValidationError("snapshot_not_publishable", "snapshot contains errors and is not publishable")
	}

	// Activation authorizes these frozen bytes, never a recomputed live artifact.
	digest := sha256.Sum256(pub.Content)
	if subtle.ConstantTimeCompare([]byte(hex.EncodeToString(digest[:])), []byte(pub.ContentDigest)) != 1 {
		return nil, domain.NewConflictError("publication_content_integrity_failed", "frozen draft content does not match its digest")
	}
	// Validate frozen content before activation
	if err := ValidatePublicationContent(pub.Content, pub.Target); err != nil {
		s.recordAudit(ctx, cmd.ActorKind, cmd.RequestID, "publication.create", domain.AuditResultFailure, fmt.Sprintf("content validation failed: %v", err))
		return nil, err
	}

	rawToken, tokenHash, err := generateExportToken()
	if err != nil {
		s.recordAudit(ctx, cmd.ActorKind, cmd.RequestID, "publication.create", domain.AuditResultFailure, "token generation failed")
		return nil, err
	}

	if err := s.pubRepo.Activate(ctx, pub.ID, tokenHash); err != nil {
		s.recordAudit(ctx, cmd.ActorKind, cmd.RequestID, "publication.create", domain.AuditResultFailure, fmt.Sprintf("activation failed: %v", err))
		return nil, err
	}

	pub.State = domain.PublicationStateActive
	pub.TokenHash = tokenHash

	summary := fmt.Sprintf("published immutable publication %s for target %s (snapshot: %s, content: %s)", pub.ID, pub.Target, pub.SnapshotDigest, pub.ContentDigest)
	s.recordAudit(ctx, cmd.ActorKind, cmd.RequestID, "publication.create", domain.AuditResultSuccess, summary)

	return &PublishResult{
		Publication:    *pub,
		RawToken:       rawToken,
		ExportURL:      "/publish/v1/" + pub.ID + "?token=" + rawToken,
		ContentDigest:  pub.ContentDigest,
		SnapshotDigest: pub.SnapshotDigest,
		ContentType:    pub.ContentType,
		Filename:       pub.Filename,
		Size:           len(pub.Content),
		SnapshotID:     pub.ID,
	}, nil
}

// Preview renders compiled client configuration without persisting an active publication,
// generating an immutable draft snapshot with full manifest.
func (s *Service) Preview(ctx context.Context, query PreviewQuery) (result *PreviewResult, err error) {
	defer func() {
		var preflight *PreflightError
		var capability *CapabilityValidationError
		if errors.As(err, &preflight) || errors.As(err, &capability) {
			// Never copy diagnostics, names, endpoints or provider errors into audit.
			// Both facts-backed and internal snapshot previews reject here once.
			s.recordAudit(ctx, query.ActorKind, query.RequestID, "publication.preview", domain.AuditResultFailure, "publication preview rejected by admission checks")
		}
	}()
	if !isValidTarget(query.Target) {
		return nil, domain.NewValidationError("unsupported_target", fmt.Sprintf("unsupported compiler target: %s", query.Target))
	}

	optInPrune := query.PruneUnavailableOptionalGroups || query.OmitUnavailableOptionalGroups

	if query.Snapshot != nil {
		snapshot := query.Snapshot
		revID := strings.TrimSpace(query.RevisionID)
		if revID == "" && snapshot.RevisionID != "" {
			revID = strings.TrimSpace(snapshot.RevisionID)
		}
		return s.compileSnapshotPreview(ctx, query.Target, revID, snapshot, optInPrune)
	}

	if s.factsLoader != nil {
		facts, fErr := s.factsLoader.LoadConsistentFacts(ctx, query.RevisionID, query.Target, domain.NowUTC())
		if fErr != nil {
			return nil, fErr
		}
		if facts == nil || facts.Revision == nil {
			return nil, domain.NewConflictError("no_active_revision", "cannot resolve policy without an active configuration revision")
		}
		revID := facts.Revision.ID

		pipelineCfg := artifactPipelineConfig{
			pruneUnavailableOptionalGroups: optInPrune,
		}
		artifact, snapshot, err := s.buildArtifactPipeline(ctx, facts, query.Target, pipelineCfg)
		if err != nil {
			var capabilityErr *CapabilityValidationError
			if errors.As(err, &capabilityErr) {
				return nil, s.persistFailedDraft(ctx, revID, query.Target, snapshot, capabilityErr.Diagnostics)
			}
			return nil, err
		}
		return s.persistPreviewArtifact(ctx, revID, artifact, snapshot)
	}

	return nil, domain.NewInternalError("missing_loader", "consistent facts loader not configured")
}

func (s *Service) compileSnapshotPreview(ctx context.Context, target domain.CompilerTarget, revID string, snapshot *resolver.ResolvedPolicySnapshot, optInPrune bool) (*PreviewResult, error) {
	var err error
	snapshot, err = publicationDiagnosticSnapshot(snapshot, target)
	if err != nil {
		return nil, err
	}
	for _, diagnostic := range snapshot.Diagnostics {
		if diagnostic.Code == "filtered_nodes_empty" {
			return nil, newPreflightError(s.evaluatePreflight(ctx, snapshot, target))
		}
	}

	snapshot, excludedNodes, err := projectExportSnapshot(snapshot, target)
	if err != nil {
		return nil, err
	}
	if optInPrune && target == domain.TargetMihomo {
		prunedSnap, err := prunePublicationOptionalGroups(snapshot)
		if err != nil {
			return nil, err
		}
		snapshot = prunedSnap
	}
	snapshot, err = publicationDiagnosticSnapshot(snapshot, target)
	if err != nil {
		return nil, err
	}
	if diags := publicationCapabilityDiagnostics(snapshot, target); len(diags) > 0 {
		return nil, s.persistFailedDraft(ctx, revID, target, snapshot, diags)
	}

	preflight := s.evaluatePreflight(ctx, snapshot, target)
	if !preflight.Allowed {
		return nil, newPreflightError(preflight)
	}

	compileRes, err := compiler.Compile(ctx, snapshot, target)
	if err != nil {
		var capErr *compiler.CapabilityError
		if errors.As(err, &capErr) {
			return nil, domain.NewValidationError("unsupported_target_capability", capErr.Error())
		}
		return nil, err
	}
	if err := ValidatePublicationContent(compileRes.Content, target); err != nil {
		return nil, err
	}

	if excludedNodes == nil {
		excludedNodes = []domain.ManifestExcludedNode{}
	}

	artifact := &Artifact{
		Target:         target,
		Content:        compileRes.Content,
		ContentType:    compileRes.ContentType,
		Filename:       compileRes.Filename,
		ContentDigest:  compileRes.ContentDigest,
		SnapshotDigest: compileRes.SnapshotDigest,
		ExcludedNodes:  excludedNodes,
		Manifest:       manifestForArtifact(target, snapshot, excludedNodes),
	}

	return s.persistPreviewArtifact(ctx, revID, artifact, snapshot)
}

func (s *Service) persistPreviewArtifact(ctx context.Context, revID string, artifact *Artifact, snapshot *resolver.ResolvedPolicySnapshot) (*PreviewResult, error) {
	snapshotID := "snapshot_" + domain.MustNewUUIDv7()
	now := domain.NowUTC()
	snapshotDigest := ""
	if snapshot != nil {
		snapshotDigest = snapshot.SnapshotDigest
	}
	if artifact.SnapshotDigest != "" {
		snapshotDigest = artifact.SnapshotDigest
	}

	draftPub := domain.Publication{
		ID:             snapshotID,
		RevisionID:     revID,
		Target:         artifact.Target,
		SnapshotDigest: snapshotDigest,
		ContentDigest:  artifact.ContentDigest,
		ContentType:    artifact.ContentType,
		Filename:       artifact.Filename,
		Content:        append([]byte(nil), artifact.Content...),
		TokenHash:      "draft:" + snapshotID,
		State:          domain.PublicationStateDraft,
		CreatedAt:      now,
	}
	var included []domain.ManifestIncludedNode
	if snapshot != nil {
		included = make([]domain.ManifestIncludedNode, len(snapshot.Nodes))
		for i, n := range snapshot.Nodes {
			included[i] = domain.ManifestIncludedNode{
				NodeID:             n.LogicalID,
				ConnectionRevision: n.ConnectionRevision,
			}
		}
	} else {
		included = []domain.ManifestIncludedNode{}
	}

	payloadIDs := []string{}
	evidence := []domain.PayloadEvidence{}
	seenEvidence := make(map[string]bool)
	if snapshot != nil {
		for _, node := range snapshot.Nodes {
			for _, e := range node.PayloadEvidence {
				if !seenEvidence[e.PayloadID] {
					seenEvidence[e.PayloadID] = true
					payloadIDs = append(payloadIDs, e.PayloadID)
					evidence = append(evidence, e)
				}
			}
		}
	}
	excludedNodes := artifact.ExcludedNodes
	if excludedNodes == nil {
		excludedNodes = []domain.ManifestExcludedNode{}
	}

	rulesDigest := ""
	var filterCounts *resolver.FilterLayerCounts
	var previewDiags []resolver.Diagnostic
	nodeCount := 0
	if snapshot != nil {
		nodeCount = len(snapshot.Nodes)
		rulesDigest = snapshot.RiskDecisionDigest
		filterCounts = snapshot.FilterCounts
		previewDiags = append([]resolver.Diagnostic(nil), snapshot.Diagnostics...)
	}

	manifest := domain.PublicationManifest{
		Target:                artifact.Target,
		NodeCount:             nodeCount,
		ExcludedCount:         len(excludedNodes),
		PayloadIDs:            payloadIDs,
		ConfigurationRevision: revID,
		RulesDigest:           rulesDigest,
		Included:              included,
		Excluded:              excludedNodes,
	}
	draftPub.Manifest = &manifest
	if s.pubRepo != nil {
		if writer, ok := s.pubRepo.(domain.PublicationEvidenceWriter); ok {
			if err := writer.CreateWithEvidence(ctx, &draftPub, evidence); err != nil {
				return nil, fmt.Errorf("persist draft and frozen evidence: %w", err)
			}
		} else if len(evidence) > 0 {
			return nil, fmt.Errorf("publication repository lacks atomic evidence persistence")
		} else if err := s.pubRepo.Create(ctx, &draftPub); err != nil {
			return nil, fmt.Errorf("persist preview draft: %w", err)
		}
	}

	if len(included) > 0 && len(payloadIDs) == 0 {
		previewDiags = append(previewDiags, resolver.Diagnostic{
			Code:     "legacy_payload_unreferenced",
			Message:  "included nodes have no raw subscription payload reference (legacy or synthetic nodes)",
			Severity: resolver.DiagnosticSeverityWarning,
		})
	}

	return &PreviewResult{
		SnapshotID:     snapshotID,
		Target:         artifact.Target,
		SnapshotDigest: snapshotDigest,
		ContentDigest:  artifact.ContentDigest,
		Content:        artifact.Content,
		ContentType:    artifact.ContentType,
		Filename:       artifact.Filename,
		Manifest:       manifest,
		Diagnostics:    previewDiags,
		FilterCounts:   filterCounts,
	}, nil
}

func capabilityDiagnosticSummary(diags []compiler.CapabilityDiagnostic) (string, string) {
	for _, d := range diags {
		if d.Code == "format_error" || d.Code == "invalid_chain_topology" || d.Code == "invalid_group_topology" {
			return d.Code, d.Message
		}
	}
	for _, d := range diags {
		if d.Code != "required_nonempty" && d.Code != "empty_group" {
			return "unsupported_target_capability", fmt.Sprintf("target capability validation failed: %s", d.Message)
		}
	}
	if len(diags) > 0 {
		return "required_nonempty", fmt.Sprintf("group nonempty validation failed: %s", diags[0].Message)
	}
	return "unsupported_target_capability", "target capability validation failed"
}

func (s *Service) persistFailedDraft(ctx context.Context, revID string, target domain.CompilerTarget, snapshot *resolver.ResolvedPolicySnapshot, diags []compiler.CapabilityDiagnostic) *CapabilityValidationError {
	draftID := "snapshot_" + domain.MustNewUUIDv7()
	now := domain.NowUTC()
	snapshotDigest := ""
	if snapshot != nil {
		snapshotDigest = snapshot.SnapshotDigest
	}
	draftPub := domain.Publication{
		ID:             draftID,
		RevisionID:     revID,
		Target:         target,
		SnapshotDigest: snapshotDigest,
		ContentDigest:  "",
		ContentType:    "",
		Filename:       "",
		Content:        []byte{},
		TokenHash:      "draft_failed:" + draftID,
		State:          domain.PublicationStateDraft,
		CreatedAt:      now,
	}
	if s.pubRepo != nil {
		_ = s.pubRepo.Create(ctx, &draftPub)
	}

	code, msg := capabilityDiagnosticSummary(diags)
	return &CapabilityValidationError{
		Code:        code,
		Message:     msg,
		Diagnostics: diags,
		SnapshotID:  draftID,
	}
}

// Revoke actively revokes an existing publication, ensuring immediate rejection on export endpoints.
func (s *Service) Revoke(ctx context.Context, cmd RevokeCommand) (*domain.Publication, error) {
	pub, err := s.pubRepo.GetByID(ctx, cmd.ID)
	if err != nil {
		return nil, err
	}

	now := domain.NowUTC()
	if err := pub.Revoke(now); err != nil {
		s.recordAudit(ctx, cmd.ActorKind, cmd.RequestID, "publication.revoke", domain.AuditResultFailure, fmt.Sprintf("revoke failed: %v", err))
		return nil, err
	}

	if err := s.pubRepo.Revoke(ctx, cmd.ID, now); err != nil {
		s.recordAudit(ctx, cmd.ActorKind, cmd.RequestID, "publication.revoke", domain.AuditResultFailure, fmt.Sprintf("persistence revoke failed: %v", err))
		return nil, err
	}

	summary := fmt.Sprintf("revoked publication %s (target: %s, snapshot: %s)", pub.ID, pub.Target, pub.SnapshotDigest)
	s.recordAudit(ctx, cmd.ActorKind, cmd.RequestID, "publication.revoke", domain.AuditResultSuccess, summary)

	return pub, nil
}

// Get retrieves detailed publication state from persisted fields.
func (s *Service) Get(ctx context.Context, id string) (*PublicationDetail, error) {
	pub, err := s.pubRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	detail := &PublicationDetail{
		Publication:    *pub,
		ExportURL:      "/publish/v1/" + pub.ID,
		ContentDigest:  pub.ContentDigest,
		SnapshotDigest: pub.SnapshotDigest,
		ContentType:    pub.ContentType,
		Filename:       pub.Filename,
	}

	return detail, nil
}

// ResolveAndServe resolves and serves an artifact using its publication-specific token.
func (s *Service) ResolveAndServe(ctx context.Context, publicationID, token string) (*Artifact, error) {
	return s.ResolveAndServeAuthorized(ctx, publicationID, func(pubTokenHash string) bool {
		if strings.TrimSpace(token) == "" {
			return false
		}
		digest := hashToken(token)
		return subtle.ConstantTimeCompare([]byte(pubTokenHash), []byte(digest)) == 1
	})
}

// ResolveAndServeAuthorized checks publication existence/revocation before applying
// the caller's auth policy; the same immutable artifact path serves every target.
func (s *Service) ResolveAndServeAuthorized(ctx context.Context, publicationID string, authorized func(pubTokenHash string) bool) (*Artifact, error) {
	if strings.TrimSpace(publicationID) == "" {
		return nil, ErrNotFound
	}

	pub, err := s.pubRepo.GetByID(ctx, publicationID)
	if err != nil {
		return nil, ErrNotFound
	}

	// 1. Check revocation (403)
	if pub.State == domain.PublicationStateRevoked || !pub.IsActive() {
		return nil, ErrRevoked
	}

	// 2. Authorize only active publications, without exposing content to invalid credentials.
	if authorized == nil || !authorized(pub.TokenHash) {
		return nil, ErrUnauthorized
	}

	// 3. Target check (422)
	if !pub.Target.IsValid() || !isValidTarget(pub.Target) {
		return nil, ErrUnsupportedTarget
	}

	// 4. Serve persisted plaintext content if present and matching digest
	if len(pub.Content) > 0 {
		sum := sha256.Sum256(pub.Content)
		digest := hex.EncodeToString(sum[:])
		if subtle.ConstantTimeCompare([]byte(digest), []byte(strings.TrimSpace(pub.ContentDigest))) == 1 {
			return &Artifact{
				PublicationID:  pub.ID,
				Target:         pub.Target,
				Content:        append([]byte(nil), pub.Content...),
				ContentType:    pub.ContentType,
				Filename:       pub.Filename,
				ContentDigest:  pub.ContentDigest,
				SnapshotDigest: pub.SnapshotDigest,
				ExcludedNodes:  publicationExclusions(pub),
				Manifest:       pub.Manifest,
			}, nil
		}
		return nil, domain.NewConflictError("publication_content_integrity_failed", "persisted publication content does not match its frozen digest")
	}

	// 旧记录没有冻结内容，当前库存和编译器不能证明可以恢复原制品
	return nil, domain.NewConflictError("publication_artifact_unavailable", "publication has no frozen content; create a new preview and publication")
}

// IsPublicationToken checks whether a token belongs to an active publication or active subscription link.
// This is called by AdminAuthMiddleware to forbid valid export tokens from protected admin APIs.
func (s *Service) IsPublicationToken(ctx context.Context, token string) bool {
	if strings.TrimSpace(token) == "" {
		return false
	}
	tokenHash := hashToken(token)
	if s.pubRepo != nil {
		pub, err := s.pubRepo.GetByTokenHash(ctx, tokenHash)
		if err == nil && pub != nil && pub.IsActive() {
			return true
		}
	}
	if s.subLinkRepo != nil {
		link, err := s.subLinkRepo.GetByTokenHash(ctx, tokenHash)
		if err == nil && link != nil && link.IsActive() {
			return true
		}
	}
	return false
}

// ValidateToken validates whether a token belongs to a specific publication/link or any active publication/link.
func (s *Service) ValidateToken(ctx context.Context, publicationID, token string) (bool, error) {
	if strings.TrimSpace(token) == "" {
		return false, nil
	}
	tokenHash := hashToken(token)

	if publicationID != "" {
		if s.pubRepo != nil {
			pub, err := s.pubRepo.GetByID(ctx, publicationID)
			if err == nil && pub != nil && pub.IsActive() {
				return subtle.ConstantTimeCompare([]byte(pub.TokenHash), []byte(tokenHash)) == 1, nil
			}
		}
		if s.subLinkRepo != nil {
			link, err := s.subLinkRepo.GetByID(ctx, publicationID)
			if err == nil && link != nil && link.IsActive() {
				return subtle.ConstantTimeCompare([]byte(link.TokenHash), []byte(tokenHash)) == 1, nil
			}
		}
		return false, nil
	}

	if s.pubRepo != nil {
		pub, err := s.pubRepo.GetByTokenHash(ctx, tokenHash)
		if err == nil && pub != nil && pub.IsActive() {
			return true, nil
		}
	}
	if s.subLinkRepo != nil {
		link, err := s.subLinkRepo.GetByTokenHash(ctx, tokenHash)
		if err == nil && link != nil && link.IsActive() {
			return true, nil
		}
	}
	return false, nil
}

// ResolvePolicySnapshot is read-only and is shared by policy validation.
func (s *Service) ResolvePolicySnapshot(ctx context.Context, revisionID string) (*resolver.ResolvedPolicySnapshot, error) {
	return s.resolveSnapshot(ctx, revisionID)
}

// AssembleResolveInput compiles all necessary domain inputs (nodes, group sources, filters, risk decisions) into a resolver.ResolveInput.
func (s *Service) AssembleResolveInput(ctx context.Context, revisionID string) (*resolver.ResolveInput, error) {
	return s.assembleResolveInput(ctx, revisionID, true, nil)
}

// AssembleResolveInputForPreview includes the draft when collecting input dependencies.
func (s *Service) AssembleResolveInputForPreview(ctx context.Context, revisionID string, draft *domain.NodeGroup) (*resolver.ResolveInput, error) {
	return s.assembleResolveInput(ctx, revisionID, true, draft)
}

func (s *Service) assembleResolveInput(ctx context.Context, revisionID string, includeGraph bool, draft *domain.NodeGroup) (*resolver.ResolveInput, error) {
	loader, ok := s.factsLoader.(domain.PreviewFactsLoader)
	if !ok || loader == nil {
		return nil, domain.NewInternalError("missing_loader", "preview facts loader not configured")
	}
	target := domain.TargetMihomo
	if !includeGraph {
		target = domain.TargetSingBox
	}
	facts, err := loader.LoadPreviewFacts(ctx, revisionID, target, domain.NowUTC())
	if err != nil {
		return nil, err
	}
	input, err := s.resolveInputFromFacts(ctx, facts, target)
	if err != nil {
		return nil, err
	}
	if draft != nil {
		// Own the overlay collections: facts may be reused by another consumer.
		groups := append([]domain.NodeGroup(nil), input.Groups...)
		group := *draft
		group.Sources = append([]domain.MemberSource(nil), draft.Sources...)
		found := false
		for i := range groups {
			if groups[i].ID == group.ID {
				groups[i] = group
				found = true
				break
			}
		}
		if !found {
			groups = append(groups, group)
		}
		input.Groups = groups
		input.GroupSources = make(map[string][]domain.MemberSource, len(groups))
		input.Edges = make(map[string][]domain.GroupEdge, len(groups))
		for _, g := range groups {
			input.GroupSources[g.ID] = append([]domain.MemberSource(nil), g.Sources...)
			input.Edges[g.ID] = domain.ProjectSourceEdges(g.Sources)
		}
	}
	return input, nil
}

func (s *Service) resolveSnapshot(ctx context.Context, revisionID string) (*resolver.ResolvedPolicySnapshot, error) {
	return s.resolveTargetSnapshot(ctx, revisionID, domain.TargetMihomo)
}

// A routed, resolved PASS group is a normal Mihomo policy even if filters leave
// no nodes. Other formats do not consume policy groups.
func hasRoutedEmptyPass(snapshot *resolver.ResolvedPolicySnapshot, target domain.CompilerTarget) bool {
	if target != domain.TargetMihomo {
		return false
	}
	for _, rule := range snapshot.Rules {
		for _, group := range snapshot.Groups {
			if rule.TargetGroupID == group.ID && group.UsesEmptyPass() {
				return true
			}
		}
	}
	return false
}

func (s *Service) resolveTargetSnapshot(ctx context.Context, revisionID string, target domain.CompilerTarget) (*resolver.ResolvedPolicySnapshot, error) {
	if s.factsLoader == nil {
		return nil, domain.NewInternalError("missing_loader", "consistent facts loader not configured")
	}
	facts, err := s.factsLoader.LoadConsistentFacts(ctx, revisionID, target, domain.NowUTC())
	if err != nil {
		return nil, err
	}
	if err := validateFactsChains(facts, target); err != nil {
		return nil, err
	}
	input, err := s.resolveInputFromFacts(ctx, facts, target)
	if err != nil {
		return nil, err
	}

	// 已启用的整条代理链仍按既有结构约束校验，不能在节点格式导出时静默丢失链路
	if target != domain.TargetMihomo {
		for _, binding := range input.ChainBindings {
			if binding.Enabled {
				return nil, domain.NewValidationError("unsupported_target_capability", fmt.Sprintf("proxy chains are only supported for target %s, but target is %s", domain.TargetMihomo, target))
			}
		}
	}

	// Pure-node formats do not consume a policy graph. Do not validate an
	// irrelevant cyclic/missing/invalid group before compiling admitted nodes.
	resolveInput := *input
	if target != domain.TargetMihomo {
		resolveInput.Groups = nil
		resolveInput.Edges = nil
		resolveInput.GroupSources = nil
		resolveInput.GroupFilters = nil
		resolveInput.PolicyRules = nil
	}
	snapshot, err := s.resolver.Resolve(ctx, resolveInput)
	if err != nil {
		return nil, err
	}
	counts := snapshot.FilterCounts
	if counts != nil && counts.AdmittedTotal > 0 {
		noFinalExportNodes := input.GlobalFilter != nil && !input.GlobalFilter.IsEmpty() && counts.GlobalFilteredTotal == 0 && len(snapshot.Nodes) == 0 && !hasRoutedEmptyPass(snapshot, target)
		groupEmpty := false
		if target == domain.TargetMihomo && !noFinalExportNodes && counts.GroupFilteredTotal == 0 {
			for _, group := range input.Groups {
				hasFilter := false
				for _, source := range group.Sources {
					if !source.FilterSpec.IsEmpty() {
						hasFilter = true
						break
					}
				}
				resolvedPass := false
				for _, resolved := range snapshot.Groups {
					if resolved.ID == group.ID && resolved.UsesEmptyPass() {
						resolvedPass = true
						break
					}
				}
				if count := counts.GroupCounts[group.ID]; hasFilter && count.Candidate > 0 && count.Excluded > 0 && !resolvedPass {
					groupEmpty = true
					break
				}
			}
		}
		if noFinalExportNodes || groupEmpty {
			snapshot.Diagnostics = append(snapshot.Diagnostics, resolver.Diagnostic{
				Severity: resolver.DiagnosticSeverityError,
				Code:     "filtered_nodes_empty",
				Message:  "configured node filters left no exportable nodes; check probe observations, freshness and filter conditions",
			})
		}
	}
	return snapshot, nil
}

// filterDependencies includes persisted group filters and inline group filters; the
// resolver applies both and evaluates every condition with AND semantics.
func filterDependencies(global *domain.NodeFilterSpec, groupFilters map[string]domain.NodeFilterSpec, groups []domain.NodeGroup) (sources, observations bool) {
	inspect := func(spec *domain.NodeFilterSpec) {
		if spec == nil {
			return
		}
		for _, condition := range spec.Conditions {
			switch condition.Field {
			case domain.FilterFieldSourceSubscriptions:
				sources = true
			case domain.FilterFieldProbeVerdict, domain.FilterFieldProbeLatencyMS, domain.FilterFieldHealthStatus, domain.FilterFieldExitRegion, domain.FilterFieldPlatformVerdict, domain.FilterFieldIPRiskScore, domain.FilterFieldIPRiskBand:
				observations = true
			}
		}
	}
	inspect(global)
	for _, spec := range groupFilters {
		inspect(&spec)
	}
	for _, group := range groups {
		inspect(group.NodeFilter)
		for _, src := range group.Sources {
			if src.FilterSpec != nil {
				inspect(src.FilterSpec)
			}
		}
	}
	return sources, observations
}

func (s *Service) evaluatePreflight(ctx context.Context, snapshot *resolver.ResolvedPolicySnapshot, target domain.CompilerTarget) PreflightResult {
	result := PreflightResult{Allowed: true, Diagnostics: make([]PreflightDiagnostic, 0)}
	if snapshot == nil {
		return result
	}
	result.SnapshotDigest = snapshot.SnapshotDigest
	result.PolicyRevision = snapshot.RiskPolicyRevision

	seen := make(map[string]struct{})
	addDiagnostic := func(d PreflightDiagnostic) {
		key := d.Code + ":" + d.Target
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		result.Diagnostics = append(result.Diagnostics, d)
	}

	// 1. Inspect existing snapshot diagnostics
	for _, diagnostic := range snapshot.Diagnostics {
		if target != domain.TargetMihomo && diagnostic.Code != "filtered_nodes_empty" {
			if diagnostic.Code != "risk_blocked" && diagnostic.Code != "risk_review" && diagnostic.Code != "risk_unknown" {
				continue
			}
		}
		if diagnostic.Code == "risk_blocked" || diagnostic.Code == "risk_review" || diagnostic.Code == "risk_unknown" || diagnostic.Severity == resolver.DiagnosticSeverityError || diagnostic.Code == "empty_routed_group" || diagnostic.Code == "required_nonempty" {
			result.Allowed = false
			addDiagnostic(PreflightDiagnostic{
				Severity: diagnostic.Severity,
				Code:     diagnostic.Code,
				Message:  diagnostic.Message,
				Target:   diagnostic.Target,
			})
		}
	}

	if target == domain.TargetMihomo {
		capDiags := publicationCapabilityDiagnostics(snapshot, target)
		for _, cd := range capDiags {
			result.Allowed = false
			addDiagnostic(PreflightDiagnostic{
				Severity: resolver.DiagnosticSeverityError,
				Code:     cd.Code,
				Message:  cd.Message,
				Target:   cd.Target,
			})
		}
	}

	// 2. Perform real-time risk recomputation over snapshot members
	if s.ipriskSvc != nil {
		var policyRev *domain.RiskPolicyRevision
		if snapshot.RiskPolicyRevision != "" {
			policyRev, _ = s.ipriskSvc.GetPolicy(ctx, snapshot.RiskPolicyRevision)
		}
		if policyRev == nil || !policyRev.Active {
			policyRev, _ = s.ipriskSvc.GetActivePolicy(ctx)
		}

		if policyRev != nil && policyRev.Active {
			if result.PolicyRevision == "" {
				result.PolicyRevision = policyRev.RevisionID
			}

			nodeIDSet := make(map[string]struct{})
			for _, n := range snapshot.Nodes {
				nodeIDSet[n.LogicalID] = struct{}{}
			}
			if target == domain.TargetMihomo {
				for _, g := range snapshot.Groups {
					for _, nid := range g.NodeLogicalIDs {
						nodeIDSet[nid] = struct{}{}
					}
					for _, nid := range g.AllNodeLogicalIDs {
						nodeIDSet[nid] = struct{}{}
					}
				}
			}

			nodeIDs := make([]string, 0, len(nodeIDSet))
			for nid := range nodeIDSet {
				if domain.IsValidLogicalID(nid) {
					nodeIDs = append(nodeIDs, nid)
				}
			}
			sort.Strings(nodeIDs)

			if len(nodeIDs) > 0 {
				batchRes, err := s.ipriskSvc.EvaluateBatch(ctx, iprisk.EvaluateBatchInput{
					NodeLogicalIDs:   nodeIDs,
					Policy:           &policyRev.RiskPolicy,
					PolicyRevisionID: policyRev.RevisionID,
					EvaluatedAt:      domain.NowUTC(),
				})
				if err == nil && batchRes != nil {
					reviewAction := policyRev.EffectiveReviewAction()
					unknownAction := policyRev.EffectiveUnknownAction()

					for _, decision := range batchRes.Decisions {
						switch decision.Decision {
						case domain.RiskActionBlock:
							result.Allowed = false
							addDiagnostic(PreflightDiagnostic{
								Severity: resolver.DiagnosticSeverityError,
								Code:     "risk_blocked",
								Message:  fmt.Sprintf("node %s was blocked by risk policy: %s", decision.NodeLogicalID, decision.ReasonCode),
								Target:   decision.NodeLogicalID,
							})
						case domain.RiskActionReview:
							if reviewAction != domain.RiskActionAllow {
								result.Allowed = false
								addDiagnostic(PreflightDiagnostic{
									Severity: resolver.DiagnosticSeverityWarning,
									Code:     "risk_review",
									Message:  fmt.Sprintf("node %s requires risk review and cannot be published: %s", decision.NodeLogicalID, decision.ReasonCode),
									Target:   decision.NodeLogicalID,
								})
							}
						case domain.RiskActionUnknown:
							if unknownAction != domain.RiskActionAllow {
								result.Allowed = false
								addDiagnostic(PreflightDiagnostic{
									Severity: resolver.DiagnosticSeverityWarning,
									Code:     "risk_unknown",
									Message:  fmt.Sprintf("node %s has unknown risk and cannot be published: %s", decision.NodeLogicalID, decision.ReasonCode),
									Target:   decision.NodeLogicalID,
								})
							}
						}
					}
				}
			}
		}
	}

	return publicationPreflightResult(snapshot, target, result)
}

// publicationDiagnosticSnapshot owns the public diagnostic boundary. Keep stable
// group identities and the compiler's codes, never policy text in responses or drafts.
func publicationDiagnosticSnapshot(snapshot *resolver.ResolvedPolicySnapshot, target domain.CompilerTarget) (*resolver.ResolvedPolicySnapshot, error) {
	if snapshot == nil {
		return nil, nil
	}
	copy := *snapshot
	copy.Diagnostics = append([]resolver.Diagnostic(nil), snapshot.Diagnostics...)
	if target != domain.TargetMihomo && snapshot.Diagnostics != nil {
		kept := make([]resolver.Diagnostic, 0, len(copy.Diagnostics))
		for _, d := range copy.Diagnostics {
			if strings.Contains(d.Code, "group") || strings.Contains(d.Code, "rule") || strings.Contains(d.Code, "chain") || strings.Contains(d.Code, "dialer") || d.Code == "required_nonempty" {
				continue
			}
			kept = append(kept, d)
		}
		copy.Diagnostics = kept
	}
	if target == domain.TargetMihomo {
		groups := make(map[string]resolver.ResolvedGroup, len(snapshot.Groups))
		nodes := make(map[string]bool, len(snapshot.Nodes))
		for _, node := range snapshot.Nodes {
			nodes[node.LogicalID] = true
		}
		for _, group := range snapshot.Groups {
			groups[group.ID] = group
		}
		var available func(string, map[string]bool) bool
		available = func(id string, visited map[string]bool) bool {
			group, exists := groups[id]
			if !exists || visited[id] {
				return false
			}
			visited[id] = true
			if group.UsesEmptyPass() {
				return true
			}
			for _, id := range group.AllNodeLogicalIDs {
				if nodes[id] {
					return true
				}
			}
			for _, member := range group.Members {
				switch member.Kind {
				case resolver.MemberKindBuiltin:
					return true
				case resolver.MemberKindNode:
					if nodes[member.TargetID] {
						return true
					}
				case resolver.MemberKindGroup:
					if available(member.TargetID, visited) {
						return true
					}
				}
			}
			return false
		}
		seen := make(map[string]bool)
		for _, d := range copy.Diagnostics {
			if d.Code == "empty_routed_group" {
				seen[d.Target] = true
			}
		}
		for _, rule := range snapshot.Rules {
			id := rule.TargetGroupID
			if id != "" && !seen[id] && !available(id, make(map[string]bool)) {
				copy.Diagnostics = append(copy.Diagnostics, resolver.Diagnostic{Severity: resolver.DiagnosticSeverityError, Code: "empty_routed_group", Target: id, Message: "routed proxy group has no exportable destination"})
				seen[id] = true
			}
		}
	}
	for i := range copy.Diagnostics {
		copy.Diagnostics[i].Message = publicationDiagnosticMessage(copy.Diagnostics[i].Code, copy.Diagnostics[i].Message)
		if copy.Diagnostics[i].Reason != "" {
			if copy.Diagnostics[i].Code != "optional_group_pruned" || copy.Diagnostics[i].Reason != "disabled-source" {
				copy.Diagnostics[i].Reason = publicationDiagnosticMessage(copy.Diagnostics[i].Code, copy.Diagnostics[i].Reason)
			}
		}
	}
	digest, err := resolver.ComputeSnapshotDigest(&copy)
	if err != nil {
		return nil, err
	}
	copy.SnapshotDigest = digest
	return &copy, nil
}

// Pruning diagnostics identify the original group by its stable ID, never its
// private name. Resolve the ID before pruning removes that group from the graph.
func prunePublicationOptionalGroups(snapshot *resolver.ResolvedPolicySnapshot) (*resolver.ResolvedPolicySnapshot, error) {
	pruned, _, err := compiler.PruneUnavailableOptionalGroups(snapshot)
	if err != nil || pruned == snapshot {
		return pruned, err
	}
	groupIDs := make(map[string]string, len(snapshot.Groups))
	for _, group := range snapshot.Groups {
		groupIDs[group.Name] = group.ID
	}
	for i := len(snapshot.Diagnostics); i < len(pruned.Diagnostics); i++ {
		diagnostic := &pruned.Diagnostics[i]
		if diagnostic.Code == "optional_group_pruned" {
			diagnostic.Target = groupIDs[diagnostic.Target]
			diagnostic.Message = publicationDiagnosticMessage(diagnostic.Code, diagnostic.Message)
		}
	}
	digest, err := resolver.ComputeSnapshotDigest(pruned)
	if err != nil {
		return nil, err
	}
	pruned.SnapshotDigest = digest
	return pruned, nil
}

func publicationDiagnosticMessage(code, message string) string {
	switch code {
	case "empty_routed_group":
		return "routed proxy group has no exportable destination"
	case "required_nonempty":
		return "proxy group has no proxies (required_nonempty); add available members or enable empty-group PASS"
	case "optional_group_pruned":
		return "可选代理组暂不可用，本次备选移除，用户设置保留"
	case "unsupported_target_capability":
		// Only a validated non-secret logical ID from the canonical projection
		// warning survives. Do not retain a display name or compiler error text.
		fields := strings.Fields(message)
		if len(fields) >= 3 && fields[0] == "node" && domain.IsValidLogicalID(fields[1]) && fields[2] == "excluded" {
			return fmt.Sprintf("node %s excluded because the target does not support its configuration", fields[1])
		}
		return "node excluded because the target does not support its configuration"
	case "format_error":
		return "node excluded because its configuration is invalid"
	case "filtered_nodes_empty":
		return "configured node filters left no exportable nodes; check probe observations and filter conditions"
	case "risk_blocked", "node_excluded_by_risk_policy":
		return "node is blocked by the active risk policy"
	case "risk_review":
		return "node requires risk review before publication"
	case "risk_unknown":
		return "node has no acceptable risk evidence for publication"
	case "global_filter_excluded":
		return "node excluded by the configured global filter"
	case "node_inactive", "node_inactive_or_missing":
		return "node is inactive or unavailable"
	case "no_effective_routing":
		return "no effective policy rules or proxy groups configured"
	case "target_projection_filter_counts":
		return "group counts include target exclusions; other filter counts describe resolution before projection"
	case "target_projection_chain_effects_unavailable":
		return "chain summaries are unavailable after target projection"
	case "snapshot_digest_failed":
		return "could not compute the target projection digest"
	}
	// Unknown diagnostic text may include raw policy expressions. Codes and
	// target IDs remain actionable without exposing arbitrary upstream text.
	return "publication validation diagnostic (" + code + ")"
}

func publicationCapabilityDiagnostics(snapshot *resolver.ResolvedPolicySnapshot, target domain.CompilerTarget) []compiler.CapabilityDiagnostic {
	diagnostics := compiler.ValidateTargetCapabilities(snapshot, target)
	for i := range diagnostics {
		diagnostics[i].Message = publicationDiagnosticMessage(diagnostics[i].Code, diagnostics[i].Message)
	}
	return diagnostics
}

func redactPreflightResult(result *PreflightResult) {
	for i := range result.Diagnostics {
		result.Diagnostics[i].Message = publicationDiagnosticMessage(result.Diagnostics[i].Code, result.Diagnostics[i].Message)
	}
}

func publicationPreflightResult(snapshot *resolver.ResolvedPolicySnapshot, target domain.CompilerTarget, result PreflightResult) PreflightResult {
	result.Target = target
	seen := make(map[string]bool, len(result.Diagnostics))
	for _, d := range result.Diagnostics {
		seen[d.Code+":"+d.Target] = true
	}
	for _, d := range projectionWarnings(snapshot) {
		if !seen[d.Code+":"+d.Target] {
			result.Diagnostics = append(result.Diagnostics, d)
			seen[d.Code+":"+d.Target] = true
		}
	}
	redactPreflightResult(&result)
	return result
}

func NewPreflightError(result PreflightResult) error {
	redactPreflightResult(&result)
	return &PreflightError{Result: result}
}

func newPreflightError(result PreflightResult) error {
	return NewPreflightError(result)
}

func preflightSummary(snapshot *resolver.ResolvedPolicySnapshot, result PreflightResult) string {
	codes := make([]string, 0, len(result.Diagnostics))
	for _, d := range result.Diagnostics {
		if d.Code != "" {
			codes = append(codes, d.Code)
		}
	}
	snapDigest := ""
	if snapshot != nil {
		snapDigest = snapshot.SnapshotDigest
	}
	return fmt.Sprintf("publication preflight rejected by policy revision %s (snapshot: %s, diagnostics: %d, codes: [%s])",
		result.PolicyRevision, snapDigest, len(result.Diagnostics), strings.Join(codes, ", "))
}

func (s *Service) recordAudit(ctx context.Context, actorKind domain.ActorKind, requestID, action string, result domain.AuditResult, summary string) {
	if s.auditRepo == nil {
		return
	}
	id, err := domain.NewUUIDv7()
	if err != nil {
		return
	}
	if actorKind == "" {
		actorKind = domain.ActorKindSystem
	}
	ev := &domain.AuditEvent{
		ID:              id,
		ActorKind:       actorKind,
		RequestID:       requestID,
		Action:          action,
		Result:          result,
		RedactedSummary: summary,
		CreatedAt:       domain.NowUTC(),
	}
	_ = s.auditRepo.Record(ctx, ev)
}

func isValidTarget(target domain.CompilerTarget) bool {
	for _, t := range compiler.Targets() {
		if t == target {
			return true
		}
	}
	return false
}

func generateExportToken() (string, string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", fmt.Errorf("failed to generate crypto random bytes: %w", err)
	}
	rawToken := "pub_" + hex.EncodeToString(b)
	return rawToken, hashToken(rawToken), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// HashToken computes the SHA-256 hex digest of a token.
func HashToken(token string) string {
	return hashToken(token)
}

// ValidatePublicationContent performs frozen-bytes verification of compiled output
// before publication commit/activation to guarantee official kernel schema conformance.
func ValidatePublicationContent(content []byte, target domain.CompilerTarget) error {
	if len(content) == 0 {
		return domain.NewValidationError("snapshot_not_publishable", "content is empty")
	}

	if target == domain.TargetMihomo {
		var rawCfg struct {
			Proxies     []map[string]any `yaml:"proxies"`
			ProxyGroups []struct {
				Name    string   `yaml:"name"`
				Type    string   `yaml:"type"`
				Proxies []string `yaml:"proxies"`
				Use     []string `yaml:"use"`
			} `yaml:"proxy-groups"`
			Rules []string `yaml:"rules"`
		}

		if err := yaml.Unmarshal(content, &rawCfg); err != nil {
			return domain.NewValidationError("invalid_publication_content", fmt.Sprintf("failed to parse mihomo YAML: %v", err))
		}

		groupNames := make(map[string]bool, len(rawCfg.ProxyGroups))
		for _, pg := range rawCfg.ProxyGroups {
			if pg.Name != "" {
				groupNames[pg.Name] = true
			}
		}

		for _, pg := range rawCfg.ProxyGroups {
			if len(pg.Proxies) == 0 && len(pg.Use) == 0 {
				return domain.NewValidationError("required_nonempty", fmt.Sprintf("proxy group %q has no proxies (required_nonempty)", pg.Name))
			}
		}

		for _, r := range rawCfg.Rules {
			targetGroup := extractMihomoRuleTarget(r)
			if targetGroup != "" && targetGroup != "DIRECT" && targetGroup != "REJECT" && targetGroup != "REJECT-DROP" && targetGroup != "PASS" {
				if !groupNames[targetGroup] {
					return domain.NewValidationError("dangling_rule_target", fmt.Sprintf("rule %q targets non-existent group %q", r, targetGroup))
				}
			}
		}
	}

	if target == domain.TargetSingBox {
		var rawCfg map[string]any
		if err := json.Unmarshal(content, &rawCfg); err != nil {
			return domain.NewValidationError("invalid_publication_content", fmt.Sprintf("failed to parse sing-box JSON: %v", err))
		}
	}

	return nil
}

func extractMihomoRuleTarget(ruleLine string) string {
	parts := strings.Split(ruleLine, ",")
	if len(parts) < 2 {
		return ""
	}
	kind := strings.ToUpper(strings.TrimSpace(parts[0]))
	if kind == "MATCH" {
		return strings.TrimSpace(parts[1])
	}
	last := strings.TrimSpace(parts[len(parts)-1])
	if strings.EqualFold(last, "no-resolve") {
		if len(parts) >= 3 {
			return strings.TrimSpace(parts[len(parts)-2])
		}
		return ""
	}
	return last
}

func generateSubscriptionToken() (string, string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", fmt.Errorf("failed to generate crypto random bytes: %w", err)
	}
	rawToken := "sub_" + hex.EncodeToString(b)
	return rawToken, hashToken(rawToken), nil
}

// BuildCurrentArtifact executes pure, deterministic, side-effect-free configuration compilation from consistent facts.
// It performs in-memory policy resolution, preflight checks, and kernel schema validation without writing drafts or references.
func (s *Service) BuildCurrentArtifact(ctx context.Context, facts *domain.ConsistentFacts, target domain.CompilerTarget) (*Artifact, *resolver.ResolvedPolicySnapshot, error) {
	return s.buildArtifactPipeline(ctx, facts, target, artifactPipelineConfig{})
}

func (s *Service) buildArtifactPipeline(ctx context.Context, facts *domain.ConsistentFacts, target domain.CompilerTarget, cfg artifactPipelineConfig) (*Artifact, *resolver.ResolvedPolicySnapshot, error) {
	if !isValidTarget(target) {
		return nil, nil, domain.NewValidationError("unsupported_target", fmt.Sprintf("unsupported compiler target: %s", target))
	}
	if facts == nil || facts.Revision == nil {
		return nil, nil, domain.NewConflictError("no_active_revision", "cannot resolve policy without an active configuration revision")
	}

	if err := validateFactsChains(facts, target); err != nil {
		return nil, nil, err
	}

	input, err := s.resolveInputFromFacts(ctx, facts, target)
	if err != nil {
		return nil, nil, err
	}

	snapshot, err := s.resolver.Resolve(ctx, *input)
	if err != nil {
		return nil, nil, err
	}
	snapshot, err = publicationDiagnosticSnapshot(snapshot, target)
	if err != nil {
		return nil, nil, err
	}

	counts := snapshot.FilterCounts
	if counts != nil && counts.AdmittedTotal > 0 {
		noFinalExportNodes := input.GlobalFilter != nil && !input.GlobalFilter.IsEmpty() && counts.GlobalFilteredTotal == 0 && len(snapshot.Nodes) == 0 && !hasRoutedEmptyPass(snapshot, target)
		groupEmpty := false
		if !noFinalExportNodes && counts.GroupFilteredTotal == 0 && target == domain.TargetMihomo {
			for _, group := range input.Groups {
				hasFilter := false
				for _, source := range group.Sources {
					if source.FilterSpec != nil && !source.FilterSpec.IsEmpty() {
						hasFilter = true
						break
					}
				}
				resolvedPass := false
				for _, resolved := range snapshot.Groups {
					if resolved.ID == group.ID && resolved.UsesEmptyPass() {
						resolvedPass = true
						break
					}
				}
				if count := counts.GroupCounts[group.ID]; hasFilter && count.Candidate > 0 && count.Excluded > 0 && !resolvedPass {
					groupEmpty = true
					break
				}
			}
		}
		if noFinalExportNodes || groupEmpty {
			snapshot.Diagnostics = append(snapshot.Diagnostics, resolver.Diagnostic{
				Severity: resolver.DiagnosticSeverityError,
				Code:     "filtered_nodes_empty",
				Message:  "configured node filters left no exportable nodes; check probe observations, freshness and filter conditions",
			})
		}
	}

	if len(snapshot.Nodes) == 0 && !hasRoutedEmptyPass(snapshot, target) {
		hasEmptyDiag := false
		for _, d := range snapshot.Diagnostics {
			if d.Code == "filtered_nodes_empty" {
				hasEmptyDiag = true
				break
			}
		}
		if !hasEmptyDiag {
			snapshot.Diagnostics = append(snapshot.Diagnostics, resolver.Diagnostic{
				Severity: resolver.DiagnosticSeverityError,
				Code:     "filtered_nodes_empty",
				Message:  "configured node filters left no exportable nodes; check probe observations, freshness and filter conditions",
			})
		}
	}

	snapshot, err = publicationDiagnosticSnapshot(snapshot, target)
	if err != nil {
		return nil, snapshot, err
	}
	snapshot, excludedNodes, err := projectExportSnapshot(snapshot, target)
	projectionErr := err
	snapshot, err = publicationDiagnosticSnapshot(snapshot, target)
	if err != nil {
		return nil, snapshot, err
	}
	if projectionErr != nil {
		if de, ok := domain.AsDomainError(projectionErr); ok && de.Code == "filtered_nodes_empty" {
			preflight := s.evaluatePreflightFromSnapshot(ctx, snapshot, target, facts.ActiveRiskPolicy, facts.RiskObservations, facts.AsOf)
			return nil, snapshot, newPreflightError(preflight)
		}
		return nil, snapshot, projectionErr
	}
	if cfg.pruneUnavailableOptionalGroups && target == domain.TargetMihomo {
		prunedSnap, pErr := prunePublicationOptionalGroups(snapshot)
		if pErr != nil {
			return nil, snapshot, pErr
		}
		snapshot = prunedSnap
	}

	hasFilteredNodesEmpty := false
	for _, diagnostic := range snapshot.Diagnostics {
		if diagnostic.Code == "filtered_nodes_empty" {
			hasFilteredNodesEmpty = true
			break
		}
	}

	snapshot, err = publicationDiagnosticSnapshot(snapshot, target)
	if err != nil {
		return nil, snapshot, err
	}
	preflight := s.evaluatePreflightFromSnapshot(ctx, snapshot, target, facts.ActiveRiskPolicy, facts.RiskObservations, facts.AsOf)
	diags := publicationCapabilityDiagnostics(snapshot, target)

	// A built-in destination is an intentional route, not an empty user-group
	// selection. A valid built-in policy compiles normally.
	hasBuiltinRoutingRule := false
	routedUserGroups := make(map[string]bool)
	for _, r := range snapshot.Rules {
		if r.TargetGroupID != "" {
			routedUserGroups[r.TargetGroupID] = true
			continue
		}
		switch strings.ToUpper(strings.TrimSpace(r.TargetGroupName)) {
		case "DIRECT", "REJECT", "REJECT-DROP", "PASS", "COMPATIBLE":
			hasBuiltinRoutingRule = true
		}
	}

	absentRoutingMihomo := (target == domain.TargetMihomo) && (!hasBuiltinRoutingRule && len(routedUserGroups) == 0)

	// Check if normal compilation succeeds. Only valid policies without empty-group
	// or capability errors compile normally; absent routing for Mihomo (no effective
	// routed or builtin routes) is reported as an error.
	if !hasFilteredNodesEmpty && !absentRoutingMihomo && len(diags) == 0 && preflight.Allowed {
		compileRes, err := compiler.Compile(ctx, snapshot, target)
		if err != nil {
			var capErr *compiler.CapabilityError
			if errors.As(err, &capErr) {
				return nil, snapshot, domain.NewValidationError("unsupported_target_capability", capErr.Error())
			}
			return nil, snapshot, err
		}
		if err := ValidatePublicationContent(compileRes.Content, target); err != nil {
			return nil, snapshot, err
		}
		if excludedNodes == nil {
			excludedNodes = []domain.ManifestExcludedNode{}
		}
		return &Artifact{
			Target:         target,
			Content:        compileRes.Content,
			ContentType:    compileRes.ContentType,
			Filename:       compileRes.Filename,
			ContentDigest:  compileRes.ContentDigest,
			SnapshotDigest: compileRes.SnapshotDigest,
			UserInfo:       facts.PrimaryUserInfo,
			ExcludedNodes:  excludedNodes,
			Manifest:       manifestForArtifact(target, snapshot, excludedNodes),
		}, snapshot, nil
	}

	// A failed normal export must not be replaced with an invented subscription.
	// Preserve risk and resolver diagnostics, and report capability errors directly.
	hasRiskBlocker := false
	for _, diagnostic := range preflight.Diagnostics {
		if diagnostic.Code == "risk_blocked" || diagnostic.Code == "risk_review" || diagnostic.Code == "risk_unknown" {
			hasRiskBlocker = true
			break
		}
	}
	if !hasFilteredNodesEmpty && !hasRiskBlocker && len(diags) > 0 {
		code, message := capabilityDiagnosticSummary(diags)
		return nil, snapshot, &CapabilityValidationError{
			Code:        code,
			Message:     message,
			Diagnostics: diags,
		}
	}
	if len(diags) > 0 {
		preflight.Allowed = false
		for _, diagnostic := range diags {
			preflight.Diagnostics = append(preflight.Diagnostics, PreflightDiagnostic{
				Severity: resolver.DiagnosticSeverityError,
				Code:     diagnostic.Code,
				Message:  diagnostic.Message,
				Target:   diagnostic.Target,
			})
		}
	}
	if absentRoutingMihomo && preflight.Allowed {
		preflight.Allowed = false
		preflight.Diagnostics = append(preflight.Diagnostics, PreflightDiagnostic{
			Severity: resolver.DiagnosticSeverityError,
			Code:     "no_effective_routing",
			Message:  "no effective policy rules or proxy groups configured",
		})
	}
	return nil, snapshot, newPreflightError(preflight)
}

func (s *Service) evaluatePreflightFromSnapshot(ctx context.Context, snapshot *resolver.ResolvedPolicySnapshot, target domain.CompilerTarget, activePolicy *domain.RiskPolicyRevision, observations []domain.IPRiskObservation, asOf time.Time) PreflightResult {
	result := PreflightResult{Allowed: true, Diagnostics: make([]PreflightDiagnostic, 0)}
	if snapshot == nil {
		return result
	}
	result.SnapshotDigest = snapshot.SnapshotDigest
	if activePolicy != nil {
		result.PolicyRevision = activePolicy.RevisionID
	}

	seen := make(map[string]struct{})
	addDiagnostic := func(d PreflightDiagnostic) {
		key := d.Code + ":" + d.Target
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		result.Diagnostics = append(result.Diagnostics, d)
	}

	// 1. Inspect existing snapshot diagnostics
	for _, diagnostic := range snapshot.Diagnostics {
		if target != domain.TargetMihomo && diagnostic.Code != "filtered_nodes_empty" {
			if diagnostic.Code != "risk_blocked" && diagnostic.Code != "risk_review" && diagnostic.Code != "risk_unknown" {
				continue
			}
		}
		if diagnostic.Code == "risk_blocked" || diagnostic.Code == "risk_review" || diagnostic.Code == "risk_unknown" || diagnostic.Severity == resolver.DiagnosticSeverityError || diagnostic.Code == "empty_routed_group" || diagnostic.Code == "required_nonempty" {
			result.Allowed = false
			addDiagnostic(PreflightDiagnostic{
				Severity: diagnostic.Severity,
				Code:     diagnostic.Code,
				Message:  diagnostic.Message,
				Target:   diagnostic.Target,
			})
		}
	}

	if target == domain.TargetMihomo {
		capDiags := publicationCapabilityDiagnostics(snapshot, target)
		for _, cd := range capDiags {
			result.Allowed = false
			addDiagnostic(PreflightDiagnostic{
				Severity: resolver.DiagnosticSeverityError,
				Code:     cd.Code,
				Message:  cd.Message,
				Target:   cd.Target,
			})
		}
	}

	// 2. Perform real-time risk recomputation over snapshot members using in-memory observations
	if s.ipriskSvc != nil && activePolicy != nil && activePolicy.Active {
		nodeIDSet := make(map[string]struct{})
		for _, n := range snapshot.Nodes {
			nodeIDSet[n.LogicalID] = struct{}{}
		}
		if target == domain.TargetMihomo {
			for _, g := range snapshot.Groups {
				for _, nid := range g.NodeLogicalIDs {
					nodeIDSet[nid] = struct{}{}
				}
				for _, nid := range g.AllNodeLogicalIDs {
					nodeIDSet[nid] = struct{}{}
				}
			}
		}

		nodeIDs := make([]string, 0, len(nodeIDSet))
		for nid := range nodeIDSet {
			if domain.IsValidLogicalID(nid) {
				nodeIDs = append(nodeIDs, nid)
			}
		}
		sort.Strings(nodeIDs)

		if len(nodeIDs) > 0 {
			riskObs := observations
			if riskObs == nil {
				riskObs = []domain.IPRiskObservation{}
			}
			batchRes, err := s.ipriskSvc.EvaluateBatch(ctx, iprisk.EvaluateBatchInput{
				NodeLogicalIDs:           nodeIDs,
				Policy:                   &activePolicy.RiskPolicy,
				PolicyRevisionID:         activePolicy.RevisionID,
				EvaluatedAt:              asOf,
				Observations:             riskObs,
				DisableObservationLookup: true,
			})
			if err == nil && batchRes != nil {
				reviewAction := activePolicy.EffectiveReviewAction()
				unknownAction := activePolicy.EffectiveUnknownAction()

				for _, decision := range batchRes.Decisions {
					switch decision.Decision {
					case domain.RiskActionBlock:
						result.Allowed = false
						addDiagnostic(PreflightDiagnostic{
							Severity: resolver.DiagnosticSeverityError,
							Code:     "risk_blocked",
							Message:  fmt.Sprintf("node %s was blocked by risk policy: %s", decision.NodeLogicalID, decision.ReasonCode),
							Target:   decision.NodeLogicalID,
						})
					case domain.RiskActionReview:
						if reviewAction != domain.RiskActionAllow {
							result.Allowed = false
							addDiagnostic(PreflightDiagnostic{
								Severity: resolver.DiagnosticSeverityWarning,
								Code:     "risk_review",
								Message:  fmt.Sprintf("node %s requires risk review and cannot be published: %s", decision.NodeLogicalID, decision.ReasonCode),
								Target:   decision.NodeLogicalID,
							})
						}
					case domain.RiskActionUnknown:
						if unknownAction != domain.RiskActionAllow {
							result.Allowed = false
							addDiagnostic(PreflightDiagnostic{
								Severity: resolver.DiagnosticSeverityWarning,
								Code:     "risk_unknown",
								Message:  fmt.Sprintf("node %s has unknown risk and cannot be published: %s", decision.NodeLogicalID, decision.ReasonCode),
								Target:   decision.NodeLogicalID,
							})
						}
					}
				}
			}
		}
	}

	return publicationPreflightResult(snapshot, target, result)
}

// GenerateTargetArtifact coordinates the dynamic on-request compilation of consistent facts for a given compiler target.
func (s *Service) GenerateTargetArtifact(ctx context.Context, target domain.CompilerTarget) (*Artifact, error) {
	if s.factsLoader == nil {
		return nil, domain.NewInternalError("missing_loader", "consistent facts loader not configured")
	}

	if s.concurrencySem != nil {
		select {
		case s.concurrencySem <- struct{}{}:
			defer func() { <-s.concurrencySem }()
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
			return nil, ErrRateLimitExceeded
		}
	}

	facts, err := s.factsLoader.LoadConsistentFacts(ctx, "", target, domain.NowUTC())
	if err != nil {
		return nil, err
	}

	artifact, _, err := s.BuildCurrentArtifact(ctx, facts, target)
	if err != nil {
		return nil, err
	}
	return artifact, nil
}

// GenerateLiveArtifact coordinates the end-to-end generation of an authorized client subscription export.
func (s *Service) GenerateLiveArtifact(ctx context.Context, linkID string, token string) (*Artifact, error) {
	if s.subLinkRepo == nil {
		return nil, domain.NewInternalError("missing_repository", "subscription link repository not configured")
	}
	if s.factsLoader == nil {
		return nil, domain.NewInternalError("missing_loader", "consistent facts loader not configured")
	}

	// Bounded concurrency check
	select {
	case s.concurrencySem <- struct{}{}:
		defer func() { <-s.concurrencySem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
		return nil, ErrRateLimitExceeded
	}

	link, err := s.subLinkRepo.GetByID(ctx, linkID)
	if err != nil {
		return nil, ErrLinkNotFound
	}
	if !link.IsActive() {
		return nil, ErrLinkRevoked
	}
	if subtle.ConstantTimeCompare([]byte(link.TokenHash), []byte(hashToken(token))) != 1 {
		return nil, ErrUnauthorized
	}

	facts, err := s.factsLoader.LoadConsistentFacts(ctx, "", link.Target, domain.NowUTC())
	if err != nil {
		return nil, err
	}

	artifact, _, err := s.BuildCurrentArtifact(ctx, facts, link.Target)
	if err != nil {
		return nil, err
	}
	artifact.PublicationID = link.ID
	return artifact, nil
}

// CheckSubscriptionLink performs real-time diagnostic evaluation of a link without persistent side-effects.
func (s *Service) CheckSubscriptionLink(ctx context.Context, id string) (*CheckSubscriptionLinkResult, error) {
	if s.subLinkRepo == nil {
		return nil, domain.NewInternalError("missing_repository", "subscription link repository not configured")
	}
	if s.factsLoader == nil {
		return nil, domain.NewInternalError("missing_loader", "consistent facts loader not configured")
	}

	// Bounded concurrency check
	select {
	case s.concurrencySem <- struct{}{}:
		defer func() { <-s.concurrencySem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
		return nil, ErrRateLimitExceeded
	}

	link, err := s.subLinkRepo.GetByID(ctx, id)
	if err != nil {
		return nil, ErrLinkNotFound
	}
	if !link.IsActive() {
		return nil, ErrLinkRevoked
	}

	facts, err := s.factsLoader.LoadConsistentFacts(ctx, "", link.Target, domain.NowUTC())
	if err != nil {
		return nil, err
	}

	artifact, snapshot, err := s.BuildCurrentArtifact(ctx, facts, link.Target)
	if err == nil {
		var diags []PreflightDiagnostic
		if snapshot != nil {
			for _, d := range snapshot.Diagnostics {
				if d.Severity == resolver.DiagnosticSeverityWarning || d.Severity == resolver.DiagnosticSeverityInfo {
					diags = append(diags, PreflightDiagnostic{
						Severity: d.Severity,
						Code:     d.Code,
						Message:  d.Message,
						Target:   d.Target,
					})
				}
			}
		}
		return &CheckSubscriptionLinkResult{
			ID:            link.ID,
			Target:        link.Target,
			Allowed:       true,
			Diagnostics:   diags,
			AsOf:          facts.AsOf.Format(time.RFC3339Nano),
			ContentDigest: artifact.ContentDigest,
			NodeCount:     len(snapshot.Nodes),
			Message:       "Configuration generated successfully",
		}, nil
	}

	var pfErr *PreflightError
	if errors.As(err, &pfErr) {
		nodeCount := 0
		if snapshot != nil {
			nodeCount = len(snapshot.Nodes)
		}
		return &CheckSubscriptionLinkResult{
			ID:          link.ID,
			Target:      link.Target,
			Allowed:     false,
			Diagnostics: pfErr.Result.Diagnostics,
			AsOf:        facts.AsOf.Format(time.RFC3339Nano),
			NodeCount:   nodeCount,
			Message:     "Configuration blocked by preflight checks",
		}, nil
	}

	var capErr *CapabilityValidationError
	if errors.As(err, &capErr) {
		var diags []PreflightDiagnostic
		for _, cd := range capErr.Diagnostics {
			diags = append(diags, PreflightDiagnostic{
				Severity: resolver.DiagnosticSeverityError,
				Code:     cd.Code,
				Message:  cd.Message,
				Target:   cd.Target,
			})
		}
		nodeCount := 0
		if snapshot != nil {
			nodeCount = len(snapshot.Nodes)
		}
		return &CheckSubscriptionLinkResult{
			ID:          link.ID,
			Target:      link.Target,
			Allowed:     false,
			Diagnostics: diags,
			AsOf:        facts.AsOf.Format(time.RFC3339Nano),
			NodeCount:   nodeCount,
			Message:     capErr.Message,
		}, nil
	}

	var de *domain.DomainError
	if errors.As(err, &de) {
		nodeCount := 0
		if snapshot != nil {
			nodeCount = len(snapshot.Nodes)
		}
		return &CheckSubscriptionLinkResult{
			ID:      link.ID,
			Target:  link.Target,
			Allowed: false,
			Diagnostics: []PreflightDiagnostic{{
				Severity: resolver.DiagnosticSeverityError,
				Code:     de.Code,
				Message:  de.Message,
			}},
			AsOf:      facts.AsOf.Format(time.RFC3339Nano),
			NodeCount: nodeCount,
			Message:   de.Message,
		}, nil
	}

	return nil, err
}

// ListSubscriptionLinks lists all registered subscription links.
func (s *Service) ListSubscriptionLinks(ctx context.Context) ([]domain.SubscriptionLink, error) {
	if s.subLinkRepo == nil {
		return nil, domain.NewInternalError("missing_repository", "subscription link repository not configured")
	}
	return s.subLinkRepo.List(ctx)
}

// CreateSubscriptionLink creates a new link or idempotently returns the existing active default link for target.
func (s *Service) CreateSubscriptionLink(ctx context.Context, cmd CreateSubscriptionLinkCommand) (*domain.SubscriptionLink, error) {
	if !isValidTarget(cmd.Target) {
		return nil, domain.NewValidationError("unsupported_target", fmt.Sprintf("unsupported compiler target: %s", cmd.Target))
	}
	if s.subLinkRepo == nil {
		return nil, domain.NewInternalError("missing_repository", "subscription link repository not configured")
	}

	if cmd.IsDefault {
		existing, err := s.subLinkRepo.GetDefaultByTarget(ctx, cmd.Target)
		if err == nil && existing != nil && existing.IsActive() {
			return existing, nil
		}
	}

	rawToken, tokenHash, err := generateSubscriptionToken()
	if err != nil {
		return nil, err
	}

	link := &domain.SubscriptionLink{
		ID:        domain.MustNewUUIDv7(),
		Label:     strings.TrimSpace(cmd.Label),
		Target:    cmd.Target,
		Token:     rawToken,
		TokenHash: tokenHash,
		State:     domain.SubscriptionLinkStateActive,
		IsDefault: cmd.IsDefault,
		CreatedAt: domain.NowUTC(),
		UpdatedAt: domain.NowUTC(),
	}

	if err := s.subLinkRepo.Create(ctx, link); err != nil {
		return nil, err
	}

	s.recordAudit(ctx, cmd.ActorKind, cmd.RequestID, "subscription_link.create", domain.AuditResultSuccess,
		fmt.Sprintf("created subscription link %s for target %s (default: %v)", link.ID, link.Target, link.IsDefault))

	return link, nil
}

// GetSubscriptionLink returns a single subscription link by ID.
func (s *Service) GetSubscriptionLink(ctx context.Context, id string) (*domain.SubscriptionLink, error) {
	if s.subLinkRepo == nil {
		return nil, domain.NewInternalError("missing_repository", "subscription link repository not configured")
	}
	return s.subLinkRepo.GetByID(ctx, id)
}

// RotateSubscriptionLinkToken replaces the credentials of an active link with new values.
func (s *Service) RotateSubscriptionLinkToken(ctx context.Context, id string, actorKind domain.ActorKind, requestID string) (*domain.SubscriptionLink, error) {
	if s.subLinkRepo == nil {
		return nil, domain.NewInternalError("missing_repository", "subscription link repository not configured")
	}
	link, err := s.subLinkRepo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !link.IsActive() {
		return nil, ErrLinkRevoked
	}
	rawToken, tokenHash, err := generateSubscriptionToken()
	if err != nil {
		return nil, err
	}
	now := domain.NowUTC()
	if err := s.subLinkRepo.RotateToken(ctx, id, rawToken, tokenHash, now); err != nil {
		return nil, err
	}
	link.Token = rawToken
	link.TokenHash = tokenHash
	link.UpdatedAt = now

	s.recordAudit(ctx, actorKind, requestID, "subscription_link.rotate", domain.AuditResultSuccess,
		fmt.Sprintf("rotated token for subscription link %s", link.ID))

	return link, nil
}

// RevokeSubscriptionLink marks an active link as revoked.
func (s *Service) RevokeSubscriptionLink(ctx context.Context, id string, actorKind domain.ActorKind, requestID string) error {
	if s.subLinkRepo == nil {
		return domain.NewInternalError("missing_repository", "subscription link repository not configured")
	}
	link, err := s.subLinkRepo.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if link.State == domain.SubscriptionLinkStateRevoked {
		return nil
	}
	now := domain.NowUTC()
	if err := s.subLinkRepo.Revoke(ctx, id, now); err != nil {
		return err
	}

	s.recordAudit(ctx, actorKind, requestID, "subscription_link.revoke", domain.AuditResultSuccess,
		fmt.Sprintf("revoked subscription link %s", id))

	return nil
}

// UpdateSubscriptionLinkLabel updates the label of a subscription link.
func (s *Service) UpdateSubscriptionLinkLabel(ctx context.Context, id, label string) error {
	if s.subLinkRepo == nil {
		return domain.NewInternalError("missing_repository", "subscription link repository not configured")
	}
	return s.subLinkRepo.UpdateLabel(ctx, id, label, domain.NowUTC())
}

func dnsConfigFromSettings(s *domain.DNSSettings) (resolver.DNSConfig, error) {
	if s == nil {
		def := domain.DefaultDNSSettings()
		s = &def
	}
	ordered, err := domain.NormalizeDNSSettings(s.Enabled, s.RawYAML)
	if err != nil {
		return resolver.DNSConfig{}, err
	}
	return resolver.DNSConfig{
		Enabled: s.Enabled,
		RawYAML: ordered,
	}, nil
}
