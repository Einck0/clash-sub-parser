# Clash Subscription Parser (CSP 1.0)

[简体中文](README.zh-CN.md) | English

Clash Subscription Parser (CSP 1.0) is a single-container, single-binary control plane and configuration compiler for managing proxy subscriptions, node ledgers, probe health evidence chains, policy trees, and modern client publications (Mihomo / Clash Meta, Sing-box, Quantumult X, and Surge).

Static assets are embedded directly into the Go executable, providing a self-contained, zero-dependency deployment with SQLite WAL storage.

---

## Architecture & Tech Stack

| Layer | Technology |
| --- | --- |
| Control Plane & Compiler | Go 1.27.1 / Chi v5 / Sing-box Core |
| Web UI | Vue 3 + TypeScript + TailwindCSS + DaisyUI (embedded in Go binary via `embed`) |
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

CSP supports two operational authentication modes:

1. **Open Mode (`CSP_ADMIN_TOKEN` is unset/blank)**:
   - Zero-configuration mode for trusted local network or standalone development.
   - All management APIs and the Web UI are directly accessible.

2. **Protected Mode (`CSP_ADMIN_TOKEN` is set)**:
   - Required for any deployment reachable over a LAN or the public Internet.
   - Web UI presents an interactive `AuthGate` requiring the Admin Token.
   - API endpoints require `Authorization: Bearer <token>` or authenticated session cookie with `X-CSRF-Token` protection.
   - Client subscription URLs require their own independent export token (`?token=<export-token>`), not `CSP_ADMIN_TOKEN`.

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

Settings → Subscription Fetch Settings controls the **next** fetch without restarting. `environment` (migration default) inherits `--fetch-proxy` / `CSP_FETCH_PROXY`; `direct` ignores that fallback; `proxy` uses the persisted HTTP/HTTPS endpoint.

In a subscription’s advanced settings, `refresh_policy.fetch_route` selects **Follow system** (`inherit`, the default), **Direct** (`direct`), or **Use system proxy** (`proxy`). Each fetch, including a retry, resolves the current settings. Direct never uses a proxy. Forced proxy uses the proxy selected by the system; when the system is set to direct, it uses the saved proxy first, then the startup proxy if none was saved. A missing or invalid required proxy fails the fetch without switching to direct. The subscription stores only the choice, never a proxy address or credentials.

Before upgrading to schema 44, check for nonempty `refresh_fetch_proxy_ref` values without printing them. Empty values become `inherit`. A nonempty value stops the migration without erasing the original: back up the database securely and explicitly decide the intended route for each affected subscription before upgrading.

Subscription targets and every redirect still require local public-IP validation. Direct fetches pin the validated IP; HTTP/HTTPS proxy fetches preserve the original target domain (including CONNECT authority), so the trusted proxy resolves it remotely. Local validation cannot guarantee which IP the remote resolver will use.

Management-authenticated `GET/PUT /api/v1/settings/subscription-fetch` uses the existing cookie CSRF protection. Example PUT: `{"mode":"proxy","proxy_url":"http://user:password@proxy.example:7890"}`. HTTP/HTTPS and an explicit port are required. Omitting `proxy_url` retains the saved URL **and credentials**; `{"mode":"direct","clear_proxy_url":true}` clears them. `{"mode":"environment"}` restores inheritance without erasing the saved proxy. Invalid requests change nothing, including auth settings. GET returns the default `user_agent`, credential-free configured/effective endpoints, credential-presence flags, and effective source/mode; never resend a masked URL. Proxy credentials are stored in the existing SQLite settings record (not a vault), so protect database and backup access.

The default User-Agent is Clash Verge (`clash-verge/v2.5.6`). Set `user_agent` alongside `mode` in the settings PUT; omit to keep it or clear to restore Clash Verge. A subscription can override it in Advanced settings (`refresh_policy.user_agent_policy`); leave blank to follow the system, even on a direct route. Use only a client identifier (up to 256 ASCII characters), not credentials or a URL. Schema 45 converts legacy `default` placeholders to inheritance.

Changing a URL invalidates the previous raw download, not the applied nodes. Failed requests, empty responses and candidates with no usable nodes (including all filtered out) retain the applied membership and counts. The latest attempt and manual error details report a safe reason and, where applicable, the provider’s HTTP status. A successful or partially successful refresh replaces only this subscription’s membership, keeping independent node assets, history, and other subscriptions’ associations. A configured proxy cannot repair an unavailable upstream.

**Reload vs refresh**: reloading a list only rereads saved data; a source's refresh action fetches external content. Identical in-flight subscription/node list reads are shared, while acknowledged subscription writes force a fresh read. Bulk maintenance refresh visits every subscription page (including dry-run inspection), not just the first 100 sources.

Subscription `prefix` is a top-level field, not part of advanced `config`. Saving a prefix atomically updates existing node labels. Shared nodes combine unique nonempty prefixes in stable source-ID order using the first source's latest raw name; clearing removes only that source label. Explicit user display names take precedence. Prefixes do not change raw entries, logical IDs, connection versions, or existing publications. Manual refresh is allowed even for disabled subscriptions (only scheduled refresh is disabled).

An active node with no subscription source needs explicit `manual_confirmed` evidence to enter current inventory. A refresh-pruned subscription asset remains in the ledger, but does not become a manual node merely because its source edge was removed.

## URL-Test group measurements

The `urltest` group editor offers measurement interval (seconds) and switch tolerance (milliseconds). These are Mihomo client URL-Test settings, not the CSP probe timeout. The existing test URL remains `https://www.gstatic.com/generate_204`.

Group create, update and draft-preview APIs accept integer `urltest_interval` and `urltest_tolerance`, for example `{"group_type":"urltest","urltest_interval":120,"urltest_tolerance":20}`. Interval accepts `0..86400` seconds; explicit `0` disables periodic testing as in Mihomo. Tolerance accepts `0..60000` milliseconds; explicit `0` disables tolerance. Unset fields and historical groups retain the 300-second / 50-millisecond defaults; blank editor inputs restore those defaults. Omitted update fields preserve saved values. Switching to another group type clears URL-Test-only settings; other client targets retain their existing node-only export semantics.

## Local Development & Testing

### Standalone Go Server
```bash
# Compile and run
go build -o csp ./cmd/csp
./csp serve -addr 127.0.0.1:18080 -db ./data/csp-v1.db
```

### Frontend Development
```bash
cd web
npm install
npm run dev
```

### Running Test Suites

- **Go unit and integration tests**:
  ```bash
  go test ./...
  ```

- **Frontend unit and component tests**:
  ```bash
  cd web && npm test
  ```

- **Frontend TypeScript type check**:
  ```bash
  cd web && npm run type-check
  ```

- **Playwright real-server end-to-end tests**:
  ```bash
  cd web && npx playwright test -c e2e/playwright.config.ts
  ```

- **Operations and smoke test harness**:
  ```bash
  bash scripts/smoke_test.sh
  ```

---

## Core Workbenches & Features

- **Unified Nodes Workbench (`/nodes`)**: Centralized inventory and probe operations. Replaces the legacy separate probe engine view (`/probes` permanently redirects to `/nodes`). Server pagination defaults to 50 rows, with 25/50/100 choices, explicit navigation and cross-page selection; page size is not an inventory or probe limit. Desktop tables and mobile cards share selective manual probing, full-fleet confirmations, and non-blocking drawer run inspection and cancellation.
- **Manual probe selection**: Default actions read the current saved global detection-kind set, including speed when selected. A failed or invalid settings read blocks submission and offers retry rather than inventing defaults. Confirmations retain the displayed kinds and selected targets. Node details can request any one kind; the backend adds one fresh baseline prerequisite, not unrelated checks. Baseline failure skips the requested children. Explicit single-node bandwidth checks retain their traffic confirmation.
- **Node concurrency**: One scheduler slot owns a complete node plan through its fresh baseline, selected child checks, persisted outcomes and connection cleanup. Different plans for the same logical node serialize across runs. Other nodes do not wait at fleet-wide stage barriers; selected Geo supplies its actual dependent checks, while speed can proceed after baseline. Child kinds have no separate scheduler quota. Deadlines, cancellation, byte budgets, provider request budgets and plan-derived resource guards still apply. Pool activity counts node lifecycles; run progress counts individual detection items. Concurrent speed measurements share available bandwidth and are not isolated link-capacity measurements.
- **Probe lifecycle & visibility**: manual runs share one producer, cancellation and deadline context across service and runner. Persisted terminal states cannot be overwritten by late workers; history retention never deletes queued/running runs or active batches. The visible nodes page polls after each read completes (2s while active/recovering, 10s while idle to discover externally started work); hidden pages pause and becoming visible triggers a read. A failed state read retains known activity rather than declaring completion.
- **Probe outcome scope**: Evidence drawers separate the entire run's lifecycle and execution reason from each observation's verdict, node, probe kind, and sampling time. One available observation does not prove an error-free run, and a failed run does not mean every node failed. The selected Scamalytics public-page adapter uses an ordinary unauthenticated request, without retries, browser impersonation or a secondary provider. Restricted, malformed or failed responses do not become fabricated scores. Current and historical risk-source labels require the exact observation's unique canonical provider association; a runner name or an older successful result cannot supply missing provenance. Provider controls and parsing contracts are documented in [the IP risk module](internal/probe/iprisk/README.md). Real configuration-read and result-save failures remain failures.
- **Current connectivity result**: Manual, passive and patrol baseline attempts use the same saved-result rules: success exposes that attempt's latency; connectivity failure has no current latency; an unexecuted or DNS-environment attempt is unknown with no current latency. Previous success remains history, not a substitute for the latest attempt. Connection revision, accepted attempt time, completion time and observation ID determine the current baseline, so late older work cannot replace newer results. Speed and risk retain their own completion-ordered semantics.
- **Global Probe Settings (`/settings`)**: Unified management for automated probe scheduling toggle, default interval (60–604800s), active probe kinds (`baseline`, `geo`, `streaming`, `ai`, `speed`, `ip_risk`), and per-node probe timeout (1–30s). Timeout is read once when each run starts; edits apply to subsequent runs. The saved kinds also supply default manual actions. Disabling automated scheduling leaves manual probing fully functional.
- **Per-Subscription Probe Policy (`/subscriptions`)**: Each subscription source independently configures its probe policy (`inherit`, `custom` interval, or `disabled`). Shared nodes across multiple sources dynamically evaluate the shortest valid interval under global coordination.
- **Structured Policy Filter Pipeline (`/policy`)**: Deterministic policy group member composition organized as Candidate Scope (global filter inheritance toggle) &rarr; Ordered Add Sources &rarr; Ordered Remove Filters &rarr; Live Verification. Live preview accurately reports evaluated candidates, active node count, and structured exclusion reasons (`regex removed`, `filter removed`).
- **Finding sources and rules**: On `/subscriptions`, combine a name search with **Enabled only** across all pages. Open **Details** to inspect usage, expiry, the latest fetch and the content in use. On `/rules`, combine text or an exact position such as `#12` with category and status. **More filters** narrows results by match type, target and `no-resolve`. Reset filters before reordering the full list.
- **Rules workbench (`/rules`)**: Edit and reorder rules in **By category**, then switch to **Saved order** to see the server sequence (category weight, position, ID), including disabled rows and `MATCH`/`FINAL` in their saved positions.
- **Node and candidate filters**: The node ledger and policy candidate picker share the paginated `GET /api/v1/nodes` query: protocol, health, current IP-risk band/score, subscription, current baseline latency ceiling (`latency_max_ms`), current speed state (`speed_status`) and minimum speed can be combined with logical-ID/display-name search. Distinct filters intersect; list rows and `total` use identical predicates before pagination. `include_summary` reports the whole matching health/activity distribution independent of page and selected status. Historical speed samples do not count as measured; latency requires the latest healthy current-revision baseline. Candidate queries retain enabled inventory and `active_only=true`.
- **IP probe risk filters**: The nodes workbench and policy groups can filter current valid IP probe risk by low (0–24), medium (25–64), high (65–100), or unknown, and by a score ceiling (including 0). Unknown does not match a score ceiling. This probe-risk filter is independent of the existing policy `risk_band` and risk-admission rules.

---

## Settings Workbenches: CSP, DNS & Proxy Chains (`/settings`, `/dns`, `/chains`)

The unified settings domain is organized into three interconnected workbenches accessible from the top navigation bar:

### 1. CSP General Settings (`/settings`)
- **Public Base URL**: Configures the canonical public-facing base address used when generating client export URLs, with one-click browser origin suggestion.
- **Subscription Update Routing**: Controls the outbound network path (`environment`, `direct`, or `proxy`) for fetching remote subscription feeds without restarting the daemon.
- **Automated Probe Schedule & Timeout**: Global switch, default execution interval (60–604800s), active test kinds (`baseline`, `geo`, `streaming`, `ai`, `speed`, `ip_risk`), and per-node handshake timeout (1–30s).
- **Global Node Filter**: Multi-condition filtering pipeline applied before policy group evaluation (e.g. latency, protocol, probe verdict).
- **Access & Security**: Dynamic switching between Open Mode and Protected Mode, admin token configuration and masking, and connection testing.
- **Display & Preferences**: 7 selectable UI themes, bilingual locale switching (zh-CN / en-US), and runtime packaging diagnostics.

### 2. DNS Settings (`/dns`)
- **Global DNS Resolution**: Visual builder and raw YAML editor modes with bidirectional synchronization, schema validation, and real-time preview.
- **Resolvers & Mappings**: Ordinary, bootstrap, proxy-node hostname, direct and fallback resolvers are shown together, separately from client behavior and advanced mappings. Bootstrap uses IP-based addresses to resolve upstream DNS hostnames; it is not the proxy-node resolver. No recommended server is inserted automatically.
- **Probe DNS roles**: When `proxy-server-nameserver` is configured, probes select it for proxy-node hostname and dynamic ECH lookup, with `default-nameserver` for bootstrap. Unrelated client-only main routes are retained unchanged, not silently stripped or replaced with system DNS. If a protocol actually requests an unselected target-DNS role (for example, WireGuard without tunnel DNS), only that operation fails explicitly as an environment limitation; other nodes in the run can still execute. WireGuard's own configured tunnel DNS remains separate.
- **Draft-safe actions**: Unadded quick-entry text is part of the unsaved draft; add or clear it before preview/save. Visual/YAML switching preserves unknown keys and disabled configuration. Dismissing a preview rejects its late response; leaving during validation prevents a later PUT (a PUT already sent is not rolled back).

### 3. Proxy Chains (`/chains`)
- **Upstream Dialer Bindings**: Chains an egress target (`subscription`, `node_group`, or `node`) through an upstream dialer proxy (`node_group` or `node`).
- **Target Scope Hierarchy & Priority Rules**:
  1. **Hierarchical Priority**: **Single Node (`node`, P1)** > **Node Group (`node_group`, P2)** > **Subscription (`subscription`, P3)**. A node-level binding always overrides a group- or subscription-level binding for that node.
  2. **Same-Level Order**: Within the same scope level, bindings with a smaller `sort_order` take precedence.
  3. **Deterministic Tie-Breaking**: When scope and `sort_order` match, the binding with the smaller lexicographical ID wins.
- **Live Preview & Conflict Preservation**: 250ms debounced preview displays target count, winning chains, skipped overlaps/cycles, and overridden counts. Concurrent edit conflicts (`HTTP 409 Conflict`) strictly preserve all user draft values, offering reload or rebase without silent data loss.
- **Resolved Node Dialer Ledger**: Comprehensive audit table detailing every active node's assigned dialer proxy and winning binding provenance (`node`, `node_group`, or `subscription`).

### Client Format Capabilities & Invariants
- **Exclusive Mihomo Support**: Proxy chains (compiled as `dialer-proxy` attributes on outbound nodes) are exclusively supported for **Mihomo (Clash Meta)** publications.
- **Target Capability Validation (`HTTP 422`)**: Publication targets for Sing-box, Quantumult X, or Surge that contain nodes with active dialer proxies are strictly rejected by the compiler with **`HTTP 422 (unsupported_target_capability)`**; CSP will never silently omit detours or output malformed non-Mihomo configurations. Publications without active proxy chains continue to compile cleanly for all four client targets.
- **PROCESS-NAME Routing Invariant**: Proxy chain bindings configure hop-by-hop transport dialers only. They strictly do not alter, overwrite, or bypass client-side `PROCESS-NAME` routing rules or policy classification trees.

---

## Management API & Automation

Automation should use the current `/api/v1/*` management API and preserve authentication, CSRF, row revisions and configuration-version conflict checks. See the [API semantic matrix](docs/api_semantic_matrix.md), [Operations](docs/operations.md) and [cloud delivery guide](docs/operations/csp-cloud-delivery.md). The legacy development-only `csp_ctl.py` skill copy is not part of the current distribution or an installation prerequisite.

### Workflow and Evidence Feedback

- **Drafts and saves**: Subscription, connection, policy, rule, DNS, chain and server-setting editors distinguish unsaved, saving, confirmed and read-failed states. Conflicts do not silently overwrite drafts. If a write was confirmed but read-back failed, retry the read rather than creating the object again.
- **Probe evidence**: Ordinary probes, explicit single-node bandwidth tests and historical runs remain separate. A run’s lifecycle does not determine every node’s verdict. Node rows and details show this run’s node × kind items, saved observations, execution errors, skips, cancellations and deadlines, with a link to that exact run. Connection or response errors can be successfully saved measurements. Save failures, current-result refresh failures and earlier connection revisions remain explicit. An available platform aggregate still retains each platform’s restrictions, errors and reasons.
- **Probe submission and retries**: New clients specify `selected` or `all`; empty selections, invalid targets and unknown kinds are rejected synchronously. A key may replay only the same semantic request. History-count pruning preserves the full 24-hour idempotency window, and legacy blank fingerprints cannot be replayed as equivalent requests. A restart or foreign instance without the accepted snapshot returns the original run identity and `execution_owner_unconfirmed`; it does not rebuild the plan from current inventory. The original run stays queryable and unfinished items converge at its deadline. Evidence-store read failures are retryable errors, not normal unknown results; genuinely absent observations remain unknown. Routine ledger and detail reads retain the last confirmed probe qualification until fresh evidence arrives; a failed or malformed read still closes admission and presents its error, while explicit connection or inventory mutations invalidate immediately.
- **Saved-speed filtering**: The minimum KiB/s filter only uses valid saved throughput for the current connection. Blank is unrestricted; zero still requires a positive valid measurement. Browsing or filtering never starts a bandwidth test. Node rows and details keep the latest usable historical sample and its measured time visible when a newer attempt fails, the sample belongs to another connection revision or the sample is otherwise not current; they label the actual known reason separately. No age-based expiration is inferred when no such policy is configured, and a retained sample never certifies a newer run or qualifies current-connection speed filtering.
- **Client exports**: Live links use the latest saved inventory and configuration. Preview downloads and frozen publications bind to one snapshot. Exclusions are searchable by safe display name or reason, falling back to a validated, length-bounded node ID for legacy or unsafe names, or an unavailable-name label when the ID is also unsuitable for display. Public export headers do not include management display names.
- **Settings and navigation**: Five settings sections are directly addressable. Server settings remain separate from browser-local theme/language preferences. DNS Raw/Visual editing preserves unrecognized keys; chain editors distinguish unconfirmed options, cached options and genuinely missing references.
