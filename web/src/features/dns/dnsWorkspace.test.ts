// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'
import { compareDns, mergeDns, parseLocalDocument, displayDnsValue } from './dnsWorkspace'

// Pure semantic comparisons: no network, storage, or production configuration.
describe('DNS top-level three-way merge', () => {
  it('keeps independent local and remote changes, preserving opaque nested values and list order', () => {
    const base = { enable: true, nameserver: ['system'], extension: { deep: { id: 1 } }, fallback: ['old'] }
    const local = { ...base, nameserver: ['https://a.example/query#DIRECT&h3=true', 'system'] }
    const server = { ...base, extension: { deep: { id: 2 }, extra: [] }, fallback: [] }
    expect(compareDns(base, local, server).map(change => [change.key, change.kind])).toEqual([
      ['nameserver', 'local'], ['extension', 'server'], ['fallback', 'server'],
    ])
    const merged = mergeDns(base, local, server, {})
    expect(merged).toEqual({ ...server, nameserver: local.nameserver })
    expect(merged.extension).not.toBe(server.extension)
    expect(base.extension.deep.id).toBe(1)
  })

  it('treats double-changed nested values atomically, never combines unknown children', () => {
    const base = { extension: { a: 1, b: 1 } }
    const local = { extension: { a: 2, b: 1 } }
    const server = { extension: { a: 1, b: 2 } }
    expect(compareDns(base, local, server)[0].kind).toBe('conflict')
    expect(() => mergeDns(base, local, server, {})).toThrow('Unresolved DNS key: extension')
    expect(mergeDns(base, local, server, { extension: 'local' })).toEqual(local)
    expect(mergeDns(base, local, server, { extension: 'server' })).toEqual(server)
  })

  it('distinguishes deletion, false, explicit empty collections/string and null', () => {
    const base = { ipv6: true, fallback: ['old'], extension: { x: 1 }, empty: 'old', nullable: 1 }
    const local = { fallback: [], extension: {}, empty: '', nullable: null }
    const server = { ...base, ipv6: false, fallback: ['server'] }
    const changes = compareDns(base, local, server)
    expect(changes.find(change => change.key === 'ipv6')).toMatchObject({ kind: 'conflict', local: { present: false }, server: { present: true, value: false } })
    const merged = mergeDns(base, local, server, { ipv6: 'local', fallback: 'local' })
    expect(Object.hasOwn(merged, 'ipv6')).toBe(false)
    expect(merged).toEqual(local)
    expect(mergeDns(base, local, server, { ipv6: 'server', fallback: 'server' }).ipv6).toBe(false)
    expect(displayDnsValue({ present: true, value: [] })).toBe('[]')
    expect(displayDnsValue({ present: true, value: false })).toBe('false')
    expect(displayDnsValue({ present: false, value: undefined })).not.toBe('false')
  })

  it('accepts identical concurrent edits without a choice and retains extension keys as data', () => {
    const base = JSON.parse('{"__proto__":{"v":1},"constructor":"old","fallback":[]}')
    const local = JSON.parse('{"__proto__":{"v":2},"constructor":"new","fallback":[]}')
    const server = JSON.parse('{"__proto__":{"v":2},"constructor":"old","fallback":[]}')
    expect(compareDns(base, local, server)[0].kind).toBe('same')
    const merged = mergeDns(base, local, server, {})
    expect(Object.hasOwn(merged, '__proto__')).toBe(true)
    expect(merged.__proto__).toEqual({ v: 2 })
    expect(merged.constructor).toBe('new')
    expect(Object.getPrototypeOf(merged)).toBe(Object.prototype)
  })

  it('compares wrapped raw YAML without losing unknown keys, rejects invalid/cyclic input, and uses the enable toggle', () => {
    expect(parseLocalDocument('dns:\n  enable: true\n  fallback: []\n  extension:\n    date: 2026-11-29\n', false)).toEqual({ enable: false, fallback: [], extension: { date: '2026-11-29' } })
    for (const input of ['nameserver: [', '- not-a-map', 'dns: {}\nother: true', 'x: &x\n  cycle: *x']) {
      expect(() => parseLocalDocument(input, true)).toThrow()
    }
  })
})
