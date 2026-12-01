# Bounded host acceptance runtime

This module runs **prebuilt digest-pinned CSP images only**. It does not build,
pull, deploy, or read production data. The foreground command delegates ownership
to a transient **systemd user service**, not a shell trap or detached browser.
A working user manager, cgroup v2 memory accounting and Docker are prerequisites.
`degraded` alone is not a capability verdict: use a small deadline/main-kill canary
before relying on a new host. The implementation was exercised with systemd 255
and Docker 29; local runtime evidence is distinct from cloud test/build results.

```sh
scripts/cloud-delivery/run-acceptance.sh \
  --task-id dns-local --run-dir "$PWD/tmp/dns-local-UNIQUE" \
  --image 'ghcr.io/einck0/clash-sub-parser@sha256:FULL_DIGEST' \
  --expected-revision FULL_COMMIT_SHA --phase ui --timeout 90 -- \
  node scripts/cloud-delivery/calibrate-ui.mjs late
```

The run directory must be new, its parent owned by the current user and not
group/world-writable. It is created 0700; state/evidence files are 0600. A consumer
gets `CSP_ACCEPTANCE_INSTANCE`, pointing to `private/instance.json`, **after** service
readiness. Read `authSecretFile`/`authSecretField` from that manifest; never put a
token in argv. The instance has `schemaVersion`, `taskId`, `sourceSha`,
`artifactKind=oci-image`, `imageDigest`, `binaryChecksum`, `origin`, `allowedOrigins`,
`ownershipFile`, `deadlineUtc`, and compatible `instanceId`, `url`, `health` fields.
Only this synthetic loopback instance is an allowed target.

## Lifecycle and budgets

A shared per-UID runtime lock is held by the owner, not the caller. The associated
lease prevents a new workload entering during the SIGKILL → stop-post lock handoff.
Admission checks both sampled MemAvailable values, memory PSI and swap activity
before Docker creation, and again before the consumer. The budget includes
**remaining** supervisor + Docker allowance and a host reserve. Runtime pressure
also stops the task. The same service/browser/resource invariants apply to every
consumer sample, including the final sample after a short consumer exits. A zero
consumer exit does not excuse a measured dead service, API browser/Shell, OOM or
host-pressure violation. Headless-browser observations include the final sample
and remain evidence distinct from the overall verdict. API consumers must not
launch browsers. UI runs must observe an actual Chrome/Chromium headless process;
Headless Shell is rejected. These guards are not a sandbox for malicious same-user
consumers.

Current defaults are deliberately **provisional, not universal capacity**:

| Resource | API | UI |
| --- | ---: | ---: |
| Owner service memory | 128 MiB | 512 MiB |
| Docker memory (no swap) | 256 MiB | 256 MiB |
| Host memory reserve | 512 MiB | 512 MiB |
| Owner CPU / tasks | 1 CPU / 256 | 1 CPU / 256 |
| Docker CPU / PIDs | 0.5 CPU / 128 | 0.5 CPU / 128 |

Options `--memory-mib`, `--docker-memory-mib`, `--reserve-mib`, `--cpus`,
`--docker-cpus`, `--pids`, `--docker-pids`, `--psi-some`, `--psi-full`,
`--swap-rate-mib` describe the intended workload/host policy. Calibrate with actual
CSP workloads; do not lower the reserve just to force admission. The current
small API scene was also exercised at owner 96 / Docker 128 MiB, but that does not
calibrate Chrome. Resource shortage is `deferred`, not PASS. UI prep never opens
a browser. Default mode is serial reuse within one short consumer.

Docker uses a fresh volume and internal network, disabled schedulers/coordinator,
explicit memory/CPU/PID budgets, and exact random ownership labels. If this host
cannot publish an internal bridge to loopback, an owner-cgroup loopback forwarder
is used after checking internal health. No shared/production network is changed.
The Compose file remains a reference service contract, **not the host entrypoint**;
its required parameters remove the former runnable defaults.

## Cleanup and interruption

`RuntimeMaxSec` bounds the worker even when its foreground caller disappears.
`KillMode=control-group` kills browser/forwarder/consumer descendants; `ExecStopPost`
then checks and deletes exact Docker IDs/name+creation identities, checks ports,
and removes the private runtime tree. A 30-second stop timeout bounds each stop
phase. The caller waits for inactive/failed plus cleanup summary, not simply a
worker exit. A collected unit may disappear after cleanup.

No project-wide compose down, prune, broad pkill, or missing-marker acceptance is
used. All resource identities and relationships are checked before any deletion.
The create intent remains **unknown** until an exact owned identity is established.
A killed client, timeout, nonzero CLI result, or elapsed local deadline does not
prove that Docker completed, rejected or cancelled the request. This CLI boundary
does not provide a structured daemon-rejection receipt, so these outcomes stay
pending; even exit 0 must be followed by an exact ownership/identity inspection
before one atomic ledger update clears pending.

If an unknown resource is absent, cleanup remains `cleanup-incomplete` **without a
time-based expiry**; the lease, ledger and private state remain, blocking later
admission. Repeated absence is not a cancellation receipt. There is no force-clear
or automatic timeout escape. If the resource later appears, recovery validates
all exact labels, identities and relationships, persists the reconciled identity
before deletion, then verifies removal. A mismatched resource is never adopted.
A failed cleanup retains the lease and private state for exact retry; it cannot
exit PASS. Original failure summaries remain; successful explicit recovery writes
separate recovery evidence.

```sh
# Explicit recovery, or stop an active owning service before cleanup:
scripts/cloud-delivery/cleanup-isolated.sh --run-dir "$PWD/tmp/OWNED_RUN"
# No mutation; fails if the owner is still active or identities differ:
scripts/cloud-delivery/cleanup-isolated.sh --run-dir "$PWD/tmp/OWNED_RUN" --dry-run
```

The next admission attempts recovery of an **expired, inactive, empty-cgroup**
owned lease before admitting new resources. Expiry applies to owner liveness,
**not** to an unknown daemon create: unresolved absence still blocks admission.
It never scans/prunes arbitrary old containers.
A ledger created under another user manager/reboot may require explicit recovery;
there is no daemon-restart or host-reboot recovery guarantee in this change.

Old `run-isolated.sh` accepts the same complete lifecycle arguments; old detached
`--project/--run-marker` starts are rejected. Read-only checking is
`run-isolated.sh --check-only --image DIGEST --expected-revision SHA`. Old cleanup
project/marker strings alone no longer authorize deletion.

## Evidence and status

`summary.json` separates outcome from `cleanupComplete`; `resources.jsonl` records
stages, monotonic time, host headroom/PSI/swap, owner and Docker PSS/current/peak,
browser-specific PSS, memory events, and Docker OOM/exit state. Measurements are
samples, not atomic or exact instantaneous peaks. Docker cgroup current includes
cache accounting and differs from process PSS.

| Exit | Meaning |
| ---: | --- |
| 0 | Consumer succeeded and cleanup verified |
| 1 | Consumer, service, signal, or internal failure |
| 2 | Prerequisite/identity blocked |
| 3 | Headroom/pressure/serialized owner deferred |
| 4 | Cleanup incomplete: investigate/recover, never PASS |
| 124 | Owner deadline |
| 130 | Caller requested cancellation |

Raw consumer/browser logs and named screenshots remain only in 0700
`evidence-private/`; known synthetic tokens are redacted from retained logs. Auth,
profile, HOME and temporary runtime files are removed after successful cleanup.
Screenshots/logs are **never upload-safe by default**. Export is explicit and
constructs a fresh numeric/enum allowlist, not a recursive copy:

```sh
python3 -B scripts/cloud-delivery/acceptance_runtime.py export \
  --run-dir "$PWD/tmp/OWNED_RUN" --output "$PWD/tmp/NEW-public-resource-report.json"
```

`calibrate-ui.mjs early|late` is a tiny standard-library CDP calibration consumer,
not the cloud regression runner. It uses full installed Chrome `--headless=new`,
actual mouse/input events, DNS toggle/save/API revision and reload readback. `early`
keeps Chrome alive during a controlled 3-second API preparation; `late` does not.
Both are protected by the same runtime. This compares lifecycle overlap, **not**
raw historical startup or universal Chrome capacity. `crash` and `fail` deliberately
fail browser/business paths. Run those only if admitted, never as host-pressure tests.

```sh
python3 -B scripts/cloud-delivery/compare-calibration.py \
  --early tmp/OWNED_EARLY --late tmp/OWNED_LATE --output tmp/NEW-comparison.json
```

The comparator refuses failed/deferred or mismatched image/scene/Chrome runs.
Native offline resource contracts: `python3 -B -m unittest discover -s tests/cloud-delivery
-p test_acceptance_resources.py`. R1/R2 controlled-boundary regressions:
`python3 -B -m unittest discover -s tests/cloud-delivery -p test_acceptance_decision_boundaries.py`.
They exercise the actual create/inspect/cleanup/recovery and worker decision paths
with controlled Docker/process boundaries, including delayed daemon completion
and terminal-sample violations; they do not establish live systemd/Docker/UI
behavior. Project Go/frontend compilation remains cloud-only.
