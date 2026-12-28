import { t } from '@/locale'
import type { Document, Value } from './document'

export const types = ['DOMAIN', 'DOMAIN-SUFFIX', 'DOMAIN-KEYWORD', 'GEOSITE', 'RULE-SET', 'MATCH']
export const modes = ['blacklist', 'whitelist', 'rule']
export const resolution = ['redir-host', 'fake-ip']
export const filterKey = 'fake-ip-filter'
export const modeKey = 'fake-ip-filter-mode'
export const resolutionKey = 'enhanced-mode'

export function isList(value?: Value): value is string[] {
  return Array.isArray(value) && value.every(v => typeof v === 'string')
}
export function isOption(value: Value | undefined, options: string[]): value is string {
  return typeof value === 'string' && options.includes(value)
}

export interface Rule { type: string; value: string; action: string }
export function serialize({ type, value, action }: Rule) {
  return type === 'MATCH' ? `${type},${action}` : `${type},${value},${action}`
}
// Keep extensions and non-canonical spellings in the original text editor.
// An empty value has a lossless representation too, while the user is typing.
export function splitRule(line: string): Rule | undefined {
  const parts = line.split(',')
  const type = parts[0]
  const action = parts[parts.length - 1]
  if (!types.includes(type) || !['fake-ip', 'real-ip'].includes(action) || /[\r\n]/.test(line)) return
  const rule = { type, value: type === 'MATCH' ? '' : parts[1], action }
  if (serialize(rule) === line) return rule
}

function invalid(line: string, rule: boolean) {
  if (!line.trim()) return t('请填写条目或删除空行。', 'Fill in this entry or delete the empty row.')
  const parts = line.split(',').map(s => s.trim())
  const type = parts[0].toUpperCase()
  if (!rule) {
    if (parts.length > 1 && (types.includes(type) || /,(real|fake)-ip$/i.test(line.trim()))) {
      return t('这是规则格式。请改为域名条目，或切换到规则模式。', 'This looks like a rule. Enter a domain pattern or switch to Rule mode.')
    }
    return ''
  }
  if (parts.length === 1 && !types.includes(type)) {
    return t('需要规则而不是域名。请填写类型、值和结果，或切换到黑白名单。', 'Expected a rule, not a domain. Enter type, value and result, or switch to a domain list.')
  }
  if (!type) return t('请填写匹配类型。', 'Enter a match type.')
  if (!types.includes(type)) return ''
  const count = type === 'MATCH' ? 2 : 3
  if (parts.length > count) return '' // Extra parameters may belong to an extension.
  if (count === 3 && !parts[1]) return t('请填写匹配值。', 'Enter a match value.')
  if (parts.length !== count || !/^(real|fake)-ip$/i.test(parts[count - 1])) {
    return t('请补全规则，结果应为 real-ip 或 fake-ip。', 'Complete the rule with real-ip or fake-ip as its result.')
  }
  return ''
}

export interface Finding { message: string; blocking: boolean }
export function inspectFilter(doc: Document, baseline: Document) {
  const list = doc.get(filterKey)
  const mode = doc.has(modeKey) ? doc.get(modeKey) : 'blacklist'
  if (!isList(list) || !isOption(mode, modes)) return []
  const rule = mode === 'rule'
  const before = baseline.get(filterKey)
  // Compare occurrences, not positions: a move should not turn a pre-existing
  // problem into a new error, but duplicating it should. Recheck on syntax changes.
  const retained = new Map<string, number>()
  if (isList(before) && (baseline.get(modeKey) === 'rule') === rule &&
      (!baseline.has(modeKey) || isOption(baseline.get(modeKey), modes))) {
    for (const line of before) retained.set(line, (retained.get(line) ?? 0) + 1)
  }
  return list.map((line, index): Finding => {
    const count = retained.get(line) ?? 0
    if (count) retained.set(line, count - 1)
    const reason = invalid(line, rule)
    const label = t(`第 ${index + 1} 行：`, `Row ${index + 1}: `)
    if (reason) return { message: label + reason, blocking: !count }
    if (rule && /^\s*MATCH\s*,/i.test(line) && index < list.length - 1) {
      return { message: label + t('MATCH 会遮蔽后续所有规则，包括其他 MATCH。', 'MATCH shadows all later rules, including other MATCH entries.'), blocking: false }
    }
    if (rule && !splitRule(line)) {
      return { message: label + t('保留原文，未验证扩展语法。请在客户端确认。', 'Original text retained. Verify extended syntax in the client.'), blocking: false }
    }
    return { message: '', blocking: false }
  })
}
