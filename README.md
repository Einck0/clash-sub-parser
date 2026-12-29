# Clash Subscription Parser (CSP 1.0)

[简体中文](README.zh-CN.md) | English

Clash Subscription Parser (CSP 1.0) is a single-container, single-binary control plane and configuration compiler for managing proxy subscriptions, node ledgers, probe health evidence chains, policy trees, and modern client exports (Mihomo / Clash Meta, Sing-box, Quantumult X, and Surge).

Static assets are embedded directly into the Go executable, providing a self-contained, zero-dependency deployment with SQLite WAL storage.

---

> **Replace frozen URLs before upgrading.** Startup migration to schema 48 permanently removes frozen drafts, artifacts, manifests, token hashes and dedicated references. `/publish/v1/{id}` and `/p/{id}` return 404; they do not become live links. Existing live subscriptions and unrelated business data remain. Never attach an older binary to the upgraded database. See [migration scope](docs/operations.md#schema-48).

## Architecture & Tech Stack

| Layer | Technology |
| --- | --- |
| Control Plane & Compiler | Go 1.27.1 / Chi v5 / Sing-box Core |
| Web UI | Vue 3, TypeScript, Vue Router and custom CSS; Vite bundles the console for Go `embed` |
| Storage & Schema | SQLite with WAL mode & embedded schema migrations |
| Testing & Verification | Go testing framework, Vitest, Playwright E2E |
| Deployment | Single-container Docker Compose or standalone Go binary |

---

## Quick Start

### Docker Compose

Standard deployment uses the prebuilt linux/amd64 container image from GitHub Container Registry (GHCR):

```bash
cp docker-compose.example.yml docker-compose.yml
docker compose pull app && docker compose up -d --no-build
```

> **Pull & Launch Invariants**:
> - Always use `docker compose pull app && docker compose up -d --no-build` (chained with `&&`) so that if remote image pulling fails, execution terminates immediately instead of silently falling back to a stale or missing local cache.
> - The `--no-build` flag guarantees that the host will never attempt local compilation on deployment servers.
> - **Image Channels vs. Pinned Digests**: By default, `docker-compose.example.yml` tracks the rolling pre-release channel `ghcr.io/einck0/clash-sub-parser:prelease`. Because channel tags are mutable pointers updated on every verified prelease delivery, production deployments are strongly recommended to pin an exact immutable digest (e.g. `CSP_IMAGE=ghcr.io/einck0/clash-sub-parser@sha256:<64hex-digest>`).
>
> **Controlled Ops Deployment**:
> For production environments requiring strict cryptographic verification prior to container execution:
> 1. Run `scripts/cloud-delivery/preflight-pull.sh --image <package@sha256:...> --expected-revision <git-sha>` to pull the image and assert exact OCI revision and RepoDigests.
> 2. Start the service with the pinned digest and `--pull never`:
>    ```bash
>    CSP_IMAGE="ghcr.io/einck0/clash-sub-parser@sha256:<digest>" docker compose -f docker-compose.prod.yml up -d --no-build --pull never
>    ```
>    Here `--pull never` explicitly operates on the cryptographically verified local image from step 1, preventing runtime drift or external pull failures.
>
> **Local Source Compilation**:
> If developing locally with source builds, use `docker-compose.dev.yml` (`docker compose -f docker-compose.dev.yml up -d --build`). In accordance with CSP cloud delivery rules, local compilation is strictly prohibited on production and CI server hosts.

### Version identity

Cloud builds use `vYYYYMMDD.HHMMSS-g<12 lowercase SHA characters>`, derived from the commit's UTC committer timestamp and full SHA. For example, `v20261220.044038-ge7c8f5d8f06b` identifies one source commit. Reruns and promotion from `dev` to `prelease` retain that version; there is no manual version file.

GHCR publishes the readable version tag and immutable `sha-<fullsha>` tag at the same verified digest. A newly built image also receives `run-<run-id>-<attempt>`; reused images do not gain a new run tag. `latest` tracks a verified, successful `dev` push only if its SHA is still the remote `dev` head immediately before the alias write; stale reruns leave it untouched. PRs, manual runs and other branches never move `latest`. `prelease` remains an independent rolling prerelease channel and moves only after identity checks on that branch; no `dev` channel is published. Use `@sha256:<digest>` to pin deployments; a digest reference already identifies the exact image even without a readable version in its name.

Query a binary with `csp --version`, `csp -v`, or `csp version`; all print the version, complete commit SHA and commit time. For an existing Compose service, use `docker compose exec app /app/csp --version`. Startup logs carry the same identity. OCI labels `org.opencontainers.image.version`, `.revision` and `.created` expose those values, and `release-metadata.json` includes `version` alongside the existing SHA, image digest, checksums and run identity. Builds without injected metadata report `dev / unknown / unknown`.

CI runs the main checks and DNS race regression in parallel, then `Backend & Frontend Checks` aggregates both results. The single upstream artifact ID and binary SHA256 are passed to both the runtime-image and prelease-Release consumers; downloads use that ID and recheck the digest. Full runtime-image identity verification runs once.

To require a version during image verification, add `--expected-version <version>` to `preflight-pull.sh`; CI always supplies it. A missing or different OCI version fails verification. Publication does not deploy or restart production. See [cloud delivery](docs/operations/csp-cloud-delivery.md) for checks and conflict handling.

Default endpoints:
- **Web UI & Management API**: `http://127.0.0.1:18080` (API under `/api/v1/*`)
- **Liveness probe**: `http://127.0.0.1:18080/healthz`
- **Readiness probe**: `http://127.0.0.1:18080/readyz`
- **Legacy endpoints**: `GET /yaml` and `GET /script` return `HTTP 410 Gone` (directing clients to client subscription links).

Verify running status:
```bash
curl -f http://127.0.0.1:18080/healthz
curl -f http://127.0.0.1:18080/readyz
```

---

## Port Allocation & Environment Invariant

- **Port 18080**: Standard default service port.
- **Port 17000**: **Production mapped host alias contract**. Port 17000 on the host machine is mapped to production instances. All automated tests, Playwright E2E suites, and development previews strictly use dynamic ephemeral ports (`0`) and isolated temporary databases, **never probing or mutating 17000 or 18080**.

---

## Authentication & Secure Deployment

Management and direct export protection are separate settings. The console supports two modes:

1. **Open Mode**:
   - Zero-configuration mode for trusted local network or standalone development.
   - All management APIs and the Web UI are directly accessible.

2. **Protected Mode**:
   - Required for any deployment reachable over a LAN or the public Internet.
   - Web UI presents an interactive `AuthGate` requiring the Admin Token.
   - API endpoints require `Authorization: Bearer <token>` or authenticated session cookie with `X-CSRF-Token` protection.

Anyone with an open direct URL can read the configuration, including node credentials. For protected direct URLs, configure the system token separately as a Bearer credential in a trusted client. Access fails if no token is configured. To share access, use a revocable live link rather than sharing the system token. Live links always require their own credentials, which do not authorize management access.

### Configuring Credentials

Copy `.env.example` to `.env`:
```bash
cp .env.example .env
```

Generate a high-entropy secret token:
```bash
openssl rand -hex 32
```
Set `CSP_ADMIN_TOKEN=<your-token>` in `.env`.

Always keep the service bound to `127.0.0.1:18080` or place it behind a TLS reverse proxy (Caddy / Nginx).

---

## Configuration Reference

Variables supported in `.env` and `docker-compose.yml`:

| Variable | Default | Description |
| --- | --- | --- |
| `CSP_CONTAINER_NAME` | `clash-sub-parser` | Container name in Docker Compose |
| `CSP_PORT` | `127.0.0.1:18080` | Host port mapping for Docker Compose |
| `CSP_ADDR` | `0.0.0.0:18080` | Listen host and port for CSP server |
| `CSP_DB_PATH` | `/data/csp-v1.db` | SQLite database file path |
| `CSP_ADMIN_TOKEN` | *(empty)* | Admin authentication token (enables Protected Mode) |
| `CSP_FETCH_PROXY` | `http://host.docker.internal:7890` | Outbound proxy for subscription fetching |
| `CSP_VOLUME_NAME` | `csp-v1-data` | Dedicated persistent Docker volume name |
| `TZ` | `Asia/Shanghai` | Container timezone |

---

## Manual HTTP subscriptions

The subscription page includes **Manual HTTP** for creating a source and importing its node rows atomically. `POST /api/v1/subscriptions/manual` accepts `name`, optional `enabled` (default `true`), and a non-empty `nodes` array of `name`, `server`, integer `port`, and optional paired `username`/`password` fields. It requires an `Idempotency-Key`; replaying the same normalized content returns the original ID and count, while different content conflicts. The success envelope contains only `id`, `source_kind: "manual"`, and `imported_count`.

Manual sources participate in normal membership, source filtering, policy and exports. Import does not fetch or probe; periodic probing starts disabled and can be configured explicitly. Remote source settings, primary-source designation, refresh and original-download operations are unavailable. Draft credentials are masked and kept only in memory, then cleared after success, confirmed abandonment or leaving the page. Schema migration 47 explicitly distinguishes remote and manual sources; existing sources remain remote.

## Subscription fetch settings

Settings → Subscription fetching (`#/settings/subscription-fetch`) controls the **next** fetch without restarting. `environment` (migration default) inherits `--fetch-proxy` / `CSP_FETCH_PROXY`; `direct` ignores that fallback; `proxy` uses the persisted HTTP/HTTPS endpoint.

In a remote subscription’s **Schedule and fetching** section, `refresh_policy.fetch_route` selects **Inherit** (`inherit`, the default), **Direct** (`direct`), or **Require system proxy** (`proxy`). Each fetch, including a retry, resolves the current settings. Direct never uses a proxy. Forced proxy uses the proxy selected by the system; when the system is set to direct, it uses the saved proxy first, then the startup proxy if none was saved. A missing or invalid required proxy fails the fetch without switching to direct. The subscription stores only the choice, never a proxy address or credentials.

Before upgrading to schema 44, check for nonempty `refresh_fetch_proxy_ref` values without printing them. Empty values become `inherit`. A nonempty value stops the migration without erasing the original: back up the database securely and explicitly decide the intended route for each affected subscription before upgrading.

Subscription targets and every redirect still require local public-IP validation. Direct fetches pin the validated IP; HTTP/HTTPS proxy fetches preserve the original target domain (including CONNECT authority), so the trusted proxy resolves it remotely. Local validation cannot guarantee which IP the remote resolver will use.

Management-authenticated `GET/PUT /api/v1/settings/subscription-fetch` uses the existing cookie CSRF protection. Example PUT: `{"mode":"proxy","proxy_url":"http://user:password@proxy.example:7890"}`. HTTP/HTTPS and an explicit port are required. Omitting `proxy_url` retains the saved URL **and credentials**; `{"mode":"direct","clear_proxy_url":true}` clears them. `{"mode":"environment"}` restores inheritance without erasing the saved proxy. Invalid requests change nothing, including auth settings. GET returns the default `user_agent`, credential-free configured/effective endpoints, credential-presence flags, and effective source/mode; never resend a masked URL. Proxy credentials are stored in the existing SQLite settings record (not a vault), so protect database and backup access.

The default User-Agent is Clash Verge (`clash-verge/v2.5.6`). Set `user_agent` alongside `mode` in the settings PUT; omit to keep it or clear to restore Clash Verge. A subscription can override it in **Schedule and fetching** (`refresh_policy.user_agent_policy`); leave blank to follow the system, even on a direct route. Use only a client identifier (up to 256 ASCII characters), not credentials or a URL. Schema 45 converts legacy `default` placeholders to inheritance.

Changing a URL invalidates the previous raw download, not the applied nodes. Failed requests, empty responses and candidates with no usable nodes (including all filtered out) retain the applied membership and counts. The latest attempt and manual error details report a safe reason and, where applicable, the provider’s HTTP status. A successful or partially successful refresh replaces only this subscription’s membership, keeping independent node assets, history, and other subscriptions’ associations. A configured proxy cannot repair an unavailable upstream.

**Reload vs refresh**: reloading a list only rereads saved data; a source's refresh action fetches external content. After saving a change, reread the source to confirm its saved settings. Bulk maintenance refresh visits every subscription page (including dry-run inspection), not just the first 100 sources.

Subscription `prefix` is a top-level field, not part of advanced `config`. Saving a prefix atomically updates existing node labels. Shared nodes combine unique nonempty prefixes in stable source-ID order using the first source's latest raw name; clearing removes only that source label. Explicit user display names take precedence. Prefixes do not change raw entries, logical IDs or connection versions. Manual refresh is allowed even for disabled subscriptions (only scheduled refresh is disabled).

An active node with no subscription source needs explicit `manual_confirmed` evidence to enter current inventory. A refresh-pruned subscription asset remains in the ledger, but does not become a manual node merely because its source edge was removed.

## URL-Test group measurements

The `urltest` group editor offers measurement interval (seconds) and switch tolerance (milliseconds). These are Mihomo client URL-Test settings, not the CSP probe timeout. The existing test URL remains `https://www.gstatic.com/generate_204`.

Group create, update and draft-preview APIs accept integer `urltest_interval` and `urltest_tolerance`, for example `{"group_type":"urltest","urltest_interval":120,"urltest_tolerance":20}`. Interval accepts `0..86400` seconds; explicit `0` disables periodic testing as in Mihomo. Tolerance accepts `0..60000` milliseconds; explicit `0` disables tolerance. Unset fields and historical groups retain the 300-second / 50-millisecond defaults; blank editor inputs restore those defaults. Omitted update fields preserve saved values. Switching to another group type clears URL-Test-only settings; other client targets retain their existing node-only export semantics.

## Development and verification

The console source lives in `web/`. The [cloud workflow](.github/workflows/ci.yml) installs locked dependencies on Node 22, runs type checks and Vitest (including `e2e/multidevice.test.ts`), builds with Vite, and replaces `internal/webassets/dist` with that run's `web/dist` **before** Go verification and compilation. A source checkout does not ship a prebuilt console. Use a verified binary or image rather than building on the deployment host.

`web/e2e/auth-real-server.spec.ts` is a separate Playwright suite, not part of `npm test`. Browser acceptance uses an isolated instance of the same revision with synthetic data. Check actual interactions and downloaded configurations, not just the health endpoint.

---

## Console guide

Open `#/dashboard` for an overview. Use the side navigation (menu on small screens) to move between Resources, Configuration, Delivery and System. The header switches between light and dark and between English and Simplified Chinese. Open details and return via the breadcrumb to resume the list.

- **Nodes (`#/nodes`)**: Search by name or address; filter by source, health and scope in the toolbar, with advanced conditions grouped under Filters. Remove conditions individually; an unmeasured-speed filter excludes a minimum-speed threshold. Sort the entire matching set by name, newest first, current latency or speed before pagination. Selecting a page differs from selecting all matches: all-matches selection collects concrete eligible IDs and is cleared by filter changes, while explicit selections survive across pages with an outside-filter warning. Batch actions appear beside the list only after selection; confirmation shows eligible/excluded counts, checks and the 10,000-item limit. Speed checks require traffic confirmation. A row's speed action names its target without changing the trend or selection.
- **Probes (`#/probes`)**: Find runs and inspect individual results, cancellation and progress. Open `#/probes/schedule` for the schedule and default checks.
- **Manual probe selection**: Default actions read the current saved global detection-kind set, including speed when selected. A failed or invalid settings read blocks submission and offers retry rather than inventing defaults. Confirmations retain the displayed kinds and selected targets. Node details can request any one kind; the backend adds one fresh baseline prerequisite, not unrelated checks. Baseline failure skips the requested children. Explicit single-node bandwidth checks retain their traffic confirmation.
- **Node concurrency**: One scheduler slot owns a complete node plan through its fresh baseline, selected child checks, persisted outcomes and connection cleanup. Different plans for the same logical node serialize across runs. Other nodes do not wait at fleet-wide stage barriers; selected Geo supplies its actual dependent checks, while speed can proceed after baseline. Child kinds have no separate scheduler quota. Deadlines, cancellation, byte budgets, provider request budgets and plan-derived resource guards still apply. Pool activity counts node lifecycles; run progress counts individual detection items. Concurrent speed measurements share available bandwidth and are not isolated link-capacity measurements.
- **Probe lifecycle & visibility**: manual runs share one producer, cancellation and deadline context across service and runner. Persisted terminal states cannot be overwritten by late workers; history retention never deletes queued/running runs or active batches. The visible nodes page refreshes after reads complete; hidden pages pause and becoming visible triggers a read. A failed state read retains known activity rather than declaring completion. Polling that changes membership, ordering or eligibility leaves the shown list and focus intact and asks for an explicit refresh. An unknown submission outcome is not automatically resent: inspect the task list first.
- **Probe outcome scope**: Run details separate the entire run's lifecycle and execution reason from each observation's verdict, node, probe kind, and sampling time. One available observation does not prove an error-free run, and a failed run does not mean every node failed. The selected Scamalytics public-page adapter uses an ordinary unauthenticated request, without retries, browser impersonation or a secondary provider. Restricted, malformed or failed responses do not become fabricated scores. Current and historical risk-source labels require the exact observation's unique canonical provider association; a runner name or an older successful result cannot supply missing provenance. Provider controls and parsing contracts are documented in [the IP risk module](internal/probe/iprisk/README.md). Real configuration-read and result-save failures remain failures.
- **Current connectivity result**: Manual, passive and patrol baseline attempts use the same saved-result rules: success exposes that attempt's latency; connectivity failure has no current latency; an unexecuted or DNS-environment attempt is unknown with no current latency. Previous success remains history, not a substitute for the latest attempt. Connection revision, accepted attempt time, completion time and observation ID determine the current baseline, so late older work cannot replace newer results. Speed and risk retain their own completion-ordered semantics.
- **Global Probe Settings (`#/probes/schedule`)**: Enable automatic checking and set individual intervals (60–604800s) for the selected probe kinds (`baseline`, `geo`, `streaming`, `ai`, `speed`, `ip_risk`). Configure the per-node timeout separately in `#/settings/probe-timeout` (1–30s). Timeout is read once when each run starts; edits apply to subsequent runs. The saved kinds also supply default manual actions. Disabling automated scheduling leaves manual probing fully functional.
- **Per-Subscription Probe Policy (`#/subscriptions`)**: Each subscription source independently configures its probe policy (`inherit`, `custom` interval, or `disabled`). Shared nodes across multiple sources dynamically evaluate the shortest valid interval under global coordination.
- **Policies (`#/policy`)**: Filter groups by type and inheritance. Use **Global conditions** (`#/policy/global`) to edit shared conditions. Review ordered member sources and their exclusions against the group preview before saving.
- **Subscriptions and rules**: In `#/subscriptions`, combine name and enabled state with source types and latest fetch outcomes. Open a source to compare the last attempt with adopted content. In `#/rules`, search conditions, categories and destinations; combine categories, match types, targets and enabled state without changing saved execution order. Change a destination or enabled state inline. Move a rule before or after a named reference directly from filtered results; clearing filters is not required. The editor offers structured matching and lossless raw expressions, a single destination and placement. Category management remains available. Conflicts preserve the draft for explicit review; reset warns that it replaces hidden rules too. Validation warns about unusual `MATCH`/`FINAL` placement without reordering saved rules.
- **Node trends**: Compare current measurements on the left with history on the right. Use a row’s trend action to switch nodes without selecting it for a batch or starting a probe. The chart shows only successful baseline latencies for the same connection revision from a page of up to 24 observations. Missing results are not zero, and history never substitutes for a current reading.
- **Node connection editing (`#/nodes/{id}/edit`)**: Details prioritize current health, eligibility, sources and export compatibility; expand measurement and policy history when needed. Edit connection fields on their own route, with credentials hidden until revealed. Save sends only actual field changes plus the expected connection revision and display name. A conflict retains edits and lets you read and review the latest version before applying them. A saved-but-unreadable result offers a read-only retry, never another save; actual connection changes require a new probe.
- **Exports & links (`#/publications`)**:
  1. Under **Direct URLs**, select a target, check access and copy a credential-free address such as `/mihomo` or `/clash`.
  2. For individual access, create and name a live link for the target, check its status and copy the full private `/subscribe/v1/{id}` URL to the client. Update the client after rotating credentials. Revocation disables the link. Both URL types regenerate on request.
  3. For a single file, select a target, run preflight, request a preview, inspect exclusions and download that result. Store it securely: it may contain node credentials. Preview again to pick up changes.

### Filter the ledger and policy candidates

In Nodes, open **Filters → Exit network**. For example, to find SS or Trojan nodes on residential or data-center connections:

```http
GET /api/v1/nodes?protocol=ss&protocol=trojan&network_class=residential&network_class=datacenter&include_summary=true
```

Repeat a key for alternatives (OR); different filters intersect (AND). Omit an unrestricted key. Subscription, protocol, health, exit region, exit network and current IP-risk band support multiple values. Selecting two subscriptions matches a node in either source only once. The ledger also supports multi-value risk decision, policy risk band, status and provider. Scope, ordering, policy revision and thresholds remain single choices. Filtering precedes counting and pagination. Use `total` for matches: `summary` intentionally omits health and active-probe filters. The default scope is `enabled_subscriptions`; `all_assets` also shows historical assets.

`network_class` is the latest valid IP-risk probe classification for the current connection: `residential`, `datacenter`, `mobile`, `business` or `unknown`. It is independent of the risk score and does not prove who owns an IP. Missing, failed, explicitly stale, future-dated or wrong-revision evidence yields `unknown`; see `network_class_reason` for context. Filtering never initiates a lookup or reuses an older success.

A policy condition such as `{"field":"network_class","op":"not_in","values":["datacenter","unknown"]}` excludes both categories. Combine up to 32 conditions with AND. Set operators use `values` instead of scalar `value`; source inclusion means any overlap, exclusion means no overlap. Remove the condition to clear it. Current latency and speed thresholds do not use historical samples.

- **IP probe risk filters**: The nodes workbench and policy groups can filter current valid IP probe risk by low (0–24), medium (25–64), high (65–100), or unknown, and by a score ceiling (including 0). Unknown does not match a score ceiling. This probe-risk filter is independent of the existing policy `risk_band` and risk-admission rules.

---

## Settings, DNS and proxy chains

### 1. Server settings (`#/settings`)
- **Public Base URL**: Configures the canonical public-facing base address used when generating client export URLs, with one-click browser origin suggestion.
- **Subscription Update Routing**: Controls the outbound network path (`environment`, `direct`, or `proxy`) for fetching remote subscription feeds without restarting the daemon.
- **Related settings**: Manage automated probes under Probes and the global node filter under Policies.
- **Access security** (`#/settings/auth`): Configure console and export protection. Keep, replace or clear the system token explicitly. Replacing or clearing it ends management sessions. Each server settings section saves and reads back independently.

### 2. DNS (`#/dns`)
- **Set two independent modes**: Under Resolution, select `fake-ip` rather than `redir-host` for `enhanced-mode`, then choose `rule` for `fake-ip-filter-mode`. Choosing Rule does not enable DNS or change resolution. Blacklist matches use real IPs; only whitelist matches use Fake-IP. Switching modes preserves the same `fake-ip-filter` list, so review its syntax.
- **First match wins**: Add `DOMAIN-SUFFIX,lan,real-ip` followed by `MATCH,fake-ip` as a fallback. Drag rows or use the move buttons to put exceptions before the fallback. Keep extensions as raw lines or edit them in Advanced YAML.
- **One draft**: Edit Resolution, Upstreams, Policies & hosts, Fallback & Fake-IP or Advanced YAML. Enter a single DNS mapping, not a complete client file. The enable switch overrides YAML `enable`. Form edits may reformat YAML but retain unknown fields and the disabled document.
- **Resolvers & Mappings**: Ordinary, bootstrap, proxy-node hostname, direct and fallback resolvers are shown together, separately from client behavior and advanced mappings. Bootstrap uses IP-based addresses to resolve upstream DNS hostnames; it is not the proxy-node resolver. No recommended server is inserted automatically.
- **Probe DNS roles**: When `proxy-server-nameserver` is configured, probes select it for proxy-node hostname and dynamic ECH lookup, with `default-nameserver` for bootstrap. Unrelated client-only main routes are retained unchanged, not silently stripped or replaced with system DNS. If a protocol actually requests an unselected target-DNS role (for example, WireGuard without tunnel DNS), only that operation fails explicitly as an environment limitation; other nodes in the run can still execute. WireGuard's own configured tunnel DNS remains separate.
- **Validate before saving**: Review changes, diagnostics, probe-plan fields and export-only fields in **Scope and validation**. Validation does not send DNS queries or start a worker. A valid document need not be usable by probes.
- **Confirm the revision**: Save with the base revision, then check the read-back. If confirmation fails, retry the read. On conflict compare the baseline, local draft and remote version. Resolve overlapping fields, merge and validate, then save explicitly. After read-back, verify the fields and order in a Mihomo preview, then refresh the subscription in the client.

### 3. Proxy chains (`#/chains`)
- **Find bindings**: Combine multiple target types, targets, dialer types and effects with the enabled state. Each binding still has one target and one upstream dialer.
- **Upstream Dialer Bindings**: Chains an egress target (`subscription`, `node_group`, or `node`) through an upstream dialer proxy (`node_group` or `node`).
- **Target Scope Hierarchy & Priority Rules**:
  1. **Hierarchical Priority**: **Single Node (`node`, P1)** > **Node Group (`node_group`, P2)** > **Subscription (`subscription`, P3)**. A node-level binding always overrides a group- or subscription-level binding for that node.
  2. **Same-Level Order**: Within the same scope level, bindings with a smaller `sort_order` take precedence.
  3. **Deterministic Tie-Breaking**: When scope and `sort_order` match, the binding with the smaller lexicographical ID wins.
- **Preview and conflicts**: Inspect the effective dialers and skipped overlaps before saving. A concurrent edit (`HTTP 409`) requires resolving the conflict rather than overwriting the newer binding.
- **Resolved Node Dialer Ledger**: Comprehensive audit table detailing every active node's assigned dialer proxy and winning binding provenance (`node`, `node_group`, or `subscription`).

### Client Format Capabilities & Invariants
- **Exclusive Mihomo Support**: Proxy chains (compiled as `dialer-proxy` attributes on outbound nodes) are exclusively supported for **Mihomo (Clash Meta)** exports.
- **Target capabilities**: Mihomo renders the full configuration. sing-box, Surge and Quantumult X export compatible nodes only, without global DNS, groups or rules. Enabled chain bindings block these targets (`HTTP 422`, `unsupported_target_capability`); CSP does not silently drop detours. Check the manifest for excluded nodes even without chains.
- **PROCESS-NAME Routing Invariant**: Proxy chain bindings configure hop-by-hop transport dialers only. They strictly do not alter, overwrite, or bypass client-side `PROCESS-NAME` routing rules or policy classification trees.

---

## Management API & Automation

Automation should use the current `/api/v1/*` management API and preserve authentication, CSRF, row revisions and configuration-version conflict checks. See the [API semantic matrix](docs/api_semantic_matrix.md), [Operations](docs/operations.md) and [cloud delivery guide](docs/operations/csp-cloud-delivery.md). The legacy development-only `csp_ctl.py` skill copy is not part of the current distribution or an installation prerequisite.

### Workflow and Evidence Feedback

- **Drafts and saves**: Subscription, connection, policy, rule, DNS, chain and server-setting editors distinguish unsaved, saving, confirmed and read-failed states. Conflicts do not silently overwrite drafts. If a write was confirmed but read-back failed, retry the read rather than creating the object again.
- **Probe evidence**: Ordinary probes, explicit single-node bandwidth tests and historical runs remain separate. A run’s lifecycle does not determine every node’s verdict. Node rows and details show this run’s node × kind items, saved observations, execution errors, skips, cancellations and deadlines, with a link to that exact run. Connection or response errors can be successfully saved measurements. Save failures, current-result refresh failures and earlier connection revisions remain explicit. An available platform aggregate still retains each platform’s restrictions, errors and reasons.
- **Probe submission and retries**: New clients specify `selected` or `all`; empty selections, invalid targets and unknown kinds are rejected synchronously. A key may replay only the same semantic request. History-count pruning preserves the full 24-hour idempotency window, and legacy blank fingerprints cannot be replayed as equivalent requests. A restart or foreign instance without the accepted snapshot returns the original run identity and `execution_owner_unconfirmed`; it does not rebuild the plan from current inventory. The original run stays queryable and unfinished items converge at its deadline. Evidence-store read failures are retryable errors, not normal unknown results; genuinely absent observations remain unknown. Routine ledger and detail reads retain the last confirmed probe qualification until fresh evidence arrives; a failed or malformed read still closes admission and presents its error, while explicit connection or inventory mutations invalidate immediately.
- **Saved-speed filtering**: The minimum KiB/s filter only uses valid saved throughput for the current connection. Blank is unrestricted; zero still requires a positive valid measurement. Browsing or filtering never starts a bandwidth test. Node rows and details keep the latest usable historical sample and its measured time visible when a newer attempt fails, the sample belongs to another connection revision or the sample is otherwise not current; they label the actual known reason separately. No age-based expiration is inferred when no such policy is configured, and a retained sample never certifies a newer run or qualifies current-connection speed filtering.
- **Client exports**: Live links and direct URLs use the latest saved inventory and configuration. The server does not keep preview files for later retrieval. Exclusions are searchable by safe display name or reason, falling back to a validated, length-bounded node ID for legacy or unsafe names, or an unavailable-name label when the ID is also unsuitable for display. Public export headers do not include management display names.
- **Settings and navigation**: Server settings remain separate from browser-local theme and language preferences.
