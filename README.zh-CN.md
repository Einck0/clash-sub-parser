# Clash Subscription Parser (CSP 1.0)

[English](README.md) | 简体中文

Clash Subscription Parser (CSP 1.0) 是基于 Go 1.27.1 与 Vue 3 单二进制打造的高性能代理订阅控制平面与配置编译器。支持托管多协议节点台账、运行探针健康观测证据链、可视化编排策略树，并向现代客户端（Mihomo / Clash Meta、Sing-box、Quantumult X 与 Surge）输出精准编译配置。

静态前端产物通过 Go 原生 `embed` 打包至单一可执行文件，开箱即用，零外部运行依赖，底座采用 SQLite WAL 模式。

---

## 架构与技术栈

| 层级 | 技术方案 |
| --- | --- |
| 控制平面与编译器 | Go 1.27.1 / Chi v5 / Sing-box Core |
| 前端界面 | Vue 3 + TypeScript + TailwindCSS + DaisyUI（Go 二进制内置） |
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

在“全局配置 → 订阅抓取设置”设置下次抓取使用的路由，无需重启。`environment`（迁移默认）继承 `--fetch-proxy` / `CSP_FETCH_PROXY`；`direct` 忽略环境代理；`proxy` 使用持久化的 HTTP/HTTPS 代理。

在每条订阅的高级设置中，`refresh_policy.fetch_route` 可选**跟随系统**（`inherit`，默认）、**直连**（`direct`）或**使用系统代理**（`proxy`）。每次抓取和重试都按当时的系统配置决定出口。直连不使用代理；强制代理沿用系统所选代理，若系统设为直连，则优先使用已保存代理，未保存时才使用启动代理。所需代理缺失或无效时抓取失败，不会降级直连。订阅只保存选择，不保存代理地址或凭据。

升级到数据库版本 44 前，先检查 `refresh_fetch_proxy_ref` 是否有非空值，不要输出其内容。空值自动迁移为跟随系统。非空值会阻止迁移并保留原值；请妥善备份数据库，逐条明确所需出口后再升级。

订阅目标和每次重定向仍须通过本地公共 IP 校验。直连固定已验证 IP；HTTP/HTTPS 代理保留目标域名（含 CONNECT authority），由受信任代理远端解析。本地校验无法保证远端解析器实际使用的 IP。

管理接口 `GET/PUT /api/v1/settings/subscription-fetch` 沿用现有鉴权和 Cookie CSRF 保护。PUT 示例：`{"mode":"proxy","proxy_url":"http://user:password@proxy.example:7890"}`（必须显式端口）。省略 `proxy_url` 会保留已保存 URL **及凭据**；`{"mode":"direct","clear_proxy_url":true}` 明确清除；`{"mode":"environment"}` 恢复继承但不清除代理。非法请求不改变旧配置或鉴权。GET 返回默认 `user_agent`、不含用户信息的配置/生效 endpoint、凭据存在标记与生效来源，不回传可用凭据。代理凭据保存在既有 SQLite settings 中，而非凭据保险库，须保护数据库及备份访问权限。

默认 User-Agent 为 Clash Verge（`clash-verge/v2.5.6`）。系统 PUT 可随 `mode` 一起提交 `user_agent`，省略保持原值，清空恢复 Clash Verge。单条订阅高级设置 `refresh_policy.user_agent_policy` 可以覆盖，清空恢复跟随，直连时也生效。仅填写客户端标识（最多 256 个 ASCII 字符），不要填写凭据或网址。数据库版本 45 将历史 `default` 占位值迁移为跟随系统。

改地址会使旧原文下载失效，但保留已采用节点。抓取失败、空响应或无可采用节点（包括全部过滤）时，保留已采用成员和数量。最近尝试和手动刷新错误详情展示安全的原因码及可用的上游 HTTP 状态。完整成功或部分成功时只替换当前订阅的成员，保留独立节点资产、历史及其他订阅的来源关系。代理设置不能修复不可达的上游。

**重读与刷新**：刷新列表只重读已保存数据，订阅源的刷新操作才会抓取外部内容。相同的在途订阅/节点列表请求会合并，订阅写入确认后则强制重新读取。维护命令的批量刷新（含 dry-run 检查）遍历全部订阅分页，不局限于前 100 个来源。

订阅 `prefix` 是顶层字段，不属于高级 `config`。保存前缀与已有节点显示名更新在同一事务内完成。共享节点按来源 ID 顺序合并不同的非空前缀，采用第一来源最新原始名称；清空仅移除当前来源标签，手工显示名优先。前缀不改变原始条目、逻辑 ID、连接版本或已有发布。禁用订阅仅停止定时刷新，仍允许手动刷新。

无订阅来源的活跃节点需有 `manual_confirmed` 明确确认记录，才会纳入当前节点范围。刷新移除关系的订阅节点仍保留在台账，但不会因失去来源边而被误认为手工节点。

## URL-Test 策略组测速配置

在自动测速（`urltest`）策略组编辑器中设置测速间隔（秒）与容忍抖动（毫秒）。这些设置控制 Mihomo 客户端的 URL-Test，而非 CSP 探针超时；测速 URL 保持 `https://www.gstatic.com/generate_204`。

管理 API 的策略组新增、更新和草稿预览支持 `urltest_interval` 与 `urltest_tolerance` 整数字段，例如 `{"group_type":"urltest","urltest_interval":120,"urltest_tolerance":20}`。间隔范围为 `0..86400` 秒，`0` 按 Mihomo 语义停止定时测速；容忍抖动范围为 `0..60000` 毫秒，`0` 不容忍抖动。未设置或历史数据沿用 300 秒与 50 毫秒，编辑器留空恢复这两个默认值。更新时省略字段保留原值；切换为其他策略组类型时清除 URL-Test 专属配置，其他客户端仍按原有节点导出语义处理。

## 本地开发与测试

### 单二进制运行
```bash
go build -o csp ./cmd/csp
./csp serve -addr 127.0.0.1:18080 -db ./data/csp-v1.db
```

### 前端开发
```bash
cd web
npm install
npm run dev
```

### 执行自动化测试套件

- **Go 单元测试与集成测试**：
  ```bash
  go test ./...
  ```

- **前端单元测试与组件测试**：
  ```bash
  cd web && npm test
  ```

- **前端 TypeScript 类型检查**：
  ```bash
  cd web && npm run type-check
  ```

- **Playwright 真实服务端到端集成测试**：
  ```bash
  cd web && npx playwright test -c e2e/playwright.config.ts
  ```

- **全流程运维与冒烟测试**：
  ```bash
  bash scripts/smoke_test.sh
  ```

---

## 核心工作台与功能特性

- **统一节点工作台 (`/nodes`)**：单一节点账本与检测操作入口，取代独立「探针引擎」导航（历史 `/probes` 永久重定向至 `/nodes`）。支持桌面紧凑表格与移动端精简卡片自适应、跨页明确 ID 选择、按需手动探测、全库检测防误触二次确认，以及后台运行状态轮询与明细抽屉。
- **检测生命周期与同步**：手动运行在服务与 runner 间共享唯一执行者、取消信号及截止时间；迟到写入不能覆盖持久化终态，历史清理不会删除排队/运行中的任务或活动批次。节点页可见时，在上次读取结束后继续轮询：活动/恢复中间隔 2 秒，空闲时 10 秒以发现其他入口启动的工作；隐藏时暂停，重新可见立即读取。状态读取失败保留最近活动证据，不伪报完成。
- **检测结论的范围**：证据抽屉将整次任务的状态与执行原因和单项观测分开，保留每项的节点、检测类型和采样时间；某项可用不等于整次任务没有异常，任务失败也不等于每个节点失败。IP 风险服务未配置、禁用、配置无效或未就绪时，该项明确显示未执行、风险未知，不发起风险查询或伪造风险汇总。目前启动未接入官方 API 适配器、凭据解析及服务配额执行器，因此即使存在 enabled 配置行，也会显示查询适配器未就绪；实时打分需待这条执行链实现并验证后才可用，不回退到网页抓取。读取配置或保存结果的真实失败仍会报告。
- **全局探针配置 (`/settings`)**：在全局配置统一管理自动探测主开关、默认周期（60..604800 秒）、检测种类（baseline、AI、流媒体）及单节点探测超时（1..30 秒）。每个运行开始时读取一次超时设置，修改对后续运行生效。自动探测关闭不影响原位手动排队。
- **每订阅源独立探测周期 (`/subscriptions`)**：订阅源可单独配置探针策略（`inherit` 继承全局、`custom` 自定义周期、`disabled` 停用探测）。多源共享节点在统一调度器中按最短有效周期计算到期。自动巡检按当前连接修订的最新观测和周期执行项终态中较晚的时间计算下一次到期；前置条件不满足且未产生观测的终态项也等待有效周期，不在下一分钟重复派发。执行项不作为健康或风险证据，原有失败冷却、手动检测准入及来源筛选不变。
- **策略树结构化筛选管线 (`/policy`)**：按「候选范围 → 顺序添加源 → 顺序排除源 → 实时预览」管线编排，消除复杂嵌套。实时预览精准呈现候选数、保留节点数与排除原因结构化摘要（如 `regex removed`、`filter removed`），支持全局筛选继承与终端兜底 MATCH 规则。
- **IP 探针风险筛选**：节点工作台与策略组支持按当前有效 IP 探针风险筛选：低 (0–24)、中 (25–64)、高 (65–100)、未知 (unknown) 及分数上限（`0` 有效）。未知风险不匹配分数上限；该筛选独立于既有 `risk_band` 与风险准入策略。

---

## 全局设置工作台：CSP 设置、DNS 设置与链式代理 (`/settings`, `/dns`, `/chains`)

全局设置工作台划分为三个紧密协同的子模块，可通过顶部导航栏一键切换：

### 1. CSP 基础设置 (`/settings`)
- **公网访问基准地址 (Public Base URL)**：统一维护订阅直链生成的基准 URL，支持一键填入当前浏览器访问 Origin。
- **订阅抓取设置**：调整默认 User-Agent，在线切换订阅源抓取时的出站路径（`environment` 继承环境变量、`direct` 直连、`proxy` 持久化代理），无需重启服务。
- **全局探针巡检与超时**：集中调度自动探测主开关、执行周期（60..604800 秒）、检测维度（基础、地理位置、流媒体、AI、测速、IP 风险）及单节点探测握手超时（1..30 秒）。
- **全局节点筛选**：在策略组编排前置执行的全局过滤条件管线（支持协议、时延阈值、探针判定等多维度组合）。
- **访问安全与认证**：支持开放模式与保护模式无缝切换、管理员令牌轮换与脱敏显示，以及连接状态即时探测。
- **外观与本地偏好**：内置 7 种配色主题、中英双语即时切换，以及运行底座架构与打包信息展示。

### 2. DNS 设置 (`/dns`)
- **全局 DNS 解析配置**：提供可视化表单与原始 YAML 双模编辑，支持双向无缝转换、语法格式静态校验与实时解析结果预览。
- **解析器职责与分流映射**：普通解析、引导解析、代理节点域名解析、直连解析及 Fallback 并列展示，与客户端行为及高级映射分开。引导解析使用 IP 地址解析 DNS 上游域名，不等于代理节点解析；界面不会自动填入推荐服务器。
- **无损草稿操作**：尚未点击添加的快速输入也属于未保存草稿，预览/保存前需添加或清空。Visual/YAML 切换保留未知键及停用配置；关闭预览后忽略迟到响应，校验期间离开页面不会继续发起 PUT（已经发出的 PUT 不会回滚）。

### 3. 链式代理 (`/chains`)
- **前置跳板绑定**：为出口目标（订阅 `subscription`、策略组 `node_group`、单节点 `node`）挂载前置跳板代理（策略组 `node_group` 或单节点 `node`）。
- **范围优先级与抢占规则**：
  1. **层级范围优先级**：**单节点 (`node`, P1)** > **策略组 (`node_group`, P2)** > **订阅 (`subscription`, P3)**。单节点绑定永远优先于策略组和订阅层级的同名节点规则。
  2. **同级排序规则**：相同层级范围下，`sort_order` 数值较小者优先胜出。
  3. **确定性打破平局**：层级与排序值均相同时，按 Binding ID 字典序较小者确定性生效。
- **实时效果预览与冲突保护**：250ms 防抖实时预览呈现目标覆盖数、胜出生效数、自指/环路跳过数及高优覆盖数。遭遇并发保存冲突（`HTTP 409 Conflict`）时严格保留编辑草稿，提供重新加载或基于新版本 Rebase，避免静默覆盖。
- **生效节点跳板台账**：全量呈现当前策略快照中各出站节点的最终 `dialer-proxy` 跳板分配与绑定归属来源（单节点、策略组或订阅）。

### 客户端格式支持约束与设计不变量
- **仅 Mihomo 支持链式代理**：链式代理（编译为节点属性 `dialer-proxy`）为 **Mihomo (Clash Meta)** 专属输出能力。
- **格式能力校验拦截 (`HTTP 422`)**：若当前生效配置中包含非空跳板，而导出发布目标为 Sing-box、Quantumult X 或 Surge 时，编译器将严格拦截并返回 **`HTTP 422 (unsupported_target_capability)`**，绝不进行隐式静默丢弃或生成残缺配置。无链式代理的普通发布在四种格式下均可正常编译导出。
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
- **设置与导航**：五类设置可直接定位，服务器配置与仅在浏览器保存的主题/语言保持分离。DNS 的 Raw/Visual 编辑保留未识别键；链式代理区分候选未确认、缓存和确实失效的引用。
