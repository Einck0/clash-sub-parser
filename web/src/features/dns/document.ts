import { load, YAMLException, type State } from 'js-yaml'
import { t } from '@/locale'

// DNS policies are ordered. Even Object.keys on an otherwise untouched YAML
// object puts integer-looking domain keys first. Capture pairs at parse time.
export type Document = Map<string, Value>
export type Value = string | boolean | number | null | Literal | Document | Value[]
class Literal {
  constructor(readonly text: string) {}
}
interface EventNode { original: unknown; value: Value }
interface Frame { start: number; children: EventNode[] }
export const bytes = (s: string) => new TextEncoder().encode(s).length

export class DocumentError extends Error {
  constructor(public issue: 'size' | 'depth' | 'alias' | 'keys' | 'root' | 'enable' | 'syntax' | 'duplicate' | 'unsupported', public line?: number) {
    super(issue)
  }
}
export function explain(error: unknown) {
  if (!(error instanceof DocumentError)) return t('请检查 YAML。', 'Check the YAML.')
  const reason = {
    size: t('YAML 不能超过 64 KiB。', 'YAML must not exceed 64 KiB.'),
    depth: t('嵌套不能超过 64 层。', 'Maximum nesting depth is 64.'),
    alias: t('请展开 YAML 别名。', 'Expand YAML aliases.'),
    keys: t('映射键必须是字符串。', 'Mapping keys must be strings.'),
    root: t('需要一份映射文档，可仅用 dns 包裹。', 'Use one mapping, optionally wrapped in dns alone.'),
    enable: t('enable 必须为布尔值。', 'enable must be a boolean.'),
    syntax: t('请检查单文档 YAML 语法。', 'Check the single-document YAML syntax.'),
    duplicate: t('请移除重复键。', 'Remove duplicate keys.'),
    unsupported: t('无法安全转换，请改用普通映射、列表和标量。', 'Cannot convert safely. Use ordinary mappings, sequences and scalars.'),
  }[error.issue]
  return error.line ? `${t('行', 'Line')} ${error.line}: ${reason}` : reason
}

function collect(state: State, { start, children }: Frame): Value {
  const source = state.input.slice(start, state.position).replace(/^(?:\s|#[^\r\n]*)+/, '').trimEnd()
  const original: unknown = state.result
  // The loader speculatively parses a block's first item as a possible key.
  if (children.length === 1 && Object.is(children[0].original, original)) return children[0].value
  if (!state.kind) {
    if (source.startsWith('*') || original != null) throw new DocumentError('alias', state.line + 1)
    return null
  }
  if (state.kind === 'scalar') {
    if (original === null || typeof original === 'boolean') return original
    if (typeof original === 'string') return original
    if (typeof original === 'number' && Number.isSafeInteger(original) && String(original) === source) return original
    // Do not round long numbers, turn 1.0 into an integer or convert a date to UTC.
    if ((typeof original === 'number' || original instanceof Date) && !/[\r\n]/.test(source)) return new Literal(source)
    throw new DocumentError('unsupported')
  }
  let i = 0
  function take(value: unknown): Value {
    if (i < children.length && Object.is(children[i].original, value)) return children[i++].value
    if (value === null) return null // implicit empty item
    throw new DocumentError('unsupported')
  }
  if (Array.isArray(original)) return original.map(take)
  if (!original || typeof original !== 'object') throw new DocumentError('unsupported')
  const pairs = new Map<string, Value>()
  while (i < children.length) {
    const key = children[i++].value
    if (typeof key !== 'string' || !Object.hasOwn(original, key)) throw new DocumentError('keys')
    if (pairs.has(key)) throw new DocumentError('duplicate')
    pairs.set(key, take((original as Record<string, unknown>)[key]))
  }
  if (Object.keys(original).length !== pairs.size) throw new DocumentError('unsupported')
  return pairs
}

export function parse(raw: string): Document {
  if (bytes(raw) > 65536) throw new DocumentError('size')
  const stack: Frame[] = []
  const roots: Value[] = []
  try {
    load(raw, {
      listener(event, state) {
        if (event === 'open') {
          if (stack.length > 130) throw new DocumentError('depth')
          stack.push({ start: state.position, children: [] })
          return
        }
        const value = collect(state, stack.pop()!)
        if (stack.length) stack[stack.length - 1].children.push({ original: state.result, value })
        else roots.push(value)
      },
    })
  } catch (e) {
    if (e instanceof DocumentError) throw e
    if (e instanceof YAMLException) throw new DocumentError(e.reason?.includes('duplicated') ? 'duplicate' : 'syntax', e.mark?.line == null ? undefined : e.mark.line + 1)
    throw new DocumentError('syntax')
  }
  function depth(node: Value, level: number) {
    if (level > 64) throw new DocumentError('depth')
    if (node instanceof Map || Array.isArray(node)) for (const v of node.values()) depth(v, level + 1)
  }
  const root = roots[0]
  if (roots.length !== 1 || !(root instanceof Map)) throw new DocumentError('root')
  depth(root, 0)
  const result = root.has('dns') ? (root.size === 1 && root.get('dns')) : root
  if (!(result instanceof Map)) throw new DocumentError('root')
  if (result.has('enable') && typeof result.get('enable') !== 'boolean') throw new DocumentError('enable')
  return result
}

function formatKey(key: string) {
  return /^[a-zA-Z][\w-]*$/.test(key) && !/^(true|false|null|yes|no|on|off)$/i.test(key) ? key : JSON.stringify(key)
}
export function format(value: Value, indent = ''): string {
  function row(prefix: string, child: Value) {
    const block = (child instanceof Map && child.size) || (Array.isArray(child) && child.length)
    return indent + prefix + (block ? '\n' : ' ') + format(child, indent + '  ')
  }
  if (value instanceof Map) return Array.from(value, ([key, v]) => row(formatKey(key) + ':', v)).join('\n') || '{}'
  if (Array.isArray(value)) return value.map(v => row('-', v)).join('\n') || '[]'
  if (value instanceof Literal) return value.text
  return JSON.stringify(value)
}
export const print = (doc: Document) => format(doc) + '\n'
export function effective(raw: string, enabled: boolean) {
  return parse(raw).set('enable', enabled)
}
export function changes(a: Document, b: Document) {
  return Array.from(new Set([...a.keys(), ...b.keys()])).filter(k => !same(a.get(k), b.get(k)))
}
export function same(a?: Value, b?: Value) {
  return a === b || (a !== undefined && b !== undefined && format(a) === format(b))
}
