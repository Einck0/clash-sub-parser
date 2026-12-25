"""Strict identity checks shared by cloud-delivery artifact consumers."""

import argparse
import hashlib
import re
import subprocess
from pathlib import Path

BINARY = "csp-linux-amd64"
CHECKSUM = BINARY + ".sha256"


def artifact_id(value):
    # download-artifact parses IDs as JavaScript numbers. Reject any value
    # which could round to a different artifact before it reaches the action.
    if not re.fullmatch(r"[1-9][0-9]{0,15}", value or "") or int(value) > 2**53 - 1:
        raise ValueError("Invalid uploaded artifact ID")
    return value


def verify_binary(directory, expected_sha256):
    if not re.fullmatch(r"[a-f0-9]{64}", expected_sha256 or ""):
        raise ValueError("Invalid upstream binary SHA-256")
    directory = Path(directory)
    binary = directory / BINARY
    checksum = directory / CHECKSUM
    if any(path.is_symlink() or not path.is_file() for path in (binary, checksum)):
        raise ValueError("Binary artifact or checksum manifest is missing")
    with binary.open("rb") as source:
        actual = hashlib.file_digest(source, "sha256").hexdigest()
    content = checksum.read_bytes()
    if actual != expected_sha256:
        raise ValueError("Binary differs from upstream SHA-256")
    if content not in (f"{actual}  {BINARY}\n".encode(), f"{actual} *{BINARY}\n".encode()):
        raise ValueError("Binary checksum manifest mismatch")
    return actual


def remote_head(branch):
    if branch not in ("dev", "prelease"):
        raise ValueError("Unsupported remote branch")
    ref = f"refs/heads/{branch}"
    result = subprocess.run(["git", "ls-remote", "--exit-code", "--refs", "origin", ref],
                            capture_output=True, text=True, timeout=120)
    if result.returncode:
        raise RuntimeError(f"Remote {branch} head query failed")
    match = re.fullmatch(rf"([a-f0-9]{{40}})\t{re.escape(ref)}\n?", result.stdout)
    if match is None:
        raise ValueError(f"Remote {branch} head query returned no single complete SHA/ref")
    return match.group(1)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("kind", choices=("artifact-id", "binary"))
    parser.add_argument("value")
    args = parser.parse_args()
    if args.kind == "artifact-id":
        print("Downloading artifact ID:", artifact_id(args.value))
    else:
        print("Verified binary SHA256:", verify_binary("bin", args.value))
