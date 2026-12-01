#!/usr/bin/env bash
# Legacy entry migration: detached unbounded starts are intentionally unsupported.
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
if [[ " ${*} " == *" --check-only "* ]]; then
  args=()
  for arg in "$@"; do
    [[ "${arg}" == --check-only ]] || args+=("${arg}")
  done
  exec python3 -B "${SCRIPT_DIR}/acceptance_runtime.py" check "${args[@]}"
fi
if [[ " ${*} " != *" --task-id "* ]]; then
  echo 'BLOCKED: standalone isolated start was removed. Use run-acceptance.sh --task-id ID --run-dir NEW_DIR --image DIGEST --expected-revision SHA --phase api|ui --timeout SEC -- CONSUMER. --check-only requires --image and --expected-revision.' >&2
  exit 2
fi
exec "${SCRIPT_DIR}/run-acceptance.sh" "$@"
