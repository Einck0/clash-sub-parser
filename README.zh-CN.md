# Clash Subscription Parser (CSP 1.0)

[English](README.md) | 简体中文

Clash Subscription Parser (CSP 1.0) 是基于 Go 1.27.1 与 Vue 3 单二进制打造的高性能代理订阅控制平面与配置编译器。支持托管多协议节点台账、运行探针健康观测证据链、可视化编排策略树，并向现代客户端（Mihomo / Clash Meta、Sing-box、Quantumult X 与 Surge）输出精准编译配置。

静态前端产物通过 Go 原生 `embed` 打包至单一可执行文件，开箱即用，零外部运行依赖，底座采用 SQLite WAL 模式。

---

## 架构与技术栈

| 层级 | 技术方案 |
| --- | --- |
| 控制平面与编译器 | Go 1.27.1 / Chi v5 / Sing-box Core |
| 前端界面 | Vue 3、TypeScript、Vue Router、原生 CSS；Vite 构建后由 Go `embed` 内置 |
| 数据持久化 | SQLite（WAL 模式 + 内置模式版本迁移） |
| 测试与质检体系 | Go Testing、Vitest 单元测试、Playwright 真实服务端到端测试 |
| 运维部署 | 单容器 Docker Compose 或单独立可执行二进制 |

---

## 快速启动

### Docker Compose 部署

推荐通过 GitHub Container Registry (GHCR) 托管的预构建云端镜像进行开箱即用部署：

```bash
cp docker-compose.example.yml docker-compose.yml
docker compose pull app && docker compose up -d --no-build
```

> **拉取与启动注意**：
> - 务必使用 `docker compose pull app && docker compose up -d --no-build`（通过 `&&` 串联），确保若远程镜像拉取失败时流程立即终止，绝不允许分号继续而静默回退至未知或陈旧的本地缓存镜像。
> - 显式携带 `--no-build` 标志，确保部署宿主机上绝不触发本地源码构建。
> - **镜像通道与版本固定**：`docker-compose.example.yml` 默认跟踪滚动预发布通道 `ghcr.io/einck0/clash-sub-parser:prelease`。由于预发布标签是可移动的渠道指针（每次通过完整云端检查并发布的 prelease 会更新该 tag），生产环境强烈建议通过环境变量固定精确的不可变摘要（如 `CSP_IMAGE=ghcr.io/einck0/clash-sub-parser@sha256:<64hex-digest>`）。
>
> **受控运维部署路径**：
> 针对生产高可靠场景，执行两阶段确权部署：
> 1. 先通过前置脚本拉取并核验镜像 OCI revision 与 RepoDigests：
>    ```bash
>    scripts/cloud-delivery/preflight-pull.sh --image <package@sha256:...> --expected-revision <git-sha>
>    ```
> 2. 验证通过后，以不可变摘要启动并指定 `--pull never`：
>    ```bash
>    CSP_IMAGE="ghcr.io/einck0/clash-sub-parser@sha256:<digest>" docker compose -f docker-compose.prod.yml up -d --no-build --pull never
>    ```
>    此处的 `--pull never` 明确建立在步骤 1 已显式完成远程拉取与 OCI 验签的基础之上，锁定使用已校验的不可变镜像，避免运行时重复拉取发生变动。
>
> **本地源码编译开发**：
> 如需在本地开发环境进行现场编译，请使用专门的开发模板 `docker-compose.dev.yml`（`docker compose -f docker-compose.dev.yml up -d --build`）。请注意：根据 CSP 云交付规范，生产服务器与 CI 宿主机严禁承担本地编译工作。

### 版本身份

云端版本采用 `vYYYYMMDD.HHMMSS-g<12位小写SHA>`，由 Git 提交者的 UTC 时间与完整 SHA 确定。例如 `v20261220.044038-ge7c8f5d8f06b` 对应一个源码提交。重跑以及同提交从 `dev` 推进到 `prelease` 都保留相同版本，无需人工维护版本文件。

GHCR 的可读版本标签与不可变 `sha-<完整SHA>` 标签指向同一已校验 digest。新构建另带 `run-<run-id>-<attempt>` 标签；复用旧镜像不会生成新的 run 标签。`latest` 仅跟随成功且已核验的 `dev` push，并在写别名前确认该 SHA 仍是远端 `dev` 最新提交；旧提交重跑不改动它。PR、手动运行和其他分支均不推进 `latest`。`prelease` 保持独立滚动预发布渠道，仅在该分支身份核验后移动；不发布 `dev` 渠道。部署仍建议固定 `@sha256:<digest>`；引用只显示 digest 并不表示镜像缺少版本身份。

`csp --version`、`csp -v`、`csp version` 均输出相同的版本、完整提交 SHA 与提交时间。现有 Compose 服务可用 `docker compose exec app /app/csp --version` 查询，启动日志也显示同一身份。OCI 标签 `org.opencontainers.image.version`、`.revision`、`.created` 保存相应值；`release-metadata.json` 在 SHA、镜像摘要、二进制校验和与运行身份之外新增 `version`。未注入元数据的开发构建显示 `dev / unknown / unknown`。

CI 并行执行主体检查与 DNS race 回归，再由 `Backend & Frontend Checks` 汇总两者结果。上游同一次上传的 artifact ID 与二进制 SHA256 同时传给运行时镜像和 prelease Release 消费者；下载按该 ID 进行并再次核对摘要，完整镜像身份核验只执行一次。

前置核验可增加 `--expected-version <版本>`，要求 OCI version 精确一致；CI 始终提供该参数，缺失或不匹配立即失败。发布镜像不代表已部署或重启生产。完整流程及冲突处理见[云交付手册](docs/operations/csp-cloud-delivery.md)。

默认访问端点：
- **控制台与管理 API**：`http://127.0.0.1:18080`（API 路由统一位于 `/api/v1/*`）
- **存活检测探针**：`http://127.0.0.1:18080/healthz`
- **就绪检测探针**：`http://127.0.0.1:18080/readyz`
- **遗留端点状态**：`GET /yaml` 与 `GET /script` 明确返回 `HTTP 410 Gone`（指引客户端切换至客户端订阅直链）。

运行态健康检查：
```bash
curl -f http://127.0.0.1:18080/healthz
curl -f http://127.0.0.1:18080/readyz
```

---

## 端口分配与生产隔离纪律

- **18080 端口**：标准默认业务与控制平面端口。
- **17000 端口**：**宿主机生产映射别名契约**。宿主机上的 17000 端口已映射绑定至线上生产实例。所有自动化测试、Playwright E2E 测试及本地预览严格使用系统动态临时端口（`0`）与独立临时数据库，**严禁向 17000 或 18080 发起网络请求或注入测试数据**。

---

## 安全鉴权与生产加固

CSP 支持两种运行鉴权模式：

1. **开放模式（Open Mode，未配置 `CSP_ADMIN_TOKEN`）**：
   - 零配置私有模式，适用于受信任的本机开发或隔离的内网环境。
   - 所有管理 API 与前端页面无需凭据即可访问。

2. **保护模式（Protected Mode，已配置 `CSP_ADMIN_TOKEN`）**：
   - 任何暴露于局域网或公网的环境必须开启。
   - 前端挂载 `AuthGate` 访问控制门禁，需要输入管理令牌。
   - 管理 API 需附带 `Authorization: Bearer <token>` 或 Cookie 会话（自动注入 `X-CSRF-Token` 头）。
   - 外部订阅链接需携带独立导出令牌 `?token=<export-token>`，不能使用 `CSP_ADMIN_TOKEN`。

### 配置环境变量

复制配置文件模版：
```bash
cp .env.example .env
```

生成强随机密钥：
```bash
openssl rand -hex 32
```
将生成的密钥填入 `.env` 中的 `CSP_ADMIN_TOKEN`。

生产环境下建议将服务绑定在 `127.0.0.1:18080`，并通过带有 TLS 加密的反向代理（如 Caddy 或 Nginx）对外提供服务。

---

## 环境变量速查表

在 `.env` 与 `docker-compose.yml` 中支持的环境变量：

| 变量名 | 默认值 | 作用说明 |
| --- | --- | --- |
| `CSP_CONTAINER_NAME` | `clash-sub-parser` | Docker 容器名称 |
| `CSP_PORT` | `127.0.0.1:18080` | 宿主机端口映射（默认绑定本地回环） |
| `CSP_ADDR` | `0.0.0.0:18080` | 控制面服务监听地址与端口 |
| `CSP_DB_PATH` | `/data/csp-v1.db` | SQLite 数据库文件挂载路径 |
| `CSP_ADMIN_TOKEN` | *(留空)* | 管理员令牌（非空时启用保护模式） |
| `CSP_FETCH_PROXY` | `http://host.docker.internal:7890` | 订阅拉取专属出站代理 |
| `CSP_VOLUME_NAME` | `csp-v1-data` | 专属持久化 Docker 数据卷名称 |
| `TZ` | `Asia/Shanghai` | 容器运行时区 |

---

## 手动 HTTP 订阅

订阅页的「手动 HTTP」入口一次创建来源并整批导入节点。管理接口 `POST /api/v1/subscriptions/manual` 接收 `name`、可选 `enabled`（默认开启）和非空 `nodes`；每行包含 `name/server/port`，可选 `username/password` 必须成对。端口为 1～65535 整数，不接受 URL、额外协议参数、控制字符或重复连接。必须提供 `Idempotency-Key`：同键同规范内容返回原 ID/数量，不重复写入；异内容返回冲突。成功 `data` 仅含 `id/source_kind/imported_count`。

手动来源参与正常成员、来源筛选、策略与导出；导入不抓取、不检测，周期探测默认关闭，可明确配置。远程来源设置、主订阅、刷新及原文下载不适用。界面凭据默认遮蔽，仅存内存；成功、确认放弃或退出时清除。迁移 47 显式区分 `remote/manual`，已有来源保持 remote，不按空地址推断。

## 订阅抓取设置

在「设置 → 订阅抓取」（`#/settings/subscription-fetch`）配置下次抓取使用的路由，无需重启。`environment`（迁移默认）继承 `--fetch-proxy` / `CSP_FETCH_PROXY`；`direct` 忽略环境代理；`proxy` 使用持久化的 HTTP/HTTPS 代理。

在每条远程订阅的「定时与抓取」中，`refresh_policy.fetch_route` 可选**跟随系统**（`inherit`，默认）、**直连**（`direct`）或**强制系统代理**（`proxy`）。每次抓取和重试都按当时的系统配置决定出口。直连不使用代理；强制代理沿用系统所选代理，若系统设为直连，则优先使用已保存代理，未保存时才使用启动代理。所需代理缺失或无效时抓取失败，不会降级直连。订阅只保存选择，不保存代理地址或凭据。

升级到数据库版本 44 前，先检查 `refresh_fetch_proxy_ref` 是否有非空值，不要输出其内容。空值自动迁移为跟随系统。非空值会阻止迁移并保留原值；请妥善备份数据库，逐条明确所需出口后再升级。

订阅目标和每次重定向仍须通过本地公共 IP 校验。直连固定已验证 IP；HTTP/HTTPS 代理保留目标域名（含 CONNECT authority），由受信任代理远端解析。本地校验无法保证远端解析器实际使用的 IP。

管理接口 `GET/PUT /api/v1/settings/subscription-fetch` 沿用现有鉴权和 Cookie CSRF 保护。PUT 示例：`{"mode":"proxy","proxy_url":"http://user:password@proxy.example:7890"}`（必须显式端口）。省略 `proxy_url` 会保留已保存 URL **及凭据**；`{"mode":"direct","clear_proxy_url":true}` 明确清除；`{"mode":"environment"}` 恢复继承但不清除代理。非法请求不改变旧配置或鉴权。GET 返回默认 `user_agent`、不含用户信息的配置/生效 endpoint、凭据存在标记与生效来源，不回传可用凭据。代理凭据保存在既有 SQLite settings 中，而非凭据保险库，须保护数据库及备份访问权限。

默认 User-Agent 为 Clash Verge（`clash-verge/v2.5.6`）。系统 PUT 可随 `mode` 一起提交 `user_agent`，省略保持原值，清空恢复 Clash Verge。单条订阅在「定时与抓取」中可用 `refresh_policy.user_agent_policy` 覆盖，清空恢复跟随，直连时也生效。仅填写客户端标识（最多 256 个 ASCII 字符），不要填写凭据或网址。数据库版本 45 将历史 `default` 占位值迁移为跟随系统。

改地址会使旧原文下载失效，但保留已采用节点。抓取失败、空响应或无可采用节点（包括全部过滤）时，保留已采用成员和数量。最近尝试和手动刷新错误详情展示安全的原因码及可用的上游 HTTP 状态。完整成功或部分成功时只替换当前订阅的成员，保留独立节点资产、历史及其他订阅的来源关系。代理设置不能修复不可达的上游。

**重读与刷新**：刷新列表只重读已保存数据，订阅源的刷新操作才会抓取外部内容。保存变更后请重读订阅，确认实际保存的设置。维护命令的批量刷新（含 dry-run 检查）遍历全部订阅分页，不局限于前 100 个来源。

订阅 `prefix` 是顶层字段，不属于高级 `config`。保存前缀与已有节点显示名更新在同一事务内完成。共享节点按来源 ID 顺序合并不同的非空前缀，采用第一来源最新原始名称；清空仅移除当前来源标签，手工显示名优先。前缀不改变原始条目、逻辑 ID、连接版本或已有发布。禁用订阅仅停止定时刷新，仍允许手动刷新。

无订阅来源的活跃节点需有 `manual_confirmed` 明确确认记录，才会纳入当前节点范围。刷新移除关系的订阅节点仍保留在台账，但不会因失去来源边而被误认为手工节点。

## URL-Test 策略组测速配置

在自动测速（`urltest`）策略组编辑器中设置测速间隔（秒）与容忍抖动（毫秒）。这些设置控制 Mihomo 客户端的 URL-Test，而非 CSP 探针超时；测速 URL 保持 `https://www.gstatic.com/generate_204`。

管理 API 的策略组新增、更新和草稿预览支持 `urltest_interval` 与 `urltest_tolerance` 整数字段，例如 `{"group_type":"urltest","urltest_interval":120,"urltest_tolerance":20}`。间隔范围为 `0..86400` 秒，`0` 按 Mihomo 语义停止定时测速；容忍抖动范围为 `0..60000` 毫秒，`0` 不容忍抖动。未设置或历史数据沿用 300 秒与 50 毫秒，编辑器留空恢复这两个默认值。更新时省略字段保留原值；切换为其他策略组类型时清除 URL-Test 专属配置，其他客户端仍按原有节点导出语义处理。

## 开发与验证

前端源码位于 `web/`。[云端工作流](.github/workflows/ci.yml) 在 Node 22 上按锁文件安装依赖，执行类型检查和 Vitest（含 `e2e/multidevice.test.ts`），由 Vite 构建后，用本次 `web/dist` 完整替换 `internal/webassets/dist`，再做 Go 验证和编译。源码仓库不附预构建控制台；部署主机请使用已核验的二进制或镜像，不在本机编译。

`web/e2e/auth-real-server.spec.ts` 是独立的 Playwright 真实服务测试，不属于 `npm test`。浏览器验收须在同一提交的隔离实例上使用合成数据，实际操作并核对下载内容，不能只看健康检查。

---

## 控制台使用指南

从概览 `#/dashboard` 开始。通过侧边导航（小屏使用菜单）进入资源、配置、交付和系统。顶栏切换明暗主题与中英文。从列表进入详情后可通过面包屑返回原列表。

- **节点（`#/nodes`）**：搜索台账、查看证据和连接参数、发起探测。选择本页和选择全部匹配是不同操作；后者遍历筛选结果，在提交前复核可探测节点的逻辑 ID。改变条件回到第一页并清除隐式全选。
- **探测（`#/probes`）**：查找任务，查看单项结果、取消与进度。进入 `#/probes/schedule` 设置周期和默认检测项目。
- **检测生命周期与同步**：手动运行在服务与 runner 间共享唯一执行者、取消信号及截止时间；迟到写入不能覆盖持久化终态，历史清理不会删除排队/运行中的任务或活动批次。节点页可见时，在上次读取结束后继续轮询：活动/恢复中间隔 2 秒，空闲时 10 秒以发现其他入口启动的工作；隐藏时暂停，重新可见立即读取。状态读取失败保留最近活动证据，不伪报完成。
- **检测结论的范围**：任务详情把整次任务的状态与单项观测分开，保留节点、检测类型和采样时间。某项可用不等于整次任务无异常，任务失败也不代表每个节点都失败。风险来源必须与本次观测对应；受限、格式错误或读取失败不能编造成得分。服务适配与限制见 [IP 风险模块](internal/probe/iprisk/README.md)。
- **全局探针配置（`#/probes/schedule`）**：设置自动探测开关、检测种类（基础、地理位置、流媒体、AI、测速、IP 风险）与对应周期。关闭自动探测不影响手动探测。
- **每订阅源独立探测周期（`#/subscriptions`）**：订阅源可单独配置探针策略（`inherit` 继承全局、`custom` 自定义周期、`disabled` 停用探测）。多源共享节点在统一调度器中按最短有效周期计算到期。自动巡检按当前连接修订的最新观测和周期执行项终态中较晚的时间计算下一次到期；前置条件不满足且未产生观测的终态项也等待有效周期，不在下一分钟重复派发。执行项不作为健康或风险证据，原有失败冷却、手动检测准入及来源筛选不变。
- **策略（`#/policy`）**：按类型和继承状态筛选策略组。「全局条件」（`#/policy/global`）维护共享条件；按顺序核对成员来源与排除条件，预览后再保存。
- **订阅与规则**：在 `#/subscriptions` 组合名称、启用状态、来源类型和最近抓取结果；打开详情对比最近尝试与已采用内容。在 `#/rules` 组合多个分类、匹配类型和目标，清空筛选再排序。单条规则仍只有一个目标。校验可提示 `MATCH`/`FINAL` 顺序风险，但不会重排已保存的规则。
- **发布（`#/publications`）**：实时链接可按目标和状态多选筛查。进入 `#/publications/new` 选一个客户端，预检、核对草稿及排除原因后激活这份快照。可按发布 ID 查看或撤销。后续变更影响实时链接，不改变冻结内容。

### 节点台账与策略候选筛选

在节点页打开「筛选 → 出口网络类别」。例如，要找出使用 SS 或 Trojan 协议、出口属于家宽或机房的节点：

```http
GET /api/v1/nodes?protocol=ss&protocol=trojan&network_class=residential&network_class=datacenter&include_summary=true
```

同一参数重复传值表示任选其一，不同条件必须同时满足。空选省略该参数。订阅、协议、健康、出口地区、出口网络类别和当前 IP 风险等级均可多选。选两条订阅时，命中任一来源即通过，共享节点只计一次。台账还支持风险策略决策、等级、状态和来源多选。范围、排序、策略版本、数值阈值各自单选。先过滤再计数和分页；匹配数看 `total`，`summary` 刻意不含健康和探测活动条件。默认范围为 `enabled_subscriptions`，`all_assets` 另含历史资产。

`network_class` 取当前连接版本的最新 IP 风险探测分类：住宅/家宽 `residential`、数据中心/机房 `datacenter`、移动 `mobile`、企业 `business`、未知 `unknown`。分类独立于风险分，不证明 IP 的实际归属。证据缺失、失败、明确失效、时间在未来或连接版本不符时均归未知，可查看 `network_class_reason`。筛选不会发起外查或回退到较早的成功结果。

策略条件 `{"field":"network_class","op":"not_in","values":["datacenter","unknown"]}` 同时排除机房和未知。最多 32 条条件取交集。集合运算使用 `values`，不能同时提交标量 `value`；来源包含表示有交集，排除表示无交集。清空时移除该条件。当前延迟与测速阈值不使用历史样本。

- **IP 探针风险筛选**：节点工作台与策略组支持按当前有效 IP 探针风险筛选：低 (0–24)、中 (25–64)、高 (65–100)、未知 (unknown) 及分数上限（`0` 有效）。未知风险不匹配分数上限；该筛选独立于既有 `risk_band` 与风险准入策略。

---

## 设置、DNS 与代理链

### 1. 服务端设置（`#/settings`）
- **公网访问基准地址 (Public Base URL)**：统一维护订阅直链生成的基准 URL，支持一键填入当前浏览器访问 Origin。
- **订阅抓取设置**：调整默认 User-Agent，在线切换订阅源抓取时的出站路径（`environment` 继承环境变量、`direct` 直连、`proxy` 持久化代理），无需重启服务。
- **探测超时**（`#/settings/probe-timeout`）：单节点超时 1–30 秒，对后续运行生效。自动探测开关和各项目周期（60–604800 秒）在「探测」中配置，全局节点筛选在「策略」中配置。
- **访问安全**（`#/settings/auth`）：配置管理与导出保护，明确保留、替换或清除系统令牌。替换或清除会结束管理会话。各服务端设置分区独立保存并读回。

### 2. DNS（`#/dns`）
- **一个草稿**：按「基础解析」「上游服务器」「域名策略与 hosts」「回退与 Fake-IP」「高级 YAML」编辑。只输入 DNS 映射，不粘贴整份客户端配置。启用状态以上方开关为准，覆盖 YAML 的 `enable`。表单编辑可能重新排版 YAML，但保留未知字段和停用配置。
- **解析器职责与分流映射**：普通解析、引导解析、代理节点域名解析、直连解析及 Fallback 并列展示，与客户端行为及高级映射分开。引导解析使用 IP 地址解析 DNS 上游域名，不等于代理节点解析；界面不会自动填入推荐服务器。
- **先校验**：在「作用范围与验证」核对差异、诊断、探针计划字段与仅导出字段。校验不会发起 DNS 查询或启动工作进程；文档有效不代表探针可用。
- **确认版本**：保存时附带基线版本，再读回核对。若待确认，重试读取。发生冲突时对比基线、本地草稿与远端版本，为重叠字段选定一侧，合并并重新校验后手动保存。要改变已冻结的 Mihomo 配置，需重新生成并发布。

### 3. 代理链（`#/chains`）
- **查找绑定**：目标类型、出口目标、跳板类型和效果均支持多选，可与启用状态组合。每条绑定仍只选择一个目标和一个跳板。
- **前置跳板绑定**：为出口目标（订阅 `subscription`、策略组 `node_group`、单节点 `node`）挂载前置跳板代理（策略组 `node_group` 或单节点 `node`）。
- **范围优先级与抢占规则**：
  1. **层级范围优先级**：**单节点 (`node`, P1)** > **策略组 (`node_group`, P2)** > **订阅 (`subscription`, P3)**。单节点绑定永远优先于策略组和订阅层级的同名节点规则。
  2. **同级排序规则**：相同层级范围下，`sort_order` 数值较小者优先胜出。
  3. **确定性打破平局**：层级与排序值均相同时，按 Binding ID 字典序较小者确定性生效。
- **预览与冲突**：保存前核对实际跳板和因重叠跳过的节点。遇 `HTTP 409` 应处理冲突，不覆盖较新的绑定。
- **生效节点跳板台账**：全量呈现当前策略快照中各出站节点的最终 `dialer-proxy` 跳板分配与绑定归属来源（单节点、策略组或订阅）。

### 客户端格式支持约束与设计不变量
- **仅 Mihomo 支持链式代理**：链式代理（编译为节点属性 `dialer-proxy`）为 **Mihomo (Clash Meta)** 专属输出能力。
- **输出能力**：Mihomo 输出完整配置。sing-box、Surge 与 Quantumult X 仅导出兼容节点，不含全局 DNS、策略组和分流规则。存在启用的链绑定时会阻止这些目标生成（`HTTP 422`、`unsupported_target_capability`），不静默丢链。无链时也请核对清单中的排除节点。
- **PROCESS-NAME 规则不变量**：链式代理仅作用于出站代理节点之间的网络拓扑转发，**绝对不改变、不改写客户端分流中的 `PROCESS-NAME` 进程规则**与策略分类树行为。

---

## 管理 API 与自动化运维

自动化应使用当前 `/api/v1/*` 管理 API，并保留认证、CSRF、行修订与配置版本冲突保护。接口语义见 [API semantic matrix](docs/api_semantic_matrix.md)，运行与交付入口见 [Operations](docs/operations.md) 和 [云端交付说明](docs/operations/csp-cloud-delivery.md)。旧开发现场中的 `csp_ctl.py` 技能副本不属于当前发行物，不再作为安装或运维前提。

### 工作流与数据反馈

- **草稿与保存**：订阅、节点连接、策略、规则、DNS、链和服务器设置区分未保存、保存中、已确认与读取失败；冲突不静默覆盖草稿。已确认写入但后续读取失败时，按提示重试读取，不重复创建。
- **检测证据**：普通检测、单节点手动带宽测速和历史记录分开。一次任务的执行状态不代表每个节点的结论；节点卡片与详情按本次节点 × 项目的执行项展示已保存观测、执行异常、未执行、取消与超时，并可直接打开该次记录。连接或响应异常可以是已成功保存的检测结论；保存失败、当前结果刷新失败与先前连接修订证据分别说明。平台聚合可用时仍保留各平台受限或异常及原因。
- **检测提交与重试**：新客户端明确提交 `selected` 或 `all`；空选择、无效目标与未知类型同步拒绝。同 key 的请求须语义一致，历史条数裁剪不能缩短 24 小时幂等窗口；旧空指纹记录明确拒绝不可比较的重放。重启或跨实例重放缺少原快照时，返回原任务身份及 `execution_owner_unconfirmed`，不会从现库存重建计划；原任务可查，并按截止时间收敛。证据仓储读取失败是可重试错误，不等于正常的 unknown；真正没有观测仍显示未知。
- **测速筛选**：最低 KiB/s 仅筛选当前连接已保存的有效测速。留空不限制，填 0 仍要求有效正吞吐；浏览、筛选不会启动测速。
- **客户端订阅**：实时直链消费当前保存的库存与配置；预览下载和冻结发布绑定同一快照。排除清单可按安全名称或原因查找；旧记录或不能安全命名的项目回退到经校验、限长的节点 ID；ID 也不适合显示时标注“名称不可用”。公开导出头不增加管理显示名。
- **设置与导航**：服务器配置与仅在浏览器保存的主题、语言偏好彼此独立。
