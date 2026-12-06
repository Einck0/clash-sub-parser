import type { Api } from '../../shared/api/transport'
import type { PolicyRuleView, RuleCategory, ListRulesResponse, RuleValidationResult } from './rulesTypes'
export type { PolicyRuleView, RuleCategory, RuleValidationResult }
export interface RuleDraft { name: string; category_id: string; target_group_id: string; builtin_target: string; expression: string; position: number; enabled: boolean }
export interface CategoryDraft { name: string; sort_order: number }
export interface RulesSnapshot { categories: RuleCategory[]; rules: PolicyRuleView[]; revision: string }
export function blankRule(): RuleDraft { return { name: '', category_id: '', target_group_id: '', builtin_target: 'DIRECT', expression: 'DOMAIN-SUFFIX,', position: 0, enabled: true } }
export function ruleDraft(rule: PolicyRuleView, categories: RuleCategory[]): RuleDraft {
  return { name: rule.name ?? '', category_id: categoryID(rule, categories), target_group_id: rule.target_group_id ?? '', builtin_target: rule.builtin_target ?? '', expression: rule.expression, position: rule.position, enabled: rule.enabled }
}
export function categoryID(rule: PolicyRuleView, categories: RuleCategory[]): string {
  return categories.find(c => c.id === rule.category_id)?.id ?? categories.find(c => c.name === rule.category)?.id ?? ''
}
export function sortedRules(rules: PolicyRuleView[], categories: RuleCategory[]): PolicyRuleView[] {
  const weight = (rule: PolicyRuleView) => categories.find(c => c.id === categoryID(rule, categories))?.sort_order ?? 999999
  return [...rules].sort((a, b) => weight(a) - weight(b) || a.position - b.position || a.id.localeCompare(b.id))
}
export function sortedCategories(categories: RuleCategory[]): RuleCategory[] { return [...categories].sort((a, b) => a.sort_order - b.sort_order || a.id.localeCompare(b.id)) }
export function rulePayload(draft: RuleDraft, categories: RuleCategory[]) {
  return { ...draft, category: categories.find(c => c.id === draft.category_id)?.name ?? '', target_group_id: draft.target_group_id, builtin_target: draft.target_group_id ? '' : draft.builtin_target }
}
export function validRule(draft: RuleDraft): boolean {
  return !!draft.expression.trim() && (!!draft.target_group_id || !!draft.builtin_target) && Number.isInteger(draft.position) && draft.position >= 0
}
/** Only these simple grammars have an unambiguous value followed by options.
 * Compound/regex/unknown syntax remains editable as complete text, never guessed.
 * Keep original tokens (including whitespace) so toggling one option is lossless.
 */
function optionParts(expression: string): string[] | null {
  const parts = expression.split(',')
  if (!['IP-CIDR', 'IP-CIDR6', 'GEOIP', 'RULE-SET'].includes(parts[0]?.trim().toUpperCase() ?? '')) return null
  if (parts.length < 2 || !parts[1]?.trim() || parts.slice(1).some(part => !part.trim() || /[()\[\]{}"'\\\\]/.test(part))) return null
  return parts
}
export function canEditNoResolve(expression: string): boolean { return optionParts(expression) !== null }
export function hasNoResolve(expression: string): boolean {
  return optionParts(expression)?.slice(2).some(part => part.trim().toLowerCase() === 'no-resolve') ?? false
}
export function setNoResolve(expression: string, enabled: boolean): string {
  const parts = optionParts(expression)
  if (!parts) return expression
  const present = parts.slice(2).some(part => part.trim().toLowerCase() === 'no-resolve')
  if (enabled) return present ? expression : `${expression},no-resolve`
  if (!present) return expression
  return parts.filter((part, index) => index < 2 || part.trim().toLowerCase() !== 'no-resolve').join(',')
}
export function changeType(expression: string, type: string): string { const comma = expression.indexOf(','); return type + (comma === -1 ? '' : expression.slice(comma)) }
export async function readRules(api: Api, signal?: AbortSignal): Promise<RulesSnapshot> {
  const categories = await api.get<RuleCategory[]>('/api/v1/policies/categories', { signal })
  if (!Array.isArray(categories) || !categories.every(c => typeof c.id === 'string' && typeof c.name === 'string' && Number.isInteger(c.sort_order))) throw new Error('Invalid categories')
  const rules: PolicyRuleView[] = []
  let revision: string | undefined
  const ids = new Set<string>()
  for (let page = 1; ; page++) {
    const data = await api.get<ListRulesResponse>('/api/v1/policies/rules', { signal, params: { kind: 'policy', page, page_size: 1000 } })
    if (!data || !Array.isArray(data.policy_rules) || !Number.isInteger(data.total) || data.total < 0 || typeof data.revision_id !== 'string') throw new Error('Invalid rules')
    if (revision !== undefined && revision !== data.revision_id) throw new Error('Revision changed during pagination')
    revision = data.revision_id
    for (const rule of data.policy_rules) {
      if (typeof rule.id !== 'string' || !rule.id || ids.has(rule.id) || typeof rule.expression !== 'string' || typeof rule.enabled !== 'boolean' || !Number.isInteger(rule.position)) throw new Error('Invalid or repeated rule')
      ids.add(rule.id); rules.push(rule)
    }
    if (rules.length >= data.total) return { categories: sortedCategories(categories), rules: sortedRules(rules, categories), revision }
    if (!data.policy_rules.length) throw new Error('Incomplete rules')
  }
}
