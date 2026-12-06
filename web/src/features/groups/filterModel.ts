export const FILTER_FIELDS = ['health_status', 'ip_risk_band', 'ip_risk_score', 'exit_region', 'platform_verdict', 'display_name', 'protocol', 'source_subscription_ids', 'probe_verdict', 'probe_latency_ms'] as const
export type FilterField = typeof FILTER_FIELDS[number]
export type FilterOp = 'contains' | 'not_contains' | 'regex' | 'not_regex' | 'equals' | 'not_equals' | 'lte'
export type ProbeKind = 'baseline' | 'geo' | 'speed' | 'ip_risk' | 'ai' | 'streaming'
export interface FilterCondition { field: FilterField; op: FilterOp; value: string; probe_kind?: ProbeKind; platform?: string; /** Deprecated by backend; removed on next save. */ freshness_seconds?: number }
export interface NodeFilterSpec { conditions: FilterCondition[] }
export const PROTOCOLS = ['ss', 'vmess', 'vless', 'trojan', 'hysteria2', 'wireguard', 'tuic', 'http', 'socks5', 'anytls']
export const PROBE_KINDS: ProbeKind[] = ['baseline', 'geo', 'speed', 'ip_risk', 'ai', 'streaming']
export const PLATFORMS = { ai: ['openai', 'claude', 'gemini', 'antigravity'], streaming: ['netflix', 'disney', 'youtube'] }
export function operators(field: FilterField): FilterOp[] {
  if (field === 'display_name') return ['contains', 'not_contains', 'regex', 'not_regex']
  if (field === 'source_subscription_ids') return ['contains', 'not_contains']
  if (field === 'probe_latency_ms' || field === 'ip_risk_score') return ['lte']
  return ['equals', 'not_equals']
}
export function choices(field: FilterField): string[] {
  switch (field) {
    case 'health_status': return ['healthy', 'unhealthy', 'unknown']
    case 'ip_risk_band': return ['low', 'medium', 'high', 'unknown']
    case 'platform_verdict': return ['available', 'restricted', 'unknown', 'error', 'abnormal', 'skipped']
    case 'probe_verdict': return ['available', 'abnormal', 'restricted', 'unknown', 'error', 'skipped']
    case 'protocol': return PROTOCOLS
    default: return []
  }
}
export function newCondition(field: FilterField = 'health_status'): FilterCondition {
  return { field, op: operators(field)[0]!, value: choices(field)[0] ?? '',
    ...(field === 'probe_verdict' || field === 'probe_latency_ms' ? { probe_kind: 'baseline' as const } : {}),
    ...(field === 'platform_verdict' ? { probe_kind: 'ai' as const, platform: 'openai' } : {}) }
}
export function validateCondition(c: FilterCondition): string | null {
  if (!FILTER_FIELDS.includes(c.field) || !operators(c.field).includes(c.op)) return 'operator'
  const value = c.value.trim()
  if (!value) return 'required'
  const values = choices(c.field)
  if (values.length && !values.includes(value)) return 'value'
  if (c.field === 'display_name' && new TextEncoder().encode(value).length > (c.op.includes('regex') ? 1024 : 255)) return 'length'
  // PCRE/RE2 compilation is server-owned. JavaScript RegExp is intentionally not used here.
  if (c.field === 'exit_region' && !/^[A-Z]{2}$/.test(value)) return 'region'
  if (c.field === 'source_subscription_ids' && !/^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(value)) return 'source'
  if (c.field === 'probe_latency_ms' || c.field === 'ip_risk_score') {
    const max = c.field === 'ip_risk_score' ? 100 : 60000
    if (!/^\d+$/.test(value) || Number(value) > max) return 'number'
  }
  if (c.field === 'probe_verdict' && !PROBE_KINDS.includes(c.probe_kind!)) return 'probe'
  if (c.field === 'probe_latency_ms' && c.probe_kind && c.probe_kind !== 'baseline') return 'probe'
  if (c.field === 'platform_verdict') {
    if ((c.probe_kind !== 'ai' && c.probe_kind !== 'streaming') || !PLATFORMS[c.probe_kind].includes(c.platform ?? '')) return 'platform'
  }
  return null
}
export function validateFilter(conditions: FilterCondition[]): boolean { return conditions.length <= 32 && conditions.every(c => !validateCondition(c)) }
export function normalizeFilter(conditions: FilterCondition[]): FilterCondition[] {
  return conditions.map(({ freshness_seconds: _deprecated, ...condition }) => ({ ...condition }))
}
