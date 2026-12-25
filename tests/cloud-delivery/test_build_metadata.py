"""Execute the real CI and development-Docker Go build recipes, without Docker/network.

The runtime-only image consumes the CI artifact; it must not rebuild it. These
checks exercise the two compilation entries and their CLI metadata, not merely
whether a linker variable name appears in a file.
"""

import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
COMMIT = "0123456789abcdef0123456789abcdef01234567"
BUILD_DATE = "2026-10-16T00:00:00Z"
VERSION = "v20261016.000000-g0123456789ab"
sys.path.insert(0, str(ROOT / ".github/scripts"))
from build_metadata import metadata, source_metadata, expected_metadata, version_output
from unittest.mock import patch


class TestBuildMetadata(unittest.TestCase):
    def test_deterministic_metadata_from_git_committer_time(self):
        with tempfile.TemporaryDirectory(prefix="csp-source-metadata-") as tmp:
            env = os.environ.copy()
            env.update(GIT_AUTHOR_NAME="Fixture", GIT_AUTHOR_EMAIL="fixture@example.invalid",
                       GIT_COMMITTER_NAME="Fixture", GIT_COMMITTER_EMAIL="fixture@example.invalid",
                       GIT_AUTHOR_DATE="2025-01-01T00:00:00Z", GIT_COMMITTER_DATE=BUILD_DATE)
            subprocess.run(["git", "init", "-q", tmp], check=True, env=env)
            subprocess.run(["git", "-C", tmp, "commit", "--allow-empty", "-qm", "metadata fixture"], check=True, env=env)
            revision = subprocess.check_output(["git", "-C", tmp, "rev-parse", "HEAD"], text=True).strip()
            for branch in ("dev", "prelease"):
                subprocess.run(["git", "-C", tmp, "checkout", "-qB", branch], check=True)
                with patch("build_metadata.subprocess.check_output", side_effect=lambda command, **kw: subprocess.run(
                        ["git", "-C", tmp, *command[1:]], check=True, capture_output=True, text=True).stdout):
                    self.assertEqual(source_metadata(revision), metadata(revision, BUILD_DATE))
            self.assertEqual(metadata(COMMIT, BUILD_DATE)["version"], VERSION)

    def test_invalid_metadata_rejected(self):
        for commit, created in (("dev", BUILD_DATE), (COMMIT.upper(), BUILD_DATE),
                                (COMMIT, "2026-02-30T00:00:00Z"), (COMMIT, "2026-10-16T00:00:00+00:00")):
            with self.subTest(commit=commit, created=created), self.assertRaises(ValueError):
                metadata(commit, created)
        with patch.dict(os.environ, GITHUB_SHA=COMMIT, BUILD_DATE=BUILD_DATE, VERSION="dev"):
            with self.assertRaises(ValueError):
                expected_metadata()

    def test_docker_formal_metadata_failure_precedes_compiler(self):
        recipe = re.search(r'^RUN if \[ "\$VERSION/.*?(?=\n\n)',
                           (ROOT / 'Dockerfile').read_text(), re.S | re.M)
        self.assertIsNotNone(recipe)
        with tempfile.TemporaryDirectory(prefix='csp-invalid-build-metadata-') as tmp:
            marker = Path(tmp) / 'compiler-called'
            compiler = Path(tmp) / 'go'
            compiler.write_text('#!/bin/sh\ntouch "$COMPILER_MARKER"\nexit 0\n')
            compiler.chmod(0o700)
            for invalid in ({'VERSION': 'dev'}, {'COMMIT_SHA': 'bad'},
                            {'BUILD_DATE': '2026-02-30T00:00:00Z'}, {'BUILD_DATE': 'unknown'}):
                env = os.environ.copy()
                env.update(VERSION=VERSION, COMMIT_SHA=COMMIT, BUILD_DATE=BUILD_DATE,
                           COMPILER_MARKER=str(marker), PATH=tmp + os.pathsep + env['PATH'])
                env.update(invalid)
                result = subprocess.run(['bash', '-euc', recipe.group(0).removeprefix('RUN ')],
                                        cwd=ROOT, env=env, capture_output=True, text=True, timeout=10)
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertFalse(marker.exists(), 'invalid formal metadata must fail before compilation')


class TestBuildEntries(unittest.TestCase):
    def test_static_binary_version_from_supported_build_entries(self):
        workflow = (ROOT / ".github/workflows/ci.yml").read_text()
        ci_recipe = re.search(
            r"      - name: Build pure-static Go binary\n        env:.*?\n        run: \|\n(.*?)(?=\n      - name:)",
            workflow, re.S,
        )
        self.assertIsNotNone(ci_recipe, "CI compilation recipe missing")
        docker_recipe = re.search(
            r"^RUN if \[ \"\$VERSION/.*?(?=\n\n)", (ROOT / "Dockerfile").read_text(), re.S | re.M,
        )
        self.assertIsNotNone(docker_recipe, "Docker compilation recipe missing")
        for entry, recipe in (("CI", ci_recipe.group(1)), ("Dockerfile", docker_recipe.group(0))):
            with self.subTest(entry=entry), tempfile.TemporaryDirectory(prefix="csp-build-version-") as tmp:
                binary = Path(tmp) / "csp"
                if entry == "CI":
                    # Preserve the build command verbatim, substituting only the
                    # runner-provided SHA/time/output boundary (no runner writes).
                    command = next(line.strip() for line in recipe.splitlines() if " go build " in line)
                    command = command.replace("${{ github.sha }}", COMMIT).replace("bin/csp-linux-amd64", str(binary))
                else:
                    # Execute the real Docker metadata validation and linker recipe.
                    command = recipe.removeprefix("RUN ").replace("/src/bin/csp", str(binary))
                env = os.environ.copy()
                env.update(
                    CGO_ENABLED="0", GOOS="linux", GOARCH="amd64",
                    VERSION=VERSION, COMMIT_SHA=COMMIT, BUILD_DATE=BUILD_DATE,
                    GOPROXY="off", GOSUMDB="off", GOTOOLCHAIN="local",
                )
                build = subprocess.run(["bash", "-euc", command], cwd=ROOT, env=env, capture_output=True, text=True, timeout=300)
                self.assertEqual(build.returncode, 0, f"{entry} build failed: {build.stdout}\n{build.stderr}")
                for args in (("--version",), ("-v",), ("version",)):
                    version = subprocess.run([str(binary), *args], cwd=tmp, env=env, capture_output=True, text=True, timeout=10)
                    self.assertEqual(version.returncode, 0, version.stderr)
                    self.assertEqual(version.stdout, version_output(metadata(COMMIT, BUILD_DATE)))
                elf = subprocess.run(["readelf", "-l", str(binary)], capture_output=True, text=True, timeout=10)
                self.assertEqual(elf.returncode, 0, elf.stderr)
                self.assertNotIn("INTERP", elf.stdout, "binary must have no dynamic ELF interpreter")
                print(f"{entry}: static binary --version asserted: {version.stdout.strip()}", flush=True)


if __name__ == "__main__":
    unittest.main(verbosity=2)
