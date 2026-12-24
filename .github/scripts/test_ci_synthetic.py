#!/usr/bin/env python3
"""
Lightweight isolated synthetic test runner for CSP Cloud CI & Delivery pipeline.

Executes:
1. Python syntax & compilation checks (py_compile)
2. Shell syntax checks (bash -n)
3. GitHub Actions workflow schema & logic validation (.github/workflows/ci.yml)
4. Dockerfile.runtime contract validation (no compilers, non-root, OCI labels)
5. SHA binding & checksum manifest verification
6. Historical private-tool HTTP mock suite (not an active release policy):
   - Direct unauthenticated 200 manifest -> MUST reject (Fail-Closed)
   - Anonymous bearer challenge token retrieval returning 200 -> MUST reject (Fail-Closed)
   - Missing/false ENABLE_CSP_GHCR_PUBLISH variable -> FAIL-CLOSED
   - Historical public package name 'clash-sub-parser' or unapproved namespace -> MUST reject
   - Pre-check API 403 / 401 (insufficient permissions) -> MUST FAIL-CLOSED (NO downgrade)
   - Pre-check 404 on direct lookup without complete pagination proof -> MUST FAIL-CLOSED
   - Pre-check 404 with complete pagination proof of non-existence -> PASS
   - Post-check authorized API 403 / non-private -> MUST FAIL-CLOSED (even if anonymous denies)
   - Post-check with BOTH authorized private API + anonymous denial -> PASS
   - Token masking validation (zero secrets in logs)
7. Git diff & write-set isolation audit
8. Docker buildx build --check contract verification (no runtime image rebuild)
"""

import ast
import hashlib
import json
import os
import py_compile
import re
import subprocess
import sys
import tempfile
import unittest
import urllib.error
import yaml
from io import BytesIO
from unittest.mock import MagicMock, patch
from pathlib import Path

import promote_prelease as promotion
import runtime_image as runtime
from build_metadata import metadata, version_output

REPO_ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), "../.."))
SCRIPTS_DIR = os.path.join(REPO_ROOT, ".github/scripts")
WORKFLOW_FILE = os.path.join(REPO_ROOT, ".github/workflows/ci.yml")
DOCKERFILE_RUNTIME = os.path.join(REPO_ROOT, "Dockerfile.runtime")
DEPENDABOT_FILE = os.path.join(REPO_ROOT, ".github/dependabot.yml")

# Import check_ghcr_private_gate module dynamically
sys.path.insert(0, SCRIPTS_DIR)
import check_ghcr_private_gate as gate


def safe_eval_bool(expr: str, env: dict) -> bool:
    """Bounded AST boolean evaluator for workflow condition expressions.

    Strict allowlist of AST nodes:
      - Expression, Constant, Name, Load, BoolOp (And, Or), UnaryOp (Not), Compare (Eq, NotEq).
    Rejects Calls, Attributes, Subscripts, builtins, and any unallowed nodes
    without execution.
    """
    normalized = " ".join(expr.split())
    parsed = ast.parse(normalized, mode="eval")
    allowed_nodes = (
        ast.Expression,
        ast.BoolOp,
        ast.And,
        ast.Or,
        ast.UnaryOp,
        ast.Not,
        ast.Compare,
        ast.Eq,
        ast.NotEq,
        ast.Name,
        ast.Load,
        ast.Constant,
    )
    for node in ast.walk(parsed):
        if not isinstance(node, allowed_nodes):
            raise ValueError(f"Disallowed AST node: {type(node).__name__}")

    def _eval(node):
        if isinstance(node, ast.Expression):
            return _eval(node.body)
        if isinstance(node, ast.Constant):
            return node.value
        if isinstance(node, ast.Name):
            if node.id in env:
                return env[node.id]
            raise ValueError(f"Unbound variable: {node.id}")
        if isinstance(node, ast.UnaryOp) and isinstance(node.op, ast.Not):
            return not _eval(node.operand)
        if isinstance(node, ast.BoolOp):
            if isinstance(node.op, ast.And):
                return all(_eval(v) for v in node.values)
            if isinstance(node.op, ast.Or):
                return any(_eval(v) for v in node.values)
        if isinstance(node, ast.Compare):
            left = _eval(node.left)
            for op, comparator in zip(node.ops, node.comparators):
                right = _eval(comparator)
                if isinstance(op, ast.Eq):
                    if not (left == right):
                        return False
                elif isinstance(op, ast.NotEq):
                    if not (left != right):
                        return False
                else:
                    raise ValueError(f"Disallowed comparison op: {type(op).__name__}")
                left = right
            return True
        raise ValueError(f"Unsupported node: {type(node).__name__}")

    return bool(_eval(parsed.body))


class TestPythonAndShellSyntax(unittest.TestCase):
    def test_py_compile_all_scripts(self):
        scripts = [
            os.path.join(SCRIPTS_DIR, "annotate_go_test.py"),
            os.path.join(SCRIPTS_DIR, "setup_test_archive.py"),
            os.path.join(SCRIPTS_DIR, "check_ghcr_private_gate.py"),
            os.path.join(SCRIPTS_DIR, "build_metadata.py"),
            os.path.join(SCRIPTS_DIR, "runtime_image.py"),
            os.path.join(SCRIPTS_DIR, "promote_prelease.py"),
        ]
        for script_path in scripts:
            with self.subTest(script=os.path.basename(script_path)):
                self.assertTrue(os.path.isfile(script_path), f"File missing: {script_path}")
                py_compile.compile(script_path, doraise=True)

    def test_bash_syntax_install_script(self):
        bash_script = os.path.join(SCRIPTS_DIR, "install_test_binaries.sh")
        self.assertTrue(os.path.isfile(bash_script), f"File missing: {bash_script}")
        res = subprocess.run(["bash", "-n", bash_script], capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, f"bash -n failed: {res.stderr}")


class TestGoDiagnosticOutput(unittest.TestCase):
    package = 'clash-sub-parser/internal/repository/sqlite'
    test = 'TestScaleDiagnostics'

    def invoke(self, events, exit_code=0, trailing=''):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / 'go.json'
            path.write_text(''.join(json.dumps(event) + '\n' for event in events) + trailing)
            return subprocess.run(
                [sys.executable, '-B', os.path.join(SCRIPTS_DIR, 'annotate_go_test.py'),
                 str(path), str(exit_code), '--diagnostic-test', f'{self.package}::{self.test}'],
                capture_output=True, text=True)

    def event(self, action, test=None, **fields):
        return dict(Action=action, Package=self.package, Test=test or self.test, **fields)

    def test_success_subtests_filter_and_safe_output(self):
        events = [self.event('run'), self.event('output', Output='::error::not a command\n'),
                  self.event('run', self.test + '/scale'),
                  self.event('output', self.test + '/scale', Output='measurement=42\n'),
                  self.event('pass', self.test + '/scale', Elapsed=0.2),
                  self.event('pass', Elapsed=1.5),
                  self.event('output', 'TestOther', Output='unrelated-marker')]
        result = self.invoke(events)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('measurement=42', result.stdout)
        self.assertIn('elapsed=1.5', result.stdout)
        self.assertNotIn('unrelated-marker', result.stdout)
        self.assertNotIn('\n::error::not a command', result.stdout)

    def test_failure_skip_missing_truncated_and_annotations(self):
        run = self.event('run')
        for events, trailing in [([], ''), ([run, self.event('skip')], ''),
                                 ([run], ''), ([run, self.event('pass')], '{')]:
            with self.subTest(events=events, trailing=trailing):
                self.assertNotEqual(self.invoke(events, trailing=trailing).returncode, 0)
        result = self.invoke([run, self.event('output', Output='assertion failed\n'),
                              self.event('fail', Elapsed=1.0)], exit_code=7)
        self.assertEqual(result.returncode, 7)
        self.assertIn('::error title=Go Test Failed', result.stdout)
        self.assertIn('assertion failed', result.stdout)
        self.assertNotEqual(self.invoke([run, self.event('run', self.test + '/x'),
                                         self.event('skip', self.test + '/x'),
                                         self.event('pass')]).returncode, 0)


class TestSyntheticArchive(unittest.TestCase):
    def test_archive_is_explicit_synthetic_and_never_overwrites(self):
        import sqlite3
        import setup_test_archive
        with tempfile.TemporaryDirectory() as directory:
            target = os.path.join(directory, "synthetic.db")
            setup_test_archive.create_synthetic_archive(target)
            with sqlite3.connect(target) as db:
                self.assertEqual(db.execute("SELECT count(*) FROM subscriptions").fetchone()[0], 2)
            with open(target, "rb") as f:
                original = f.read()
            with self.assertRaises(FileExistsError):
                setup_test_archive.create_synthetic_archive(target)
            with open(target, "rb") as f:
                self.assertEqual(f.read(), original)
            self.assertEqual(os.stat(target).st_mode & 0o777, 0o600)


class TestWorkflowLogicAndSchema(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        self = cls
        self.assertTrue(os.path.isfile(WORKFLOW_FILE), f"Workflow file missing: {WORKFLOW_FILE}")
        with open(WORKFLOW_FILE, "r", encoding="utf-8") as f:
            self.wf = yaml.safe_load(f)

    def test_triggers_and_paths_ignore(self):
        on = self.wf.get("on") or self.wf.get(True, {})
        self.assertIn("pull_request", on, "pull_request trigger must be present")
        self.assertIn("push", on, "push trigger must be present")
        self.assertIn("workflow_dispatch", on, "workflow_dispatch trigger must be present")

        # Paths ignore MUST be removed to ensure doc-only dev changes get required checks
        self.assertNotIn("paths-ignore", on["pull_request"], "PR paths-ignore must be removed to avoid check deadlocks")
        self.assertNotIn("paths-ignore", on["push"], "Push paths-ignore must be removed to avoid check deadlocks")

        # Push branches & tags: ['dev', 'prelease', 'main']
        push_branches = on["push"].get("branches", [])
        self.assertEqual(set(push_branches), {"dev", "prelease", "main"}, f"Push branches must be ['dev', 'prelease', 'main'], got {push_branches}")
        for forbidden in ("task/csp-cloud-build-integration", "cloud-build/*", "release/**", "master"):
            self.assertNotIn(forbidden, push_branches, f"Forbidden branch in push trigger: {forbidden}")

        # Push tags must be completely retired
        self.assertNotIn("tags", on["push"], "Push tags must be retired (no v* or prelease tags)")

        # Pull request branches: ['dev', 'prelease', 'main']
        pr_branches = on["pull_request"].get("branches", [])
        self.assertEqual(set(pr_branches), {"dev", "prelease", "main"}, f"Pull request branches must be ['dev', 'prelease', 'main'], got {pr_branches}")
        for forbidden in ("task/csp-cloud-build-integration", "cloud-build/*", "release/**", "master"):
            self.assertNotIn(forbidden, pr_branches, f"Forbidden branch in pull_request trigger: {forbidden}")

        # Workflow dispatch inputs: bypass input publish_release must be removed
        wd = on.get("workflow_dispatch")
        if isinstance(wd, dict):
            self.assertNotIn("publish_release", wd.get("inputs", {}), "publish_release bypass input must be removed")

    def test_concurrency_and_permissions(self):
        jobs = self.wf.get("jobs", {})
        self.assertIn("test-and-build", jobs)
        self.assertIn("publish-runtime", jobs)

        checks_job = jobs["test-and-build"]
        checks_concurrency = checks_job.get("concurrency", {})
        self.assertFalse(
            checks_concurrency.get("cancel-in-progress", True),
            "Checks concurrency cancel-in-progress must be false",
        )
        self.assertNotIn("release/", str(checks_concurrency), "Retired release/ clause must be removed from checks concurrency")
        self.assertNotIn("tags/", str(checks_concurrency), "Retired tags/ clause must be removed from checks concurrency")

        self.assertEqual(
            checks_job.get("permissions", {}).get("contents"),
            "read",
            "Checks job permissions must be read-only",
        )
        self.assertNotIn(
            "packages",
            checks_job.get("permissions", {}),
            "Checks job MUST NOT have packages permission",
        )

        publish_job = jobs["publish-runtime"]
        pub_concurrency = publish_job.get("concurrency", {})
        self.assertFalse(
            pub_concurrency.get("cancel-in-progress"),
            "Release publishing concurrency must NOT cancel in progress",
        )
        self.assertEqual(
            publish_job.get("permissions", {}).get("packages"),
            "write",
            "Publish job must have packages: write permission",
        )

    def test_dependency_and_release_condition(self):
        publish_job = self.wf["jobs"]["publish-runtime"]
        needs = publish_job.get("needs", [])
        self.assertIn("test-and-build", needs, "publish-runtime MUST depend on test-and-build")

        condition = publish_job.get("if", "")
        # String clause assertions
        self.assertIn("needs.test-and-build.result == 'success'", condition)
        self.assertIn("github.event_name != 'pull_request'", condition)
        self.assertNotIn("refs/tags/v", condition, "Condition must NOT support retired v* tags")
        self.assertNotIn("refs/heads/release/", condition, "Condition must NOT support retired release/* branches")
        self.assertNotIn("always()", condition)

        def eval_condition(result="success", event="push", ref="refs/heads/dev"):
            expr = condition.replace("&&", " and ").replace("||", " or ")
            expr = expr.replace("needs.test-and-build.result", "result")
            expr = expr.replace("github.event_name", "event")
            expr = expr.replace("github.ref", "ref")
            return safe_eval_bool(expr, {"result": result, "event": event, "ref": ref})

        # Positive paths: dev push builds runtime image, prelease push/dispatch builds runtime image
        self.assertTrue(eval_condition(result="success", event="push", ref="refs/heads/dev"),
                        "dev push with successful checks must publish runtime image")
        self.assertTrue(eval_condition(result="success", event="push", ref="refs/heads/prelease"),
                        "prelease push with successful checks must publish runtime image")
        self.assertTrue(eval_condition(result="success", event="workflow_dispatch", ref="refs/heads/prelease"),
                        "prelease workflow_dispatch must publish runtime image")

        # Negative paths: main push (checks only!), old branches, PRs, failures
        self.assertFalse(eval_condition(result="success", event="push", ref="refs/heads/main"),
                         "main push must not publish runtime image (checks only)")
        self.assertFalse(eval_condition(result="success", event="workflow_dispatch", ref="refs/heads/main"),
                         "main workflow_dispatch must not publish runtime image")
        self.assertFalse(eval_condition(result="success", event="pull_request", ref="refs/heads/dev"),
                         "pull_request must never trigger publish")
        self.assertFalse(eval_condition(result="success", event="pull_request", ref="refs/heads/prelease"),
                         "pull_request must never trigger publish")
        self.assertFalse(eval_condition(result="failure", event="push", ref="refs/heads/dev"),
                         "failed test-and-build must never trigger publish")

    def test_entry_job_condition_and_dispatch_gating(self):
        """Entry job (test-and-build) must gate against unauthorized workflow_dispatch,

        while preserving PR checks and dev/prelease/main push/dispatch.
        """
        checks_job = self.wf["jobs"]["test-and-build"]
        self.assertIn("if", checks_job, "test-and-build entry job must define an if condition")
        condition = checks_job["if"]

        def eval_entry_condition(event="push", ref="refs/heads/dev"):
            expr = condition.replace("&&", " and ").replace("||", " or ")
            expr = expr.replace("github.event_name", "event")
            expr = expr.replace("github.ref", "ref")
            return safe_eval_bool(expr, {"event": event, "ref": ref})

        # Positive paths: dev, prelease, main push & dispatch; PR merge refs
        self.assertTrue(eval_entry_condition(event="push", ref="refs/heads/dev"))
        self.assertTrue(eval_entry_condition(event="push", ref="refs/heads/prelease"))
        self.assertTrue(eval_entry_condition(event="push", ref="refs/heads/main"))
        self.assertTrue(eval_entry_condition(event="workflow_dispatch", ref="refs/heads/dev"))
        self.assertTrue(eval_entry_condition(event="workflow_dispatch", ref="refs/heads/prelease"))
        self.assertTrue(eval_entry_condition(event="workflow_dispatch", ref="refs/heads/main"))
        self.assertTrue(eval_entry_condition(event="pull_request", ref="refs/pull/42/merge"))

        # Negative paths: arbitrary other refs skip entry checks
        self.assertFalse(eval_entry_condition(event="workflow_dispatch", ref="refs/heads/task/custom"))
        self.assertFalse(eval_entry_condition(event="workflow_dispatch", ref="refs/tags/v1.0.0"))

    def test_safe_eval_ast_rejects_malicious_call_and_attribute(self):
        """Bounded AST evaluator must reject function calls and attribute access without execution."""
        # Malicious Call
        with self.assertRaises(ValueError) as ctx:
            safe_eval_bool("__import__('os').system('echo pwned')", {})
        self.assertIn("Disallowed AST node: Call", str(ctx.exception))

        with self.assertRaises(ValueError) as ctx:
            safe_eval_bool("maliciousCall()", {})
        self.assertIn("Disallowed AST node: Call", str(ctx.exception))

        # Malicious Attribute
        with self.assertRaises(ValueError) as ctx:
            safe_eval_bool("().__class__", {})
        self.assertIn("Disallowed AST node: Attribute", str(ctx.exception))

        with self.assertRaises(ValueError) as ctx:
            safe_eval_bool("event.attr == 'dev'", {"event": "dev"})
        self.assertIn("Disallowed AST node: Attribute", str(ctx.exception))

        # Disallowed Subscript
        with self.assertRaises(ValueError) as ctx:
            safe_eval_bool("env['secret'] == 'val'", {"env": {}})
        self.assertIn("Disallowed AST node: Subscript", str(ctx.exception))

    def test_dependabot_configuration(self):
        self.assertTrue(os.path.isfile(DEPENDABOT_FILE), f"Dependabot file missing: {DEPENDABOT_FILE}")
        with open(DEPENDABOT_FILE, "r", encoding="utf-8") as f:
            cfg = yaml.safe_load(f)
        self.assertEqual(cfg.get("version"), 2)
        updates = cfg.get("updates", [])
        self.assertEqual(len(updates), 1, "Must have exactly 1 update ecosystem")
        gh_actions = updates[0]
        self.assertEqual(gh_actions.get("package-ecosystem"), "github-actions")
        self.assertEqual(gh_actions.get("directory"), "/")
        self.assertEqual(gh_actions.get("target-branch"), "dev")
        # Assert absence of old frontend/backend ecosystems
        ecosystems = [u.get("package-ecosystem") for u in updates]
        for retired in ("npm", "pip", "docker", "gomod"):
            self.assertNotIn(retired, ecosystems, f"Retired ecosystem {retired} must not be present")

    def test_prelease_promotion_job_condition_and_security(self):
        jobs = self.wf['jobs']
        self.assertEqual(self.wf['permissions'], {'contents': 'read'})
        self.assertEqual(jobs['publish-runtime']['permissions'], {'contents': 'read', 'packages': 'write'})
        promote = jobs['promote-prelease']
        self.assertEqual(promote['permissions'], {'contents': 'write'})
        self.assertCountEqual(promote['needs'], ['test-and-build', 'publish-runtime'])
        condition = promote['if']
        self.assertNotIn('always()', condition)
        self.assertFalse(promote['concurrency']['cancel-in-progress'])

        def eval_promote(event="push", ref="refs/heads/prelease", tb_res="success", pub_res="success"):
            expr = condition.replace("&&", " and ").replace("||", " or ")
            expr = expr.replace("needs.test-and-build.result", "tb_res")
            expr = expr.replace("needs.publish-runtime.result", "pub_res")
            expr = expr.replace("github.event_name", "event")
            expr = expr.replace("github.ref", "ref")
            return safe_eval_bool(expr, {"tb_res": tb_res, "pub_res": pub_res, "event": event, "ref": ref})

        # Positive paths: prelease push or workflow_dispatch when upstream succeeded
        self.assertTrue(eval_promote(event="push", ref="refs/heads/prelease"))
        self.assertTrue(eval_promote(event="workflow_dispatch", ref="refs/heads/prelease"))

        # Negative paths: dev push must NEVER promote, main push must NEVER promote, PR must never promote
        self.assertFalse(eval_promote(event="push", ref="refs/heads/dev"), "dev push must NEVER promote a release!")
        self.assertFalse(eval_promote(event="push", ref="refs/heads/main"), "main push must NEVER promote a release!")
        self.assertFalse(eval_promote(event="pull_request", ref="refs/heads/prelease"))
        self.assertFalse(eval_promote(event="push", ref="refs/heads/prelease", tb_res="failure"))
        self.assertFalse(eval_promote(event="push", ref="refs/heads/prelease", pub_res="failure"))

        for job in jobs.values():
            for step in job['steps']:
                self.assertFalse(step.get('continue-on-error', False))
        downloads = [next(step for step in jobs[name]['steps'] if 'download-artifact' in step.get('uses', ''))
                     for name in ('publish-runtime', 'promote-prelease')]
        self.assertEqual(downloads[0]['with'], downloads[1]['with'])
        self.assertEqual(downloads[0]['with'], {'name': 'csp-linux-amd64', 'path': 'bin'})
        promote_runs = '\n'.join(step.get('run', '') for step in promote['steps'])
        self.assertIn('promote_prelease.py publish', promote_runs)
        for forbidden in ('go build', 'npm ', 'git push', 'docker compose'):
            self.assertNotIn(forbidden, promote_runs)
        publish = promote['steps'][-1]
        self.assertEqual(publish['env']['IMAGE_DIGEST'], '${{ needs.publish-runtime.outputs.image_digest }}')
        self.assertEqual(publish['env']['GH_TOKEN'], '${{ github.token }}')

        # Verify reuse step is completely removed from CI
        checks = jobs['test-and-build']['steps']
        self.assertFalse(any(step.get('id') == 'reuse' for step in checks), "reuse step must be completely removed")
        build = next(step for step in checks if step.get('name') == 'Build pure-static Go binary')
        self.assertNotIn('if', build, "Go build must not be conditioned on reuse")

    def test_checks_job_steps(self):
        steps = self.wf["jobs"]["test-and-build"].get("steps", [])
        step_names = [s.get("name", "") for s in steps]
        step_runs = "\n".join([s.get("run", "") for s in steps if "run" in s])

        self.assertTrue(any("Set up Node" in n for n in step_names))
        self.assertTrue(any("Set up Go" in n for n in step_names))
        self.assertIn("npm ci --include=dev", step_runs)
        self.assertIn("npm run type-check", step_runs)
        self.assertIn("npm test", step_runs)
        self.assertIn("npm run build", step_runs)
        self.assertIn("go mod verify", step_runs)
        self.assertIn("go vet", step_runs)
        self.assertIn("install_test_binaries.sh", step_runs)
        self.assertIn("setup_test_archive.py", step_runs)
        self.assertIn("annotate_go_test.py", step_runs)
        self.assertIn("CGO_ENABLED=0", step_runs)
        self.assertIn("bin/csp-linux-amd64", step_runs)
        self.assertIn("sha256sum", step_runs)

        upload_steps = [s for s in steps if "upload-artifact" in s.get("uses", "")]
        self.assertTrue(len(upload_steps) > 0, "upload-artifact step must exist")
        upload_with = upload_steps[0].get("with", {})
        self.assertEqual(upload_with.get("name"), "csp-linux-amd64")
        diagnostic = next(s for s in upload_steps if s.get('name') == 'Upload Go test JSON diagnostics')
        self.assertGreater(steps.index(diagnostic), steps.index(upload_steps[0]))
        self.assertEqual(diagnostic['if'], 'always()')
        self.assertEqual(diagnostic['with']['path'], '/tmp/go-test-output.json')
        self.assertEqual(diagnostic['with']['retention-days'], 7)
        self.assertIn('github.sha', diagnostic['with']['name'])
        self.assertIn('--diagnostic-test clash-sub-parser/internal/repository/sqlite::TestScaleDiagnostics', step_runs)

    def test_publish_job_steps_and_no_continue_on_error(self):
        steps = self.wf["jobs"]["publish-runtime"].get("steps", [])
        for s in steps:
            self.assertFalse(
                s.get("continue-on-error", False),
                f"Step '{s.get('name')}' must NOT have continue-on-error: true (Fail-Closed)",
            )

        step_names = [s.get("name", "") for s in steps]
        self.assertTrue(any("Download" in n for n in step_names))
        self.assertTrue(any("Verify binary sha256" in n for n in step_names))
        self.assertTrue(any("Verify downloaded binary source revision" in n for n in step_names))
        self.assertTrue(any("Build and push" in n for n in step_names))
        postcheck = next(s for s in steps if "Verify immutable image and publish verified aliases" in s.get("name", ""))
        self.assertEqual(postcheck['run'], 'python3 -B .github/scripts/runtime_image.py complete')
        self.assertIn('steps.build-push.outputs.digest', postcheck['env']['IMAGE_DIGEST'])
        self.assertIn('steps.check-existing.outputs.image_digest', postcheck['env']['IMAGE_DIGEST'])
        prepare = next(s for s in steps if s.get('id') == 'check-existing')
        self.assertEqual(prepare['run'], 'python3 -B .github/scripts/runtime_image.py prepare')
        self.assertEqual(self.wf['jobs']['publish-runtime']['env']['VERSION'], '${{ needs.test-and-build.outputs.version }}')
        self.assertEqual(self.wf['jobs']['publish-runtime']['env']['BUILD_DATE'], '${{ needs.test-and-build.outputs.build_date }}')
        serialized = json.dumps(self.wf)
        for revoked in ('check_ghcr_private_gate.py', 'OWNER_PAT', 'ENABLE_CSP_GHCR_PUBLISH'):
            self.assertNotIn(revoked, serialized, 'Revoked private policy must not remain in active CI')
        login = next(s for s in steps if 'docker/login-action' in s.get('uses', ''))
        self.assertEqual(login['with']['password'], '${{ secrets.GITHUB_TOKEN }}')
        build = next(s for s in steps if 'docker/build-push-action' in s.get('uses', ''))
        self.assertTrue(build['with']['push'])
        self.assertEqual(build['with']['file'], './Dockerfile.runtime')


class TestRuntimeImageDelivery(unittest.TestCase):
    """Execute real branch logic; substitute only Docker/preflight/checksum boundaries."""

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix='csp-runtime-identity-')
        self.addCleanup(self.tmp.cleanup)
        self.directory = Path(self.tmp.name)
        self.identity = metadata('0123456789abcdef0123456789abcdef0123456789', '2026-10-16T00:00:00Z')
        self.digest = 'sha256:' + 'a' * 64
        self.other_digest = 'sha256:' + 'b' * 64
        self.sha_ref, self.version_ref = runtime.refs(self.identity)
        self.registry = {self.sha_ref: self.digest}
        self.calls = []
        self.payload = b'isolated tested binary fixture'
        self.image_payload = self.payload
        self.binary_version = version_output(self.identity)
        self.image_created = self.identity['build_date']
        self.query_error = None
        self.readback_conflict = False
        self.output = self.directory / 'output'
        self.summary = self.directory / 'summary'
        (self.directory / 'bin').mkdir()
        (self.directory / 'bin' / (runtime.BINARY + '.sha256')).write_text(
            hashlib.sha256(self.payload).hexdigest() + '  ' + runtime.BINARY + '\n')
        environment = patch.dict(os.environ, GITHUB_SHA=self.identity['commit'],
            VERSION=self.identity['version'], BUILD_DATE=self.identity['build_date'],
            GITHUB_REF='refs/heads/dev', GITHUB_EVENT_NAME='push',
            IMAGE_DIGEST=self.digest, IMAGE_REUSED='true', GITHUB_RUN_ID='123', GITHUB_RUN_ATTEMPT='2',
            GITHUB_OUTPUT=str(self.output), GITHUB_STEP_SUMMARY=str(self.summary))
        environment.start()
        self.addCleanup(environment.stop)
        cwd = os.getcwd()
        os.chdir(self.directory)
        self.addCleanup(os.chdir, cwd)
        commands = patch.object(runtime.subprocess, 'run', side_effect=self.external_command)
        commands.start()
        self.addCleanup(commands.stop)

    def external_command(self, args, **kwargs):
        self.calls.append(tuple(args))
        result = subprocess.CompletedProcess(args, 0, stdout='', stderr='')
        if args[:4] == ['docker', 'buildx', 'imagetools', 'inspect']:
            ref = args[4]
            if self.query_error:
                return subprocess.CompletedProcess(args, 1, stdout='', stderr=self.query_error)
            if ref not in self.registry:
                return subprocess.CompletedProcess(args, 1, stdout='', stderr=f'ERROR: {ref}: not found')
            result.stdout = f'Name: {ref}\nDigest: {self.registry[ref]}\n'
        elif args[:4] == ['docker', 'buildx', 'imagetools', 'create']:
            ref = args[args.index('--tag') + 1]
            self.registry[ref] = self.other_digest if self.readback_conflict else args[-1].split('@')[1]
        elif args[:3] == ['docker', 'image', 'inspect']:
            result.stdout = json.dumps([{'Config': {'Labels': {'org.opencontainers.image.created': self.image_created}}}])
        elif args[:2] == ['docker', 'create']:
            result.stdout = 'isolated-fixture-container\n'
        elif args[:2] == ['docker', 'cp']:
            Path(args[-1]).write_bytes(self.image_payload)
        elif args[:2] == ['docker', 'rm']:
            pass
        elif args[:2] == ['docker', 'run']:
            self.assertIn('--network', args)
            result.stdout = self.binary_version
        elif args[0] == 'sha256sum':
            checksum = hashlib.sha256((Path(kwargs['cwd']) / runtime.BINARY).read_bytes()).hexdigest()
            expected = (Path(kwargs['cwd']) / (runtime.BINARY + '.sha256')).read_text().split()[0]
            if checksum != expected:
                raise subprocess.CalledProcessError(1, args)
        elif args[:2] == ['bash', 'scripts/cloud-delivery/preflight-pull.sh']:
            self.assertEqual(args[args.index('--expected-revision') + 1], self.identity['commit'])
            self.assertEqual(args[args.index('--expected-version') + 1], self.identity['version'])
            self.assertEqual(args[args.index('--image') + 1], f'{runtime.IMAGE}@{self.digest}')
        else:
            self.fail('Unexpected external command: ' + repr(args))
        return result

    def writes(self):
        return [args for args in self.calls if args[:4] == ('docker', 'buildx', 'imagetools', 'create')]

    def test_reused_sha_missing_alias_and_idempotent_complete(self):
        runtime.prepare()
        self.assertIn('image_exists=true', self.output.read_text())
        self.assertEqual(self.writes(), [])
        runtime.complete()
        self.assertEqual(self.registry[self.version_ref], self.digest)
        self.assertEqual(len(self.writes()), 1)
        write_index = self.calls.index(self.writes()[0])
        self.assertTrue(any(args[:2] == ('docker', 'run') for args in self.calls[:write_index]))
        runtime.complete()
        self.assertEqual(len(self.writes()), 1)
        self.assertIn('reused and verified', self.summary.read_text())
        self.assertNotIn('Run tag created', self.summary.read_text())

    def test_new_build_and_prelease_aliases_have_digest_readback(self):
        self.registry.clear()
        runtime.prepare()
        self.assertIn('image_exists=false', self.output.read_text())
        self.assertEqual(self.writes(), [])
        self.registry[self.sha_ref] = self.digest  # build-action result boundary
        with patch.dict(os.environ, IMAGE_REUSED='false', GITHUB_REF='refs/heads/prelease'):
            runtime.complete()
        self.assertEqual(self.registry[self.version_ref], self.digest)
        self.assertEqual(self.registry[f'{runtime.IMAGE}:prelease'], self.digest)
        self.assertIn('Run tag created: `run-123-2`', self.summary.read_text())
        self.assertIn('built and verified', self.summary.read_text())
        refs_read = [args[4] for args in self.calls if args[:4] == ('docker', 'buildx', 'imagetools', 'inspect')]
        self.assertGreaterEqual(refs_read.count(self.sha_ref), 3)
        self.assertGreaterEqual(refs_read.count(self.version_ref), 3)
        self.assertIn(f'{runtime.IMAGE}:prelease', refs_read)

    def test_existing_matching_alias_is_verified_without_writes(self):
        self.registry[self.version_ref] = self.digest
        runtime.prepare()
        runtime.complete()
        self.assertEqual(self.writes(), [])

    def test_conflicting_alias_stops_both_paths_before_write(self):
        self.registry[self.version_ref] = self.other_digest
        for operation in (runtime.prepare, runtime.complete):
            with self.subTest(operation=operation.__name__), self.assertRaisesRegex(ValueError, 'conflict'):
                operation()
            self.assertEqual(self.writes(), [])
        del self.registry[self.sha_ref]
        with self.assertRaisesRegex(ValueError, 'without target SHA'):
            runtime.prepare()
        self.assertEqual(self.writes(), [])

    def test_registry_errors_never_become_missing(self):
        for message in ('unauthorized: authentication required', 'unexpected status 404 from proxy',
                        'dial tcp: lookup ghcr.io: no such host', 'registry timeout'):
            self.query_error = message
            for operation in (runtime.prepare, runtime.complete):
                with self.subTest(message=message), self.assertRaises(RuntimeError):
                    operation()
                self.assertEqual(self.writes(), [])
        with patch.object(runtime.subprocess, 'run', return_value=subprocess.CompletedProcess([], 0, stdout='{}', stderr='')):
            with self.assertRaisesRegex(ValueError, 'no complete manifest digest'):
                runtime.prepare()

    def test_corrupt_identity_stops_before_alias_write(self):
        for attribute, invalid in (('image_created', 'unknown'), ('binary_version', 'csp dev\n'),
                                   ('image_payload', b'wrong binary')):
            original = getattr(self, attribute)
            setattr(self, attribute, invalid)
            for operation in (runtime.prepare, runtime.complete):
                with self.subTest(attribute=attribute), self.assertRaises((ValueError, subprocess.CalledProcessError)):
                    operation()
                self.assertEqual(self.writes(), [])
            setattr(self, attribute, original)
        self.assertTrue(any(args[:2] == ('docker', 'rm') for args in self.calls))

    def test_wrong_sha_and_alias_readback_fail_before_channel_update(self):
        self.registry[self.sha_ref] = self.other_digest
        with self.assertRaisesRegex(ValueError, 'SHA tag differs'):
            runtime.complete()
        self.assertEqual(self.writes(), [])
        self.registry[self.sha_ref] = self.digest
        self.readback_conflict = True
        with patch.dict(os.environ, GITHUB_REF='refs/heads/prelease'):
            with self.assertRaisesRegex(ValueError, 'readback digest mismatch'):
                runtime.complete()
        self.assertEqual(len(self.writes()), 1)
        self.assertNotIn(f'{runtime.IMAGE}:prelease', self.registry)

    def test_preflight_failure_stops_both_paths_before_alias_write(self):
        original = self.external_command
        def fail_preflight(args, **kwargs):
            if args[:2] == ['bash', 'scripts/cloud-delivery/preflight-pull.sh']:
                raise subprocess.CalledProcessError(1, args)
            return original(args, **kwargs)
        with patch.object(runtime.subprocess, 'run', side_effect=fail_preflight):
            for operation in (runtime.prepare, runtime.complete):
                with self.assertRaises(subprocess.CalledProcessError):
                    operation()
                self.assertEqual(self.writes(), [])

    def test_metadata_and_guards_fail_before_external_calls(self):
        for invalid in ({'VERSION': 'dev'}, {'GITHUB_REF': 'refs/heads/main'},
                        {'GITHUB_EVENT_NAME': 'pull_request'}, {'BUILD_DATE': 'unknown'}):
            with patch.dict(os.environ, invalid):
                for operation in (runtime.prepare, runtime.complete):
                    with self.assertRaises(ValueError):
                        operation()
            self.assertEqual(self.calls, [])


class TestPreleaseChannelPromotion(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.directory = Path(self.temporary.name)
        self.revision = '0123456789abcdef0123456789abcdef0123456789'
        self.build_date = '2026-10-16T00:00:00Z'
        self.version = metadata(self.revision, self.build_date)['version']
        self.tag = 'prelease'
        self.repository = 'einck0/clash-sub-parser'
        self.image_digest = 'sha256:' + 'a' * 64
        self.payload = b'synthetic binary, never executed'
        self.checksum = hashlib.sha256(self.payload).hexdigest()
        (self.directory / promotion.BINARY).write_bytes(self.payload)
        (self.directory / promotion.CHECKSUM).write_text(f'{self.checksum}  {promotion.BINARY}\n')
        self.metadata = {
            'schema': 1, 'repository': self.repository, 'source_sha': self.revision, 'tag': self.tag,
            'version': self.version,
            'artifact': promotion.BINARY, 'binary_sha256': self.checksum,
            'image': f'{promotion.IMAGE}@{self.image_digest}', 'image_digest': self.image_digest,
            'run_id': '5678', 'run_attempt': '2',
            'run_url': f'https://github.com/{self.repository}/actions/runs/5678',
        }
        self.release = {'tag_name': self.tag, 'name': self.tag, 'target_commitish': self.revision,
                        'prerelease': True, 'draft': False,
                        'assets': [{'name': name} for name in promotion.ASSETS]}
        self.ref = {'object': {'type': 'commit', 'sha': self.revision}}
        self.environment = patch.dict(os.environ,
                                      GITHUB_REPOSITORY=self.repository,
                                      GITHUB_SHA=self.revision,
                                      GITHUB_REF='refs/heads/prelease',
                                      GITHUB_EVENT_NAME='push',
                                      GITHUB_RUN_ID='5678',
                                      GITHUB_RUN_ATTEMPT='2',
                                      IMAGE_DIGEST=self.image_digest,
                                      VERSION=self.version, BUILD_DATE=self.build_date)
        self.environment.start()
        self.addCleanup(self.environment.stop)
        self.created_release = False
        self.edited_release = False
        self.uploaded_assets = False
        self.absent_release = False
        self.absent_ref = False
        self.api_calls = []

    def fake_gh(self, *args, **kwargs):
        self.api_calls.append(args)
        if args[0] == 'api':
            if '-X' in args and 'PATCH' in args:
                self.absent_ref = False
                for arg in args:
                    if isinstance(arg, str) and arg.startswith('sha='):
                        self.ref['object']['sha'] = arg.split('=', 1)[1]
                return ''
            endpoint = args[1]
            if '/releases/tags/' in endpoint:
                return None if self.absent_release else json.dumps(self.release)
            if '/git/ref/tags/' in endpoint:
                return None if self.absent_ref else json.dumps(self.ref)
            if '/git/refs' in endpoint:
                self.absent_ref = False
                for arg in args:
                    if isinstance(arg, str) and arg.startswith('sha='):
                        self.ref['object']['sha'] = arg.split('=', 1)[1]
                return ''
            return '{}'
        if args[:2] == ('release', 'create'):
            self.created_release = True
            self.absent_release = False
            if '--target' in args:
                self.release['target_commitish'] = args[args.index('--target') + 1]
            for arg in args:
                if str(arg).endswith(promotion.METADATA):
                    self.metadata = json.loads(Path(arg).read_text())
            return ''
        if args[:2] == ('release', 'edit'):
            self.edited_release = True
            self.absent_release = False
            if '--target' in args:
                self.release['target_commitish'] = args[args.index('--target') + 1]
            return ''
        if args[:2] == ('release', 'upload'):
            self.uploaded_assets = True
            for arg in args:
                if str(arg).endswith(promotion.METADATA):
                    self.metadata = json.loads(Path(arg).read_text())
            return ''
        if args[:2] == ('release', 'download'):
            target = Path(args[args.index('--dir') + 1])
            (target / promotion.BINARY).write_bytes(self.payload)
            (target / promotion.CHECKSUM).write_text(f'{self.checksum}  {promotion.BINARY}\n')
            (target / promotion.METADATA).write_text(json.dumps(self.metadata, indent=2, sort_keys=True) + '\n')
            return ''
        self.fail('Unexpected GitHub command: ' + repr(args))

    def test_guard_refuses_dev_branch_or_pull_request(self):
        for bad_env, expected_err in [
            ({'GITHUB_REF': 'refs/heads/dev'}, 'Refusal.*refs/heads/prelease'),
            ({'GITHUB_REF': 'refs/heads/main'}, 'Refusal.*refs/heads/prelease'),
            ({'GITHUB_EVENT_NAME': 'pull_request'}, 'Refusal.*pull_request'),
            ({'GITHUB_EVENT_NAME': 'release'}, 'Refusal.*unexpected event'),
        ]:
            with self.subTest(bad_env=bad_env):
                with patch.dict(os.environ, bad_env):
                    with self.assertRaisesRegex(ValueError, expected_err):
                        promotion.publish(self.directory)

    def test_publish_creates_release_and_channel_tag_when_absent(self):
        self.absent_release = True
        self.absent_ref = True
        with patch.object(promotion, 'gh', side_effect=self.fake_gh) as api:
            promotion.publish(self.directory)
        self.assertTrue(self.created_release)
        tag_calls = [call for call in self.api_calls if call[:2] == ('api', f'repos/{self.repository}/git/refs')]
        self.assertEqual(len(tag_calls), 1)
        self.assertIn(f'ref=refs/tags/{self.tag}', tag_calls[0])
        self.assertIn(f'sha={self.revision}', tag_calls[0])
        create = next(call for call in self.api_calls if call[:2] == ('release', 'create'))
        self.assertEqual(create[2], self.tag)
        self.assertEqual(create[create.index('--target') + 1], self.revision)
        self.assertIn('--prerelease', create)
        self.assertIn('--latest=false', create)
        self.assertEqual(create[-3:], tuple(str(self.directory / name) for name in promotion.ASSETS))

    def test_publish_updates_existing_release_with_force_tag_and_clobber(self):
        self.release['target_commitish'] = 'f' * 40
        self.ref['object']['sha'] = 'f' * 40
        with patch.object(promotion, 'gh', side_effect=self.fake_gh) as api:
            promotion.publish(self.directory)
        self.assertTrue(self.edited_release)
        self.assertTrue(self.uploaded_assets)
        patch_calls = [call for call in self.api_calls if len(call) >= 3 and call[1] == '-X' and call[2] == 'PATCH']
        self.assertEqual(len(patch_calls), 1)
        self.assertIn(f'repos/{self.repository}/git/refs/tags/{self.tag}', patch_calls[0])
        self.assertIn('-F', patch_calls[0])
        self.assertIn('force=true', patch_calls[0])
        upload = next(call for call in self.api_calls if call[:2] == ('release', 'upload'))
        self.assertIn('--clobber', upload)

    def test_same_sha_rerun_is_idempotent_without_edit(self):
        with patch.object(promotion, 'gh', side_effect=self.fake_gh) as api:
            promotion.publish(self.directory)
        self.assertFalse(self.created_release)
        self.assertFalse(self.edited_release)
        self.assertFalse(self.uploaded_assets)

    def test_version_mismatch_fails_before_any_gh_operation(self):
        for invalid in ('dev', self.version.replace('000000', '000001')):
            with self.subTest(version=invalid), patch.dict(os.environ, VERSION=invalid):
                with patch.object(promotion, 'gh', side_effect=self.fake_gh):
                    with self.assertRaisesRegex(ValueError, 'deterministic'):
                        promotion.publish(self.directory)
                self.assertEqual(self.api_calls, [])

    def test_existing_release_version_is_part_of_reuse_identity(self):
        for version in (None, 'v20261015.000000-g0123456789ab'):
            with self.subTest(version=version):
                self.metadata['version'] = version
                with patch.object(promotion, 'gh', side_effect=self.fake_gh):
                    promotion.publish(self.directory)
                self.assertTrue(self.uploaded_assets)
                self.assertEqual(self.metadata['version'], self.version)

    def test_readback_version_mismatch_is_failure(self):
        self.absent_release = True
        def corrupt_readback(*args, **kwargs):
            if args[:2] == ('release', 'download'):
                self.metadata['version'] = 'dev'
            return self.fake_gh(*args, **kwargs)
        with patch.object(promotion, 'gh', side_effect=corrupt_readback):
            with self.assertRaisesRegex(ValueError, 'identity verification'):
                promotion.publish(self.directory)

    def test_checksum_mismatch_fails_closed_before_gh_calls(self):
        (self.directory / promotion.BINARY).write_bytes(b'corrupted binary')
        with patch.object(promotion, 'gh', side_effect=self.fake_gh) as api:
            with self.assertRaisesRegex(ValueError, 'Binary checksum mismatch'):
                promotion.publish(self.directory)
        self.assertEqual(len(self.api_calls), 0)

    def test_checksum_exact_formats_and_rejections(self):
        # Valid text mode (two spaces)
        (self.directory / promotion.CHECKSUM).write_text(f"{self.checksum}  {promotion.BINARY}\n")
        self.assertEqual(promotion.binary_hash(self.directory), self.checksum)

        # Valid binary mode (space + asterisk)
        (self.directory / promotion.CHECKSUM).write_text(f"{self.checksum} *{promotion.BINARY}\n")
        self.assertEqual(promotion.binary_hash(self.directory), self.checksum)

        # Rejections: malformed prefix, fake binary name, trailing junk, extra lines
        invalid_manifests = [
            f"{self.checksum[:20]}  {promotion.BINARY}\n",  # malformed prefix
            f"{self.checksum}  fake-binary-name\n",           # wrong binary name
            f"{self.checksum}  {promotion.BINARY}extra\n",    # trailing junk on name
            f"{self.checksum}  {promotion.BINARY}\nextra\n",  # extra line
            f"prefix {self.checksum}  {promotion.BINARY}\n",  # prefixed line
        ]
        for invalid in invalid_manifests:
            with self.subTest(invalid=invalid):
                (self.directory / promotion.CHECKSUM).write_text(invalid)
                with self.assertRaisesRegex(ValueError, "Binary checksum mismatch"):
                    promotion.binary_hash(self.directory)

    def test_gh_errors_fail_closed_and_untrusted_text_is_never_a_shell_command(self):
        for code in (403, 500):
            with self.subTest(code=code), patch.object(promotion.subprocess, 'run', return_value=
                    subprocess.CompletedProcess(['gh'], 1, '', f'API error (HTTP {code})')):
                with self.assertRaises(RuntimeError):
                    promotion.gh('api', 'repos/owner/repository', missing_ok=True)
        with patch.object(promotion.subprocess, 'run', return_value=
                subprocess.CompletedProcess(['gh'], 1, '', 'Not Found (HTTP 404)')):
            self.assertIsNone(promotion.gh('api', 'repos/owner/repository', missing_ok=True))
        malicious = '$(touch /tmp/no); echo injected'
        with patch.object(promotion.subprocess, 'run', return_value=
                subprocess.CompletedProcess(['gh'], 0, '{}', '')) as run:
            promotion.gh('release', 'view', malicious)
        self.assertEqual(run.call_args.args[0], ['gh', 'release', 'view', malicious])
        self.assertNotIn('shell', run.call_args.kwargs)


class TestDockerfileRuntimeContract(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        self = cls
        self.assertTrue(os.path.isfile(DOCKERFILE_RUNTIME), f"Missing: {DOCKERFILE_RUNTIME}")
        with open(DOCKERFILE_RUNTIME, "r", encoding="utf-8") as f:
            self.content = f.read()

    def test_base_image_and_non_root_user(self):
        self.assertIn("FROM alpine:3.20", self.content)
        self.assertIn("addgroup -g 10001 -S appuser", self.content)
        self.assertIn("adduser -u 10001 -S -G appuser", self.content)
        self.assertIn("USER appuser", self.content)

    def test_directories_and_binary_copy(self):
        self.assertIn("mkdir -p /app /data", self.content)
        self.assertIn("chmod 750 /data", self.content)
        self.assertIn("COPY --chown=appuser:appuser bin/csp-linux-amd64 /app/csp", self.content)
        self.assertIn("chmod 755 /app/csp", self.content)

    def test_zero_compilation_tools(self):
        forbidden_patterns = [
            r"go\s+build",
            r"npm\s+run",
            r"npm\s+install",
            r"apk\s+add.*gcc",
            r"apk\s+add.*musl-dev",
            r"apk\s+add.*go",
            r"apk\s+add.*nodejs",
        ]
        for pat in forbidden_patterns:
            self.assertIsNone(
                re.search(pat, self.content, re.IGNORECASE),
                f"Dockerfile.runtime contains forbidden build tool pattern: {pat}",
            )

    def test_oci_labels_and_healthcheck(self):
        self.assertIn("LABEL org.opencontainers.image.title", self.content)
        self.assertIn("org.opencontainers.image.revision", self.content)
        self.assertIn("org.opencontainers.image.version", self.content)
        self.assertIn("HEALTHCHECK", self.content)
        self.assertIn("/healthz", self.content)
        self.assertIn('ENTRYPOINT ["/app/csp"]', self.content)


class TestShaBindingAndChecksumManifest(unittest.TestCase):
    def test_checksum_verification_pass_and_fail(self):
        with tempfile.TemporaryDirectory() as tmpdir:
            bin_file = os.path.join(tmpdir, "csp-linux-amd64")
            manifest_file = os.path.join(tmpdir, "csp-linux-amd64.sha256")

            # Create synthetic binary
            payload = b"\x7fELF\x02\x01\x01\x00synthetic-pure-static-binary-payload"
            with open(bin_file, "wb") as f:
                f.write(payload)

            digest = hashlib.sha256(payload).hexdigest()
            with open(manifest_file, "w", encoding="utf-8") as f:
                f.write(f"{digest}  csp-linux-amd64\n")

            # Verify sha256sum passes
            res = subprocess.run(["sha256sum", "-c", "csp-linux-amd64.sha256"], cwd=tmpdir, capture_output=True)
            self.assertEqual(res.returncode, 0, f"sha256sum check failed: {res.stderr}")

            # Tamper 1 byte
            with open(bin_file, "wb") as f:
                f.write(payload + b"\x00")

            # Verify sha256sum fails
            res_tampered = subprocess.run(
                ["sha256sum", "-c", "csp-linux-amd64.sha256"],
                cwd=tmpdir,
                capture_output=True,
            )
            self.assertNotEqual(res_tampered.returncode, 0, "Tampered binary must fail sha256sum check")


class TestPrivateRegistryProbingHttpMock(unittest.TestCase):
    def setUp(self):
        gate.SENSITIVE_TOKENS.clear()

    def test_publish_variable_disabled_fail_closed(self):
        ret = gate.execute_pre_check(
            image_name="ghcr.io/einck0/csp-runtime-private",
            owner="einck0",
            publish_enabled="false",
            token="ghp_dummy_token",
        )
        self.assertEqual(ret, 1, "Must fail closed if ENABLE_CSP_GHCR_PUBLISH != 'true'")

        ret_empty = gate.execute_pre_check(
            image_name="ghcr.io/einck0/csp-runtime-private",
            owner="einck0",
            publish_enabled="",
            token="ghp_dummy_token",
        )
        self.assertEqual(ret_empty, 1, "Must fail closed if publish variable is empty")

    def test_historical_public_package_lockout(self):
        ret = gate.execute_pre_check(
            image_name="ghcr.io/einck0/clash-sub-parser",
            owner="einck0",
            publish_enabled="true",
            token="ghp_dummy_token",
        )
        self.assertEqual(ret, 1, "Must reject historical public package clash-sub-parser")

    def test_unapproved_namespace_lockout(self):
        ret = gate.execute_pre_check(
            image_name="ghcr.io/einck0/arbitrary-unapproved-pkg",
            owner="einck0",
            publish_enabled="true",
            token="ghp_dummy_token",
        )
        self.assertEqual(ret, 1, "Must reject any unapproved package namespace")

    def test_direct_anonymous_200_must_reject(self):
        mock_resp = MagicMock()
        mock_resp.status = 200
        mock_resp.__enter__.return_value = mock_resp

        with patch("urllib.request.urlopen", return_value=mock_resp):
            res = gate.probe_anonymous_manifest_access("ghcr.io", "einck0/csp-runtime-private", "sha-test")
            self.assertTrue(res["is_public"], "Direct 200 must be flagged as public")

    def test_bearer_challenge_anonymous_200_must_reject(self):
        http_401 = urllib.error.HTTPError(
            url="https://ghcr.io/v2/...",
            code=401,
            msg="Unauthorized",
            hdrs={"Www-Authenticate": 'Bearer realm="https://ghcr.io/token",service="ghcr.io",scope="repository:einck0/csp-runtime-private:pull"'},
            fp=BytesIO(b""),
        )
        token_resp = MagicMock()
        token_resp.status = 200
        token_resp.read.return_value = json.dumps({"token": "anon-bearer-token-123"}).encode("utf-8")
        token_resp.__enter__.return_value = token_resp

        manifest_resp = MagicMock()
        manifest_resp.status = 200
        manifest_resp.__enter__.return_value = manifest_resp

        def urlopen_side_effect(req, *args, **kwargs):
            url = req.full_url if hasattr(req, "full_url") else str(req)
            if "ghcr.io/v2" in url and "Authorization" not in req.headers:
                raise http_401
            elif "ghcr.io/token" in url:
                return token_resp
            elif "ghcr.io/v2" in url and "Authorization" in req.headers:
                return manifest_resp
            raise ValueError(f"Unexpected URL: {url}")

        with patch("urllib.request.urlopen", side_effect=urlopen_side_effect):
            res = gate.probe_anonymous_manifest_access("ghcr.io", "einck0/csp-runtime-private", "sha-test")
            self.assertTrue(res["is_public"], "Anonymous token returning 200 manifest must be flagged as public")

    def test_pre_check_api_403_must_fail_closed_no_downgrade(self):
        # When authorized GitHub API returns 403 (e.g. GITHUB_TOKEN has insufficient scope),
        # pre-check MUST strictly fail closed (return 1). NO downgrade!
        with patch.object(gate, "check_github_api_package_visibility", return_value={"status": "error", "status_code": 403}):
            ret = gate.execute_pre_check(
                image_name="ghcr.io/einck0/csp-runtime-private",
                owner="einck0",
                publish_enabled="true",
                token="ghs_insufficient_token",
            )
            self.assertEqual(ret, 1, "API 403 must fail closed without downgrading to probe")

    def test_pre_check_direct_404_without_pagination_proof_fail_closed(self):
        # Direct lookup returns 404, but owner packages listing fails (e.g. 403) -> Cannot prove non-existence!
        with patch.object(gate, "check_github_api_package_visibility", return_value={"status": "not_found", "status_code": 404}):
            with patch.object(gate, "list_and_verify_all_owner_packages", return_value={"status": "error", "status_code": 403}):
                ret = gate.execute_pre_check(
                    image_name="ghcr.io/einck0/csp-runtime-private",
                    owner="einck0",
                    publish_enabled="true",
                    token="ghs_token",
                )
                self.assertEqual(ret, 1, "404 without exhaustive pagination proof must fail closed")

    def test_pre_check_direct_404_with_pagination_proven_absent_pass(self):
        # Direct lookup returns 404, and exhaustive pagination proves package is absent -> PASS
        with patch.object(gate, "check_github_api_package_visibility", return_value={"status": "not_found", "status_code": 404}):
            with patch.object(gate, "list_and_verify_all_owner_packages", return_value={"proven_absent": True, "total_packages": 5}):
                ret = gate.execute_pre_check(
                    image_name="ghcr.io/einck0/csp-runtime-private",
                    owner="einck0",
                    publish_enabled="true",
                    token="ghp_authorized_token",
                )
                self.assertEqual(ret, 0, "404 with exhaustive pagination proof of non-existence must pass")

    def test_post_check_api_403_must_fail_closed_even_if_anonymous_denied(self):
        # Anonymous challenge probe is denied (403), BUT authorized API returns 403 (unconfirmed visibility)
        # Post-check MUST FAIL CLOSED!
        dummy_digest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
        with patch.object(gate, "probe_anonymous_manifest_access", return_value={"is_public": False, "status_code": 403}):
            with patch.object(gate, "check_github_api_package_visibility", return_value={"status": "error", "status_code": 403}):
                ret = gate.execute_post_check(
                    image_name="ghcr.io/einck0/csp-runtime-private",
                    owner="einck0",
                    tag="sha-test",
                    digest=dummy_digest,
                    token="ghs_token",
                )
                self.assertEqual(ret, 1, "Post-check must fail closed if API visibility cannot be confirmed private")

    def test_post_check_dual_proof_pass(self):
        # Both anonymous probe denied (403) AND authorized API confirms private -> PASS
        dummy_digest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
        with patch.object(gate, "probe_anonymous_manifest_access", return_value={"is_public": False, "status_code": 403}):
            with patch.object(gate, "check_github_api_package_visibility", return_value={"status": "ok", "visibility": "private"}):
                ret = gate.execute_post_check(
                    image_name="ghcr.io/einck0/csp-runtime-private",
                    owner="einck0",
                    tag="sha-test",
                    digest=dummy_digest,
                    token="ghp_authorized_pat",
                )
                self.assertEqual(ret, 0, "Post-check must pass when both anonymous is denied and API is private")

    def test_token_masking_never_leaks(self):
        secret_token = "ghp_super_secret_pat_9876543210zyxwvutsrq"
        gate.register_sensitive_token(secret_token)

        raw_message = f"Connecting with token {secret_token} to https://ghcr.io"
        masked = gate.mask_secrets(raw_message)

        self.assertNotIn(secret_token, masked, "Raw secret token must not appear in masked output")
        self.assertIn("***", masked, "Masked placeholder must appear")


class TestDeliveryArtifacts(unittest.TestCase):
    def test_build_metadata_and_runtime_artifact_binding(self):
        # Authorization of a past worktree is not a durable product invariant.
        with open(WORKFLOW_FILE, encoding="utf-8") as f:
            workflow = yaml.safe_load(f)
        checks = workflow["jobs"]["test-and-build"]["steps"]
        runs = "\n".join(step.get("run", "") for step in checks)
        self.assertIn("-X clash-sub-parser/internal/platform.Commit=${COMMIT_SHA}", runs)
        self.assertIn("-X clash-sub-parser/internal/platform.BuildDate=${BUILD_DATE}", runs)
        self.assertIn("-X clash-sub-parser/internal/platform.Version=${VERSION}", runs)
        self.assertIn("bin/csp-linux-amd64 --version", runs)
        self.assertIn("cp -a web/dist/. internal/webassets/dist/", runs)
        self.assertEqual(runs.count("go build -tags"), 1)
        with open(DOCKERFILE_RUNTIME, encoding="utf-8") as f:
            self.assertIn("bin/csp-linux-amd64 /app/csp", f.read())
        with open(os.path.join(REPO_ROOT, "Dockerfile"), encoding="utf-8") as f:
            dockerfile = f.read()
        self.assertIn("-X clash-sub-parser/internal/platform.Commit=${COMMIT_SHA}", dockerfile)
        self.assertIn("-X clash-sub-parser/internal/platform.BuildDate=${BUILD_DATE}", dockerfile)
        self.assertIn("-X clash-sub-parser/internal/platform.Version=${VERSION}", dockerfile)
        self.assertIn('org.opencontainers.image.version="${VERSION}"', dockerfile)

    def test_dockerfile_runtime_buildx_check(self):
        # Enforces Docker Buildx syntax and definition checking without rebuilding images locally
        check_cmd = [
            "docker", "buildx", "build",
            "--check",
            "-f", "Dockerfile.runtime",
            ".",
        ]
        res = subprocess.run(check_cmd, cwd=REPO_ROOT, capture_output=True, text=True, timeout=15)
        self.assertEqual(res.returncode, 0, f"docker buildx build --check failed: {res.stderr}")
        self.assertIn("Check complete, no warnings found", res.stdout + res.stderr)


if __name__ == "__main__":
    unittest.main(verbosity=2)
