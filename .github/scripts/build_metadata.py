#!/usr/bin/env python3
"""Deterministic source identity shared by CI and delivery consumers."""

import argparse
from datetime import datetime, timezone
import os
from pathlib import Path
import re
import subprocess


def metadata(revision, created):
    if not re.fullmatch(r"[a-f0-9]{40}", revision):
        raise ValueError("Expected complete lowercase source SHA")
    if not re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z", created):
        raise ValueError("Expected UTC RFC3339 commit time")
    timestamp = datetime.strptime(created, "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc)
    version = f"v{timestamp.strftime('%Y%m%d.%H%M%S')}-g{revision[:12]}"
    return {"version": version, "commit": revision, "build_date": created}


def source_metadata(revision):
    actual = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
    if actual != revision:
        raise ValueError("Checkout does not match expected source SHA")
    epoch = subprocess.check_output(["git", "show", "-s", "--format=%ct", revision], text=True).strip()
    if not re.fullmatch(r"[0-9]+", epoch):
        raise ValueError("Invalid Git committer timestamp")
    created = datetime.fromtimestamp(int(epoch), timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    return metadata(revision, created)


def expected_metadata():
    result = metadata(os.environ["GITHUB_SHA"], os.environ["BUILD_DATE"])
    if os.environ["VERSION"] != result["version"]:
        raise ValueError("Version does not match deterministic source identity")
    return result


def version_output(identity):
    return f"csp {identity['version']} (commit: {identity['commit']}, built: {identity['build_date']})\n"


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--revision", required=True)
    args = parser.parse_args()
    result = source_metadata(args.revision)
    output = "".join(f"{key}={value}\n" for key, value in result.items())
    if os.environ.get("GITHUB_OUTPUT"):
        with Path(os.environ["GITHUB_OUTPUT"]).open("a") as target:
            target.write(output)
    print(output, end="")
