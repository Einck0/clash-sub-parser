#!/usr/bin/env python3
"""
tests/cloud-delivery/test_cloud_delivery.py
CSP 日常云交付合成验证测试套件 (Zero External Dependencies, 标准 unittest 库)
验证 Compose 模板规范、运行前置脚本、隔离环境约束与运维文档。
"""

import ast
import importlib.util
import hashlib
import signal
import socket
import sys
import time
import json
import os
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

REPO_ROOT = Path(__file__).resolve().parent.parent.parent
SYNTHETIC_IMAGE = (
    "ghcr.io/einck0/clash-sub-parser@"
    "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)
SYNTHETIC_REVISION = "0123456789abcdef0123456789abcdef01234567"


def safe_eval_bool(expr: str, env: dict) -> bool:
    """Bounded AST boolean evaluator for workflow conditions."""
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


class TestComposeConfigurations(unittest.TestCase):
    """验证 Compose 配置解耦与无构建保障"""

    def test_production_compose_requires_image(self):
        """生产 compose (docker-compose.prod.yml) 必须强制要求 CSP_IMAGE 环境变量，未提供时立即失败"""
        env = {k: v for k, v in os.environ.items() if not k.startswith("CSP_")}
        result = subprocess.run(
            ["docker", "compose", "--env-file", "/dev/null", "-f", "docker-compose.prod.yml", "config"],
            cwd=str(REPO_ROOT),
            env=env,
            capture_output=True,
            text=True,
        )
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("CSP_IMAGE", result.stderr)
        self.assertIn("required", result.stderr)

    def test_production_compose_rendering_and_invariants(self):
        """生产 compose (docker-compose.prod.yml) 提供合法镜像后成功渲染，且无 build 块，保留既有端口/数据卷与 pull_policy: always"""
        env = {k: v for k, v in os.environ.items() if not k.startswith("CSP_")}
        env["CSP_IMAGE"] = SYNTHETIC_IMAGE
        result = subprocess.run(
            ["docker", "compose", "--env-file", "/dev/null", "-f", "docker-compose.prod.yml", "config", "--format", "json"],
            cwd=str(REPO_ROOT),
            env=env,
            capture_output=True,
            text=True,
        )
        self.assertEqual(result.returncode, 0, f"Config render failed: {result.stderr}")

        cfg = json.loads(result.stdout)
        services = cfg.get("services", {})
        self.assertIn("app", services, "生产 compose 必须包含 app 服务")
        app = services["app"]

        # 核心防现场编译铁律：严禁包含 build 块
        self.assertNotIn("build", app, "生产 compose 绝不能包含 build 语法块！")
        self.assertEqual(app.get("pull_policy"), "always", "生产 compose 必须显式声明 pull_policy: always")
        self.assertEqual(app.get("image"), SYNTHETIC_IMAGE)

        # 容器名保持 clash-sub-parser
        self.assertEqual(app.get("container_name"), "clash-sub-parser")

        # 校验端口映射：必须包含 17000:18080 与 18080:18080 两个 loopback 绑定
        ports = app.get("ports", [])
        published_ports = {str(p.get("published")): p.get("host_ip") for p in ports}
        self.assertIn("17000", published_ports)
        self.assertIn("18080", published_ports)
        self.assertEqual(published_ports["17000"], "127.0.0.1")
        self.assertEqual(published_ports["18080"], "127.0.0.1")

        # 校验数据卷绑定：必须挂载 csp-v1-data -> /data
        volumes = app.get("volumes", [])
        volume_sources = [v.get("source") for v in volumes]
        self.assertIn("csp-v1-data", volume_sources)

        # 校验健康检查
        hc = app.get("healthcheck", {})
        self.assertIn("test", hc)
        self.assertTrue(any("/healthz" in str(arg) for arg in hc["test"]))

    def test_example_compose_rendering_and_invariants(self):
        """示例 compose (docker-compose.example.yml) 渲染正常，无 build 块，显式 pull_policy: always 且默认使用 prelease 镜像"""
        env = {k: v for k, v in os.environ.items() if not k.startswith("CSP_")}
        result = subprocess.run(
            ["docker", "compose", "--env-file", "/dev/null", "-f", "docker-compose.example.yml", "config", "--format", "json"],
            cwd=str(REPO_ROOT),
            env=env,
            capture_output=True,
            text=True,
        )
        self.assertEqual(result.returncode, 0, f"Example config render failed: {result.stderr}")

        cfg = json.loads(result.stdout)
        services = cfg.get("services", {})
        self.assertIn("app", services, "示例 compose 必须包含 app 服务")
        app = services["app"]

        self.assertNotIn("build", app, "示例 compose 绝不能包含 build 语法块！")
        self.assertEqual(app.get("pull_policy"), "always", "示例 compose 必须显式声明 pull_policy: always")
        self.assertEqual(app.get("image"), "ghcr.io/einck0/clash-sub-parser:prelease")
        self.assertEqual(app.get("container_name"), "clash-sub-parser")

    def test_dev_compose_has_explicit_build(self):
        """本地开发 compose 必须显式定义 build 块与现场编译上下文"""
        env = {k: v for k, v in os.environ.items() if not k.startswith("CSP_")}
        result = subprocess.run(
            ["docker", "compose", "--env-file", "/dev/null", "-f", "docker-compose.dev.yml", "config", "--format", "json"],
            cwd=str(REPO_ROOT),
            env=env,
            capture_output=True,
            text=True,
        )
        self.assertEqual(result.returncode, 0, f"Dev config render failed: {result.stderr}")

        cfg = json.loads(result.stdout)
        app = cfg["services"]["app"]
        self.assertIn("build", app, "开发 compose 必须包含显式 build 语法块")
        self.assertEqual(app["build"].get("dockerfile"), "Dockerfile")
        self.assertEqual(app.get("container_name"), "clash-sub-parser-dev")

        # 开发卷必须与生产卷隔离
        dev_volumes = [v.get("source") for v in app.get("volumes", [])]
        self.assertIn("csp-v1-dev-data", dev_volumes)
        self.assertNotIn("csp-v1-data", dev_volumes)

    def test_isolated_compose_invariants_and_labels(self):
        """隔离模板要求明确的唯一资源身份、loopback 端口与资源预算；不提供默认旁路。"""
        env = {k: v for k, v in os.environ.items() if not k.startswith("CSP_")}
        env.update(CSP_ISOLATED_IMAGE=SYNTHETIC_IMAGE,
                   CSP_ISOLATED_PROJECT='csp-isolated-test', CSP_ISOLATED_CONTAINER_NAME='csp-isolated-test-app',
                   CSP_ISOLATED_RUN_MARKER='run-marker-1234', CSP_ISOLATED_MEMORY='128m',
                   CSP_ISOLATED_CPUS='0.5', CSP_ISOLATED_PIDS='64', CSP_ISOLATED_ADMIN_TOKEN='synthetic-only-token',
                   CSP_ISOLATED_PORT_PRIMARY='23456', CSP_ISOLATED_VOLUME_NAME='csp-isolated-test-data',
                   CSP_ISOLATED_NETWORK_NAME='csp-isolated-test-net')
        result = subprocess.run(
            ["docker", "compose", "--env-file", "/dev/null", "-f", "docker-compose.isolated.yml", "config", "--format", "json"],
            cwd=str(REPO_ROOT),
            env=env,
            capture_output=True,
            text=True,
        )
        self.assertEqual(result.returncode, 0, f"Isolated config render failed: {result.stderr}")

        cfg = json.loads(result.stdout)
        self.assertEqual(cfg.get("name"), "csp-isolated-test", "项目名称必须支持独立 project")

        app = cfg["services"]["app"]
        self.assertNotIn("build", app, "隔离预览 compose 同样严禁现场 build")
        self.assertEqual(app.get("container_name"), "csp-isolated-test-app")
        self.assertEqual(int(app.get('mem_limit')), 128 * 1024 * 1024)
        self.assertEqual(app.get('memswap_limit'), app.get('mem_limit'))
        self.assertEqual(app.get('pids_limit'), 64)
        self.assertEqual(float(app.get('cpus')), 0.5)
        self.assertEqual(app.get("restart"), "no")
        self.assertEqual(app.get("command"), [
            "serve", "--disable-subscription-scheduler", "--disable-probe-coordinator",
        ])
        self.assertTrue(cfg["networks"]["isolated-network"].get("internal"))

        # 校验所有权 labels
        labels = app.get("labels", {})
        self.assertEqual(labels.get("com.csp.isolated.owner"), "cloud-delivery")
        self.assertEqual(labels.get("com.csp.isolated.run-marker"), "run-marker-1234")

        # Only the owner-assigned loopback listener, never a production alias.
        ports = app.get("ports", [])
        published_ports = {str(p.get("published")): p.get("host_ip") for p in ports}
        self.assertEqual(published_ports, {'23456': '127.0.0.1'})
        self.assertEqual(cfg['volumes']['csp-isolated-data']['name'], 'csp-isolated-test-data')
        self.assertEqual(cfg['networks']['isolated-network']['name'], 'csp-isolated-test-net')
        missing_budget = subprocess.run(
            ['docker', 'compose', '--env-file', '/dev/null', '-f', 'docker-compose.isolated.yml', 'config'],
            cwd=REPO_ROOT, env={k: v for k, v in env.items() if k != 'CSP_ISOLATED_MEMORY'},
            capture_output=True, text=True)
        self.assertNotEqual(missing_budget.returncode, 0)
        self.assertIn('CSP_ISOLATED_MEMORY', missing_budget.stderr)

        # 数据卷独立：必须使用全新数据卷，绝不引用生产路径
        volumes = app.get("volumes", [])
        volume_sources = [v.get("source") for v in volumes]
        self.assertIn("csp-isolated-data", volume_sources)
        self.assertNotIn("csp-v1-data", volume_sources)
        for v in volumes:
            source = str(v.get("source"))
            self.assertNotIn("/home/service/clash-sub-parser", source)
            self.assertNotIn("csp-v1-data", source)


class TestShellScriptsSyntaxAndLint(unittest.TestCase):
    """验证 Shell 脚本语法与静态检查"""

    def test_bash_syntax_all_scripts(self):
        scripts = [
            "scripts/cloud-delivery/preflight-pull.sh",
            "scripts/cloud-delivery/run-isolated.sh",
            "scripts/cloud-delivery/cleanup-isolated.sh",
        ]
        for script_relpath in scripts:
            with self.subTest(script=script_relpath):
                script_path = REPO_ROOT / script_relpath
                self.assertTrue(script_path.exists(), f"脚本文件不存在: {script_path}")
                self.assertTrue(os.access(script_path, os.X_OK), f"脚本缺少可执行权限: {script_path}")

                result = subprocess.run(["bash", "-n", str(script_path)], capture_output=True, text=True)
                self.assertEqual(result.returncode, 0, f"Bash 语法检查报错 ({script_relpath}): {result.stderr}")


class TestPreflightPullLogic(unittest.TestCase):
    """验证镜像拉取预检与安全边界门禁逻辑"""

    def test_missing_image_arg(self):
        script = str(REPO_ROOT / "scripts/cloud-delivery/preflight-pull.sh")
        env = os.environ.copy()
        env.pop("CSP_IMAGE", None)
        result = subprocess.run([script], env=env, capture_output=True, text=True)
        self.assertEqual(result.returncode, 1)
        self.assertIn("必须提供镜像引用", result.stderr)

    def test_missing_revision_arg(self):
        script = str(REPO_ROOT / "scripts/cloud-delivery/preflight-pull.sh")
        env = os.environ.copy()
        env.pop("EXPECTED_REVISION", None)
        result = subprocess.run(
            [script, "--image", SYNTHETIC_IMAGE],
            env=env,
            capture_output=True,
            text=True,
        )
        self.assertEqual(result.returncode, 1)
        self.assertIn("Revision SHA 必选不得省略", result.stderr)

    def test_reject_invalid_revision_hex(self):
        script = str(REPO_ROOT / "scripts/cloud-delivery/preflight-pull.sh")
        result = subprocess.run(
            [script, "--image", SYNTHETIC_IMAGE, "--expected-revision", "not-a-valid-hex-sha"],
            capture_output=True,
            text=True,
        )
        self.assertEqual(result.returncode, 1)
        self.assertIn("revision SHA 格式不合规", result.stderr)

    def test_reject_tag_without_digest(self):
        script = str(REPO_ROOT / "scripts/cloud-delivery/preflight-pull.sh")
        result = subprocess.run(
            [
                script,
                "--image",
                "ghcr.io/einck0/clash-sub-parser:latest",
                "--expected-revision",
                SYNTHETIC_REVISION,
            ],
            capture_output=True,
            text=True,
        )
        self.assertEqual(result.returncode, 1)
        self.assertIn("不合规的镜像引用格式", result.stderr)

    def test_reject_short_or_non_hex_digest(self):
        script = str(REPO_ROOT / "scripts/cloud-delivery/preflight-pull.sh")
        # 短哈希
        res1 = subprocess.run(
            [
                script,
                "--image",
                "ghcr.io/einck0/clash-sub-parser@sha256:1234abcd",
                "--expected-revision",
                SYNTHETIC_REVISION,
            ],
            capture_output=True,
            text=True,
        )
        self.assertEqual(res1.returncode, 1)

        # 非 16 进制字符 (含 'z')
        res2 = subprocess.run(
            [
                script,
                "--image",
                "ghcr.io/einck0/clash-sub-parser@sha256:" + "z" * 64,
                "--expected-revision",
                SYNTHETIC_REVISION,
            ],
            capture_output=True,
            text=True,
        )
        self.assertEqual(res2.returncode, 1)

    def test_reject_legacy_package(self):
        script = str(REPO_ROOT / "scripts/cloud-delivery/preflight-pull.sh")
        result = subprocess.run(
            [
                script,
                "--image",
                "ghcr.io/einck0/csp-runtime-private@sha256:" + "a" * 64,
                "--expected-revision",
                SYNTHETIC_REVISION,
            ],
            capture_output=True,
            text=True,
        )
        self.assertEqual(result.returncode, 1)
        self.assertIn("镜像包名不匹配", result.stderr)

    def test_reject_package_name_mismatch(self):
        script = str(REPO_ROOT / "scripts/cloud-delivery/preflight-pull.sh")
        result = subprocess.run(
            [
                script,
                "--image",
                "ghcr.io/einck0/unauthorized-repo@sha256:" + "a" * 64,
                "--expected-revision",
                SYNTHETIC_REVISION,
            ],
            capture_output=True,
            text=True,
        )
        self.assertEqual(result.returncode, 1)
        self.assertIn("镜像包名不匹配", result.stderr)

    def run_docker_fixture(self, image=None, *, check_only=False, pull_exit=0, inspect_exit=0, extra_args=()):
        """Only Docker is replaced: execute the real shell and JSON validation."""
        with tempfile.TemporaryDirectory(prefix="csp-preflight-") as tmp:
            directory = Path(tmp)
            fixture = directory / "inspect.json"
            fixture.write_text(json.dumps([image or self.valid_image()]))
            calls = directory / "calls.jsonl"
            docker = directory / "docker"
            docker.write_text(
                "#!/usr/bin/env python3\n"
                "import json, os, pathlib, sys\n"
                "with open(os.environ['CALLS'], 'a') as log: log.write(json.dumps(sys.argv[1:]) + '\\n')\n"
                "if sys.argv[1] == 'pull': sys.exit(int(os.environ['PULL_EXIT']))\n"
                "if sys.argv[1:3] == ['image', 'inspect']:\n"
                "    print(pathlib.Path(os.environ['FIXTURE']).read_text())\n"
                "    sys.exit(int(os.environ['INSPECT_EXIT']))\n"
                "sys.exit('unexpected Docker operation')\n"
            )
            docker.chmod(0o700)
            env = {k: v for k, v in os.environ.items() if not k.startswith(('CSP_', 'EXPECTED_')) and k not in ('OWNER_PAT', 'GHCR_TOKEN')}
            env.update(PATH=tmp + os.pathsep + env['PATH'], FIXTURE=str(fixture), CALLS=str(calls), PULL_EXIT=str(pull_exit), INSPECT_EXIT=str(inspect_exit))
            result = subprocess.run(
                [str(REPO_ROOT / "scripts/cloud-delivery/preflight-pull.sh"), "--image", SYNTHETIC_IMAGE,
                 "--expected-revision", SYNTHETIC_REVISION, *(["--check-only"] if check_only else []), *extra_args],
                env=env, capture_output=True, text=True, timeout=10,
            )
            return result, [json.loads(line) for line in calls.read_text().splitlines()] if calls.exists() else []

    @staticmethod
    def valid_image():
        return {"Os": "linux", "Architecture": "amd64", "RepoDigests": [SYNTHETIC_IMAGE],
                "Config": {"Labels": {"org.opencontainers.image.revision": SYNTHETIC_REVISION}}}

    def test_public_pull_without_owner_pat_verifies_identity(self):
        result, calls = self.run_docker_fixture()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls, [["pull", "--platform", "linux/amd64", SYNTHETIC_IMAGE], ["image", "inspect", SYNTHETIC_IMAGE]])
        self.assertIn("exact RepoDigests and OCI revision verified", result.stdout)

    def test_check_only_validates_cached_image_without_pull(self):
        result, calls = self.run_docker_fixture(check_only=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(calls, [["image", "inspect", SYNTHETIC_IMAGE]])

    def test_reject_wrong_identity_even_if_digest_appears_elsewhere(self):
        for mutation in ('digest', 'owner', 'revision', 'missing_revision', 'platform'):
            with self.subTest(mutation=mutation):
                image = self.valid_image()
                if mutation == 'digest':
                    image['RepoDigests'] = [SYNTHETIC_IMAGE[:-64] + 'b' * 64]
                    image['Config']['Labels']['untrusted-digest'] = SYNTHETIC_IMAGE
                elif mutation == 'owner':
                    image['RepoDigests'] = [SYNTHETIC_IMAGE.replace('/einck0/', '/attacker/')]
                elif mutation == 'revision':
                    image['Config']['Labels']['org.opencontainers.image.revision'] = 'f' * 40
                elif mutation == 'missing_revision':
                    image['Config']['Labels'] = {'revision': SYNTHETIC_REVISION}
                else:
                    image['Architecture'] = 'arm64'
                result, _ = self.run_docker_fixture(image)
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertIn('image identity verification failed', result.stderr)

    def test_pull_or_inspect_failure_is_not_success(self):
        for exits in ({'pull_exit': 1}, {'inspect_exit': 1}):
            with self.subTest(exits=exits):
                result, _ = self.run_docker_fixture(**exits)
                self.assertNotEqual(result.returncode, 0)
                self.assertNotIn('镜像确权验证通过', result.stdout)

    def test_foreign_owner_cannot_override_expected_package(self):
        result, calls = self.run_docker_fixture(extra_args=("--expected-package", "ghcr.io/attacker/clash-sub-parser"))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('owner/包名不合规', result.stderr)
        self.assertEqual(calls, [])

    def test_dry_run_never_claims_image_verification(self):
        result, calls = self.run_docker_fixture(extra_args=("--dry-run",))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('未验证镜像', result.stdout)
        self.assertEqual(calls, [])


class TestRunIsolatedScriptLogic(unittest.TestCase):
    """验证隔离运行脚本边界与前置检查"""

    def test_check_only_uncached_image(self):
        """待测镜像不在本地时必须干净阻断，不自动 pull 或要求 OWNER_PAT。"""
        script = str(REPO_ROOT / "scripts/cloud-delivery/run-isolated.sh")
        with tempfile.TemporaryDirectory() as directory:
            docker = Path(directory) / 'docker'
            docker.write_text('#!/bin/sh\necho "[]"\necho "No such image: $3" >&2\nexit 1\n')
            docker.chmod(0o700)
            result = subprocess.run(
                [script, '--image', SYNTHETIC_IMAGE, '--expected-revision', SYNTHETIC_REVISION, '--check-only'],
                env={**os.environ, 'PATH': directory + ':' + os.environ['PATH']},
                capture_output=True, text=True, timeout=5)
        self.assertEqual(result.returncode, 2)
        self.assertEqual(json.loads(result.stderr), {'status': 'blocked', 'reason': 'image-digest-or-revision-mismatch'})


class TestCleanupIsolatedScriptGuards(unittest.TestCase):
    """验证安全清理脚本的所有权与防误删门禁"""

    def test_cleanup_refuses_when_project_or_marker_missing(self):
        """No ledger means no deletion authority, even with legacy environment variables."""
        script = str(REPO_ROOT / "scripts/cloud-delivery/cleanup-isolated.sh")
        env = os.environ.copy()
        env.pop("CSP_ISOLATED_PROJECT", None)
        env.pop("CSP_ISOLATED_RUN_MARKER", None)
        with tempfile.TemporaryDirectory() as preview_dir:
            env["CSP_PREVIEW_DIR"] = preview_dir
            result = subprocess.run(
                [script], env=env, capture_output=True, text=True,
            )
        self.assertEqual(result.returncode, 2)
        self.assertIn('BLOCKED', result.stderr)
        self.assertIn('--run-dir OWNED_RUN_DIR', result.stderr)

    def test_cleanup_script_dry_run_with_marker(self):
        """Project/marker strings alone are no longer accepted as proof of ownership."""
        script = str(REPO_ROOT / "scripts/cloud-delivery/cleanup-isolated.sh")
        result = subprocess.run(
            [script, "--project", "csp-isolated-test", "--run-marker", "marker-abc", "--dry-run"],
            cwd=str(REPO_ROOT),
            capture_output=True,
            text=True,
        )
        self.assertEqual(result.returncode, 2)
        self.assertIn('--run-dir OWNED_RUN_DIR', result.stderr)
        # Invalid ownership must fail without touching even a task-local sentinel.
        with tempfile.TemporaryDirectory() as directory:
            run = Path(directory)
            (run / 'ownership.json').write_text('{}')
            (run / 'ownership.json').chmod(0o600)
            (run / 'sentinel').write_text('unchanged')
            result = subprocess.run([script, '--run-dir', directory, '--dry-run'], capture_output=True, text=True, timeout=5)
            self.assertEqual(result.returncode, 4)
            self.assertIn('invalid-ownership-ledger', result.stderr)
            self.assertEqual((run / 'sentinel').read_text(), 'unchanged')


class TestDocumentationCompleteness(unittest.TestCase):
    """验证日常运维文档的内容完备性与真实性契约"""

    def test_doc_file_exists_and_content_complete(self):
        doc_path = REPO_ROOT / "docs/operations/csp-cloud-delivery.md"
        self.assertTrue(doc_path.exists(), "文档 docs/operations/csp-cloud-delivery.md 必须存在")
        content = doc_path.read_text(encoding="utf-8")

        # 1. 显式可追踪生产模板与开发独立模式
        self.assertIn("docker-compose.prod.yml", content)
        self.assertIn("docker-compose.dev.yml", content)
        self.assertIn("--no-build", content)

        # 2. 开发云测与发布解耦，prelease 唯一预发布与远程拉取安全
        self.assertIn("绝不创建 GitHub Release", content)
        self.assertTrue("prelease" in content and "唯一" in content and "发布" in content, "文档必须明确 prelease 唯一预发布通道")
        self.assertTrue("唯一专用的预发布分支" in content or "唯一预发布" in content)
        self.assertIn("严禁强推代码分支", content)
        self.assertIn("preflight-pull.sh", content)

        # 3. 制品复用与零重复编译
        self.assertIn("csp-linux-amd64", content)
        self.assertIn("Dockerfile.runtime", content)
        self.assertIn("BUILD_DATE", content)

        # 4. 历史命名不代表私有；旧包不擅删
        self.assertIn("ghcr.io/einck0/csp-runtime-private", content)
        self.assertIn("ghcr.io/einck0/clash-sub-parser", content)
        self.assertTrue("严禁擅自删除历史公开包" in content or "停止向该公开包推送" in content)

        # 5. 不可变摘要链条
        self.assertTrue("Same-SHA" in content or "同一 Commit SHA" in content)
        self.assertIn("@sha256:", content)

        # 6. 生产目录确权与只读 stat 事实 (750 / 10001:10001)
        self.assertIn("750", content)
        self.assertIn("10001", content)

        # 7. 资源所有权 run-marker 与防误删
        self.assertIn("run-marker", content)
        self.assertIn("不清理其他任务资源", content)

        # 8. SQLite 在线热备与回滚
        self.assertIn("sqlite3", content)
        self.assertIn(".backup", content)
        self.assertIn("PRAGMA integrity_check;", content)

        # 9. 公开镜像允许，凭据由 Docker 管理，不提取或索取。
        self.assertIn("允许匿名", content)
        self.assertIn("不依赖 OWNER_PAT", content)
        self.assertIn("read:packages", content)
        self.assertIn("0600", content)
        self.assertIn("base64", content)
        self.assertTrue("严禁向用户索取明文 Token" in content or "聊天不索" in content)


class TestBranchGovernanceInvariants(unittest.TestCase):
    """验证长期分支收敛、触发门禁、Dependabot 目标与零编译晋级规则"""

    def setUp(self):
        import yaml
        self.yaml = yaml
        self.ci_path = REPO_ROOT / ".github/workflows/ci.yml"
        self.dependabot_path = REPO_ROOT / ".github/dependabot.yml"
        self.doc_path = REPO_ROOT / "docs/operations/csp-cloud-delivery.md"

    def test_ci_workflow_dev_only_and_required_check_name(self):
        self.assertTrue(self.ci_path.exists(), "CI workflow 必须存在")
        with open(self.ci_path, "r", encoding="utf-8") as f:
            wf = self.yaml.safe_load(f)

        on = wf.get("on") or wf.get(True, {})
        # Push 覆盖 dev, prelease, main，无 tags，无 paths-ignore
        push = on.get("push", {})
        self.assertEqual(set(push.get("branches", [])), {"dev", "prelease", "main"}, "Push 必须包含 dev, prelease, main 分支")
        self.assertNotIn("tags", push, "Push tags 必须彻底退出 CI 触发入口")
        self.assertNotIn("paths-ignore", push, "Push 绝不能包含 paths-ignore，避免文档变更死锁")

        # Pull Request 覆盖 dev, prelease, main，无 paths-ignore
        pr = on.get("pull_request", {})
        self.assertEqual(set(pr.get("branches", [])), {"dev", "prelease", "main"}, "PR 必须包含 dev, prelease, main 分支")
        self.assertNotIn("paths-ignore", pr, "PR 绝不能包含 paths-ignore")

        # Required check job 名称必须为精确匹配的 "Backend & Frontend Checks"
        jobs = wf.get("jobs", {})
        self.assertIn("test-and-build", jobs)
        self.assertEqual(jobs["test-and-build"].get("name"), "Backend & Frontend Checks")

        # Entry job 门禁：限制非授权分支的 workflow_dispatch，同时保留 PR checks 与 dev/prelease/main push/dispatch
        entry_if = jobs["test-and-build"].get("if", "")
        self.assertIn("github.event_name != 'workflow_dispatch'", entry_if)

        # publish-runtime 必须排除 pull_request，仅在 dev push 或 prelease 上构建镜像
        pub_if = jobs["publish-runtime"].get("if", "")
        self.assertIn("github.event_name != 'pull_request'", pub_if)
        self.assertNotIn("refs/tags/v", pub_if)
        self.assertNotIn("refs/heads/release/", pub_if)

        # promote-prelease 必须限定 prelease 分支
        promote_if = jobs["promote-prelease"].get("if", "")
        self.assertIn("github.ref == 'refs/heads/prelease'", promote_if)
        self.assertIn("github.event_name != 'pull_request'", promote_if)

    def test_dependabot_dev_target_and_no_legacy_ecosystems(self):
        self.assertTrue(self.dependabot_path.exists(), "Dependabot 配置文件必须存在")
        with open(self.dependabot_path, "r", encoding="utf-8") as f:
            cfg = self.yaml.safe_load(f)

        self.assertEqual(cfg.get("version"), 2)
        updates = cfg.get("updates", [])
        self.assertEqual(len(updates), 1, "仅保留单一 github-actions 更新配置")
        entry = updates[0]
        self.assertEqual(entry.get("package-ecosystem"), "github-actions")
        self.assertEqual(entry.get("target-branch"), "dev", "Dependabot 目标分支必须为 dev")
        self.assertNotIn("npm", [u.get("package-ecosystem") for u in updates])
        self.assertNotIn("pip", [u.get("package-ecosystem") for u in updates])

    def test_operations_doc_governance_amendment(self):
        content = self.doc_path.read_text(encoding="utf-8")
        self.assertIn("Fast-Forward", content)
        self.assertIn("Backend & Frontend Checks", content)
        self.assertIn("绝不创建 GitHub Release", content)
        self.assertTrue("prelease" in content and "唯一" in content and "发布" in content, "文档必须明确 prelease 唯一预发布分支")
        self.assertIn("严禁强推代码分支", content)

    def test_workflow_dispatch_other_ref_skips_entry_and_publish(self):
        """workflow_dispatch 触发规则与发布分支隔离验证"""
        with open(self.ci_path, "r", encoding="utf-8") as f:
            wf = self.yaml.safe_load(f)

        jobs = wf.get("jobs", {})
        entry_if = jobs["test-and-build"].get("if", "")
        pub_if = jobs["publish-runtime"].get("if", "")
        promote_if = jobs["promote-prelease"].get("if", "")

        def eval_entry(event: str, ref: str) -> bool:
            expr = entry_if.replace("&&", " and ").replace("||", " or ")
            expr = expr.replace("github.event_name", "event").replace("github.ref", "ref")
            return safe_eval_bool(expr, {"event": event, "ref": ref})

        def eval_pub(event: str, ref: str, result: str = "success", ui_result: str = "success") -> bool:
            expr = pub_if.replace("&&", " and ").replace("||", " or ")
            expr = (
                expr.replace("needs.test-and-build.result", "result")
                .replace("needs.ui-acceptance.result", "ui_result")
                .replace("github.event_name", "event")
                .replace("github.ref", "ref")
            )
            return safe_eval_bool(expr, {"result": result, "ui_result": ui_result, "event": event, "ref": ref})

        def eval_promote(event: str, ref: str, tb_res: str = "success", pub_res: str = "success", ui_res: str = "success") -> bool:
            expr = promote_if.replace("&&", " and ").replace("||", " or ")
            expr = (
                expr.replace("needs.test-and-build.result", "tb_res")
                .replace("needs.ui-acceptance.result", "ui_res")
                .replace("needs.publish-runtime.result", "pub_res")
                .replace("github.event_name", "event")
                .replace("github.ref", "ref")
            )
            return safe_eval_bool(expr, {"tb_res": tb_res, "ui_res": ui_res, "pub_res": pub_res, "event": event, "ref": ref})

        # Failed/skipped/cancelled UI never permits either image path or Release.
        for state in ('failure', 'skipped', 'cancelled'):
            self.assertFalse(eval_pub('push', 'refs/heads/prelease', ui_result=state))
            self.assertFalse(eval_promote('push', 'refs/heads/prelease', ui_res=state))
        self.assertFalse(eval_pub('workflow_dispatch', 'refs/heads/dev'))

        # prelease 分支：entry 执行，publish 执行，promote 执行
        self.assertTrue(eval_entry("push", "refs/heads/prelease"))
        self.assertTrue(eval_pub("push", "refs/heads/prelease"))
        self.assertTrue(eval_promote("push", "refs/heads/prelease"))

        self.assertTrue(eval_entry("workflow_dispatch", "refs/heads/prelease"))
        self.assertTrue(eval_pub("workflow_dispatch", "refs/heads/prelease"))
        self.assertTrue(eval_promote("workflow_dispatch", "refs/heads/prelease"))

        # dev 分支：entry 执行，publish 执行（构建测试镜像），但 promote 绝不执行！
        self.assertTrue(eval_entry("push", "refs/heads/dev"))
        self.assertTrue(eval_pub("push", "refs/heads/dev"))
        self.assertFalse(eval_promote("push", "refs/heads/dev"), "dev push 绝不能触发发布 promote")

        # main 分支：entry 执行，publish 与 promote 绝不执行！
        self.assertTrue(eval_entry("push", "refs/heads/main"))
        self.assertFalse(eval_pub("push", "refs/heads/main"), "main push 绝不构建/推送运行时镜像")
        self.assertFalse(eval_promote("push", "refs/heads/main"), "main push 绝不触发发布 promote")

        # 非授权分支 (task/*, release/*, tags) 的 workflow_dispatch：entry、publish、promote 均跳过
        for other_ref in (
            "refs/heads/task/csp-cloud-build-integration",
            "refs/heads/release/20261010-01",
            "refs/tags/v1.0.0",
        ):
            self.assertFalse(eval_entry("workflow_dispatch", other_ref),
                             f"非授权分支 {other_ref} 的 workflow_dispatch 必须跳过 entry 检查")
            self.assertFalse(eval_pub("workflow_dispatch", other_ref),
                             f"非授权分支 {other_ref} 的 workflow_dispatch 必须跳过 publish")
            self.assertFalse(eval_promote("workflow_dispatch", other_ref),
                             f"非授权分支 {other_ref} 的 workflow_dispatch 必须跳过 promote")

        # PR 流程保护：PR (merge ref) 必须执行 entry 检查以提供绿标，且绝不执行 publish 与 promote
        self.assertTrue(eval_entry("pull_request", "refs/pull/99/merge"),
                        "PR 必须执行 entry 检查以提供绿标")
        self.assertFalse(eval_pub("pull_request", "refs/pull/99/merge"),
                         "PR 绝不能执行 publish")
        self.assertFalse(eval_promote("pull_request", "refs/pull/99/merge"),
                         "PR 绝不能执行 promote")


class TestHostedUIAcceptance(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        import yaml
        cls.workflow = yaml.safe_load((REPO_ROOT / '.github/workflows/ci.yml').read_text())
        spec = importlib.util.spec_from_file_location('hosted_ui', REPO_ROOT / '.github/scripts/run_ui_acceptance.py')
        cls.runner = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(cls.runner)

    def test_same_sha_dag_full_browser_and_export_whitelist(self):
        jobs = self.workflow['jobs']
        ui = jobs['ui-acceptance']
        self.assertEqual(ui['needs'], ['test-and-build'])
        self.assertEqual(ui['if'], "needs.test-and-build.result == 'success'")
        self.assertEqual(ui['runs-on'], 'ubuntu-latest')
        self.assertLessEqual(ui['timeout-minutes'], 15)
        self.assertEqual(ui['permissions'], {'contents': 'read'})
        steps = ui['steps']
        self.assertEqual(next(s for s in steps if 'checkout@' in s.get('uses', ''))['with']['ref'], '${{ github.sha }}')
        self.assertEqual(next(s for s in steps if 'download-artifact@' in s.get('uses', ''))['with'], {'name': 'csp-linux-amd64', 'path': 'bin'})
        runs = '\n'.join(s.get('run', '') for s in steps)
        self.assertIn('install --with-deps --no-shell chromium', runs)
        self.assertIn('run_ui_acceptance.py', runs)
        for forbidden in ('go build', 'go test', 'npm test', 'npm run build', 'docker build'):
            self.assertNotIn(forbidden, runs)
        upload = next(s for s in steps if 'upload-artifact@' in s.get('uses', ''))
        self.assertEqual(upload['if'], 'always()')
        self.assertEqual(set(upload['with']['path'].split()), {'ui-evidence/summary.json', 'ui-evidence/masked-*.png'})
        self.assertIn('github.sha', upload['with']['name'])
        for name in ('publish-runtime', 'promote-prelease'):
            self.assertIn('ui-acceptance', jobs[name]['needs'])
            self.assertIn("needs.ui-acceptance.result == 'success'", jobs[name]['if'])
        config = (REPO_ROOT / 'web/e2e/playwright.config.ts').read_text()
        for contract in ("channel: 'chromium'", 'retries: 0', 'workers: 1', "trace: 'retain-on-failure'", "screenshot: 'off'"):
            self.assertIn(contract, config)
        self.assertNotIn('go build', (REPO_ROOT / 'web/e2e/auth-real-server.spec.ts').read_text())
        runner_source = (REPO_ROOT / '.github/scripts/run_ui_acceptance.py').read_text()
        self.assertLess(runner_source.index('api_checks(origin, token)\n'), runner_source.index("ui = owner.spawn("))

    def fixture_report(self, private, mode, status='passed', canary='PRIVATE_CANARY'):
        results = private / f'results-{mode}' / 'test-case'
        results.mkdir(parents=True, exist_ok=True)
        image = results / 'masked.png'
        image.write_bytes(b'\x89PNG\r\n\x1a\nsynthetic-png-fixture')
        (results / 'trace.zip').write_text(canary)
        report = {'errors': [], 'suites': [{'specs': [{'title': canary, 'file': 'auth-real-server.spec.ts', 'line': 12, 'tests': [{
            'results': [{'status': status, 'errors': [{'message': canary + ' intentional-evidence-probe',
                                                    'location': {'file': 'auth-real-server.spec.ts', 'line': 40, 'column': 3}}],
                         'attachments': [{'name': 'trace', 'path': str(results / 'trace.zip')},
                                         {'name': 'redacted-screenshot', 'contentType': 'image/png', 'path': str(image)}]}]}]}]}]}
        self.runner.private_json(private / f'report-{mode}.json', report)
        self.runner.private_json(private / f'browser-{mode}.json', {'executable': '/cache/chromium/chrome', 'version': 'HeadlessChrome/145.0', 'channel': 'chromium', 'unifiedHeadless': True})
        self.runner.private_json(private / 'mask-canary.json', {'equalPixels': True})
        return report

    def test_failed_assertion_and_secret_canary_export_is_narrow(self):
        with tempfile.TemporaryDirectory() as directory:
            private, export = Path(directory) / 'private', Path(directory) / 'public'
            private.mkdir(); export.mkdir()
            self.fixture_report(private, 'evidence-probe', 'failed')
            summary = self.runner.export_report(private, export, 'evidence-probe', True)
            self.assertEqual(summary['status'], 'expected-failure-proved')
            self.assertTrue(summary['retainedPrivateTrace'])
            self.assertTrue(summary['maskCanaryEqualPixels'])
            self.runner.private_json(export / 'summary.json', summary)
            self.runner.verify_canary_exclusion(export, 'PRIVATE_CANARY')
            self.assertEqual(sorted(p.name for p in export.iterdir()), ['masked-evidence-probe-1.png', 'summary.json'])
            self.assertNotIn('PRIVATE_CANARY', (export / 'summary.json').read_text())
            (private / 'mask-canary.json').unlink()
            self.assertEqual(self.runner.export_report(private, export, 'evidence-probe', True)['status'], 'failed')
            (export / 'raw.log').write_text('PRIVATE_CANARY')
            with self.assertRaises(RuntimeError):
                self.runner.verify_canary_exclusion(export, 'PRIVATE_CANARY')

    def test_real_ui_failure_skip_timeout_never_passes_and_keeps_site(self):
        with tempfile.TemporaryDirectory() as directory:
            private, export = Path(directory) / 'private', Path(directory) / 'public'
            private.mkdir(); export.mkdir()
            for status in ('passed', 'failed', 'skipped', 'timedOut', 'interrupted'):
                with self.subTest(status=status):
                    self.fixture_report(private, 'open', status)
                    evidence = self.runner.export_report(private, export, 'open')
                    self.assertEqual(evidence['status'], 'passed' if status == 'passed' else 'failed')
                    self.assertEqual(evidence['cases'], [{'file': 'auth-real-server.spec.ts', 'line': 12,
                        'failureLocations': [{'file': 'auth-real-server.spec.ts', 'line': 40, 'column': 3}], 'results': [status]}])
                    self.assertTrue((export / 'masked-open-1.png').is_file())

    def test_screenshot_outside_private_results_is_rejected(self):
        with tempfile.TemporaryDirectory() as directory:
            private, export = Path(directory) / 'private', Path(directory) / 'public'
            private.mkdir(); export.mkdir()
            report = self.fixture_report(private, 'open')
            external = Path(directory) / 'masked.png'
            external.write_bytes(b'\x89PNG\r\n\x1a\n')
            report['suites'][0]['specs'][0]['tests'][0]['results'][0]['attachments'][1]['path'] = str(external)
            self.runner.private_json(private / 'report-open.json', report)
            with self.assertRaisesRegex(RuntimeError, 'outside owned'):
                self.runner.export_report(private, export, 'open')

    def test_owned_group_cleanup_preserves_unrelated_process(self):
        with tempfile.TemporaryDirectory() as directory:
            owner = self.runner.Owner(Path(directory), time.monotonic() + 10)
            sentinel = subprocess.Popen([sys.executable, '-c', 'import time; time.sleep(30)'], start_new_session=True)
            child = owner.spawn('fixture', [sys.executable, '-c', 'import time; time.sleep(30)'], dict(os.environ))
            try:
                self.assertTrue(self.runner.group_members(child.pid))
                self.assertTrue(owner.cleanup())
                self.assertEqual(self.runner.group_members(child.pid), [])
                self.assertIsNone(sentinel.poll())
            finally:
                sentinel.terminate(); sentinel.wait(timeout=3)
                owner.cleanup()

    def test_deadline_owner_survives_killed_python_worker_and_closes_port(self):
        # Real minimal loopback listener, no application compile or host stress.
        # Adopt the watchdog after killing its caller, and reap it ourselves.
        self.assertEqual(self.runner.ctypes.CDLL(None).prctl(36, 1, 0, 0, 0), 0)
        with tempfile.TemporaryDirectory() as directory:
            private = Path(directory)
            code = '''import socket, time, pathlib, os, json
os.setsid()  # Chromium may detach from the CLI process group.
s=socket.socket(); s.bind(('127.0.0.1',0)); s.listen()
pathlib.Path(os.environ['READY']).write_text(json.dumps({'port':s.getsockname()[1], 'pid':os.getpid()}))
time.sleep(30)
'''
            worker_code = '''import importlib.util, pathlib, os, time, sys
spec=importlib.util.spec_from_file_location('runner', sys.argv[1]); mod=importlib.util.module_from_spec(spec); spec.loader.exec_module(mod)
owner=mod.Owner(pathlib.Path(sys.argv[2]), time.monotonic()+3)
child=owner.spawn('listener', [sys.executable, '-c', sys.argv[3]], dict(os.environ))
owner.private.joinpath('group').write_text(str(child.pid))
time.sleep(30)
'''
            worker = subprocess.Popen([sys.executable, '-B', '-c', worker_code, str(REPO_ROOT / '.github/scripts/run_ui_acceptance.py'), directory, code], env={**os.environ, 'READY': str(private / 'ready')}, start_new_session=True)
            pgid = None
            try:
                end = time.monotonic() + 3
                while not (private / 'ready').exists() and time.monotonic() < end:
                    time.sleep(.02)
                self.assertTrue((private / 'ready').exists(), 'Controlled listener did not start')
                ready = json.loads((private / 'ready').read_text())
                pgid = int((private / 'group').read_text())
                worker.kill(); worker.wait(timeout=2)
                end = time.monotonic() + 6
                while self.runner.group_members(pgid) and time.monotonic() < end:
                    time.sleep(.05)
                self.assertEqual(self.runner.group_members(pgid), [], 'Deadline owner left live descendants')
                self.assertFalse(Path('/proc', str(ready['pid'])).exists(), 'Detached listener was not reaped')
                with socket.socket() as sock:
                    self.assertNotEqual(sock.connect_ex(('127.0.0.1', ready['port'])), 0)
            finally:
                if worker.poll() is None:
                    worker.kill(); worker.wait(timeout=2)
                if pgid:
                    if self.runner.group_members(pgid):
                        os.killpg(pgid, signal.SIGKILL)
                    os.waitpid(pgid, 0)

    def test_manifest_consumers_accept_owner_json_secret_and_reject_expiry(self):
        from datetime import datetime, timedelta, timezone
        with tempfile.TemporaryDirectory() as directory:
            private = Path(directory)
            self.runner.private_json(private / 'owner.json', {'ownerPid': os.getpid()})
            self.runner.private_json(private / 'secret.json', {'adminToken': 'synthetic-token'})
            manifest = {'sourceSha': 'a' * 40, 'artifactKind': 'oci-image', 'imageDigest': 'sha256:' + 'b' * 64,
                        'origin': 'http://127.0.0.1:23456', 'allowedOrigins': ['http://127.0.0.1:23456'],
                        'ownershipFile': str(private / 'owner.json'), 'authSecretFile': str(private / 'secret.json'),
                        'authSecretField': 'adminToken', 'deadlineUtc': (datetime.now(timezone.utc) + timedelta(minutes=1)).isoformat()}
            self.runner.private_json(private / 'instance.json', manifest)
            env = {**os.environ, 'CSP_ACCEPTANCE_INSTANCE': str(private / 'instance.json')}
            consumer = REPO_ROOT / 'web/e2e/instance.mjs'
            command = ['node', '--input-type=module', '-e', f"import {{instance}} from {json.dumps(consumer.as_uri())}; if(instance.token!=='synthetic-token')process.exit(2)"]
            result = subprocess.run(command, env=env, capture_output=True, text=True, timeout=5)
            self.assertEqual(result.returncode, 0, result.stderr)
            for change in ({'deadlineUtc': '2020-01-01T00:00:00Z'}, {'origin': 'http://127.0.0.1:18080'}):
                self.runner.private_json(private / 'instance.json', {**manifest, **change})
                result = subprocess.run(command, env=env, capture_output=True, text=True, timeout=5)
                self.assertNotEqual(result.returncode, 0)

    def test_new_and_existing_image_prelease_paths_remain_below_ui_gate(self):
        publish = self.workflow['jobs']['publish-runtime']
        steps = {step.get('id'): step for step in publish['steps'] if step.get('id')}
        self.assertIn('ui-acceptance', publish['needs'])
        self.assertIn("needs.ui-acceptance.result == 'success'", publish['if'])
        self.assertNotIn('if', steps['check-existing'])
        self.assertEqual(steps['build-push']['if'], "steps.check-existing.outputs.image_exists != 'true'")
        self.assertEqual(steps['delivery']['if'], steps['build-push']['if'])
        digest = 'sha256:' + 'd' * 64
        checksum = 'b' * 64
        for ref in ('refs/heads/dev', 'refs/heads/prelease'):
            for path in ('existing', 'new'):
                with self.subTest(ref=ref, image_path=path), tempfile.TemporaryDirectory() as directory:
                    tmp = Path(directory)
                    (tmp / 'bin').mkdir()
                    (tmp / 'bin/csp-linux-amd64.sha256').write_text(checksum + '  csp-linux-amd64\n')
                    (tmp / 'tools').mkdir()
                    docker = tmp / 'tools/docker'
                    docker.write_text('#!/usr/bin/env python3\nimport json,os,sys\nwith open(os.environ["TRACE"],"a") as f: f.write(" ".join(sys.argv[1:])+"\\n")\nif sys.argv[1:2]==["run"]: print(os.environ["BINARY_HASH"]+"  /app/csp")\nelif "inspect" in sys.argv: print(json.dumps({"digest":os.environ["IMAGE_DIGEST"]}))\n')
                    docker.chmod(0o700)
                    env = {**os.environ, 'PATH': str(tmp / 'tools') + ':' + os.environ['PATH'], 'TRACE': str(tmp / 'trace'),
                           'BINARY_HASH': checksum, 'IMAGE_DIGEST': digest, 'PRIMARY_TAG': 'example.invalid/csp:sha-' + 'a' * 40,
                           'TARGET_IMAGE_NAME': 'example.invalid/csp', 'EXPECTED_REVISION': 'a' * 40, 'GITHUB_OUTPUT': str(tmp / 'output')}
                    script = steps['check-existing' if path == 'existing' else 'delivery']['run']
                    script = script.replace('${{ github.ref }}', ref).replace('scripts/cloud-delivery/preflight-pull.sh', 'true')
                    # Keep test artifacts owned; real shell branch, mock only registry/pull boundary.
                    script = script.replace('/tmp/csp-', str(tmp / 'csp-'))
                    result = subprocess.run(['bash', '-euc', script], cwd=tmp, env=env, capture_output=True, text=True, timeout=5)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    trace = (tmp / 'trace').read_text()
                    self.assertEqual(':prelease' in trace, ref.endswith('/prelease'))
                    self.assertIn('image_digest=' + digest, (tmp / 'output').read_text())
                    if path == 'existing' and ref.endswith('/prelease'):
                        self.assertIn('imagetools create --prefer-index=false', trace)
                    git = tmp / 'tools/git'
                    git.write_text('#!/bin/sh\nprintf "1700000000\\n"\n')
                    git.chmod(0o700)
                    meta_script = steps['meta']['run'].replace('${{ github.ref }}', ref).replace('${{ github.sha }}', 'a' * 40).replace('${{ github.run_id }}', '1')
                    (tmp / 'output').unlink()
                    result = subprocess.run(['bash', '-euc', meta_script], cwd=tmp, env=env, capture_output=True, text=True, timeout=5)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual('example.invalid/csp:prelease' in (tmp / 'output').read_text(), ref.endswith('/prelease'))
        self.assertEqual(steps['build-push']['with']['tags'], '${{ steps.meta.outputs.push_tags }}')

    def test_comparison_memory_area_exit_and_missing_sample_contract(self):
        def sample(at, count, pss):
            return {'at': at, 'browser': {'count': count, 'pssBytes': pss}}
        rows = [sample(0, 0, 0), sample(1, 1, 100), sample(3, 2, 300), sample(4, 0, 0)]
        result = self.runner.memory_metrics(rows, 'browser')
        self.assertEqual(result['peakSampledPssBytes'], 300)
        self.assertEqual(result['pssByteSeconds'], 400)  # (100+300)/2 * 2; no fabricated edges.
        self.assertEqual(result['areaCoveredSeconds'], 2)
        self.assertEqual(result['exitObservedSeconds'], 4)
        self.assertEqual(result['exitObservationWindowSeconds'], 1)
        with self.assertRaisesRegex(RuntimeError, 'exit'):
            self.runner.memory_metrics(rows[:-1], 'browser')
        with self.assertRaisesRegex(RuntimeError, 'PSS'):
            self.runner.memory_metrics([rows[0], sample(1, 1, None), rows[2], rows[3]], 'browser')
        with self.assertRaisesRegex(RuntimeError, 'samples'):
            self.runner.memory_metrics([rows[0], rows[1], rows[3]], 'browser')
        self.assertEqual(self.runner.counter_delta({'oom': 4, 'oom_kill': 2}, {'oom': 5, 'oom_kill': 3}), {'oom': 1, 'oom_kill': 1})
        self.assertIsNone(self.runner.counter_delta(None, {'oom': 0}))
        self.assertIsNone(self.runner.counter_delta({'oom': 5}, {'oom': 4}))

    def test_comparison_pair_gate_requires_identity_cleanup_and_exit_not_saving(self):
        import copy
        arms = []
        for mode in self.runner.COMPARISON_MODES:
            arm = dict(arm=mode, sourceSha='a' * 40, binaryChecksum='b' * 64, initialStateChecksum='c' * 64,
                       browserIdentity={'version': 'HeadlessChrome/145.0', 'channel': 'chromium', 'unifiedHeadless': True},
                       browserExecutableChecksum='d' * 64, viewportWidth=1440, viewportHeight=900,
                       measurementStartedMonotonicSeconds=100 if mode == 'compare-early' else 120,
                       businessPassed=True, portClosed=True, privateDirectoryClosed=True, processIdentitiesClosed=True,
                       oneBrowserReused=True, preparationStartedSeconds=1, preparationEndedSeconds=3, uiEndedSeconds=6,
                       browser={'firstObservedSeconds': .5 if mode == 'compare-early' else 3.5, 'exitObservedSeconds': 7,
                                'peakSampledPssBytes': 100 if mode == 'compare-early' else 500},
                       csp={'exitObservedSeconds': 8})
            arms.append(arm)
        self.runner.validate_comparison(arms)  # A noisier/larger late peak is not a failure.
        for key, value in [('binaryChecksum', 'e' * 64), ('browserExecutableChecksum', 'f' * 64),
                           ('initialStateChecksum', 'f' * 64), ('businessPassed', False), ('portClosed', False),
                           ('privateDirectoryClosed', False), ('processIdentitiesClosed', False), ('oneBrowserReused', False)]:
            with self.subTest(key=key):
                changed = copy.deepcopy(arms)
                changed[1][key] = value
                with self.assertRaises(RuntimeError):
                    self.runner.validate_comparison(changed)
        changed = copy.deepcopy(arms)
        changed[1]['browser']['exitObservedSeconds'] = 5
        with self.assertRaisesRegex(RuntimeError, 'exit'):
            self.runner.validate_comparison(changed)
        changed = copy.deepcopy(arms)
        changed[1]['measurementStartedMonotonicSeconds'] = 105
        with self.assertRaisesRegex(RuntimeError, 'overlapped'):
            self.runner.validate_comparison(changed)
        changed = copy.deepcopy(arms)
        changed[1]['browser']['firstObservedSeconds'] = 2
        with self.assertRaisesRegex(RuntimeError, 'overlapped'):
            self.runner.validate_comparison(changed)

    def test_comparison_preparation_observation_rejects_late_browser_and_missing_health(self):
        with tempfile.TemporaryDirectory() as directory:
            private = Path(directory)
            measurement = self.runner.OwnedMeasurement(Path(sys.executable), private)
            measurement.started = 100
            measurement.marks = {'browser-launch': 3, 'service-ready': .5, 'preparation': 1, 'preparation-end': 2}
            measurement.browser_roots = {(900001, '1')}
            measurement.browser_identities = {(900001, '1')}
            measurement.csp_identities = {(900002, '1')}
            measurement.health_checks = 1
            def row(at, phase, browser, csp):
                return {'at': at, 'stage': phase, 'browser': {'count': browser, 'pssBytes': browser * 100},
                        'csp': {'count': csp, 'pssBytes': csp * 50}}
            measurement.samples = [row(.5, 'startup', 0, 1), row(1, 'preparation', 0, 1),
                                   row(2, 'preparation-end', 0, 1), row(3, 'browser-launch', 1, 1),
                                   row(4, 'browser-launch', 1, 1), row(5, 'ui-exited', 0, 1), row(6, 'service-exited', 0, 0)]
            for name, at in [('started', 103), ('ended', 104)]:
                self.runner.private_json(private / f'ui-{name}.json', {'monotonic': at, 'viewport': {'width': 1440, 'height': 900}})
            # Only replace PID absence checks; timestamps/PSS/prep/health logic is real.
            original_read = Path.read_text
            def read_without_fixture_pids(path, *args, **kwargs):
                if str(path).startswith('/proc/90000'):
                    raise FileNotFoundError()
                return original_read(path, *args, **kwargs)
            with patch.object(Path, 'read_text', autospec=True, side_effect=read_without_fixture_pids):
                evidence = measurement.report('compare-late')
                self.assertFalse(evidence['browserDuringPreparation'])
                self.assertEqual(evidence['browserPreparationOverlapSamples'], 0)
                measurement.samples[1]['browser'] = {'count': 1, 'pssBytes': 100}
                with self.assertRaisesRegex(RuntimeError, 'preparation lifetime'):
                    measurement.report('compare-late')
                measurement.samples[1]['browser'] = {'count': 0, 'pssBytes': 0}
                measurement.health_checks = 0
                with self.assertRaisesRegex(RuntimeError, 'unobserved'):
                    measurement.report('compare-late')

    def test_comparison_sampler_reads_real_owned_pss_and_exit(self):
        # A standard-library child verifies procfs/PSS/exit measurement, NOT CSP or Chrome capacity.
        with tempfile.TemporaryDirectory() as directory:
            private = Path(directory)
            measurement = self.runner.OwnedMeasurement(Path(sys.executable), private)
            measurement.start()
            child = subprocess.Popen([sys.executable, '-c', 'import time; time.sleep(20)'])
            try:
                end = time.monotonic() + 3
                while time.monotonic() < end:
                    measurement.sample()
                    if sum(row['csp']['count'] > 0 for row in measurement.samples) >= 3:
                        break
                    time.sleep(.05)
                self.assertIn(child.pid, [pid for pid, _ in measurement.csp_identities])
            finally:
                child.terminate(); child.wait(timeout=3)
                measurement.finish()
            metrics = self.runner.memory_metrics(measurement.samples, 'csp')
            self.assertGreater(metrics['peakSampledPssBytes'], 0)
            self.assertGreater(metrics['pssByteSeconds'], 0)
            self.assertGreater(metrics['exitObservedSeconds'], metrics['lastObservedSeconds'])
            self.assertEqual(measurement.samples[-1]['csp']['count'], 0)

    def test_comparison_entry_reuses_real_dns_no_controlled_delay_or_build(self):
        source = (REPO_ROOT / '.github/scripts/run_ui_acceptance.py').read_text()
        comparator = source[source.index('def compare_lifecycle'):source.index('def validate_comparison')]
        self.assertIn('api_checks(origin,', comparator)
        self.assertIn('measurement.mark(\'preparation\')', comparator)
        self.assertIn('measurement.report(mode)', comparator)
        self.assertIn('compare_lifecycle(owner, binary, sha, checksum, env, export, summary[\'comparison\'])', source)
        self.assertNotIn('browserRunning=False', source)
        self.assertNotIn('sleep(3)', comparator)
        self.assertNotIn('go build', comparator)
        config = (REPO_ROOT / 'web/e2e/playwright.config.ts').read_text()
        self.assertIn("comparison ? 'comparison.spec.ts'", config)
        for file in ('comparison.spec.ts', 'business-real-server.spec.ts'):
            content = (REPO_ROOT / 'web/e2e' / file).read_text()
            self.assertIn('await runDnsScenario(page)', content)
            self.assertNotIn('page.route', content)
        scenario = (REPO_ROOT / 'web/e2e/dns-scenario.ts').read_text()
        self.assertIn('await page.reload()', scenario)
        self.assertIn("page.getByTestId('dns-save').click()", scenario)

    def test_comparison_screenshots_use_existing_export_whitelist(self):
        with tempfile.TemporaryDirectory() as directory:
            private, export = Path(directory) / 'private', Path(directory) / 'public'
            private.mkdir(); export.mkdir()
            for mode in self.runner.COMPARISON_MODES:
                self.fixture_report(private, mode)
                evidence = self.runner.export_report(private, export, mode)
                self.assertEqual(evidence['status'], 'passed')
                self.assertEqual(evidence['screenshots'], [f'masked-{mode}-1.png'])
            self.runner.verify_canary_exclusion(export, 'PRIVATE_CANARY')

    def test_legacy_entries_fail_closed_before_build_browser_or_network(self):
        env = {key: value for key, value in os.environ.items() if not key.startswith('CSP_') and key not in ('BASE_URL', 'EVIDENCE_DIR')}
        for filename in ('run_e2e_harness.sh', 'run_authenticated_acceptance.sh', 'test_real_api_e2e.sh', 'critic_audit_e2e.cjs'):
            with self.subTest(entry=filename):
                path = REPO_ROOT / 'scripts' / filename
                content = path.read_text()
                for forbidden in ('go build', 'go test', 'chromium.launch', "|| 'http://127.0.0.1:18080'"):
                    self.assertNotIn(forbidden, content)
                result = subprocess.run(['node' if filename.endswith('.cjs') else 'bash', str(path)], env=env, capture_output=True, text=True, timeout=5)
                self.assertNotEqual(result.returncode, 0)
        result = subprocess.run([sys.executable, '-B', str(REPO_ROOT / '.github/scripts/run_ui_acceptance.py'), '--binary', '/nonexistent', '--export-dir', '/nonexistent'], env=env, capture_output=True, text=True, timeout=5)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('GitHub-hosted', result.stderr)


if __name__ == "__main__":
    unittest.main()
