package dnsruntime

import (
	"context"
	"net/netip"
	"strings"

	R "github.com/metacubex/mihomo/component/resolver"
	"github.com/metacubex/mihomo/component/trie"
	D "github.com/miekg/dns"
)

// Hosts are compiled/flattened before installation. This decorator fills the
// core outbound resolver role (which does not use the DNS-server middleware),
// without replacing core DNS policy, cache, fallback or HTTPS65 interpretation.
type hostsResolver struct {
	R.Resolver
	hosts *trie.DomainTrie[R.HostValue]
}

func (r *hostsResolver) value(name string) (R.HostValue, bool) {
	n := r.hosts.Search(strings.ToLower(strings.TrimSuffix(name, ".")))
	if n == nil {
		return R.HostValue{}, false
	}
	return n.Data(), true
}
func (r *hostsResolver) lookup(ctx context.Context, host string, family int) ([]netip.Addr, error) {
	if v, ok := r.value(host); ok {
		if v.IsDomain {
			host = v.Domain
		} else {
			var result []netip.Addr
			for _, ip := range v.IPs {
				if family == 0 || family == 4 && ip.Is4() || family == 6 && ip.Is6() {
					result = append(result, ip)
				}
			}
			if len(result) == 0 {
				return nil, R.ErrIPNotFound
			}
			return result, nil
		}
	}
	switch family {
	case 4:
		return r.Resolver.LookupIPv4(ctx, host)
	case 6:
		return r.Resolver.LookupIPv6(ctx, host)
	default:
		return r.Resolver.LookupIP(ctx, host)
	}
}
func (r *hostsResolver) LookupIP(ctx context.Context, host string) ([]netip.Addr, error) {
	return r.lookup(ctx, host, 0)
}
func (r *hostsResolver) LookupIPv4(ctx context.Context, host string) ([]netip.Addr, error) {
	return r.lookup(ctx, host, 4)
}
func (r *hostsResolver) LookupIPv6(ctx context.Context, host string) ([]netip.Addr, error) {
	return r.lookup(ctx, host, 6)
}

// ResolveECH is deliberately inherited unchanged. Hosts aliases only resolve
// addresses; they must not rewrite the ECH identity or its HTTPS policy lookup.
func (r *hostsResolver) ExchangeContext(ctx context.Context, m *D.Msg) (*D.Msg, error) {
	if len(m.Question) != 1 || m.Question[0].Qtype != D.TypeA && m.Question[0].Qtype != D.TypeAAAA {
		return r.Resolver.ExchangeContext(ctx, m)
	}
	q := m.Question[0]
	v, ok := r.value(q.Name)
	if !ok {
		return r.Resolver.ExchangeContext(ctx, m)
	}
	if v.IsDomain {
		query := m.Copy()
		query.Question[0].Name = D.Fqdn(v.Domain)
		answer, err := r.Resolver.ExchangeContext(ctx, query)
		if err != nil || answer == nil {
			return answer, err
		}
		answer = answer.Copy()
		answer.Question = append([]D.Question(nil), m.Question...)
		answer.Answer = append([]D.RR{&D.CNAME{Hdr: D.RR_Header{Name: q.Name, Rrtype: D.TypeCNAME, Class: q.Qclass, Ttl: 60}, Target: D.Fqdn(v.Domain)}}, answer.Answer...)
		return answer, nil
	}
	reply := new(D.Msg)
	reply.SetReply(m)
	for _, ip := range v.IPs {
		header := D.RR_Header{Name: q.Name, Rrtype: q.Qtype, Class: q.Qclass, Ttl: 60}
		if q.Qtype == D.TypeA && ip.Is4() {
			reply.Answer = append(reply.Answer, &D.A{Hdr: header, A: ip.AsSlice()})
		} else if q.Qtype == D.TypeAAAA && ip.Is6() {
			reply.Answer = append(reply.Answer, &D.AAAA{Hdr: header, AAAA: ip.AsSlice()})
		}
	}
	return reply, nil
}
