import type { Api } from '../../shared/api/transport'
import { ApiError } from '../../shared/api/transport'
import { normalizeFilter, type FilterCondition } from '../groups/filterModel'
import { createSetting } from './endpoint'
export const KINDS = ['baseline', 'geo', 'streaming', 'ai', 'speed', 'ip_risk'] as const
export type Kind = typeof KINDS[number]
export interface Schedule { enabled: boolean; kind_intervals_seconds: Record<Kind, number>; kinds: Kind[]; next_due_at?: string | null; generation: number; updated_at: string }
export type ScheduleDraft = Pick<Schedule, 'enabled' | 'kind_intervals_seconds' | 'kinds'>
export interface FetchSettings { mode: 'environment' | 'direct' | 'proxy'; effective_mode: 'direct' | 'proxy'; effective_source: string; configured_proxy_endpoint: string; effective_proxy_endpoint: string; credentials_present: boolean; effective_credentials_present: boolean }
export interface FetchDraft { mode: FetchSettings['mode']; replacement: string; clear: boolean }
export interface GlobalFilter { spec: { conditions: FilterCondition[] }; empty_fallback_pass: boolean; updated_at?: string }
const invalid = () => { throw new Error('invalid_response') }
export function checkPublic(v: unknown): { public_base_url: string } {
  if (!v || typeof (v as { public_base_url?: unknown }).public_base_url !== 'string') return invalid()
  return { public_base_url: (v as { public_base_url: string }).public_base_url }
}
export function redactEndpoint(value: string): string {
  if (!value) return ''
  try { const url = new URL(value); if (!['http:', 'https:', 'socks5:', 'socks5h:'].includes(url.protocol)) return '—'; return `${url.protocol}//${url.host}` } catch { return '—' }
}
export function checkFetch(value: unknown): FetchSettings {
  const v = value as FetchSettings
  if (!v || !['environment', 'direct', 'proxy'].includes(v.mode) || !['direct', 'proxy'].includes(v.effective_mode) || typeof v.effective_source !== 'string' ||
    typeof v.configured_proxy_endpoint !== 'string' || typeof v.effective_proxy_endpoint !== 'string' || typeof v.credentials_present !== 'boolean' || typeof v.effective_credentials_present !== 'boolean') return invalid()
  return { mode: v.mode, effective_mode: v.effective_mode, effective_source: ['environment', 'direct', 'settings'].includes(v.effective_source) ? v.effective_source : 'unknown', configured_proxy_endpoint: redactEndpoint(v.configured_proxy_endpoint), effective_proxy_endpoint: redactEndpoint(v.effective_proxy_endpoint), credentials_present: v.credentials_present, effective_credentials_present: v.effective_credentials_present }
}
export function fetchPayload(d: FetchDraft) { return { mode: d.mode, ...(d.clear ? { clear_proxy_url: true } : d.replacement.trim() ? { proxy_url: d.replacement.trim() } : {}) } }
export function validSchedule(v: ScheduleDraft): boolean {
  return !!v && typeof v.enabled === 'boolean' && !!v.kind_intervals_seconds && Object.keys(v.kind_intervals_seconds).length === KINDS.length && KINDS.every(k => Number.isInteger(v.kind_intervals_seconds[k]) && v.kind_intervals_seconds[k] >= 60 && v.kind_intervals_seconds[k] <= 604800) &&
    Array.isArray(v.kinds) && v.kinds.length > 0 && new Set(v.kinds).size === v.kinds.length && v.kinds.every(k => KINDS.includes(k))
}
export function checkSchedule(value: unknown): Schedule {
  const v = value as Schedule
  if (!validSchedule(v) || !Number.isInteger(v.generation) || typeof v.updated_at !== 'string' || (v.next_due_at != null && typeof v.next_due_at !== 'string')) return invalid()
  return { enabled: v.enabled, kinds: [...v.kinds], kind_intervals_seconds: Object.fromEntries(KINDS.map(k => [k, v.kind_intervals_seconds[k]])) as Record<Kind, number>, generation: v.generation, updated_at: v.updated_at, next_due_at: v.next_due_at }
}
export function checkTimeout(v: unknown): { probe_timeout_seconds: number } { const n = (v as { probe_timeout_seconds?: number })?.probe_timeout_seconds; if (typeof n !== 'number' || !Number.isInteger(n) || n < 1 || n > 30) return invalid(); return { probe_timeout_seconds: n } }
export function checkFilter(v: unknown): GlobalFilter {
  const value = v as { spec?: { conditions?: FilterCondition[] | null }; empty_fallback_pass?: unknown }
  if (!value || !value.spec || typeof value.empty_fallback_pass !== 'boolean') return invalid()
  // A nil Go slice is the API's empty filter, not a failed or missing response.
  const conditions = value.spec.conditions === null ? [] : value.spec.conditions
  if (!Array.isArray(conditions) || conditions.some(c => !c || typeof c.field !== 'string' || typeof c.op !== 'string' || typeof c.value !== 'string')) return invalid()
  return { spec: { conditions: conditions.map(c => ({ field: c.field, op: c.op, value: c.value, ...(c.probe_kind !== undefined ? { probe_kind: c.probe_kind } : {}), ...(c.platform !== undefined ? { platform: c.platform } : {}), ...(c.freshness_seconds !== undefined ? { freshness_seconds: c.freshness_seconds } : {}) })) }, empty_fallback_pass: value.empty_fallback_pass }
}
export function connectionSettings(api: Api) {
  return {
    publicURL: createSetting({ empty: () => ({ public_base_url: '' }), read: signal => api.get('/api/v1/settings/public-base-url', { signal }), check: checkPublic, project: s => ({ public_base_url: s.public_base_url }), write: (d, signal) => api.put('/api/v1/settings/public-base-url', d, { signal }) }),
    fetch: createSetting<FetchSettings, FetchDraft>({ empty: () => ({ mode: 'environment', replacement: '', clear: false }), read: signal => api.get('/api/v1/settings/subscription-fetch', { signal }), check: checkFetch, project: s => ({ mode: s.mode, replacement: '', clear: false }), confirmEqual: (a, b) => a.mode === b.mode && a.configured_proxy_endpoint === b.configured_proxy_endpoint && a.credentials_present === b.credentials_present && a.effective_mode === b.effective_mode && a.effective_proxy_endpoint === b.effective_proxy_endpoint && a.effective_credentials_present === b.effective_credentials_present && a.effective_source === b.effective_source, write: (d, signal) => api.put('/api/v1/settings/subscription-fetch', fetchPayload(d), { signal }) }),
  }
}
export function probeSettings(api: Api) {
  return {
    schedule: createSetting<Schedule, ScheduleDraft>({ empty: () => ({ enabled: false, kinds: ['baseline'], kind_intervals_seconds: Object.fromEntries(KINDS.map(k => [k, 86400])) as Record<Kind, number> }), read: signal => api.get('/api/v1/probes/schedule', { signal }), check: checkSchedule, project: s => ({ enabled: s.enabled, kinds: [...s.kinds], kind_intervals_seconds: { ...s.kind_intervals_seconds } }), write: (d, signal) => api.put('/api/v1/probes/schedule', d, { signal }) }),
    timeout: createSetting({ empty: () => ({ probe_timeout_seconds: 5 }), read: signal => api.get('/api/v1/settings/probe-timeout', { signal }), check: checkTimeout, project: s => ({ ...s }), write: (d, signal) => api.put('/api/v1/settings/probe-timeout', d, { signal }) }),
  }
}
export function filterSettings(api: Api) {
  return createSetting<GlobalFilter, Pick<GlobalFilter, 'spec' | 'empty_fallback_pass'>>({ empty: () => ({ spec: { conditions: [] }, empty_fallback_pass: true }), read: async signal => { try { return await api.get('/api/v1/policies/global-node-filter', { signal }) } catch (e) { if (e instanceof ApiError && e.status === 404) return { spec: { conditions: [] }, empty_fallback_pass: true }; throw e } }, check: checkFilter, project: s => ({ spec: { conditions: s.spec.conditions.map(c => ({ ...c })) }, empty_fallback_pass: s.empty_fallback_pass }), write: (d, signal) => api.put('/api/v1/policies/global-node-filter', { ...d, spec: { conditions: normalizeFilter(d.spec.conditions) } }, { signal }) })
}
