import { reactive, ref } from 'vue'
import { createLatestRequest } from '../../composables/latestRequest'
import { api, ApiError } from '../../api/client'
import { uiText } from '../../locales'
import { displayText } from '../../utils/displayNames'
import { toastStore } from '../../ui/toast'
import type { ProbeBatch, ProbeItem, ProbeObservation, ProbeRun, ProbeRunState } from './probeTypes'

interface HistoryPage<T> {
  items: T[]
  total: number
}

function historyError(error: unknown): string {
  return displayText(error instanceof Error ? error.message : uiText('检测历史请求失败，请重试', 'Could not load probe history. Try again.'))
}

function createHistoryPage<T>(endpoint: () => string) {
  // 页码只在成功后切换，加载下一页失败时不会把上一页冒充新页
  const state = reactive({
    items: [] as T[], total: 0, page: 1, requestedPage: 1, pageSize: 25,
    loading: false, loaded: false, stale: false, error: '', syncedAt: '',
  })
  let sequence = 0
  let activeKey = ''
  const pending = new Map<string, Promise<void>>()

  function selectPage(page: number) {
    if (page === state.requestedPage) return
    // Page intent changes immediately, even when metadata must be read first.
    // Late rows from the previous intent cannot replace the retained snapshot.
    invalidatePending()
    state.requestedPage = page
  }

  function load(page = state.requestedPage): Promise<void> {
    selectPage(page)
    const key = JSON.stringify([endpoint(), page, state.pageSize])
    const existing = pending.get(key)
    if (existing && activeKey === key) return existing
    activeKey = key
    const promise = read(page).finally(() => { if (pending.get(key) === promise) pending.delete(key) })
    pending.set(key, promise)
    return promise
  }
  async function read(page: number) {
    const request = ++sequence
    state.loading = true
    state.requestedPage = page
    state.error = ''
    state.stale = state.loaded
    try {
      const response = await api.get<HistoryPage<T>>(endpoint(), {
        params: { page, page_size: state.pageSize },
      })
      if (request !== sequence) return
      if (!Array.isArray(response?.items) || !Number.isInteger(response.total) || response.total < 0) {
        throw new Error(uiText('检测历史响应格式错误，请重试', 'Invalid probe history response. Try again.'))
      }
      const lastPage = Math.max(1, Math.ceil(response.total / state.pageSize))
      if (page > lastPage) {
        await load(lastPage)
        return
      }
      Object.assign(state, { items: response.items, total: response.total, page, loaded: true, stale: false, syncedAt: new Date().toISOString() })
    } catch (error) {
      if (request === sequence) state.error = historyError(error)
    } finally {
      if (request === sequence) state.loading = false
    }
  }

  function reset() {
    sequence++
    pending.clear()
    activeKey = ''
    Object.assign(state, { items: [], total: 0, page: 1, requestedPage: 1, loading: false, loaded: false, stale: false, error: '', syncedAt: '' })
  }

  function invalidatePending() {
    if (!state.loading) return
    // 取消结果晚于列表快照，丢弃旧列表响应以免将终态改回运行中
    sequence++
    pending.clear()
    state.loading = false
    state.stale = state.loaded
  }

  return { state, load, selectPage, reset, invalidatePending }
}

export function useProbeHistory() {
  const runPage = createHistoryPage<ProbeRun>(() => '/api/v1/probes/runs')
  const batchPage = createHistoryPage<ProbeBatch>(() => '/api/v1/probes/batches')
  const inspectingRun = ref<ProbeRun | null>(null)
  const evidenceOpen = ref(false)
  const observationPage = createHistoryPage<ProbeObservation>(() =>
    `/api/v1/probes/runs/${encodeURIComponent(inspectingRun.value!.id)}/observations`)
  const itemPage = createHistoryPage<ProbeItem>(() =>
    `/api/v1/probes/runs/${encodeURIComponent(inspectingRun.value!.id)}/items`)
  const selectedItem = ref<ProbeItem | null>(null)
  const exactObservation = ref<ProbeObservation | null>(null)
  const exactLoading = ref(false)
  const exactError = ref('')
  const openingRun = ref('')
  const openingRunTarget = ref('')
  const openingRunError = ref('')
  let openRunSequence = 0
  let exactSequence = 0
  const inspectionRead = createLatestRequest<ProbeRun | null>()
  let inspectionSequence = 0
  const inspectionError = ref('')
  const cancellingRuns = reactive(new Set<string>())
  const cancellingBatches = reactive(new Set<string>())

  async function refreshHistory() {
    // Poll the current requested pages, coalescing pending navigation reads.
    // Each page retains its last successful rows independently on failure.
    await Promise.all([runPage.load(), batchPage.load()])
  }

  async function inspectRun(run: ProbeRun) {
    closeEvidence()
    inspectingRun.value = run
    evidenceOpen.value = true
    if (run.progress_available) await itemPage.load(1)
    else await observationPage.load(1)
  }

  async function openRun(id: string) {
    if (openingRun.value === id) return
    const sequence = ++openRunSequence
    openingRun.value = id
    openingRunTarget.value = id
    openingRunError.value = ''
    try {
      const run = await api.get<ProbeRun>(`/api/v1/probes/runs/${encodeURIComponent(id)}`)
      if (sequence !== openRunSequence) return
      if (!run || run.id !== id) throw new Error(uiText('运行响应不匹配', 'Run response does not match'))
      await inspectRun(run)
    } catch (error) {
      if (sequence === openRunSequence) openingRunError.value = historyError(error)
    } finally {
      if (sequence === openRunSequence) openingRun.value = ''
    }
  }

  async function inspectItem(item: ProbeItem) {
    const sequence = ++exactSequence
    selectedItem.value = item
    exactObservation.value = null
    exactError.value = ''
    exactLoading.value = false
    if (!item.observation_id) return
    exactLoading.value = true
    try {
      // The tuple endpoint resolves the item's durable observation, never this node's latest result.
      const response = await api.get<ProbeObservation>(`/api/v1/probes/runs/${encodeURIComponent(item.run_id)}/observations/${encodeURIComponent(item.observation_id)}`)
      if (sequence !== exactSequence) return
      if (!response || response.id !== item.observation_id || response.probe_run_id !== item.run_id || response.node_logical_id !== item.node_logical_id || response.kind !== item.kind) {
        throw new Error(uiText('观测响应与执行项不匹配，未采用该结果。', 'Observation does not match the execution item; result was not adopted.'))
      }
      exactObservation.value = response
    } catch (error) {
      if (sequence === exactSequence) exactError.value = error instanceof ApiError && error.status === 404
        ? uiText('该项的精确观测已不可用（可能已清理）；未用最新结果替代。', 'The exact observation is unavailable (it may have been retained out). No latest result was substituted.')
        : historyError(error)
    } finally {
      if (sequence === exactSequence) exactLoading.value = false
    }
  }

  function closeObservation() {
    exactSequence++
    selectedItem.value = null
    exactObservation.value = null
    exactLoading.value = false
    exactError.value = ''
  }

  async function refreshInspection(page = itemPage.state.requestedPage) {
    const run = inspectingRun.value
    if (!run) return
    itemPage.selectPage(page)
    const sequence = ++inspectionSequence
    inspectionError.value = ''
    try {
      const current = await inspectionRead.run(run.id, async isCurrent => {
        const value = await api.get<ProbeRun>(`/api/v1/probes/runs/${encodeURIComponent(run.id)}`)
        if (!isCurrent()) return null
        if (value?.id !== run.id) throw new Error(uiText('运行响应不匹配', 'Run response does not match'))
        return value
      })
      if (sequence !== inspectionSequence || inspectingRun.value?.id !== run.id || !evidenceOpen.value) return
      if (current?.id === run.id) inspectingRun.value = current
    } catch (error) {
      if (sequence === inspectionSequence) inspectionError.value = historyError(error)
    }
    if (sequence === inspectionSequence && inspectingRun.value?.id === run.id && evidenceOpen.value) {
      if (inspectingRun.value?.progress_available) await itemPage.load(page)
      else await observationPage.load()
    }
  }

  function closeEvidence() {
    openRunSequence++
    openingRun.value = ''
    openingRunError.value = ''
    inspectionRead.invalidate()
    inspectionSequence++
    inspectionError.value = ''
    exactSequence++
    evidenceOpen.value = false
    observationPage.reset()
    itemPage.reset()
    inspectingRun.value = null
    selectedItem.value = null
    exactObservation.value = null
    exactLoading.value = false
    exactError.value = ''
  }

  function stop() {
    openRunSequence++
    openingRun.value = ''
    openingRunError.value = ''
    runPage.reset()
    batchPage.reset()
    closeEvidence()
  }

  async function cancelRun(id: string) {
    if (cancellingRuns.has(id)) return
    cancellingRuns.add(id)
    try {
      const response = await api.post<{ run_id: string; state: ProbeRunState }>(
        `/api/v1/probes/runs/${encodeURIComponent(id)}/cancel`)
      if (response?.run_id !== id || !['queued', 'running', 'succeeded', 'failed', 'cancelled', 'expired'].includes(response.state)) {
        throw new Error(uiText('取消响应无法确认任务状态，请刷新历史', 'Cancellation response could not confirm the run state. Refresh history.'))
      }
      runPage.invalidatePending()
      const run = runPage.state.items.find((item) => item.id === id)
      if (run) run.state = response.state
      if (inspectingRun.value?.id === id) {
        inspectionSequence++
        inspectionRead.invalidate()
        itemPage.invalidatePending()
        inspectingRun.value = { ...inspectingRun.value, state: response.state }
      }
      toastStore.push({
        message: response.state === 'cancelled'
          ? uiText('已取消检测任务', 'Probe run cancelled')
          : uiText('已读回任务状态，任务未取消', 'Run state received; the run was not cancelled'),
        tone: response.state === 'cancelled' ? 'info' : 'warning',
      })
    } catch (error) {
      toastStore.push({ message: historyError(error), tone: 'error' })
    } finally {
      cancellingRuns.delete(id)
    }
  }

  async function cancelBatch(id: string) {
    if (cancellingBatches.has(id)) return
    cancellingBatches.add(id)
    try {
      const response = await api.post<Pick<ProbeBatch, 'id' | 'state'>>(
        `/api/v1/probes/batches/${encodeURIComponent(id)}/cancel`)
      if (response?.id !== id || !['pending', 'running', 'succeeded', 'failed', 'cancelled', 'expired'].includes(response.state)) {
        throw new Error(uiText('取消响应无法确认批次状态，请刷新历史', 'Cancellation response could not confirm the batch state. Refresh history.'))
      }
      batchPage.invalidatePending()
      const batch = batchPage.state.items.find((item) => item.id === id)
      if (batch) batch.state = response.state
      toastStore.push({
        message: response.state === 'cancelled'
          ? uiText('已取消巡检批次', 'Inspection batch cancelled')
          : uiText('已读回批次状态，批次未取消', 'Batch state received; the batch was not cancelled'),
        tone: response.state === 'cancelled' ? 'info' : 'warning',
      })
    } catch (error) {
      toastStore.push({ message: historyError(error), tone: 'error' })
    } finally {
      cancellingBatches.delete(id)
    }
  }

  return {
    runs: runPage.state, batches: batchPage.state, observations: observationPage.state,
    items: itemPage.state, loadItems: itemPage.load, selectedItem, exactObservation, exactLoading, exactError, inspectItem,
    openRun, openingRun, openingRunTarget, openingRunError, stop, closeObservation, refreshInspection, inspectionError,
    loadRuns: runPage.load, loadBatches: batchPage.load, loadObservations: observationPage.load,
    refreshHistory, inspectingRun, evidenceOpen, inspectRun, closeEvidence,
    cancellingRuns, cancellingBatches, cancelRun, cancelBatch,
  }
}
