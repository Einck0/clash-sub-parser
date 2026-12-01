#!/usr/bin/env bash
set -euo pipefail
# Compatibility entry: no build, process creation, target defaults or browser.
# The resource owner supplies the ready synthetic CSP_ACCEPTANCE_INSTANCE.
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
exec python3 -B "${SCRIPT_DIR}/../.github/scripts/check_acceptance_api.py" "$@"
