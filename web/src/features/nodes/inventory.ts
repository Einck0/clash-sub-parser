import type { LocationQuery } from 'vue-router'
import { api, type Query } from '@/api/client'
import { type NodeRow, eligible } from './evidence'
import { type Page, complete } from '../probes/reads'

export const path = '/api/v1/nodes'
export const multi = ['subscription_id','protocol','health_status','network_class','exit_region','ip_risk_band','risk_status','risk_provider','risk_band','risk_decision'] as const
export const single = ['search','active_only','speed_status','probe_state','ip_risk_score_max','latency_max_ms','speed_min_kib_s','policy_revision','scope','sort_by','sort_order'] as const
export type Filters = Record<typeof multi[number],string[]> & Record<typeof single[number],string>
export interface NodePage extends Page<NodeRow> {
  summary?:{healthy:number;unhealthy:number;unknown:number;probing:number|null;all:number}
}
export function values(raw:LocationQuery[string]) {
  return [...new Set((Array.isArray(raw) ? raw : [raw]).map(v => v?.trim() || '').filter(Boolean))]
}
export function readQuery(query:LocationQuery) {
  const result = {} as Filters
  for (const key of multi) result[key] = values(query[key])
  for (const key of single) result[key] = values(query[key])[0] || ''
  if (!result.health_status.length) result.health_status = values(query.health).map(value => value === 'error' ? 'unhealthy' : value)
  result.scope ||= 'enabled_subscriptions'
  if (result.speed_status === 'unmeasured') result.speed_min_kib_s = ''
  return result
}
export function activeFilters(filters:Filters) {
  const params:Record<string,string|string[]> = {}
  for (const key of multi) if (filters[key].length) params[key] = values(filters[key])
  for (const key of single) if (filters[key].trim()) params[key] = filters[key].trim()
  return params
}
export function nodeParams(filters:Filters,page:number,size:number):Query {
  return { ...activeFilters(filters), page, page_size:size, include_summary:true }
}
export async function collectRange(filters:Filters,signal:AbortSignal) {
  const params = activeFilters(filters)
  const ids:string[] = []
  const seen = new Set<string>()
  let total = 0
  // Retain IDs only: large result sets may include private connection details.
  for (let page = 1; ; page++) {
    const batch = await api.get<NodePage>(path,{params:{...params,page,page_size:100},signal})
    signal.throwIfAborted()
    if (page === 1) total = batch.total
    if (batch.page !== page || total !== batch.total || batch.items.length !== Math.min(100,total - seen.size)) throw Error('collection_changed')
    for (const node of batch.items) {
      if (!node.logical_id || seen.has(node.logical_id)) throw Error('collection_changed')
      seen.add(node.logical_id)
      if (eligible(node)) ids.push(node.logical_id)
    }
    if (total === seen.size) return { ids, total }
  }
}
export async function sources(signal:AbortSignal) {
  const items = await complete<{id:string;name:string;enabled:boolean}>('/api/v1/subscriptions',signal,sub => sub.id)
  return items.map(sub => ({value:sub.id,label:sub.name}))
}
