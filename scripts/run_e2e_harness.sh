#!/usr/bin/env bash
set -euo pipefail
# Heavy checks/builds belong to .github/workflows/ci.yml, never this host.
# No implicit gh dispatch or push: this legacy command is a migration notice.
printf '%s\n' 'This local-build harness is retired. Use the reviewed dev -> GitHub Actions workflow.'
printf '%s\n' 'For a prepared isolated instance, use scripts/cloud-delivery/run-acceptance.sh --phase api|ui -- CONSUMER.' >&2
exit 2
