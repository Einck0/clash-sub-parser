# Technical Plan: Probe Capability

- **Feature Directory**: `specs/003-probe/`
- **Capability Domain**: `probe`
- **Status**: CANDIDATE (Spec Kit Native Architecture)

## 1. Architecture Overview

本能力负责 原生 Mihomo 探针执行引擎、多层级调度周期与观测基线判定。在架构分层中，该领域保持与其他五大能力的高度解耦，通过领域模型与数据库持久化事实进行交互。

## 2. Dependencies & Data Flow

- **数据库表**: 依赖相关数据库契约（详见 `conformance-matrix.md` 精确映射）。
- **内部包**: `internal/application/probe` 编排提交、生产者和调度；`internal/domain` 定义 run、item、observation 及健康口径；`internal/repository/sqlite` 持久化并提供读取。节点读模型与 `web/src/features/nodes`、`web/src/features/probes` 消费对应结果。
- **上游依赖**: 依赖配置与上下文输入，下游提供规范化读取与导出契约。

## 3. Knowns & Unknowns (已知与未知架构事实)

### Knowns（现行合同与源码依据）
- 调度默认每分钟扫描，失败冷却默认 5 分钟。复测资格按配置周期、连接修订和适用的来源策略评估（`periodic.go`）。
- 节点健康为正常、异常、未知三类，只取匹配当前连接修订的有效 baseline（`probe_health.go`）。观测年龄不改变健康。探测活动单独统计（`node_summary.go`）。旧版“1 小时调度周期、24 小时观测时效”不再描述统一合同。
- run、item 与 observation 分别提供整次生命周期、节点 × 类型进度和测量结论。SQLite 和界面按精确身份关联它们。
- 隔离的 Mihomo 探针继续记录具体拨号与传输错误。本轮读取了源码及施工交接，行为是否通过仍待下文验证。

### Unknowns & Retained Blockers（待验证）
- 同 SHA 云测、迁移执行、重放与裁剪、双实例及重启、保存与读取失败、统计分页和浏览器反馈尚待协调器验收。
- 历史 HR-098 的固定 10 分钟时钟已由 FR-PROB-02 替代。高并发排队与公平性按现有有界调度合同检查；本次文档修订不承诺新的插队时限。

## 4. Conformance & Verification Baseline

- **符合度现状**: 详见 `docs/specification/conformance-matrix.md`；
- **历史需求追溯**: 详见 `docs/specification/historical-requirement-register.md`；
- **测试证据原则**: 本迁移计划不虚构新执行的测试，所有历史测试退出码与证据均标明出处与时效性。

## 当前修订（2026-12-01）　合同与验收计划

### Goal and scope

用户指出手动检测反馈中“到底什么是关联检测失败，以及为什么检测成功了但又说检测失败”。本修订把已冻结的 run/item/observation、健康与提交合同写入活规范，覆盖提交到展示的消费链。合同见 [spec 当前修订](spec.md#probe-contract-20261201)，原 FR-PROB-02/04 锚点继续可用。

历史依据保留在原需求条款和下方修订中。此次直接来源为 `tmp/probe-redesign-strategy-charter-20261201.md`、`tmp/probe-redesign-implementation-20261201.md`，以及 README “Workflow and Evidence Feedback” 和中文对应段。施工交接只证明有可审查源码。本计划不把待云测行为列为验证通过。

### Validation matrix

| 合同与依据 | 需要取得的证据 | 证据负责人 / 退出条件 |
|---|---|---|
| run 生命周期、item 进度、observation 结论各自表达范围；`nodeProbeOutcome.ts` 消费精确项 | 同批节点不同结论、连接异常已保存、平台聚合可用但部分受限的 API 与 UI 对照 | 实现 owner / 反馈能定位到本次具体项与原因，并能打开原 run |
| 主观测和后续风险写入分别反馈；`runner.go`、item 的 `result_error` | `observation_save_failed` 和主观测已保存后 `risk_result_save_failed` 的回归、明细读回 | 存储及 runner owner / 保存计数准确，后续失败挂到原项，已保存观测保留 |
| 明细读取及节点结果刷新独立；仓储错误可重试 | 初读失败、旧快照、刷新失败、迟到读取、拒绝新请求后的界面 | 前端及读模型 owner / 范围、任务身份和证据来源清楚，可重读 |
| 三分健康、无年龄 TTL、正交活动和全范围 summary | 当前修订的旧观测、连接改版、无 baseline、统计分页与筛选 | 健康及读模型 owner / 三类之和为全部，活动可重叠，缺失有别于零 |
| 24 小时提交幂等身份独立于历史条数；`submission.go`、SQLite `PruneHistory` | 超过保留条数后的重放与载荷冲突、legacy 空指纹、过窗裁剪 | 提交及仓储 owner / 窗口内保留身份与指纹，语义冲突明确 |
| 原目标与连接快照；`service.go` 的执行准入 | 受理后刷新、重建服务与双实例重放、启动写失败、截止恢复 | service 及 recovery owner / 无原快照返回 `execution_owner_unconfirmed` 和原任务信息，原 owner 不受抢占，失去生产者的任务可收敛 |

本表定义需要检查的行为，尚无本轮通过 verdict。风险情报缓存按 HR-107/108 的 provider、出口身份与 TTL 验证；其 TTL 与健康无关。

### Execution DAG and ownership

协调器冻结合同 → 实现 owner 落盘 → 协调器核对最终差异并安排源码审查 → root 提交并推送 dev → 现有 Actions 云测与镜像 → 同 SHA 隔离 API/浏览器验收 → 独立 review 及适用的 UI critic。

本次策略角色只写 spec/plan 并回读。协调器负责 Git index 和后续合并。实际实现使用同步校验的 `selected/all`、受理时快照、原子 run/items 计划与请求指纹；重启时持久计划并不包含足以恢复连接执行的快照。有原 owner 的任务继续由其执行，缺失本地快照的实例按原身份查询与到期机制处理。

### Test plan and environment preflight

- 本文档包只做来源、锚点、正文与差异检查，不运行测试、构建或迁移。
- 施工交接列出的 `submission_semantics_sqlite_test.go`、`submission_admission_sqlite_test.go`、`probe_item_semantics_test.go`、`probes_replay_sqlite_test.go` 和 `nodeProbeOutcome.test.ts` 等为待执行回归源码。协调器先核实文件与最终提交，再复用 `.github/workflows/ci.yml`。宿主机和本地 Docker 不编译测试 CSP。
- 验收使用对应 SHA 的预构建镜像、隔离数据库和端口；记录 digest 与 OCI revision。API 的 run/items/观测与中英文桌面、移动端反馈互证。

### Approval and authority

协调器接受本次可审查文档，独立 reviewer 核对最终实现及同 SHA 云端 jobs、工件与验收证据。本次包不提交、推送、部署或外发。项目已有 root 经审查推送 dev 的授权，生产部署仍需另行授权。

### Stop/closeout

本次文档完成条件是原冲突条款已修订、现行规则可定位、历史适用范围和证据缺口明确。功能闭合则仍需同 SHA 必需 jobs、镜像验收和独立接受。若这些证据缺失，协调器保留实际未完成工作。

### Out of scope

本次不调整其他模块要求，也不删除风险 TTL 等独立领域规则。真实供应商网络、长时吞吐和用户那一次具体失败尚未验证。

### Open decisions

本文档包没有新增产品选择。云测和运行时验收若揭示实现差异，由协调器依据冻结目标处理。

## 2026-11-06 implementation amendment

[Probe optimization contract](probe-optimization-20261106.md) freezes module boundaries, current baseline-v2 precedence, interfaces, failure handling, concurrency bounds, Antigravity evidence limitations, cloud validation and isolation responsibilities. Execution/queue and platform modules implement in parallel with disjoint write sets; execution module owns runner integration. Existing platform dictionary carries new result without new schema. No setup-plan regeneration is needed or authorized for this existing living feature.

## 2026-11-07 outcome repair amendment

[Probe outcome repair contract](probe-state-20261107.md) supersedes earlier unknown/Antigravity clauses for new observations. Master freezes `abnormal`/`skipped`, single Go aggregate helper, optional evidence scope/source/exit-region fields, ordered selected geo phase, detector complete bounded Gemini2MiB read, honest anonymous Antigravity network-entry availability, UI warnings/filter roundtrip. Domain/execution, platform, and read/UI write sets are disjoint and launch concurrently against this contract; master owns cross-module coordination and dev commit/index. Existing baseline health/publish eligibility remains unchanged. Same-SHA cloud and isolated image acceptance precede independent review and applicable UI critic; no production deployment. Existing specs retained without destructive setup scripts.

## Node ledger and saved-speed continuation — 2026-12-05

The node-list correction preserves the latest successful display qualification during ordinary list/detail/result reads, then fails closed on a real read error, malformed response, explicit connection change or inventory mutation. Speed history uses separate records for the latest attempt and the latest usable positive measurement: read projections return a prior sample with its measured time and a concrete non-current reason, while manual-run identity and current-connection speed filtering remain tied only to their original evidence. No age-based expiration is introduced. SQLite history pruning must retain both the authoritative latest speed attempt and the most recent usable speed sample.

Focused frontend, inventory-projection and SQLite-retention test sources are added for repeated polls, read failure, result identity, revision mismatch, old timestamps, latest failed attempts and speed-filter separation. CSP test/type/build commands are not run on the host; same-SHA cloud verification and isolated runtime/UI observations remain pending with the coordinator.


## Current continuation — 2026-11-07 run175745

See [current continuation contract](continuation-175745.md) for latest precedence: untested node health is unknown, prior probe repair and official/prior-art research retained, and exhausted-rule primary-subscription fallback with explicit safety exclusions. Implementation and same-SHA cloud/review remain unverified until recorded evidence; old checked tasks do not certify this run. No production deployment.
