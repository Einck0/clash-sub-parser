import { ApiError } from '../../shared/api/transport'

export interface RefreshPolicy { interval_seconds: number; timeout_seconds: number; user_agent_policy: string; fetch_proxy_ref?: string; max_response_bytes: number }
export interface SourceConfig { cron_schedule?: string; auto_test?: boolean; rename_rules?: { pattern: string; replace: string }[]; filter_rules?: { type: 'include' | 'exclude'; pattern: string }[]; target_groups?: string[]; probe_policy?: { mode: 'inherit' | 'disabled' | 'custom'; interval_seconds?: number } }
export interface Attempt { fetch_id: string; started_at: string; finished_at: string | null; outcome: string; parsed_count: number; valid_count: number; error_count: number | null; filtered_count?: number | null }
export interface Source { id: string; name: string; revision: string; enabled: boolean; is_primary: boolean; userinfo?: string; prefix?: string; refresh_policy: RefreshPolicy; config: SourceConfig; last_attempt?: Attempt | null; applied_snapshot?: Attempt | null; refresh_activity?: { state: 'idle' | 'running'; started_at?: string | null; origin?: string | null }; node_count: number; source_node_count: number }
export interface SourceDraft { name: string; source_url_secret_ref: string; enabled: boolean; prefix: string; refresh_policy: RefreshPolicy; config: Required<SourceConfig> }
export interface SourcePage { items: Source[]; total: number; page: number; page_size: number }
export type EntryKind = 'proxy' | 'notice' | 'unknown' | 'format_error'
export const entryKinds: EntryKind[] = ['proxy', 'notice', 'unknown', 'format_error']
export interface SourceEntry { entry_id: string; subscription_id: string; payload_id: string; ordinal: number; name: string; entry_kind: EntryKind; effective_kind: EntryKind; user_kind_override?: EntryKind | null; node_logical_id?: string; classification_reason?: string; override_reason?: string; conflict?: string }
export function isRecord(value: unknown): value is Record<string, unknown> { return !!value && typeof value === 'object' && !Array.isArray(value) }
export function invalid(): never { throw new ApiError(200, 'invalid_response') }
export function sourceRecord(value: unknown): Source {
  if (!isRecord(value) || typeof value.id !== 'string' || !value.id || typeof value.revision !== 'string' || !value.revision || typeof value.name !== 'string' || typeof value.enabled !== 'boolean' || !isRecord(value.refresh_policy) || !isRecord(value.config)) return invalid()
  // The editor deliberately never caches the saved URL or seeds its secret input.
  const { source_url_secret_ref: _secret, ...safe } = value
  return safe as unknown as Source
}
export function sourcePage(value: unknown): SourcePage {
  if (!isRecord(value) || !Array.isArray(value.items) || !Number.isSafeInteger(value.total) || Number(value.total) < 0) return invalid()
  return { items: value.items.map(sourceRecord), total: Number(value.total), page: Number(value.page), page_size: Number(value.page_size) }
}
export function sourceEntries(value: unknown, sourceID: string): SourceEntry[] {
  if (!isRecord(value) || !Array.isArray(value.items)) return invalid()
  return value.items.map(item => {
    if (!isRecord(item) || typeof item.entry_id !== 'string' || item.subscription_id !== sourceID || typeof item.name !== 'string' || !entryKinds.includes(item.effective_kind as EntryKind)) return invalid()
    return item as unknown as SourceEntry
  })
}
export function emptySource(): SourceDraft {
  return { name: '', source_url_secret_ref: '', enabled: true, prefix: '', refresh_policy: { interval_seconds: 86400, timeout_seconds: 30, user_agent_policy: 'default', fetch_proxy_ref: '', max_response_bytes: 10485760 }, config: { cron_schedule: '', auto_test: false, rename_rules: [], filter_rules: [], target_groups: [], probe_policy: { mode: 'inherit' } } }
}
export function editSource(source: Source): SourceDraft {
  const empty = emptySource()
  return JSON.parse(JSON.stringify({ ...empty, name: source.name, enabled: source.enabled, prefix: source.prefix ?? '', refresh_policy: { ...empty.refresh_policy, ...source.refresh_policy }, config: { ...empty.config, ...source.config, probe_policy: source.config.probe_policy ?? { mode: 'inherit' }, cron_schedule: source.config.cron_schedule ?? '', auto_test: source.config.auto_test ?? false, rename_rules: source.config.rename_rules ?? [], filter_rules: source.config.filter_rules ?? [], target_groups: source.config.target_groups ?? [] } }))
}
export function sourcePayload(draft: SourceDraft, editing: boolean): Record<string, unknown> {
  const copy = JSON.parse(JSON.stringify(draft)) as Record<string, unknown>
  copy.name = draft.name.trim()
  if (editing && !draft.source_url_secret_ref.trim()) delete copy.source_url_secret_ref
  else copy.source_url_secret_ref = draft.source_url_secret_ref.trim()
  return copy
}
export function suggestedName(url: string): string {
  try { const host = new URL(url).hostname; const labels = host.split('.'); return labels.length > 1 ? labels[labels.length - 2]! : host } catch { return '' }
}
export function userQuota(userinfo?: string): { used?: number; remaining?: number; total?: number; expires?: string } {
  const values: Record<string, number> = {}
  for (const part of (userinfo ?? '').split(';')) {
    const [key, value] = part.trim().split('='); const n = Number(value)
    if (key && value?.trim() && Number.isFinite(n) && n >= 0) values[key] = n
  }
  const used = values.upload !== undefined && values.download !== undefined ? values.upload + values.download : undefined
  const total = values.total
  const date = values.expire ? new Date(values.expire * 1000) : null
  return { used, total, remaining: total !== undefined && used !== undefined ? Math.max(0, total - used) : undefined, expires: date && !Number.isNaN(date.getTime()) ? date.toISOString() : undefined }
}
export function bytes(value?: number): string { return value === undefined ? '—' : `${(value / 1024 ** 3).toFixed(2)} GiB` }
export function feedback(error: unknown): string { return error instanceof ApiError && error.status === 409 ? 'conflict' : 'failed' }
