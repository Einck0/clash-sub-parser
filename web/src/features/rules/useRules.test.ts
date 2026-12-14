import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useRules } from './useRules'
import { api } from '../../api/client'
import type { RuleCategory, PolicyRuleView, ListRulesResponse } from './rulesTypes'

describe('useRules composable', () => {
  const mockCategories: RuleCategory[] = [
    { id: 'cat-2', name: 'Streaming', sort_order: 20 },
    { id: 'cat-1', name: 'Direct/LAN', sort_order: 10 },
    { id: 'cat-3', name: 'Final Match', sort_order: 100 },
  ]

  const mockRules: PolicyRuleView[] = [
    {
      id: 'rule-1',
      revision_id: 'rev-1',
      category_id: 'cat-1',
      category: 'Direct/LAN',
      name: 'LAN IP',
      builtin_target: 'DIRECT',
      expression: 'IP-CIDR,192.168.0.0/16,no-resolve',
      position: 1,
      enabled: true,
    },
    {
      id: 'rule-2',
      revision_id: 'rev-1',
      category_id: 'cat-2',
      category: 'Streaming',
      name: 'YouTube',
      target_group_id: 'grp-media',
      expression: 'DOMAIN-SUFFIX,youtube.com',
      position: 2,
      enabled: true,
    },
    {
      id: 'rule-3',
      revision_id: 'rev-1',
      category_id: 'cat-3',
      category: 'Final Match',
      name: 'Final Catch-all',
      target_group_id: 'grp-proxy',
      expression: 'MATCH',
      position: 3,
      enabled: true,
    },
  ]

  const mockGroups = [
    { id: 'grp-media', name: 'Media Group', group_type: 'select' },
    { id: 'grp-proxy', name: 'Proxy Group', group_type: 'urltest' },
  ]

  beforeEach(() => {
    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/policies/categories') {
        return [...mockCategories]
      }
      if (path === '/api/v1/policies/rules') {
        const resp: ListRulesResponse = {
          revision_id: 'rev-1',
          policy_rules: [...mockRules],
          total: mockRules.length,
        }
        return resp
      }
      if (path === '/api/v1/policies/groups') {
        return { items: [...mockGroups], total: mockGroups.length }
      }
      if (path === '/api/v1/policies/validate') {
        return { valid: true, revision_id: 'rev-1', issues: [] }
      }
      return []
    })

    vi.spyOn(api, 'post').mockImplementation(async (path: string, body?: any) => {
      if (path === '/api/v1/policies/categories') {
        return { id: 'cat-new', ...body }
      }
      if (path === '/api/v1/policies/rules') {
        return { id: 'rule-new', ...body }
      }
      if (path === '/api/v1/policies/rules/backfill') {
        return { count: 470, status: 'backfilled' }
      }
      return {}
    })

    vi.spyOn(api, 'put').mockImplementation(async (_path: string, body?: any) => {
      return body || {}
    })

    vi.spyOn(api, 'delete').mockImplementation(async () => {
      return {}
    })
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('loads categories, rules, and groups, sorting categories by sort_order ASC', async () => {
    const rulesState = useRules()
    await rulesState.loadData()

    expect(rulesState.totalCategoriesCount.value).toBe(3)
    expect(rulesState.totalRulesCount.value).toBe(3)

    // Sorted categories should be cat-1 (10), cat-2 (20), cat-3 (100)
    expect(rulesState.sortedCategories.value.map((c) => c.id)).toEqual(['cat-1', 'cat-2', 'cat-3'])

    // Rules by category map
    const cat1Rules = rulesState.rulesByCategory.value.map.get('cat-1')
    expect(cat1Rules).toBeDefined()
    expect(cat1Rules!.length).toBe(1)
    expect(cat1Rules![0].id).toBe('rule-1')

    // Final match in cat-3
    const cat3Rules = rulesState.rulesByCategory.value.map.get('cat-3')
    expect(cat3Rules).toBeDefined()
    expect(cat3Rules![0].expression).toBe('MATCH')
  })

  it('retains malformed rule/category snapshots and reports target metadata failures separately', async () => {
    const state = useRules()
    await state.loadData()
    const ruleTime = state.syncedAt.value.rules
    vi.mocked(api.get).mockImplementation(async (path: string) => {
      if (path.endsWith('/groups')) throw new Error('target metadata offline')
      return null
    })
    await expect(state.loadData()).rejects.toThrow()
    expect(state.rules.value).toHaveLength(mockRules.length)
    expect(state.categories.value).toHaveLength(mockCategories.length)
    expect(state.groups.value).toHaveLength(mockGroups.length)
    expect(state.groupsError.value).toContain('target metadata offline')
    expect(state.syncedAt.value.rules).toBe(ruleTime)
  })

  it('indexes category names without overriding an existing category ID', async () => {
    const state = useRules()
    await state.loadData()
    state.rules.value = [
      { ...mockRules[0], id: 'by-name', category_id: undefined, category: 'Streaming' },
      { ...mockRules[0], id: 'by-id', category_id: 'cat-1', category: 'Streaming' },
      { ...mockRules[0], id: 'missing-id', category_id: 'deleted', category: 'Streaming' },
    ]
    expect(state.categoryRulesCountMap.value.get('cat-2')).toBe(1)
    expect(state.rulesByCategory.value.map.get('cat-1')?.map(rule => rule.id)).toEqual(['by-id'])
    expect(state.rulesByCategory.value.uncategorized.map(rule => rule.id)).toEqual(['missing-id'])
  })

  it('retains target names when a paginated refresh changes the reported total', async () => {
    const state = useRules()
    state.groups.value = [{ id: 'old-group', name: 'Last complete snapshot' }]
    vi.mocked(api.get).mockImplementation(async (path, options) => {
      if (path !== '/api/v1/policies/groups') return []
      return options?.params?.page === 1
        ? { items: [{ id: 'new-one', name: 'New one' }], total: 2 }
        : { items: [{ id: 'new-two', name: 'New two' }], total: 3 }
    })

    await state.fetchGroups()

    expect(state.groups.value).toEqual([{ id: 'old-group', name: 'Last complete snapshot' }])
    expect(state.groupsError.value).toBeTruthy()
  })

  it.each(['success', 'failure'] as const)('ignores an older target-group %s after a newer complete snapshot, including its sync timestamp', async outcome => {
    const state = useRules()
    const current = { id: 'current', name: 'Current target', group_type: 'select' }
    let finishOld!: (value: unknown) => void
    let failOld!: (reason: Error) => void
    const get = vi.mocked(api.get)
      .mockImplementationOnce(() => new Promise((resolve, reject) => { finishOld = resolve; failOld = reject }))
      .mockResolvedValueOnce({ items: [current], total: 1 })
    const old = state.fetchGroups()
    await state.fetchGroups()
    expect(state.groups.value).toEqual([current])
    // A sentinel makes a late timestamp write observable without wall-clock timing.
    state.syncedAt.value.groups = 'new-success'
    if (outcome === 'failure') failOld(new Error('Old read failed'))
    else finishOld({ items: [{ id: 'old', name: 'Old target' }], total: 2 })
    await old
    expect(get).toHaveBeenCalledTimes(2) // No next page for the obsolete generation.
    expect(state.groups.value).toEqual([current])
    expect(state.groupsError.value).toBe('')
    expect(state.syncedAt.value.groups).toBe('new-success')
  })

  it('does not clear a newer target-group failure with the last page of an older scan', async () => {
    const state = useRules()
    const previous = { id: 'previous', name: 'Last complete target' }
    state.groups.value = [previous]
    state.syncedAt.value.groups = 'previous-sync'
    let finishPage!: (value: unknown) => void
    const get = vi.mocked(api.get)
      .mockResolvedValueOnce({ items: [{ id: 'old-one', name: 'Old first page' }], total: 2 })
      .mockImplementationOnce(() => new Promise(resolve => { finishPage = resolve }))
      .mockRejectedValueOnce(new Error('Latest target read failed'))
    const old = state.fetchGroups()
    await vi.waitFor(() => expect(get).toHaveBeenCalledTimes(2))
    await state.fetchGroups()
    finishPage({ items: [{ id: 'old-two', name: 'Old last page' }], total: 2 })
    await old
    expect(state.groups.value).toEqual([previous])
    expect(state.groupsError.value).toBe('Latest target read failed')
    expect(state.syncedAt.value.groups).toBe('previous-sync')
  })

  it('does not replace a newer successful rule read with an older failure', async () => {
    const state = useRules()
    let rejectOld!: (reason: Error) => void
    vi.mocked(api.get).mockImplementationOnce(() => new Promise((_resolve, reject) => { rejectOld = reject }))
      .mockResolvedValueOnce({ revision_id: 'new', policy_rules: [mockRules[1]], total: 1 })
    const old = state.fetchRules()
    await state.fetchRules()
    rejectOld(new Error('Old read failed'))
    await old
    expect(state.rules.value).toEqual([mockRules[1]])
    expect(state.activeRevisionId.value).toBe('new')
    expect(state.error.value).toBeNull()
    expect(state.readErrors.value.rules).toBe('')
  })

  it('filters rules by search query across expression, name, and builtin target', async () => {
    const rulesState = useRules()
    await rulesState.loadData()

    rulesState.searchQuery.value = 'youtube'
    expect(rulesState.filteredRules.value.length).toBe(1)
    expect(rulesState.filteredRules.value[0].id).toBe('rule-2')

    rulesState.searchQuery.value = 'DIRECT'
    expect(rulesState.filteredRules.value.length).toBe(1)
    expect(rulesState.filteredRules.value[0].id).toBe('rule-1')

    rulesState.searchQuery.value = 'nonexistent'
    expect(rulesState.filteredRules.value.length).toBe(0)
  })

  it('combines text, category, target, type and no-resolve across the full snapshot', async () => {
    const state = useRules()
    await state.loadData()
    state.rules.value.push({ ...mockRules[2]!, id: 'position-twenty', position: 20 })
    for (const query of ['media group', 'streaming', '#2']) {
      state.searchQuery.value = query
      expect(state.filteredRules.value).toEqual([mockRules[1]])
    }
    state.selectedCategoryId.value = 'cat-2'
    state.target.value = 'group:grp-media'
    state.ruleType.value = 'DOMAIN-SUFFIX'
    expect(state.filteredRules.value).toEqual([mockRules[1]])
    state.noResolveOnly.value = true
    expect(state.filteredRules.value).toHaveLength(0)
    state.ruleType.value = 'IP-CIDR'
    state.target.value = 'builtin:DIRECT'
    state.searchQuery.value = 'LAN'
    expect(state.filteredRules.value).toHaveLength(0)
    state.selectedCategoryId.value = 'cat-1'
    expect(state.filteredRules.value).toEqual([mockRules[0]])
  })

  it('creates, updates, and deletes categories', async () => {
    const rulesState = useRules()
    await rulesState.loadData()

    await rulesState.createCategory({ name: 'Gaming', sort_order: 30 })
    expect(api.post).toHaveBeenCalledWith('/api/v1/policies/categories', {
      name: 'Gaming',
      sort_order: 30,
    })

    await rulesState.updateCategory('cat-1', { name: 'Direct Only', sort_order: 15 })
    expect(api.put).toHaveBeenCalledWith('/api/v1/policies/categories/cat-1', {
      name: 'Direct Only',
      sort_order: 15,
    })

    await rulesState.deleteCategory('cat-2')
    expect(api.delete).toHaveBeenCalledWith('/api/v1/policies/categories/cat-2')
  })

  it('moves category up and down and triggers reorder API', async () => {
    const rulesState = useRules()
    await rulesState.loadData()

    const read = vi.mocked(api.get).getMockImplementation()!
    const reordered = [mockRules[1], mockRules[0], mockRules[2]]
    vi.mocked(api.get).mockImplementation(async (path, options) => {
      if (path.endsWith('/rules')) return { revision_id: 'rev-1', policy_rules: reordered, total: 3 }
      return read(path, options)
    })

    // Move cat-2 (index 1) UP -> should become first (cat-2, cat-1, cat-3)
    await rulesState.moveCategory('cat-2', 'up')
    expect(api.put).toHaveBeenCalledWith('/api/v1/policies/categories/reorder', {
      order: ['cat-2', 'cat-1', 'cat-3'],
    })
    expect(rulesState.filteredRules.value).toEqual(reordered)
  })

  it.each(['missing', 'duplicate', 'revision', 'total'])('keeps the previous list when a page has a %s inconsistency', async issue => {
    const state = useRules()
    await state.loadData()
    vi.mocked(api.get)
      .mockResolvedValueOnce({ revision_id: 'rev-a', policy_rules: [mockRules[0]], total: issue === 'total' ? 3 : 2 })
      .mockResolvedValueOnce({ revision_id: issue === 'revision' ? 'rev-b' : 'rev-a',
        policy_rules: issue === 'missing' ? [] : [mockRules[issue === 'duplicate' ? 0 : 1]], total: 2 })
    await expect(state.fetchRules()).rejects.toThrow()
    expect(state.rules.value).toEqual(mockRules)
    expect(state.readErrors.value.rules).toBeTruthy()
  })

  it('creates, updates, toggles, and deletes rules', async () => {
    const rulesState = useRules()
    await rulesState.loadData()

    await rulesState.createRule({
      expression: 'DOMAIN,example.com',
      builtin_target: 'REJECT',
      category_id: 'cat-1',
    })
    expect(api.post).toHaveBeenCalledWith(
      '/api/v1/policies/rules',
      expect.objectContaining({
        expression: 'DOMAIN,example.com',
        builtin_target: 'REJECT',
        kind: 'policy',
      })
    )

    await rulesState.toggleRuleEnabled(mockRules[0])
    expect(api.put).toHaveBeenCalledWith(
      '/api/v1/policies/rules/rule-1',
      expect.objectContaining({ enabled: false })
    )

    await rulesState.deleteRule('rule-1')
    expect(api.delete).toHaveBeenCalledWith(
      '/api/v1/policies/rules/rule-1',
      expect.objectContaining({ params: { kind: 'policy' } })
    )
  })

  it('executes backfill and validate endpoints successfully', async () => {
    const rulesState = useRules()
    await rulesState.loadData()

    const backfillRes = await rulesState.backfillRules()
    expect(backfillRes.count).toBe(470)

    const valRes = await rulesState.validateRules()
    expect(valRes.valid).toBe(true)
  })

  it('fetches multi-page rules and groups robustly when total exceeds page_size', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
      if (path === '/api/v1/policies/categories') {
        return [...mockCategories]
      }
      if (path === '/api/v1/policies/rules') {
        const page = options?.params?.page || 1
        if (page === 1) {
          return {
            revision_id: 'rev-multi',
            policy_rules: [mockRules[0], mockRules[1]],
            total: 3,
          }
        } else {
          return {
            revision_id: 'rev-multi',
            policy_rules: [mockRules[2]],
            total: 3,
          }
        }
      }
      if (path === '/api/v1/policies/groups') {
        const page = options?.params?.page || 1
        if (page === 1) {
          return {
            items: [mockGroups[0]],
            total: 2,
          }
        } else {
          return {
            items: [mockGroups[1]],
            total: 2,
          }
        }
      }
      return []
    })

    const rulesState = useRules()
    await rulesState.loadData()

    expect(rulesState.rules.value.length).toBe(3)
    expect(rulesState.groups.value.length).toBe(2)
  })

  it('moves rules respecting real unfiltered category order, even when search query is active', async () => {
    const multiCatRules: PolicyRuleView[] = [
      {
        id: 'rule-A',
        revision_id: 'rev-1',
        category_id: 'cat-lan',
        expression: 'DOMAIN,a.com',
        position: 1,
        enabled: true,
      },
      {
        id: 'rule-B',
        revision_id: 'rev-1',
        category_id: 'cat-lan',
        expression: 'DOMAIN,b.com',
        position: 2,
        enabled: true,
      },
      {
        id: 'rule-C',
        revision_id: 'rev-1',
        category_id: 'cat-lan',
        expression: 'DOMAIN,c.com',
        position: 3,
        enabled: true,
      },
    ]

    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/policies/categories') {
        return [{ id: 'cat-lan', name: 'LAN', sort_order: 10 }]
      }
      if (path === '/api/v1/policies/rules') {
        return {
          revision_id: 'rev-1',
          policy_rules: multiCatRules,
          total: 3,
        }
      }
      return []
    })

    const rulesState = useRules()
    await rulesState.loadData()

    // Filter by 'c.com'
    rulesState.searchQuery.value = 'c.com'
    expect(rulesState.filteredRules.value.length).toBe(1)
    expect(rulesState.filteredRules.value[0].id).toBe('rule-C')

    // Move rule-C UP in the category
    // In real order: rule-A (0), rule-B (1), rule-C (2)
    // Moving rule-C UP must swap it with rule-B, resulting in [rule-A, rule-C, rule-B]
    await rulesState.moveRule('rule-C', 'up')

    expect(api.put).toHaveBeenCalledWith('/api/v1/policies/rules/reorder', {
      category_id: 'cat-lan',
      order: ['rule-A', 'rule-C', 'rule-B'],
      revision_id: 'rev-1',
    })
  })

  it('allows moving MATCH ahead and ordinary rules past it', async () => {
    const terminalRules: PolicyRuleView[] = [
      {
        id: 'rule-regular',
        revision_id: 'rev-1',
        category_id: 'cat-match',
        expression: 'DOMAIN,example.com',
        position: 1,
        enabled: true,
      },
      {
        id: 'rule-match',
        revision_id: 'rev-1',
        category_id: 'cat-match',
        expression: 'MATCH',
        position: 2,
        enabled: true,
      },
    ]

    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/policies/categories') {
        return [{ id: 'cat-match', name: 'Match Category', sort_order: 999 }]
      }
      if (path === '/api/v1/policies/rules') {
        return {
          revision_id: 'rev-1',
          policy_rules: terminalRules,
          total: 2,
        }
      }
      return []
    })

    const rulesState = useRules()
    await rulesState.loadData()

    const reorderSpy = vi.spyOn(api, 'put')
    reorderSpy.mockClear()

    // Both requests preserve the user's requested order.
    await rulesState.moveRule('rule-match', 'up')
    expect(reorderSpy).toHaveBeenLastCalledWith('/api/v1/policies/rules/reorder', {
      category_id: 'cat-match', revision_id: 'rev-1', order: ['rule-match', 'rule-regular'],
    })
    reorderSpy.mockClear()
    await rulesState.moveRule('rule-regular', 'down')
    expect(reorderSpy).toHaveBeenLastCalledWith('/api/v1/policies/rules/reorder', {
      category_id: 'cat-match', revision_id: 'rev-1', order: ['rule-match', 'rule-regular'],
    })
  })

  it('retains existing rules on refresh error', async () => {
    const rulesState = useRules()
    await rulesState.loadData()
    expect(rulesState.rules.value.length).toBe(3)

    // Simulate network error on subsequent fetchRules
    vi.spyOn(api, 'get').mockRejectedValueOnce(new Error('Network disconnected'))

    await expect(rulesState.fetchRules()).rejects.toThrow('Network disconnected')
    // Rules must NOT be wiped!
    expect(rulesState.rules.value.length).toBe(3)
    expect(rulesState.error.value).toBe('Network disconnected')
  })
})
