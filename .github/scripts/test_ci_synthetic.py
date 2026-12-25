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

import delivery_identity as delivery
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
            os.path.join(SCRIPTS_DIR, "delivery_identity.py"),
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

        checks_job = jobs["build-and-check"]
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
        for result in ('failure', 'cancelled', 'skipped', ''):
            self.assertFalse(eval_condition(result=result))
            self.assertFalse(eval_condition(result=result, ref='refs/heads/prelease'))
        self.assertFalse(eval_condition(event='workflow_dispatch', ref='refs/heads/dev'))
        self.assertFalse(eval_condition(event='release', ref='refs/heads/prelease'))

    def test_entry_job_condition_and_dispatch_gating(self):
        """Entry job (test-and-build) must gate against unauthorized workflow_dispatch,

        while preserving PR checks and dev/prelease/main push/dispatch.
        """
        jobs = self.wf['jobs']
        condition = jobs['build-and-check']['if']
        self.assertEqual(condition, jobs['dns-race']['if'])
        self.assertEqual(jobs['test-and-build']['if'], f'always() && ({condition})')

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
        for result in ('failure', 'cancelled', 'skipped', ''):
            self.assertFalse(eval_promote(tb_res=result))
            self.assertFalse(eval_promote(pub_res=result))
        self.assertFalse(eval_promote(event='release'))

        for job in jobs.values():
            self.assertFalse(job.get('continue-on-error', False))
            for step in job['steps']:
                self.assertFalse(step.get('continue-on-error', False))
        downloads = [next(step for step in jobs[name]['steps'] if 'download-artifact' in step.get('uses', ''))
                     for name in ('publish-runtime', 'promote-prelease')]
        self.assertEqual(downloads[0]['with'], downloads[1]['with'])
        self.assertEqual(downloads[0]['with'], {'artifact-ids': '${{ needs.test-and-build.outputs.artifact_id }}', 'merge-multiple': True, 'path': 'bin'})
        promote_runs = '\n'.join(step.get('run', '') for step in promote['steps'])
        self.assertIn('promote_prelease.py publish', promote_runs)
        for forbidden in ('go build', 'npm ', 'git push', 'docker compose'):
            self.assertNotIn(forbidden, promote_runs)
        publish = promote['steps'][-1]
        self.assertEqual(publish['env']['IMAGE_DIGEST'], '${{ needs.publish-runtime.outputs.image_digest }}')
        self.assertEqual(publish['env']['GH_TOKEN'], '${{ github.token }}')

        # Verify reuse step is completely removed from CI
        checks = jobs['build-and-check']['steps']
        self.assertFalse(any(step.get('id') == 'reuse' for step in checks), "reuse step must be completely removed")
        build = next(step for step in checks if step.get('name') == 'Build pure-static Go binary')
        self.assertNotIn('if', build, "Go build must not be conditioned on reuse")

    def test_parallel_checks_keep_their_prerequisites(self):
        jobs = self.wf['jobs']
        self.assertFalse(self.wf['concurrency']['cancel-in-progress'])
        self.assertIn('github.ref', self.wf['concurrency']['group'])
        self.assertIn('github.sha', jobs['publish-runtime']['concurrency']['group'])
        self.assertEqual(jobs['promote-prelease']['concurrency']['group'], 'prelease-promotion')
        for name in ('build-and-check', 'dns-race', 'publish-runtime', 'promote-prelease'):
            job = jobs[name]
            checkout = job['steps'][0]
            self.assertEqual(checkout['uses'], 'actions/checkout@v4')
            self.assertEqual(checkout['with']['ref'], '${{ github.sha }}')
            self.assertNotIn('always()', job['if'])
            if name in ('build-and-check', 'dns-race'):
                self.assertNotIn('needs', job)
                self.assertEqual(job['permissions'], {'contents': 'read'})
                go = next(s['with'] for s in job['steps'] if s.get('uses') == 'actions/setup-go@v5')
                self.assertEqual(go['go-version-file'], 'go.mod')
                self.assertIs(go['cache'], True)
                paths = go.get('cache-dependency-path', 'go.sum').splitlines()
                self.assertEqual(paths, ['go.mod', 'go.sum'] if name == 'dns-race' else ['go.sum'])
        race = jobs['dns-race']['steps']
        self.assertFalse(any('if' in s for s in race))
        self.assertEqual([line for s in race for line in s.get('run', '').splitlines()], [
            'go mod verify',
            'go test -race -tags "with_quic with_wireguard" ./internal/probe/dnsplan ./internal/probe/dnsruntime',
            'go test -race -tags "with_quic with_wireguard" ./internal/application/probe -run '
            "'^(TestDNSRuntimeManualAndPeriodicConsumeSavedRevision|TestServiceShutdownJoinsProducerPersistenceTail)$'",
        ])
        steps = jobs['build-and-check']['steps']
        self.assertEqual(steps[1]['id'], 'build-meta')
        self.assertEqual(steps[1]['run'], 'python3 -B .github/scripts/build_metadata.py --revision "${{ github.sha }}"')
        node = next(s['with'] for s in steps if s.get('uses') == 'actions/setup-node@v4')
        self.assertEqual((node['cache'], node['cache-dependency-path']), ('npm', 'web/package-lock.json'))
        commands = '\n'.join(s.get('run', '') for s in steps if 'if' not in s)
        self.assertNotIn('go test -race', commands)
        metadata_cmd = 'PYTHONPATH=tests/cloud-delivery python3 -B -m unittest -v test_build_metadata.'
        sequence = [metadata_cmd + 'TestBuildMetadata', 'test_ci_synthetic.py', 'test_cloud_delivery.py',
                    'npm ci --include=dev', 'npm run type-check', 'npm test', 'npm run build',
                    'rm -rf internal/webassets/dist', 'cp -a web/dist/. internal/webassets/dist/',
                    'go mod verify', 'go vet', 'install_test_binaries.sh', 'setup_test_archive.py',
                    'go test -json -v -tags "with_quic with_wireguard" ./...', 'TEST_EXIT=$?',
                    'annotate_go_test.py', 'exit "$TEST_EXIT"', 'exit "$DIAGNOSTIC_EXIT"',
                    metadata_cmd + 'TestBuildEntries', 'go build -tags', 'test "$(id -u)" -ne 0',
                    'CSP_DNS_TEST_BINARY="$PWD/bin/csp-linux-amd64" go test -count=1 -v -tags '
                    '"with_quic with_wireguard" ./internal/probe/dnsruntime -run \'^TestWorker\'',
                    'readelf -l bin/csp-linux-amd64', 'sha256sum csp-linux-amd64', 'sha256sum -c']
        positions = [commands.index(command) for command in sequence]
        self.assertEqual(positions, sorted(positions))

    def test_artifact_binding_across_full_and_downstream_reruns(self):
        jobs = self.wf['jobs']
        producer = jobs['build-and-check']
        steps = {s['id']: s for s in producer['steps'] if 'id' in s}
        self.assertEqual(steps['upload-binary']['uses'], 'actions/upload-artifact@v4')
        self.assertEqual(steps['upload-binary']['with']['path'].splitlines(),
                         ['bin/csp-linux-amd64', 'bin/csp-linux-amd64.sha256'])
        self.assertIn('binary_sha256=', steps['binary-identity']['run'])
        self.assertEqual(producer['outputs']['binary_sha256'], '${{ steps.binary-identity.outputs.binary_sha256 }}')
        self.assertEqual(producer['outputs']['artifact_id'], '${{ steps.upload-binary.outputs.artifact-id }}')
        for name in ('publish-runtime', 'promote-prelease'):
            consumer = jobs[name]['steps']
            check_id, download, check_hash = consumer[1:4]
            self.assertEqual(download['uses'], 'actions/download-artifact@v4')
            self.assertTrue(all('if' not in s for s in consumer[:4]))
            self.assertEqual(check_id['run'], 'python3 -B .github/scripts/delivery_identity.py artifact-id "$ARTIFACT_ID"')
            self.assertEqual(check_id['env']['ARTIFACT_ID'], download['with']['artifact-ids'])
            self.assertEqual(check_hash['env']['EXPECTED_BINARY_SHA256'], '${{ needs.test-and-build.outputs.binary_sha256 }}')
            self.assertEqual(check_hash['run'].splitlines()[0],
                             'python3 -B .github/scripts/delivery_identity.py binary "$EXPECTED_BINARY_SHA256"')
            self.assertEqual(consumer[-1]['env']['BINARY_SHA256'], check_hash['env']['EXPECTED_BINARY_SHA256'])
            # Re-run failed jobs retains attempt 1's upload, unlike re-run all.
            for upstream, attempt, expected in (('101', '1', '101'), ('101', '2', '101'), ('202', '2', '202')):
                outputs = {'${{ needs.test-and-build.outputs.artifact_id }}': upstream,
                           '${{ github.run_attempt }}': attempt}
                self.assertEqual(delivery.artifact_id(outputs[download['with']['artifact-ids']]), expected)
        for bad in ('', '0', '-1', '12,34', '1.0', '02', ' 12', '12\n', 'NaN', '9007199254740993'):
            with self.subTest(value=bad), self.assertRaises(ValueError):
                delivery.artifact_id(bad)

    def test_producer_output_and_consumer_verification_on_replaced_artifact(self):
        jobs = self.wf['jobs']
        producer = next(s for s in jobs['build-and-check']['steps'] if s.get('id') == 'binary-identity')
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / 'bin').mkdir()
            binary = root / 'bin' / delivery.BINARY
            output = root / 'output'
            binary.write_bytes(b'original upload')
            expected = hashlib.sha256(binary.read_bytes()).hexdigest()
            env = {'PATH': os.defpath, 'GITHUB_OUTPUT': str(output)}
            subprocess.run(['bash', '-e', '-c', producer['run']], env=env, cwd=root, check=True, timeout=10)
            self.assertEqual(output.read_text(), f'binary_sha256={expected}\n')
            self.assertEqual(delivery.verify_binary(binary.parent, expected), expected)
            # A different, internally consistent archive (wrong upload ID) must
            # fail the real verification command before chmod or execution.
            binary.write_bytes(b'other upload')
            subprocess.run(['bash', '-e', '-c', producer['run']], env=env, cwd=root, check=True, timeout=10)
            env['EXPECTED_BINARY_SHA256'] = expected
            for name in ('publish-runtime', 'promote-prelease'):
                recipe = jobs[name]['steps'][3]['run'].replace('.github/scripts/', SCRIPTS_DIR + '/')
                result = subprocess.run(['bash', '-e', '-c', recipe], env=env, cwd=root,
                                        capture_output=True, text=True, timeout=10)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn('Binary differs from upstream', result.stderr)
                self.assertFalse(os.access(binary, os.X_OK))

    def test_checks_job_steps(self):
        steps = self.wf["jobs"]["build-and-check"].get("steps", [])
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
        self.assertEqual(upload_with.get("name"), "csp-linux-amd64-${{ github.run_attempt }}")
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
        self.assertEqual(postcheck['env']['IMAGE_DIGEST'],
                         '${{ steps.check-existing.outputs.image_digest || steps.build-push.outputs.digest }}')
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
        self.assertEqual(build['if'], "steps.check-existing.outputs.image_exists == 'false'")
        self.assertEqual(postcheck['env']['IMAGE_REUSED'], '${{ steps.check-existing.outputs.image_exists }}')
        validate = next(s for s in steps if s.get('id') == 'validate-state')
        self.assertEqual(validate['env'], {'EXISTS': '${{ steps.check-existing.outputs.image_exists }}',
                                           'DIGEST': '${{ steps.check-existing.outputs.image_digest }}'})
        self.assertLess(steps.index(prepare), steps.index(validate))
        self.assertLess(steps.index(validate), steps.index(build))
        digest = 'sha256:' + 'a' * 64
        for state, value, allowed in [('true', digest, True), ('false', '', True), ('', '', False),
                                      ('FALSE', '', False), ('false', digest, False), ('true', '', False)]:
            with self.subTest(state=state, value=value), tempfile.TemporaryDirectory() as tmp:
                result = subprocess.run(['bash', '-e', '-c', validate['run']], cwd=tmp,
                                        env={'EXISTS': state, 'DIGEST': value}, timeout=5)
                self.assertEqual(result.returncode == 0, allowed)
        self.assertLess(steps.index(build), steps.index(postcheck))
        self.assertTrue(build['with']['push'])
        self.assertEqual(build['with']['file'], './Dockerfile.runtime')


class TestRuntimeImageDelivery(unittest.TestCase):
    """Execute real branch logic; substitute only Git/Docker/preflight boundaries."""

    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix='csp-runtime-identity-')
        self.addCleanup(self.tmp.cleanup)
        self.directory = Path(self.tmp.name)
        self.identity = metadata('0123456789abcdef0123456789abcdef01234567', '2026-10-16T00:00:00Z')
        self.digest = 'sha256:' + 'a' * 64
        self.other_digest = 'sha256:' + 'b' * 64
        self.sha_ref, self.version_ref = runtime.refs(self.identity)
        self.latest_ref = f'{runtime.IMAGE}:latest'
        self.registry = {self.sha_ref: self.digest, self.latest_ref: self.digest}
        self.git_query = ('git', 'ls-remote', '--exit-code', '--refs', 'origin', 'refs/heads/dev')
        self.prelease_git_query = ('git', 'ls-remote', '--exit-code', '--refs', 'origin', 'refs/heads/prelease')
        self.git_stdout = self.identity['commit'] + '\trefs/heads/dev\n'
        self.git_error = False
        self.git_timeout = False
        self.calls = []
        self.payload = b'isolated tested binary fixture'
        self.image_payload = self.payload
        self.binary_version = version_output(self.identity)
        self.image_created = self.identity['build_date']
        self.query_error = None
        self.query_errors = {}
        self.query_outputs = {}
        self.readback_conflict = False
        self.readback_conflicts = set()
        self.output = self.directory / 'output'
        self.summary = self.directory / 'summary'
        (self.directory / 'bin').mkdir()
        (self.directory / 'bin' / (runtime.BINARY + '.sha256')).write_text(
            hashlib.sha256(self.payload).hexdigest() + '  ' + runtime.BINARY + '\n')
        environment = patch.dict(os.environ, GITHUB_SHA=self.identity['commit'],
            VERSION=self.identity['version'], BUILD_DATE=self.identity['build_date'],
            GITHUB_REF='refs/heads/dev', GITHUB_EVENT_NAME='push',
            IMAGE_DIGEST=self.digest, IMAGE_REUSED='true', BINARY_SHA256=hashlib.sha256(self.payload).hexdigest(),
            GITHUB_RUN_ID='123', GITHUB_RUN_ATTEMPT='2',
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
        if tuple(args) in (self.git_query, self.prelease_git_query):
            self.assertEqual(kwargs, {'capture_output': True, 'text': True, 'timeout': 120})
            if self.git_timeout:
                raise subprocess.TimeoutExpired(args, 120)
            result.returncode = 1 if self.git_error else 0
            result.stdout = self.git_stdout.replace('refs/heads/dev', args[-1])
        elif args[:4] == ['docker', 'buildx', 'imagetools', 'inspect']:
            ref = args[4]
            error = self.query_error or self.query_errors.get(ref)
            if error:
                return subprocess.CompletedProcess(args, 1, stdout='', stderr=error)
            if ref in self.query_outputs:
                result.stdout = self.query_outputs[ref]
                return result
            if ref not in self.registry:
                return subprocess.CompletedProcess(args, 1, stdout='', stderr=f'ERROR: {ref}: not found')
            result.stdout = f'Name: {ref}\nDigest: {self.registry[ref]}\n'
        elif args[:4] == ['docker', 'buildx', 'imagetools', 'create']:
            ref = args[args.index('--tag') + 1]
            conflict = self.readback_conflict or ref in self.readback_conflicts
            self.registry[ref] = self.other_digest if conflict else args[-1].split('@')[1]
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
        elif args[:2] == ['bash', 'scripts/cloud-delivery/preflight-pull.sh']:
            self.assertEqual(args[args.index('--expected-revision') + 1], self.identity['commit'])
            self.assertEqual(args[args.index('--expected-version') + 1], self.identity['version'])
            self.assertEqual(args[args.index('--image') + 1], f'{runtime.IMAGE}@{self.digest}')
        else:
            self.fail('Unexpected external command: ' + repr(args))
        return result

    def writes(self):
        return [args for args in self.calls if args[:4] == ('docker', 'buildx', 'imagetools', 'create')]

    def assert_one_image_check(self):
        for command in (('bash', 'scripts/cloud-delivery/preflight-pull.sh'), ('docker', 'image'),
                        ('docker', 'create'), ('docker', 'cp'), ('docker', 'rm'), ('docker', 'run')):
            self.assertEqual(sum(args[:2] == command for args in self.calls), 1, command)

    def test_reused_sha_missing_alias_and_idempotent_complete(self):
        runtime.prepare()
        self.assertIn('image_exists=true', self.output.read_text())
        self.assertEqual(self.calls, [('docker', 'buildx', 'imagetools', 'inspect', ref)
                                      for ref in (self.sha_ref, self.version_ref)])
        runtime.complete()
        self.assert_one_image_check()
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
        self.assert_one_image_check()
        self.assertEqual(self.registry[self.version_ref], self.digest)
        self.assertEqual(self.registry[f'{runtime.IMAGE}:prelease'], self.digest)
        self.assertIn('Run tag created: `run-123-2`', self.summary.read_text())
        self.assertIn('built and verified', self.summary.read_text())
        refs_read = [args[4] for args in self.calls if args[:4] == ('docker', 'buildx', 'imagetools', 'inspect')]
        self.assertGreaterEqual(refs_read.count(self.sha_ref), 3)
        self.assertGreaterEqual(refs_read.count(self.version_ref), 3)
        self.assertIn(f'{runtime.IMAGE}:prelease', refs_read)
        self.assertNotIn(self.latest_ref, refs_read)
        self.assertNotIn(self.latest_ref, self.registry)
        self.assertIn(self.prelease_git_query, self.calls)
        self.assertNotIn(self.git_query, self.calls)
        self.assertNotIn('Latest channel:', self.summary.read_text())

    def test_existing_matching_alias_is_verified_without_writes(self):
        self.registry[self.version_ref] = self.digest
        runtime.prepare()
        runtime.complete()
        self.assertEqual(self.writes(), [])

    def test_dev_push_new_build_updates_latest_after_immutable_readback(self):
        self.registry.clear()
        runtime.prepare()
        self.assertIn('image_exists=false', self.output.read_text())
        self.assertEqual(self.writes(), [])
        self.registry[self.sha_ref] = self.digest  # build-action result boundary
        with patch.dict(os.environ, IMAGE_REUSED='false'):
            runtime.complete()
        latest_write = ('docker', 'buildx', 'imagetools', 'create', '--prefer-index=false',
                        '--tag', self.latest_ref, f'{runtime.IMAGE}@{self.digest}')
        self.assertEqual(self.writes()[-1], latest_write)
        self.assertEqual(len(self.writes()), 2)  # readable version, then latest
        git_index = self.calls.index(self.git_query)
        self.assertEqual(self.calls[git_index + 1], latest_write)
        self.assertEqual(self.calls[git_index - 1],
                         ('docker', 'buildx', 'imagetools', 'inspect', self.latest_ref))
        before_latest = self.calls[:git_index - 1]
        self.assertEqual(before_latest[-2:], [
            ('docker', 'buildx', 'imagetools', 'inspect', self.sha_ref),
            ('docker', 'buildx', 'imagetools', 'inspect', self.version_ref)])
        self.assertTrue(any(args[:2] == ('docker', 'run') for args in before_latest))
        self.assertEqual(self.calls[git_index + 2],
                         ('docker', 'buildx', 'imagetools', 'inspect', self.latest_ref))
        self.assertEqual(self.registry[self.latest_ref], self.digest)
        self.assertEqual(self.output.read_text().splitlines()[-1], f'image_digest={self.digest}')
        self.assertIn('Latest channel: **updated**', self.summary.read_text())
        self.assertIn('built and verified', self.summary.read_text())
        self.assertIn('Run tag created: `run-123-2`', self.summary.read_text())
        self.assertNotIn(f'{runtime.IMAGE}:prelease', self.registry)

    def test_reused_dev_latest_exact_missing_or_different_digest_updates_and_reads_back(self):
        self.registry[self.version_ref] = self.digest
        for previous in (None, self.other_digest):
            with self.subTest(previous=previous):
                self.calls.clear()
                self.summary.write_text('')
                if previous is None:
                    self.registry.pop(self.latest_ref, None)
                else:
                    self.registry[self.latest_ref] = previous
                runtime.complete()
                self.assertEqual(self.writes(), [
                    ('docker', 'buildx', 'imagetools', 'create', '--prefer-index=false',
                     '--tag', self.latest_ref, f'{runtime.IMAGE}@{self.digest}')])
                self.assertEqual(self.calls[-1],
                                 ('docker', 'buildx', 'imagetools', 'inspect', self.latest_ref))
                self.assertEqual(self.registry[self.latest_ref], self.digest)
                self.assertEqual(self.registry[self.sha_ref], self.digest)
                self.assertEqual(self.registry[self.version_ref], self.digest)
                self.assertIn('Latest channel: **updated**', self.summary.read_text())
                self.assertIn('reused and verified', self.summary.read_text())
                self.assertNotIn('Run tag created', self.summary.read_text())

    def test_matching_latest_is_idempotent_without_writes(self):
        self.registry[self.version_ref] = self.digest
        runtime.complete()
        runtime.complete()
        self.assertEqual(self.writes(), [])
        latest_reads = [args for args in self.calls if args ==
                        ('docker', 'buildx', 'imagetools', 'inspect', self.latest_ref)]
        self.assertEqual(len(latest_reads), 4)  # lookup + readback for each completion
        self.assertEqual(self.calls.count(self.git_query), 2)
        self.assertEqual(self.registry[self.latest_ref], self.digest)
        self.assertIn('Latest channel: **matched**', self.summary.read_text())

    def test_old_dev_sha_skips_latest_and_completes_immutable_delivery(self):
        self.registry[self.version_ref] = self.digest
        self.registry[self.latest_ref] = self.other_digest
        self.git_stdout = 'f' * 40 + '\trefs/heads/dev\n'
        runtime.complete()
        self.assertEqual(self.writes(), [])
        self.assertEqual(self.registry[self.latest_ref], self.other_digest)
        self.assertEqual(self.calls[-1], self.git_query)
        self.assertIn(f'image_digest={self.digest}', self.output.read_text())
        self.assertIn('Latest channel: **stale-skipped**', self.summary.read_text())
        self.assertIn('reused and verified', self.summary.read_text())

    def test_remote_dev_query_errors_and_malformed_results_fail_closed(self):
        self.registry[self.version_ref] = self.digest
        self.registry[self.latest_ref] = self.other_digest
        self.git_error = True
        with self.assertRaisesRegex(RuntimeError, 'Remote dev head query failed'):
            runtime.complete()
        self.git_error = False
        self.git_timeout = True
        with self.assertRaises(subprocess.TimeoutExpired):
            runtime.complete()
        self.git_timeout = False
        for malformed in ('', self.identity['commit'][:12] + '\trefs/heads/dev\n',
                          'z' * 40 + '\trefs/heads/dev\n',
                          self.identity['commit'] + '\trefs/heads/main\n',
                          self.git_stdout * 2, self.git_stdout + '\n',
                          self.identity['commit'] + ' refs/heads/dev\n'):
            self.git_stdout = malformed
            with self.subTest(output=malformed), self.assertRaisesRegex(ValueError, 'single complete SHA/ref'):
                runtime.complete()
        self.assertEqual(self.writes(), [])
        self.assertEqual(self.registry[self.latest_ref], self.other_digest)
        self.assertFalse(self.output.exists())
        self.assertFalse(self.summary.exists())

    def test_latest_registry_query_errors_fail_closed(self):
        self.registry[self.version_ref] = self.digest
        for error in ('unauthorized: authentication required', 'unexpected status 404 from proxy',
                      'dial tcp: lookup ghcr.io: no such host', 'registry timeout', 'unexpected error'):
            self.query_errors[self.latest_ref] = error
            with self.subTest(error=error), self.assertRaisesRegex(RuntimeError, 'Registry identity query failed'):
                runtime.complete()
        self.query_errors.clear()
        for malformed in ('{}', 'Digest: sha256:abc\n'):
            self.query_outputs[self.latest_ref] = malformed
            with self.subTest(output=malformed), self.assertRaisesRegex(ValueError, 'no complete manifest digest'):
                runtime.complete()
        self.assertEqual(self.writes(), [])
        self.assertNotIn(self.git_query, self.calls)
        self.assertEqual(self.registry[self.latest_ref], self.digest)
        self.assertFalse(self.output.exists())
        self.assertFalse(self.summary.exists())

    def test_latest_readback_conflict_fails_completion(self):
        self.registry[self.version_ref] = self.digest
        del self.registry[self.latest_ref]
        self.readback_conflicts.add(self.latest_ref)
        with self.assertRaisesRegex(ValueError, 'Latest channel readback digest mismatch'):
            runtime.complete()
        self.assertEqual(len(self.writes()), 1)
        self.assertEqual(self.writes()[0][-2:], (self.latest_ref, f'{runtime.IMAGE}@{self.digest}'))
        self.assertFalse(self.output.exists())
        self.assertFalse(self.summary.exists())

    def test_dev_immutable_alias_readback_failure_blocks_latest(self):
        self.registry[self.latest_ref] = self.other_digest
        self.readback_conflict = True
        with self.assertRaisesRegex(ValueError, 'Immutable alias readback digest mismatch'):
            runtime.complete()
        self.assertEqual(len(self.writes()), 1)
        self.assertEqual(self.writes()[0][-2], self.version_ref)
        self.assertEqual(self.registry[self.latest_ref], self.other_digest)
        self.assertNotIn(self.git_query, self.calls)
        self.assertNotIn(('docker', 'buildx', 'imagetools', 'inspect', self.latest_ref), self.calls)

    def test_prelease_push_and_dispatch_never_touch_latest(self):
        self.registry[self.version_ref] = self.digest
        self.registry[self.latest_ref] = self.other_digest
        for event in ('push', 'workflow_dispatch'):
            ref = 'refs/heads/prelease'
            self.calls.clear()
            self.summary.write_text('')
            with self.subTest(ref=ref, event=event), patch.dict(os.environ, GITHUB_REF=ref, GITHUB_EVENT_NAME=event):
                runtime.complete()
            self.assertEqual(self.registry[self.latest_ref], self.other_digest)
            self.assertNotIn(self.git_query, self.calls)
            self.assertNotIn(('docker', 'buildx', 'imagetools', 'inspect', self.latest_ref), self.calls)
            self.assertFalse(any(args[-2] == self.latest_ref for args in self.writes()))
            self.assertNotIn('Latest channel:', self.summary.read_text())
            self.assertEqual(self.registry[f'{runtime.IMAGE}:prelease'], self.digest)
            self.assertIn(self.prelease_git_query, self.calls)
            if event == 'workflow_dispatch':
                self.assertEqual(self.writes(), [])
                self.assertIn('Prelease channel: **matched**', self.summary.read_text())

    def test_prelease_stale_unknown_and_readback_errors_block_promotion(self):
        self.registry[self.version_ref] = self.digest
        channel = f'{runtime.IMAGE}:prelease'
        self.registry[channel] = self.other_digest
        with patch.dict(os.environ, GITHUB_REF='refs/heads/prelease'):
            self.git_error = True
            with self.assertRaisesRegex(RuntimeError, 'Remote prelease'):
                runtime.complete()
            self.git_error = False
            valid = self.git_stdout
            self.git_stdout = valid * 2
            with self.assertRaisesRegex(ValueError, 'single complete'):
                runtime.complete()
            self.git_stdout = 'f' * 40 + '\trefs/heads/prelease\n'
            with self.assertRaisesRegex(RuntimeError, 'no longer'):
                runtime.complete()
            self.git_stdout = valid
            self.query_errors[channel] = 'unauthorized'
            with self.assertRaises(RuntimeError):
                runtime.complete()
            self.query_errors.clear()
            self.assertEqual(self.writes(), [])
            self.readback_conflicts.add(channel)
            with self.assertRaisesRegex(ValueError, 'Prelease channel readback'):
                runtime.complete()
            self.assertEqual(self.calls[-3], self.prelease_git_query)
            self.assertEqual(self.calls[-2], self.writes()[0])
            self.assertFalse(self.output.exists())
            self.assertFalse(self.summary.exists())

    def test_release_rechecks_head_after_successful_image_promotion(self):
        with patch.dict(os.environ, GITHUB_REF='refs/heads/prelease', GITHUB_REPOSITORY='einck0/clash-sub-parser'):
            runtime.complete()
            self.assertEqual(self.registry[f'{runtime.IMAGE}:prelease'], self.digest)
            Path('bin', runtime.BINARY).write_bytes(self.payload)
            self.git_stdout = 'f' * 40 + '\trefs/heads/prelease\n'
            with patch.object(promotion, 'gh', return_value=None) as api:
                with self.assertRaisesRegex(RuntimeError, 'no longer'):
                    promotion.publish(Path('bin'))
                self.assertEqual(api.call_count, 2)
                self.assertTrue(all(call.kwargs == {'missing_ok': True} for call in api.call_args_list))
            self.assertEqual(self.calls.count(self.prelease_git_query), 2)

    def test_invalid_prepare_state_fails_before_alias_operations(self):
        for state in ('', 'unknown', 'FALSE'):
            with patch.dict(os.environ, IMAGE_REUSED=state), self.assertRaises(ValueError):
                runtime.complete()
        self.assertEqual(self.calls, [])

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
            runtime.prepare()
            with self.subTest(attribute=attribute), self.assertRaises(ValueError):
                runtime.complete()
            self.assertEqual(self.writes(), [])
            setattr(self, attribute, original)
        self.assertNotIn(self.git_query, self.calls)
        self.assertNotIn(('docker', 'buildx', 'imagetools', 'inspect', self.latest_ref), self.calls)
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
            runtime.prepare()
            with self.assertRaises(subprocess.CalledProcessError):
                runtime.complete()
            self.assertEqual(self.writes(), [])

    def test_metadata_and_guards_fail_before_external_calls(self):
        for invalid in ({'VERSION': 'dev'}, {'GITHUB_REF': 'refs/heads/main'},
                        {'GITHUB_EVENT_NAME': 'workflow_dispatch'}, {'GITHUB_EVENT_NAME': 'release'},
                        {'GITHUB_EVENT_NAME': 'pull_request'}, {'BUILD_DATE': 'unknown'}):
            with patch.dict(os.environ, invalid):
                for operation in (runtime.prepare, runtime.complete):
                    with self.assertRaises(ValueError):
                        operation()
            self.assertEqual(self.calls, [])


class TestPreleaseChannelPromotion(unittest.TestCase):
    # Existing tags do not require GitHub to store or refresh a Release target.
    release_targets = ({'target_commitish': 'f' * 40}, {'target_commitish': 'main'}, {})

    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.directory = Path(self.temporary.name)
        self.revision = '0123456789abcdef0123456789abcdef01234567'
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
        self.release = {'tag_name': self.tag, 'name': self.tag, 'immutable': False,
                        'prerelease': True, 'draft': False,
                        'assets': [{'name': name} for name in promotion.ASSETS]}
        self.ref = {'ref': 'refs/tags/prelease', 'object': {'type': 'commit', 'sha': self.revision}}
        self.remote_payload = self.payload
        self.remote_manifest = (self.directory / promotion.CHECKSUM).read_bytes()
        self.fail_upload = None
        self.fail_download = False
        self.environment = patch.dict(os.environ,
                                      GITHUB_REPOSITORY=self.repository,
                                      GITHUB_SHA=self.revision,
                                      GITHUB_REF='refs/heads/prelease',
                                      GITHUB_EVENT_NAME='push',
                                      GITHUB_RUN_ID='5678',
                                      GITHUB_RUN_ATTEMPT='2',
                                      IMAGE_DIGEST=self.image_digest,
                                      BINARY_SHA256=self.checksum,
                                      VERSION=self.version, BUILD_DATE=self.build_date)
        self.environment.start()
        self.addCleanup(self.environment.stop)
        self.head = patch.object(promotion, 'remote_head', return_value=self.revision)
        self.head.start()
        self.addCleanup(self.head.stop)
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
            self.assertTrue(self.absent_release)
            self.assertFalse(self.absent_ref)
            self.assertIn('--verify-tag', args)
            self.assertNotIn('--target', args)
            self.created_release = True
            self.absent_release = False
            self.release['assets'] = []
            return ''
        if args[:2] == ('release', 'edit'):
            self.assertFalse(self.absent_release)
            self.assertNotIn('--target', args)
            self.assertNotIn('--verify-tag', args)
            self.edited_release = True
            return ''
        if args[:2] == ('release', 'upload'):
            self.uploaded_assets = True
            path = Path(args[-1])
            self.assertIn('--clobber', args)
            assets = self.release['assets']
            assets[:] = [a for a in assets if a['name'] != path.name]
            if self.fail_upload == path.name:
                raise RuntimeError('interrupted upload')
            assets.append({'name': path.name})
            if path.name == promotion.BINARY:
                self.remote_payload = path.read_bytes()
            elif path.name == promotion.CHECKSUM:
                self.remote_manifest = path.read_bytes()
            else:
                self.assertEqual(path.name, promotion.METADATA)
                self.metadata = json.loads(path.read_text())
            return ''
        if args[:2] == ('release', 'download'):
            if self.fail_download:
                raise RuntimeError('download failed')
            self.assertCountEqual([a['name'] for a in self.release['assets']], promotion.ASSETS)
            target = Path(args[args.index('--dir') + 1])
            (target / promotion.BINARY).write_bytes(self.remote_payload)
            (target / promotion.CHECKSUM).write_bytes(self.remote_manifest)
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
                with patch.dict(os.environ, bad_env), patch.object(promotion, 'gh') as api:
                    with self.assertRaisesRegex(ValueError, expected_err):
                        promotion.publish(self.directory)
                    api.assert_not_called()

    def test_publish_creates_release_and_channel_tag_when_absent(self):
        for fields in self.release_targets:
            with self.subTest(fields=fields), patch.dict(self.release, fields), patch.object(
                    promotion, 'gh', side_effect=self.fake_gh):
                self.api_calls.clear()
                self.absent_release = True
                self.absent_ref = True
                promotion.publish(self.directory)
                tag_call, = [c for c in self.api_calls if c[:2] == ('api', f'repos/{self.repository}/git/refs')]
                self.assertIn(f'ref=refs/tags/{self.tag}', tag_call)
                self.assertIn(f'sha={self.revision}', tag_call)
                create, = [c for c in self.api_calls if c[:2] == ('release', 'create')]
                self.assertEqual(create[2], self.tag)
                self.assertEqual(create[create.index('--title') + 1], self.tag)
                self.assertIn('--prerelease', create)
                self.assertIn('--latest=false', create)
                self.assertFalse(any(str(self.directory) in arg for arg in create))
                self.assertEqual(self.upload_order(), list(promotion.ASSETS))
                self.assertEqual(self.api_calls[-1][:2], ('release', 'download'))

    def upload_order(self):
        return [Path(call[-1]).name for call in self.api_calls if call[:2] == ('release', 'upload')]

    def assert_no_writes(self):
        for call in self.api_calls:
            self.assertTrue((call[0] == 'api' and len(call) == 2) or call[:2] == ('release', 'download'), call)

    def test_move_existing_rolling_release_and_verify_new_assets(self):
        for fields in (*self.release_targets, {'target_commitish': self.revision}):
            with self.subTest(fields=fields), patch.dict(self.release, fields), patch.dict(
                    os.environ, GITHUB_EVENT_NAME='workflow_dispatch'), patch.object(
                    promotion, 'gh', side_effect=self.fake_gh):
                self.api_calls.clear()
                self.ref['object']['sha'] = 'f' * 40
                self.remote_payload = b'old'
                promotion.publish(self.directory)
                update, = [c for c in self.api_calls if c[:3] == ('api', '-X', 'PATCH')]
                self.assertIn(f'repos/{self.repository}/git/refs/tags/{self.tag}', update)
                self.assertIn(f'sha={self.revision}', update)
                self.assertIn('-F', update)
                self.assertIn('force=true', update)
                self.assertFalse(self.created_release)
                edit, = [c for c in self.api_calls if c[:2] == ('release', 'edit')]
                self.assertIn('--prerelease', edit)
                self.assertIn('--latest=false', edit)
                self.assertEqual(self.upload_order(), list(promotion.ASSETS))
                self.assertEqual(self.remote_payload, self.payload)
                self.assertEqual(self.api_calls[-1][:2], ('release', 'download'))

    def test_reject_foreign_objects_before_any_write(self):
        for target, invalid in ((self.release, {'prerelease': False}), (self.release, {'draft': True}),
                                (self.release, {'tag_name': 'stable'}), (self.release, {'name': 'other'}),
                                (self.release, {'assets': [{'name': 'other'}]}),
                                (self.release, {'assets': [{'name': promotion.BINARY}] * 2}),
                                (self.release, {'immutable': True}),
                                (self.ref, {'ref': 'refs/heads/prelease'}),
                                (self.ref['object'], {'type': 'tag'}), (self.ref['object'], {'sha': 'a'})):
            with self.subTest(invalid=invalid), patch.dict(target, invalid), patch.object(
                    promotion, 'gh', side_effect=self.fake_gh), self.assertRaises(ValueError):
                promotion.publish(self.directory)
            self.assert_no_writes()

    def test_missing_tag_or_unrelated_orphan_refuses_writes(self):
        with patch.object(promotion, 'gh', side_effect=self.fake_gh):
            self.absent_ref = True
            with self.assertRaisesRegex(ValueError, 'no channel tag'):
                promotion.publish(self.directory)
            self.assert_no_writes()
            self.absent_ref = False
            self.absent_release = True
            self.ref['object']['sha'] = 'f' * 40
            with self.assertRaisesRegex(ValueError, 'orphan'):
                promotion.publish(self.directory)
            self.assert_no_writes()

    def test_wrong_tag_readback_blocks_upload_after_create_or_move(self):
        def wrong_tag(*args, **kwargs):
            result = self.fake_gh(*args, **kwargs)
            if args[:2] in (('release', 'create'), ('release', 'edit')):
                self.ref['object']['sha'] = 'b' * 40
            return result

        self.release['target_commitish'] = self.revision  # cannot validate the real ref
        for create in (True, False):
            with self.subTest(create=create), patch.object(promotion, 'gh', side_effect=wrong_tag):
                self.api_calls.clear()
                self.absent_ref = self.absent_release = create
                self.ref['object']['sha'] = 'f' * 40
                with self.assertRaisesRegex(ValueError, 'object update'):
                    promotion.publish(self.directory)
                self.assertEqual(self.upload_order(), [])

    def test_tag_moved_but_release_readback_failed_then_retry(self):
        def failed_readback(*args, **kwargs):
            if self.edited_release and args == ('api', f'repos/{self.repository}/releases/tags/{self.tag}'):
                raise RuntimeError('Release readback failed')
            return self.fake_gh(*args, **kwargs)

        for fields in self.release_targets:
            with self.subTest(fields=fields), patch.dict(self.release, fields):
                self.edited_release = False
                self.ref['object']['sha'] = self.metadata['source_sha'] = 'f' * 40
                with patch.object(promotion, 'gh', side_effect=failed_readback):
                    with self.assertRaisesRegex(RuntimeError, 'Release readback failed'):
                        promotion.publish(self.directory)
                self.assertEqual(self.ref['object']['sha'], self.revision)
                self.assertEqual(self.upload_order(), [])
                self.api_calls.clear()
                with patch.object(promotion, 'gh', side_effect=self.fake_gh):
                    promotion.publish(self.directory)
                self.assertFalse(any('PATCH' in c or c[:2] == ('release', 'edit') for c in self.api_calls))
                self.assertEqual(self.upload_order(), list(promotion.ASSETS))
                self.assertEqual(self.metadata['source_sha'], self.revision)
                self.api_calls.clear()

    def test_partial_upload_and_matching_tag_only_can_be_repaired(self):
        self.absent_release = True  # tag created, create Release failed
        with patch.object(promotion, 'gh', side_effect=self.fake_gh):
            for i, asset in enumerate(promotion.ASSETS):
                self.api_calls.clear()
                self.fail_upload = asset
                with self.assertRaisesRegex(RuntimeError, 'interrupted'):
                    promotion.publish(self.directory)
                self.assertEqual(self.upload_order(), list(promotion.ASSETS[:i + 1]))
                self.assertNotIn(asset, [a['name'] for a in self.release['assets']])
            self.fail_upload = None
            self.api_calls.clear()
            with patch.dict(os.environ, GITHUB_RUN_ATTEMPT='3'):
                promotion.publish(self.directory)
            self.assertEqual(self.upload_order(), list(promotion.ASSETS))
            self.assertEqual(self.metadata['run_attempt'], '3')
            self.api_calls.clear()
            promotion.publish(self.directory)
            self.assert_no_writes()

    def test_api_failure_is_not_a_repairable_checksum_mismatch(self):
        self.remote_manifest = b'incomplete'
        self.fail_download = True
        with patch.object(promotion, 'gh', side_effect=self.fake_gh):
            with self.assertRaisesRegex(RuntimeError, 'download failed'):
                promotion.publish(self.directory)
            self.assert_no_writes()
            self.fail_download = False
            promotion.publish(self.directory)
            self.assertEqual(self.upload_order(), list(promotion.ASSETS))
            self.assertEqual(self.remote_manifest, (self.directory / promotion.CHECKSUM).read_bytes())

    def test_readback_transport_failure_then_verified_retry(self):
        self.release['assets'].pop()
        self.fail_download = True
        with patch.object(promotion, 'gh', side_effect=self.fake_gh):
            with self.assertRaisesRegex(RuntimeError, 'download failed'):
                promotion.publish(self.directory)
            self.assertEqual(self.upload_order(), list(promotion.ASSETS))
            self.api_calls.clear()
            self.fail_download = False
            promotion.publish(self.directory)
            self.assert_no_writes()

    def test_head_change_blocks_metadata_and_stale_noop(self):
        with patch.object(promotion, 'gh', side_effect=self.fake_gh):
            for error in ('f' * 40, RuntimeError('git failed'), ValueError('bad ref')):
                with patch.object(promotion, 'remote_head', side_effect=[error]), self.assertRaises((RuntimeError, ValueError)):
                    promotion.publish(self.directory)
                self.assert_no_writes()
            self.release['assets'].pop()
            with patch.object(promotion, 'remote_head', side_effect=[self.revision, self.revision, 'f' * 40]):
                with self.assertRaisesRegex(RuntimeError, 'no longer'):
                    promotion.publish(self.directory)
            self.assertEqual(self.upload_order(), [promotion.BINARY, promotion.CHECKSUM])

    def test_same_sha_rerun_is_idempotent_without_edit(self):
        for fields in (*self.release_targets, {'target_commitish': self.revision}):
            with self.subTest(fields=fields), patch.dict(self.release, fields), patch.object(
                    promotion, 'gh', side_effect=self.fake_gh):
                self.api_calls.clear()
                promotion.publish(self.directory)
                self.assert_no_writes()
                self.assertEqual(self.api_calls[-1][:2], ('release', 'download'))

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
        with patch.object(promotion, 'gh', side_effect=self.fake_gh):
            for paired in (False, True):
                if paired:
                    altered = hashlib.sha256(b'corrupted binary').hexdigest()
                    (self.directory / promotion.CHECKSUM).write_text(f'{altered}  {promotion.BINARY}\n')
                with self.assertRaisesRegex(ValueError, 'upstream SHA-256'):
                    promotion.publish(self.directory)
        self.assertEqual(len(self.api_calls), 0)

    def test_checksum_exact_formats_and_rejections(self):
        for separator in ('  ', ' *'):
            (self.directory / promotion.CHECKSUM).write_text(f'{self.checksum}{separator}{promotion.BINARY}\n')
            self.assertEqual(delivery.verify_binary(self.directory, self.checksum), self.checksum)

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
                with self.assertRaisesRegex(ValueError, "Binary checksum manifest mismatch"):
                    delivery.verify_binary(self.directory, self.checksum)

    def test_gh_errors_fail_closed_and_untrusted_text_is_never_a_shell_command(self):
        for message in ('Not Found', 'status 404', 'API error (HTTP 403)', 'API error (HTTP 500)', 'timeout'):
            with self.subTest(message=message), patch.object(promotion.subprocess, 'run', return_value=
                    subprocess.CompletedProcess(['gh'], 1, '', message)):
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
        checks = workflow["jobs"]["build-and-check"]["steps"]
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
