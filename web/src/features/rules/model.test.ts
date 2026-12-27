import { describe, expect, it } from 'vitest'
import { filterRules, reordered, type Category, type Filters, type Rule } from './model'

const categories: Category[] = [
  { id: 'cat-stream', name: 'Streaming', sort_order: 10 },
  { id: 'cat-other', name: 'Streaming', sort_order: 20 },
  { id: 'cat-direct', name: 'Direct', sort_order: 30 },
]

const rules: Rule[] = [
  {
    id: 'r-domain',
    revision_id: 'rev-1',
    category_id: 'cat-stream',
    category: 'Streaming',
    name: 'video domains',
    expression: 'domain-suffix,example.com',
    target_group_id: 'group-stream',
    position: 4,
    enabled: true,
  },
  {
    id: 'r-match',
    revision_id: 'rev-1',
    category: 'Streaming',
    name: 'fallback',
    expression: 'MATCH,DIRECT',
    builtin_target: 'DIRECT',
    position: 0,
    enabled: false,
  },
  {
    id: 'r-ip',
    revision_id: 'rev-1',
    category_id: 'cat-other',
    category: 'Streaming',
    name: 'office network',
    expression: 'IP-CIDR,10.0.0.0/8,no-resolve',
    target_group_id: 'group-direct',
    position: 2,
    enabled: true,
  },
  {
    id: 'r-direct',
    revision_id: 'rev-1',
    category_id: 'cat-direct',
    category: 'Direct',
    name: 'lan only',
    expression: 'DOMAIN-SUFFIX,lan',
    builtin_target: 'DIRECT',
    position: 1,
    enabled: true,
  },
]

const filters = (overrides: Partial<Filters> = {}): Filters => ({
  category: [],
  type: [],
  target: [],
  enabled: '',
  search: '',
  ...overrides,
})

describe('filterRules', () => {
  it('uses category IDs as authoritative and falls back to the name only when ID is absent', () => {
    expect(filterRules(rules, categories, filters({ category: ['cat-stream'] })).map((rule) => rule.id)).toEqual(['r-domain', 'r-match'])
    expect(filterRules(rules, categories, filters({ category: ['cat-other'] })).map((rule) => rule.id)).toEqual(['r-ip'])
  })

  it('applies OR within each dimension and AND across dimensions', () => {
    const result = filterRules(rules, categories, filters({
      type: ['DOMAIN-SUFFIX', 'IP-CIDR'],
      target: ['group-stream', 'group-direct'],
      enabled: 'true',
    }))
    expect(result.map((rule) => rule.id)).toEqual(['r-domain', 'r-ip'])
  })

  it('matches uppercase rule types and builtin targets', () => {
    expect(filterRules(rules, categories, filters({ type: ['DOMAIN-SUFFIX'] })).map((rule) => rule.id)).toEqual(['r-domain', 'r-direct'])
    expect(filterRules(rules, categories, filters({ type: ['MATCH'] })).map((rule) => rule.id)).toEqual(['r-match'])
    expect(filterRules(rules, categories, filters({ target: ['DIRECT'] })).map((rule) => rule.id)).toEqual(['r-match', 'r-direct'])
  })

  it('supports enabled true, false, and the empty no-filter state', () => {
    expect(filterRules(rules, categories, filters({ enabled: 'true' })).every((rule) => rule.enabled)).toBe(true)
    expect(filterRules(rules, categories, filters({ enabled: 'false' })).map((rule) => rule.id)).toEqual(['r-match'])
    expect(filterRules(rules, categories, filters()).map((rule) => rule.id)).toEqual(rules.map((rule) => rule.id))
  })

  it('searches free text in names and compound expressions without changing source order', () => {
    expect(filterRules(rules, categories, filters({ search: 'EXAMPLE.COM' })).map((rule) => rule.id)).toEqual(['r-domain'])
    expect(filterRules(rules, categories, filters({ search: 'no-resolve' })).map((rule) => rule.id)).toEqual(['r-ip'])
    expect(filterRules(rules, categories, filters({ search: 'video' })).map((rule) => rule.id)).toEqual(['r-domain'])
  })

  it('returns all rules for empty selections and none for a non-match', () => {
    expect(filterRules(rules, categories, filters({ category: ['missing'] }))).toEqual([])
    expect(filterRules(rules, categories, filters({ search: 'does-not-exist' }))).toEqual([])
    expect(filterRules(rules, categories, filters({ category: [], type: [], target: [] }))).toEqual(rules)
  })

  it('does not mutate rules while filtering compound expressions', () => {
    const before = structuredClone(rules)
    filterRules(rules, categories, filters({ type: ['IP-CIDR'], search: 'office' }))
    expect(rules).toEqual(before)
  })
})

describe('reordered', () => {
  it('swaps by full array index and returns every ID without mutating input', () => {
    const input = [rules[0], rules[1], rules[2]]
    const before = structuredClone(input)

    expect(reordered(input, 'r-match', 1)).toEqual(['r-domain', 'r-ip', 'r-match'])
    expect(reordered(input, 'r-ip', -1)).toEqual(['r-domain', 'r-ip', 'r-match'])
    expect(input).toEqual(before)
  })

  it('guards missing IDs and both ends of the list', () => {
    const input = [rules[0], rules[1], rules[2]]
    expect(reordered(input, 'r-domain', -1)).toEqual(['r-domain', 'r-match', 'r-ip'])
    expect(reordered(input, 'r-ip', 1)).toEqual(['r-domain', 'r-match', 'r-ip'])
    expect(reordered(input, 'unknown', 1)).toEqual(['r-domain', 'r-match', 'r-ip'])
  })
})
