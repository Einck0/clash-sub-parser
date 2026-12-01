#!/usr/bin/env bash
# Sole host workload entry: foreground caller, independently supervised owner.
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
exec python3 -B "${SCRIPT_DIR}/acceptance_runtime.py" run "$@"
