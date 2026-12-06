import { ref, computed } from 'vue'
import { api } from '../../api/client'
import { displayText } from '../../utils/displayNames'
import { uiText } from '../../locales/redesign'
import {
  type RuleCategory,
  type PolicyRuleView,
  type ListRulesResponse,
  type CreateRulePayload,
  type UpdateRulePayload,
  type CreateCategoryPayload,
  type UpdateCategoryPayload,
  type ListCategoriesResponse,
  type RuleValidationResult,
} from './rulesTypes'

export interface PolicyGroupSummary {
  id: string
  name: string
  group_type?: string
}

export function useRules() {
  const syncedAt = ref({ categories: '', rules: '', groups: '' })
  const readErrors = ref({ categories: '', rules: '' })
  const groupsError = ref('')
  const categories = ref<RuleCategory[]>([])
  const categoryVersion = ref<number | null>(null)
  const ruleVersion = ref<number | null>(null)
  const rules = ref<PolicyRuleView[]>([])
  const groups = ref<PolicyGroupSummary[]>([])
  const activeRevisionId = ref<string>('')

  const loading = ref(false)
  const saving = ref(false)
  const validating = ref(false)
  const error = ref<string | null>(null)
  const busyRuleIds = ref<Set<string>>(new Set())
  // An acknowledged write must never become a failed create merely because refresh failed.
  const refreshRequired = ref(false)

  const searchQuery = ref('')
  const selectedCategoryId = ref<string | null>(null)
  const validationResult = ref<RuleValidationResult | null>(null)

  let fetchRulesSeq = 0

  // Sorted categories by sort_order ascending
  const sortedCategories = computed(() => {
    return [...categories.value].sort((a, b) => a.sort_order - b.sort_order)
  })

  // Map of group ID -> group name
  const groupNameMap = computed(() => {
    const map = new Map<string, string>()
    for (const g of groups.value) {
      map.set(g.id, g.name)
    }
    return map
  })

  // Total counts
  const totalRulesCount = computed(() => rules.value.length)
  const totalCategoriesCount = computed(() => categories.value.length)

  function categoryForRule(rule: PolicyRuleView): string {
    if (rule.category_id) return rule.category_id
    return categories.value.find(category => category.name === rule.category)?.id || 'uncategorized'
  }

  // Unfiltered count of rules per category
  const categoryRulesCountMap = computed(() => {
    const map = new Map<string, number>()
    for (const r of rules.value) {
      const catId = categoryForRule(r)
      map.set(catId, (map.get(catId) || 0) + 1)
    }
    return map
  })

  // Filtered rules by search query or selected category
  const filteredRules = computed(() => {
    const q = searchQuery.value.trim().toLowerCase()
    if (q) {
      // Cross-category search across all rules
      return rules.value.filter((r) => {
        const expr = (r.expression || '').toLowerCase()
        const name = (r.name || '').toLowerCase()
        const builtin = (r.builtin_target || '').toLowerCase()
        const cat = (r.category || '').toLowerCase()
        const groupName = r.target_group_id
          ? (groupNameMap.value.get(r.target_group_id) || '').toLowerCase()
          : ''
        return (
          expr.includes(q) ||
          name.includes(q) ||
          builtin.includes(q) ||
          cat.includes(q) ||
          groupName.includes(q)
        )
      })
    }

    // When not searching, filter by selected category if one is picked
    if (selectedCategoryId.value && selectedCategoryId.value !== 'all') {
      const targetCatId = selectedCategoryId.value
      return rules.value.filter(rule => categoryForRule(rule) === targetCatId)
    }

    return rules.value
  })

  // Rules grouped by category ID (preserving position ASC)
  const rulesByCategory = computed(() => {
    const map = new Map<string, PolicyRuleView[]>()
    for (const cat of categories.value) {
      map.set(cat.id, [])
    }
    const uncategorized: PolicyRuleView[] = []

    // When searching, group the filtered results; otherwise group all rules
    const sourceRules = searchQuery.value.trim() ? filteredRules.value : rules.value

    for (const rule of sourceRules) {
      const categoryRules = map.get(categoryForRule(rule))
      if (categoryRules) categoryRules.push(rule)
      else uncategorized.push(rule)
    }

    return { map, uncategorized }
  })

  // Fetch all categories
  async function fetchCategories(): Promise<void> {
    try {
      const raw = await api.get<ListCategoriesResponse | RuleCategory[]>('/api/v1/policies/categories')
      const res = Array.isArray(raw)
        ? { items: raw, category_version: undefined as number | undefined }
        : raw
      if (!res || !Array.isArray(res.items)) throw new Error(uiText('分类响应无效，保留原快照', 'Invalid category response; prior snapshot retained'))
      categories.value = res.items
      categoryVersion.value = res.category_version ?? null
      syncedAt.value.categories = new Date().toISOString()
      readErrors.value.categories = ''
    } catch (err: unknown) {
      error.value = displayText(err instanceof Error ? err.message : 'Failed to fetch rule categories')
      readErrors.value.categories = error.value
      throw err
    }
  }

  // Fetch all rules with pagination & stale response protection
  async function fetchRules(): Promise<void> {
    const currentSeq = ++fetchRulesSeq
    try {
      let page = 1
      const pageSize = 1000
      let allRules: PolicyRuleView[] = []
      let revId = ''
      let fetchedRuleVersion: number | undefined

      while (true) {
        const raw = await api.get<ListRulesResponse | PolicyRuleView[]>('/api/v1/policies/rules', {
          params: { kind: 'policy', page, page_size: pageSize },
        })
        const res = Array.isArray(raw)
          ? {
              policy_rules: raw,
              total: raw.length,
              revision_id: '',
              category_version: undefined as number | undefined,
              rule_version: undefined as number | undefined,
            }
          : raw

        if (!res || !Array.isArray(res.policy_rules)) throw new Error(uiText('规则响应无效，保留原快照', 'Invalid rule response; prior snapshot retained'))

        if (res.revision_id) {
          revId = res.revision_id
        }

        if (typeof res.rule_version === 'number') {
          if (fetchedRuleVersion !== undefined && fetchedRuleVersion !== res.rule_version) {
            throw new Error(uiText('读取期间规则版本发生变化，请重试', 'Rule data changed while it was being read; retry the read'))
          }
          fetchedRuleVersion = res.rule_version
        }

        const currentRules = Array.isArray(res.policy_rules) ? res.policy_rules : []
        allRules = allRules.concat(currentRules)

        const hasMore =
          typeof res.total === 'number'
            ? allRules.length < res.total
            : currentRules.length === pageSize
        if (!hasMore || currentRules.length === 0) {
          break
        }

        page++
      }

      // Stale response guard
      if (currentSeq !== fetchRulesSeq) {
        return
      }

      rules.value = allRules
      if (fetchedRuleVersion !== undefined) {
        ruleVersion.value = fetchedRuleVersion
      }
      syncedAt.value.rules = new Date().toISOString()
      readErrors.value.rules = ''
      if (revId) {
        activeRevisionId.value = revId
      }
    } catch (err: unknown) {
      if (currentSeq !== fetchRulesSeq) return
      // Retain existing rules on refresh error
      error.value = displayText(err instanceof Error ? err.message : 'Failed to fetch rules')
      readErrors.value.rules = error.value
      throw err
    }
  }

  // Fetch policy groups for target selection
  async function fetchGroups(): Promise<void> {
    try {
      let page = 1
      const pageSize = 200
      let allGroups: PolicyGroupSummary[] = []

      while (true) {
        const res = await api.get<{
          items?: PolicyGroupSummary[]
          groups?: PolicyGroupSummary[]
          total?: number
          page_size?: number
        }>('/api/v1/policies/groups', {
          params: { page, page_size: pageSize },
        })

        if (!res || (!Array.isArray(res.items) && !Array.isArray(res.groups))) throw new Error(uiText('目标策略组响应无效', 'Invalid target group response'))

        const items: PolicyGroupSummary[] = Array.isArray(res.items)
          ? res.items
          : Array.isArray(res.groups)
          ? res.groups
          : []

        allGroups = allGroups.concat(items)

        const hasMore =
          typeof res.total === 'number'
            ? allGroups.length < res.total
            : items.length === pageSize
        if (!hasMore || items.length === 0) {
          break
        }

        page++
      }

      groups.value = allGroups
      groupsError.value = ''
      syncedAt.value.groups = new Date().toISOString()
    } catch (err: unknown) {
      groupsError.value = displayText(err instanceof Error ? err.message : uiText('目标策略组读取失败', 'Target groups could not be read'))
    }
  }

  // Load all initial data
  async function loadData(): Promise<void> {
    if (loading.value || saving.value) return
    loading.value = true
    error.value = null
    try {
      const categoryResult = await Promise.allSettled([fetchCategories(), fetchGroups()])
      const categoryFailure = categoryResult.find(result => result.status === 'rejected')
      // Categories and target names are independent read boundaries. Preserve
      // any readable rules even when one supporting lookup is unavailable.
      await fetchRules()
      if (categoryFailure?.status === 'rejected') {
        throw categoryFailure.reason
      }
      refreshRequired.value = false
      syncFromUrl()
    } catch (err) {
      if (refreshRequired.value) setRefreshError(err)
      throw err
    } finally {
      loading.value = false
    }
  }

  function setRefreshError(err: unknown) {
    const detail = displayText(err instanceof Error ? err.message : 'Failed to refresh rules')
    error.value = uiText(
      '修改已保存，但列表刷新失败。请重试读取确认结果，不要重复提交。',
      'Changes were saved, but refreshing the list failed. Retry reading to confirm; do not submit again.'
    ) + ' ' + detail
  }

  async function refreshCategoriesAndRules() {
    await fetchCategories()
    await fetchRules()
  }

  async function refreshAfterWrite(read: () => Promise<unknown>) {
    validationResult.value = null
    refreshRequired.value = true
    error.value = null
    try {
      await read()
      refreshRequired.value = false
    } catch (err) {
      setRefreshError(err)
    }
  }

  function requireFreshData() {
    if (saving.value || loading.value) throw new Error(uiText('请等待当前操作完成', 'Wait for the current operation to finish.'))
    if (refreshRequired.value) throw new Error(uiText('请先重新读取已保存的规则和分类', 'Reload saved rules and categories before editing again.'))
  }

  // Category CRUD
  async function createCategory(payload: CreateCategoryPayload): Promise<RuleCategory> {
    requireFreshData()
    saving.value = true
    try {
      const created = await api.post<RuleCategory>('/api/v1/policies/categories', {
        ...payload,
        expected_version: categoryVersion.value ?? undefined,
      })
      await refreshAfterWrite(fetchCategories)
      return created
    } finally {
      saving.value = false
    }
  }

  async function updateCategory(id: string, payload: UpdateCategoryPayload): Promise<RuleCategory> {
    requireFreshData()
    saving.value = true
    try {
      const updated = await api.put<RuleCategory>(
        `/api/v1/policies/categories/${encodeURIComponent(id)}`,
        { ...payload, expected_version: categoryVersion.value ?? undefined }
      )
      await refreshAfterWrite(fetchCategories)
      return updated
    } finally {
      saving.value = false
    }
  }

  async function deleteCategory(id: string): Promise<void> {
    requireFreshData()
    saving.value = true
    try {
      await api.delete(`/api/v1/policies/categories/${encodeURIComponent(id)}`, {
        params: { expected_version: categoryVersion.value ?? undefined },
      })
      await refreshAfterWrite(refreshCategoriesAndRules)
    } finally {
      saving.value = false
    }
  }

  async function reorderCategories(orderedIds: string[]): Promise<void> {
    requireFreshData()
    saving.value = true
    try {
      await api.put('/api/v1/policies/categories/reorder', {
        order: orderedIds,
        expected_version: categoryVersion.value ?? undefined,
      })
      await refreshAfterWrite(fetchCategories)
    } finally {
      saving.value = false
    }
  }

  async function moveCategory(categoryId: string, direction: 'up' | 'down'): Promise<void> {
    const currentList = sortedCategories.value
    const idx = currentList.findIndex((c) => c.id === categoryId)
    if (idx === -1) return
    const targetIdx = direction === 'up' ? idx - 1 : idx + 1
    if (targetIdx < 0 || targetIdx >= currentList.length) return

    const newOrder = [...currentList]
    const [moved] = newOrder.splice(idx, 1)
    newOrder.splice(targetIdx, 0, moved)

    await reorderCategories(newOrder.map((c) => c.id))
  }

  // Rule CRUD
  async function createRule(payload: CreateRulePayload): Promise<PolicyRuleView> {
    requireFreshData()
    saving.value = true
    try {
      const created = await api.post<PolicyRuleView>('/api/v1/policies/rules', {
        ...payload,
        kind: 'policy',
        revision_id: payload.revision_id || activeRevisionId.value,
        expected_version: ruleVersion.value ?? undefined,
      })
      await refreshAfterWrite(fetchRules)
      return created
    } finally {
      saving.value = false
    }
  }

  async function updateRule(id: string, payload: UpdateRulePayload): Promise<PolicyRuleView> {
    requireFreshData()
    saving.value = true
    try {
      const updated = await api.put<PolicyRuleView>(
        `/api/v1/policies/rules/${encodeURIComponent(id)}`,
        { ...payload, expected_version: ruleVersion.value ?? undefined }
      )
      await refreshAfterWrite(fetchRules)
      return updated
    } finally {
      saving.value = false
    }
  }

  async function deleteRule(id: string): Promise<void> {
    requireFreshData()
    saving.value = true
    try {
      await api.delete(`/api/v1/policies/rules/${encodeURIComponent(id)}`, {
        params: { kind: 'policy', expected_version: ruleVersion.value ?? undefined },
      })
      await refreshAfterWrite(fetchRules)
    } finally {
      saving.value = false
    }
  }

  async function toggleRuleEnabled(rule: PolicyRuleView): Promise<void> {
    if (busyRuleIds.value.has(rule.id)) return
    busyRuleIds.value = new Set(busyRuleIds.value).add(rule.id)
    try {
      const nextState = !rule.enabled
      await updateRule(rule.id, { enabled: nextState })
    } finally {
      const next = new Set(busyRuleIds.value)
      next.delete(rule.id)
      busyRuleIds.value = next
    }
  }

  async function reorderRules(categoryId: string, orderedIds: string[]): Promise<void> {
    requireFreshData()
    saving.value = true
    try {
      await api.put('/api/v1/policies/rules/reorder', {
        category_id: categoryId,
        order: orderedIds,
        revision_id: activeRevisionId.value,
        expected_version: ruleVersion.value ?? undefined,
      })
      await refreshAfterWrite(fetchRules)
    } finally {
      saving.value = false
    }
  }

  // Move within the unfiltered category sequence returned by the server.
  async function moveRule(ruleId: string, direction: 'up' | 'down'): Promise<void> {
    const rule = rules.value.find((r) => r.id === ruleId)
    if (!rule) return

    const category = categoryForRule(rule)
    const catId = category === 'uncategorized' ? '' : category
    const catRules = rules.value.filter(r => categoryForRule(r) === category)

    const idx = catRules.findIndex((r) => r.id === ruleId)
    if (idx === -1) return

    const targetIdx = direction === 'up' ? idx - 1 : idx + 1
    if (targetIdx < 0 || targetIdx >= catRules.length) return

    const newOrder = [...catRules]
    const [moved] = newOrder.splice(idx, 1)
    newOrder.splice(targetIdx, 0, moved)

    await reorderRules(catId, newOrder.map((r) => r.id))
  }

  async function backfillRules(): Promise<{ count: number; status: string }> {
    requireFreshData()
    saving.value = true
    try {
      const res = await api.post<{ count: number; status: string }>(
        '/api/v1/policies/rules/backfill',
        undefined,
        {
          params: activeRevisionId.value
            ? { revision_id: activeRevisionId.value, expected_version: ruleVersion.value ?? undefined }
            : undefined,
        }
      )
      await refreshAfterWrite(refreshCategoriesAndRules)
      return res
    } finally {
      saving.value = false
    }
  }

  async function validateRules(): Promise<RuleValidationResult> {
    validating.value = true
    try {
      const res = await api.get<RuleValidationResult>('/api/v1/policies/validate')
      validationResult.value = res
      return res
    } finally {
      validating.value = false
    }
  }

  // Non-sensitive URL query param sync
  function syncFromUrl(): void {
    if (typeof window === 'undefined') return
    try {
      const params = new URLSearchParams(window.location.search)
      const q = params.get('q')
      if (q) {
        searchQuery.value = q
        selectedCategoryId.value = null
      } else {
        const cat = params.get('category')
        if (cat) {
          selectedCategoryId.value = cat
        }
      }
    } catch {
      // ignore
    }
  }

  function syncToUrl(): void {
    if (typeof window === 'undefined') return
    try {
      const url = new URL(window.location.href)
      if (searchQuery.value.trim()) {
        url.searchParams.set('q', searchQuery.value.trim())
        url.searchParams.delete('category')
      } else {
        url.searchParams.delete('q')
        if (selectedCategoryId.value && selectedCategoryId.value !== 'all') {
          url.searchParams.set('category', selectedCategoryId.value)
        } else {
          url.searchParams.delete('category')
        }
      }
      window.history.replaceState({}, '', url.toString())
    } catch {
      // ignore
    }
  }

  return {
    syncedAt,
    readErrors,
    groupsError,
    categories,
    sortedCategories,
    rules,
    filteredRules,
    rulesByCategory,
    groups,
    groupNameMap,
    activeRevisionId,
    categoryVersion,
    ruleVersion,
    loading,
    saving,
    validating,
    error,
    busyRuleIds,
    refreshRequired,
    searchQuery,
    selectedCategoryId,
    validationResult,
    totalRulesCount,
    totalCategoriesCount,
    categoryRulesCountMap,
    loadData,
    fetchCategories,
    fetchRules,
    fetchGroups,
    createCategory,
    updateCategory,
    deleteCategory,
    reorderCategories,
    moveCategory,
    createRule,
    updateRule,
    deleteRule,
    toggleRuleEnabled,
    reorderRules,
    moveRule,
    backfillRules,
    validateRules,
    syncFromUrl,
    syncToUrl,
  }
}
