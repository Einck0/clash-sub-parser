# CSP 011 完整前端重写 — 可执行实施 brief

日期：2026-12-06  
当前运行：`pi_run_20261206_211546_1939438`（从checkpoint承接框架后完整业务及provider中断成果；保留已完成工作，不重复成功外部操作）
change：`011-frontend-rewrite`  
状态：框架F01–F07已验收，通过版本580e4a4；当前实施完整业务与页面/交互。本文保留既有选型与阶段演进依据，不将历史“仅框架”限制继承为本轮停点。

## 当前续办更正（优先于旧阶段描述）

最新用户原话：“现在继续任务”；checkpoint后进一步要求继续原任务、保留完成成果且不重复成功外部操作。此前“CSP 任务暂停了，是因为阶段性完成了，你看看需要补充什么信息，如果没有补充就直接开始”已授权完整业务细化，前轮provider中断不是阶段完成。现有资料足够，继续47能力/A01–A13，不重新选型或源码恢复。沿用本文状态/接口和DESIGN。四个分区由integration唯一拥有app/shared/auth/overview/exports/依赖，inventory拥有sources/nodes/probes，routing拥有groups/rules，configuration拥有dns/chains/settings；主脑独占规格/台账/Git与推送协调。具体目录、域消息注册与实际消费者约定见`../../tmp/rewrite-011/full/ownership.md`与`../../web/src/shared/README.md`。旧第5/6节的单owner骨架顺序已完成，现在按其后续细化边界推进，非重新做计划。各owner当前完成/停止/审查状态以`.agent/todo.md`和实际交接为准，不以历史active记录推断。

原始源码恢复、框架审查与失败日志均保留；上一SHA验收不替代本次业务版本的云测/同SHA镜像/独审。当前没有生产部署授权，不备份，项目云测和Git边界不变。


## 0. 委托、边界与事实

用户要求完整重写前端、重新选择适合实际业务的框架与架构，保留业务逻辑，必要时可改后端；现代、美观、高性能、稳定不抖动，适配笔记本/平板/手机。最新阶段原话：“先进行技术选型以及框架搭建，就不先完善细节，而是先建立起一个整体的一个框架”。完整重写目标不变，本阶段先实际搭建全站骨架，页面/功能/交互细节后置；不只交设计文档，不再以局部纵切精修作为开工或验收前置。已定选型作为本轮调查成果采用，不是用户预选，不重新调查或论证。此前“不用核对保存记录，直接简单恢复就可以了”仍适用；不重复恢复、不查保存记录、不调查模型 422。

本次文档 owner 仅调整 `specs/011-frontend-rewrite/`，不与源码 owner 并行改代码、不编辑根 `.agent`、不提交/push。主脑已安排原 integration owner 实作全站骨架，当前分工见第 6 节。根 `AGENTS.md` 流程不变：实现经审查，由主脑协调 `dev` 提交推送，Actions 测试构建，同 SHA 预构建镜像隔离验收及独立审查；禁止本地测试编译，不备份、不部署生产。本角色无 Git 写权不等于主脑无既有开发推送授权。

源码事实锚点为恢复提交 `0cb2f62c4580bb536ad110e1044f2c6693604168`，生产 `01e7efd503679a077dac0de3e0c72233ec4d3a5a`；tree 相同是已提供并核实的起点，不是待执行步骤。调查时根图谱文件/命令均未发现，故未做 graphify 查询。旧设计、旧模型失败、旧 SHA 的测试/截图均不是新架构完成证明。

交付文件职责：

- `PRODUCT.md`：已证实的产品定位、业务语境和非目标，未做用户访谈。
- `spec.md`：源意图、47 项生产能力保留合同、当前框架验收 F01–F07，以及后续完整业务验收 A01–A13。
- `DESIGN.md`：本轮视觉语言、信息架构、令牌、断点、页面结构与交互规则；当前先实现共享框架部分，具体页面细节后置。
- 本文件：已定选型依据、运行/状态结构、共享接口、写权分区、先框架后细化的顺序与验证方法。它本身就是 brief，不再为形式另造 plan/tasks/门禁套件。

## 1. 已采用决定：Vue 3 类型化 SPA，单一 Go 交付物

本节保留既有选型依据，不重启比较；Vue 3/TS/Router/Query 5/Reka/语义 CSS/I18n/Go 静态部署已采用。具体依赖锁定仍由源码 owner 在现有云测链验证，不因版本集成工作重新选择框架。

### 选定技术结构

| 层 | 选择 | 理由与边界 |
|---|---|---|
| 渲染 | Vue 3 + Composition API + TypeScript 严格类型 | 列表/表单/渐进预览适配良好；以明确 props/composable 组织单向数据，不复用旧巨型页面状态机 |
| 构建 | Vite；保留当前 Go embed/同源静态制品模式 | 路由懒加载，YAML/大预览非首屏代码；不增 Node 常驻服务、BFF、SSR 或 Nuxt |
| 路由 | Vue Router 4，`createWebHistory` | 一个路由元数据表；路径见 DESIGN；Go 已有 index fallback，真实代理深链必须最早验证。无需旧 hash/路由别名兼容 |
| 服务端状态 | `@tanstack/vue-query` v5 | 管理 query key、并发读取、取消、缓存/失效；显式配置默认行为。不是替代服务端健康/资格/修订逻辑 |
| 编辑状态 | 每领域独立 draft composable + 明确 session/基线 | 不把 query data 直接 v-model，不给所有表单强造通用 CAS/自动保存框架；避免另一份全局业务镜像 |
| UI 行为 | Reka UI primitives，普通表单优先原生 HTML | Dialog/AlertDialog/Popover/Tabs/Select 等复杂焦点与键盘模式复用成熟原语；label/对比/组合行为仍自行验证 |
| 样式 | 语义 CSS custom properties + scoped/component CSS | 新 tokens/层级/布局，移除对 DaisyUI 的依赖，最终移除旧 Tailwind/DaisyUI 类；不用组件库整套主题换皮 |
| 图标 | 保留 Heroicons Vue 按需导入 | 没有必要重写图标；图标只辅助语义，不代替文字/无障碍 label |
| 国际化 | Vue I18n，zh-CN/en-US 单一 key 系统 | 去除旧双套 t/uiText 文案机制；两个 locale 内容完整，切语言不重建组件 |
| 大列表 | 服务器分页优先；必要时局部 TanStack Vue Virtual | 常规节点页以 50/100 条有限表格渲染，不默认虚拟整个页面；候选列表/超长规则确有成本时局部虚拟化并做真实可见性验证 |
| 验证 | 复用 Vitest + Playwright + 现有 Actions/隔离入口 | 改写旧 UI 结构断言，保留真实业务回归，不为了旧选择器/皮肤兼容回退新设计 |

选择版本族而非在文档里虚构“最新版本”：Vue Router 4、Query 5 等在实施时锁定与 Vue/Node 22/现有工具链相容的具体版本及 lockfile，走现有云端检查。原选型调查时未安装依赖，当前是否通过以源码 owner 的同 SHA 云测证据为准，不能从选型文档声称组合已编译或零漏洞。Vite/Vitest 的升级只由实际兼容需要驱动，不顺手升级全部工具。

### 既有选型依据（保留，不重启比较）

| 候选 | 业务适配与代价 | 决定 |
|---|---|---|
| React + Vite + Query | 组件、受控状态和服务端 query 均能完成；仍必须重建草稿/事实/任务边界，换渲染器本身不解决业务竞态。无已证实的 React 独占能力需求 | 可行但不选；不是因兼容旧 Vue 而拒绝，也不声称 React 性能差 |
| Svelte + Vite/SvelteKit | 编译组件方案可行；官方的编译机制不是本项目长列表/复杂轮询已更快的实测。仍需同样的私有状态、认证和草稿合同；SvelteKit 的服务端层不是已知需求 | 可行但没有足以抵消新接入验证成本的业务收益，本轮不选 |
| Vue 3 + 明确分层 + Query + 无样式原语 | 保持单静态制品、直接表达密集表单与细粒度 props；Query 与 Reka 提供明确的 Vue 原生接入。能够重用经过核实的纯业务测试/类型知识，而不复用旧页面结构 | 选；收益来自可解释状态和渲染边界，不来自框架名称 |
| Vue 旧页换主题 / Zashboard 套壳 | 不能解决巨型 composable 的事实/活动/读取状态混用，也不能表达完整来源、规则、DNS 与链领域 | 不满足完整重写，不选 |
| SSR/全栈前端服务 | 可用于首屏 HTML 敏感的公开内容，但 CSP 是同源私有操作台，内容需认证/API；未发现 SEO/公开内容需求 | 不增运行服务；真实性能不足先测首包、请求和渲染，不预设 SSR |

决定依据是业务与交付模型，不是语言流行度。官方资料只支持机制事实，不能作为性能 benchmark：Vue 文档推荐稳定 props、路由拆包与针对大列表减少 DOM（O1）；Query 文档说明 cached stale、焦点/重连回读、重试、结构共享等默认值（O2）；Reka 提供焦点与键盘原语但仍要求正确 label（O3）。React/Svelte 的机制对照分别见 O4/O5。资料索引见第 9 节。

## 2. 新应用结构与依赖方向

建议布局（实施 owner 可在不改变边界下微调命名，开工前冻结共享路径）：

```text
web/src/
  app/                 # bootstrap、router、providers、AppShell、session 协调
  shared/
    api/               # 同源 transport、ApiError、请求 ID、安全 storage；无领域 fetch
    ui/                # tokens、基础控件、覆盖层、状态反馈、布局原语
    i18n/              # locale/provider；领域消息按 namespace 注册
  features/
    auth/              # 管理认证/安全会话，不依赖 exports 组件
    overview/
    sources/           # 上游订阅与条目，不与客户端 exports 混名
    nodes/             # 台账/详情/连接/来源历史
    probes/            # 检测命令、pool/run 活动；不持有另一份节点事实
    groups/            # 动态成员管线、筛选、预览
    rules/
    dns/
    chains/
    exports/           # 实时链接、预览/冻结发布
    settings/
```

每个领域内按需要设置 `api.ts`/`types.ts`、query/mutation composable、draft/model 和 view/components；小领域不强制空壳目录。依赖方向：app → features → shared。跨域只通过窄的公开类型/query-key/命令入口，不从节点 UI 导入策略组件，不让 auth import exports 的 UI/composable 以便清缓存。

- app 负责统一 `sessionEpoch` 与 QueryClient 生命周期。auth 发出明确的会话切换事件/返回结果，app 清 query/private capabilities/drafts；不重建全页来刷新一条业务数据。
- 服务端 query cache 是唯一读取快照层；不要再加 Pinia/全局 ref 镜像整份订阅、节点、规则。跨组件 UI 状态使用路由和局部 provide/inject/composable；只有确有多个消费者才提升。
- DTO 与 ViewModel 分离：DTO 保留稳定 ID、revision、时间、资格和证据；纯 projection 负责显示名/数值/状态文字。不要将 normalize 的便利默认值变成已证实事实，如 missing total→0、missing eligibility→true。
- 旧 `App.vue`、旧 composables/UI/theme/router 和各页面最终被替换/删除；无长期 `v1/v2` 双轨。本阶段由集成 owner 将全新骨架实际接入 main entry，九域以独立模块/路由可达并明确细化状态；这是可验收的框架阶段成果，不是完整业务交付，也不能仅做未接线目录或一个新首页。
- 可保留审查后的纯函数与有效业务测试思想，如 URL 命名、source history 语义、速度格式、协议字段校验；不复制历史兼容分支、空 stub 或过时 fixed-version 映射。

## 3. 四种状态必须分开

当前框架须建立这些共享边界并在已接入消费者/框架契约测试中验证；下述节点轮询、领域草稿预览和写入闭环随业务细化接入，不要求本阶段把每个端点或表单做完。已实现的行为仍须遵守真实安全与确认语义。

| 状态 | 所有者 | 包含 | 绝对不能做 |
|---|---|---|---|
| 已保存事实 | 领域 query DTO | 当前节点/健康、订阅已应用快照、保存配置、真实错误证据 | 用 `isFetching` 清零/清空、用 run ledger 覆盖当前节点结果 |
| 后台活动 | probes/refresh query + 提交命令 | 请求受理、队列、实际 worker、run terminal、结果同步中 | 把 pending 当 probe 正在运行，把 queued 当健康失败 |
| 网络确认状态 | query/mutation 元数据 | 初读、后台同步、最后成功同步、失败/未确认、写已受理待核实 | 把旧数据标成刚刷新成功，或用旧可见值授权危险操作 |
| 用户草稿 | 每领域 draft session | 精确输入/基线/子编辑/原始 YAML/冲突选择 | 后台 GET 覆盖、切语言/宽度重置、把原始秘密写入 URL/query key |

列表和详情投影必须按数据族处理：连接事实可以依据连接修订变化判新；probe 证据看实际返回的适用性/最新尝试；不能把一个泛化最大 revision 或浏览器时钟 TTL 套到所有数据。

### Query 合同

1. query key 工厂集中在各领域公开入口，均带非秘密 session epoch。示例语义：`['nodes', epoch, 'list', canonicalFilters, page, pageSize]`、`['nodes', epoch, id, 'detail']`、`['probePool', epoch]`。filters 经类型解析并序列化稳定；token/URL secret/YAML/原始凭据不得出现在 key、日志或路由。
2. 同 key 请求由 Query 管理；transport 透传 AbortSignal。字段/对象切换改变 key 或取消；保存前取消受影响旧读，HTTP 确认后采纳 canonical response，再失效化受影响 query。不同 key 的列表/详情不能靠“同库自动去重”假设一致；对活动详情以独立 detail snapshot 为准，连接写入的 canonical 数据同步到已加载的对应 ID 行，不能混写其他数据族。
3. Query stale 只是缓存调度概念，不是业务探针过期。显式配置全局 `refetchOnWindowFocus=false`、`refetchOnReconnect=false`，恢复事件由 app 合并一次可见域重验证；后台隐藏停止轮询，不保持不可见页的 interval。
4. 建议起始调度：可见节点页 pool 空闲 15s/有活动 3s；当前页事实空闲 15s/活动 3s；稳定配置无周期重读，保存后/显式刷新/重连失效化。只为观察中的 run 请求状态，终态后回读一次当前节点。具体周期按隔离负载证据调整，不作为额外后端调度器。
5. 已有数据后台更新绝不回到首载 pending 页面。保留同 key 旧结果与结构共享；切分页/筛选若暂借旧值，必须标“正在载入第 N 页”，不可选/提交占位页对象。更简单的首版可保留容器高度但不给跨 key 旧页交互。
6. GET 网络/5xx 可最多一次有界重试；401/403/409/422 不自动重试。mutation 默认零自动重试；不要让 Query 默认多次静默重试隐藏真实失败。手动重试受理未知的幂等命令时复用原 idempotency key/payload，不重新生一条可能重复的命令。
7. 身份变化先增加 epoch、取消请求、清内存 query/capabilities、关闭或清除秘密草稿，再应用新会话。取消不是唯一保险：迟到 response/旧 401 还需校验发起 epoch，不可撤销新登录。生产不持久化 Query cache、不启用展示秘密的 devtools。
8. 目录列表可缓存 5 分钟无观察即回收；敏感连接详情/配置内容/冻结 token 只在确需任务会话内持有，关闭/退出清理。不要以通用 localStorage 插件持久化整份服务端数据。

### 草稿/写入合同

- 进入编辑时抓取基线并创建 `{entityId, draftSessionId, baselineRevision?, dirty}`；原始输入也属于 dirty，包括尚未加入管线的正则、列表待提交文本与非法 YAML。
- 草稿预览是专属命令：捕获 draft session + local sequence，取消前一请求，返回前确认同对象/同草稿；不把完整含敏感内容 payload 作为 query key。管线预览可 debounce 400ms，DNS 显式校验/预览；预览错误不能留旧结果冒充当前草稿。
- 保存捕获确切提交版本，只在服务端接受且任务身份仍匹配时采纳。写已确认而后续 GET 失败显示“已提交，待核实”，允许重读而非再次创建；传输结果未知则保留输入并提供核实/同键重试，不能宣称未写入。
- 不统一发明 version：订阅用现有 `If-Match`；策略组用当前 expected revision；DNS 用 `expected_revision` 并验证保存回读；链用 `config_version` + binding `expected_revision`。节点连接 API 当前没有相同的 CAS 参数，不伪造字段；保留连接代际消费和旧读取消即可。全局其他设置按实际端点确认，不自动升级为“全库修订”。
- 真实 409 进入领域冲突视图并保留准确输入；禁止静默强制覆盖/自动再保存。DNS 已有比较/选择/重基语义保留，不重造全应用合并框架。取消离开/重载必须继续原草稿。
- 不做危险配置的乐观成功。UI 开关只在真实成功后采纳；仅允许非持久本机偏好即时生效。

## 4. 共享 API/安全/失效契约

本阶段实际接通 transport/auth/query 生命周期，建立后续领域消费边界；下表继续保留全量合同，不等于本阶段要求所有 CRUD、预览和交付功能接通。未实现入口必须如实标注，不能以假成功替代；鉴权、CSRF、秘密与已有数据保护不延期。

`shared/api` 只接受相对同源管理路径，统一 response envelope/204/文本、ApiError `{status,code,message,requestId,details}`、请求 ID、CSRF 和 AbortSignal；不把管理员 Bearer 附到任意绝对 URL。脱敏不仅覆盖 Error.message，也覆盖 details/调试输出。

| 领域 | 既有 API 与关键合同 | 成功后失效/消费 |
|---|---|---|
| auth | `/api/v1/auth/status|login|logout`；open/protected；Cookie 与 Bearer；Cookie unsafe 方法 CSRF；导出凭据不进管理 | auth epoch；私有 query/capabilities/drafts；export protection |
| sources | `/api/v1/subscriptions` CRUD、`/{id}/refresh`（Idempotency-Key）、`/{id}/entries`、entry override；更新 If-Match | 源列表/详情/条目、节点范围/摘要、overview、组/链预览、export preview |
| nodes/probes | nodes list/detail/connection/source-history；`/probes/runs` selected/all/kinds/幂等键；pool、schedule、run | 当前节点/可见页及真实摘要、probe 活动；影响组/全局筛选的证据变化使预览失效，不自动触发所有预览请求 |
| groups/filter | `/policies/groups` CRUD/preview；`/policies/global-node-filter` | groups、规则引用候选、链候选/效果、export preview；不改用户保存的规则顺序 |
| rules | `/policies/categories`、`/policies/rules` CRUD/reorder/backfill、显式 validate | 规则/分类及目标候选、export preview；MATCH 只显式校验警告 |
| DNS | `/settings/dns` GET/PUT、`/settings/dns/validate` | 已保存 DNS/探针采用状态、export preview；保留未知嵌套字段 |
| chains | `/proxy-chains` CRUD、`GET /options`、`POST /preview`、`GET /effects`（后三者均在该前缀下） | bindings/config_version、effects、相关 export preview |
| exports | `/publications/preview|preflight`、创建/读取/撤销；直链 `/clash|singbox|surge|qx` | 预览仅针对其 snapshot；已有冻结产物不因当前配置变化被重算/替换 |
| settings | `/settings/public-base-url|subscription-fetch|probe-timeout|auth`、`/probes/schedule`、global filter | 独立设置 query；按消费域失效。安全/token/public_base_url 变更同步失效生成的链接 |

这张表说明依赖，不是要求每次操作马上重拉所有页面。对未观察域只 invalidation，下一位真实消费者按需读；只有活动面板需要立即 revalidate。

### 认证与秘密

不在本轮重新发明身份系统。保留服务器已提供的 Cookie/Bearer 与 CSRF 合同、管理/导出保护分离、令牌轮换使旧会话失效语义。浏览器显式登录提供的 bearer 可按既有安全 storage 行为保存；不新增把服务端秘密取回的接口，不把“本机 token”标成服务器返回值。所有 storage getter/setter 失败都能退回内存，不因禁止 localStorage 不能登录。

受保护实时链接必须有用户确实提供的 secret；若只持 Cookie、没有本机可用明文，则提示输入本次导出令牌或使用已知 token，不能从 `token_configured` 推导秘密、不能复制无密链接冒充成功。输入仅用于该显式任务，关闭/退出清理。复制/文件内容属于用户主动的私密输出，不能进入 toast、日志、共享截图或 telemetry。

链接基址优先已保存合法 `public_base_url`，为空才用 browser origin；允许的 http/https、路径前缀拼接、非法值/读取失败由明确 parser 处理，禁止 `javascript:`、协议相对或字符串拼接越界。公用基址/保护模式未确认时，页面说明需要重试，不默默以默认公开地址代替。直链 canonical path 使用已注册端点，保持 alias/其他后端能力不变。跨域对外复制不授权 transport 把 admin headers 发给该域。

## 5. 阶段顺序：全站框架先行，业务细化后置

### 已完成先行阶段：实际建立完整前端骨架

原第 5 节“最早 V0 局部纵切优先”已被本次用户指示取代，不再作为开工、共享接口交接或框架验收的前置。原 integration owner 先完成：

1. **真实应用入口与共享基础**：main entry 接入新 app/shared/provider/auth/query/api/semantic UI；建立已保存事实、异步活动、网络确认和编辑草稿的明确边界；保留 Go 静态交付，不建立仅供演示的旁路应用。
2. **全站信息架构和模块**：overview/sources/nodes/groups/rules/dns/chains/exports/settings 九域独立路由、模块骨架、页面身份及导航全部可达；设置 connection/probes/filter/security/appearance 分区同步接入，不先完善一个领域才补其余入口。
3. **跨设备共享体验**：笔记本/平板/手机导航，system/light/dark、中英、语义 UI 与可访问覆盖层实际可用；主题/语言/断点切换不靠重挂应用实现。真实认证和错误/确认状态正确，未接入业务读/写明确标后续，无假数据、假保存。
4. **框架级证据**：按 `spec.md` F01–F07 审查、推 dev、既有 Actions 云测、同 SHA 镜像隔离多设备浏览器验收及独立审查。不要求全 CRUD、复杂编辑器或局部保存→编译→复制闭环；也不因细节延期跳过必需 jobs 或安全边界。

每个需要验证的实现修订经审查后由主脑协调开发提交和推送；云测失败按真实日志修复，不等本地 PASS，更不能退回宿主机/本地 Docker 编译。框架通过只关闭当前阶段，不关闭 47 项业务能力与 A01–A13。

### 框架后的细化建议（不是当前前置）

- **可复用原 V0 建议**：真实保护登录 → nodes GET → 合成节点详情/连接编辑 → 保存确认并 GET → Mihomo preview → 正确模式/基址的实时链接。届时再验证慢响应切对象、已保存后回读失败等细节；仅使用隔离合成库，不触发生产刷新/测速。该建议可在框架后安排，不能阻塞当前九域骨架接入和验收。
- **领域功能**：按 47 项能力补齐来源/节点、组管线/规则、DNS/链、实时/冻结交付和设置；逐域落实精确草稿、409/乱序、保存确认及回读，不删功能以换取“简洁”。
- **检测与完整交付**：补齐 selected/all 准入、单 speed、pool/run/结果回读、历史成功语义和实际导出消费；同步拒绝/受理、执行结果、浏览器显示分别举证，mock 不能冒充真实闭环，网络夹具不绕过 SSRF。
- **完整重写收尾**：清理被替换的旧壳/死路由/旧主题/stub/重复文案及失效测试消费者，按 A01–A13 补全完整业务与视觉验收。不得用当前骨架通过宣称最终完整重写完成。

## 6. 当前写权与后续建议分区（由主脑协调）

**当前已安排**：原 integration owner 唯一负责新共享基础、认证与九域/设置分区骨架源码；文档 owner 仅修订本目录说明和验收，不派发新源码施工、不与其并行写代码。以下多领域分区保留为框架后的细化建议，只有主脑明确交接后生效；V0 结果不再是交接前置。

| owner | 唯一写区/责任 | 只消费、不擅改 |
|---|---|---|
| 集成 owner | `app/**`、`shared/**`、入口、package/lock/config、全局 routes、领域 public contract 汇总；最终删除旧共享路径；CI 如确需增补也由此 owner 协调 | 不与领域 owner 同改业务页；所有依赖请求集中处理 |
| 库存 owner | `features/{sources,nodes,probes,overview}/**` 及其领域测试/消息 | shared transport/UI/route 注册协议；不能新开另一个 probe 全局状态仓库 |
| 编排 owner | `features/{groups,rules}/**`、其领域测试/消息 | 只调用 node/source 候选公开查询；全局筛选 editor 由其提供领域公开组件给 settings owner 消费 |
| 配置与交付 owner | `features/{dns,chains,exports,settings}/**`、其领域测试/消息 | 复用 groups/filter 公开组件、auth 状态；不写全局 api/shell |

若团队过小，集成与库存可由同一 owner 承担；若工作量过大，配置/交付可在这三者间再按独立域拆分。原则是共享入口一个写者，不为角色数量制造中间交接。`features/auth` 的唯一写者由集成 owner 承担；security settings UI 通过其公开能力消费，不能两套 token 状态。

跨域改动请求向主脑/集成 owner 提交“现合同/缺口/期望类型”，不擅自多点改 `shared`。主脑独占共享 index/commit/push，施工 owner 不提交或捎带既有改动。后端确需调整时单独明确服务/端点写者和消费回归，不能暗中改数据库模型或把旧 API 假定兼容门槛。

### 当前实施 brief（沿用原 integration owner，不另派源码写者）

> 目标：使用已定技术方案，按第 5 节先实际建立接入 main entry 的全站架构骨架，九域与设置分区完整可达；完成共享导航、主题、中英、认证/API/Query 和可访问语义 UI，以 F01–F07 验收。页面/功能/交互细节及原 V0 后置，47 项能力和 A01–A13 仍是后续完整重写义务。未实现功能明确标后续，无假数据、假保存。起点恢复已完成，不重复 reset/备份/查保存记录，不重做选型。守根 AGENTS：禁止本机测试编译；经审查由主脑推 dev、既有 Actions 云测、同 SHA 预构建镜像隔离框架验收、独立审查；不得自行提交/push 或生产部署。源码写权由主脑协调；文档 owner 不与其并行改代码。报告实际实现、证据、失败与待细化范围，不把框架通过报成完整业务完成。

## 7. 验证与证据计划

复用 `../../tmp/rewrite-011/cloud/entry-facts.md`，无需再次调查保存记录。`.github/workflows/ci.yml` 现有 `test-and-build` 使用 Node 22，执行 npm ci/type-check/unit/build、Go verify/vet/tests/race/静态二进制与交付合同；`publish-runtime` 消费同 run binary。dev 发布 promotion skipped 正常；历史 run 只作基线证据。

| 验证面 | 当前框架最小决定性观察 | 执行位置与后续范围 |
|---|---|---|
| 入口/路由/组件 | F01/F02/F05：实际 main 接线、九域及设置分区、provider/状态边界、旧请求抑制和私有状态清理；改写实际新组件测试而非保旧 CSS | 既有 Actions Vitest/type-check/build；领域编辑/预览/草稿组合随细化补齐，不作为当前全量前置 |
| 真实 API/安全 | F03/F04：真实认证状态/登录/退出、失败重试、Cookie/CSRF/Bearer 与身份 epoch；未接通域不伪造成功；不以全 mock 类型证明认证可用 | 既有 Actions 与同 SHA 隔离实例；409/422/幂等/真写→GET→编译按后续领域落实，已有必需检查照常完整执行 |
| 同制品交付 | F07：当前远端 SHA → 成功必需 jobs → 镜像 digest/OCI revision 对应；同包真实深链/静态资源/认证 API | `scripts/cloud-delivery/preflight-pull.sh` 与 `scripts/cloud-delivery/run-isolated.sh`，使用既有内部 no-build 启动能力 |
| 全站框架交互 | F02–F06：九域/设置分区可达、真实已接通状态与后续标识、多设备导航/主题/语言/覆盖层；不要求当前全 CRUD | 同 SHA 预构建镜像、独立端口/合成库/凭据；A01/A03–A10 的完整业务闭环保留至细化 |
| 稳定性/视觉 | F05/F06：实际 DOM/网络/PNG/焦点，导航/覆盖层无遮挡，壳与现有输入不因读状态/偏好/断点切换重建 | 已就绪实例的短时 browser-phase，复用通用生命周期；A02 完整节点轮询及 A11/A12 复杂编辑器后置，不冒充已测 |
| 独立审查 | F07：独立读当前集成 diff、当前 SHA Actions jobs/退出与工件，核对框架证据及明确延期的完整业务义务 | reviewer 不在宿主机重复编译；源码/浏览器判断分别报告，不用文档修订替代实现证据 |

脚本传参先读实际入口，隔离启动只使用同 SHA 预构建镜像、禁止重建。指定本轮独有 `CSP_PREVIEW_DIR`、project/owner marker/端口/资源名，按 owner marker 清理；不碰生产数据、Nginx/Gateway 或共享目录。浏览器只在实际视觉阶段启动，不准备好实例就常驻等待。

当前框架先落实路由拆包、稳定布局和已接通消费者的状态边界；以下规模与业务性能测量留到对应页面/功能细化，不作为当前框架前置。性能初始策略：路由级拆包、首屏不加载 YAML/配置高亮、有限分页、稳定 props、已有数据不清空；在合成 5000 节点/1000 规则的数据库规模上测当前页与检索（这是设计测试规模，不是声称生产规模）。记录首屏 JS/CSS gzip、冷/热路由、长任务与过滤/打开编辑的输入响应；建议目标为常规交互可见响应 ≤200ms、无业务变化轮询不引入可见位移。它们是先量测后优化的预算，不增脱离实际体验的发布系统或未经验证的硬件跑分门禁。

## 8. 风险、取舍与尚未证实

原调查风险继续保留；当前框架以 F01–F07 举证，领域细节随后续阶段验收。本文件不代替并行源码 owner 的实际进展或云端回执。

| 风险 | 本案处理 | 尚需证明 |
|---|---|---|
| 选同一框架被落实为旧壳美容 | 共享壳/状态/路由/原语/样式全部重建，按能力表验收全域；保留纯业务知识不是保留旧 UI | 最终 diff 与实际每域新实现 |
| Query 仅减少 boilerplate，跨 key 旧读仍覆盖新事实 | 独立列表/详情、取消写前旧读、canonical mutation 结果、会话 epoch、领域投影 | 真实乱序/连接写/探测并发测试 |
| 默认 stale/retry/focus 行为制造抖动或隐藏错误 | 显式配置缓存与轮询；已存事实/活动/确认状态分离 | 自然 60s+坐标与故障恢复，不只截图 |
| 草稿/YAML/子输入被渲染切换吞掉 | 独立 draft session、原始输入保留、对象/序号绑定、离开保护 | 语言/主题/断点/409/迟到响应组合路径 |
| 多域并行把共享 api/shell 改冲突 | 共享唯一 writer、领域文件分区和窄公开入口 | 主脑派发后实际遵守与集成读回 |
| 包/原语加入并未实际兼容 | 已定技术方案、lockfile 单写者，全站框架接入实际入口后送既有云测 | 当前 SHA 的依赖安装、类型/单测/构建；不要求先完成局部纵切 |
| history 在 Go 外层代理丢路由 | Go fallback 已证实，不假定代理行为 | 新路径刷新、前进后退、非 API 404 的同镜像检查 |
| 链接基址与保护模式消费链原来不一致 | 新 consumer 明确优先级与输入/错误，秘密只在显式任务输出 | E01/T02 的真回读与复制，Cookie-only 保护场景 |
| 新视觉“看起来合理”但触屏/焦点有缺陷 | 明确屏幕结构/命中区/原语、实际 PNG 与键盘旅程 | 当前框架多设备/焦点实测；具体业务编辑器细化后补验，不从文档推断通过 |
| 重写误删后端/数据或把 006 旧要求带回 | 默认保留后端服务/数据，仅改有证据的接口缺口；冲突在 spec 明示 | 最终 diff、数据/端到端回归与独审 |

历史设计阶段完成了源码/规范/官方文档调查与四文写入，但其末次工具连接不可用、最终读回/差异检查未完成，这一历史限制保留。本次运行只针对最新阶段指示修订这四文，不重新调查、重做选型或修改源码；本次已读回四文并执行文档文本检查，确认 47 项能力与 13 项完整验收条目原文未变、F01–F07 完整且无冲突标记或异常尾随空白；该检查不是应用测试或独立审查，也不改写上次未完成检查的历史。文档 owner 未运行 npm/go test/build/type-check、未创建镜像/运行实例、未提交/push/部署，也不代替源码 owner 或独立 reviewer 宣称工程/视觉通过。

## 9. 官方资料与证据说明

以下为 2026-12-06 实际访问的一手文档。只用于核实架构机制，没有按网上跑分推导性能，也未宣称列出的 package family 是“当前最新”。URL 以代码表示，方便实施者复核；精确版本和 API 以锁定版本文档与云测为准。

- O1 Vue performance：`https://vuejs.org/guide/best-practices/performance.html` — 路由拆包、稳定 props、大列表 DOM 成本及架构取舍。
- O2 TanStack Vue Query defaults：`https://tanstack.com/query/v5/docs/framework/vue/guides/important-defaults` — stale、自动回读、重试、inactive cache 与结构共享；访问返回的文档含 latest 导航，不能据此假定所有补充选项存在于将锁定的小版本，本案未依赖 static 等新选项。
- O3 Reka accessibility：`https://reka-ui.com/docs/overview/accessibility` — 焦点、键盘与 label 责任。
- O4 React thinking：`https://react.dev/learn/thinking-in-react` — 组件/状态建模的可行替代方案，不作为框架优劣或迁移耗时证据。
- O5 Svelte overview：`https://svelte.dev/docs/svelte/overview` — 编译式组件机制；不是 CSP 性能测量。

本地源地图与逐项能力证据见 spec 的保留表；关键边界另实读 `web/src/api/client.ts`、auth/useAuth、useAuthSettings、nodes/useNodes、groups 对应旧 useGroupDraft、dns/useDnsDraft、chains/useChains、publications/usePublications 与可达 PublicationsView，以及 `internal/transport/http/{router,middleware_auth,publications,probes,policies,nodes,subscriptions}.go` 和 `internal/webassets/webassets.go`。所有本案新增约束均已标为设计选择；源码观察不冒充已运行端到端事实。
