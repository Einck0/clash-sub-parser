---
feature: 002-policy
title: Policy Capability Specification (Topology Hygiene, Inherited Filter & Rule Workbench)
status: IMPLEMENTING
schema: speckit-native
---

# Policy Capability Specification (去过度设计、健全性治理与规则管理现代化)

## 当前规则工作台交互（2026-12-30）

按实际工作区数量显示，不预设分类、规则数量。470 条/14 类是历史恢复基准，不是日常列表或非空约束，空规则集合法。下述 FR-RULE-UI-04 取代旧版编辑弹窗、零基顺序输入和清空筛选才能排序的交互。保留已有导出和主动校验语义。

## 当前筛选合同：多值条件与候选（2026-12-27）

全局、策略组与成员来源的 `NodeFilterSpec.conditions` 最多 32 条，条件之间取交集。协议、来源订阅、健康、出口地区、出口网络类别、当前 IP 风险等级、同一探针或同一平台上下文的结论，允许 `in` / `not_in` 配非空字符串数组 `values`；稳定去重，逐项校验。不得同时发送 `value` 与 `values`；单值、阈值和正则保留原运算。空选删除条件，不发空集合。来源订阅以稳定 ID 判断有交集或无交集，探针/平台不得混用不同证据上下文。

- `network_class` 与[台账分类](../001-inventory/spec.md)同源，`{"field":"network_class","op":"not_in","values":["datacenter","unknown"]}` 不允许未知。地区、探针、平台缺证据仍按各自失败语义处理，不得借 `not_in` 放行。
- 候选按过滤后的分页数据选择，区分本页和全部匹配；更改范围不应删除已纳入草稿的成员。保留来源顺序、策略组继承开关、稳定 ID、预览、保存冲突与导出能力边界。规则列表可同时筛选多个分类、匹配类型和目标；编辑单条规则仍只选一个目标。
- 验收：覆盖超过 100 条的候选，选中最后一页对象，组合来源与类别包含/排除条件，依次核对预览、保存、重开及真实目标导出；新增不支持的枚举、空数组或混用标量应失败且不改变已有条件。

## 当前规则顺序语义（2026-12-04 用户纠正）

用户明确要求：“改一下这个语义，允许用户任意修改，但是只是给警告，去除现在过度设计”；随后澄清：“我的意思是校验的时候给个警告就可以”。本规范下述保序与校验警告语义替代旧计划、任务记录中的 MATCH 强制置底和保存硬阻断；历史测试/审查结果保留为当时事实，不作为现行要求。此纠正不撤销语法、引用、身份或数据安全检查。

## Purpose

本规范定义 CSP 1.0 的策略与分流管理体系。在完成策略拓扑校验去噪、策略组全局过滤继承控制（WARP 直通）、探针状态极简化与历史滚动的生产落地后，**本阶段聚焦于全面恢复规则管理工作台，彻底根除规则丢失缺陷，并演进为现代分流规则业务形态**：
1. **彻底解除外键硬绑定，全面支持内置动作**：解除 `policy_rules.target_group_id` 对 `node_groups` 的硬外键限制，原生支持 `DIRECT`、`REJECT`、`REJECT-DROP`、`PASS` 等标准内置动作（Built-in Policy Targets），使规则能自由流向直连、阻断或自定义策略组；
2. **保全已有规则数据**：470 条规则、14 个分类是历史恢复和全新数据库首次初始化的基准。已有修订按实际数量、内容、启用状态和顺序保全，零条合法；读取、启动、重启和升级均不据此回填，用户明确确认恢复默认规则除外。
3. **分层权重与组内/组间保序排布**：
   - **宏观组间排序**：按 `rule_categories.sort_order`（0 到 130）划分流量匹配优先级（如：广告拦截 -> 国内日常 -> 应用进程 -> 游戏/流媒体/AI -> 负载均衡 -> 国内直连 -> 常规代理 -> 兜底）；
   - **微观组内排序**：在分类内部依据规则 `position`（`sort_order`）严格保序；
   - **按设置保序**：规则列表、预览和导出使用用户保存的「分类权重 -> 组内 position -> ID」顺序；不将 `MATCH/FINAL` 自动移到末尾，也不因其位置、重复或缺失阻止保存和导出。仅在显式校验时给出不阻断的风险警告；语法、引用、身份和数据安全检查保持。
4. **左侧导航恢复顶级独立 `/#/rules` 规则管理工作台**：
   - 在侧边栏恢复独立顶级菜单「规则管理」（`/#/rules`）；
   - 提供分类段折叠、全局搜索、分类调序和同分类相对定位；
   - 独立路由完成结构化新建/编辑或原文编辑，单选内置动作或策略组，按真实类型支持 `no-resolve`；
5. **按目标契约导出**：
   - Mihomo 完整配置保留规则顺序与内置动作，直链导出实时生效；Sing-box、Surge、Quantumult X 保持现有仅节点输出契约，不因规则顺序新增导出阻断。

---

## User Scenarios & Priority

### User Story 1 - 独立规则管理工作台查看与分类折叠 (Priority: P1)
- **GIVEN** 管理员登录 CSP 控制台
- **WHEN** 点击左侧导航栏顶级「规则管理」（`/#/rules`）
- **THEN** 按实际全局匹配顺序显示分类段及其匹配数/总数，可一键展开、折叠、跳转分类及搜索。

### User Story 2 - 内置动作与策略组自由流向配置 (Priority: P1)
- **GIVEN** 管理员需要新增或修改一条规则（如屏蔽广告域名或将内网网段直连）
- **WHEN** 在编辑页选择 `DOMAIN-SUFFIX` 或 `IP-CIDR`、输入匹配值并选择 `REJECT` 或 `DIRECT`
- **THEN** 保存后可以回到列表看到实际去向和状态，编译器正确渲染 `REJECT` / `DIRECT`，拓扑校验不产生“目标策略组不存在”的误报。

### User Story 3 - 已有规则保全与保序导出 (Priority: P1)
- **GIVEN** 活动修订保有原来保存的规则，可以为零条或任意已有数量
- **WHEN** 请求 `/clash` 完整配置导出
- **THEN** 全部启用规则按已保存的「分类权重 -> 组内 position -> ID」顺序输出，包含用户放在中间或重复配置且启用的 `MATCH/FINAL`；不静默补齐或移动兜底规则，禁用规则不输出但仍保留。其他客户端保持各自的仅节点输出契约。

### User Story 4 - 分类层级与组内规则移动调序 (Priority: P2)
- **GIVEN** 管理员需要调整某一类规则（如将游戏规则上提至日常服务前）或调整组内优先匹配顺序
- **WHEN** 点击分类的“上移/下移”，或直接在筛选结果中将规则移到同分类另一条规则的前/后或分类末尾
- **THEN** 数据库实时保存最新次序，导出订阅立即应用最新分流优先级。

---

## Requirements

### 1. 数据模型与存量保全 [FR-RULE-DATA-01]
1. 数据库创建 `rule_categories` 表：
   - `id TEXT PRIMARY KEY` (UUIDv7)
   - `name TEXT NOT NULL UNIQUE` (如 `广告/拦截`)
   - `sort_order INTEGER NOT NULL DEFAULT 0`
   - `created_at TIMESTAMP`, `updated_at TIMESTAMP`
2. `policy_rules` 表结构升级重构：
   - `id TEXT PRIMARY KEY` (UUIDv7)
   - `revision_id TEXT NOT NULL`
   - `category_id TEXT REFERENCES rule_categories(id) ON DELETE SET NULL`
   - `category TEXT NOT NULL DEFAULT 'default'`
   - `name TEXT NOT NULL DEFAULT ''` (规则描述/标签，如 `appRules:应用商店`)
   - `target_group_id TEXT REFERENCES node_groups(id) ON DELETE CASCADE` (可空)
   - `builtin_target TEXT CHECK (builtin_target IS NULL OR builtin_target IN ('DIRECT', 'REJECT', 'REJECT-DROP', 'PASS'))` (可空)
   - `expression TEXT NOT NULL`
   - `position INTEGER NOT NULL DEFAULT 0`
   - `enabled INTEGER NOT NULL DEFAULT 1`
   - 约束：`CHECK (target_group_id IS NOT NULL OR builtin_target IS NOT NULL)`
3. 470 条规则、14 个分类（其中 DIRECT 292 条、REJECT 15 条）为一次历史恢复/全新数据库首次初始化的基准，不是现有活动修订的数量约束。已有修订的 0 条或少量规则均合法；工作区读取与重启不得隐式补齐、替换规则。显式恢复默认规则另见 FR-RULE-API-03。
4. 分类关联以非空 `category_id` 为权威，仅 ID 未设置（NULL 或空字符串）时按 `category` 与现有分类同名回退，不以名称覆盖已有 ID。分类改名在同一事务更新所有修订中关联规则的名称，并将旧名称单列关联物化为该稳定 ID；省略 `sort_order` 时保持权重。删除分类在同一事务清空上述规则的分类 ID 与名称、保留规则本体，可能改变匹配优先级；以后创建同名分类不得重新拾取已解除的关联。

### 2. 领域层、仓储层与解析保序 [FR-RULE-DOMAIN-02]
1. `domain.PolicyRule` 扩展 `CategoryID`, `Category`, `Name`, `BuiltinTarget`, `Enabled` 字段；
2. `domain.RuleCategory` 实体支持 CRUD 与排序；
3. `internal/domain/policy.go` `ValidatePolicyRules`：
   - 规则若设置了 `BuiltinTarget`，校验其合法性，不要求存在对应的 `node_groups`；
   - 规则若设置了 `TargetGroupID`，校验其必须在 `groupSet` 中存在；
   - 不对 `MATCH/FINAL` 的顺序、数量或缺失返回硬错误；显式策略校验将提前兜底、重复兜底或非空规则集缺少兜底报告为 `severity: warning`，不计入 `errors`，也不令 `valid` 变为 false；
   - 语法、目标引用、分类/修订范围及权限检查仍可拒绝非法操作。
4. `internal/resolver/graph.go` `resolveRules`：
   - 输入为仓储提供的分类权重 `sort_order ASC` + 组内 `position ASC` + `id ASC` 顺序，分类 ID 优先，只有未设 ID 时才按分类名称关联；
   - 若 `TargetGroupID` 为空且 `BuiltinTarget != ""`，`TargetGroupName` 赋值为 `BuiltinTarget`；
   - 按输入顺序输出全部启用规则，不再按分类标签猜测顺序或强制移动 `MATCH`；预览、校验和导出消费同一顺序，摘要包含顺序变化。

### 3. API 控制面路由与能力支持 [FR-RULE-API-03]
1. 分类管理 API：
   - `GET /api/v1/policies/categories`：按 `sort_order ASC, id ASC` 列出分类，`rule_count` 按活动修订及 FR-RULE-DATA-01 的关联规则统计；
   - `POST /api/v1/policies/categories`：新建分类；
   - `PUT /api/v1/policies/categories/{id}`：修改名称或权重，未提交的权重保持原值；
   - `DELETE /api/v1/policies/categories/{id}`：删除分类但保留规则，改名/删除的保关联语义遵循 FR-RULE-DATA-01；
   - `PUT /api/v1/policies/categories/reorder`：批量重排分类权重。
2. 规则管理 API：
   - `GET /api/v1/policies/rules`：保留现有 `kind`、`revision_id`、`category_id` 查询及返回结构；工作台使用下述完整工作区读，而不是拼接分页或分类请求；
   - `POST /api/v1/policies/rules`：新建内置动作或策略组规则；
   - `PUT /api/v1/policies/rules/{id}` 或别名 `PATCH /api/v1/policies/rules/{id}`：按字段更新，省略字段保持不变。工作台仅发变化字段，未改表达式不回传；历史坏表达式允许单独 `{enabled:false}` 隔离，重新启用时重新校验表达式与目标。提交去向时用稳定 `target_group_id` 或 `builtin_target` 恰一非空目标，不能用组名猜 ID 或静默退回 DIRECT；选择分类用 `category_id`，取消分类可显式提交 `{category_id:'', category:''}`；
   - `DELETE /api/v1/policies/rules/{id}`：删除规则；
   - `PUT /api/v1/policies/rules/reorder`：调整请求修订/分类范围内次序；带工作区版本头时必须包含该完整范围内所有 ID 且各恰一次，不能将筛选结果当成全序；
   - `POST /api/v1/policies/rules/backfill`（`revision_id` 查询参数）：显式替换指定或活动修订的全部规则为默认规则，包含当前视图隐藏项；不作为读取或启动时的补齐操作。
3. 一致工作区读：`GET /api/v1/policies/rules?kind=policy&workspace=true` 在同一个 SQLite 只读事务内读取活动修订、其全量有序规则（含禁用项）及全分类，不分页。保留 `revision_id`、`policy_rules`、`admission_rules`、`total`、`page`、`page_size` 字段，新增 `categories`（分类 View，含活动修订 `rule_count`）及非空 opaque string `workspace_version`。此模式不得指定 `revision_id` 或 `category_id`，否则拒绝 `invalid_rulebook_scope`；没有活动修订时返回空修订 ID、空规则及真实分类快照和有效版本，不创建数据。
4. 并发写保护：新版控制台的规则/分类增改删、两类重排及恢复默认请求均原样携带 `If-Rulebook-Version: <workspace_version>`，不额外添加 JSON 引号。版本覆盖活动修订、完整有序规则和分类事实；存储写事务先取得写入资格，再核对版本、读取及校验目标、应用变更并提交。版本不匹配返回 `409 rulebook_version_conflict`，整笔零写入；任一后续步骤失败整笔回滚，不能靠提交前双 GET 或单进程锁代替 CAS。无此头的既有消费者保留原 API（含原局部重排），但同样进入存储写事务，与新版写及活动修订切换串行协调。冲突保留草稿并显式重读核对；提交结果不明不自动重放，成功但读回失败只重试读取。
5. 原子相对位置：创建、PUT/PATCH 更新支持 `placement: {kind:'end'} | {kind:'before'|'after', reference_id:string}`，与显式 `position`（包括 0）互斥。`end` 为目标分类尾；前/后参照必须是目标分类中已有规则的稳定 ID，按包含隐藏项的完整真实顺序定位。空/失效/自指/跨分类参照或非法形状拒绝，创建/更新与必要位置归整在同一事务完成，不先写规则再由前端第二次重排。分类相同权重可交错，归整保持其他规则的相对次序，不改变「分类权重 → position → ID」的订阅排序定义。
6. 分类 CRUD、规则 CRUD、重排与回填不为 MATCH 顺序执行全量候选硬阻断；风险只在用户主动校验时报告。

### 4. 独立规则工作台前端 [FR-RULE-UI-04]
1. `/#/rules` 按服务端全量工作区顺序筛选再分页，显示真实全局序号、匹配数/总数及可定位、折叠的分类段。搜索名称、表达式、分类名和去向名；分类、类型、去向各自多选并集，跨维交集，状态单选。区分加载、零规则、无匹配、读取失败和旧快照，读取失败不继续写旧数据。
2. 行按匹配条件 → 去向 → 启停阅读。点去向可直接更改，开关只发启用状态。次级操作提供编辑、移动和删除；移动以同分类稳定参照 ID 前后或分类尾定位，展示真实邻居，允许选到筛选外及其他页规则，不重排其他行、无须先清空筛选。
3. 新建和编辑走独立路由。新建默认域名后缀（含子域名）、启用，唯一有效分类筛选时预选该分类；明确选择去向，默认放分类末尾。结构化类型按实际编译器能力提供示例及可用 `no-resolve`；兜底无值，位置不强制。复杂或不能无损拆分的表达式保留原文；去向与表达式独立预览，失效去向不得静默改为 DIRECT。修改只发送变化字段，未改表达式不回传。
4. 分类管理保留新增、改名、上移/下移、删除及关联风险；显式检查保留问题定位。全部恢复默认归危险区，确认时说明替换全量（含隐藏项）、不可撤销和策略组缺失可能转 DIRECT。
5. 控制台所有写操作使用工作区版本条件。冲突保留草稿，显式读取最新内容、核对后再继续；结果未知不自动重放，已确认写入但读回失败仅重试读取。返回恢复筛选、分页、滚动及焦点，反馈新增或修改的行，若不再匹配则解释并提供查看入口。表达式及搜索文字不进入 URL、日志或持久缓存。
6. 中英文、明暗、窄屏、键盘和触控可用，短操作浮层只由顶层处理 Esc，复杂编辑和非空草稿有离开保护。

---

## Non-Functional Requirements

- **数据完整性 (Data Integrity)**：历史恢复夹具验证 470 条规则、14 个分类无遗漏；现有修订按保存的实际数量和内容验证，0 条合法，不以历史基准触发自动补齐；
- **零胶水原则 (Zero Glue)**：不搞临时映射表，`policy_rules` 原生容纳内置目标与策略组目标；
- **编译性能 (Compiler Throughput)**：470 条规则在各类客户端编译器中毫秒级产出（< 15ms），内存零额外开销。


## 当前增量：2026-10-19 节点/探针与策略筛选重做

最新授权、业务决策与 FR-R1..R4 以 [probe-ledger-redesign.md](probe-ledger-redesign.md) 为本规范组成部分。原有规则工作台要求继续有效；本次实施不包含生产发布。

## 当前授权增量：2026-10-20 筛选业务重做、DNS恢复与待复核治理

本轮需求/业务定义/接口与验收以 [filter-dns-redesign.md](filter-dns-redesign.md) FR-S1..S4为组成部分；其对前轮探针时效、普通编辑动线的纠正优先。旧实施/发布状态仅历史；当时“实施验证本地提交、不生产发布”的阶段边界不作为后续开发流程。本项目当前开发提交、云端验证及部署授权以根目录 [AGENTS.md](../../AGENTS.md) 为准：先推送 `dev` 触发云测，不在服务器或其本地 Docker 测试编译，生产部署另按本轮授权。此流程修订不授权自动导入历史DNS。

2026-10-21 实施与验收终态见 [continuation-1346392.md](continuation-1346392.md)，其中“不推送/不生产发布”仅描述旧 run 当时的授权与事实，不约束后续开发提交、云测及另外获授权的部署；旧失败历史保持不变。

## 2026-10-21 DNS数据恢复与策略功能去重

当前用户明确恢复原DNS数据(不回退现编辑器)、删除DNS页内标题横幅，直接处理重复规则/准入冲突。FR-C1..C3、真实证据、模块接口、兼容及验收以 [dns-policy-cleanup-1574174.md](dns-policy-cleanup-1574174.md) 为组成部分；该增量覆盖旧“不导历史DNS”的阶段限制及旧准入DSL要求。保留分流规则、节点启用/风险硬约束、全局filter、动态来源。程序仅开发push/云测/验收，生产DNS写单项已授权，程序上线另确认。

## 2026-10-25 DNS 页面独立重设计

最新用户目标、FR-DU1..DU5、授权与验收以 [dns-ui-redesign.md](dns-ui-redesign.md) 为当前组成部分；本轮允许重新设计编辑体验，但仍不恢复重复页内大标题。旧生产 DNS 写授权不继承，当前仅开发推 dev、云测与隔离验收，无生产部署/配置写入。

## 2026-10-25 整体 Review 整改（当前实施优先）

[review-remediation-20261025.md](review-remediation-20261025.md) 定义 FR-RM1..6、模块契约与场景，是本spec组成部分。旧470恢复为一次历史恢复/全新数据库首次初始化目标，**不是已有revision运行时必须有470条的约束**；0/少量用户规则同样合法，启动不得替换。SC-RM1：已有规则重启内容不变且新库默认初始化保留；SC-RM2：available风险证据必有0..100合法评分；SC-RM3：详情/拓扑/删除失败状态真实、可见、可重试，正常链路不回归。R4留存待用户确认，不自动清理；现有明文存储宪法不改变。当前run pi_run_20261025_165716_739681，旧run验收不继承。
