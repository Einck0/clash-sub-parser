import { api } from '@/api/client'
import { base } from '../policy/model'

export interface Rule {
  id: string
  revision_id: string
  category_id?: string
  category?: string
  name?: string
  target_group_id?: string
  builtin_target?: string
  expression: string
  position: number
  enabled: boolean
}
export interface Category {id: string; name: string; sort_order: number; rule_count?: number}
export interface Filters {category: string[]; type: string[]; target: string[]; enabled: string; search: string}
export type Placement = {kind:'end'} | {kind:'before'|'after'; reference_id:string}
export interface Rulebook {revision:string; version:string; items:Rule[]; cats:Category[]}
export const typeOf = (rule: Rule) => rule.expression.split(',', 1)[0].trim().toUpperCase()
export const targetOf = (rule: Rule) => rule.target_group_id || rule.builtin_target || ''
export function categoryOf(rule: Rule, categories: Category[]) {
  return rule.category_id || categories.find(category => category.name === rule.category)?.id || ''
}
export function filterRules(rules: Rule[], categories: Category[], filters: Filters, targets: ReadonlyMap<string,string> = new Map()) {
  const keyword = filters.search.trim().toLowerCase()
  const has = (items: string[], value: string) => !items.length || items.includes(value || 'none')
  return rules.filter(rule => has(filters.category, categoryOf(rule, categories)) &&
    has(filters.type, typeOf(rule)) && has(filters.target, targetOf(rule)) &&
    (!filters.enabled || String(rule.enabled) === filters.enabled) &&
    (!keyword || [rule.name, rule.expression, categories.find(cat => cat.id === categoryOf(rule,categories))?.name,
      !rule.category_id ? rule.category : undefined, targets.get(targetOf(rule)), rule.builtin_target].some(text => text?.toLowerCase().includes(keyword))))
}
export function reordered(rules: {id: string}[], id: string, delta: number) {
  const order = rules.map(rule => rule.id)
  const index = order.indexOf(id)
  const next = index + delta
  if (index >= 0 && next >= 0 && next < order.length) [order[index], order[next]] = [order[next], order[index]]
  return order
}
export async function ledger(signal?: AbortSignal): Promise<Rulebook> {
  const result = await api.get<{revision_id:string; policy_rules:Rule[]; total:number; categories:Category[]; workspace_version:string}>(`${base}/rules`, {params:{kind:'policy',workspace:true},signal})
  if (typeof result.revision_id !== 'string' || !Array.isArray(result.policy_rules) || !Array.isArray(result.categories) || typeof result.workspace_version !== 'string' || !result.workspace_version) throw Error('invalid_workspace')
  const items = result.policy_rules
  if (items.length !== result.total || new Set(items.map(row => row.id)).size !== items.length ||
    items.some(row => !row.id || row.revision_id !== result.revision_id)) throw Error('incomplete_revision')
  return {revision:result.revision_id,version:result.workspace_version,items,cats:result.categories}
}
export const ruleHeaders = (version:string) => ({'If-Rulebook-Version':version})
