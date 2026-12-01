#!/usr/bin/env bash
# Exact ledger cleanup; project/marker strings alone are not deletion authority.
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
if [[ " ${*} " != *" --run-dir "* ]]; then
  echo 'BLOCKED: use cleanup-isolated.sh --run-dir OWNED_RUN_DIR [--dry-run]. The ledger must match exact resource identities; an active owner is stopped through systemd before cleanup.' >&2
  exit 2
fi
exec python3 -B "${SCRIPT_DIR}/acceptance_runtime.py" cleanup "$@"
