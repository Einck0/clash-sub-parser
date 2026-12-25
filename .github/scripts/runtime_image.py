#!/usr/bin/env python3
"""Verify immutable runtime identity before adding aliases or moving prelease.

Docker/registry are the external boundary. Never rebuild or overwrite an existing
SHA/version tag; only an explicit manifest-not-found permits initial creation.
"""

import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile

from build_metadata import expected_metadata, version_output
from delivery_identity import BINARY, CHECKSUM, remote_head, verify_binary

IMAGE = "ghcr.io/einck0/clash-sub-parser"


def docker(*args):
    result = subprocess.run(["docker", *args], capture_output=True, text=True, timeout=300)
    if result.returncode:
        raise RuntimeError("Docker operation failed: " + args[0])
    return result.stdout


def manifest_digest(ref, missing_ok=False):
    result = subprocess.run(["docker", "buildx", "imagetools", "inspect", ref],
                            capture_output=True, text=True, timeout=120)
    if result.returncode:
        explicit_missing = (f"{ref}: not found" in result.stderr
                            or "manifest unknown" in result.stderr.lower()
                            or "MANIFEST_UNKNOWN" in result.stderr)
        if missing_ok and explicit_missing:
            return None
        raise RuntimeError("Registry identity query failed")
    match = re.search(r"^Digest:\s+(sha256:[a-f0-9]{64})\s*$", result.stdout, re.M)
    if match is None:
        raise ValueError("Registry returned no complete manifest digest")
    return match.group(1)


def refs(identity):
    return f"{IMAGE}:sha-{identity['commit']}", f"{IMAGE}:{identity['version']}"


def guard():
    ref = os.environ["GITHUB_REF"]
    event = os.environ["GITHUB_EVENT_NAME"]
    if not ((ref == "refs/heads/dev" and event == "push") or
            (ref == "refs/heads/prelease" and event in ("push", "workflow_dispatch"))):
        raise ValueError("Runtime publishing is restricted to dev/prelease non-PR runs")


def verify_image(image_digest, identity):
    if not re.fullmatch(r"sha256:[a-f0-9]{64}", image_digest):
        raise ValueError("Invalid image digest")
    pinned = f"{IMAGE}@{image_digest}"
    subprocess.run(["bash", "scripts/cloud-delivery/preflight-pull.sh", "--image", pinned,
                    "--expected-revision", identity["commit"], "--expected-version", identity["version"]],
                   check=True, timeout=300)
    # created is commit time too, not run wall time.
    images = json.loads(docker("image", "inspect", pinned))
    if images[0]["Config"]["Labels"].get("org.opencontainers.image.created") != identity["build_date"]:
        raise ValueError("OCI created does not match commit time")
    expected_binary = os.environ.get("BINARY_SHA256", "")
    if not re.fullmatch(r"[a-f0-9]{64}", expected_binary):
        raise ValueError("Missing or invalid upstream binary SHA-256")
    with tempfile.TemporaryDirectory(prefix="csp-image-verify-") as temporary:
        cid = docker("create", "--network", "none", pinned).strip()
        if not cid:
            raise ValueError("Docker did not return container identity")
        try:
            docker("cp", f"{cid}:/app/csp", str(Path(temporary) / BINARY))
            (Path(temporary) / CHECKSUM).write_bytes(Path("bin", CHECKSUM).read_bytes())
            verify_binary(Path(temporary), expected_binary)
        finally:
            docker("rm", "--volumes", cid)
    if docker("run", "--rm", "--network", "none", pinned, "--version") != version_output(identity):
        raise ValueError("Image binary version does not match source identity")


def output(**values):
    with Path(os.environ["GITHUB_OUTPUT"]).open("a") as target:
        for key, value in values.items():
            target.write(f"{key}={value}\n")


def prepare():
    guard()
    identity = expected_metadata()
    sha_ref, version_ref = refs(identity)
    sha_digest = manifest_digest(sha_ref, missing_ok=True)
    alias_digest = manifest_digest(version_ref, missing_ok=True)
    if sha_digest is None:
        if alias_digest is not None:
            raise ValueError("Version alias exists without target SHA; refusing publication")
        output(image_exists="false", image_digest="")
        return
    if alias_digest is not None and alias_digest != sha_digest:
        raise ValueError("Immutable version alias conflicts with SHA digest")
    output(image_exists="true", image_digest=sha_digest)


def publish_channel(image_digest, identity):
    branch = "dev" if os.environ["GITHUB_REF"] == "refs/heads/dev" else "prelease"
    channel = "latest" if branch == "dev" else "prelease"
    channel_ref = f"{IMAGE}:{channel}"
    previous = manifest_digest(channel_ref, missing_ok=True)
    # Same-ref concurrency is not chronological. This check and the registry
    # write cannot be atomic. A stale prelease must also block the Release job.
    if remote_head(branch) != identity["commit"]:
        if branch == "prelease":
            raise RuntimeError("Prelease source SHA is no longer the remote branch head")
        print("latest skipped as stale: source SHA is no longer the remote dev head")
        return channel, "stale-skipped"
    if previous != image_digest:
        docker("buildx", "imagetools", "create", "--prefer-index=false", "--tag", channel_ref,
               f"{IMAGE}@{image_digest}")
    if manifest_digest(channel_ref) != image_digest:
        raise ValueError(f"{channel.capitalize()} channel readback digest mismatch")
    return channel, "matched" if previous == image_digest else "updated"


def complete():
    guard()
    identity = expected_metadata()
    sha_ref, version_ref = refs(identity)
    state = os.environ.get("IMAGE_REUSED")
    if state not in ("true", "false"):
        raise ValueError("Invalid prepare state")
    reused = state == "true"
    image_digest = os.environ["IMAGE_DIGEST"]
    # Read both identities before ANY alias write, including the rolling channel.
    if manifest_digest(sha_ref) != image_digest:
        raise ValueError("SHA tag differs from expected build digest")
    alias_digest = manifest_digest(version_ref, missing_ok=True)
    if alias_digest is not None and alias_digest != image_digest:
        raise ValueError("Immutable version alias conflicts with expected digest")
    verify_image(image_digest, identity)
    if alias_digest is None:
        docker("buildx", "imagetools", "create", "--prefer-index=false", "--tag", version_ref,
               f"{IMAGE}@{image_digest}")
    for ref in (sha_ref, version_ref):
        if manifest_digest(ref) != image_digest:
            raise ValueError("Immutable alias readback digest mismatch")
    channel, status = publish_channel(image_digest, identity)
    output(image_digest=image_digest)
    with Path(os.environ["GITHUB_STEP_SUMMARY"]).open("a") as summary:
        summary.write(f"Runtime image {'reused and verified' if reused else 'built and verified'}: `{IMAGE}@{image_digest}`\n\n")
        summary.write(f"Version: `{identity['version']}`; SHA tag: `sha-{identity['commit']}`\n\n")
        if not reused:
            summary.write(f"Run tag created: `run-{os.environ['GITHUB_RUN_ID']}-{os.environ['GITHUB_RUN_ATTEMPT']}`\n\n")
        summary.write(f"{channel.capitalize()} channel: **{status}** (`{IMAGE}:{channel}`)\n\n")
        summary.write("No production deployment performed.\n")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("prepare", "complete"))
    args = parser.parse_args()
    {"prepare": prepare, "complete": complete}[args.mode]()
