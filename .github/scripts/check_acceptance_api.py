#!/usr/bin/env python3
"""Browser-free consumer of a resource-owner supplied synthetic instance."""
import json
import os
from pathlib import Path
import re
import stat
from datetime import datetime, timezone
from urllib.parse import urlsplit

from run_ui_acceptance import api_checks, check


def read_private(filename):
    path = Path(filename)
    st = path.lstat()
    check(stat.S_ISREG(st.st_mode) and st.st_uid == os.getuid() and not st.st_mode & 0o077, 'Expected owned private file')
    return path.read_text()


def load_instance():
    filename = os.environ.get('CSP_ACCEPTANCE_INSTANCE')
    check(filename, 'Use scripts/cloud-delivery/run-acceptance.sh; ready instance is required')
    instance = json.loads(read_private(filename))
    origin = urlsplit(instance['origin'])
    check(origin.scheme == 'http' and origin.hostname == '127.0.0.1' and origin.port not in (None, 17000, 18080)
          and not origin.username and not origin.password and not origin.path and not origin.query and not origin.fragment,
          'Only isolated loopback instances are accepted')
    check(instance['origin'] in instance['allowedOrigins'] and re.fullmatch('[a-f0-9]{40}', instance['sourceSha'])
          and instance['artifactKind'] and (instance.get('imageDigest') or instance.get('binaryChecksum')), 'Missing artifact identity')
    check(datetime.fromisoformat(instance['deadlineUtc'].replace('Z', '+00:00')) > datetime.now(timezone.utc), 'Expired instance')
    read_private(instance['ownershipFile'])
    token = read_private(instance['authSecretFile']).strip() if instance.get('authSecretFile') else ''
    if instance.get('authSecretField'):
        token = json.loads(token)[instance['authSecretField']]
    check(isinstance(token, str), 'Missing authentication field')
    return instance['origin'], token


def main():
    import sys
    check(len(sys.argv) == 1, 'Legacy live target/probe arguments are not accepted; use the isolated owner contract')
    try:
        origin, token = load_instance()
        api_checks(origin, token)
    except Exception as error:
        # Never echo private response bodies, manifest or credential values.
        print(f'API acceptance failed ({type(error).__name__}); inspect private owner evidence', file=sys.stderr)
        return 1
    print('Synthetic API acceptance passed (no browser)')
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
