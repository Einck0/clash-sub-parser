import { Document as YamlDocument, Scalar, isAlias, isDocument, isMap, isNode, isScalar, isSeq, parseDocument, type Node } from 'yaml'

/** Ordered YAML nodes are execution authority. toJSON() is display-only. */
export type Document = YamlDocument
export type Choice = 'local' | 'server'
export interface Cell { present: boolean; value: Document | null }
export interface Change { id: string; key: string | null; base: Cell; local: Cell; server: Cell; kind: 'local' | 'server' | 'same' | 'conflict' }
export const mapping = (value: unknown): value is Record<string, unknown> => value !== null && typeof value === 'object' && !Array.isArray(value)
export const choiceId = (key: string | null) => JSON.stringify(key)

/** Snapshot cloning is not an executable-document constructor. */
export function clone<T>(value: T, ancestors = new WeakSet<object>()): T {
  if (isDocument(value)) return value.clone() as T
  if (value === null || typeof value !== 'object') return value
  if (ancestors.has(value)) throw new Error('recursive_yaml')
  ancestors.add(value)
  try {
    return (Array.isArray(value) ? value.map(v => clone(v, ancestors)) : Object.fromEntries(Object.entries(value).map(([k, v]) => [k, clone(v, ancestors)]))) as T
  } finally { ancestors.delete(value) }
}
function checkNode(node: unknown, depth = 0): void {
  if (depth > 64) throw new Error('yaml_depth')
  if (isAlias(node)) throw new Error('yaml_alias_unsupported')
  if (isMap(node)) {
    for (const pair of node.items) {
      if (!isScalar(pair.key) || typeof pair.key.value !== 'string') throw new Error('string_key_required')
      checkNode(pair.value, depth + 1)
    }
  } else if (isSeq(node)) node.items.forEach(item => checkNode(item, depth + 1))
}
function root(doc: Document) {
  if (!isMap(doc.contents)) throw new Error('mapping_required')
  return doc.contents
}
function read(raw: string): Document {
  // BigInt avoids silently rounding untouched unknown integer values. The AST,
  // not a JSON conversion, is retained and serialized for all executable paths.
  const doc = parseDocument(raw, { schema: 'core', intAsBigInt: true, uniqueKeys: true, merge: false })
  if (doc.errors.length) throw new Error('invalid_yaml')
  root(doc); checkNode(doc.contents)
  return doc
}
// YAMLMap.set retains raw inputs; every mutation must create nodes so key
// traversal, equality and ordered merging see the same tree as parsed YAML.
function putValue(doc: Document, key: string, value: unknown): void {
  doc.set(new Scalar(key), isDocument(value) ? value.contents?.clone() ?? null : doc.createNode(value))
}
export function parse(raw: string, enabled: boolean): Document {
  const doc = read(raw)
  if (doc.has('dns')) {
    const wrapper = doc.get('dns', true)
    if (root(doc).items.length !== 1 || !isMap(wrapper)) throw new Error('dns_wrapper')
    doc.contents = wrapper.clone() as Node
  }
  putValue(doc, 'enable', enabled)
  return doc
}
export const parseMapping = (raw: string): Document => read(raw)
export const stringify = (doc: Document): string => doc.toString({ indent: 2, lineWidth: 0 })
export const projection = (doc: Document): Record<string, unknown> => doc.toJSON() as Record<string, unknown>
export function effective(doc: Document, enabled: boolean): Document { const next = doc.clone(); putValue(next, 'enable', enabled); return next }
export function setValue(doc: Document, key: string, value: unknown): Document {
  const next = doc.clone()
  putValue(next, key, value)
  return next
}
export function removeValue(doc: Document, key: string): Document { const next = doc.clone(); next.delete(key); return next }
export function keys(doc: Document): string[] {
  return root(doc).items.map(pair => {
    if (!isScalar(pair.key) || typeof pair.key.value !== 'string') throw new Error('string_key_required')
    return pair.key.value
  })
}
function subtree(node: unknown): Document {
  const doc = new YamlDocument()
  doc.contents = isNode(node) ? node.clone() as Node : doc.createNode(node)
  return doc
}
export function fieldDocument(doc: Document, key: string): Document | null { return doc.has(key) ? subtree(doc.get(key, true)) : null }

// Pair order is data, not formatting: nameserver-policy has first-match semantics.
// Treat every unknown mapping with the same ordered rule; comments/quoting are not
// part of the equality signature. Integer-like keys remain ordered AST pairs.
function signature(node: unknown): unknown {
  if (isMap(node)) return ['map', node.tag ?? 'tag:yaml.org,2002:map', node.items.map(pair => [signature(pair.key), signature(pair.value)])]
  if (isSeq(node)) return ['seq', node.tag ?? 'tag:yaml.org,2002:seq', node.items.map(signature)]
  if (isScalar(node)) {
    const value = node.value
    const kind = value === null ? 'null' : typeof value === 'bigint' || typeof value === 'number' && Number.isInteger(value) ? 'int' : typeof value === 'number' ? 'float' : typeof value === 'boolean' ? 'bool' : 'str'
    return ['scalar', node.tag ?? `tag:yaml.org,2002:${kind}`, String(value)]
  }
  return ['empty']
}
export const equal = (a: Document, b: Document): boolean => JSON.stringify(signature(a.contents)) === JSON.stringify(signature(b.contents))
function same(a: Cell, b: Cell): boolean { return a.present === b.present && (!a.present || !!a.value && !!b.value && equal(a.value, b.value)) }
function change(key: string | null, base: Cell, local: Cell, server: Cell): Change[] {
  if (same(base, local) && same(base, server)) return []
  const kind: Change['kind'] = same(local, server) ? 'same' : same(base, server) ? 'local' : same(base, local) ? 'server' : 'conflict'
  return [{ id: choiceId(key), key, base, local, server, kind }]
}
export function compare(base: Document, local: Document, server = base): Change[] {
  const cell = (doc: Document, key: string): Cell => ({ present: doc.has(key), value: fieldDocument(doc, key) })
  const fields = [...new Set([...keys(base), ...keys(local), ...keys(server)])].flatMap(key => change(key, cell(base, key), cell(local, key), cell(server, key)))
  const order = (doc: Document): Cell => ({ present: true, value: new YamlDocument(keys(doc)) })
  return [...fields, ...change(null, order(base), order(local), order(server))]
}
export function merge(base: Document, local: Document, server: Document, choices: Record<string, Choice>): Document {
  const result = base.clone()
  let order = keys(base)
  for (const c of compare(base, local, server)) {
    if (c.kind === 'conflict' && !Object.hasOwn(choices, c.id)) throw new Error('unresolved')
    const selected = c.kind === 'server' || (c.kind === 'conflict' && choices[c.id] === 'server') ? c.server : c.local
    if (c.key === null) order = selected.value!.toJSON() as string[]
    else if (selected.present) putValue(result, c.key, selected.value!)
    else result.delete(c.key)
  }
  const pairs = root(result).items
  // Retain selected mapping order, then append surviving independently added keys
  // in their existing order; never sort or reconstruct any nested map from JSON.
  const rank = [...order, ...keys(result).filter(key => !order.includes(key))]
  root(result).items = rank.flatMap(key => pairs.filter(pair => isScalar(pair.key) && pair.key.value === key))
  return result
}
