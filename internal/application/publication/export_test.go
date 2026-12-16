package publication

import (
	"context"
	"time"

	"clash-sub-parser/internal/domain"
)

// NewFixtureService is only compiled into the test binary. It translates the
// older unit fixtures' in-memory repositories to the explicit facts port.
// Production has no repository fallback when a loader is absent.
func NewFixtureService(pub domain.PublicationRepository, audit domain.AuditRepository, opts ...Option) *Service {
	s := NewService(pub, audit, opts...)
	if s.factsLoader == nil {
		s.factsLoader = &repositoryFactsFixture{service: s}
	}
	return s
}

type repositoryFactsFixture struct{ service *Service }

func (f *repositoryFactsFixture) LoadPreviewFacts(ctx context.Context, id string, target domain.CompilerTarget, at time.Time) (*domain.ConsistentFacts, error) {
	return f.load(ctx, id, target, at, true)
}
func (f *repositoryFactsFixture) LoadConsistentFacts(ctx context.Context, id string, target domain.CompilerTarget, at time.Time) (*domain.ConsistentFacts, error) {
	return f.load(ctx, id, target, at, false)
}
func (f *repositoryFactsFixture) load(ctx context.Context, id string, target domain.CompilerTarget, at time.Time, preview bool) (*domain.ConsistentFacts, error) {
	s := f.service
	if s.policyRepo == nil || s.revisionRepo == nil || s.nodeRepo == nil {
		return nil, domain.NewInternalError("missing_loader", "fixture facts dependencies missing")
	}
	var rev *domain.ConfigurationRevision
	var err error
	if id == "" {
		rev, err = s.revisionRepo.GetActive(ctx)
	} else {
		rev, err = s.revisionRepo.GetByID(ctx, id)
	}
	if err != nil {
		return nil, err
	}
	if rev == nil {
		return nil, domain.NewConflictError("no_active_revision", "no active revision")
	}
	facts := &domain.ConsistentFacts{Revision: rev, AsOf: at, GroupSources: map[string][]domain.MemberSource{}, GroupEdges: map[string][]domain.GroupEdge{}, EnabledSubscriptionIDs: map[string]bool{}}
	facts.Nodes, err = s.nodeRepo.ListAll(ctx, domain.NodeFilter{Scope: domain.NodeScopeEnabledSubscriptions, ActiveOnly: true, ExcludeNotices: true})
	if err != nil {
		return nil, err
	}
	facts.AdmissionRules, err = s.policyRepo.ListAdmissionRules(ctx, rev.ID)
	if err != nil {
		return nil, err
	}
	if target == domain.TargetMihomo {
		facts.Groups, err = s.policyRepo.ListGroups(ctx)
		if err != nil {
			return nil, err
		}
		if rev.State != domain.RevisionStateActive {
			if snapshots, ok := s.revisionRepo.(domain.RevisionSnapshotRepository); ok {
				facts.Groups, err = snapshots.GetPolicySnapshot(ctx, rev.ID)
				if err != nil {
					return nil, err
				}
			}
		}
		for _, g := range facts.Groups {
			facts.GroupSources[g.ID] = g.Sources
			facts.GroupEdges[g.ID] = domain.ProjectSourceEdges(g.Sources)
		}
		facts.PolicyRules, err = s.policyRepo.ListPolicyRules(ctx, rev.ID)
		if err != nil {
			return nil, err
		}
	}
	if s.nodeFilterRepo != nil {
		global, err := s.nodeFilterRepo.GetGlobalFilter(ctx)
		if err != nil {
			return nil, domain.NewInternalError("global_filter_unavailable", "fixture global filter unavailable")
		}
		if global != nil {
			facts.GlobalEmptyFallbackPass = global.EmptyFallbackPass
			if !global.Spec.IsEmpty() {
				facts.GlobalFilter = &global.Spec
			}
		}
	}
	if s.dnsRepo != nil {
		facts.DNSSettings, err = s.dnsRepo.Get(ctx)
		if err != nil {
			return nil, domain.NewInternalError("dns_settings_unavailable", "fixture DNS unavailable")
		}
	}
	if s.chainRepo != nil {
		cfg, err := s.chainRepo.Get(ctx)
		if err != nil {
			return nil, err
		}
		if cfg != nil {
			facts.ProxyChainBindings = cfg.Bindings
		}
	}
	for _, b := range facts.ProxyChainBindings {
		if b.TargetType == domain.ProxyChainTargetSubscription && s.chainSubRepo != nil {
			sub, err := s.chainSubRepo.GetByID(ctx, b.TargetID)
			if err == nil && sub != nil {
				facts.EnabledSubscriptionIDs[sub.ID] = sub.Enabled
			}
		}
	}
	sources, observations := filterDependencies(facts.GlobalFilter, facts.GroupFilters, facts.Groups)
	for _, b := range facts.ProxyChainBindings {
		if b.Enabled && b.TargetType == domain.ProxyChainTargetSubscription {
			sources = true
		}
	}
	ids := make([]string, len(facts.Nodes))
	for i, n := range facts.Nodes {
		ids[i] = n.LogicalID
	}
	if (sources || preview) && s.sourceRepo != nil {
		facts.NodeSources, err = s.sourceRepo.ListByNodes(ctx, ids)
		if err != nil {
			return nil, domain.NewInternalError("node_sources_unavailable", "fixture sources unavailable")
		}
	} else if sources {
		return nil, domain.NewInternalError("node_sources_unavailable", "fixture sources missing")
	}
	if (observations || preview) && s.obsRepo != nil {
		facts.LatestObservations, err = s.obsRepo.ListLatestByNodes(ctx, ids, nil)
		if err != nil {
			return nil, domain.NewInternalError("probe_observations_unavailable", "fixture observations unavailable")
		}
	} else if observations {
		return nil, domain.NewInternalError("probe_observations_unavailable", "fixture observations missing")
	}
	return facts, nil
}
