# Probe management-DNS plans

`Compile(DNSSettings, Options)` is a pure projection, not a DNS query and not a
full Mihomo configuration apply. `Status` is safe for API presentation; `Plan`
contains resolver URLs and must stay private to the worker IPC boundary.

Selection is the enabled saved `proxy-server-nameserver`, otherwise saved
`nameserver`, otherwise the explicit UDP auto group (`223.5.5.5`, `1.1.1.1`).
Unsaved/default settings and the outer disabled switch select auto. Missing
bootstrap uses the same IP auto group; an explicit hostname bootstrap is invalid
rather than recursively resolving itself. With public fallback disabled, auto
is a supplied system-DNS snapshot; without a usable snapshot it is not ready.
This is configuration completion, **not** retry after an explicit resolver fails.

Supported projection is UDP, TCP, DoT and ordinary HTTP(S) DoH; IPv6, bounded
cache settings, plain/wildcard main and dedicated policy, resource-free address
fallback/filter, management hosts and genuine DIRECT resolver settings. Policies
are validated with the fixed core trie and preserve YAML order. Domain
normalization now retains ordered YAML nodes through validate/save/SQLite reads.
Publication snapshots carry that ordered document (`DNSConfig.RawYAML`), not a
map reconstruction; the resolver digest includes it and Mihomo export marshals
the node unchanged. The API `config` map remains a structural UI view, never the
source for executable DNS YAML. Dedicated policy
requires an explicit dedicated group. Without a dedicated group, node/ECH uses
the actual main resolver (including policy/fallback), not a detached copy of its
server list. Fallback does not promise ECH recovery. Since the full core defaults
fallback geoip to CN, fallback requires explicit `fallback-filter.geoip:false`;
geoip/geosite/provider resources are never downloaded or silently substituted.

Hosts aliases are case-folded, cycle/depth-checked and flattened for addresses
only: they do not rewrite TLS SNI, ECH/HTTPS65 or other non-A/AAAA query names.
`use-hosts:false` ignores management hosts. `use-system-hosts:true` requires an
explicit parent snapshot; custom trie matches (including wildcards) always win
before snapshot fallback at every alias hop. Shadowed snapshot entries are
excluded from the effective trie shared by DefaultHosts and resolver wrappers,
so a system exact key cannot outrank a custom wildcard. The worker never reads
live system hosts. `Options` is trusted input.
The application run-start snapshot is still a follow-up consumer.

H3/DoQ, `prefer-h3:true`, geo/provider/rule policies and interface/proxy/ECS
suffixes are unsupported. `#DIRECT` is the only accepted suffix and is stripped
before core routing so the DNS gateway retains control. URL userinfo is rejected
for every transport. `direct-nameserver` only affects true core DIRECT consumers;
ordinary targets remain remote, while WireGuard keeps its actual L3 split (node
DNS through its tunnel when configured; otherwise main resolver).

Diagnostic fields use only fixed public paths; unknown YAML keys are reported as
`raw_yaml`, never echoed. `Evidence()` exposes the safe domain DTO and maps pure
plan readiness to `not_started`, never a fabricated ready generation. Existing
GET/PUT/validate DNS routes add this evidence under `probe`; draft/saved/default
and settings revision remain distinct. Client save/export remain independent of
probe capability; unsupported plans cannot start a worker.

Native cloud checks: `go test ./internal/probe/dnsplan` and the worker suite in
`../dnsruntime`; see `.github/workflows/ci.yml`. Do not run CSP compilation/tests
on the server host or its local Docker.
