import { uiText } from '../../locales'
import { formatDNSReason } from './probeDnsEvidence'

export type ProbeKind = 'baseline' | 'geo' | 'streaming' | 'ai' | 'speed' | 'ip_risk'

export type ProbeRunState =
  | 'queued'
  | 'running'
  | 'succeeded'
  | 'failed'
  | 'cancelled'
  | 'expired'

export type ProbeVerdict =
  | 'available'
  | 'abnormal'
  | 'restricted'
  | 'unknown'
  | 'error'
  | 'skipped'
  | 'stale'

export type PlatformSubTier =
  | 'full'
  | 'web'
  | 'app'
  | 'originals'
  | 'banned'
  | 'unlocked'
  | 'soon'
  | 'reachable'

export type RegionSource = 'service' | 'cdn_trace' | 'cdn_target' | string

export type EvidenceScope = 'network_entry' | 'web_region' | 'cdn_trace' | 'anonymous_preflight' | string

export interface PlatformCheck {
  verdict: ProbeVerdict
  executed?: boolean
  failure_stage?: string
  reason?: string
  status_code?: number
  evidence_scope?: EvidenceScope
}

export type RiskNetworkClass = 'residential' | 'datacenter' | 'mobile' | 'business' | 'unknown'
export type RiskAnonymizerTrait = 'proxy' | 'vpn' | 'tor' | 'residential_proxy' | 'hosting' | 'unknown'

export interface PlatformCapability {
  verdict: ProbeVerdict
  latency_ms?: number
  observed_at?: string
  summary?: string
  region?: string
  sub_tier?: PlatformSubTier
  throughput?: number
  risk_score?: string
  network_class?: RiskNetworkClass
  anonymizer_traits?: RiskAnonymizerTrait[]
  executed?: boolean
  failure_stage?: string
  reason?: string
  exit_region?: string
  region_source?: RegionSource
  evidence_scope?: EvidenceScope
  checks?: Record<string, PlatformCheck>
}

export interface PlatformBadge {
  platform: string
  verdict: ProbeVerdict
  label: string
  tone: 'success' | 'warning' | 'error' | 'info'
  region?: string
  subTier?: PlatformSubTier
  tooltip?: string
  throughput?: number
  riskScore?: string
  exitRegion?: string
  regionSource?: string
  evidenceScope?: string
}

export type ProbeItemState = 'pending' | 'queued' | 'running' | 'completed' | 'skipped' | 'failed' | 'cancelled' | 'expired'
export interface ProbeProgress {
  total: number
  pending: number
  queued: number
  running: number
  completed: number
  skipped: number
  failed: number
  cancelled: number
  expired: number
}
export interface ProbeItem {
  id: string
  run_id: string
  node_logical_id: string
  kind: ProbeKind
  connection_revision: number | null
  state: ProbeItemState
  reason: string
  result_error?: string
  observation_reason?: string
  platforms?: Record<string, PlatformCapability>
  created_at: string
  updated_at: string
  queued_at?: string | null
  started_at?: string | null
  finished_at?: string | null
  observation_id?: string | null
  verdict?: ProbeVerdict | null
}

export function probeSourceLabel(source?: string): string {
  switch (source) {
    case 'manual': return uiText('手动检测', 'Manual probe')
    case 'periodic': return uiText('周期巡检', 'Scheduled inspection')
    case 'maintenance': return uiText('维护任务', 'Maintenance')
    default: return uiText('来源未知', 'Unknown source')
  }
}

export interface ProbeRun {
  id: string
  idempotency_key: string
  actor_scope: string
  progress_available?: boolean
  source?: string
  target_node_count?: number
  kinds?: ProbeKind[] | null
  progress?: ProbeProgress | null
  config_revision: string
  state: ProbeRunState
  failure_reason?: string
  execution_note?: string
  deadline_at: string
  created_at: string
  updated_at: string
}

export interface ProbeDNSAttempt {
  source: string
  settings_revision: number
  generation?: string
  node_source?: string
  bootstrap_source?: string
  state: string
}

export interface ProbeDNSLookup {
  stage: string
  method: string
  code: string
  count: number
}

export interface ProbeDNSQueryEvidence {
  stage?: string
  code?: string
  environment?: boolean
  observed?: ProbeDNSLookup[]
}

export interface ProbeSafeDetail {
  dns?: ProbeDNSAttempt
  dns_query?: ProbeDNSQueryEvidence
  elapsed_ms?: number
  configured_timeout_ms?: number
  stage?: string
  code?: string
  core?: string
  transport?: string
  status?: number
  timeout?: number
}

export interface ProbeAttemptEvidence {
  dns?: ProbeDNSAttempt
  dns_query?: ProbeDNSQueryEvidence
  executed: boolean
  failure_stage?: string
  category: string
  reason: string
  raw_verdict: ProbeVerdict
  status?: number
  body_bytes?: number
  config_fingerprint?: string
  config_revision?: string
  profile?: string
  contract_source?: string
  engine?: string
  source?: string
  attempt_id?: string
  reverification_of?: string
  started_at?: string
  finished_at?: string
  budget_limit?: number
  budget_used?: number
  responses?: unknown
}

// This source belongs to one observation, not the probe runner or current provider settings.
export interface RiskSource {
  provider: string
  schema_version: string
}

export function riskSourceLabel(source?: RiskSource | null): string {
  if (!source?.provider?.trim() || !source.schema_version?.trim()) return uiText('未知', 'Unknown')
  if (source.provider === 'scamalytics' && source.schema_version === 'public-v1') {
    return uiText('Scamalytics 公开页', 'Scamalytics public page')
  }
  return source.provider.trim()
}

export interface ProbeObservation {
  id: string
  probe_run_id: string
  node_logical_id: string
  kind: ProbeKind
  verdict: ProbeVerdict
  evidence_digest: string
  observed_at: string
  latency_ms: number
  redacted_summary: string
  connection_revision?: number | null
  region?: string
  sub_tier?: PlatformSubTier
  throughput?: number
  risk_score?: string
  risk_source?: RiskSource
  network_class?: RiskNetworkClass
  anonymizer_traits?: RiskAnonymizerTrait[]
  platforms?: Record<string, PlatformCapability>
  attempt?: ProbeAttemptEvidence
  safe_detail?: ProbeSafeDetail
}

export interface CreateProbeRunInput {
  manual_speed?: boolean
  kinds?: ProbeKind[]
  node_logical_ids?: string[]
  config_revision?: string
  deadline_minutes?: number
}

export interface CreateProbeRunResponse {
  run_id: string
  state: ProbeRunState
  deadline_at: string
}

export const ALL_PROBE_KINDS: Array<{ kind: ProbeKind; label: string; desc: string; emoji: string }> = [
  { kind: 'baseline', label: '连通与延迟', desc: 'TCP、TLS 握手与基础连通性检测', emoji: '⚡' },
  { kind: 'streaming', label: '流媒体解锁', desc: 'Netflix、YouTube 与哔哩哔哩解锁检测', emoji: '🎬' },
  { kind: 'ai', label: 'AI 可用性', desc: 'OpenAI、Gemini 与 Claude 可访问性检测', emoji: '🤖' },
  { kind: 'ip_risk', label: 'IP 风险', desc: 'Scamalytics、IPQS 与 IP-API 风险评分', emoji: '🛡️' },
  { kind: 'geo', label: '落地地区', desc: '出口 IP、ISO 国家/地区代码与 ASN 识别', emoji: '🌍' },
  { kind: 'speed', label: '带宽测速', desc: '延迟与吞吐带宽基准测试', emoji: '🚀' },
]

export function probeKindLabel(kind: ProbeKind | string): string {
  switch (kind) {
    case 'baseline': return uiText('基础连通性', 'Connectivity')
    case 'geo': return uiText('地域与出口 IP', 'Region and exit IP')
    case 'streaming': return uiText('流媒体解锁', 'Streaming access')
    case 'ai': return uiText('AI 服务', 'AI services')
    case 'speed': return uiText('带宽测速', 'Bandwidth test')
    case 'ip_risk': return uiText('IP 风险', 'IP risk')
    default: return kind
  }
}

export function probeKindEmoji(kind: ProbeKind | string): string {
  const found = ALL_PROBE_KINDS.find((k) => k.kind === kind)
  return found?.emoji ?? '🔍'
}

export function probeStateLabel(state: ProbeRunState | ProbeBatchState | string): string {
  switch (state) {
    case 'pending': return uiText('等待准入或前置结果', 'Waiting for admission or prerequisite')
    case 'completed': return uiText('观测已保存', 'Observation saved')
    case 'skipped': return uiText('未执行', 'Not executed')
    case 'queued': return uiText('排队中', 'Queued')
    case 'running': return uiText('运行中', 'Running')
    case 'succeeded': return uiText('已完成', 'Completed')
    case 'failed': return uiText('已失败', 'Failed')
    case 'cancelled': return uiText('已取消', 'Cancelled')
    case 'expired': return uiText('已过期', 'Expired')
    default: return state
  }
}

export function probeVerdictLabel(verdict: ProbeVerdict | string): string {
  switch (verdict) {
    case 'available': return uiText('可用', 'Available')
    case 'abnormal': return uiText('异常', 'Conflicting evidence')
    case 'restricted': return uiText('降级/受限', 'Restricted')
    case 'unknown': return uiText('未知', 'Unknown')
    case 'error': return uiText('检测失败', 'Probe failed')
    case 'skipped': return uiText('未执行', 'Not executed')
    case 'stale': return uiText('已过期', 'Stale')
    default: return verdict
  }
}

export function probeStateTone(state: ProbeRunState): 'primary' | 'success' | 'warning' | 'error' | 'neutral' {
  switch (state) {
    case 'queued':
      return 'warning'
    case 'running':
      return 'primary'
    case 'succeeded':
      return 'success'
    case 'failed':
      return 'error'
    case 'cancelled':
    case 'expired':
    default:
      return 'neutral'
  }
}

export function probeVerdictTone(verdict: ProbeVerdict): 'success' | 'warning' | 'error' | 'info' | 'neutral' {
  switch (verdict) {
    case 'available':
      return 'success'
    case 'abnormal':
      return 'warning'
    case 'restricted':
      return 'warning'
    case 'error':
      return 'error'
    case 'skipped':
      return 'info'
    case 'unknown':
      return 'info'
    case 'stale':
    default:
      return 'neutral'
  }
}

export function formatLatency(ms: number): string {
  if (ms < 0) return '--'
  return `${ms} ms`
}

/** Format speed throughput into reasonable KB/s or MB/s */
export function formatSpeed(kbPerSec?: number | null): string {
  if (kbPerSec == null || kbPerSec < 0 || Number.isNaN(kbPerSec)) return '--'
  if (kbPerSec < 1024) {
    return `${Math.round(kbPerSec)} KB/s`
  }
  const mb = kbPerSec / 1024
  return `${mb.toFixed(1)} MB/s`
}

/** Compute overall group verdict from platform dictionary adhering to frozen domain precedence */
export function computeGroupVerdict(
  platforms?: Record<string, PlatformCapability>
): ProbeVerdict {
  if (!platforms) return 'skipped'
  const values = Object.values(platforms)
  if (values.length === 0) return 'skipped'

  const VALID_VERDICTS = new Set<string>([
    'available',
    'abnormal',
    'restricted',
    'unknown',
    'error',
    'skipped',
    'stale',
  ])

  let hasAbnormal = false
  let hasAvailable = false
  let hasUnknownOrStale = false
  let hasRestricted = false
  let hasError = false
  let skippedCount = 0

  for (const p of values) {
    const v = p?.verdict
    if (!v || !VALID_VERDICTS.has(v)) {
      hasUnknownOrStale = true
      continue
    }

    switch (v) {
      case 'abnormal':
        hasAbnormal = true
        break
      case 'available':
        hasAvailable = true
        break
      case 'unknown':
      case 'stale':
        hasUnknownOrStale = true
        break
      case 'restricted':
        hasRestricted = true
        break
      case 'error':
        hasError = true
        break
      case 'skipped':
        skippedCount++
        break
    }
  }

  if (hasAbnormal) return 'abnormal'
  if (hasAvailable) return 'available'
  if (hasUnknownOrStale) return 'unknown'
  if (hasRestricted) return 'restricted'
  if (hasError) return 'error'
  if (skippedCount === values.length) return 'skipped'
  return 'skipped'
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

/** Normalize raw platform dictionary from snake_case or camelCase */
export function normalizePlatforms(
  raw?: Record<string, any>
): Record<string, PlatformCapability> | undefined {
  if (!raw || typeof raw !== 'object') return undefined
  const result: Record<string, PlatformCapability> = {}
  for (const [k, v] of Object.entries(raw)) {
    if (!v || typeof v !== 'object') continue
    let verdict: ProbeVerdict = 'unknown'
    if (v.verdict && typeof v.verdict === 'string') {
      const normV = v.verdict.toLowerCase().trim() as ProbeVerdict
      if (['available', 'abnormal', 'restricted', 'unknown', 'error', 'skipped', 'stale'].includes(normV)) {
        verdict = normV
      }
    }
    const latency =
      typeof v.latency_ms === 'number'
        ? v.latency_ms
        : typeof v.latencyMs === 'number'
        ? v.latencyMs
        : undefined
    const observedAt = v.observed_at || v.observedAt
    const subTier = v.sub_tier || v.subTier
    const throughput = typeof v.throughput === 'number' ? v.throughput : undefined
    const riskScore =
      v.risk_score != null ? String(v.risk_score) : v.riskScore != null ? String(v.riskScore) : undefined
    const rawRegion = typeof v.region === 'string' ? v.region.trim() : undefined
    const region = rawRegion && rawRegion.toLowerCase() !== 'unknown' ? rawRegion : undefined

    const rawExitRegion =
      typeof v.exit_region === 'string'
        ? v.exit_region.trim()
        : typeof v.exitRegion === 'string'
        ? v.exitRegion.trim()
        : undefined
    const exitRegion = rawExitRegion && rawExitRegion.toLowerCase() !== 'unknown' ? rawExitRegion : undefined

    const rawRegionSource =
      typeof v.region_source === 'string'
        ? v.region_source.trim()
        : typeof v.regionSource === 'string'
        ? v.regionSource.trim()
        : undefined
    const regionSource = rawRegionSource || undefined

    const rawEvidenceScope =
      typeof v.evidence_scope === 'string'
        ? v.evidence_scope.trim()
        : typeof v.evidenceScope === 'string'
        ? v.evidenceScope.trim()
        : undefined
    const evidenceScope = rawEvidenceScope || undefined
    const rawChecks = isRecord(v.checks) ? v.checks : undefined
    const validCheckVerdicts: ProbeVerdict[] = [
      'available', 'abnormal', 'restricted', 'unknown', 'error', 'skipped', 'stale',
    ]
    const checks = rawChecks
      ? Object.entries(rawChecks).reduce<Record<string, PlatformCheck>>((normalized, [checkName, rawCheck]) => {
          if (!isRecord(rawCheck)) return normalized
          const check = rawCheck

          const rawVerdict = typeof check.verdict === 'string' ? check.verdict.toLowerCase().trim() : ''
          const verdict = validCheckVerdicts.find((candidate) => candidate === rawVerdict) ?? 'unknown'
          const statusCode = check.status_code ?? check.statusCode
          const evidenceScope = check.evidence_scope ?? check.evidenceScope

          normalized[checkName] = {
            verdict,
            executed: typeof check.executed === 'boolean' ? check.executed : undefined,
            failure_stage: typeof check.failure_stage === 'string' ? check.failure_stage : undefined,
            reason: typeof check.reason === 'string' ? check.reason : undefined,
            status_code: typeof statusCode === 'number' ? statusCode : undefined,
            evidence_scope: typeof evidenceScope === 'string' ? evidenceScope.trim() || undefined : undefined,
          }
          return normalized
        }, {})
      : undefined

    result[k.toLowerCase()] = {
      verdict,
      latency_ms: latency,
      observed_at: observedAt,
      summary: v.summary,
      region,
      sub_tier: subTier,
      throughput,
      risk_score: riskScore,
      executed: typeof v.executed === 'boolean' ? v.executed : undefined,
      failure_stage: typeof v.failure_stage === 'string' ? v.failure_stage : undefined,
      reason: v.reason,
      exit_region: exitRegion,
      region_source: regionSource,
      evidence_scope: evidenceScope,
      checks,
    }
  }
  return Object.keys(result).length > 0 ? result : undefined
}

function platformScopeLabel(scope?: EvidenceScope): string {
  const labels: Record<string, string> = {
    network_entry: uiText('网站入口连通性', 'Site entry connectivity'),
    web_region: uiText('网页端区域支持', 'Web region support'),
    cdn_trace: uiText('CDN 节点出口', 'CDN exit'),
    anonymous_preflight: uiText('匿名公开入口预检', 'Anonymous public-entry preflight'),
  }
  return scope && Object.hasOwn(labels, scope) ? labels[scope] : ''
}

function platformQueryFailed(platform: string, cap: PlatformCapability): boolean {
  // These checkers also record `banned` for query throttling. Only the typed
  // reason distinguishes a failed lookup from actual service-block evidence.
  return (platform === 'netflix' || platform === 'disney') && cap.verdict === 'restricted'
    && ['rate_limited', 'access_restricted', 'target_rate_limited', 'target_forbidden'].includes(cap.reason ?? '')
}

export function buildPlatformTooltip(platform: string, cap: PlatformCapability): string {
  const name = platform.trim().toLowerCase()
  const parts: string[] = []
  if (name === 'antigravity') {
    const reachable = cap.verdict === 'available' && cap.sub_tier === 'reachable' &&
      cap.evidence_scope === 'network_entry' && cap.reason === 'antigravity_entry_reachable'
    parts.push(reachable ? uiText('官网入口可达', 'Official site entry reachable') : uiText('检测范围：官网入口连通性', 'Scope: official site entry connectivity'))
    parts.push(uiText('个人账号所在国家/地区、年龄(18+)及模型资格未核验（依据官方 FAQ）', 'Account country/region, age (18+), and model eligibility are not verified (official FAQ)'))
  } else if (name === 'claude' && cap.evidence_scope === 'cdn_trace') {
    parts.push(uiText('仅检测出口地区；账号登录和对话权限未核验', 'Exit region only; account login and chat access are not verified'))
  } else if (name === 'gemini') {
    parts.push(uiText('网页端区域支持检测；个人账号登录、年龄及模型权限未核验', 'Web region support only; account login, age, and model permissions are not verified'))
  } else if (name === 'openai') {
    parts.push(uiText('匿名公开入口预检；账号登录、付费模型、Codex 能力及 App 能力未核验；API 鉴权、API 调用和模型推理未检测', 'Anonymous public-entry preflight only; account login, paid models, Codex and App access are unverified; API authentication, API calls and model inference are not tested'))
    if (['full', 'web', 'app'].includes(cap.sub_tier ?? '')) {
      parts.push(uiText('旧版入口分级仅作历史记录，不代表 ChatGPT/API/Codex 能力', 'Legacy entry tiers are historical only and do not establish ChatGPT/API/Codex access'))
    }
    if (cap.sub_tier === 'banned') parts.push(uiText('旧版封禁标签不代表账号封禁', 'Legacy blocked labels do not establish an account ban'))
  } else if (name === 'netflix') {
    if (cap.sub_tier === 'full') parts.push(uiText('Netflix 全量剧集解锁', 'Netflix full catalog observed'))
    if (cap.sub_tier === 'originals') parts.push(uiText('Netflix 仅自制剧', 'Netflix originals only'))
    if (cap.sub_tier === 'banned' && cap.verdict === 'restricted' && !platformQueryFailed(name, cap)) parts.push(uiText('Netflix 已封禁', 'Netflix entry blocked'))
  } else if (name === 'disney') {
    if (cap.sub_tier === 'unlocked') parts.push(uiText('Disney+ 已解锁', 'Disney+ access observed'))
    if (cap.sub_tier === 'soon') parts.push(uiText('Disney+ 尚未开放', 'Disney+ not yet available'))
    if (cap.sub_tier === 'banned' && cap.verdict === 'restricted' && !platformQueryFailed(name, cap)) parts.push(uiText('Disney+ 已封禁', 'Disney+ entry blocked'))
  }

  for (const [key, check] of Object.entries(cap.checks ?? {})) {
    const checkName = key === 'cookie_requirements' ? uiText('合规入口', 'Compliance entry')
      : key === 'chatgpt_web' ? uiText('网页入口', 'Web entry') : uiText('服务检查', 'Service check')
    const checkVerdict = check.verdict === 'available' ? uiText('已确认', 'Confirmed') : probeVerdictLabel(check.verdict)
    const values = [`${checkName}: ${probeFailureLabel(check) || checkVerdict}`]
    if (check.status_code !== undefined && check.status_code > 0) values.push(`HTTP ${check.status_code}`)
    const reason = formatCurrentResultReason(check.reason)
    if (reason) values.push(reason)
    const scope = platformScopeLabel(check.evidence_scope)
    if (scope) values.push(`${uiText('范围', 'Scope')}: ${scope}`)
    parts.push(values.join(' · '))
  }
  const reason = formatCurrentResultReason(cap.reason)
  if (reason && !parts.some((part) => part.includes(reason))) parts.push(reason)
  if (typeof cap.latency_ms === 'number' && Number.isFinite(cap.latency_ms) && cap.latency_ms > 0) {
    parts.push(`${uiText('延迟', 'Latency')}: ${cap.latency_ms} ms`)
  }

  const serviceRegion = cap.region && cap.region.toLowerCase() !== 'unknown' ? cap.region.toUpperCase() : undefined
  const exitRegion = cap.exit_region && cap.exit_region.toLowerCase() !== 'unknown' ? cap.exit_region.toUpperCase() : undefined
  if (serviceRegion) parts.push(`${uiText('服务观测地区', 'Observed service region')}: ${serviceRegion}`)
  if (exitRegion) parts.push(`${uiText('出口参考地区', 'Reference exit region')}: ${exitRegion}`)
  if (serviceRegion && exitRegion && serviceRegion !== exitRegion) {
    parts.push(uiText('地区存在差异，非物理路由绝对证明', 'Regions differ; this is not definitive proof of physical routing'))
  }
  if (cap.region_source) {
    const sourceLabels: Record<string, string> = {
      service: uiText('服务直测', 'Direct service observation'),
      cdn_trace: uiText('CDN 追踪', 'CDN trace'),
      cdn_target: uiText('CDN 目标节点', 'CDN target'),
    }
    if (Object.hasOwn(sourceLabels, cap.region_source)) {
      parts.push(`${uiText('地区来源', 'Region source')}: ${sourceLabels[cap.region_source]}`)
    }
  }
  const scope = platformScopeLabel(cap.evidence_scope)
  if (scope) parts.push(`${uiText('观测范围', 'Scope')}: ${scope}`)
  return parts.join(' · ')
}

/** Format platform status badge adhering to beck-8 and subcheck semantics */
export function formatPlatformBadge(platform: string, cap: PlatformCapability): PlatformBadge {
  const normPlat = platform.trim().toLowerCase()
  const rawRegion = typeof cap.region === 'string' ? cap.region.trim() : undefined
  const region = rawRegion && rawRegion.toLowerCase() !== 'unknown' ? rawRegion : undefined
  const subTier = cap.sub_tier
  const verdict = cap.verdict || 'unknown'
  const isStale = verdict === 'stale'

  let label = ''
  let tone: 'success' | 'warning' | 'error' | 'info' = 'info'
  const tooltip: string | undefined = buildPlatformTooltip(normPlat, cap) || undefined

  switch (normPlat) {
    case 'openai':
      if (isStale) {
        label = 'OpenAI 结果过期'
        tone = 'warning'
      } else if (verdict === 'skipped') {
        label = 'OpenAI 未执行'
        tone = 'info'
      } else if (verdict === 'abnormal') {
        label = 'OpenAI 预检证据冲突'
        tone = 'warning'
      } else if (verdict === 'restricted' && cap.reason === 'rate_limited') {
        label = 'OpenAI 入口限流'
        tone = 'info'
      } else if (verdict === 'restricted') {
        label = 'OpenAI 入口受限'
        tone = 'warning'
      } else if (verdict === 'error') {
        label = 'OpenAI 检测失败'
        tone = 'error'
      } else if (verdict === 'available' && cap.evidence_scope === 'anonymous_preflight') {
        label = 'OpenAI 预检通过'
        tone = 'success'
      } else if (verdict === 'available') {
        label = '旧版探测结果，需重新检测'
        tone = 'info'
      } else if (verdict === 'unknown' && cap.reason === 'partial_preflight') {
        label = 'OpenAI 预检部分证据'
        tone = 'info'
      } else if (verdict === 'unknown' && cap.reason === 'endpoint_reachable_capability_unverified') {
        label = 'OpenAI 入口响应（能力未核验）'
        tone = 'info'
      } else {
        label = 'OpenAI 能力未核验'
        tone = 'info'
      }
      break

    case 'netflix':
      if (subTier === 'banned') {
        label = region ? `NF 封禁 (${region})` : 'NF 封禁'
        tone = 'error'
      } else if (verdict === 'abnormal') {
        label = region ? `NF 异常 (${region})` : 'NF 异常'
        tone = 'warning'
      } else if (verdict === 'skipped') {
        label = 'NF 未执行'
        tone = 'info'
      } else if (subTier === 'full') {
        label = region ? `NF (${region})` : 'NF'
        tone = 'success'
      } else if (subTier === 'originals') {
        label = region ? `NF 仅自制 (${region})` : 'NF 仅自制'
        tone = 'warning'
      } else if (verdict === 'available') {
        label = region ? `NF (${region})` : 'NF'
        tone = 'success'
      } else if (verdict === 'restricted') {
        label = region ? `NF 受限 (${region})` : 'NF 受限'
        tone = 'warning'
      } else if (verdict === 'error') {
        label = region ? `NF 失败 (${region})` : 'NF 失败'
        tone = 'error'
      } else {
        label = region ? `NF (${region})` : 'NF'
        tone = 'info'
      }
      break

    case 'disney':
      if (subTier === 'banned') {
        label = region ? `D+ 封禁 (${region})` : 'D+ 封禁'
        tone = 'error'
      } else if (verdict === 'abnormal') {
        label = region ? `D+ 异常 (${region})` : 'D+ 异常'
        tone = 'warning'
      } else if (verdict === 'skipped') {
        label = 'D+ 未执行'
        tone = 'info'
      } else if (subTier === 'unlocked') {
        label = region ? `D+ (${region})` : 'D+'
        tone = 'success'
      } else if (subTier === 'soon') {
        label = region ? `D+ 尚未开放 (${region})` : 'D+ 尚未开放'
        tone = 'warning'
      } else if (verdict === 'available') {
        label = region ? `D+ (${region})` : 'D+'
        tone = 'success'
      } else if (verdict === 'restricted') {
        label = region ? `D+ 受限 (${region})` : 'D+ 受限'
        tone = 'warning'
      } else if (verdict === 'error') {
        label = region ? `D+ 失败 (${region})` : 'D+ 失败'
        tone = 'error'
      } else {
        label = region ? `D+ (${region})` : 'D+'
        tone = 'info'
      }
      break

    case 'youtube':
      if (subTier === 'banned') {
        label = region ? `YT 封禁 (${region})` : 'YT 封禁'
        tone = 'error'
      } else if (verdict === 'abnormal') {
        label = region ? `YT 异常 (${region})` : 'YT 异常'
        tone = 'warning'
      } else if (verdict === 'skipped') {
        label = 'YT 未执行'
        tone = 'info'
      } else if (verdict === 'available') {
        label = region ? `YT (${region})` : 'YT'
        tone = 'success'
      } else if (verdict === 'restricted') {
        label = region ? `YT 受限 (${region})` : 'YT 受限'
        tone = 'warning'
      } else if (verdict === 'error') {
        label = region ? `YT 失败 (${region})` : 'YT 失败'
        tone = 'error'
      } else {
        label = region ? `YT (${region})` : 'YT'
        tone = 'info'
      }
      break

    case 'claude':
      if (subTier === 'banned') {
        label = region ? `Claude 封禁 (${region})` : 'Claude 封禁'
        tone = 'error'
      } else if (verdict === 'abnormal') {
        label = region ? `Claude 异常 (${region})` : 'Claude 异常'
        tone = 'warning'
      } else if (verdict === 'skipped') {
        label = 'Claude 未执行'
        tone = 'info'
      } else if (verdict === 'available') {
        label = region ? `Claude (${region})` : 'Claude'
        tone = 'success'
      } else if (verdict === 'restricted') {
        label = region ? `Claude 受限 (${region})` : 'Claude 受限'
        tone = 'warning'
      } else if (verdict === 'error') {
        label = region ? `Claude 失败 (${region})` : 'Claude 失败'
        tone = 'error'
      } else {
        label = region ? `Claude (${region})` : 'Claude'
        tone = 'info'
      }
      break

    case 'gemini':
      if (subTier === 'banned') {
        label = region ? `Gemini 封禁 (${region})` : 'Gemini 封禁'
        tone = 'error'
      } else if (verdict === 'abnormal') {
        label = region ? `Gemini 异常 (${region})` : 'Gemini 异常'
        tone = 'warning'
      } else if (verdict === 'skipped') {
        label = 'Gemini 未执行'
        tone = 'info'
      } else if (verdict === 'available') {
        label = region ? `Gemini (${region})` : 'Gemini'
        tone = 'success'
      } else if (verdict === 'restricted') {
        label = region ? `Gemini 受限 (${region})` : 'Gemini 受限'
        tone = 'warning'
      } else if (verdict === 'error') {
        label = region ? `Gemini 失败 (${region})` : 'Gemini 失败'
        tone = 'error'
      } else {
        label = region ? `Gemini (${region})` : 'Gemini'
        tone = 'info'
      }
      break

    case 'antigravity':
      if (subTier === 'banned') {
        label = region ? `Antigravity 封禁 (${region})` : 'Antigravity 封禁'
        tone = 'error'
      } else if (verdict === 'abnormal') {
        label = region ? `Antigravity 异常 (${region})` : 'Antigravity 异常'
        tone = 'warning'
      } else if (verdict === 'skipped') {
        label = 'Antigravity 未执行'
        tone = 'info'
      } else if (verdict === 'available') {
        label = region ? `Antigravity 入口可达 (${region})` : 'Antigravity 入口可达'
        tone = 'success'
      } else if (verdict === 'restricted') {
        label = region ? `Antigravity 受限 (${region})` : 'Antigravity 受限'
        tone = 'warning'
      } else if (verdict === 'error') {
        label = region ? `Antigravity 失败 (${region})` : 'Antigravity 失败'
        tone = 'error'
      } else {
        label = region ? `Antigravity (${region})` : 'Antigravity'
        tone = 'info'
      }
      break

    default: {
      const platName = platform.toUpperCase()
      if (subTier === 'banned') {
        label = region ? `${platName} 封禁 (${region})` : `${platName} 封禁`
        tone = 'error'
      } else if (verdict === 'abnormal') {
        label = region ? `${platName} 异常 (${region})` : `${platName} 异常`
        tone = 'warning'
      } else if (verdict === 'skipped') {
        label = `${platName} 未执行`
        tone = 'info'
      } else if (verdict === 'available') {
        label = region ? `${platName} (${region})` : platName
        tone = 'success'
      } else if (verdict === 'restricted') {
        label = region ? `${platName} 受限 (${region})` : `${platName} 受限`
        tone = 'warning'
      } else if (verdict === 'error') {
        label = region ? `${platName} 失败 (${region})` : `${platName} 失败`
        tone = 'error'
      } else {
        label = region ? `${platName} (${region})` : platName
        tone = 'info'
      }
      break
    }
  }

  const openAILabels: Record<string, string> = {
    'OpenAI 结果过期': 'OpenAI results stale',
    'OpenAI 未执行': 'OpenAI not executed',
    'OpenAI 预检证据冲突': 'OpenAI preflight evidence conflicts',
    'OpenAI 入口限流': 'OpenAI entry rate limited',
    'OpenAI 入口受限': 'OpenAI entry restricted',
    'OpenAI 检测失败': 'OpenAI probe failed',
    'OpenAI 预检通过': 'OpenAI preflight passed',
    '旧版探测结果，需重新检测': 'Legacy probe result; test again',
    'OpenAI 预检部分证据': 'OpenAI partial preflight evidence',
    'OpenAI 入口响应（能力未核验）': 'OpenAI entry responded (capability unverified)',
    'OpenAI 能力未核验': 'OpenAI capability unverified',
  }
  if (normPlat === 'openai') {
    label = uiText(label, openAILabels[label] ?? label)
  } else {
    const name = ({ netflix: 'NF', disney: 'D+', youtube: 'YT', claude: 'Claude', gemini: 'Gemini', antigravity: 'Antigravity' } as Record<string, string>)[normPlat] ?? platform.toUpperCase()
    let status = ''
    if (subTier === 'banned') status = 'blocked'
    else if (verdict === 'abnormal') status = 'conflicting evidence'
    else if (verdict === 'skipped') status = 'not executed'
    else if (normPlat === 'netflix' && subTier === 'originals') status = 'originals only'
    else if (normPlat === 'disney' && subTier === 'soon') status = 'not yet available'
    else if (verdict === 'restricted') status = 'restricted'
    else if (verdict === 'error') status = 'failed'
    else if (normPlat === 'antigravity' && verdict === 'available') status = 'entry reachable'
    label = uiText(label, `${name}${status ? ` ${status}` : ''}${region ? ` (${region})` : ''}`)
  }

  // Stale handling: append status and set tone to warning
  if (isStale) {
    label = `${label} · ${uiText('已过期', 'Stale')}`
    tone = 'warning'
  }

  // Non-available states must never be success/green
  if (
    (verdict === 'unknown' ||
      verdict === 'error' ||
      verdict === 'abnormal' ||
      verdict === 'restricted' ||
      verdict === 'skipped') &&
    tone === 'success'
  ) {
    tone = verdict === 'abnormal' || verdict === 'restricted' ? 'warning' : verdict === 'error' ? 'error' : 'info'
  }

  const failure = probeFailureLabel(cap, platformQueryFailed(normPlat, cap))
  if (failure) {
    label = `${platform.toUpperCase()}: ${failure}`
    tone = 'error'
  }
  const failedChecks = Object.values(cap.checks ?? {}).map(check => probeFailureLabel(check)).filter(Boolean)
  if (!failure && failedChecks.length) label += ` · ${failedChecks.join(' · ')}`

  return {
    platform: normPlat,
    verdict,
    label,
    tone,
    region,
    subTier,
    tooltip,
    throughput: cap.throughput,
    riskScore: cap.risk_score,
  }
}

/** Returns semantic latency class for styling */
export function latencyTone(ms: number | null | undefined): 'success' | 'warning' | 'error' | 'neutral' {
  if (ms == null || ms < 0) return 'neutral'
  if (ms < 100) return 'success'
  if (ms <= 250) return 'warning'
  return 'error'
}

/** Human-readable latency label */
export function latencyLabel(ms: number | null | undefined): string {
  if (ms == null || ms < 0) return '未测速'
  if (ms === 0) return '0 ms'
  return `${ms} ms`
}

export interface ProbeSchedule {
  enabled: boolean
  kind_intervals_seconds: Record<ProbeKind, number>
  kinds: ProbeKind[]
  next_due_at?: string | null
  generation: number
  updated_at: string
}

export type ProbeBatchState = 'pending' | 'running' | 'succeeded' | 'failed' | 'cancelled' | 'expired'

export interface ProbeBatchCounts {
  total_nodes: number
  dispatched_runs: number
  completed_runs: number
  skipped_nodes: number
}

export interface ProbeBatch {
  id: string
  window_at: string
  generation: number
  owner: string
  lease_until?: string | null
  state: ProbeBatchState
  run_ids: string[]
  counts: ProbeBatchCounts
  redacted_error?: string
  created_at: string
  updated_at: string
}

export function probeBatchStateTone(state: ProbeBatchState): 'info' | 'success' | 'warning' | 'error' {
  switch (state) {
    case 'pending':
      return 'warning'
    case 'running':
      return 'info'
    case 'succeeded':
      return 'success'
    case 'failed':
      return 'error'
    case 'cancelled':
    case 'expired':
    default:
      return 'info'
  }
}

export interface ProbePoolStatus {
  unit?: 'node_lifecycle'
  observed_at?: string
  active_task_count?: number
  queued_task_count?: number
  callback_count?: number
  worker_limit?: number
  per_run_limit?: number
  queue_limit?: number
  closed?: boolean
  tasks?: Array<{ item_id: string; run_id: string; node_logical_id: string; selected_kinds: ProbeKind[]; state: 'queued' | 'running' }>
  draining_run_ids?: string[]
  queue_nodes_count: number
  probing_count: number
  queued_waiting_count: number
  untested_count: number
  undetermined_count: number
  total_count: number
  unavailable_count: number
  available_count: number
  healthy_count: number
  degraded_count: number
  probing_node_ids: string[]
  queued_node_ids: string[]
  updated_at: string
  batch_id?: string
  batch_state?: ProbeBatchState
  dispatched_runs?: number
  scheduled_nodes?: number
  scheduled_tasks?: number
  skipped_nodes?: number
  no_due_tasks?: boolean
  run_ids?: string[]
  inventory_total?: number
  candidate_total?: number
  scope?: string
}

export type ScheduleTriggerResult = ProbePoolStatus

export function generateIdempotencyKey(): string {
  const entropy = Math.random().toString(36).slice(2, 10)
  return `probe-run-${Date.now().toString(36)}-${entropy}`
}

/** Human-readable interval label */
export function intervalLabel(seconds: number): string {
  if (seconds < 60) return `${seconds} 秒`
  const mins = Math.round(seconds / 60)
  if (mins < 60) return `每 ${mins} 分钟`
  const hrs = Math.round(mins / 60)
  if (hrs < 24) return `每 ${hrs} 小时`
  const days = Math.round(hrs / 24)
  return `每 ${days} 天`
}

/** Parse redacted_summary key=value into structured object */
export interface ParsedSummary {
  profile?: string
  version?: string
  verdict?: string
  reason?: string
  reasonLabel: string
  statusCode?: number
  latencyMs?: number
  error?: string
  raw: string
}

const REASON_LABELS: Record<string, string> = {
  response_body_too_large: '响应体积超出安全上限',
  unexpected_redirect: '响应发生未预期重定向',
  status_mismatch: '响应状态不符合预期',
  challenge_or_login: '查询触发验证或需要登录',
  positive_markers_missing: '响应未包含有效检测标记',
  trace_loc_missing: '响应中缺少有效地区字段',
  disney_marker_missing: '响应中缺少有效 Disney+ 检测标记',
  main_page_req_failed: '主页面请求失败',
  exit_identity_validation_failed: '出口身份核验失败',
  identity_consensus_conflict: '出口识别响应不一致',
  target_forbidden: '查询被拒绝',
  target_rate_limited: '查询被限流',
  identity_request_invalid: '出口识别请求构建失败',
  identity_http_error: '出口识别响应状态不符合预期',
  identity_response_invalid: '出口识别响应读取失败或内容无效',
  invalid_exit_identity: '未取得有效出口身份',
  risk_candidate_unverified: '评分响应未能核验',
  risk_candidate_invalid: '评分响应解析或核验失败',
  risk_response_too_large: '评分响应超出安全上限',
  risk_budget_storage_failed: '评分请求预算保存失败',
  risk_request_budget_exhausted: '评分请求预算耗尽，未执行',
  contract_matched: '协议握手与响应校验通过',
  region_mismatch: '服务观测地区与出口参考地区不一致（地区异常）',
  support_unverified: '地区支持状态待核验（未在已知官方支持列表确认）',
  antigravity_entry_reachable: '官网入口可达（个人账号及模型资格未核验）',
  not_executed: '未执行出站探测',
  no_platforms_selected: '未选择探测平台',
  evidence_inconclusive: '探测证据不足 / 结果未确定',
  partial_or_abnormal: '存在部分或异常观测结果',
  detection_failed: '响应未通过检测规则',
  execution_start_failed: '检测请求已受理，但启动状态保存失败；请查看这次任务后再决定是否重试',
  execution_failed: '检测服务执行出错；未完成项目没有新观测',
  observation_save_failed: '检测观测保存失败；本项结果未保存',
  risk_result_save_failed: '观测已保存，但风险汇总保存失败',
  risk_score_unavailable: '已取得出口类型，风险分数未知',
  risk_identity_mismatch: '查询结果与当前出口不符，风险分数未知',
  risk_provider_scored: '已取得当前出口风险分数',
  risk_provider_not_configured: 'IP 风险未执行：尚未配置风险服务，风险结论未知',
  risk_provider_disabled: 'IP 风险未执行：风险服务已禁用，风险结论未知',
  risk_provider_configuration_invalid: 'IP 风险未执行：风险服务配置无效，风险结论未知',
  risk_provider_adapter_unavailable: 'IP 风险未执行：风险查询适配器未就绪，风险结论未知',
  risk_provider_settings_read_failed: 'IP 风险未执行：读取风险服务配置失败，本次任务执行异常',
  execution_owner_unconfirmed: '当前服务实例无法启动原计划；其他实例可能仍在执行，请查看本次检测及截止时间',
  run_failed: '整次任务执行异常，本项未完成；已有观测保留',
  dependency_skipped: '连通性检测未通过，本项未执行',
  not_scheduled: '本次未调度执行，没有新观测',
  deadline_exceeded: '超过本次任务截止时间，本项未完成',
  deduplicated: '同节点同项目已有检测，本次未重复执行；不代表已有任务的结果',
  preempted: '被后来的检测替代，本项未完成',
  rate_limited: '触发请求频度限制 (429)',
  overflow: '响应体积超出探测安全上限',
  cancelled: '探测任务已取消',
  budget_not_executed: '超出运行预算未执行',
  skipped: '跳过执行',
  control_skip: '控制跳过',
  unsafe_tls_rejected: '安全策略拒绝：禁用跳过证书校验 (skip_cert_verify)',
  unsafe_option_rejected: '安全策略拒绝：包含不安全传输或协议选项',
  private_target_rejected: '安全策略拒绝：私有或保留目标地址',
  target_unresolvable: '节点入口域名无法解析为公网 IP',
  credentials_unavailable: '探针凭据或必要连接参数缺失（未执行出站检测）',
  probe_dialing_not_configured: '探针拨号服务未配置',
  client_build_failed: '探针客户端构建失败（协议参数暂不兼容，未执行出站检测）',
  request_build_failed: '探测请求构建失败',
  node_connect_failed: '节点连接或代理握手失败（已证实不可达）',
  connection_refused: '连接被拒绝',
  connection_reset: '连接被对端重置',
  tls_certificate_error: 'TLS 证书核验失败',
  transport_error: '网络连接或握手异常（阶段未确权，待核验）',
  timeout: '探测连接或响应超时',
  dial_timeout: '连接超时',
  dns_error: 'DNS 解析失败',
  dns_resolution_failed: 'DNS 解析失败',
  tls_handshake_failed: 'TLS 握手失败',
  access_restricted: '目标服务访问受限 / 触发验证',
  missing_exit_identity: '未能识别出口 IP 身份',
  speed_opt_in_required: '带宽测速需要显式勾选',
  speed_budget_exceeded: '超出单次测速流量上限',
  unexpected_status: '探测响应状态码不符合预期',
  contract_drift: '探测响应内容不符合契约',
  endpoint_reachable_capability_unverified: '入口有响应，但服务能力未核验',
}

const EN_REASON_LABELS: Record<string, string> = {
  response_body_too_large: 'Response exceeds the safety limit',
  unexpected_redirect: 'Unexpected response redirect',
  status_mismatch: 'Unexpected response status',
  challenge_or_login: 'Query requires verification or login',
  positive_markers_missing: 'Response has no valid detection marker',
  trace_loc_missing: 'Response has no valid region field',
  disney_marker_missing: 'Response has no valid Disney+ detection marker',
  main_page_req_failed: 'Main page request failed',
  exit_identity_validation_failed: 'Exit identity validation failed',
  identity_consensus_conflict: 'Exit identity responses conflict',
  target_forbidden: 'Query refused',
  target_rate_limited: 'Query rate limited',
  identity_request_invalid: 'Exit identity request could not be created',
  identity_http_error: 'Unexpected exit identity response status',
  identity_response_invalid: 'Exit identity response could not be read or validated',
  invalid_exit_identity: 'No valid exit identity obtained',
  risk_candidate_unverified: 'Score response could not be verified',
  risk_candidate_invalid: 'Score response parsing or validation failed',
  risk_response_too_large: 'Score response exceeds the safety limit',
  risk_budget_storage_failed: 'Score request budget could not be saved',
  risk_request_budget_exhausted: 'Score request budget exhausted; not executed',
  contract_matched: 'Protocol handshake and response verified',
  region_mismatch: 'Observed service region differs from the reference exit region',
  support_unverified: 'Region support not verified against the known official list',
  antigravity_entry_reachable: 'Official site entry reachable; account and model eligibility unverified',
  not_executed: 'No outbound probe executed',
  no_platforms_selected: 'No probe platforms selected',
  evidence_inconclusive: 'Insufficient or inconclusive evidence',
  partial_or_abnormal: 'Partial or conflicting observations',
  detection_failed: 'Response did not pass detection rules',
  execution_start_failed: 'The probe was accepted, but its start state could not be saved. Inspect this run before retrying',
  execution_failed: 'Probe service execution error; unfinished items have no new observation',
  observation_save_failed: 'Observation could not be saved; this item has no saved result',
  risk_result_save_failed: 'Observation saved, but the risk summary could not be saved',
  risk_score_unavailable: 'Exit type found; risk score unknown',
  risk_identity_mismatch: 'Result does not match the current exit; risk score unknown',
  risk_provider_scored: 'Risk score obtained for the current exit',
  risk_provider_not_configured: 'IP risk not executed: provider is not configured; risk is unknown',
  risk_provider_disabled: 'IP risk not executed: provider is disabled; risk is unknown',
  risk_provider_configuration_invalid: 'IP risk not executed: provider configuration is invalid; risk is unknown',
  risk_provider_adapter_unavailable: 'IP risk not executed: provider query adapter is not ready; risk is unknown',
  risk_provider_settings_read_failed: 'IP risk not executed: provider settings could not be read; run execution failed',
  execution_owner_unconfirmed: 'This instance cannot launch the accepted plan; another instance may still be executing it. Inspect this run and its deadline',
  run_failed: 'Run execution error left this item unfinished; saved observations remain',
  dependency_skipped: 'Connectivity prerequisite did not pass; this item was not executed',
  not_scheduled: 'Not scheduled in this run; no new observation',
  deadline_exceeded: 'Run deadline reached; this item was left unfinished',
  deduplicated: 'The same node and kind already has a probe; this item was not executed and does not inherit its result',
  preempted: 'Replaced by a later probe; this item was left unfinished',
  rate_limited: 'Rate limited (429)',
  overflow: 'Response exceeds the probe safety limit',
  cancelled: 'Probe run cancelled',
  budget_not_executed: 'Not executed: run budget exceeded',
  skipped: 'Execution skipped',
  control_skip: 'Skipped by control policy',
  unsafe_tls_rejected: 'Security policy rejected skip_cert_verify',
  unsafe_option_rejected: 'Security policy rejected unsafe transport or protocol options',
  private_target_rejected: 'Security policy rejected a private or reserved target address',
  target_unresolvable: 'Node entry domain could not resolve to a public IP',
  credentials_unavailable: 'Missing probe credentials or connection parameters; no outbound attempt',
  probe_dialing_not_configured: 'Probe dialing service is not configured',
  client_build_failed: 'Probe client could not be created; no outbound attempt',
  request_build_failed: 'Could not construct the probe request',
  node_connect_failed: 'Node connection or proxy handshake failed; confirmed unreachable',
  connection_refused: 'Connection refused',
  connection_reset: 'Connection reset by peer',
  tls_certificate_error: 'TLS certificate verification failed',
  transport_error: 'Connection or handshake error; failure stage unverified',
  timeout: 'Probe connection or response timed out',
  dial_timeout: 'Connection timed out',
  dns_error: 'DNS resolution failed',
  dns_resolution_failed: 'DNS resolution failed',
  tls_handshake_failed: 'TLS handshake failed',
  access_restricted: 'Service access restricted or verification required',
  missing_exit_identity: 'Exit IP identity could not be established',
  speed_opt_in_required: 'Bandwidth testing requires explicit opt-in',
  speed_budget_exceeded: 'Per-test bandwidth budget exceeded',
  unexpected_status: 'Unexpected probe response status',
  contract_drift: 'Response content does not match the probe contract',
  endpoint_reachable_capability_unverified: 'Entry responded; service capability unverified',
}

const POLICY_OR_CONFIG_BLOCKED_REASONS = new Set<string>([
  'unsafe_tls_rejected',
  'unsafe_option_rejected',
  'private_target_rejected',
  'credentials_unavailable',
  'probe_dialing_not_configured',
  'client_build_failed',
  'request_build_failed',
])

export function isPolicyOrConfigBlockedReason(reason?: string): boolean {
  if (!reason) return false
  return POLICY_OR_CONFIG_BLOCKED_REASONS.has(reason.trim())
}

export interface ProbeResultEvidence {
  verdict?: string
  executed?: boolean
  failure_stage?: string
  reason?: string
}

const KNOWN_FAILURE_REASONS = new Set([
  'transport_error', 'timeout', 'dial_timeout', 'dns_error', 'dns_resolution_failed',
  'tls_handshake_failed', 'tls_certificate_error', 'connection_refused', 'connection_reset',
  'unexpected_status', 'contract_drift', 'detection_failed', 'overflow',
  'response_body_too_large', 'unexpected_redirect', 'status_mismatch', 'positive_markers_missing',
  'trace_loc_missing', 'disney_marker_missing', 'main_page_req_failed', 'exit_identity_validation_failed',
  'identity_request_invalid', 'identity_http_error', 'identity_response_invalid',
  'invalid_exit_identity', 'risk_candidate_invalid', 'risk_candidate_unverified',
  'risk_response_too_large', 'risk_budget_storage_failed', 'request_build_failed',
  'dns_lookup_timeout', 'dns_egress_denied', 'node_dns_no_address', 'node_dns_lookup_failed',
  'ech_lookup_failed', 'bootstrap_lookup_failed', 'dns_initialization_failed', 'dns_environment_failed',
  'dns_role_unavailable', 'outbound_dial_failed', 'ipc_listen_failed', 'session_admission_failed',
  'node_build_failed', 'worker_dial_failed', 'worker_reply_invalid',
  'client_build_failed', 'node_connect_failed', 'target_unresolvable',
])

const CONTROL_REASONS = new Set(['cancelled', 'budget_not_executed', 'risk_request_budget_exhausted', 'dependency_skipped', 'not_scheduled', 'not_executed', 'no_platforms_selected', 'speed_opt_in_required', 'deduplicated', 'preempted'])

export function probeControlLabel(detail?: ProbeResultEvidence | null): string {
  if (!detail || (!CONTROL_REASONS.has(detail.reason ?? '') && !(detail.reason === 'deadline_exceeded' && detail.executed === false))) return ''
  return `${uiText('未执行', 'Not run')} · ${formatCurrentResultReason(detail.reason) || uiText('未记录具体原因', 'Specific reason not recorded')}`
}

export function probeResultFailed(detail?: ProbeResultEvidence | null, query = false): boolean {
  if (!detail || detail.verdict === 'skipped' || detail.verdict === 'stale' || probeControlLabel(detail)) return false
  if (detail.verdict === 'error' || (query && detail.verdict === 'restricted')) return true
  // Old rows retain their verdict; only a recorded executed failure can qualify
  // an unknown result. Unknown eligibility/type-only outcomes are not failures.
  return detail.verdict === 'unknown' && detail.executed === true && KNOWN_FAILURE_REASONS.has(detail.reason ?? '')
}

export function probeFailureLabel(detail?: ProbeResultEvidence | null, query = false): string {
  if (!probeResultFailed(detail, query)) return ''
  let reason = detail?.reason === 'access_restricted' && query
    ? uiText('查询被拒绝', 'Query refused')
    : detail?.reason === 'rate_limited' && query
      ? uiText('查询被限流', 'Query rate limited')
      : formatCurrentResultReason(detail?.reason) || uiText('未记录具体原因', 'Specific reason not recorded')
  if (detail?.failure_stage === 'risk_identity') reason = `${uiText('出口识别', 'Exit identity')}: ${reason}`
  if (detail?.failure_stage === 'risk_score') reason = `${uiText('评分查询', 'Score query')}: ${reason}`
  return `${uiText('检测失败', 'Probe failed')} · ${reason}`
}

export function formatCurrentResultReason(reason?: string): string {
  if (!reason) return ''
  if (reason === 'unsafe_tls_rejected') {
    return uiText('节点关闭了证书校验，未执行检测', 'Certificate verification is disabled; the node was not checked')
  }
  const dnsReason = formatDNSReason(reason)
  if (dnsReason) return dnsReason
  if (!Object.hasOwn(REASON_LABELS, reason)) return ''
  return uiText(REASON_LABELS[reason], EN_REASON_LABELS[reason])
}

export function formatObservationReasonLabel(reason?: string): string {
  if (!reason) return ''
  return formatDNSReason(reason) ?? uiText(REASON_LABELS[reason] || reason, EN_REASON_LABELS[reason] || reason)
}

// Run diagnostics identify a fault somewhere in the request, not the selected
// item or every item. Keep the run producer's codes separate from item labels;
// an unknown code stays visible rather than inheriting item-scoped claims.
const RUN_REASON_LABELS: Record<string, [string, string]> = {
  execution_start_failed: [REASON_LABELS.execution_start_failed!, EN_REASON_LABELS.execution_start_failed!],
  execution_owner_unconfirmed: [REASON_LABELS.execution_owner_unconfirmed!, EN_REASON_LABELS.execution_owner_unconfirmed!],
  execution_failed: [
    '本次任务执行出错；请查看执行项确认各项进度与已保存观测',
    'This run encountered an execution error; inspect execution items for progress and saved observations',
  ],
  observation_save_failed: [
    '本次任务中有检测观测保存失败；请查看执行项定位未保存的结果',
    'An observation in this run could not be saved; inspect execution items to locate the unsaved result',
  ],
  risk_result_save_failed: [
    '本次任务中有风险汇总保存失败，其来源观测已保存；请查看执行项定位受影响的结果',
    'A risk summary in this run could not be saved; its source observation remains saved. Inspect execution items for the affected result',
  ],
  risk_provider_settings_read_failed: [
    '本次任务读取风险服务配置失败；请查看执行项确认受影响的风险检测及其他结果',
    'Risk provider settings could not be read in this run; inspect execution items for affected risk checks and other results',
  ],
  probe_dialing_not_configured: [
    '本次任务遇到探针拨号服务未配置；请查看执行项定位受影响的检测',
    'This run encountered an unconfigured probe dialing service; inspect execution items for affected checks',
  ],
  credentials_unavailable: [
    '本次任务遇到探针凭据或必要连接参数缺失；请查看执行项定位受影响的检测',
    'This run encountered missing probe credentials or connection parameters; inspect execution items for affected checks',
  ],
  client_build_failed: [
    '本次任务中有探针客户端构建失败；请查看执行项定位受影响的检测',
    'A probe client in this run could not be created; inspect execution items for affected checks',
  ],
}

export function formatProbeRunReasonLabel(reason?: string): string {
  if (!reason) return ''
  const labels = Object.hasOwn(RUN_REASON_LABELS, reason) ? RUN_REASON_LABELS[reason] : undefined
  return labels ? uiText(labels[0], labels[1]) : reason
}

export function formatAttemptCategory(category?: string): string {
  if (!category) return ''
  const catMap: Record<string, string> = {
    control_skip: uiText('控制跳过', 'Control skip'),
    budget_exceeded: uiText('超出预算', 'Budget exceeded'),
    policy_rejected: uiText('策略拒绝', 'Policy rejected'),
    prerequisite_not_met: uiText('前置条件未满足', 'Prerequisite not met'),
    network_error: uiText('网络故障', 'Network error'),
    environment: uiText('探针环境故障', 'Probe environment failure'),
    protocol_error: uiText('协议错误', 'Protocol error'),
    detection_failed: uiText('检测失败', 'Probe failed'),
    contract_mismatch: uiText('契约不符', 'Contract mismatch'),
  }
  return catMap[category] || category
}

export function formatAttemptReason(reason?: string): string {
  return formatObservationReasonLabel(reason)
}

export function parseRedactedSummary(summary: string): ParsedSummary {
  const result: ParsedSummary = { reasonLabel: '', raw: summary }
  if (!summary) return result
  const pairs = summary.match(/(\w+)=(\S+)/g) || []
  for (const pair of pairs) {
    const eqIdx = pair.indexOf('=')
    const key = pair.substring(0, eqIdx)
    const val = pair.substring(eqIdx + 1)
    switch (key) {
      case 'profile':
        result.profile = val
        break
      case 'version':
        result.version = val
        break
      case 'verdict':
        result.verdict = val
        break
      case 'reason':
        result.reason = val
        result.reasonLabel = formatObservationReasonLabel(val)
        break
      case 'status':
        result.statusCode = parseInt(val, 10) || undefined
        break
      case 'latency_ms':
        result.latencyMs = parseInt(val, 10) || undefined
        break
      case 'error':
        result.error = val
        break
    }
  }
  if (!result.reasonLabel && result.reason) {
    result.reasonLabel = result.reason
  }
  return result
}

/** Format relative time from ISO string */
export function formatRelativeTime(iso: string | null | undefined): string {
  if (!iso) return uiText('未检测', 'Not probed')
  try {
    const d = new Date(iso)
    const now = Date.now()
    const diffMs = now - d.getTime()
    if (diffMs < 0) return uiText('即将', 'Soon')
    if (diffMs < 60_000) return uiText('刚刚', 'Just now')
    const mins = Math.floor(diffMs / 60_000)
    if (mins < 60) return uiText(`${mins} 分钟前`, `${mins} min ago`)
    const hrs = Math.floor(mins / 60)
    if (hrs < 24) return uiText(`${hrs} 小时前`, `${hrs} h ago`)
    const days = Math.floor(hrs / 24)
    return uiText(`${days} 天前`, `${days} d ago`)
  } catch {
    return iso
  }
}

export const SCHEDULE_PRESETS = [
  { label: '每 15 分钟', seconds: 900 },
  { label: '每 30 分钟', seconds: 1800 },
  { label: '每 1 小时', seconds: 3600 },
  { label: '每 6 小时', seconds: 21600 },
  { label: '每 12 小时', seconds: 43200 },
  { label: '每 24 小时', seconds: 86400 },
]
