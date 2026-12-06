import { normalizeFilter, validateFilter, type NodeFilterSpec } from './filterModel'
import type { Api } from '../../shared/api/transport'
export type GroupType = 'select' | 'urltest' | 'fallback' | 'loadbalance'
export type SourceKind = 'manual_node' | 'group_ref' | 'group_nodes' | 'regex' | 'filter' | 'typed_builtin'
export interface MemberSource { id?: string; operation: 'add' | 'remove'; kind: SourceKind; position: number; node_logical_id?: string; target_group_id?: string; pattern?: string; filter_spec?: NodeFilterSpec; builtin_name?: string }
export interface SourceDraft extends MemberSource { key: string }
export interface Group { id: string; name: string; group_type: GroupType; position: number; revision: number; urltest_interval?: number; urltest_tolerance?: number; inherit_global_filter: boolean; empty_fallback_pass: boolean; sources: MemberSource[] }
export interface GroupDraft { name: string; group_type: GroupType; position: number; urltest_interval: number; urltest_tolerance: number; inherit_global_filter: boolean; empty_fallback_pass: boolean; sources: SourceDraft[] }
export interface GroupPreview { revision: number; selection_digest: string; members: { kind: string; display_name: string; node_logical_id?: string; group_id?: string; builtin_name?: string; position: number }[]; member_count: number; node_count: number; candidate_count: number; excluded_count: number; exclusion_summary?: Record<string, number>; diagnostics: { severity: 'error' | 'warning' | 'info'; code: string; excluded_count?: number }[] }
export interface Page<T> { items: T[]; total: number; page: number; page_size: number }
export interface CandidateNode { logical_id: string; display_name: string; protocol: string }
let key = 0
export function newSource(kind: SourceKind = 'manual_node'): SourceDraft {
  return { key: `source-${++key}`, operation: 'add', kind, position: 0,
    ...(kind === 'manual_node' ? { node_logical_id: '' } : {}),
    ...(kind === 'group_ref' || kind === 'group_nodes' ? { target_group_id: '' } : {}),
    ...(kind === 'regex' ? { pattern: '' } : {}),
    ...(kind === 'filter' ? { filter_spec: { conditions: [] } } : {}),
    ...(kind === 'typed_builtin' ? { builtin_name: 'DIRECT' } : {}) }
}
export function blankGroup(): GroupDraft { return { name: '', group_type: 'select', position: 0, urltest_interval: 300, urltest_tolerance: 50, inherit_global_filter: true, empty_fallback_pass: true, sources: [] } }
export function groupDraft(group: Group): GroupDraft {
  return { name: group.name, group_type: group.group_type, position: group.position, urltest_interval: group.urltest_interval ?? 300, urltest_tolerance: group.urltest_tolerance ?? 50, inherit_global_filter: group.inherit_global_filter, empty_fallback_pass: group.empty_fallback_pass,
    sources: [...group.sources].sort((a, b) => a.position - b.position || (a.id ?? '').localeCompare(b.id ?? '')).map(s => ({ ...structuredClone(s), key: `source-${++key}` })) }
}
export function moveItem<T>(items: T[], from: number, to: number): T[] {
  const next = [...items]
  if (from < 0 || to < 0 || from >= next.length || to >= next.length || from === to) return next
  const item = next.splice(from, 1)[0]!
  next.splice(to, 0, item)
  return next
}
export function groupBody(draft: GroupDraft) {
  return { name: draft.name, group_type: draft.group_type, position: draft.position, inherit_global_filter: draft.inherit_global_filter, empty_fallback_pass: draft.empty_fallback_pass,
    ...(draft.group_type === 'urltest' ? { urltest_interval: draft.urltest_interval, urltest_tolerance: draft.urltest_tolerance } : {}),
    sources: draft.sources.map(({ key: _key, ...source }, position) => ({ ...source, position, ...(source.filter_spec ? { filter_spec: { conditions: normalizeFilter(source.filter_spec.conditions) } } : {}) })) }
}
export function groupPreviewBody(draft: GroupDraft, identity: { id: string; revision: number }, target: string) {
  // The preview endpoint rejects unknown fields. Group position is save-only;
  // source positions remain part of the ordered resolver input.
  const { position: _position, ...body } = groupBody(draft)
  return { ...body, ...(identity.id ? { group_id: identity.id, expected_revision: identity.revision } : {}), target }
}
export function validGroup(draft: GroupDraft): boolean {
  if (!draft.name.trim() || !Number.isInteger(draft.position) || draft.position < 0) return false
  if (draft.group_type === 'urltest' && (!Number.isInteger(draft.urltest_interval) || draft.urltest_interval <= 0 || !Number.isInteger(draft.urltest_tolerance) || draft.urltest_tolerance < 0)) return false
  return draft.sources.every(source => {
    if (source.filter_spec && !validateFilter(source.filter_spec.conditions)) return false
    switch (source.kind) {
      case 'manual_node': return !!source.node_logical_id?.trim()
      case 'group_ref': case 'group_nodes': return !!source.target_group_id?.trim()
      case 'regex': return !!source.pattern?.trim()
      case 'filter': return !!source.filter_spec
      case 'typed_builtin': return ['DIRECT', 'REJECT', 'REJECT-DROP', 'PASS'].includes(source.builtin_name ?? '')
      default: return false
    }
  })
}
export function assertGroup(value: Group): Group {
  if (!value || typeof value.id !== 'string' || !value.id || typeof value.name !== 'string' || !Number.isInteger(value.revision) || !Array.isArray(value.sources)) throw new Error('Invalid group response')
  return value
}
export function assertPage<T>(value: Page<T>): Page<T> {
  if (!value || !Array.isArray(value.items) || !Number.isInteger(value.total) || value.total < 0) throw new Error('Invalid page response')
  return value
}
export async function allGroups(api: Api, signal?: AbortSignal): Promise<Group[]> {
  const items: Group[] = []
  for (let page = 1; ; page++) {
    const data = assertPage(await api.get<Page<Group>>('/api/v1/policies/groups', { signal, params: { page, page_size: 200 } }))
    items.push(...data.items.map(assertGroup))
    if (items.length >= data.total) return items
    if (!data.items.length) throw new Error('Incomplete groups response')
  }
}
