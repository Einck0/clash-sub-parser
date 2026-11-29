import yaml from 'js-yaml'
import { uiText } from '../../locales/redesign'

export type DnsDocument = Record<string, unknown>
export type DnsChoice = 'local' | 'server'
export interface DnsValue { present: boolean; value: unknown }
export interface DnsChange {
  key: string
  base: DnsValue
  local: DnsValue
  server: DnsValue
  kind: 'local' | 'server' | 'same' | 'conflict'
}

export function deepEqual(a: unknown, b: unknown): boolean {
  if (a === b) return true
  if (typeof a !== 'object' || a === null || typeof b !== 'object' || b === null) return false
  if (Array.isArray(a) !== Array.isArray(b)) return false
  if (Array.isArray(a) && Array.isArray(b)) return a.length === b.length && a.every((v, i) => deepEqual(v, b[i]))
  const left = Object.keys(a)
  return left.length === Object.keys(b).length && left.every(key => Object.hasOwn(b, key) && deepEqual((a as DnsDocument)[key], (b as DnsDocument)[key]))
}

export function cloneValue<T>(val: T, ancestors = new WeakSet<object>()): T {
  if (val === null || typeof val !== 'object') return val
  if (ancestors.has(val)) throw new Error(uiText('DNS YAML 不支持递归引用', 'DNS YAML does not support recursive references'))
  ancestors.add(val)
  try {
    if (Array.isArray(val)) return val.map(item => cloneValue(item, ancestors)) as unknown as T
    // Unknown keys (including __proto__) must remain own data properties.
    return Object.fromEntries(Object.entries(val).map(([key, value]) => [key, cloneValue(value, ancestors)])) as unknown as T
  } finally {
    ancestors.delete(val)
  }
}

export function effectiveConfig(config: DnsDocument, enabled: boolean): DnsDocument {
  return { ...cloneValue(config), enable: enabled }
}

// This parser is only for local comparison. The server remains the validation authority.
export function parseLocalDocument(raw: string, enabled: boolean): DnsDocument {
  let value: unknown = yaml.load(raw, { schema: yaml.JSON_SCHEMA })
  const mapping = (v: unknown): v is DnsDocument => typeof v === 'object' && v !== null && !Array.isArray(v)
  if (!mapping(value)) throw new Error(uiText('草稿必须是 YAML 键值映射', 'Draft must be a YAML mapping'))
  if (Object.hasOwn(value, 'dns')) {
    if (Object.keys(value).length !== 1 || !mapping(value.dns)) throw new Error(uiText('dns 包装只能包含 DNS 映射', 'The dns wrapper must contain only a DNS mapping'))
    value = value.dns
  }
  return effectiveConfig(value as DnsDocument, enabled)
}

function cell(doc: DnsDocument, key: string): DnsValue {
  return { present: Object.hasOwn(doc, key), value: doc[key] }
}
function same(a: DnsValue, b: DnsValue): boolean {
  return a.present === b.present && (!a.present || deepEqual(a.value, b.value))
}

// Deliberately atomic at the top-level key: merging an unknown nested object's
// members independently could produce a configuration neither author intended.
export function compareDns(base: DnsDocument, local: DnsDocument, server: DnsDocument = base): DnsChange[] {
  return [...new Set([...Object.keys(base), ...Object.keys(local), ...Object.keys(server)])].flatMap(key => {
    const b = cell(base, key), l = cell(local, key), s = cell(server, key)
    if (same(b, l) && same(b, s)) return []
    const kind: DnsChange['kind'] = same(l, s) ? 'same' : same(b, s) ? 'local' : same(b, l) ? 'server' : 'conflict'
    return [{ key, base: b, local: l, server: s, kind }]
  })
}

export function mergeDns(base: DnsDocument, local: DnsDocument, server: DnsDocument, choices: Record<string, DnsChoice>): DnsDocument {
  const result = cloneValue(base)
  for (const change of compareDns(base, local, server)) {
    if (change.kind === 'conflict' && !Object.hasOwn(choices, change.key)) throw new Error(`Unresolved DNS key: ${change.key}`)
    const selected = change.kind === 'server' || (change.kind === 'conflict' && choices[change.key] === 'server') ? change.server : change.local
    if (selected.present) Object.defineProperty(result, change.key, { value: cloneValue(selected.value), enumerable: true, writable: true, configurable: true })
    else delete result[change.key]
  }
  return result
}

export function displayDnsValue(value: DnsValue): string {
  if (!value.present) return uiText('未配置（键不存在）', 'Unset (key absent)')
  return yaml.dump(value.value, { indent: 2, noRefs: true, lineWidth: -1 }).trimEnd()
}
