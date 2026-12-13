package dnsruntime

import (
	"errors"
	"math"
	"net/netip"

	"clash-sub-parser/internal/probe/dnsplan"
	"clash-sub-parser/internal/probe/queue"
)

// These are complete sequential HTTP chains, not simultaneous subtask limits:
// baseline1, geo1, Netflix4, YouTube1, Disney4 (including web fallback),
// OpenAI4 (three entries + trace), Claude1, Gemini1, Antigravity1, speed1,
// risk2 (identity + page). Closing an idle connection can overlap its successor
// in the worker; reserve two streams per exchange rather than throttling kinds.
const probeExchangesPerNode = 1 + 1 + 4 + 1 + 4 + 4 + 1 + 1 + 1 + 1 + 2
const StreamsPerNode = 2 * probeExchangesPerNode
const maxSessions = queue.DefaultConcurrency // default-capacity native fixtures

// ResourceCapacity is a fault-containment envelope, not a DNS throughput quota.
// Resolver cache/singleflight background tails are measured separately in CI.
type ResourceCapacity struct {
	Nodes, Streams, QueryWidth, Bootstrap, IdleDoT, Gateway int
}

func resourceCapacity(nodes int, p dnsplan.Plan) (ResourceCapacity, error) {
	if p.Version != dnsplan.Version || p.Status.State != "ready" {
		return ResourceCapacity{}, errors.New("dns_plan_not_ready")
	}
	if nodes < queue.MinConcurrency || nodes > queue.MaxConcurrency {
		return ResourceCapacity{}, errors.New("invalid_node_capacity")
	}
	c := ResourceCapacity{Nodes: nodes, Streams: nodes * StreamsPerNode}
	// Weight counts gateway reservations, not file descriptors: UDP truncation
	// can overlap UDP+TCP; DoH owns a pipe bridge+HTTP socket; DoT owns one socket.
	weight := func(es []dnsplan.Endpoint) (int, error) {
		n := 0
		for _, e := range es {
			w := 1
			switch e.Scheme {
			case "udp", "http", "https":
				w = 2
			case "tcp", "tls":
			default:
				return 0, errors.New("invalid_dns_transport")
			}
			if n > math.MaxInt-w {
				return 0, errors.New("dns_capacity_overflow")
			}
			n += w
		}
		return n, nil
	}
	groups := [][]dnsplan.Endpoint{p.Main, nil, p.Fallback, p.Direct, p.Bootstrap}
	if p.Dedicated {
		groups[1] = p.Node
	}
	for _, policy := range p.Policy {
		groups = append(groups, policy.Servers)
	}
	for _, policy := range p.NodePolicy {
		groups = append(groups, policy.Servers)
	}
	var endpoints, bootstrapNames, main, fallback int
	for i, es := range groups {
		w, err := weight(es)
		if err != nil {
			return c, err
		}
		if w > c.QueryWidth {
			c.QueryWidth = w
		}
		if i == 0 {
			main = w
		}
		if i == 2 {
			fallback = w
		}
		for _, e := range es {
			if endpoints == math.MaxInt {
				return c, errors.New("dns_capacity_overflow")
			}
			endpoints++
			if e.Scheme == "tls" {
				if c.IdleDoT > math.MaxInt-8 {
					return c, errors.New("dns_capacity_overflow")
				}
				c.IdleDoT += 8
			}
			if _, err := netip.ParseAddr(e.Host); err != nil {
				bootstrapNames++
			}
		}
	}
	if main > math.MaxInt-fallback {
		return c, errors.New("dns_capacity_overflow")
	}
	// Non-lazy fallback overlaps main; using the sum for lazy mode is conservative.
	if main+fallback > c.QueryWidth {
		c.QueryWidth = main + fallback
	}
	if c.QueryWidth == 0 || endpoints == 0 {
		return c, errors.New("dns_plan_not_ready")
	}
	multiply := func(a, b int) (int, error) {
		if a != 0 && b > math.MaxInt/a {
			return 0, errors.New("dns_capacity_overflow")
		}
		return a * b, nil
	}
	bootWeight, err := weight(p.Bootstrap)
	if err != nil {
		return c, err
	}
	b, err := multiply(bootstrapNames, 2)
	if err != nil {
		return c, err
	}
	c.Bootstrap, err = multiply(b, bootWeight)
	if err != nil {
		return c, err
	}
	q, err := multiply(c.Streams, 3)
	if err != nil {
		return c, err
	} // A + AAAA + HTTPS65
	live, err := multiply(q, c.QueryWidth)
	if err != nil {
		return c, err
	}
	if c.Bootstrap > live {
		live = c.Bootstrap
	}
	if live > math.MaxInt-c.IdleDoT {
		return c, errors.New("dns_capacity_overflow")
	}
	c.Gateway = live + c.IdleDoT
	return c, nil
}
