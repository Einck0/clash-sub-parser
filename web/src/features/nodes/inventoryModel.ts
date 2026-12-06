import { ApiError } from '../../shared/api/transport'
import type { LocationQuery } from 'vue-router'
export const kinds = ['baseline', 'geo', 'streaming', 'ai', 'ip_risk', 'speed'] as const
export type Kind = typeof kinds[number]
export interface SpeedSample { throughput: number; observed_at: string; connection_revision?: number; stale_reason?: string }
export interface Capability { verdict: string; latency_ms?: number; observed_at?: string; summary?: string; reason?: string; stale?: boolean; stale_reason?: string; previous_speed?: SpeedSample; throughput?: number; region?: string; sub_tier?: string; risk_score?: string; network_class?: string; anonymizer_traits?: string[]; risk_source?: { name?: string; version?: string }; platforms?: Record<string, { verdict: string; reason?: string; region?: string; sub_tier?: string; latency_ms?: number; observed_at?: string }> }
export interface Credentials { uuid?: string; password?: string; method?: string; alter_id?: number; username?: string; local_address?: string[]; public_key?: string; private_key?: string; pre_shared_key?: string; preshared_key?: string; reserved?: number[]; mtu?: number; dns?: string[]; congestion_control?: string; udp_relay_mode?: string; alpn?: string[]; sni?: string; disable_sni?: boolean; transport?: Record<string, string> }
export interface InventoryNode { logical_id: string; display_name: string; protocol: string; server?: string; port?: number; credentials?: Credentials; active: boolean; connection_revision?: number; health_status: 'healthy' | 'unhealthy' | 'unknown'; latency_ms?: number; last_probed_at?: string; probe_eligibility: { eligible: boolean; reason: string }; capabilities: Partial<Record<Kind, Capability>>; target_compatibility?: Record<string, { status: string; diagnostics?: { code: string; message: string }[] }> }
export interface InventoryPage { items: InventoryNode[]; total: number; page: number; page_size: number; summary?: { all: number; healthy: number; unhealthy: number; unknown: number; probing: number | null; scope: string; observed_at: string } }
export interface History { attribution_status: string; current_sources: { subscription_id: string; name: string; enabled: boolean }[]; history: { source_label: string; subscription_id?: string; relation_state: 'verified' | 'conflict' | 'unknown'; cause: string; evidence_kind: string; first_observed_at?: string; last_observed_at?: string; connection_revision?: number; source_deleted: boolean; source_unmapped?: boolean }[] }
export function object(value: unknown): value is Record<string, unknown> { return !!value && typeof value === 'object' && !Array.isArray(value) }
export function invalid(): never { throw new ApiError(200, 'invalid_response') }
/** Go []uint8 credentials are base64 on the JSON wire, not a JavaScript array. */
export function decodeReserved(value: unknown): number[] | undefined {
  if (value === undefined || value === null) return undefined
  if (typeof value !== 'string' || !/^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$/.test(value)) return invalid()
  let decoded: string
  try { decoded = atob(value) } catch { return invalid() }
  const bytes = Array.from(decoded, char => char.charCodeAt(0))
  if (bytes.length !== 0 && bytes.length !== 3) return invalid()
  return bytes
}
export function encodeReserved(value: unknown): string {
  if (!Array.isArray(value) || (value.length !== 0 && value.length !== 3) || !value.every(byte => Number.isInteger(byte) && byte >= 0 && byte <= 255)) return invalid()
  return btoa(String.fromCharCode(...value))
}
export function nodeRecord(value: unknown): InventoryNode {
  if (!object(value) || typeof value.logical_id !== 'string' || !value.logical_id || typeof value.display_name !== 'string' || typeof value.protocol !== 'string' || typeof value.active !== 'boolean') return invalid()
  const eligibility = object(value.probe_eligibility) && value.probe_eligibility.eligible === true && value.probe_eligibility.reason === 'eligible' ? { eligible: true, reason: 'eligible' } : { eligible: false, reason: object(value.probe_eligibility) && typeof value.probe_eligibility.reason === 'string' ? value.probe_eligibility.reason : 'unconfirmed' }
  const credentials = object(value.credentials) ? { ...value.credentials, reserved: decodeReserved(value.credentials.reserved) } : undefined
  return { ...value, credentials, health_status: ['healthy', 'unhealthy'].includes(String(value.health_status)) ? value.health_status : 'unknown', probe_eligibility: eligibility, capabilities: object(value.capabilities) ? value.capabilities : {} } as InventoryNode
}
export function nodeDetail(value: unknown, id: string): InventoryNode { if (!object(value)) return invalid(); const node = nodeRecord(value.node); if (node.logical_id !== id) return invalid(); return node }
export function inventoryPage(value: unknown): InventoryPage {
  if (!object(value) || !Array.isArray(value.items) || !Number.isSafeInteger(value.total) || Number(value.total) < 0) return invalid()
  return { ...value, items: value.items.map(nodeRecord) } as unknown as InventoryPage
}
export function sourceHistory(value: unknown): History {
  if (!object(value) || !['current','historical_verified','manual_confirmed','conflict','unknown'].includes(String(value.attribution_status)) || !Array.isArray(value.current_sources) || !Array.isArray(value.history)) return invalid()
  if (!value.current_sources.every(item => object(item) && typeof item.subscription_id === 'string' && typeof item.name === 'string' && typeof item.enabled === 'boolean') || !value.history.every(item => object(item) && typeof item.source_label === 'string' && ['verified','conflict','unknown'].includes(String(item.relation_state)) && typeof item.cause === 'string' && typeof item.source_deleted === 'boolean')) return invalid()
  return value as unknown as History
}
export interface Filters { q: string; protocol: string; health: string; ip_risk_band: string; ip_risk_score_max: string; speed_min_kib_s: string; page: number; page_size: number; subscription_id: string }
const single = (value: unknown): string => typeof value === 'string' ? value : ''
export function speedMinimum(value: unknown): string { const s = single(value); const match = /^([0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$/.exec(s); const n = Number(s); return match && Number.isFinite(n) && !(n === 0 && /[1-9]/.test(match[1]!)) ? String(n) : '' }
export function filtersFromRoute(query: LocationQuery): Filters {
  const page = Number(single(query.page)); const size = Number(single(query.page_size)); const score = single(query.ip_risk_score_max)
  return { q: single(query.q), protocol: single(query.protocol), health: ['healthy','unhealthy','unknown'].includes(single(query.health)) ? single(query.health) : '', ip_risk_band: ['low','medium','high','unknown'].includes(single(query.ip_risk_band)) ? single(query.ip_risk_band) : '', ip_risk_score_max: /^\d+$/.test(score) && Number(score) <= 100 ? String(Number(score)) : '', speed_min_kib_s: speedMinimum(query.speed_min_kib_s), page: Number.isSafeInteger(page) && page > 0 ? page : 1, page_size: [20,50,100].includes(size) ? size : 50, subscription_id: single(query.subscription_id) }
}
export function filterParams(filters: Filters) { return { scope: 'enabled_subscriptions', include_summary: true, search: filters.q, protocol: filters.protocol || undefined, health_status: filters.health || undefined, ip_risk_band: filters.ip_risk_band || undefined, ip_risk_score_max: filters.ip_risk_score_max || undefined, speed_min_kib_s: filters.speed_min_kib_s || undefined, page: filters.page, page_size: filters.page_size, subscription_id: filters.subscription_id || undefined } }
export function speedFacts(capability?: Capability) {
  const usable = (value: unknown): value is number => typeof value === 'number' && Number.isFinite(value) && value > 0
  const latest = capability && ['available','stale'].includes(capability.verdict) && usable(capability.throughput) ? { throughput: capability.throughput, observed_at: capability.observed_at ?? '', stale_reason: capability.stale_reason } : null
  const previous = capability?.previous_speed && usable(capability.previous_speed.throughput) ? capability.previous_speed : null
  return { latest, previous, current: !!latest && capability?.verdict === 'available' && !capability.stale && !latest.stale_reason }
}
export type ConnectionDraft = { display_name: string; server: string; port: number; credentials: Credentials }
export function connectionDraft(node: InventoryNode): ConnectionDraft { return JSON.parse(JSON.stringify({ display_name: node.display_name, server: node.server ?? '', port: node.port ?? 0, credentials: node.credentials ?? {} })) }
/** Only changed fields are sent; unknown/unexposed transport values are not dropped. */
export function connectionPatch(initial: ConnectionDraft, draft: ConnectionDraft): Record<string, unknown> {
  const patch: Record<string, unknown> = {}
  for (const key of ['display_name','server','port'] as const) if (draft[key] !== initial[key]) patch[key] = draft[key]
  for (const key of Object.keys(draft.credentials) as (keyof Credentials)[]) if (JSON.stringify(draft.credentials[key]) !== JSON.stringify(initial.credentials[key])) patch[key] = key === 'reserved' ? encodeReserved(draft.credentials.reserved) : draft.credentials[key]
  return patch
}
export function toggleSelection(selection: ReadonlySet<string>, ids: string[], selected: boolean) { const next = new Set(selection); for (const id of ids) selected ? next.add(id) : next.delete(id); return next }
