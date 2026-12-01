# CSP 云交付与隔离验证操作手册

## 1. 范围、当前权威与授权边界

本手册规范 CSP 预构建容器镜像的云端发布、隔离验证与生产受控部署流程。交付遵循规范收敛原则，明确发布通道、镜像策略与文档安全边界。当前用户明确允许公开镜像，撤销私有 visibility/API/匿名拒绝门禁，不撤销独立审查、编译质量、不可变制品验证与敏感数据保护。本轮只收敛发布源与部署配置规范，不修改 ignored 的 owner 生产配置 `docker-compose.yml`，不触碰生产数据库、不 refresh 真实订阅、不启停生产容器；目前本轮没有生产部署授权。

已确认远端 `origin/dev` 有云交付与工具链历史，本地有尚未提交的业务改动。导入正规交付文件不表示已合并分支。后续必须先完成独立审查、按明确授权提交源码，再在独立 integration tree 正常合并并保留 `origin/dev` 祖先；不在 dirty 工作树 merge/rebase，不 force push。具体提交与归档冲突处理记录在受控工件中，不把旧 SHA 写成未来发布版本。

### 当前验收边界

- 镜像命名全面标准化为公开包 `ghcr.io/einck0/clash-sub-parser`。先前过渡期使用的历史包名 `ghcr.io/einck0/csp-runtime-private` 及其人工私有门禁已废除。CSP 容器镜像与源码均公开，不包含任何机密或敏感数据（数据库与 Token 为外部挂载/环境变量传入），严禁擅自删除历史公开包。
- 镜像发布允许匿名拉取；发布不依赖 OWNER_PAT 或 GitHub Packages visibility API；使用既有 Actions `GITHUB_TOKEN` 实际 push/read 证明权限。先前私有门禁阻断与通知属于被新授权覆盖的历史事实，不再作为当前阻断。
- 宿主机零编译红线：宿主机严禁执行 `go build`、`go test`、`npm run build`、`npm test` 等重型编译操作。生产环境严格通过预构建容器镜像拉取部署。
- `auto_test` 尚未完整实现，不能把兼容导入或本地绿色测试称作完整产品验收。
- 本机合成预览只运行已验证的云端预构建产物，不在此服务器或其本地 Docker 编译；预览成功不证明生产已上线。独立审查、适用的 UI 验收、真实云构建与镜像 identity 仍须分别保留证据。

## 2. Same-SHA 构建链与官方入口

唯一官方 CI 为 [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml)：

1. 固定 checkout `${{ github.sha }}`；Node 22 下 `web/npm ci --include=dev`、type-check、unit tests 和 build。
2. 清空 **CI runner 内** `internal/webassets/dist`，完整复制该次 `web/dist`，避免混入旧 bundle。不要在正式工作树提前刷新 embedded assets。
3. 按 `go.mod` 设置 Go，执行 mod verify、带 `with_quic with_wireguard` 的 vet/tests，安装 CI 测试所需协议二进制、准备合成 legacy archive。
4. `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags "with_quic with_wireguard"` 仅编译一次到 `bin/csp-linux-amd64`；通过 `-X clash-sub-parser/internal/platform.Commit=<sha> -X clash-sub-parser/internal/platform.BuildDate=<RFC3339>` 接入实际 CLI/platform 元数据，并检查 `--version`。
5. 校验 static ELF（readelf 失败或存在 INTERP 都失败），生成 `csp-linux-amd64.sha256`、上传 artifact。
6. `ui-acceptance` 下载该次构建的同 SHA binary/checksum，在 GitHub-hosted runner 上启动全新合成实例；完整 Chromium 统一无头模式运行真实认证与业务点击验收，不再编译。仅上传白名单脱敏证据，原始 trace、凭据与 profile 不上传。
7. `publish-runtime` 必须等待 checks 与 UI 均成功，下载并验算同一个 binary，再检查 static ELF 与 `--version` 的同 SHA；交给 [Dockerfile.runtime](../../Dockerfile.runtime)。此镜像不包含 Go/Node 编译过程，不重复构建前端或 Go；只 COPY 编译后二进制，不带配置、数据库、维护清单或秘密。新建镜像和复用已有 SHA 镜像两条路径中的 `:prelease` alias 更新均在 UI 门禁之后。
8. OCI `COMMIT_SHA`/`BUILD_DATE` 表示源码版本和镜像打包时间，二进制 buildTime 为上一步实际编译时间；两者不必相等。镜像绑定 `sha-<完整SHA>` 和 run 标签，交付使用 `@sha256:<digest>`，不使用可变 latest。

### 开发云测与发布分离机制

依据 GitHub 交付新契约，开发测试与预发布彻底解耦：

- **`dev` 推送云测**：`dev` 分支的 push 自动触发完整的 Go/Web 检查与编译（`Backend & Frontend Checks`）；通过后 `publish-runtime` 构建并推送不可变镜像 `sha-<fullsha>` 与 `@sha256:<digest>`。此时 `promote-prelease` 发布 job **严格被跳过（skipped）**。`dev` 推送绝不创建 GitHub Release，绝不修改发布 tag，确保日常云端验证不污染公开发布渠道。
- **`prelease` 分支与唯一预发布**：`prelease` 是唯一专用的预发布分支。在 `dev` 云端验证全绿且经独立审查后，由主脑通过 Fast-Forward 快进推进远端 `prelease` 分支（严禁强推代码分支）。仅当 `prelease` 分支触发并跑通完整门禁后，`promote-prelease` 才会创建或原子更新唯一的滚动 GitHub Release `prelease`（Tag 名固定为 `prelease`，`prerelease=true`，`make_latest=false`）。
- **发布制品与元数据**：唯一 Release 挂载 `csp-linux-amd64` 二进制、`csp-linux-amd64.sha256` 校验和，以及 `release-metadata.json`（包含 `source_sha`、`run_id`、`binary_sha256`、`image_digest` 等）。固定 tag `prelease` 是明确可移动的渠道指针，而镜像 sha 标签与 digest 保持物理不可变。发布过程严格串行，下载校验资产，失败不假报完成。
- **历史 Release 收敛**：历史由每 dev 提交自动生成的 17 个旧 `prelease-<7hex>` Release 对象予以收敛清理，但在清理前已在受控本地环境中提取并核对了现生产 `062955f` 与回滚基线 `4b1fbcb` 的离线恢复材料。收敛操作不删除任何 GHCR 镜像 digest，不删除历史 git tag 或 commit。

分支与事件语义以当前工作流为准：`dev`、`prelease`、`main` 的 push/pull_request 及受支持的手动运行执行检查与 UI；PR 不发布镜像，`main` 不自动发布。`dev` push 在新门禁成功后构建 runtime 镜像而 Release skipped；`dev` workflow_dispatch 的 runtime skipped 是现有预期，不能冒称镜像验证成功。`prelease` 的 push/workflow_dispatch 只有完整门禁成功后才更新镜像渠道和滚动 Release。本次验收不通过实际晋级 `prelease` 来验证发布；未运行的分支由合同回归和审查覆盖并明确标注。无临时远端构建分支，无强推；工作流无 `paths-ignore`，纯文档修订同样经过必需检查。只有镜像 job 具备 `packages: write`，只有发布 job 具备 `contents: write`；其余/default 为 contents read。正常 Actions `GITHUB_TOKEN` 执行发布，不读取本机 token 或要求 OWNER_PAT。

本地开发 [Dockerfile](../../Dockerfile) 是独立多阶段构建入口，使用官方 npm HTTPS lockfile、构建 tags 和同样的 platform.Commit/platform.BuildDate 链接参数（以 COMMIT_SHA/BUILD_DATE 构建参数传入），不经 main 别名或 init 动态覆盖；它不是生产现场编译入口。

### 开源行业标杆对照（Prior Art）

针对构建、容器设计与交付模型，对比成熟的 Go + Web 全栈开源项目（Gitea、Mihomo / Sing-box、Caddy），确立标准交付规范：

| 标杆项目 | Dockerfile 设计 | CI/CD 构建流 | 镜像命名与可见性 | 宿主机部署模型 |
| :--- | :--- | :--- | :--- | :--- |
| **Gitea** (Go + Vue) | 多阶段 `Dockerfile` (Node 构建前端 -> Go 构建二进制 -> Alpine/Rootless 运行时，固定 UID/GID)。 | GitHub Actions 编译二进制发布 Release，构建多架构容器推送至 GHCR / Docker Hub。 | 公开 `ghcr.io/go-gitea/gitea`，标签 `:latest`、`:version`、`:dev`。无 `-private` 命名。 | 服务器通过 Docker Compose 拉取预构建镜像。生产宿主绝不执行本地编译。 |
| **Mihomo / Sing-box** (Go 核心 + Web 控制台) | 独立容器用多阶段构建；CI 构建发布二进制后单阶段打包镜像以降低 Runner 负载。 | GitHub Actions 响应 `dev`/`main` 推送，跑全量测试矩阵，发布 prerelease 与标签。 | 公开 `ghcr.io/metacubex/mihomo`、`ghcr.io/sagernet/sing-box`。 | 终端与服务器拉取制品或镜像，零临时远端分支蔓延。 |
| **Caddy** (Go + 插件) | 多阶段 `builder` + 极简 `alpine` 运行时。自定义构建在本地或官方镜像中使用 `xcaddy`。 | CI 自动化构建 Release，发布带 SHA256 校验和的二进制并推送官方镜像。 | 公开 `caddy:latest`、`caddy:alpine`。 | 生产拉取预构建镜像或官方二进制。 |
| **CSP（标准化交付）** | 双 Dockerfile 架构：多阶段 `Dockerfile` 供独立复现；轻量 `Dockerfile.runtime` 供 CI 制品直装。 | 推送 `dev` 触发 CI，测试一次性静态二进制，直装镜像推送到 GHCR，发布单一预发布。废除废弃工作流 `pages.yml`。 | 标准化公开包 `ghcr.io/einck0/clash-sub-parser`，标签 `:sha-<fullsha>`、`:prelease`（单一滚动渠道指针）与不可变 `@sha256:<digest>`。 | 宿主机严格拉取预构建镜像（零本地编译）。开发者直推 `dev`，绝不在 origin 创建临时分支。 |

### 双 Dockerfile 设计原则

1. **标准多阶段 `Dockerfile`**：
   - 包含完整三阶段（`node:22-alpine` -> `golang:1.27.1-alpine` -> `alpine:3.20`）。
   - 为开发者或外部自动化构建系统提供“开箱即用”的标准容器构建能力，零外部工具链依赖。
2. **轻量 CI 制品打包 `Dockerfile.runtime`**：
   - 基于 `alpine:3.20`，直接 `COPY` CI Runner 中已经过 vet、单元测试与 static ELF 校验的 `bin/csp-linux-amd64`。
   - 避免在容器构建阶段二次执行 `npm ci && npm run build` 和 `go build`，消除 Runner 负载冗余，并保证“测试的二进制”与“容器内的二进制”100% 字节一致。
3. **一致的运行时安全约束**：
   - 两个 Dockerfile 共享相同的运行时特征：Alpine 3.20 基础镜像、非 root 用户 `appuser` (UID/GID 10001:10001)、工作目录 `/app`、数据卷 `/data` (权限 750)、服务端口 18080 以及 `/healthz` 探针。
4. **废除冗余工作流**：
   - 彻底删除历史废弃的 `.github/workflows/pages.yml`。CSP 前端控制台直接通过 Go `//go:embed` 嵌入二进制并在端口 18080 提供服务，无需且不再维护独立的静态 GitHub Pages。

### 本地轻量验证

```bash
# 本机轻量验证（不触发真实 Go 双 build 用例）
python3 -B -m unittest discover -s tests/cloud-delivery -p 'test_cloud_delivery.py' -v
python3 -B .github/scripts/test_ci_synthetic.py
# 必须显式使用 scratch 路径；现存 archive 会被拒绝覆盖。
python3 -B .github/scripts/setup_test_archive.py "${TMPDIR:-/tmp}/csp-synthetic-archive.db"
# tests/cloud-delivery/test_build_metadata.py 仍保留，执行真实 CI/Docker Go 双 build；
# 本机按用户要求不运行。此 metadata 回归及 Go/web 编译、vet、测试均在 dev Actions 执行。
```

Synthetic CI suite 使用 Python unittest/PyYAML、Compose config 和 buildx definition check；registry/GitHub prerelease 响应全部 mock，不调用真实发布 API。覆盖 dev 成功依赖、PR/失败不发布、同 artifact/exact-SHA、不可变重跑、metadata digest 与拒绝覆盖；不把模拟权限视为云端实测。Compose config 不启动服务。真实 archive 不是测试输出路径；旧 Go archive tests 仍有历史固定路径约束，只在已具备隔离测试宿主时运行，不用本机真实备份填造夹具。

## 3. 公开允许的不可变 identity 门禁（fail-closed）

Active CI 不调用 [check_ghcr_private_gate.py](../../.github/scripts/check_ghcr_private_gate.py)。该文件及其 mock 测试仅保留历史私有工具语义，不代表当前发布策略，也不被改成无条件成功。

1. Buildx push 必须产生 `sha256:<64hex>` digest，远端 primary tag 的 manifest digest 必须与它相等。
2. [preflight-pull.sh](../../scripts/cloud-delivery/preflight-pull.sh) 约束固定 owner `einck0`、预期包、完整 source revision 与不可变引用，拒绝 mutable tag/错误 owner/短 digest。
3. 真实 `docker pull --platform linux/amd64 package@digest` 后解析 Docker inspect JSON，必须是单镜像、linux/amd64、`RepoDigests` 精确包含完整 package@digest，且 OCI `org.opencontainers.image.revision` 等于预期 source SHA。其他 label 中出现 digest 不算证明；缺 revision/拉取失败均失败。
4. PUBLIC/匿名 pull 成功不是 failure。Docker 使用匿名访问或正常 credential helper/config；脚本不读取 config 原文或提取 token，不要求私有 API/PAT。

```bash
# 显式授权的实际拉取与 identity 验证，不启动容器
scripts/cloud-delivery/preflight-pull.sh --image "$APPROVED_IMAGE_DIGEST" \
  --expected-revision "$REVIEWED_SOURCE_SHA"
# 已缓存镜像的本地 identity 验证；缺失或不一致即非零
scripts/cloud-delivery/preflight-pull.sh --image "$APPROVED_IMAGE_DIGEST" \
  --expected-revision "$REVIEWED_SOURCE_SHA" --check-only
```

`--dry-run` 只验证格式，绝不声称已验证镜像。默认包使用标准化公开名称 `ghcr.io/einck0/clash-sub-parser`，历史名称 `ghcr.io/einck0/csp-runtime-private` 已废弃，严禁擅自删除历史公开包。需要其他同 owner 包时必须显式传 `--expected-package`，不修改默认发布 scope。

严禁向用户索取明文 Token。如普通 Docker 拉取需要凭据，由操作者在安全终端自行使用 `docker login --password-stdin`（拉取最小 `read:packages`），不由本脚本配置。Docker config 的 base64 不是加密，文件应为 0600；不读取、打印或提取现存凭据，不将其写进报告。

## 4. Compose 职责与不变量

| 文件 | 职责 | 约束 |
| --- | --- | --- |
| [docker-compose.dev.yml](../../docker-compose.dev.yml) | 明确 local build | 独立 dev 容器/卷；供本地源码编译开发使用，不用于生产 rollout |
| [docker-compose.prod.yml](../../docker-compose.prod.yml) | image-only 发布模板 | `CSP_IMAGE` 必填，无 build，显式 `pull_policy: always`；保留 loopback 17000/18080 → 18080、`csp-v1-data`、host proxy extra_hosts |
| [docker-compose.example.yml](../../docker-compose.example.yml) | 普通用户部署样例 | 默认引用预构建公开 GHCR 镜像（`:prelease` 渠道或指定 digest），显式 `pull_policy: always`，无 build |
| [docker-compose.isolated.yml](../../docker-compose.isolated.yml) | 合成隔离预览 | 独立 project/端口/全新卷、run-marker 标签、无 restart，无 build |
| `docker-compose.yml` | ignored owner 生产配置 | 本轮不修改；模板不自动替换此文件 |

生产部署目录由环境变量 `$PROJECT_DIR`（或项目部署根目录 `./`）指定；历史记录的非 root UID/GID 是 10001:10001、卷目录权限 750。它们不是永远有效的动态证据，正式运维前只读核对，不能据此自动 chown/chmod。生产端口 17000/18080 不供自动测试或预览使用。

隔离 Compose 默认命令包含 `--disable-subscription-scheduler --disable-probe-coordinator`，两个后台协调器均被真正禁用；internal Docker network 阻止外部连通。代理为空不等于禁网，不能只靠清空代理宣称隔离。不要导入真实 source、生产 DB 或默认启用 copy 后的订阅定时任务。

### 部署路径规范

#### 1. 普通用户路径（预构建镜像）

普通用户部署建议直接通过预构建公开镜像运行：

```bash
cp docker-compose.example.yml docker-compose.yml
docker compose pull app && docker compose up -d --no-build
```

- **失败立即终止**：必须使用 `&&` 连接 pull 与 up；若远程镜像拉取失败，流程立即终止，绝不允许分号继续而静默回退至旧版本或未知缓存。
- **防止现场编译**：带 `--no-build` 保证容器引擎不尝试在部署主机上执行编译构建。
- **渠道指针与不可变摘要**：默认使用 `:prelease` 滚动预发布通道。生产正式环境强烈建议通过 `.env` 中的 `CSP_IMAGE` 指定精确且不可变的 SHA 摘要（如 `ghcr.io/einck0/clash-sub-parser@sha256:<digest>`）。

#### 2. 受控运维确权部署路径（两阶段门禁）

在生产或受控自动化运维环境中，部署分为明确的两个独立阶段：

```bash
# 阶段一：前置拉取并严格进行身份与 OCI 审计（核对 RepoDigests 与 commit revision）
scripts/cloud-delivery/preflight-pull.sh --image "$APPROVED_IMAGE_DIGEST" \
  --expected-revision "$REVIEWED_SOURCE_SHA"

# 阶段二：使用已确权本地镜像以 --pull never 启动
CSP_IMAGE="$APPROVED_IMAGE_DIGEST" docker compose -f docker-compose.prod.yml up -d --no-build --pull never
```

- **`--pull never` 的真实含义**：此处的 `--pull never` 决不代表“从不远程拉取”，而是明确表示**已经在阶段一通过 `preflight-pull.sh` 完成了远程拉取并严格校验了 OCI revision 与 RepoDigests**。因此在阶段二启动时使用 `--pull never` 锁定使用该已确权的不可变本地缓存镜像，彻底杜绝在启动瞬间发生二次拉取网络漂移或意外覆写。

## 5. 隔离启动、交接与受控清理

### MUST — 验收边界与交接

验收使用可核验来源的同 SHA 预构建产物及本任务的合成数据库、端口和凭据；不得使用生产数据或在此服务器及其本地 Docker 编译项目。运行本机验收时必须经过仓库 `scripts/cloud-delivery/` 的受监督入口，由该入口完成资源准入、所有权登记、期限控制与回收。服务准备、API 检查和 UI 消费分阶段交接，不能在等待准备或云测时保留浏览器。完整 Chrome/Chromium 统一无头模式用于真实 UI；不得以默认 Headless Shell 或合成页面代替业务验收。资源不足应明确延后或转云，不重启或挤压生产。凭据、浏览器 profile 与原始私密证据不得进入提交或上传工件；清理结果须由资源、进程、端口与私密目录的实际状态证明。

### HEURISTICS — 选择最便宜的可信验收

业务逻辑和 API 优先使用无浏览器检查；常规 UI 回归使用现有 GitHub-hosted Actions 的同 SHA 预构建产物，仅把环境相关场景留在本机。UI 默认串行、复用短生命周期浏览器，并在结束后释放。按真实隔离 CSP 场景校准资源参数，结合运行时宿主余量判断是否准入，不把某次机器阈值或合成基准推广为通用预算。报告分别说明实际运行、未测/不适用和阻塞；流程文本落盘不代表运行中的会话已热加载。

仅在镜像门禁通过且获准运行容器时：

```bash
# 仅核对本地镜像身份，不启动任何工作负载。
scripts/cloud-delivery/run-isolated.sh --check-only \
  --image "$APPROVED_IMAGE_DIGEST" --expected-revision "$REVIEWED_SOURCE_SHA"

# 完整生命周期：准入 → 无浏览器准备 → 指定消费者 → 实际回收验证。
# RUN_DIR 必须是本工作树 tmp/ 下的新目录；预算按实际场景校准，不为通过而降低保护。
scripts/cloud-delivery/run-acceptance.sh \
  --task-id owned-ui --run-dir "$PWD/tmp/owned-ui-UNIQUE" \
  --image "$APPROVED_IMAGE_DIGEST" --expected-revision "$REVIEWED_SOURCE_SHA" \
  --phase ui --timeout 90 -- node scripts/cloud-delivery/calibrate-ui.mjs late
```

该入口只运行本地已就绪的 digest-pinned 镜像，不 pull/build；动态选择任务回环端口，使用全新合成卷和 internal 网络。API 消费者使用 `--phase api` 且不得启动浏览器。systemd owner 在调用端消失后仍承担期限和进程树回收，Docker daemon 创建的资源另有限额与精确身份账本。旧 `--project/--run-marker` detached 启动已拒绝；完整参数的旧脚本入口转交同一监督实现。

消费者通过 `CSP_ACCEPTANCE_INSTANCE` 读取私密 manifest：`schemaVersion/taskId/sourceSha/artifactKind/imageDigest/binaryChecksum/origin/allowedOrigins/authSecretFile/ownershipFile/deadlineUtc`，另保留 `instanceId/url/health`。凭据仅从私密文件取用，不进入命令参数或公开报告。云 UI 使用同形交接但产物类型是下载的二进制，不冒称已验证镜像；本机后续仍须核验该 SHA 的镜像 digest/OCI revision。

`summary.json` 分开记录测试 outcome 和 `cleanupComplete`，`resources.jsonl` 保存阶段 PSS、cgroup、Docker/OOM 与宿主观察。`deferred`、超时、OOM、断言失败、清理未证实均不是 PASS。只有原始记录足够时才描述容量；当前默认参数属于暂定保护，不是所有机器的预算。入口、选项、退出码、校准和严格白名单导出详见 [runtime 操作说明](../../scripts/cloud-delivery/README.md)。不要上传整个 run-dir、原始 trace、日志、截图或 profile；上传仅限显式导出的脱敏工件。

正常结束自动回收；异常后仅凭当前任务的账本恢复，不接受 project/marker 字符串作为删除授权：

```bash
scripts/cloud-delivery/cleanup-isolated.sh --run-dir "$PWD/tmp/OWNED_RUN" --dry-run
scripts/cloud-delivery/cleanup-isolated.sh --run-dir "$PWD/tmp/OWNED_RUN"
```

清理失败保留原失败状态与必要账本，修复具体阻塞后安全重试；禁止广域 `prune`、`pkill`、不明目标 `down -v`，不清理其他任务资源。工程/视觉验收需针对实际场景与证据判断，healthy、退出 0 或某份报告存在本身都不是通过证明。

## 6. 生产部署与回滚（另获授权才执行）

本轮不部署、不备份生产。后续操作参照 [现有运维入口](../operations.md) 与 [受控部署手册](../controlled_deployment_runbook.md)，冻结 reviewed source SHA、binary SHA256、image digest、旧 digest、owner Compose 路径和兼容 schema。

SQLite WAL 不能用裸文件 copy 当在线备份：另获授权后用容器内 sqlite3 `.backup` 生成一致性快照，在**相同容器路径命名空间**检查非空、`PRAGMA schema_version;`、`PRAGMA integrity_check;` 为 ok、`PRAGMA foreign_key_check;` 为空。不要用宿主 `test -s` 检查容器内路径，也不要自动写入不存在/未挂载的备份目录。

默认回滚是将 owner 配置恢复到前一已知良好 digest 并 `up -d --no-build`，仅当 schema 向后兼容时适用。确需数据库恢复时必须先停目标服务、保存故障 DB/WAL/SHM、验证备份、按已核实挂载点恢复与权限，再启动旧 digest；不要在在线服务上直接移除 WAL/SHM。恢复后核验 healthz、readyz 与关键数据行为。本轮没有生产写入、重启或部署授权；后续部署必须另外核对当轮授权与独立验收、云端制品、owner 配置和远端历史，不能由开发推送或本地预览推定。
