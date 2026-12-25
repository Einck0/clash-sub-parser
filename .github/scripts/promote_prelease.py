#!/usr/bin/env python3
"""Publish and verify the single rolling prelease Release, metadata last."""

import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile

from build_metadata import expected_metadata
from delivery_identity import BINARY, CHECKSUM, remote_head, verify_binary

IMAGE = "ghcr.io/einck0/clash-sub-parser"
METADATA = "release-metadata.json"
ASSETS = (BINARY, CHECKSUM, METADATA)
CHANNEL_TAG = "prelease"


def gh(*args, missing_ok=False):
    result = subprocess.run(["gh", *args], capture_output=True, text=True, timeout=120)
    if result.returncode:
        # Only the two object lookups opt into absence. A failed asset download
        # (including HTTP 404) is never permission to replace a Release.
        if missing_ok and re.findall(r"\(HTTP (\d+)\)", result.stderr) == ["404"]:
            return None
        raise RuntimeError("GitHub operation failed: " + args[0])
    return result.stdout


def identity():
    if os.environ.get("GITHUB_REF") != "refs/heads/prelease":
        raise ValueError("Refusal: promote_prelease must only run on refs/heads/prelease")
    event = os.environ.get("GITHUB_EVENT_NAME")
    if event not in ("push", "workflow_dispatch"):
        raise ValueError(f"Refusal: promote_prelease unexpected event '{event}'")
    repository = os.environ["GITHUB_REPOSITORY"]
    revision = os.environ["GITHUB_SHA"]
    if not re.fullmatch(r"[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+", repository):
        raise ValueError("Invalid repository")
    if not re.fullmatch(r"[a-f0-9]{40}", revision):
        raise ValueError("Expected complete source SHA")
    return repository, revision


def assert_current_head(revision):
    if remote_head("prelease") != revision:
        print("Prelease stage: stale branch head; stopping promotion", flush=True)
        raise RuntimeError("Prelease source SHA is no longer the remote branch head")


def channel_objects(repository):
    """Validate ownership separately from freshness: the channel can point to an older commit."""
    endpoint = f"repos/{repository}"
    ref = gh("api", f"{endpoint}/git/ref/tags/{CHANNEL_TAG}", missing_ok=True)
    commit = None
    if ref is not None:
        ref = json.loads(ref)
        target = ref["object"]
        commit = target["sha"]
        if (ref["ref"] != f"refs/tags/{CHANNEL_TAG}" or target["type"] != "commit"
                or not re.fullmatch(r"[a-f0-9]{40}", commit)):
            raise ValueError("Unexpected channel tag object")

    response = gh("api", f"{endpoint}/releases/tags/{CHANNEL_TAG}", missing_ok=True)
    if response is None:
        return commit, None
    if commit is None:
        raise ValueError("Prelease Release has no channel tag")
    release = json.loads(response)
    if (release["tag_name"] != CHANNEL_TAG or release["name"] != CHANNEL_TAG
            or release["prerelease"] is not True or release["draft"] is not False
            or not isinstance(release["assets"], list)):
        raise ValueError("Unexpected prelease Release object")
    if release.get("immutable", False) is not False:
        raise ValueError("Immutable Release is not a rolling channel")
    names = [asset["name"] for asset in release["assets"]]
    if not set(names).issubset(ASSETS) or len(set(names)) != len(names):
        raise ValueError("Unknown or duplicate Release assets")
    return commit, release


def verified_assets(commit, release, expected):
    """Return matching metadata (possibly from a prior successful run) or a repairable miss."""
    if (commit != expected["source_sha"] or release is None
            or len(release["assets"]) != len(ASSETS)
            or any(asset.get("state") == "starter" for asset in release["assets"])):
        return None
    with tempfile.TemporaryDirectory(prefix="csp-prelease-check-") as temporary:
        gh("release", "download", CHANNEL_TAG, "--repo", expected["repository"], "--dir", temporary)
        try:
            verify_binary(temporary, expected["binary_sha256"])
            metadata = json.loads(Path(temporary, METADATA).read_bytes())
        except ValueError:
            # Only actual downloaded content mismatches are repairable. Network,
            # authentication and local I/O failures propagate without writes.
            return None
    if not isinstance(metadata, dict) or type(metadata.get("schema")) is not int:
        return None
    run_id, attempt = metadata.get("run_id"), metadata.get("run_attempt")
    if not all(isinstance(v, str) and re.fullmatch(r"[1-9][0-9]*", v) for v in (run_id, attempt)):
        return None
    prior = dict(expected, run_id=run_id, run_attempt=attempt,
                 run_url=f"https://github.com/{expected['repository']}/actions/runs/{run_id}")
    return metadata if metadata == prior else None


def publish(directory):
    print("Prelease stage: validate tested inputs", flush=True)
    repository, revision = identity()
    build = expected_metadata()
    image_digest = os.environ["IMAGE_DIGEST"]
    if not re.fullmatch(r"sha256:[a-f0-9]{64}", image_digest):
        raise ValueError("Invalid image digest")
    checksum = verify_binary(directory, os.environ.get("BINARY_SHA256"))
    run_id = os.environ["GITHUB_RUN_ID"]
    run_attempt = os.environ["GITHUB_RUN_ATTEMPT"]
    if not all(re.fullmatch(r"[1-9][0-9]*", value) for value in (run_id, run_attempt)):
        raise ValueError("Invalid run identity")
    tag = CHANNEL_TAG
    metadata = {
        "schema": 1, "repository": repository, "source_sha": revision, "version": build["version"],
        "tag": tag, "artifact": BINARY, "binary_sha256": checksum,
        "image": f"{IMAGE}@{image_digest}", "image_digest": image_digest,
        "run_id": run_id, "run_attempt": run_attempt,
        "run_url": f"https://github.com/{repository}/actions/runs/{run_id}",
    }
    print("Prelease stage: inspect tag, Release and assets", flush=True)
    commit, release = channel_objects(repository)
    if verified_assets(commit, release, metadata) is not None:
        assert_current_head(revision)
        print("Verified existing rolling prerelease: " + tag)
        return

    # A failed first create can leave just our tag; do not repoint an
    # unrelated orphan. An interrupted update may already have moved the tag.
    if release is None and commit not in (None, revision):
        raise ValueError("Unrecognized orphan prelease tag")
    (directory / METADATA).write_text(json.dumps(metadata, indent=2, sort_keys=True) + "\n")
    # GitHub ignores the Release target for an existing tag. Only the Git
    # ref identifies the commit, including after an interrupted promotion.
    move_tag = commit != revision
    if move_tag:
        print("Prelease stage: update channel tag", flush=True)
        assert_current_head(revision)
        if commit is None:
            gh("api", f"repos/{repository}/git/refs", "-f", f"ref=refs/tags/{tag}", "-f", f"sha={revision}")
        else:
            gh("api", "-X", "PATCH", f"repos/{repository}/git/refs/tags/{tag}",
               "-f", f"sha={revision}", "-F", "force=true")

    if release is None or move_tag:
        action = "create" if release is None else "edit"
        options = ["--verify-tag"] if release is None else []
        print("Prelease stage: " + action + " Release", flush=True)
        assert_current_head(revision)
        gh("release", action, tag, "--repo", repository, *options,
           "--title", tag, "--prerelease", "--latest=false",
           "--notes", "Tested prelease channel artifact and verified runtime image; not a production deployment.")

        # Never replace assets if the channel update did not take effect.
        commit, release = channel_objects(repository)
        if commit != revision or release is None:
            raise ValueError("Prelease object update did not identify the tested commit")

    # gh can upload multiple assets concurrently. Separate calls keep metadata
    # last even on initial creation and allow repair after a partial clobber.
    for asset in ASSETS:
        print("Prelease stage: upload " + asset, flush=True)
        assert_current_head(revision)
        gh("release", "upload", tag, "--repo", repository, "--clobber", str(directory / asset))

    print("Prelease stage: verify published objects and downloads", flush=True)
    commit, release = channel_objects(repository)
    if verified_assets(commit, release, metadata) != metadata:
        raise ValueError("Published release identity verification failed")
    assert_current_head(revision)
    print("Published and verified prelease channel release: " + tag)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=("publish",), default="publish", nargs="?")
    parser.add_argument("--directory", type=Path, default=Path("bin"))
    args = parser.parse_args()
    try:
        publish(args.directory)
    except (KeyError, TypeError, ValueError, RuntimeError, OSError, subprocess.TimeoutExpired) as error:
        raise SystemExit(f"Prerelease failed at stage above ({type(error).__name__}); writes may be partial") from None
