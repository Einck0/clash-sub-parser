#!/usr/bin/env bash
set -euo pipefail
# Compatibility entry is now synthetic and browser-free. It cannot implicitly
# compile the old live-probe tool or default to production port 18080.
# Live refresh/probe flags require a separately authorized operational procedure.
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
exec python3 -B "${SCRIPT_DIR}/../.github/scripts/check_acceptance_api.py" "$@"
