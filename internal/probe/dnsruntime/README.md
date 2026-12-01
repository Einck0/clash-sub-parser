# Isolated probe DNS runtime (first slice)

This package is an **unwired implementation slice**, not yet the application's
manual/periodic probe runner. `cmd/csp` dispatches `__probe-dns-worker` before
normal commands, database startup and HTTP serving. No full Mihomo Apply or
geodata download is used. The dependency remains Mihomo v1.19.32.

## Ownership and interfaces

- Compile `dnsplan.Plan`, then `Start(ctx, plan, LaunchOptions)` starts this same
  Linux executable with inherited FD 3 and a private mode-0700 UDS directory.
  Init/Ready precedes `Acquire()` of a run `Lease`.
- `Lease.OpenSession(ctx, node)` parses the existing Mihomo node mapping in the
  child. `Session` implements `mihomo.ProxyOutbound`, so the parent retains its
  existing HTTP client, profile and response-body budgets. Target domains cross
  IPC unchanged and are sent to the proxy, not management DNS. Protocol-specific
  L3 target resolution remains a separate Mihomo behavior.
- `Retire()` denies new leases but existing leases can open later-stage sessions.
  Zero leases on a retiring generation closes/reaps it. `Close()` closes control
  for normal EOF shutdown, then kills only if the child exceeds its exit budget.
  A canceled control RPC returns promptly without changing channel deadlines;
  the generation consumes its full reply and closes any late-created session
  before the next RPC. Genuine framing/I/O failure still invalidates the worker.
  Each pending/live/closing session retains one of 64 generation-owned slots.
  `Session.Close` closes local streams promptly and schedules exactly one cleanup;
  it does not abandon cleanup after a caller admission timeout. Its slot and
  parent bookkeeping remain owned until the Close response is consumed or the
  generation exits, including an Open that returns after its lease has closed.
  This bounds outstanding cleanup instead of building an unbounded retry queue.
  Session/stream Close, pending-Dial cancellation, read/write
  deadlines and half-close have distinct ownership; a successful Dial survives
  cancellation of its caller's completed dial context.
- Child crash/EOF invalidates the generation. Parent EOF and Linux parent-death
  signal terminate the child. Production child stdout/stderr are discarded and
  IPC errors use bounded codes rather than raw node, resolver, certificate or body
  data. Native tests instead install package-private bounded capture/exit observers;
  race signatures are detected even after truncation, and unexpected child exit
  fails the parent test. No captured plaintext is printed.
- The later application integration must own a maximum-two-generation manager,
  saved/latest revision coalescing, worker restarts, and shutdown of all leases.
  `Start` alone is a generation primitive and does not impose a global process
  count. It must not be called per node.

## Management-DNS boundary

Each core nameserver gets a gateway adapter. Bootstrap is IP-only; hostname
upstreams are resolved once through bootstrap, **all** answers validated and
pinned per generation. TCP and UDP/WriteTo cannot change destination afterward.
Default public egress excludes private, loopback, link-local, metadata, reserved
and multicast destinations. A trusted deployment may grant exact DNS IP:port
exceptions. System snapshots grant only exact IP:53 and only to compiled system
entries. Neither exception is user-editable DNS YAML. Node egress continues to
use the existing node/protocol security semantics; this is not a general process
network sandbox.

Mihomo's native DoH reader is unbounded before DNS decoding. A narrow in-memory
DNS-over-TCP bridge therefore replaces **only the DoH HTTP exchange**: no listening
bridge port, no redirects/environment proxy, verified TLS, fixed gateway pins,
8 KiB response headers, 65,535-byte DNS response limit before Unpack, question/ID
validation, 5-second exchange budget and no automatic decompression. Native
Mihomo resolver caches, group policy and HTTPS65/ECH extraction are retained;
UDP/TCP/DoT use native core transports. H3/DoQ are unsupported, not downgraded.
This does not claim the core native DoH protocol engine itself is unchanged.

Bounds include 512 KiB IPC frames, 64 sessions, 128 active IPC stream handlers,
64 DNS sockets/bridge exchanges, 30-second pending dials and bounded DNS caches.
These are not a hard process-RSS sandbox. Current implementation uses the first
validated pin for a DNS endpoint; it does not retry another resolver group on
failure. Full policy/hosts/fallback projection and detailed DNS/ECH evidence are
still follow-up work (see `../dnsplan/README.md`).

## Cloud evidence

Existing Actions runs the native suite, focused `-race` checks, and after building
`bin/csp-linux-amd64` runs `TestWorker*` with `CSP_DNS_TEST_BINARY` set to that same
binary under a non-root user. Fixtures use controlled loopback DNS/proxy peers,
synthetic identity/credentials and explicitly granted endpoint exceptions, never
production data or external DNS. Coverage includes UDP/TCP/DoT/HTTPS, real dynamic
ECH TLS + VLESS + HTTP, remote target preservation, generation isolation,
retiring leases, cancellation, stream lifecycle, crash/EOF and oversized DoH.
`TestDoHDecodeInputHardLimit` additionally counts the exact pre-decode reader bound.
`TestWorkerDiagnosticsOracle` verifies that controlled child detector-format output
and an abnormal child exit each make an isolated parent helper fail. The ordinary
oracle test expects those failures and passes only when the correct safe verdict
is observed; the helper is skipped outside that controlled invocation.

The source tree and test definitions alone are not PASS evidence. No local CSP
compilation/tests are permitted; cloud job output and later same-SHA isolated
acceptance decide readiness.
