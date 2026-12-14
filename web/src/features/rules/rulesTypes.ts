export interface RuleCategory {
  id: string
  name: string
  sort_order: number
  created_at?: string
  updated_at?: string
}

export type BuiltinTargetAction = 'DIRECT' | 'REJECT' | 'REJECT-DROP' | 'PASS'

export interface PolicyRuleView {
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

export interface ListRulesResponse {
  revision_id: string
  policy_rules: PolicyRuleView[]
  admission_rules?: unknown[]
  page?: number
  page_size?: number
  total: number
}

export function categoryIdsByName(categories: RuleCategory[]) {
  const ids = new Map<string, string>()
  for (const category of categories) {
    if (!ids.has(category.name)) ids.set(category.name, category.id)
  }
  return ids
}

// Match the repository join: a name is authoritative only without an ID.
export function ruleCategoryId(rule: PolicyRuleView, ids: ReadonlyMap<string, string>): string {
  return rule.category_id || (rule.category && ids.get(rule.category)) || ''
}

export interface CreateRulePayload {
  revision_id?: string
  category_id?: string
  category?: string
  name?: string
  target_group_id?: string
  builtin_target?: string
  expression: string
  position?: number
  enabled?: boolean
}

export interface UpdateRulePayload {
  category_id?: string
  category?: string
  name?: string
  target_group_id?: string
  builtin_target?: string
  expression?: string
  position?: number
  enabled?: boolean
}

export interface CreateCategoryPayload {
  name: string
  sort_order: number
}

export interface UpdateCategoryPayload {
  name: string
  sort_order: number
}

export interface RuleValidationIssue {
  code: string
  severity: 'error' | 'warning'
  rule_id?: string
  position?: number
  type?: string
  value?: string
  target_group_id?: string
  target_group_name?: string
  message: string
}

export interface RuleValidationResult {
  valid: boolean
  errors?: string[]
  revision_id?: string
  issues?: RuleValidationIssue[]
}

export const COMMON_RULE_TYPES = [
  'DOMAIN-SUFFIX',
  'DOMAIN-KEYWORD',
  'DOMAIN',
  'IP-CIDR',
  'IP-CIDR6',
  'GEOSITE',
  'GEOIP',
  'PROCESS-NAME',
  'RULE-SET',
  'MATCH',
] as const

export type CommonRuleType = (typeof COMMON_RULE_TYPES)[number]

export interface ParsedRuleExpression {
  type: string
  value: string
  noResolve: boolean
  isTerminal: boolean
}

export function parseRuleExpression(expr: string): ParsedRuleExpression {
  const parts = (expr || '').split(',')
  const type = (parts[0]?.trim() || 'MATCH').toUpperCase()
  const isTerminal = type === 'MATCH' || type === 'FINAL'
  // Preserve significant whitespace inside regex/process/compound values.
  const value = parts.slice(1).filter((p, index) => index === 0 || p.trim().toLowerCase() !== 'no-resolve').join(',').trim()
  const noResolve = parts.slice(2).some((p) => p.trim().toLowerCase() === 'no-resolve')
  return { type, value, noResolve, isTerminal }
}

// Seeded names use the source section (rules) with an optional comment.
// Only the display label changes. The editor still receives the saved name.
export function ruleComment(rule: PolicyRuleView): string {
  return (rule.name || '').trim().replace(/^rules(?::|$)/, '').trim()
}

export function ruleTitle(rule: PolicyRuleView): string {
  return ruleComment(rule) || parseRuleExpression(rule.expression).value || rule.expression
}

export function ruleTypeBadgeClass(type: string): string {
  const upper = (type || '').toUpperCase()
  if (upper.startsWith('DOMAIN')) {
    return 'badge-primary text-primary-content'
  }
  if (upper.startsWith('IP-CIDR')) {
    return 'badge-secondary text-secondary-content'
  }
  if (upper.startsWith('GEO')) {
    return 'badge-accent text-accent-content'
  }
  if (upper === 'MATCH' || upper === 'FINAL') {
    return 'badge-neutral text-neutral-content'
  }
  if (upper.startsWith('PROCESS')) {
    return 'badge-info text-info-content'
  }
  return 'badge-ghost'
}
