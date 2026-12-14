import { computed, getCurrentScope, onScopeDispose, ref } from 'vue'
import { api, ApiError } from '../../api/client'
import { createPageCollector } from '../../composables/pageCollector'
import type {
  GlobalNodeFilter,
  GroupType,
  MemberSource,
  NodeFilterSpec,
  PolicyGroup,
  ValidationResult,
} from './policyTypes'
import { DEFAULT_URLTEST_INTERVAL, DEFAULT_URLTEST_TOLERANCE, normalizeGroupSources } from './policyTypes'
import { displayText } from '../../utils/displayNames'
import { uiText } from '../../locales/redesign'

export type TopologyStatus = 'idle' | 'loading' | 'error' | 'ready'

function hasOrderVersion(group: PolicyGroup): group is PolicyGroup & { position: number; revision: number } {
  return !!group.id && Number.isSafeInteger(group.position) && Number.isSafeInteger(group.revision) && (group.revision ?? 0) > 0
}

interface PaginatedGroups {
  items: PolicyGroup[]
  page?: number
  page_size?: number
  total: number
}

export interface CreateGroupInput {
  name: string
  group_type: GroupType
  position?: number
  sources?: MemberSource[]
  inherit_global_filter?: boolean
  urltest_interval?: number
  urltest_tolerance?: number
}

export interface UpdateGroupInput extends Partial<CreateGroupInput> {
  expected_revision?: number
}

// Only send editable fields. Omitted sources preserve existing membership;
// an explicit [] clears it. Positions always follow the draft order.
function groupPayload(data: UpdateGroupInput) {
  const payload: UpdateGroupInput = {}
  if (data.name !== undefined) payload.name = data.name.trim()
  if (data.group_type !== undefined) payload.group_type = data.group_type
  if (data.position !== undefined) payload.position = data.position
  if (data.inherit_global_filter !== undefined) payload.inherit_global_filter = data.inherit_global_filter
  if (data.expected_revision !== undefined) payload.expected_revision = data.expected_revision
  if (data.group_type === undefined || data.group_type === 'urltest') {
    if (data.urltest_interval !== undefined) payload.urltest_interval = data.urltest_interval
    if (data.urltest_tolerance !== undefined) payload.urltest_tolerance = data.urltest_tolerance
  }
  if (data.sources !== undefined) payload.sources = data.sources.map((source, position) => ({ ...source, position }))
  return payload
}

export function usePolicy() {
  const lastSyncedAt = ref('')
  const groups = ref<PolicyGroup[]>([])
  const globalFilter = ref<GlobalNodeFilter | null>(null)
  const loading = ref(false)
  const loadingGlobalFilter = ref(false)
  const saving = ref(false)
  const savingGlobalFilter = ref(false)
  const orderReadRequired = ref(false)
  const orderWarning = ref(false)
  const orderFailure = ref('')
  const minimumRevisions = new Map<string, number>()
  const validating = ref(false)
  const validationResult = ref<ValidationResult | null>(null)
  const validationState = ref<'idle' | 'validating' | 'success' | 'warning' | 'error' | 'incomplete'>('idle')
  const validationStale = ref(false)
  const validationError = ref('')
  const latestRevisionId = ref('')
  const error = ref('')
  const page = ref(1)
  const pageSize = ref(50)
  const searchQuery = ref('')
  const totalGroups = ref(0)
  const allTopologyGroups = ref<PolicyGroup[]>([])
  const topologyStatus = ref<TopologyStatus>('idle')
  const topologyError = ref('')
  const isTopologyStale = ref(false)
  const groupWriteSyncPending = ref(false)
  const groupWriteSyncNotice = computed(() => {
    if (!groupWriteSyncPending.value || saving.value) return ''
    const reason = displayText(error.value || topologyError.value)
    return uiText(
      '策略组已保存，但列表或完整拓扑刷新未完成。当前显示可能过期；请重试读取，不要重复保存。',
      'The group was saved, but the list or full topology could not be refreshed. Displayed data may be stale; retry reading instead of saving again.'
    ) + (reason ? ` ${reason}` : '')
  })

  let validateSeq = 0
  let validateAbortController: AbortController | null = null
  let groupQueryKey: string | null = null
  let loadGroupsSeq = 0
  let topologySeq = 0
  let topologyController: AbortController | null = null
  let reloadSeq = 0
  let disposed = false
  if (getCurrentScope()) onScopeDispose(() => {
    disposed = true
    loadGroupsSeq++
    reloadSeq++
    topologySeq++
    topologyController?.abort()
    abortValidation()
  })

  function requireWritableGroups() {
    if (orderReadRequired.value || groupWriteSyncPending.value || saving.value) {
      throw new Error(uiText('当前策略组不可修改，请等待读取完成。', 'Group changes are unavailable until the current operation finishes.'))
    }
  }

  function recordConfirmedGroup(group: PolicyGroup): PolicyGroup {
    // Pre-write reads cannot replace an acknowledged write. The response is a
    // saved group, not proof that the complete topology has been refreshed.
    loadGroupsSeq++
    topologySeq++
    topologyController?.abort()
    groupWriteSyncPending.value = true
    const normalized: PolicyGroup = { ...group, sources: normalizeGroupSources(group) }
    const groupIndex = groups.value.findIndex(item => item.id === group.id)
    if (groupIndex >= 0) groups.value[groupIndex] = normalized
    const topologyIndex = allTopologyGroups.value.findIndex(item => item.id === group.id)
    if (topologyIndex >= 0) allTopologyGroups.value[topologyIndex] = normalized
    else allTopologyGroups.value.push(normalized)
    topologyStatus.value = 'idle'
    isTopologyStale.value = true
    topologyError.value = ''
    return normalized
  }

  // Never turn an acknowledged mutation into a rejected save because a read
  // failed. Only a complete reload unlocks another write; retry cannot replay it.
  async function refreshAfterGroupWrite() {
    try {
      await reload()
    } catch (err) {
      error.value = displayText(err instanceof Error ? err.message : uiText('读取策略组失败', 'Failed to read groups'))
    }
  }

  async function loadGroups(p = page.value, ps = pageSize.value, search?: string): Promise<boolean> {
    if (disposed || orderReadRequired.value) return false
    const seq = ++loadGroupsSeq
    loading.value = true
    try {
      const targetPage = Math.max(1, p)
      const targetPageSize = Math.min(100, Math.max(1, ps || 50))
      const params: Record<string, string | number> = { page: targetPage, page_size: targetPageSize }
      const effectiveSearch = search !== undefined ? search : searchQuery.value
      if (effectiveSearch && effectiveSearch.trim()) {
        params.search = effectiveSearch.trim()
      }
      const queryKey = JSON.stringify(params)
      if (groupQueryKey !== null && groupQueryKey !== queryKey) {
        groups.value = []
        totalGroups.value = 0
        lastSyncedAt.value = ''
        error.value = ''
      }
      groupQueryKey = queryKey
      const res = await api.get<PaginatedGroups>('/api/v1/policies/groups', { params })
      if (seq !== loadGroupsSeq) return false

      const rawItems = res.items
      if (!Array.isArray(rawItems)) throw new Error(uiText('策略组响应无效。', 'Invalid group response.'))
      if (!rawItems.length && targetPage > 1 && typeof res.total === 'number') {
        const lastPage = Math.max(1, Math.ceil(res.total / targetPageSize))
        if (targetPage > lastPage) return loadGroups(lastPage, targetPageSize, effectiveSearch)
      }
      const normalized = rawItems.map((g) => ({
        ...g,
        sources: normalizeGroupSources(g),
      }))
      error.value = ''
      groups.value = normalized
      lastSyncedAt.value = new Date().toISOString()
      totalGroups.value = res.total ?? normalized.length
      page.value = res.page || targetPage
      pageSize.value = res.page_size || targetPageSize
      if (search !== undefined) {
        searchQuery.value = search
      }
      return true
    } catch (err) {
      if (seq === loadGroupsSeq) {
        error.value = displayText(err instanceof Error ? err.message : '加载策略组失败')
      }
      return false
    } finally {
      if (seq === loadGroupsSeq) {
        loading.value = false
      }
    }
  }

  async function loadAllTopologyGroups(force = false): Promise<PolicyGroup[]> {
    if (disposed || (!force && topologyStatus.value === 'ready')) {
      return allTopologyGroups.value
    }
    topologyController?.abort()
    const controller = new AbortController()
    topologyController = controller
    const seq = ++topologySeq
    topologyStatus.value = 'loading'
    topologyError.value = ''
    try {
      const collector = createPageCollector<PolicyGroup>(group => group.id, () => uiText('拓扑读取不完整或已变化。', 'The topology is incomplete or changed.'))
      let previousPosition = -Infinity
      let p = 1
      const ps = 100
      while (true) {
        const res = await api.get<PaginatedGroups>('/api/v1/policies/groups', {
          params: { page: p, page_size: ps },
          signal: controller.signal,
        })
        if (seq !== topologySeq) return allTopologyGroups.value

        const items = res.items
        if (!Array.isArray(items)) throw new Error(uiText('拓扑响应无效。', 'Invalid topology response.'))
        const complete = collector.append(items, res.total)
        if (orderReadRequired.value) {
          for (const group of items) {
            if (!hasOrderVersion(group) || group.revision < (minimumRevisions.get(group.id) ?? 1) || group.position < previousPosition) {
              throw new Error(uiText('策略组排序或版本信息无效或已过期。', 'Group order or revision is missing or stale.'))
            }
            previousPosition = group.position
          }
        }
        if (complete) break
        p++
      }
      if (seq !== topologySeq) return allTopologyGroups.value

      const all = collector.items.map(group => ({ ...group, sources: normalizeGroupSources(group) }))
      allTopologyGroups.value = all
      topologyStatus.value = 'ready'
      isTopologyStale.value = false
      topologyError.value = ''
      topologyController = null
      return all
    } catch (err) {
      if (seq !== topologySeq) return allTopologyGroups.value

      const msg = displayText(err instanceof Error ? err.message : '加载完整拓扑失败')
      topologyError.value = msg
      topologyStatus.value = 'error'
      topologyController = null
      if (allTopologyGroups.value.length > 0) {
        isTopologyStale.value = true
      }
      return allTopologyGroups.value
    }
  }

  async function createGroup(data: CreateGroupInput): Promise<PolicyGroup> {
    requireWritableGroups()
    saving.value = true
    validationStale.value = true
    error.value = ''
    try {
      const payload = groupPayload(data)
      payload.inherit_global_filter ??= true
      payload.sources ??= []
      if (payload.group_type === 'urltest') {
        payload.urltest_interval ??= DEFAULT_URLTEST_INTERVAL
        payload.urltest_tolerance ??= DEFAULT_URLTEST_TOLERANCE
      }
      const created = await api.post<PolicyGroup>('/api/v1/policies/groups', payload)
      const normalized = recordConfirmedGroup(created)
      await refreshAfterGroupWrite()
      return normalized
    } catch (err) {
      const msg = displayText(err instanceof Error ? err.message : '创建策略组失败')
      error.value = msg
      throw err
    } finally {
      saving.value = false
    }
  }

  async function updateGroup(id: string, data: UpdateGroupInput): Promise<PolicyGroup> {
    requireWritableGroups()
    saving.value = true
    validationStale.value = true
    error.value = ''
    try {
      const path = `/api/v1/policies/groups/${encodeURIComponent(id)}`
      const updated = await api.put<PolicyGroup>(path, groupPayload(data))

      const normalized = recordConfirmedGroup(updated)
      await refreshAfterGroupWrite()
      return normalized
    } catch (err) {
      error.value = displayText(err instanceof Error ? err.message : '更新策略组失败')
      throw err
    } finally {
      saving.value = false
    }
  }

  async function deleteGroup(id: string) {
    requireWritableGroups()
    saving.value = true
    validationStale.value = true
    error.value = ''
    try {
      await api.delete(`/api/v1/policies/groups/${encodeURIComponent(id)}`)
      groups.value = groups.value.filter((g) => g.id !== id)
      allTopologyGroups.value = allTopologyGroups.value.filter((g) => g.id !== id)
      await reload()
    } catch (err) {
      error.value = displayText(err instanceof Error ? err.message : '删除策略组失败')
      throw err
    } finally {
      saving.value = false
    }
  }

  async function reload(): Promise<boolean> {
    if (disposed) return false
    if (orderReadRequired.value) return retryOrderRead()
    const seq = ++reloadSeq
    abortValidation()
    validationStale.value = true
    validationState.value = 'incomplete'
    // Sequential loads keep the first failure visible; validate only the
    // successfully loaded current revision, never a half-loaded screen.
    if (!await loadGroups(page.value, pageSize.value, searchQuery.value) || seq !== reloadSeq) return false
    await loadGlobalFilter()
    if (error.value || seq !== reloadSeq) return false
    await loadAllTopologyGroups(true)
    if (seq !== reloadSeq || topologyStatus.value !== 'ready') return false
    await validateGraph()
    if (seq !== reloadSeq || topologyStatus.value !== 'ready') return false
    groupWriteSyncPending.value = false
    return true
  }

  function abortValidation() {
    ++validateSeq
    validating.value = false
    if (validateAbortController) {
      validateAbortController.abort()
      validateAbortController = null
    }
  }

  async function validateGraph(): Promise<ValidationResult> {
    if (validateAbortController) {
      validateAbortController.abort()
      validateAbortController = null
    }

    const currentSeq = ++validateSeq
    const controller = new AbortController()
    validateAbortController = controller

    validating.value = true
    validationState.value = 'validating'
    validationError.value = ''

    try {
      const res = await api.post<ValidationResult>('/api/v1/policies/validate', undefined, {
        signal: controller.signal,
      })

      if (currentSeq !== validateSeq) {
        return res
      }

      // Revision match guard: if response has a revision_id and we have a tracked latestRevisionId,
      // ensure they match; otherwise response is from a pre-mutation revision
      if (res.revision_id && latestRevisionId.value && res.revision_id !== latestRevisionId.value) {
        validationStale.value = true
        validationState.value = 'incomplete'
        return res
      }

      if (res.revision_id) {
        latestRevisionId.value = res.revision_id
      }

      validationResult.value = res
      validationStale.value = false
      const hasWarningOrError = res.issues?.some(
        (issue: any) => issue.severity === 'warning' || issue.severity === 'error'
      )
      if (!res.valid) {
        validationState.value = 'error'
      } else if (hasWarningOrError) {
        validationState.value = 'warning'
      } else {
        validationState.value = 'success'
      }
      return res
    } catch (err: any) {
      if (err?.name === 'AbortError') {
        const fallback: ValidationResult = validationResult.value || { valid: false, errors: [] }
        return fallback
      }
      if (currentSeq !== validateSeq) {
        return validationResult.value || { valid: false, errors: [] }
      }

      const msg = displayText(err instanceof Error ? err.message : '校验未完成')
      validationError.value = msg
      validationState.value = 'incomplete'
      const fallback: ValidationResult = { valid: false, errors: [msg] }
      validationResult.value = fallback
      return fallback
    } finally {
      if (currentSeq === validateSeq) {
        validating.value = false
      }
    }
  }

  async function loadGlobalFilter(): Promise<GlobalNodeFilter | null> {
    loadingGlobalFilter.value = true
    error.value = ''
    try {
      const res = await api.get<GlobalNodeFilter>('/api/v1/policies/global-node-filter')
      globalFilter.value = res
      return res
    } catch (err) {
      if (err instanceof ApiError && err.status === 404) {
        globalFilter.value = null
        return null
      }
      error.value = displayText(err instanceof Error ? err.message : '加载全局节点筛选失败')
      return null
    } finally {
      loadingGlobalFilter.value = false
    }
  }

  async function updateGlobalFilter(spec: NodeFilterSpec, emptyFallbackPass?: boolean): Promise<GlobalNodeFilter> {
    validationStale.value = true
    savingGlobalFilter.value = true
    error.value = ''
    try {
      const res = await api.put<GlobalNodeFilter>('/api/v1/policies/global-node-filter', { spec, ...(emptyFallbackPass === undefined ? {} : { empty_fallback_pass: emptyFallbackPass }) })
      globalFilter.value = res
      return res
    } catch (err) {
      const msg = displayText(err instanceof Error ? err.message : '更新全局节点筛选失败')
      error.value = msg
      throw err
    } finally {
      savingGlobalFilter.value = false
    }
  }

  // Either group may have moved off this page. Derive the page and editor topology
  // from one fresh server sequence, never from a speculative local swap.
  async function readCurrentOrder(): Promise<boolean> {
    const latest = await loadAllTopologyGroups(true)
    if (topologyStatus.value !== 'ready') return false
    page.value = Math.min(page.value, Math.max(1, Math.ceil(latest.length / pageSize.value)))
    const start = (page.value - 1) * pageSize.value
    groups.value = latest.slice(start, start + pageSize.value)
    totalGroups.value = latest.length
    lastSyncedAt.value = new Date().toISOString()
    minimumRevisions.clear()
    orderReadRequired.value = false
    return true
  }

  async function retryOrderRead(): Promise<boolean> {
    if (!orderReadRequired.value || saving.value) return false
    saving.value = true
    try {
      return await readCurrentOrder()
    } finally {
      saving.value = false
    }
  }

  async function moveGroup(groupId: string, direction: 'up' | 'down'): Promise<boolean> {
    if (saving.value || groupWriteSyncPending.value || loading.value || orderReadRequired.value || searchQuery.value.trim() || error.value) return false
    const list = [...groups.value]
    const idx = list.findIndex((g) => g.id === groupId)
    if (idx < 0) return false
    const targetIdx = direction === 'up' ? idx - 1 : idx + 1
    if (targetIdx < 0 || targetIdx >= list.length) return false

    const current = list[idx]
    const target = list[targetIdx]

    if (!hasOrderVersion(current) || !hasOrderVersion(target) || current.id === target.id) {
      error.value = uiText('缺少有效排序或版本，请重新读取策略组。', 'Invalid order or revision. Reload the groups.')
      return false
    }
    const tied = current.position === target.position
    const updates = [
      { id: current.id, revision: current.revision, position: target.position + (tied && direction === 'down' ? 1 : 0) },
      { id: target.id, revision: target.revision, position: current.position + (tied && direction === 'up' ? 1 : 0) },
    ]
    saving.value = true
    orderReadRequired.value = true
    orderWarning.value = false
    orderFailure.value = ''
    ++reloadSeq
    abortValidation()
    validationStale.value = true
    for (const update of updates) minimumRevisions.set(update.id, update.revision)
    try {
      // Each PATCH commits independently. Stop at the first uncertain result;
      // neither a replay nor a compensating write is safe here.
      for (const update of updates) {
        try {
          await api.patch(`/api/v1/policies/groups/${encodeURIComponent(update.id)}`, {
            position: update.position,
            expected_revision: update.revision,
          })
          minimumRevisions.set(update.id, update.revision + 1)
        } catch (err) {
          const details = err instanceof ApiError ? err.details : null
          if (details && typeof details === 'object' && 'current_revision' in details) {
            const revision = details.current_revision
            if (typeof revision === 'number' && Number.isSafeInteger(revision) && revision > update.revision) {
              minimumRevisions.set(update.id, revision)
            }
          }
          orderWarning.value = true
          orderFailure.value = err instanceof Error ? displayText(err.message) : ''
          break
        }
      }
      const confirmed = await readCurrentOrder()
      if (!confirmed || !updates.every(update => allTopologyGroups.value.some(group =>
        group.id === update.id && group.position === update.position))) orderWarning.value = true
      return !orderWarning.value
    } finally {
      saving.value = false
    }
  }

  return {
    lastSyncedAt,
    groups,
    globalFilter,
    loading,
    loadingGlobalFilter,
    saving,
    savingGlobalFilter,
    validating,
    validationResult,
    validationState,
    validationStale,
    validationError,
    latestRevisionId,
    abortValidation,
    error,
    page,
    pageSize,
    searchQuery,
    totalGroups,
    allTopologyGroups,
    topologyStatus,
    topologyError,
    isTopologyStale,
    groupWriteSyncPending,
    groupWriteSyncNotice,
    loadGroups,
    loadAllTopologyGroups,
    reload,
    createGroup,
    updateGroup,
    moveGroup,
    orderReadRequired,
    orderWarning,
    orderFailure,
    retryOrderRead,
    deleteGroup,
    validateGraph,
    loadGlobalFilter,
    updateGlobalFilter,
  }
}
