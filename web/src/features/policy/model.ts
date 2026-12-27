import { ApiError, errorText } from '@/api/client'
import { t } from '@/locale'
import { complete } from '../probes/reads'

export const base = '/api/v1/policies'
export const builtins = ['DIRECT', 'REJECT', 'REJECT-DROP', 'PASS']
export const kinds = ['manual_node', 'group_ref', 'group_nodes', 'regex', 'filter', 'typed_builtin'] as const
export const groupTypes = ['select', 'urltest', 'fallback', 'loadbalance'] as const
export interface Condition {
  field: string
  op: string
  value?: string
  values?: string[]
  probe_kind?: string
  platform?: string
  freshness_seconds?: number
}
export interface Source {
  id?: string
  position?: number
  operation: 'add' | 'remove'
  kind: typeof kinds[number]
  node_logical_id?: string
  target_group_id?: string
  pattern?: string
  builtin_name?: string
  filter_spec?: {conditions: Condition[]}
}
export interface Group {
  id: string
  revision: number
  name: string
  group_type: typeof groupTypes[number]
  position: number
  empty_fallback_pass: boolean
  inherit_global_filter: boolean
  urltest_interval?: number
  urltest_tolerance?: number
  sources: Source[]
}
export interface GlobalFilter {
  empty_fallback_pass?: boolean
  spec: {conditions: Condition[]}
  updated_at?: string
}
export interface Diagnostic {
  code: string
  severity: string
  rule_id?: string
  target_group_name?: string
  target_group_id?: string
  reason?: string
  message: string
}
export interface Validation {valid: boolean; issues?: Diagnostic[]; errors?: string[]}
export interface Preview {
  member_count: number
  candidate_count: number
  excluded_count: number
  node_count: number
  members: {kind: string; display_name: string; node_logical_id?: string; group_id?: string}[]
  diagnostics?: Diagnostic[]
  exclusion_summary?: Record<string, number>
  selection_digest: string
  content_digest?: string
}
export const groups = (signal: AbortSignal) => complete<Group>(`${base}/groups`, signal, group => group.id)
export function newGroup(): Group {
  return {id: '', revision: 0, name: '', position: 0, group_type: 'select', inherit_global_filter: true, empty_fallback_pass: false, sources: []}
}
export function cleanConditions(rows: Condition[]): Condition[] {
  const result: Condition[] = []
  for (const row of rows) {
    const {value, values, ...context} = row
    if (row.op === 'in' || row.op === 'not_in') {
      const selected = [...new Set(values?.map(v => v.trim()).filter(Boolean))]
      if (selected.length) result.push({...context, values: selected})
    } else result.push({...context, value})
  }
  return result
}

// Edges and node_filter are projections. Never round-trip them over a source edit.
export function groupBody(group: Group) {
  const {name, group_type, position, inherit_global_filter, empty_fallback_pass, urltest_interval, urltest_tolerance} = group
  return {
    name: name.trim(), group_type, position, inherit_global_filter, empty_fallback_pass,
    ...(group.id ? {expected_revision: group.revision} : {}),
    ...(group_type === 'urltest' ? {urltest_interval, urltest_tolerance} : {}),
    sources: group.sources.map((source, position) => {
      const {id, operation, kind, node_logical_id, target_group_id, pattern, builtin_name, filter_spec} = source
      const conditions = cleanConditions(filter_spec?.conditions ?? [])
      return {
        ...(id ? {id} : {}), operation, kind, position,
        ...(node_logical_id ? {node_logical_id} : {}),
        ...(target_group_id ? {target_group_id} : {}),
        ...(pattern ? {pattern} : {}), ...(builtin_name ? {builtin_name} : {}),
        ...(conditions.length || kind === 'filter' ? {filter_spec: {conditions}} : {}),
      }
    }),
  }
}
export function previewBody(group: Group) {
  const {position, ...body} = groupBody(group)
  return group.id ? {...body, group_id: group.id} : body
}
export function sourceName(kind: Source['kind']) {
  return {
    manual_node: t('指定节点','Specific node'), group_ref: t('引用组','Group reference'),
    group_nodes: t('展开组','Expanded group'), regex: t('名称正则','Name regex'),
    filter: t('组条件','Group condition'), typed_builtin: t('内置动作','Built-in'),
  }[kind]
}
export function typeName(type: Group['group_type']) {
  return {select: t('手动选择','Select'), urltest: t('延迟优选','URL test'), fallback: t('故障转移','Fallback'), loadbalance: t('负载均衡','Load balance')}[type]
}
export function problem(error: unknown, graph:Group[] = []): string {
  if (!(error instanceof ApiError)) return errorText(error)
  const messages: Record<string, string> = {
    group_in_use: t('此组仍被其他组或规则引用。请先解除引用。','Other groups or rules use this group. Remove their references first.'),
    node_target_not_found: t('指定节点不存在。请替换或删除此来源。','A specified node no longer exists. Replace the node or delete the source.'),
    invalid_filter_value: t('条件值无效，请核对输入和正则。','Invalid condition value. Check inputs and regular expressions.'),
    revision_conflict: t('策略组已被修改。当前草稿仍保留，请核对后重新载入。','This group changed. Your draft is intact. Check before reloading.'),
    cycle_detected: t('组间引用形成循环，请核对引用与展开来源。','Group cycle. Check references and expansions.'),
    self_loop_forbidden: t('不能引用当前组。','A group cannot reference itself.'),
    target_group_not_found: t('目标策略组不存在，请重新选择。','Target group missing. Choose a different group.'),
    invalid_regex: t('正则表达式无效，请核对来源。','Invalid regular expression. Check the source.'),
    invalid_expression: t('表达式无效，请核对类型、值和空格。','Invalid expression. Check type, value and whitespace.'),
    invalid_filter_spec: t('条件无效，请核对取值和探针。','Invalid conditions. Check values and probe context.'),
  }
  const details = error.details as {cycle_path?: unknown; current_revision?:unknown; field?:unknown} | undefined
  const code = error.code
  const description = Object.hasOwn(messages,code) ? messages[code] : `${errorText(error)}${/^[a-z_]{1,64}$/i.test(code) ? ` · ${code}` : ''}`
  if (code === 'cycle_detected' && Array.isArray(details?.cycle_path)) {
    const names = details.cycle_path.map(id => graph.find(g => g.id === id)?.name).filter(Boolean)
    if (names.length) return `${description} ${names.join(' → ')}`
  }
  if (code === 'revision_conflict' && Number.isSafeInteger(details?.current_revision)) {
    return `${description} ${t('当前修订','Current revision')}: ${details?.current_revision}`
  }
  const index = typeof details?.field === 'string' && /^sources\[(\d+)\]/.exec(details.field)
  if (index) return `${t('来源','Source')} ${Number(index[1])+1}: ${description}`
  return description
}
