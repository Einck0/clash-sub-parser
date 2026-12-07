# CSP 全新前端重写

## 用户需求原文

> 现在你去帮我做一件事情，停止 CSP 当前的任务，将工作状态重置成我们当前生产的版本，然后重置多智能体上下文，然后重新下达要求，完全重写前端的任务，要求考虑到我们的业务逻辑，设计出最合适的、美观的、稳定不抖动、好看的、现代化的 UI，而且要考虑到多种设备，包括笔记本、平板、手机等多种形态，架构完全重新设计，选取最适合我们的架构

追加要求：
> 这期间不需要备份

本轮目标为完整重写前端与重新设计架构，围绕实际业务选择合适方案，提供美观、现代、稳定不抖动的 UI，并适配笔记本、平板、手机等多种设备形态。保留现有业务逻辑；用户同一重写委托此前允许为实现需要修改后端。用户未预选技术栈与具体实现；本轮既有方案经调查形成并已采用，不重新选型，也不把历史决定冒充用户要求。本轮架构决定与实施边界见 `implementation-brief.md`，视觉决定见 `DESIGN.md`；这些是依据本委托形成的设计选择，不冒充用户逐项指定。

## 已恢复的代码起点

- 实际生产 revision：`01e7efd503679a077dac0de3e0c72233ec4d3a5a`。
- 开发工作区恢复提交：`0cb2f62c4580bb536ad110e1044f2c6693604168`，与上述生产提交完整 Git tree 相同。
- 当前操作没有修改生产运行态或生产数据，没有新建备份。

## 相关来源

- 当前任务原话、已核实身份及授权边界：`../../tmp/csp-frontend-restart-20261206/intent.md`。
- 项目规则：`../../AGENTS.md`。
- 既有业务理解与实践经验：`../../.exp.md`；历史技术结论不是本轮预选方案。

## 当前交付与来源优先级（2026-12-06）

- **当前续办 run `pi_run_20261206_211546_1939438`**，`task_file_v1`。用户“现在继续CSP的任务”，并明确从checkpoint继续、保留已完成工作、不重复已成功外部操作。前轮 `pi_run_20261206_154636_1670500` 因已记录的provider错误中断，沿用未提交成果和相同架构；前轮最新原话“CSP 任务暂停了，是因为阶段性完成了，你看看需要补充什么信息，如果没有补充就直接开始”仍表明完整业务阶段已获授权。当前不缺用户输入，不重新选型、恢复源码或重建旧上下文。
- 框架阶段完成锚点：dev `580e4a453ed0faa271e5815fcc8c305dc22c0410`，Actions `47616025421`，同SHA镜像/隔离浏览器与独立最终审查F01–F07 PASS。证据 `../../tmp/rewrite-011/framework-acceptance-evidence.md`、`../../tmp/rewrite-011/final-review/report.md`。47项完整业务能力与A01–A13现在进入实施/验收；以下旧阶段表述仅说明先行顺序，不能据此继续后置已获本轮授权的工作。既有16条依赖漏洞的不利历史保留；业务工作树已完成定向metadata-only更新至audit 0，并经独立65包URL/integrity核对，但尚无该业务修订的同SHA云测，不将框架PASS或metadata审查解释为业务验收。

- 上一框架运行 `pi_run_20261206_130614_1532204`，change 为 `011-frontend-rewrite`，`completion_policy=task_file_v1`。完整重写属于实现委托；已定选型与设计作为调查成果采用，本阶段先实际搭建全站架构骨架，不只交设计文档，也不把局部纵切精修作为开工或验收前置。本文不作为实现完成、测试通过或上线结论。
- 框架先行阶段指示（用户原话，已完成）：“先进行技术选型以及框架搭建，就不先完善细节，而是先建立起一个整体的一个框架”。原完整重写目标保留，该指示只调整当时顺序；现已进入业务细化。已采用 Vue 3/TypeScript/Router/Query 5/Reka/语义 CSS/I18n/Go 静态部署，不重新调查或重做选型；这些是本轮工程决定，不是用户预选。
- 此前纠正“重新开始任务”“不用核对保存记录，直接简单恢复就可以了”仍适用：继续现有调查与文件，不重做源码恢复、不重新查保存记录，不调查已知的模型 422。用户“这期间不需要备份”仍有效，未新增生产部署授权。
- 用户目标与本轮纠正优先；生产基线当前可达业务和适用业务 Spec 决定保留内容；本规格明确的新设计取代旧 UI 编排。根 `DESIGN_REQUIREMENTS.md` 中的 Zashboard、重建数据库、离线迁移不成为本轮要求。
- `001-inventory`、`002-policy`、`003-probe`、`004-publication`、`005-auth`、`009-settings-chains` 提供业务语义。`006-ui` 的旧健康四态、专属链接向导、固定旧路由/旧皮肤不覆盖当前源码或本轮设计。历史完成勾选与旧截图不证明新前端正确。
- 完整重写的是应用壳、页面组件、状态与数据消费层、样式/交互体系，不是只改颜色；重新选择后使用同一种框架也不等于沿用原架构。
- 不做旧 UI/旧 storage key/旧前端测试选择器兼容，不擅自增加后端兼容层；已有持久数据、稳定 ID、真实鉴权、内容完整性和并发写保护必须保全。

## 已完成先行阶段：先建立全站骨架

当前优先级是将新 `app/shared/provider/auth/query/api/semantic UI` 实际接入 main entry，并使 overview、sources、nodes、groups、rules、dns、chains、exports、settings 九个业务域的独立路由与模块骨架完整可达；设置包含 connection、probes、filter、security、appearance 分区。多设备导航、主题、中英、可访问覆盖层和已保存事实/后台活动/网络确认/草稿的边界属于本阶段，而不是后续装饰工作。

本阶段不要求全 CRUD 或任一局部业务链精修完成。未接入的读功能明确标为“尚未接入”，不能假称空库；未实现的业务写功能明确标为“后续细化”，不发假请求、不显示假保存，不用演示数据冒充真实结果。真实鉴权、权限、秘密隔离和既有数据保护从框架阶段起有效，不能借延期绕过。框架完成不等于完整前端重写完成。

## 后续完整业务旅程与优先级（保留义务）

以下 P1/P2 是框架建立后的业务细化优先级，不替代当前全站骨架优先级，也不要求先做完这些旅程才能接通其余路由。

1. **P1 整理来源并判断节点**：新增/编辑订阅 → 刷新并区分最新尝试与已应用快照 → 查看节点与来源 → 单项/多项检测 → 正确理解当前结果、后台活动和历史值。
2. **P1 编排并交付配置**：创建动态策略组 → 按保存顺序管理规则 → 设置 DNS/链式代理 → 预览目标配置和排除原因 → 复制实时订阅，必要时创建冻结发布。不要求“发布”后实时订阅才生效。
3. **P1 持续使用不丢上下文**：在节点列表停留、后台轮询、打开详情或编辑时不清空内容、不跳行、不覆盖草稿；真实错误可见而不假装健康。
4. **P1 跨设备完整操作**：笔记本编排、平板查看与编辑、手机筛选/检测/调整配置/复制订阅均可完成，不隐藏业务能力。
5. **P2 安全维护**：区分本机偏好与服务端保存；安全开关和令牌变更有真实确认，不暴露服务端秘密或因 Cookie/Bearer 状态竞态串会话。

## 生产能力保留清单

下表是从当前路由可达组件、其直接数据消费者与后端注册路由交叉核实的功能合同。路径以仓库根为基准；列出的旧文件是语义证据，不是要求复制旧实现。原 47 项完整保留，所有行在后续完整重写交付时均须有对应消费者和验证，不能以“新界面更简洁”删除；本阶段先按 F01–F07 验收框架，能力清单不被误作当期全 CRUD 前置。

### A. 全局与概览

| ID | 必须保留的能力/状态/交互 | 事实来源 |
|---|---|---|
| G01 | 开放模式直入；保护模式登录、登录失败/网络失败、重试、退出；管理页受认证门控 | `web/src/features/auth/{AuthGate.vue,useAuth.ts}`；`internal/transport/http/{router.go,middleware_auth.go}` |
| G02 | 健康/就绪与连接失败可解释，显示真实请求标识用于诊断；刷新不重挂整棵页面 | `web/src/App.vue`；`web/src/api/client.ts`；`internal/transport/http/health.go` |
| G03 | 概览显示真实订阅/节点/健康等摘要、部分数据失败独立重试、通往对应业务页的操作入口；未知不填 0 | `web/src/features/dashboard/{DashboardView.vue,useDashboard.ts,dashboardTypes.ts}` |
| G04 | 所有业务域导航、深链、返回前进；中英即时切换不丢输入；本机外观偏好与服务端配置分离 | `web/src/{router/index.ts,locales/index.ts,theme.ts,App.vue}` |
| G05 | 统一首载/无数据/无搜索结果/部分失败/后台刷新/保存/成功后回读失败状态；错误留在对应区域；危险操作确认与焦点返回 | `web/src/ui/`；各领域消费者；不是只显示 toast |

### B. 订阅源与条目

| ID | 必须保留的能力/状态/交互 | 事实来源 |
|---|---|---|
| S01 | 搜索、分页、创建/编辑/确认删除、列表启停及主订阅设置；主订阅不塞进通用编辑表单 | `web/src/features/subscriptions/{SubscriptionsView.vue,SubscriptionCard.vue,useSubscriptions.ts}` |
| S02 | URL 自动按主机倒数第二标签建议名称，用户手改后不覆盖；源地址编辑留空不覆盖已有秘密引用 | `useSubscriptions.ts`；`SubscriptionConfigDrawer.vue`；创建与更新 payload 不混用 |
| S03 | 前缀、刷新间隔/超时、cron、来源检测策略 inherit/disabled/custom 与间隔；同时保留配置中的 UA 策略/代理引用/响应大小及 auto_test，不把这些未独立展示的字段误报为已有 UI 开关 | `SubscriptionConfigDrawer.vue`；`useSubscriptions.ts` 的 draft/config/refresh_policy |
| S04 | 有序重命名规则、include/exclude 初筛规则、目标组配置；保存/取消及错误输入保留 | 同上；`internal/transport/http/subscriptions.go` |
| S05 | 幂等立即刷新，运行中/失败/部分成功；分别显示 last_attempt、applied_snapshot、刷新活动与有效/错误/过滤数，不用失败尝试覆盖已应用资产 | `useSubscriptions.ts`；`SubscriptionCard.vue`；`subscriptions.go` |
| S06 | 展示上游用量、剩余流量、到期信息；主订阅为导出提供 userinfo；禁用来源不进入当前启用库存与主订阅头 | `useSubscriptions.ts` 的 parseUserInfo；`../004-publication/spec.md`；当前服务逻辑 |
| S07 | 条目查看/分页/重试；proxy/notice/unknown/format_error 分类、人工覆盖与恢复自动、原因/冲突、行级操作状态；不用全局节点伪造来源候选 | `SubscriptionEntriesDrawer.vue`；`useSubscriptions.ts` 的 useSubscriptionEntries；`subscriptions.go` |

### C. 节点与检测

| ID | 必须保留的能力/状态/交互 | 事实来源 |
|---|---|---|
| N01 | 启用订阅库存范围、稳定 logical ID、服务端分页及摘要；协议/健康/IP 风险等级/风险分数上限/最低 KiB/s/文本联合筛选、清除、分页重置、URL 同步、详情深链 | `web/src/features/nodes/{NodesView.vue,useNodes.ts,NodeListToolbar.vue}`；`internal/transport/http/nodes.go` |
| N02 | 跨页显式 ID 选择、当前页全选与清除；“选中节点”和“全部符合资格库存”明确区别，全部不是客户端已加载页，也不伪装为当前筛选结果 | `NodesView.vue`；`useNodes.ts`；`../003-probe/spec.md` 当前修订 |
| N03 | 当前健康 healthy/unhealthy/unknown、baseline 实测延迟、地理/AI/流媒体/IP 风险/速度及细项原因；不把 running/queued 当健康，不把未测当失败 | `nodeView.ts`；`NodeCompactRow.vue`；`NodeDetailDrawer.vue`；003 |
| N04 | 六类手动检测 baseline/geo/streaming/ai/ip_risk/speed，单项与计划多项；专用手动测速动作（manual_speed=true）限显式单节点，已保存计划含speed时仍保留服务端支持的selected/all多项范围，不删检测项；默认项目来自已保存 schedule，不借前端默认静默替代读取失败 | `NodesView.vue`；`useNodes.ts`；`web/src/features/probes/probeTypes.ts`；`internal/application/probe/{submission.go,manual_configured_kinds_test.go}` |
| N05 | 提交幂等键、受理/排队/实际运行/终态/结果回读分离；pool 才说明实际 worker 活动；服务端资格与范围准入，禁止静默剔除无资格的选中目标 | `useNodes.ts`；`internal/transport/http/probes.go`；003 当前修订 |
| N06 | 最新尝试与最后成功测速并列可解释；历史值保留数值与时间/适用性说明，连接代际不匹配不伪装 current；不因等待/时钟年龄或失败隐藏真实历史数值 | `nodeView.ts`；`NodeSpeedResult.vue`；根 `.exp.md` 最新节点稳定性记录；当前服务返回结构 |
| N07 | 节点详情分结果、连接、来源历史、客户端支持；详情读失败保留旧内容并标明未确认，不给旧内容授权写操作 | `NodeDetailDrawer.vue`；`useNodes.ts` |
| N08 | 手工连接编辑：名称、server/port、UUID/password/method、TUIC、WireGuard 地址/密钥/MTU/DNS/reserved、SNI/ALPN/disable_sni 等当前实际支持字段；保留未编辑字段，清空可选项遵循现有含义，密钥不进日志 | `NodeDetailDrawer.vue`；`nodeView.ts`；`internal/transport/http/nodes.go` |
| N09 | 当前来源与 verified/conflict/unknown 历史证据、原因/时间、已删除来源；分页/重试，不把显示名当身份，不将历史归属冒充当前来源 | `sourceHistoryTypes.ts`；`NodeSourceHistory{Panel,Pager}.vue`；`source-history` API |
| N10 | 客户端兼容性、已保存连接的 Mihomo/sing-box 局部片段与真实完整编译的区别；不能将本地片段声称为最终导出 | `NodeTargetCompatibility.vue`；`NodeDetailDrawer.vue` |

### D. 策略组、筛选与规则

| ID | 必须保留的能力/状态/交互 | 事实来源 |
|---|---|---|
| P01 | 策略组搜索/分页、创建/编辑/删除/排序，select/urltest/fallback/loadbalance，urltest interval/tolerance、组 revision、空组 PASS 兜底开关、继承全局筛选开关 | `web/src/features/policy/{PolicyView.vue,usePolicy.ts,useGroupDraft.ts,policyTypes.ts}` |
| P02 | 来源管线有序 add/remove；manual_node、group_ref、group_nodes、regex、filter、typed_builtin；内置 PASS/DIRECT/REJECT/REJECT-DROP；动态正则/筛选不冻结为当前节点 | `SourcePipelineEditor.vue`；`policyTypes.ts`；`../002-policy/spec.md` |
| P03 | 管线新增/编辑/删除、拖拽排序及键盘/按钮等价排序；稳定行身份；候选与预览读取状态分离；未提交子编辑也属于脏草稿 | `SourcePipelineEditor.vue`；`PolicyEditorSheet.vue`；`useGroupDraft.ts` |
| P04 | 全局与组内结构化筛选：健康、IP 风险、地区、平台、显示名/正则、协议、来源订阅、probe verdict/latency；旧 freshness_seconds 已废弃、不影响匹配，保存由 NormalizeForSave 清除，不重建时效控件；PCRE 由后端校验，不擅改为浏览器正则语义 | `StructuredFilterEditor.vue`；`policyTypes.ts`；`GlobalNodeFilterSettings.vue`；`../002-policy/filter-dns-redesign.md` §3、`internal/domain/node_filter.go` NormalizeForSave |
| P05 | 草稿预览成员/管线结果/过滤与兜底诊断；预览属于确切草稿，迟到/关闭/切组不覆盖；环路和真实 409 保草稿，不绕过并发写检查 | `GroupPreviewPanel.vue`；`useGroupPreview.ts`；`usePolicy.ts` |
| R01 | 独立规则工作台；分类 CRUD/顺序、折叠/全部展开/收起/计数，未分类，跨分类搜索，结构化规则 CRUD/启停、上移下移 | `web/src/features/rules/{RulesView.vue,useRules.ts,RuleList.vue,rulesTypes.ts}` |
| R02 | 规则类型/表达式/名称/分类、目标组或内置动作、no-resolve 等选项；按分类权重→position→ID 保序；分类删除不擅删规则 | `Rule{Category,Editor}Modal.vue`；`internal/transport/http/policies.go`；002 |
| R03 | 显式规则校验、错误/警告区分；MATCH/FINAL 缺失/重复/中置仅在校验时警告，不自动移动/补全/阻断保存导出；语法/引用/身份安全错误照常处理 | `../002-policy/spec.md` 2026-12-04 用户纠正；`useRules.ts` |
| R04 | 现有显式规则回填操作及确认/结果，绝不页面加载自动回填；已成功写入但列表回读失败时显示“已提交，待核实”，不把它变成失败创建供重复提交 | `RulesView.vue`；`useRules.ts`；`policies/rules/backfill` API |

### E. DNS 与链式代理

| ID | 必须保留的能力/状态/交互 | 事实来源 |
|---|---|---|
| D01 | DNS 外层 enabled 权威；可视与完整 YAML 同一草稿；6 类列表逐项增删/移动/粘贴，多行映射 YAML，未知嵌套字段无损；非法 raw 输入不能被切模式吞掉 | `web/src/features/dns/{DnsView.vue,useDnsDraft.ts,dnsFields.ts,dnsTypes.ts}`；009 |
| D02 | 当前明确 20 个已知 key（含 enable）：nameserver/default-nameserver/proxy-server-nameserver/direct-nameserver/fallback/fake-ip-filter；enhanced-mode/listen/fake-ip-range/cache-algorithm；ipv6/use-hosts/use-system-hosts/respect-rules/prefer-h3/direct-nameserver-follow-policy；nameserver-policy/fallback-filter/proxy-server-nameserver-policy；不能仅照旧 Spec 的“17 键”实现 | `dnsTypes.ts` 的 DNS_KNOWN_KEYS 与 `dnsFields.ts`；旧文档数字不覆盖现代码 |
| D03 | 校验与草稿预览、保存 revision、真实 409 的比较/选择/重基及 reload/离开取消保留输入；草稿不被后台 GET 覆盖 | `useDnsDraft.ts`；`DnsConflictPanel.vue`；`internal/transport/http/settings_dns.go` |
| D04 | 探针 DNS 的 state/source/revision/generation、实际使用字段与仅导出字段、诊断可解释；未生效不假称运行时已采用，不扩展为通用 DNS 服务器控制台 | `dnsProbe.ts`；`dnsTypes.ts`；`DnsView.vue` |
| C01 | 链绑定列表与 CRUD/启停/顺序/备注，目标 subscription/node_group/node；跳板 node/node_group；config_version 与 binding revision 均保留 | `web/src/features/chains/{ChainsView.vue,useChains.ts,useChainDraft.ts,types.ts}`；`internal/transport/http/proxy_chains.go` |
| C02 | 真实候选、草稿展开预览、保存后效果；target/chain/skip/override 数、样本与原因；候选/效果部分失败分别重试，缺失和未确认引用不同 | `ChainDrawer.vue`；`ChainEffectLedger.vue`；`useChains.ts` |
| C03 | node 优先于 group 优先于 subscription，同级顺序/ID；重合跳过、自指/完整环路/全重合校验；失效绑定保留且允许禁用修复；Mihomo dialer-proxy 与预览一致，其他目标启用链不支持时真实 422 | `../009-settings-chains/spec.md`；现有 proxychain 服务与 HTTP 消费者 |

### F. 客户端交付与设置

| ID | 必须保留的能力/状态/交互 | 事实来源 |
|---|---|---|
| E01 | 四目标 Mihomo/Clash、sing-box、Surge、Quantumult X 的实时订阅直链；根据独立 export_mode 构造无密/带密链接，模式读取失败不可默认公开；复制失败提供手工复制 | `web/src/features/publications/{PublicationsView.vue,usePublications.ts,publicationTypes.ts}`；`internal/transport/http/subscription_direct.go` |
| E02 | 当前 UI 的快照工作区：按目标生成/刷新预览、内容与 manifest 摘要、包含/排除数量、排除项搜索及诊断；下载当前预览 | `PublicationsView.vue`；`usePublications.ts`；`internal/transport/http/{publications.go,publications_preflight.go}` |
| E03 | 按确切 snapshot 创建冻结发布、复制/下载冻结产物、确认撤销及失败保留；冻结不可误写为实时链接；logout/换身份/换 token 清理私密 capability 与迟到结果 | 同上；`internal/transport/http/router.go` 的发布管理/访问路由 |
| E04 | Mihomo 输出完整策略/规则/DNS；其他三种按现有仅节点契约，不宣称等价完整路由；真实不支持原因与排除理由可查，不静默丢链或伪造成功 | `policyTypes.ts`；004；009；编译服务 |
| T01 | 设置按连接/拉取、检测、全局筛选、安全、外观区分；每个服务端设置独立保存与回读，不造跨 API“保存全部” | `web/src/features/settings/{SettingsView.vue,useServerSettings.ts}`；009 |
| T02 | 公网访问基准 URL 的独立编辑/保存；订阅拉取 environment/direct/proxy、配置/实际来源与脱敏端点、凭据存在性、替换/清除/恢复环境默认；未提供替换值不清密钥 | `PublicBaseUrlSettings.vue`；`SubscriptionFetchSettings.vue`；`internal/transport/http/subscription_fetch_settings.go` |
| T03 | 六类定时检测项目、开关/每类周期/下次到期、至少一项、已保存值；探针超时 1–30 秒；不是把下次调度时间当观测失效时间 | `ProbeScheduleSettings.vue`；`ProbeTimeoutSettings.vue`；`probeTypes.ts` |
| T04 | 安全状态、管理与导出保护独立开关、配置令牌/清除确认、仅显示本机已知 token 的显隐、测试连接；服务端只返回 token_configured 状态，不返回明文/hash；关闭导出保护明确警告 | `AuthSecuritySettings.vue`；`useAuthSettings.ts`；`features/auth/authSettings.ts` |
| T05 | 本机中英语言、外观与导航偏好可选择；新视觉选择 system/light/dark，替代旧七套装饰主题，不作旧主题名/storage 兼容，不修改服务端业务数据 | `AppearanceSettings.vue`；`theme.ts`；本轮设计决定见 DESIGN |

## 不新增的能力与历史冲突处置

- `usePublications.ts` 中若干 link label/rotate/check/default 方法是本地 stub/空实现，没有被当前可达页面消费；不得依据函数名重建专属发卡状态机。后端已存在的访问/管理端点本轮不顺手删除。冻结预览/创建/撤销则在当前页面真实可达，必须保留，放在次级工作区，不能把 004 旧“极简链接”措辞当删功能授权。
- `006-ui` 的 ALIVE/TIMEOUT/FAILED/UNCHECKED、自动 MATCH 置底、旧 hash 路由和重置连接按钮等不得仅因历史文档提及就强加。当前可达能力与最新业务语义如上，未发现当前调用的功能不冒充生产 UI 能力。
- 原有 original-config、probe run cancel/items/observations、revision 等 API 不因前端重写而移除；没有当前 UI 消费者的 API 不自动扩张成新后台页面。
- 公网基准 URL 当前是独立可保存配置，而实时链接帮助函数采用 browser origin；这是消费链差异，不假称已经打通。本轮设计要求 E01/T02 在新消费者中衔接：已保存合法 public_base_url 优先，否则同源 origin，失败状态明确。通过真实 GET/保存回读/复制结果验证，不引入新的 link 实体。
- 不创建数据库恢复、离线迁移或自动订阅抓取/探测任务。已有数据/编译器/探针引擎不属于重写对象；必要的后端调整必须由具体前端合同缺口驱动并回到既有审查和云测。

## 已完成先行阶段验收：全站骨架 F01–F07

| ID | 场景与通过观察 |
|---|---|
| F01 | 从实际 main entry 启动的是新应用，而非未接线目录或独立演示页；app/shared/provider/auth/query/api/semantic UI 在真实入口组成可运行框架。云端类型检查、测试及构建验证依赖接线；保留 Go 静态交付方式。 |
| F02 | overview/sources/nodes/groups/rules/dns/chains/exports/settings 九域均有独立模块和可达路由、准确页面标题与当前导航；设置五分区可到达；直接刷新、前进/后退和未知路径反馈正确，不能九个菜单都落到同一占位页。 |
| F03 | 对隔离实例真实开放/保护模式分别验证：认证探测、登录、失败/重试与退出可用；保护模式未认证不能进入受保护工作区。换身份/退出取消旧请求并清私有状态，迟到响应不恢复旧会话；不降级 CSRF/Bearer/导出凭据边界，不泄露秘密。 |
| F04 | 每域清楚区分已接通与后续细化能力；未接通读取不显示假统计、假记录或“库为空”，未实现写入不能产生“已保存”。已接入的请求错误/加载/确认状态如实显示，禁止以全站假数据或假保存演示替代框架。 |
| F05 | 读取事实、异步活动、网络确认和草稿在共享接口/生命周期中明确分离；现有消费者及框架契约云测覆盖旧响应抑制、身份失效和草稿不被普通回读覆盖。页面后台读取不重挂应用壳，切语言/主题/断点不清空已存在的本机输入；测试替身仅证明框架合同，不冒充未实现的业务闭环。 |
| F06 | 同 SHA 镜像上实际浏览九域及设置分区：笔记本 1366×768、手机 390×844 检查全站可达；平板 768×1024、横屏 1024×768 与 320 CSS px 检查导航/覆盖层重排。system/light/dark、中英、键盘焦点、开关覆盖层/Escape/焦点返回可用；无页面级横向溢出、被遮导航或持续布局抖动。保存、复杂编辑器等未实现细节明确后置，不伪造已通过。 |
| F07 | 审查后由主脑协调推送 dev，当前远端 SHA 对应云端必需 jobs 成功、runtime 镜像 digest 已确认且 OCI revision 匹配该 SHA，并有隔离合成库框架验收与独立审查。复用既有 Actions/预构建镜像/浏览器生命周期；不在宿主机或本地 Docker 测试编译，不备份、不部署生产。dev 发布 job skipped 是预期状态，不算必需 jobs 失败。 |

F01–F07 是已完成先行阶段的判据，不因阶段调整减免必选云测或独立审查。验收报告分别列框架已验证与业务待细化；不能用框架通过关闭以下完整业务义务。

## 当前完整业务可观察验收（A01–A13）

下列完整业务场景保持原合同，随对应领域细化落实；安全、数据保护与 A13 证据链现在就适用，框架级部分由 F01–F07 明确范围。不得要求先完成原 V0 保存→编译→复制局部纵切才搭建或验收全站框架。

| ID | 场景与通过观察 | 能力关联 |
|---|---|---|
| A01 | 每个业务域有可操作的合成数据路径，首载失败/空库/无匹配/部分失败分别显示；截图不得用静态样例冒充 API 结果 | 全部 |
| A02 | 同一节点与同一视口静置至少 60 秒、覆盖至少 5 次有效轮询：无业务变化时同 logical ID 行坐标/高度变化不超过 1 CSS px，不清空数据、不出现资格等待闪现；真实结果变化另记，不将其计作抖动失败 | G02/N01/N03/N05/N06 |
| A03 | 分别注入延迟乱序、失败与恢复：旧详情/预览不覆盖新对象或编辑后的草稿；失败显式标旧、保留值、禁未确认的危险动作；恢复后按新事实解锁。不得靠冻结显示来通过 A02 | 全部读/写/预览 |
| A04 | 在跨页选择中混入失效节点；selected 明确拒绝并解释、不静默删选；all 由服务端库存范围准入；专用手动测速限显式单节点，含speed的已保存计划按正常selected/all合同提交且不丢项目。任务结束但结果 GET 失败不得宣称当前结论已更新 | N02/N04/N05 |
| A05 | 最近失败、历史成功、连接改变、未测、7 天前仍匹配修订等合成样本，数值/时间/当前性/最新失败均正确展示，无浏览器 TTL 擅改业务健康 | N03/N06 |
| A06 | 两个独立客户端制造真实 409；订阅/组/DNS/链按各自合同保留准确输入并可继续修复；成功写后单独断开回读，不能重复创建或显示假失败 | S01/P05/D03/C01/R04/T01 |
| A07 | 动态来源、加减顺序、全局继承、PCRE 与结构化条件、空组和环路；预览与保存/目标导出一致。规则中置/重复 MATCH 可保存，只有显式校验出现非阻断警告 | P01–P05/R01–R04 |
| A08 | DNS 20 键及未知嵌套字段经可视↔YAML、非法输入取消、冲突处理、保存→GET→导出不丢；探针运行时与仅导出字段标示准确。链覆盖优先级、部分重合、无效引用和真实目标 422 | D01–D04/C01–C03 |
| A09 | 实时链接四目标/两种导出模式、不同 public_base_url、无本机 token、剪贴板拒绝；快照预览→冻结→复制/下载→撤销单独验证，内容/摘要与身份隔离正确 | E01–E04/T02/T04 |
| A10 | 登录退出竞态、令牌旋转、旧 401、Cookie+CSRF、publication 专属 capability 拒绝管理（显式用于实时导出的系统主令牌仍保留管理权限，依 004/005 统一主令牌合同）、restricted storage；不串缓存、不把导出 token 放管理 URL，不在日志/截图泄密 | G01/E03/T04 |
| A11 | 全业务页至少覆盖笔记本 1366×768 与手机 390×844；关键编辑再覆盖 768×1024 平板、1024×768 横屏，320 CSS px 重排检查。浅/深主题及中/英作风险覆盖，不要求无价值的全排列；无页面级横向溢出、遮住的保存按钮或仅 hover 操作 | 全部 |
| A12 | 键盘完成开关导航、打开/关闭编辑、确认删除、管线排序；焦点可见并正确返回；切语言/主题/宽度不丢草稿和选择；软键盘与安全区下可滚到错误/保存按钮，减少动效有效 | G04/G05/P03/T05 |
| A13 | 根 AGENTS 规定的当前 SHA 云端必需检查、同 SHA runtime digest/OCI revision、合成库隔离验收与独立审查证据相互对应。设计文件完成不等于此前任一检查已通过 | 项目必需规则 |

## 验证限制与后续细化风险

以下沿用调查时的未证实项，不是对并行源码 owner 当前实现状态的断言；当期框架证据按 F01–F07 更新，领域细节随对应阶段补验。

1. 新依赖精确版本、与现有 Node 22/CI/测试工具的组合；只完成源码/官方文档适配判断，未安装或编译。
2. 新 history 深链经真实反向代理转发的行为：Go 已有 SPA fallback；实际新入口刷新/返回按当前框架 F02/F07 验证，不依赖局部纵切完成。
3. public_base_url 在新实时链接/冻结链接消费者中的衔接、无本机 token 的受保护复制交互已在业务工作树实现，仍待本次同SHA云测和真实UI验收。
4. 新界面的视觉成品、触屏/软键盘、读屏、布局坐标与性能尚未测量；所有断点和预算是设计选择，不是设备实测结论。
5. 表内保留合同来自源码与适用 Spec 交叉检查，不声称遍历运行过所有后端分支、实际拉取上游或真实测速。

本次继续保留已完成框架与选型，按以上最新续办来源实施47项业务与A01–A13。下方或相关旧设计中的“细节后置”均指已完成的框架先行时序，不再是本轮限制；无需重新执行源码恢复或另造发布/测试系统。
