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

The first worker slice projects UDP, TCP, DoT and ordinary HTTP(S) DoH; IPv6 and
bounded cache settings are represented. All nonempty nameserver policies
(including plain-domain proxy policies), H3/DoQ, endpoint suffixes
(interface/proxy/ECS etc.), geodata/rule policies, management hosts and address
fallback projection are currently explicitly unsupported. URL userinfo is
rejected for every transport. Diagnostic fields use only fixed public paths;
unknown YAML keys are reported as `raw_yaml`, never echoed. Client-only DNS
export settings remain stored/exportable: this
compiler does not mutate or reject saved settings at the repository boundary.
Unsupported plans cannot start a worker. These limits are implementation status,
not a change to the full implementation charter.

Native cloud checks: `go test ./internal/probe/dnsplan` and the worker suite in
`../dnsruntime`; see `.github/workflows/ci.yml`. Do not run CSP compilation/tests
on the server host or its local Docker.
