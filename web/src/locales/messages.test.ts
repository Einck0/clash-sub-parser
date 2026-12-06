import { describe, it, expect } from 'vitest'
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs'
import { dirname, resolve, join, relative } from 'node:path'
import ts from 'typescript'
import { zhCN, enUS } from './messages'
import { zh, en } from '../shared/i18n/messages'

function getLeafKeys(obj: Record<string, any>, prefix = ''): string[] {
  return Object.entries(obj).flatMap(([key, value]) => {
    const fullKey = prefix ? `${prefix}.${key}` : key
    return value && typeof value === 'object' && !Array.isArray(value) ? getLeafKeys(value, fullKey) : [fullKey]
  })
}

function getByPath(obj: Record<string, any>, key: string): any {
  return key.split('.').reduce((value, part) => value && value[part], obj)
}

function walkDir(dir: string): string[] {
  return readdirSync(dir).flatMap(item => {
    const full = join(dir, item)
    return statSync(full).isDirectory() ? walkDir(full) : /\.(vue|ts|js)$/.test(full) ? [full] : []
  })
}

// The native runner's cwd is web. Classify consumers by real local imports,
// not by features/ directory names (old and new pages temporarily coexist there).
const srcDir = resolve(process.cwd(), 'src')
const sources = new Map(walkDir(srcDir)
  .filter(file => !/\.(test|spec)\.[^.]+$/.test(file))
  .map(file => [file, readFileSync(file, 'utf8')] as const))
const catalogs = [
  { name: 'active framework', zh, en, entry: resolve(srcDir, 'main.ts'), provider: resolve(srcDir, 'shared/i18n/index.ts'), messages: resolve(srcDir, 'shared/i18n/messages.ts') },
  { name: 'retained legacy application', zh: zhCN, en: enUS, entry: resolve(srcDir, 'App.vue'), provider: resolve(srcDir, 'locales/index.ts'), messages: resolve(srcDir, 'locales/messages.ts') },
]
const dictionaries = new Set(catalogs.map(catalog => catalog.messages))

function resolveImport(file: string, specifier: string): string | undefined {
  if (!specifier.startsWith('.') && !specifier.startsWith('@/')) return undefined
  const clean = specifier.split(/[?#]/)[0]!
  const base = clean.startsWith('@/') ? resolve(srcDir, clean.slice(2)) : resolve(dirname(file), clean)
  const resolved = [base, ...['.ts', '.vue', '.js'].map(ext => base + ext), ...['index.ts', 'index.vue', 'index.js'].map(index => join(base, index))]
    .find(candidate => sources.has(candidate))
  if (resolved) return resolved
  // CSS/JSON/assets do not consume translation keys; missing modules must still fail.
  if (existsSync(base) && statSync(base).isFile() && !/\.(vue|ts|js)$/.test(base)) return undefined
  throw new Error(`Unresolved local import ${specifier} from ${relative(srcDir, file)}`)
}

const imports = new Map<string, string[]>()
for (const [file, content] of sources) {
  const script = file.endsWith('.vue')
    ? Array.from(content.matchAll(/<script\b[^>]*>([\s\S]*?)<\/script>/g), match => match[1]).join('\n')
    : content
  // TypeScript's native preprocessor recognizes static imports/re-exports and
  // literal dynamic imports used by both routers. It does not execute any module.
  imports.set(file, ts.preProcessFile(script, true, true).importedFiles
    .map(item => resolveImport(file, item.fileName)).filter((path): path is string => path !== undefined))
}
const reachability = new Map<string, Set<string>>()
function reachable(entry: string): Set<string> {
  const cached = reachability.get(entry)
  if (cached) return cached
  const result = new Set<string>()
  const pending = [entry]
  while (pending.length) {
    const file = pending.pop()!
    if (result.has(file)) continue
    result.add(file)
    pending.push(...(imports.get(file) ?? []))
  }
  reachability.set(entry, result)
  return result
}

function staticKeys(content: string): string[] {
  const calls = /\bt\(\s*['"]([a-zA-Z0-9_.-]+)['"]/g
  const labels = /(?:labelKey|titleKey):\s*['"]([a-zA-Z0-9_.-]+)['"]/g
  return [...content.matchAll(calls), ...content.matchAll(labels)].map(match => match[1]!)
}
const consumers = Array.from(sources, ([file, content]) => ({ file, keys: dictionaries.has(file) ? [] : staticKeys(content) }))
  .filter(consumer => consumer.keys.length > 0)

function owners(file: string) {
  const mountedBy = catalogs.filter(catalog => reachable(catalog.entry).has(file))
  if (mountedBy.length) return mountedBy
  // Retained standalone helpers can own a dictionary directly even when their
  // component is not mounted by a root. Do not silently discard these consumers.
  return catalogs.filter(catalog => reachable(file).has(catalog.provider))
}

describe('temporary application / dictionary ownership boundary', () => {
  it('connects each entry to its own provider without importing the other application provider', () => {
    for (const catalog of catalogs) {
      expect(reachable(catalog.entry).has(catalog.provider), catalog.name).toBe(true)
      for (const other of catalogs.filter(other => other !== catalog)) {
        expect(reachable(catalog.entry).has(other.provider), `${catalog.name} imports ${other.name}'s provider`).toBe(false)
      }
    }
  })
  it('assigns every static translated source to a real entry or direct dictionary consumer', () => {
    const unassigned = consumers.filter(consumer => owners(consumer.file).length === 0).map(consumer => relative(srcDir, consumer.file))
    expect(unassigned, 'Unowned i18n consumers must be connected explicitly, not skipped').toEqual([])
  })
})

describe.each(catalogs)('$name locale dictionaries', catalog => {
  it('keeps identical zh/en leaf keys without asymmetry', () => {
    const zhKeys = getLeafKeys(catalog.zh).sort()
    const enKeys = getLeafKeys(catalog.en).sort()
    expect(zhKeys.filter(key => !enKeys.includes(key)), 'en-US missing zh-CN keys').toEqual([])
    expect(enKeys.filter(key => !zhKeys.includes(key)), 'zh-CN missing en-US keys').toEqual([])
    expect(zhKeys.length).toBeGreaterThan(0)
    expect(zhKeys.length).toBe(enKeys.length)
  })
  it('has non-empty string values in both languages', () => {
    for (const key of getLeafKeys(catalog.zh)) {
      const zhValue = getByPath(catalog.zh, key)
      const enValue = getByPath(catalog.en, key)
      expect(typeof zhValue, `zh-CN ${key}`).toBe('string')
      expect(typeof enValue, `en-US ${key}`).toBe('string')
      expect(zhValue.trim().length, `zh-CN ${key} is blank`).toBeGreaterThan(0)
      expect(enValue.trim().length, `en-US ${key} is blank`).toBeGreaterThan(0)
    }
  })
  it('preserves named interpolation placeholders across languages', () => {
    const placeholders = /\{([a-zA-Z0-9_]+)\}/g
    for (const key of getLeafKeys(catalog.zh)) {
      const zhValue = getByPath(catalog.zh, key) as string
      const enValue = getByPath(catalog.en, key) as string
      expect(Array.from(enValue.matchAll(placeholders), match => match[1]).sort(), `Placeholder mismatch for ${key}`)
        .toEqual(Array.from(zhValue.matchAll(placeholders), match => match[1]).sort())
    }
  })
  it('covers every static t(...) and navigation key in its actual consumers', () => {
    const owned = consumers.filter(consumer => owners(consumer.file).includes(catalog))
    expect(owned.length, 'Dictionary checks must cover real consumers').toBeGreaterThan(0)
    const missing: string[] = []
    for (const { file, keys } of owned) {
      for (const key of keys) {
        if (getByPath(catalog.zh, key) === undefined) missing.push(`${relative(srcDir, file)}: zh-CN ${key}`)
        if (getByPath(catalog.en, key) === undefined) missing.push(`${relative(srcDir, file)}: en-US ${key}`)
      }
    }
    expect(missing).toEqual([])
  })
})
