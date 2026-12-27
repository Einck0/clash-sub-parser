import { describe, expect, it } from 'vitest'
import { parse, print } from './document'
const nestedDocument = (levels: number) => `${'['.repeat(levels)}${']'.repeat(levels)}\n`

describe('ordered DNS document', () => {
  it('unwraps a sole dns mapping and preserves nested data and mapping order through edits', () => {
    const doc = parse(`dns:
  enable: true
  nameserver-policy:
    example.test: [system]
    '+.example.test': [https://resolver.invalid/query#DIRECT]
  extension:
    '10': ten
    '2': two
    list: [false, 42, null, { only: value }]
    single: { key: value }
    date: 2026-12-27
    ratio: 1.0
    huge: 9007199254740993123456789
    star: "*literal"
  remove-me: old
`)
    expect([...doc.keys()]).toEqual(['enable', 'nameserver-policy', 'extension', 'remove-me'])
    const policy = doc.get('nameserver-policy') as Map<string, unknown>
    const extension = doc.get('extension') as Map<string, unknown>
    expect([...policy.keys()]).toEqual(['example.test', '+.example.test'])
    expect([...extension.keys()]).toEqual(['10', '2', 'list', 'single', 'date', 'ratio', 'huge', 'star'])
    expect(extension.get('list')).toEqual([false, 42, null, new Map([['only', 'value']])])
    expect(extension.get('single')).toEqual(new Map([['key', 'value']]))
    expect(extension.get('star')).toBe('*literal')
    expect(print(parse(print(doc)))).toContain('ratio: 1.0')
    expect(print(parse(print(doc)))).toContain('date: 2026-12-27')
    expect(print(parse(print(doc)))).toContain('huge: 9007199254740993123456789')
    doc.set('enable', false)
    doc.delete('remove-me')
    doc.set('added', 'new')
    const roundTrip = parse(print(doc))
    expect([...roundTrip.keys()]).toEqual(['enable', 'nameserver-policy', 'extension', 'added'])
    expect(roundTrip.get('enable')).toBe(false)
    expect(roundTrip.get('added')).toBe('new')
    expect(roundTrip.get('extension')).toEqual(extension)
    expect([...(roundTrip.get('extension') as Map<string, unknown>).keys()]).toEqual(['10', '2', 'list', 'single', 'date', 'ratio', 'huge', 'star'])
    expect([...(roundTrip.get('nameserver-policy') as Map<string, unknown>).keys()]).toEqual(['example.test', '+.example.test'])
    expect(print(parse(print(roundTrip)))).toBe(print(roundTrip))
  })

  it('preserves special property names and empty, absent and null values as data', () => {
    const doc = parse('__proto__: { nested: true }\nconstructor: ""\nempty: []\nnullable: null\n')
    const result = parse(print(doc))
    expect(result.get('__proto__')).toEqual(new Map([['nested', true]]))
    expect(result.get('constructor')).toBe('')
    expect(result.get('empty')).toEqual([])
    expect(result.get('nullable')).toBeNull()
    expect(result.has('absent')).toBe(false)
  })

  it('accepts the 64-level nesting boundary and preserves quoted literal asterisks', () => {
    const doc = parse(`value: ${nestedDocument(64)}`)
    expect(doc.get('value')).toBeDefined()
    const star = parse('star: "*literal"\nquoted: "10"\n')
    expect(star.get('star')).toBe('*literal')
    expect(print(parse(print(star)))).toBe(print(star))
  })

  it.each([
    ['duplicate root key', 'x: 1\nx: 2\n'],
    ['duplicate nested key', 'x:\n  a: 1\n  a: 2\n'],
    ['non-string key', '10: value\n'],
    ['nested non-string key', 'x:\n  false: value\n'],
    ['alias', 'x: &item { value: 1 }\ny: *item\n'],
    ['alias to null', 'x: &nil null\ny: *nil\n'],
    ['multiple documents', 'x: 1\n---\ny: 2\n'],
    ['invalid YAML', 'x: [\n'],
    ['non-mapping root', '- item\n'],
    ['mixed wrapper', 'dns: {}\nother: true\n'],
    ['non-mapping wrapper', 'dns: []\n'],
    ['depth over 64', `x: ${nestedDocument(65)}`],
    ['over 64 KiB in UTF-8', `x: ${'界'.repeat(21845)}\n`],
  ])('rejects %s', (_name, raw) => {
    expect(() => parse(raw)).toThrow()
  })
})
