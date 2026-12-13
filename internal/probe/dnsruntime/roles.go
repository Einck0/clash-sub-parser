package dnsruntime

import (
	"context"
	"errors"
	"net/netip"

	R "github.com/metacubex/mihomo/component/resolver"
	MD "github.com/miekg/dns"
)

// A dedicated plan selects node/ECH DNS, not main/direct target DNS. Keep the
// other globals non-nil and valid in the core's terminology so no missing role
// falls through to SystemResolver. Literal IPs need no resolver role at all.
type unavailableResolver struct{}

func (unavailableResolver) denied(ctx context.Context, method string) error {
	return recordLookup(ctx, "target_address", method, "dns_role_unavailable", errors.New("dns_role_unavailable"))
}
func (r unavailableResolver) LookupIP(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{ip.Unmap()}, nil
	}
	return nil, r.denied(ctx, "lookup_ip")
}
func (r unavailableResolver) LookupIPv4(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip = ip.Unmap(); ip.Is4() {
			return []netip.Addr{ip}, nil
		}
		return nil, R.ErrIPVersion
	}
	return nil, r.denied(ctx, "lookup_ipv4")
}
func (r unavailableResolver) LookupIPv6(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Is6() && !ip.Is4In6() {
			return []netip.Addr{ip}, nil
		}
		return nil, R.ErrIPVersion
	}
	return nil, r.denied(ctx, "lookup_ipv6")
}
func (r unavailableResolver) ResolveECH(ctx context.Context, _ string) ([]byte, error) {
	return nil, r.denied(ctx, "resolve_ech")
}
func (r unavailableResolver) ExchangeContext(ctx context.Context, _ *MD.Msg) (*MD.Msg, error) {
	return nil, r.denied(ctx, "exchange")
}
func (unavailableResolver) Invalid() bool    { return true }
func (unavailableResolver) ClearCache()      {}
func (unavailableResolver) ResetConnection() {}

var _ R.Resolver = unavailableResolver{}
