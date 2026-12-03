# Isolated probe DNS runtime

The production manual and periodic runners share one service-owned `Manager`.
`cmd/csp` dispatches `__probe-dns-worker` before normal commands, database startup
and HTTP serving. No full Mihomo Apply or geodata download is used. The dependency
remains Mihomo v1.19.32. Source integration is not cloud/runtime acceptance evidence.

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
  Each pending/live/closing session retains one generation-owned node slot,
  sized by `LaunchOptions.NodeCapacity` (the scheduler capacity, default 50).
  `Session.Close` closes local streams promptly and schedules exactly one cleanup;
  `CloseAndWait` joins its ACK or generation exit. The runner uses the joined form
  before releasing its node slot. Cancelled Open also waits for orphan cleanup;
  it does not abandon cleanup after a caller admission timeout. Its slot and
  parent bookkeeping remain owned until the Close response is consumed or the
  generation exits, including an Open that returns after its lease has closed.
  This bounds outstanding cleanup instead of building an unbounded retry queue.
  Session/stream Close, pending-Dial cancellation, read/write
  deadlines and half-close have distinct ownership; a successful Dial survives
  cancellation of its caller's completed dial context.
- The child stream envelope is `NodeCapacity * StreamsPerNode` (currently 42:
  21 complete fixed HTTP exchanges, including platform fallbacks, times two for
  close/replacement overlap) plus one accepted failure-containment waiter.
  This is not a child scheduling quota: the runner has one lifecycle slot per
  node and no independent child concurrency limits. Full capacity waits for reclamation under the same
  dial budget, peer/session cancellation and independent control loop; it does
  not close a new stream merely because completed HTTP tasks are still releasing
  idle connections. After acquiring capacity, admission checks stream, session
  and worker lifetimes: parent cancellation can release a sibling's slot before
  it reaches every waiting child. Worker shutdown cancels the shared lifetime
  before closing individual sessions. Runner task completion closes only idle HTTP connections,
  retaining the node session and in-flight sibling requests for later stages.
  Private-socket connection and ACK waiting share one dial deadline. Private
  socket/ACK failures are local `control/worker_dial_failed` evidence; explicit
  outbound failures retain their own evidence, and local deadlines/cancellation
  remain deadline/cancellation outcomes.
- Child crash/EOF invalidates the generation. Parent EOF and Linux parent-death
  signal terminate the child. Production child stdout/stderr are discarded and
  IPC errors use bounded codes rather than raw node, resolver, certificate or body
  data. Native tests instead install package-private bounded capture/exit observers;
  race signatures are detected even after truncation, and unexpected child exit
  fails the parent test. No captured plaintext is printed.
- `Manager.Acquire(ctx, SnapshotLoader)` reserves at most two workers, including
  initialization and draining. Identical immutable plan/system/egress snapshots
  share run leases; a run never launches a worker per node. Waiting admission
  rereads the latest saved settings after capacity/build waits, with cancellation
  and caller deadline. Failed initialization has bounded five-second memoization.
  Older leased generations retire without interrupting their later-stage sessions;
  zero run references immediately begin close/reap and free capacity only on exit.
- `SnapshotConfig.Loader(repo)` reads saved DNS plus bounded regular-file system
  snapshots (64 KiB resolv.conf, 1 MiB hosts, bounded record counts). Missing config
  uses the documented public auto fallback; a settings read failure never does.
  Required snapshot read failure is unavailable, not a node transport failure.
  `StatusForPlan` is a read-only overlay for actual matching generation evidence;
  the HTTP owner must install it rather than equating a valid plan with ready.
- Production process configuration accepts `CSP_PROBE_DNS_ALLOWED_ENDPOINTS`
  (comma-separated exact IP:port pairs, at most 32) and
  `CSP_PROBE_DNS_DISABLE_PUBLIC_FALLBACK` (boolean, default false). These are trusted
  deployment controls, not API YAML. With public fallback disabled, auto uses only
  the trusted system nameserver snapshot and fails unavailable if none exists.
- Runner carries the run lease explicitly in each node session. `WithNodeDialer`
  is an explicit fixture/experiment override; absence of a manager fails closed,
  never resumes in-process Mihomo. Shutdown cancels/joins manual and periodic
  producers, drains the scheduler, closes/reaps the manager, then closes the DB.
  Scheduler producer registration also covers cancellation before first Submit.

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

Bounds include 512 KiB IPC frames, scheduler-derived node session capacity,
`NodeCapacity * 42` active IPC stream handlers, 30-second pending dials and bounded
DNS caches. `resourceCapacity` is shared by parent and worker; malformed init is
rejected before resolver installation. Gateway capacity is derived from the
frozen plan as `max(C * 42 * 3 * W, B) + I`: W is the widest selected group
(main+fallback can overlap; alternative policy groups are not summed), B covers
two address questions per hostname endpoint against bootstrap, and I reserves
eight retained connections per installed DoT client. UDP truncation and DoH
bridge+socket each weigh two, TCP/DoT one. A bridge is a net.Pipe, not an OS FD.
Bridge closure cancels its HTTP request; gateway close joins bridge goroutines.
These are lazy failure-containment envelopes, not independent normal subtask
quotas or a hard RSS sandbox. Native Mihomo cache/singleflight refresh/retry can
continue under its own five-second context after an individual stream returns;
session ACK alone does not prove DNS pools/tails are empty. Repeat-wave FD/RSS
samples and final worker reap are separate evidence. C50 remains a candidate
until cloud and the same-SHA deployment resource sample pass. Current
implementation uses the first
validated pin for a DNS endpoint; it does not escape an explicit group on failure.
Explicit main address fallback, fixed-core policy, snapshot hosts and true DIRECT
resolver roles are now projected (see `../dnsplan/README.md`). A missing dedicated
group points node/ECH at the actual main resolver, preserving policy/fallback.
The small hosts decorator covers outbound resolver calls that do not traverse
Mihomo's DNS-server middleware; it does not replace the core cache/DNS engine.
Hosts aliases affect LookupIP/A/AAAA only; ECH/HTTPS65 keeps its original identity
and policy. Plan compilation resolves custom hosts before frozen system fallback
at every hop and omits shadowed system entries from the effective trie used by
both DefaultHosts and the decorator (including wildcard/casefold overlaps).
Attempts carry safe source/revision/generation provenance through existing JSON
persistence. Configuration/admission failures skip items without replacing node
health. Query evidence is separately carried as `dns_query`, never inferred from
that provenance.

## Native resource sample

`TestWorkerNodeCapacityFanoutAndRecycling` uses the same binary worker and owned
DNS/HTTP CONNECT peers: C2 UDP, C50 UDP/DoH and C65 DoT; 65 distinct node plans per
generation, two generations, nine simultaneously held child chains per node and
21 complete exchanges per node. A cold-DNS barrier forces distinct lookups to
overlap (DoH bridge+socket exceeds the former64 boundary). It logs ready/open/
drained `/proc` FD, RSS/high-water and thread observations, verifies joined
session ownership and final process/directory removal. These are worker-resource
fixtures, **not** actual all-detector runner/evidence acceptance. Existing manager,
parent-cancel and shutdown tests cover their individual lifetime contracts; the
combined global-C/all-kinds/two-active-generation scenario remains an integration
consumer responsibility. Compare real cloud samples and the root-owned same-SHA
prebuilt runtime's RLIMIT/cgroup shape before adopting C50.

## Safe query-stage evidence

An immutable observer on **only** `ProxyServerHostResolver` forwards LookupIP,
LookupIPv4, LookupIPv6 and ResolveECH once. A recorder belongs to one pending
DialContext, has fixed token/count bounds, and is sealed at return. Late/background
returns cannot change it. Default/DIRECT resolver roles are not mislabeled as
node-address resolution. Observations contain stage/method/result/count only;
there are no query names, answers, resolver URLs, ECH bytes or raw errors.

`address_returned` and `ech_material_returned` describe outer method returns,
not wire DNS success, cache freshness, ECH validity/acceptance or node health.
No observations means `not_observed`; IP/hosts shortcuts, static ECH, reuse and
core background work may bypass this hook. Successful stream evidence is available
on that exact connection's `DNSQueryEvidence()` and tested with controlled peers;
this slice persists **failed-request** evidence, not successful-query facts on
subsequent HTTP requests that reuse a connection.

A private error marker must survive in this same dial's causal chain to assign a
terminal stage. Every joined branch must agree; otherwise the terminal remains
`outbound_unknown`. VLESS loses the typed chain via string formatting, so it can
retain observed ECH facts but not claim a terminal ECH cause. No-address is neither
NXDOMAIN nor infrastructure failure. Missing HTTPS65/ECH has no exported core
sentinel and stays `ech_lookup_failed`; invalid returned bytes are still only
`ech_material_returned`. The DoH pipe does not preserve its detailed causes:
malformed/oversized responses stay bounded but cannot be reattributed by timing.

Control and stream IPC errors share a fixed-token decoder. Environment flags are
recomputed, not trusted from the worker. Only proven resolver timeout/egress denial
can become environment failures. Init/bootstrap errors use their own stage and the
manager's existing bounded failure memo; they never fabricate node observations.
The response recorder binds errors to each actual HTTP request. The runner only
aggregates environment when every deciding request proves it, with no successful
HTTP, unknown transport or control-interrupted sibling. Mixed cases preserve
individual facts and existing results; no last-error classification is used.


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

The capacity regressions use an in-process worker with real loopback streams
(`TestWorkerStreamCapacityWaitsForReclamation`), controlled IPC ACK/cancellation
peers (`TestSessionStreamFailureKeepsLocalAndOutboundEvidenceDistinct`), and real
HTTP/1 keepalive pools in the runner (`TestRunnerCompletedTasksReleaseIdleStreamsBeforeLaterRisk`
and `TestRunnerTaskIdleCleanupPreservesInflightSibling`). These fixtures do not
contact public suppliers or establish production incident causality.

The source tree and test definitions alone are not PASS evidence. No local CSP
compilation/tests are permitted; cloud job output and later same-SHA isolated
acceptance decide readiness.
