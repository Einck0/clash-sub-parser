import { describe, expect, it } from 'vitest'
import { createPageCollector } from './pageCollector'

describe('createPageCollector', () => {
  const create = () => createPageCollector<{ id: string }>(row => row.id, () => 'Incomplete page snapshot')

  it('publishes only uniquely identified pages with one stable total', () => {
    const pages = create()
    expect(pages.append([{ id: 'a' }, { id: 'b' }], 3)).toBe(false)
    expect(pages.append([{ id: 'c' }], 3)).toBe(true)
    expect(pages.items.map(row => row.id)).toEqual(['a', 'b', 'c'])
  })

  it.each([
    { page: [{ id: 'a' }], total: -1 },
    { page: [{ id: 'a' }, { id: 'a' }], total: 2 },
    { page: [{ id: '' }], total: 1 },
    { page: [{ id: 'a' }], total: 0 },
    { page: [], total: undefined },
    { page: [], total: 1.5 },
  ])('rejects malformed pages without appending any of them', ({ page, total }) => {
    const pages = create()
    expect(() => pages.append(page, total)).toThrow('Incomplete page snapshot')
    expect(pages.items).toEqual([])
  })

  it('rejects a changing total and a stalled empty page', () => {
    const pages = create()
    pages.append([{ id: 'a' }], 2)
    expect(() => pages.append([{ id: 'b' }], 3)).toThrow('Incomplete page snapshot')
    expect(() => pages.append([{ id: 'a' }], 2)).toThrow('Incomplete page snapshot')
    expect(() => pages.append([], 2)).toThrow('Incomplete page snapshot')
    expect(pages.items.map(row => row.id)).toEqual(['a'])
  })

  it('accepts a valid empty snapshot', () => {
    const pages = create()
    expect(pages.append([], 0)).toBe(true)
    expect(pages.items).toEqual([])
  })
})
