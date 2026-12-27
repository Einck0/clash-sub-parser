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
export interface Category {id: string; name: string; sort_order: number}
export interface Filters {category: string[]; type: string[]; target: string[]; enabled: string; search: string}
export const typeOf = (rule: Rule) => rule.expression.split(',', 1)[0].trim().toUpperCase()
export const targetOf = (rule: Rule) => rule.target_group_id || rule.builtin_target || ''
export function categoryOf(rule: Rule, categories: Category[]) {
  return rule.category_id || categories.find(category => category.name === rule.category)?.id || ''
}
export function filterRules(rules: Rule[], categories: Category[], filters: Filters) {
  const keyword = filters.search.trim().toLowerCase()
  const has = (items: string[], value: string) => !items.length || items.includes(value || 'none')
  return rules.filter(rule => has(filters.category, categoryOf(rule, categories)) &&
    has(filters.type, typeOf(rule)) && has(filters.target, targetOf(rule)) &&
    (!filters.enabled || String(rule.enabled) === filters.enabled) &&
    (!keyword || [rule.name, rule.expression].some(text => text?.toLowerCase().includes(keyword))))
}
export function reordered(rules: {id: string}[], id: string, delta: number) {
  const order = rules.map(rule => rule.id)
  const index = order.indexOf(id)
  const next = index + delta
  if (index >= 0 && next >= 0 && next < order.length) [order[index], order[next]] = [order[next], order[index]]
  return order
}
export async function ledger(signal?: AbortSignal) {
  // This endpoint returns the complete ordered revision, not a page slice.
  const result = await api.get<{revision_id: string; policy_rules: Rule[]; total: number}>(`${base}/rules`, {params: {kind: 'policy'}, signal})
  if (typeof result.revision_id !== 'string' || !Array.isArray(result.policy_rules)) throw Error('invalid_revision')
  const items = result.policy_rules
  if (items.length !== result.total || new Set(items.map(row => row.id)).size !== items.length ||
    items.some(row => !row.id || row.revision_id !== result.revision_id)) throw Error('incomplete_revision')
  return {revision: result.revision_id, items}
}
export async function categories(signal?: AbortSignal) {
  const result = await api.get<Category[]>(`${base}/categories`, {signal})
  if (!Array.isArray(result)) throw Error('invalid_categories')
  return result
}
