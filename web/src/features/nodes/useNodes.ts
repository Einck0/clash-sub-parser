import type { NodeProbeReport } from './nodeProbeOutcome'
import { computed, getCurrentScope, onScopeDispose, ref } from 'vue'
import { createLatestRequest } from '../../composables/latestRequest'
import { displayText } from '../../utils/displayNames'
import { api, ApiError } from '../../api/client'
import { uiText } from '../../locales/redesign'
import type { NodeSourceHistoryData } from './sourceHistoryTypes'
import {
  generateIdempotencyKey,
  type CreateProbeRunResponse,
  type ProbeKind,
  type ProbePoolStatus,
  type ProbeItem,
  type ProbeObservation,
  type ProbeRun,
  type ProbeRunState,
} from '../probes/probeTypes'
import {
  normalizeNode,
  nodeProbeEligibility,
  nodeProbeUnavailableReason,
  validateNodeConnectionProfile,
  type IPRiskSummaryRecord,
  type NodeConnectionProfile,
  type NodeRecord,
  type NodeSourceRecord,
  type NormalizedNode,
} from './nodeView'

export interface NodeDetailError {
  logicalId: string
  status: number
  message: string
  isStale: boolean
}

export interface NodeHealthSummary {
  all: number
  healthy: number
  unhealthy: number
  unknown: number
  probing: number | null
  scope: string
  observed_at: string
}

interface NodePage {
  summary?: NodeHealthSummary | null
  items: NodeRecord[]
  page: number
  page_size: number
  total: number
  scope?: string
}

interface NodeDetailResponse {
  node?: NodeRecord
  sources?: NodeSourceRecord[]
  ip_risk_summary?: IPRiskSummaryRecord
}

export type HealthFilterType =
  | 'all'
  | 'probing'
  | 'healthy'
  | 'degraded'
  | 'unhealthy'
  | 'undetermined'
  | 'untested'
  | 'unknown'

// Match the API's unsigned decimal grammar; hex, Infinity and non-strings
// (including repeated URL parameters) must not become applied thresholds.
export function parseSpeedMinimum(value: unknown): string {
  if (typeof value !== 'string') return ''
  const decimal = /^([0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$/.exec(value)
  if (!decimal) return ''
  const speed = Number(value)
  if (speed === 0 && /[1-9]/.test(decimal[1])) return ''
  return Number.isFinite(speed) ? String(speed) : ''
}

export function useNodes() {
  const items = ref<NormalizedNode[]>([])
  const loading = ref(false)
  const loadingDetail = ref(false)
  const savingConnection = ref(false)
  const probingNodeId = ref<string | null>(null)
  const speedingNodeId = ref<string | null>(null)
  const poolProbingIds = ref<Set<string>>(new Set())
  const poolQueuedIds = ref<Set<string>>(new Set())
  const submittingProbes = ref(false)
  const pendingProbeIds = ref<Set<string>>(new Set())
  const activeRuns = ref(new Map<string, { ids: string[]; state: ProbeRunState }>())
  const runReads = new Map<string, Promise<ProbeRun>>()
  // Request lifecycle is used for admission buttons only, never as node health
  // or a per-node failure. Exact item reports own the user-visible result.
  const probeStates = ref<Record<string, ProbeRunState>>({})
  const probeReports = ref<Record<string, NodeProbeReport>>({})
  const reportReads = new Map<string, Promise<void>>()
  const reportReadVersion = new Map<string, number>()
  let reportReadSequence = 0
  const probeSubmissionErrors = ref<Record<string, string>>({})
  const latestNodeRun = new Map<string, string>()
  const latestNodeSequence = new Map<string, number>()
  let acceptedProbeSequence = 0
  let fleetProbe: { runId: string; sequence: number } | null = null
  const nonFleetTargets = new Set<string>()
  let singleProbeSequence = 0
  const resultReadSeq = new Map<string, number>()
  // Shared accepted projections; admission is ordered independently on the same read clock.
  const nodeSnapshots = new Map<string, { sequence: number; node: NormalizedNode }>()
  const connectionUpdates = new Map<string, { sequence: number; node: NormalizedNode }>()
  let connectionUpdateSequence = 0
  const resultsToRefresh = ref(new Set<string>())
  const resultRefreshFailedIds = ref(new Set<string>())
  const lastSyncedAt = ref('')
  const poolSyncedAt = ref('')
  const poolSnapshot = ref<ProbePoolStatus | null>(null)
  const currentWorkRuns = ref<ProbeRun[]>([])
  const knownRuns = new Map<string, ProbeRun>()
  const poolError = ref('')
  const refreshAttempts = new Map<string, number>()
  const pendingResultRefreshIds = computed(() => {
    const ids = new Set(items.value.map((node) => node.logicalId))
    if (selectedNode.value) ids.add(selectedNode.value.logicalId)
    return new Set([...resultsToRefresh.value].filter((id) => ids.has(id)))
  })
  const probePendingIds = computed(() => pendingProbeIds.value)
  // A running run is an execution plan, not evidence that every target occupies a worker.
  const probingNodeIds = computed(() => new Set(poolProbingIds.value))
  const queuedNodeIds = computed(() => new Set(
    [...poolQueuedIds.value].filter((id) => !probingNodeIds.value.has(id))))
  const error = ref('')
  const failureMode = ref<'initial' | 'refresh' | null>(null)
  const poolSyncing = ref(false)
  const trackedRunsActive = computed(() => activeRuns.value.size > 0)
  let poolSync: Promise<void> | null = null
  const page = ref(1)
  const resolvedClamp = ref<{ requested: number; page: number } | null>(null)
  const pageSize = ref(50)
  const total = ref(0)
  const pageCount = computed(() => Math.max(1, Math.ceil(total.value / pageSize.value)))
  const healthSummary = ref<NodeHealthSummary | null>(null)
  const protocolFilter = ref<string>('all')
  const healthFilter = ref<HealthFilterType>('all')
  const riskBandFilter = ref('all')
  const riskScoreMax = ref('')
  const speedMinKiBS = ref('')
  const searchQuery = ref<string>('')
  const selectedNode = ref<NormalizedNode | null>(null)
  // Preserve read-time admission for explicit selections across server pages.
  // Submission is atomic: never silently remove an ineligible selected node.
  const admissionNodes = new Map<string, NormalizedNode>()
  // Admission has its own request order. Connection revisions only order connection data.
  let admissionSequence = 0
  const admissionReads = new Map<string, number>()
  function adoptEligibility(node: NormalizedNode, sequence: number): NormalizedNode {
    const current = admissionNodes.get(node.logicalId)
    if ((admissionReads.get(node.logicalId) ?? 0) > sequence) {
      return { ...node, probeEligibility: current?.probeEligibility ?? { eligible: false, reason: 'unconfirmed' } }
    }
    admissionReads.set(node.logicalId, sequence)
    admissionNodes.set(node.logicalId, node)
    return node
  }
  function admissionTarget(id: string) {
    return admissionNodes.get(id) ?? (selectedNode.value?.logicalId === id ? selectedNode.value : null)
      ?? items.value.find(node => node.logicalId === id)
  }
  function invalidateEligibility(ids: string[], sequence = ++admissionSequence) {
    const affected = new Set(ids.filter(id => (admissionReads.get(id) ?? 0) <= sequence))
    for (const id of affected) admissionReads.set(id, sequence)
    const unconfirmed = (node: NormalizedNode): NormalizedNode => affected.has(node.logicalId)
      ? { ...node, probeEligibility: { eligible: false, reason: 'unconfirmed' } } : node
    for (const id of ids) {
      const node = admissionNodes.get(id)
      if (node) admissionNodes.set(id, unconfirmed(node))
    }
    items.value = items.value.map(unconfirmed)
    if (selectedNode.value) selectedNode.value = unconfirmed(selectedNode.value)
  }
  async function rereadProbeTargets(ids: string[]) {
    const unique = [...new Set(ids)]
    invalidateEligibility(unique)
    for (let start = 0; start < unique.length && !disposed; start += 5) {
      await Promise.all(unique.slice(start, start + 5).map(async id => {
        try { await refreshNodeResult(id) } catch { /* The owned read already left admission unconfirmed. */ }
      }))
    }
  }
  async function refreshRejectedTargets(ids: string[]) {
    // A pre-rejection list Promise cannot confirm the post-rejection inventory.
    invalidateInventory()
    await Promise.all([readInventory(), rereadProbeTargets(ids)])
  }
  const requestGeneration = ref(0)
  const globalProbeKinds = ref<ProbeKind[]>([])
  let scheduleReadSequence = 0
  const initialLoaded = ref(false)
  const currentDetailId = ref('')
  const nodeDetailError = ref<NodeDetailError | null>(null)
  let nodeDetailSeq = 0
  let disposed = false
  let hasPoolSnapshot = false
  const listRead = createLatestRequest<void>()
  let inventoryRevision = 0
  function invalidateInventory() {
    inventoryRevision++
    listRead.invalidate()
  }
  if (getCurrentScope()) onScopeDispose(() => {
    disposed = true
    requestGeneration.value++
    nodeDetailSeq++
    listRead.invalidate()
  })

  const isDetailStale = computed(() => {
    return Boolean(
      nodeDetailError.value?.isStale &&
      nodeDetailError.value?.logicalId === selectedNode.value?.logicalId
    )
  })

  const detailErrorMessage = computed(() => {
    if (!nodeDetailError.value || nodeDetailError.value.logicalId !== selectedNode.value?.logicalId) {
      return ''
    }
    return nodeDetailError.value.message
  })

  function validManualKinds(value: unknown): value is ProbeKind[] {
    const supported: ProbeKind[] = ['baseline', 'geo', 'streaming', 'ai', 'ip_risk', 'speed']
    return Array.isArray(value) && value.length > 0 && value.every(kind => supported.includes(kind))
      && new Set(value).size === value.length
  }

  async function fetchGlobalScheduleKinds(): Promise<ProbeKind[]> {
    const sequence = ++scheduleReadSequence
    try {
      const res = await api.get<{ kinds?: unknown }>('/api/v1/probes/schedule')
      if (disposed || sequence !== scheduleReadSequence) throw new Error(uiText('操作已取消，请重新选择检测。', 'Action cancelled. Choose a probe again.'))
      if (!validManualKinds(res?.kinds)) throw new Error(uiText('全局检测项无效，请在设置中保存检测项后重试。', 'Global probe selection is invalid. Save the probe kinds in Settings and retry.'))
      globalProbeKinds.value = [...res.kinds]
      return [...res.kinds]
    } catch (cause) {
      if (sequence === scheduleReadSequence) globalProbeKinds.value = []
      throw new Error(uiText('未提交检测：无法读取全局检测项，请重试。', 'No probe submitted: could not read global probe kinds. Retry.') + ' ' + displayText(cause instanceof Error ? cause.message : ''))
    }
  }

  function applyPoolStateToNode(node: NormalizedNode): NormalizedNode {
    const probeState = probingNodeIds.value.has(node.logicalId) ? 'probing'
      : queuedNodeIds.value.has(node.logicalId) ? 'queued'
      : hasPoolSnapshot || isTerminal(probeStates.value[node.logicalId] ?? '') ? 'idle' : node.probeState
    // Pool/run evidence owns activity; a cached DTO must not keep a completed probe spinning
    const healthStatus = node.healthStatus === 'probing' || node.healthStatus === 'queued'
      ? 'unknown' : node.healthStatus
    const resultUnconfirmed = resultsToRefresh.value.has(node.logicalId) || resultRefreshFailedIds.value.has(node.logicalId)
    return {
      ...node, healthStatus, probeState,
      ...(resultUnconfirmed ? {
        healthStatus: 'unknown' as const, latencyMs: null,
        capabilities: { ...node.capabilities, baseline: 'unknown' as const },
        capabilityDetails: { ...node.capabilityDetails, baseline: { verdict: 'unknown' as const } },
      } : {}),
    }
  }

  function projectProbeState() {
    items.value = items.value.map(applyPoolStateToNode)
    if (selectedNode.value) selectedNode.value = applyPoolStateToNode(selectedNode.value)
  }

  function nextResultRead(logicalId: string) {
    const seq = (resultReadSeq.get(logicalId) ?? 0) + 1
    resultReadSeq.set(logicalId, seq)
    return seq
  }

  function recordRunState(ids: string[], state: ProbeRunState, runId: string) {
    // Feedback follows the latest accepted user action. An older overlapping
    // run may finish, but must not claim that the newer probe has finished too.
    for (const id of ids) if (latestNodeRun.get(id) === runId) {
      if (isTerminal(state) && probeStates.value[id] !== state) {
        nextResultRead(id)
        resultsToRefresh.value.add(id)
      }
      probeStates.value[id] = state
      const previous = probeReports.value[id]
      probeReports.value[id] = previous?.runId === runId
        ? { ...previous, runState: state }
        : { runId, runState: state, items: [], loaded: false, stale: false, readError: '' }
    }
  }

  function trackActiveRun(runId: string, ids: string[], state: ProbeRunState) {
    const previous = activeRuns.value.get(runId)
    // Plan membership can be proved after submission, for example on page 2.
    // Merging also preserves members discovered while an earlier poll awaits I/O.
    activeRuns.value = new Map(activeRuns.value).set(runId, {
      ids: [...new Set([...(previous?.ids ?? []), ...ids])], state,
    })
  }

  function readNodeReports(runId: string, ids: string[], run?: ProbeRun, fleetSequence?: number): Promise<void> {
    const canAdopt = (id: string) => fleetSequence != null && fleetProbe?.runId === runId && fleetProbe.sequence === fleetSequence && (latestNodeSequence.get(id) ?? 0) < fleetSequence && !nonFleetTargets.has(`${runId}/${id}`)
    const visible = new Set(items.value.map(node => node.logicalId))
    if (selectedNode.value) visible.add(selectedNode.value.logicalId)
    const targets = ids.filter(id => (latestNodeRun.get(id) === runId || canAdopt(id)) && (visible.has(id) || ids.length === 1 || visible.size === 0))
    if (!targets.length || disposed) return Promise.resolve()
    if (run && isTerminal(run.state) && targets.every(id => {
      const report = probeReports.value[id]
      return report?.loaded && !report.stale && report.readRunState === run.state
    })) return Promise.resolve()
    const key = `${runId}:${run?.state ?? ''}:${run?.updated_at ?? ''}:${targets.join(',')}`
    const pending = reportReads.get(key)
    if (pending) return pending
    const version = ++reportReadSequence
    targets.forEach(id => reportReadVersion.set(`${runId}/${id}`, version))
    const ownsRead = (id: string) => reportReadVersion.get(`${runId}/${id}`) === version
    for (const id of targets) if (latestNodeRun.get(id) === runId) probeReports.value[id] = { ...probeReports.value[id]!, reading: true }
    const request = (async () => {
      try {
        const current = run ?? await readRunStatus(runId)
        if (!current?.state) throw new Error('invalid run')
        if (disposed) return
        // Publish local ownership/diagnostic facts even when the items read fails.
        for (const id of targets) if (ownsRead(id) && latestNodeRun.get(id) === runId) {
          probeReports.value[id] = { ...probeReports.value[id]!, failureReason: current.failure_reason, executionNote: current.execution_note, createdAt: current.created_at, deadlineAt: current.deadline_at }
        }
        const collected: ProbeItem[] = []
        if (current.progress_available !== false) {
          for (let start = 0; start < targets.length; start += 100) {
            const group = targets.slice(start, start + 100)
            const query = new URLSearchParams()
            group.forEach(id => query.append('node_logical_id', id))
            const groupItems: ProbeItem[] = []
            let total = 0
            for (let page = 1; page <= 10; page++) {
              const response = await api.get<{ items: ProbeItem[]; total: number }>(`/api/v1/probes/runs/${encodeURIComponent(runId)}/items?${query}`, { params: { page, page_size: 100 } })
              if (!Array.isArray(response?.items) || !Number.isSafeInteger(response.total) || response.total < 0) throw new Error('invalid item page')
              if (page === 1) total = response.total
              if (total !== response.total || response.items.some(item => item.run_id !== runId || !group.includes(item.node_logical_id))) throw new Error('inconsistent item page')
              groupItems.push(...response.items)
              if (groupItems.length >= total) break
              if (!response.items.length || page === 10) throw new Error('incomplete item pages')
            }
            if (groupItems.length !== total || new Set(groupItems.map(item => item.id)).size !== total) throw new Error('inconsistent item count')
            collected.push(...groupItems)
          }
        }
        if (disposed) return
        const syncedAt = new Date().toISOString()
        const adoptedIds: string[] = []
        for (const id of targets) {
          if (!ownsRead(id)) continue
          const nodeItems = collected.filter(item => item.node_logical_id === id)
          if (canAdopt(id)) {
            if (!nodeItems.length) { nonFleetTargets.add(`${runId}/${id}`); continue }
            latestNodeRun.set(id, runId)
            latestNodeSequence.set(id, fleetSequence!)
            probeStates.value[id] = current.state
            adoptedIds.push(id)
          }
          if (latestNodeRun.get(id) !== runId) continue
          probeReports.value[id] = {
            runId, runState: current.state, readRunState: current.state, createdAt: current.created_at, deadlineAt: current.deadline_at,
            failureReason: current.failure_reason, executionNote: current.execution_note,
            items: nodeItems, loaded: true, reading: false, stale: false, readError: '', syncedAt,
          }
        }
        if (adoptedIds.length && !isTerminal(current.state)) trackActiveRun(runId, adoptedIds, current.state)
      } catch {
        if (disposed) return
        for (const id of targets) if (ownsRead(id) && latestNodeRun.get(id) === runId) {
          const previous = probeReports.value[id]!
          probeReports.value[id] = { ...previous, reading: false, stale: previous.loaded, readError: uiText('本次执行项读取失败', 'Could not read this run’s items') }
        }
      }
    })().finally(() => reportReads.delete(key))
    reportReads.set(key, request)
    return request
  }

  async function readVisibleFleetReports() {
    const fleet = fleetProbe
    if (!fleet || disposed) return
    const visible = new Set(items.value.map(node => node.logicalId))
    if (selectedNode.value) visible.add(selectedNode.value.logicalId)
    const candidates = [...visible].filter(id => (latestNodeSequence.get(id) ?? 0) < fleet.sequence && !nonFleetTargets.has(`${fleet.runId}/${id}`))
    if (!candidates.length) return
    try {
      const run = await readRunStatus(fleet.runId)
      if (fleetProbe === fleet && !disposed) await readNodeReports(fleet.runId, candidates, run, fleet.sequence)
    } catch { /* A failed read proves no membership; retain confirmed identities. */ }
  }

  async function refreshNodeResult(logicalId: string): Promise<NormalizedNode | null> {
    if (disposed) return null
    const seq = nextResultRead(logicalId)
    const admissionRead = ++admissionSequence
    invalidateEligibility([logicalId], admissionRead)
    let response: NodeDetailResponse | NodeRecord
    try {
      response = await api.get<NodeDetailResponse | NodeRecord>(`/api/v1/nodes/${encodeURIComponent(logicalId)}`)
    } catch (cause) {
      if (disposed || resultReadSeq.get(logicalId) !== seq) return null
      const newer = nodeSnapshots.get(logicalId)
      if (newer && newer.sequence > admissionRead) return adoptEligibility(applyPoolStateToNode(newer.node), admissionRead)
      invalidateEligibility([logicalId], admissionRead)
      throw cause
    }
    if (disposed || resultReadSeq.get(logicalId) !== seq) return null
    const raw = extractNodeRecord(response)
    if (!raw || raw.logical_id !== logicalId) throw new Error(uiText('节点结果无效，请刷新重试', 'Invalid node result. Refresh and retry.'))
    const node = normalizeNode(raw)
    const current = items.value.find((node) => node.logicalId === logicalId)
      ?? (selectedNode.value?.logicalId === logicalId ? selectedNode.value : null)
    const resolved = resolveListedNode(node, connectionUpdateSequence, current, admissionRead)
    const confirmsResult = resolved.connectionRevision === node.connectionRevision
    if (confirmsResult) {
      resultsToRefresh.value.delete(logicalId)
      resultRefreshFailedIds.value.delete(logicalId)
      refreshAttempts.delete(logicalId)
    }
    const refreshed = adoptEligibility(applyPoolStateToNode(resolved), admissionRead)
    admissionNodes.set(logicalId, refreshed)
    const index = items.value.findIndex((node) => node.logicalId === logicalId)
    if (index >= 0) items.value[index] = refreshed
    // Background refresh must never navigate the detail drawer
    if (selectedNode.value?.logicalId === logicalId) {
      selectedNode.value = refreshed
      nodeDetailError.value = null
    }
    return confirmsResult ? refreshed : null
  }

  function isTerminal(state: string) {
    return ['succeeded', 'failed', 'cancelled', 'expired'].includes(state)
  }

  function readRunStatus(runId: string): Promise<ProbeRun> {
    const pending = runReads.get(runId)
    if (pending) return pending
    const request = api.get<ProbeRun>(`/api/v1/probes/runs/${encodeURIComponent(runId)}`)
      .then(run => { if (run?.id === runId && !disposed) knownRuns.set(runId, run); return run })
      .finally(() => { runReads.delete(runId) })
    runReads.set(runId, request)
    return request
  }

  function syncPoolStatus(): Promise<void> {
    if (disposed) return Promise.resolve()
    if (poolSync) return poolSync
    poolSyncing.value = true
    poolSync = readPoolStatus().finally(() => { poolSync = null; poolSyncing.value = false })
    return poolSync
  }

  async function readPoolStatus(): Promise<void> {
    let statusUnavailable = false
    const previouslyActive = new Set([
      ...probingNodeIds.value, ...queuedNodeIds.value,
      ...items.value.filter(node => node.probeState !== 'idle').map(node => node.logicalId),
      ...(selectedNode.value && selectedNode.value.probeState !== 'idle' ? [selectedNode.value.logicalId] : []),
    ])
    const finishedIds = resultsToRefresh.value
    const runs = [...activeRuns.value.entries()]
    await Promise.all(runs.map(async ([id, tracked]) => {
      try {
        const run = await readRunStatus(id)
        if (disposed) return
        if (!run?.state) { statusUnavailable = true; return }
        recordRunState(tracked.ids, run.state, id)
        await readNodeReports(id, tracked.ids, run)
        if (disposed) return
        const trackedIds = activeRuns.value.get(id)?.ids ?? tracked.ids
        if (isTerminal(run.state)) {
          recordRunState(trackedIds, run.state, id)
          invalidateInventory()
          const nextRuns = new Map(activeRuns.value)
          nextRuns.delete(id)
          activeRuns.value = nextRuns
          trackedIds.forEach((nodeId) => finishedIds.add(nodeId))
        } else {
          trackActiveRun(id, trackedIds, run.state)
        }
      } catch {
        statusUnavailable = true
        // Preserve the last server evidence when the status endpoint is unavailable
      }
    }))
    if (disposed) return
    // Terminal requests no longer live in activeRuns, but a failed or not-yet-
    // visible item read still needs an explicit retry on the normal refresh path.
    const reportRetries = new Map<string, string[]>()
    const visibleReportIds = new Set(items.value.map(node => node.logicalId))
    if (selectedNode.value) visibleReportIds.add(selectedNode.value.logicalId)
    for (const nodeId of visibleReportIds) {
      const report = probeReports.value[nodeId]
      if (report && !runs.some(([id]) => id === report.runId) && isTerminal(report.runState) && (!report.loaded || report.stale || report.readRunState !== report.runState)) {
        reportRetries.set(report.runId, [...(reportRetries.get(report.runId) ?? []), nodeId])
      }
    }
    await Promise.all([...reportRetries].map(([id, ids]) => readNodeReports(id, ids)))
    await readVisibleFleetReports()
    if (disposed) return
    try {
      const res = await api.get<ProbePoolStatus>('/api/v1/probes/pool', {
        params: { view: 'activity' },
      })
      if (disposed) return
      if (res && Array.isArray(res.probing_node_ids) && Array.isArray(res.queued_node_ids)) {
        const nextActive = new Set([...res.probing_node_ids, ...res.queued_node_ids])
        if (hasPoolSnapshot && (nextActive.size !== previouslyActive.size || [...nextActive].some(id => !previouslyActive.has(id)))) {
          invalidateInventory()
        }
        hasPoolSnapshot = true
        poolSnapshot.value = res
        poolSyncedAt.value = new Date().toISOString()
        poolProbingIds.value = new Set(res.probing_node_ids ?? [])
        poolQueuedIds.value = new Set((res.queued_node_ids ?? []).filter((id) => !poolProbingIds.value.has(id)))
        const activeWorkIds = [...new Set([
          ...activeRuns.value.keys(), ...(res.tasks ?? []).map(task => task.run_id), ...(res.draining_run_ids ?? []),
          ...[...knownRuns.values()].filter(run => !isTerminal(run.state)).map(run => run.id),
        ])]
        // Keep the last observed terminal progress visible after its final task
        // leaves the pool. Active runs take priority within the existing five-row view.
        const recentTerminalIds = [...knownRuns.values()].filter(run => isTerminal(run.state))
          .sort((a, b) => b.created_at.localeCompare(a.created_at)).map(run => run.id)
        const currentRunIds = [...new Set([...activeWorkIds, ...recentTerminalIds])].slice(0, 5)
        await Promise.all(currentRunIds.filter(id => !runs.some(([trackedId]) => trackedId === id) && !isTerminal(knownRuns.get(id)?.state ?? '')).map(async id => {
          try { await readRunStatus(id) } catch { statusUnavailable = true }
        }))
        if (disposed) return
        currentWorkRuns.value = currentRunIds.flatMap(id => knownRuns.has(id) ? [knownRuns.get(id)!] : [])
        for (const id of knownRuns.keys()) if (!currentRunIds.includes(id) && !activeRuns.value.has(id)) knownRuns.delete(id)
        for (const id of previouslyActive) {
          if (!probingNodeIds.value.has(id) && !queuedNodeIds.value.has(id)) finishedIds.add(id)
        }
      } else {
        statusUnavailable = true
      }
    } catch {
      statusUnavailable = true
      // A pool failure is not completion evidence
    }
    if (disposed) return
    poolError.value = statusUnavailable
      ? uiText('检测状态暂时无法同步，当前保留最近一次状态；可刷新重试。', 'Probe status could not synchronize. The last known state is retained; refresh to retry.')
      : ''
    projectProbeState()
    const visibleIds = new Set(items.value.map((node) => node.logicalId))
    if (selectedNode.value) visibleIds.add(selectedNode.value.logicalId)
    await Promise.all([...finishedIds].filter((id) => visibleIds.has(id)).map(async (id) => {
      try {
        if (await refreshNodeResult(id)) return
      } catch {
        if (selectedNode.value?.logicalId === id) {
          nodeDetailError.value = { logicalId: id, status: 0, isStale: true, message: uiText('检测已结束，但结果刷新失败，请重试详情', 'Probe ended, but results could not refresh. Retry node details.') }
        }
      }
      const attempts = (refreshAttempts.get(id) ?? 0) + 1
      refreshAttempts.set(id, attempts)
      if (attempts >= 3) {
        finishedIds.delete(id)
        resultRefreshFailedIds.value.add(id)
      }
    }))
  }

  function resolveListedNode(node: NormalizedNode, connectionSequence: number, listedNode: NormalizedNode | null | undefined, readSequence: number): NormalizedNode {
    const saved = connectionUpdates.get(node.logicalId)
    const snapshot = nodeSnapshots.get(node.logicalId)
    const candidates = [
      saved?.node,
      listedNode,
      selectedNode.value?.logicalId === node.logicalId ? selectedNode.value : null,
      snapshot?.node,
    ]
    const current = candidates.reduce<NormalizedNode | null>((latest, candidate) => {
      if (!candidate) return latest
      return !latest || (candidate.connectionRevision ?? 0) >= (latest.connectionRevision ?? 0) ? candidate : latest
    }, null)
    const nodeRevision = node.connectionRevision ?? 0
    const currentRevision = current?.connectionRevision ?? 0
    const olderRevision = current && nodeRevision < currentRevision
    const olderRead = snapshot && readSequence < snapshot.sequence && nodeRevision <= currentRevision
    const savedSinceRead = saved && saved.sequence > connectionSequence
      && nodeRevision <= (saved.node.connectionRevision ?? 0)
    // Adopt all current evidence together. A late equal-revision response must
    // not replace newer risk, health or latency; qualification has its own order.
    if (current && (olderRevision || olderRead || savedSinceRead)) {
      return { ...current, probeEligibility: node.probeEligibility }
    }
    nodeSnapshots.set(node.logicalId, { sequence: Math.max(readSequence, snapshot?.sequence ?? 0), node })
    return node
  }

  function parseHealthSummary(summary: NodeHealthSummary | null | undefined): NodeHealthSummary | null {
    if (!summary || summary.scope !== 'enabled_subscriptions'
      || typeof summary.observed_at !== 'string' || !Number.isFinite(Date.parse(summary.observed_at))) return null
    const counts = [summary.all, summary.healthy, summary.unhealthy, summary.unknown]
    if (!counts.every(count => Number.isSafeInteger(count) && count >= 0)
      || summary.healthy + summary.unhealthy + summary.unknown !== summary.all) return null
    const probing = summary.probing ?? null
    if (probing !== null && (!Number.isSafeInteger(probing) || probing < 0 || probing > summary.all)) return null
    return { ...summary, probing }
  }

  let loadedQueryKey: string | null = null
  function readInventory(syncActivity = false): Promise<void> {
    if (disposed) return Promise.resolve()
    const params: Record<string, string | number> = {
      page: page.value, page_size: pageSize.value, include_summary: 'true', scope: 'enabled_subscriptions',
      sort_by: 'display_name', sort_order: 'asc',
    }
    if (protocolFilter.value && protocolFilter.value !== 'all') params.protocol = protocolFilter.value
    if (riskBandFilter.value !== 'all') params.ip_risk_band = riskBandFilter.value
    if (riskScoreMax.value !== '') params.ip_risk_score_max = riskScoreMax.value
    if (speedMinKiBS.value !== '') params.speed_min_kib_s = speedMinKiBS.value
    if (searchQuery.value.trim()) params.search = searchQuery.value.trim()
    if (healthFilter.value === 'probing') params.probe_state = 'active'
    else if (healthFilter.value !== 'all') {
      params.health_status = ['unknown', 'untested', 'undetermined'].includes(healthFilter.value)
        ? 'unknown' : healthFilter.value === 'degraded' ? 'healthy' : healthFilter.value
    }
    const key = JSON.stringify(params)
    return listRead.run(key, async () => {
      const queryChanged = loadedQueryKey !== key
      if (loadedQueryKey !== null && queryChanged) {
        // Never present the previous query as a successful result for the next one.
        items.value = []
        healthSummary.value = null
        initialLoaded.value = false
        lastSyncedAt.value = ''
      }
      loadedQueryKey = key
      const generation = ++requestGeneration.value
      const current = () => !disposed && generation === requestGeneration.value
      const requestedPage = Number(params.page)
      let targetPage = requestedPage
      let clamped = false
      resolvedClamp.value = null
      const connectionSequence = connectionUpdateSequence
      let admissionRead = ++admissionSequence
      loading.value = true
      invalidateEligibility(items.value.map(node => node.logicalId), admissionRead)
      error.value = ''
      try {
        // Pool changes can invalidate inventory. Resolve them before taking the
        // list snapshot, never as a dependency of each individual page read.
        if (syncActivity) await syncPoolStatus()
        while (current()) {
          const readRevision = inventoryRevision
          let result: NodePage
          // Each retry is a new canonical snapshot, separate from connection revisions.
          admissionRead = ++admissionSequence
          try {
            result = await api.get<NodePage>('/api/v1/nodes', { params: { ...params, page: targetPage } })
          } catch (cause) {
            if (!current()) return
            if (readRevision !== inventoryRevision) continue
            throw cause
          }
          if (!current()) return
          // A write/terminal transition occurred during the read: issue a new
          // server read, rather than discard the only result or reuse its Promise.
          if (readRevision !== inventoryRevision) continue
          if (!Number.isSafeInteger(result.total) || result.total < 0) {
            throw new Error(uiText('节点总数响应无效，请重试。', 'Invalid node count. Retry.'))
          }
          const lastPage = Math.max(1, Math.ceil(result.total / Number(params.page_size)))
          if (targetPage > lastPage) {
            // At most one corrective read: a continuously shrinking list must
            // not turn one navigation or poll into an unbounded page hunt.
            if (clamped) throw new Error(uiText('节点数量仍在变化，请重试当前页。', 'The node count is still changing. Retry this page.'))
            targetPage = lastPage
            clamped = true
            continue
          }
          const currentNodes = new Map(items.value.map(node => [node.logicalId, node]))
          const normalized = (result.items || []).map(raw => {
            const node = normalizeNode(raw)
            const resolved = resolveListedNode(node, connectionSequence, currentNodes.get(node.logicalId), admissionRead)
            if (node.connectionRevision === resolved.connectionRevision) {
              resultsToRefresh.value.delete(node.logicalId)
              resultRefreshFailedIds.value.delete(node.logicalId)
              refreshAttempts.delete(node.logicalId)
            }
            return adoptEligibility(applyPoolStateToNode(resolved), admissionRead)
          })
          for (const node of normalized) {
            admissionNodes.set(node.logicalId, node)
            if (selectedNode.value?.logicalId === node.logicalId) {
              selectedNode.value = node
              if (admissionReads.get(node.logicalId) === admissionRead) nodeDetailError.value = null
            }
          }
          items.value = [...new Map(normalized.map(node => [node.logicalId, node])).values()]
          page.value = targetPage
          if (clamped) resolvedClamp.value = { requested: requestedPage, page: targetPage }
          loadedQueryKey = JSON.stringify({ ...params, page: targetPage })
          total.value = result.total
          healthSummary.value = parseHealthSummary(result.summary)
          initialLoaded.value = true
          lastSyncedAt.value = new Date().toISOString()
          failureMode.value = null
          await readVisibleFleetReports()
          if (!current()) return
          if (readRevision !== inventoryRevision) continue
          return
        }
      } catch (cause) {
        if (current()) {
          const message = displayText(cause instanceof Error ? cause.message : uiText('加载节点列表失败', 'Could not load nodes.'))
          healthSummary.value = null
          failureMode.value = initialLoaded.value ? 'refresh' : 'initial'
          error.value = message
          invalidateEligibility(items.value.map(node => node.logicalId), admissionRead)
        }
      } finally {
        if (current()) {
          loading.value = false
        }
      }
    })
  }

  // A run may start and finish between activity snapshots. Requery only the
  // current page and whole-scope facets; reads never accumulate earlier pages.
  async function syncNodes(): Promise<void> {
    await syncPoolStatus()
    await readInventory()
  }

  function load(resetPage = true): Promise<void> {
    if (resetPage) page.value = 1
    return readInventory(true)
  }

  function goToPage(value: number): Promise<void> {
    if (!Number.isSafeInteger(value) || value < 1) return Promise.resolve()
    page.value = Math.min(value, pageCount.value)
    return readInventory()
  }

  function changePageSize(value: number): Promise<void> {
    if (![25, 50, 100].includes(value)) return Promise.resolve()
    pageSize.value = value
    page.value = 1
    return readInventory()
  }

  function extractNodeRecord(res: NodeDetailResponse | NodeRecord | null | undefined): NodeRecord | undefined {
    if (!res || typeof res !== 'object') return undefined
    if ('node' in res && res.node) {
      return {
        ...res.node,
        sources: Array.isArray(res.sources) ? res.sources : res.node.sources,
        ip_risk_summary: res.ip_risk_summary ?? res.node.ip_risk_summary,
      }
    }
    if ('logical_id' in res || 'logicalId' in (res as any)) {
      return res as NodeRecord
    }
    return undefined
  }

  function invalidateNodeDetail() {
    nodeDetailSeq++
    currentDetailId.value = ''
    loadingDetail.value = false
  }

  async function fetchNodeDetail(logicalId: string): Promise<NormalizedNode | null> {
    const seq = ++nodeDetailSeq
    const resultSeq = nextResultRead(logicalId)
    const admissionRead = ++admissionSequence
    const connectionSequence = connectionUpdateSequence
    invalidateEligibility([logicalId], admissionRead)
    const existing = items.value.find((n) => n.logicalId === logicalId)
      ?? (selectedNode.value?.logicalId === logicalId ? selectedNode.value : null)
    if (existing) {
      selectedNode.value = existing
    }
    loadingDetail.value = true
    currentDetailId.value = logicalId
    if (nodeDetailError.value?.logicalId === logicalId) {
      nodeDetailError.value = null
    }
    try {
      const res = await api.get<NodeDetailResponse | NodeRecord>(`/api/v1/nodes/${encodeURIComponent(logicalId)}`)
      if (seq !== nodeDetailSeq || currentDetailId.value !== logicalId || resultReadSeq.get(logicalId) !== resultSeq) return null
      const rawNode = extractNodeRecord(res)
      if (rawNode && rawNode.logical_id === logicalId) {
        const node = normalizeNode(rawNode)
        const current = items.value.find((n) => n.logicalId === logicalId)
          ?? (selectedNode.value?.logicalId === logicalId ? selectedNode.value : null)
        const resolved = resolveListedNode(node, connectionSequence, current, admissionRead)
        // A connection revision cannot veto a newer inventory qualification.
        if (resolved.connectionRevision === node.connectionRevision) {
          resultsToRefresh.value.delete(logicalId)
          resultRefreshFailedIds.value.delete(logicalId)
          refreshAttempts.delete(logicalId)
        }
        const detailed = adoptEligibility(applyPoolStateToNode(resolved), admissionRead)
        admissionNodes.set(logicalId, detailed)
        selectedNode.value = detailed
        nodeDetailError.value = null
        const idx = items.value.findIndex((n) => n.logicalId === logicalId)
        if (idx >= 0) {
          items.value[idx] = detailed
        }
        return detailed
      }
      throw new Error(uiText('节点详情未确认，请重试读取。', 'Node details are unconfirmed. Reload to retry.'))
    } catch (cause) {
      if (seq !== nodeDetailSeq || currentDetailId.value !== logicalId || resultReadSeq.get(logicalId) !== resultSeq) return null
      const newer = nodeSnapshots.get(logicalId)
      if (newer && newer.sequence > admissionRead) return adoptEligibility(applyPoolStateToNode(newer.node), admissionRead)
      let status = 0
      let message = uiText('网络连接失败，请检查网络后重试', 'Network connection failed. Check your connection and retry.')
      if (cause instanceof ApiError) {
        status = cause.status
        message = cause.status === 404
          ? uiText('未找到该节点（可能已移除），请刷新台账 (404)', 'Node not found (it may have been removed). Refresh the ledger (404)')
          : uiText(`获取节点详情失败 (${cause.status})`, `Failed to load node details (${cause.status})`)
      } else if (cause instanceof Error && cause.message) {
        message = displayText(cause.message)
      }
      invalidateEligibility([logicalId], admissionRead)
      nodeDetailError.value = {
        logicalId,
        status,
        message,
        isStale: Boolean(existing),
      }
      return existing
    } finally {
      if (seq === nodeDetailSeq && currentDetailId.value === logicalId) {
        loadingDetail.value = false
      }
    }
  }

  async function fetchNodeSourceHistory(logicalId: string): Promise<NodeSourceHistoryData | null> {
    try {
      const res = await api.get<NodeSourceHistoryData | { data: NodeSourceHistoryData }>(
        `/api/v1/nodes/${encodeURIComponent(logicalId)}/source-history`
      )
      if (res && typeof res === 'object' && 'data' in res && (res as any).data) {
        return (res as any).data as NodeSourceHistoryData
      }
      if (
        res &&
        typeof res === 'object' &&
        (Array.isArray((res as any).current_sources) ||
          Array.isArray((res as any).history) ||
          typeof (res as any).attribution_status === 'string')
      ) {
        return res as NodeSourceHistoryData
      }
      return null
    } catch (err) {
      throw err
    }
  }

  async function submitProbe(
    logicalIds: string[],
    kinds?: ProbeKind[],
    waitBriefly = false,
    target: 'selected' | 'all' = 'selected',
    manualSpeed = false,
  ): Promise<{ ok: boolean; runId?: string; state?: ProbeRunState; error?: string; refreshed?: boolean }> {
    logicalIds = [...logicalIds]
    kinds = kinds && [...kinds]
    if (disposed) return { ok: false }
    if (target === 'selected' && logicalIds.length === 0) {
      return { ok: false, error: uiText('请先选择需要检测的节点', 'Select nodes to probe first.') }
    }
    const ids = target === 'selected' ? [...new Set(logicalIds)] : items.value.map((node) => node.logicalId)
    if (submittingProbes.value || ids.some((id) => pendingProbeIds.value.has(id))) {
      return { ok: false, error: uiText('检测请求正在提交，请勿重复操作', 'A probe request is being submitted. Please wait.') }
    }
    if (target === 'selected') {
      const blocked = ids.find(id => !nodeProbeEligibility(admissionTarget(id)).eligible)
      if (blocked) {
        const feedback = nodeProbeUnavailableReason(admissionTarget(blocked))
        // A blocked click is not a new submission. Retain the last server
        // rejection while the independent eligibility state explains the gate.
        ids.forEach(id => { probeSubmissionErrors.value[id] ??= feedback })
        return { ok: false, error: feedback }
      }
    }
    submittingProbes.value = true
    let submissionPending = true
    ids.forEach((id) => {
      pendingProbeIds.value.add(id)
      delete probeSubmissionErrors.value[id]
    })
    let postStarted = false
    try {
      const effectiveKinds = kinds ?? await fetchGlobalScheduleKinds()
      if (disposed) return { ok: false }
      if (!validManualKinds(effectiveKinds)) throw new Error(uiText('检测项无效，请重新选择。', 'Invalid probe selection. Choose again.'))
      // Eligibility may change while the settings request is in flight. Never
      // silently reduce a cross-page selection or post after it became invalid.
      const blocked = target === 'selected' && ids.find(id => !nodeProbeEligibility(admissionTarget(id)).eligible)
      if (blocked) throw new Error(nodeProbeUnavailableReason(admissionTarget(blocked)))
      postStarted = true
      const res = await api.post<CreateProbeRunResponse>('/api/v1/probes/runs', {
        ...(manualSpeed ? { manual_speed: true } : { target, config_revision: '' }),
        node_logical_ids: target === 'all' ? [] : ids, kinds: effectiveKinds,
      }, { headers: { 'Idempotency-Key': generateIdempotencyKey() } })
      if (disposed) return { ok: false }
      if (!res?.run_id || !['queued', 'running', 'succeeded', 'failed', 'cancelled', 'expired'].includes(res.state)) {
        throw new Error(uiText('未获得有效检测任务，请重试', 'No valid probe run was returned. Please retry.'))
      }
      invalidateInventory()
      let state = res.state
      const sequence = ++acceptedProbeSequence
      if (target === 'all') fleetProbe = { runId: res.run_id, sequence }
      ids.forEach(id => { latestNodeRun.set(id, res.run_id); latestNodeSequence.set(id, sequence) })
      recordRunState(ids, state, res.run_id)
      ids.forEach((id) => {
        if (isTerminal(state)) resultsToRefresh.value.add(id)
        else resultsToRefresh.value.delete(id)
        resultRefreshFailedIds.value.delete(id)
        refreshAttempts.delete(id)
      })
      submittingProbes.value = false
      submissionPending = false
      ids.forEach((id) => pendingProbeIds.value.delete(id))
      let refreshed = false
      if (!isTerminal(state)) trackActiveRun(res.run_id, ids, state)
      projectProbeState()
      for (let attempt = 0; !disposed && waitBriefly && attempt < 6 && !isTerminal(state); attempt++) {
        await new Promise((resolve) => setTimeout(resolve, 350))
        if (disposed) break
        try {
          const run = await readRunStatus(res.run_id)
          if (!run?.state) break
          state = run.state
          recordRunState(ids, state, res.run_id)
          await readNodeReports(res.run_id, ids, run)
          if (isTerminal(state)) {
            const nextRuns = new Map(activeRuns.value)
            nextRuns.delete(res.run_id)
            activeRuns.value = nextRuns
          } else trackActiveRun(res.run_id, ids, state)
          projectProbeState()
        } catch { break }
      }
      if (isTerminal(state)) {
        await readNodeReports(res.run_id, ids)
        invalidateInventory()
        const nextRuns = new Map(activeRuns.value)
        nextRuns.delete(res.run_id)
        activeRuns.value = nextRuns
        // A terminal ledger state does not release scheduler resources. The pool owns that evidence.
        projectProbeState()
        const results = await Promise.all(ids.map(async (id) => {
          try {
            const updated = Boolean(await refreshNodeResult(id))
            if (!updated) resultsToRefresh.value.add(id)
            return updated
          } catch { resultsToRefresh.value.add(id); return false }
        }))
        refreshed = results.every(Boolean)
        projectProbeState()
      }
      return {
        ok: state === 'queued' || state === 'running' || state === 'succeeded', runId: res.run_id, state, refreshed,
        error: state === 'failed' ? uiText('本次检测未能完成，请重试。', 'This probe could not finish. Please retry.')
          : state === 'cancelled' ? uiText('检测已取消', 'Probe cancelled.')
          : state === 'expired' ? uiText('检测已超时', 'Probe expired.') : undefined,
      }
    } catch (cause) {
      if (disposed) return { ok: false }
      const message = displayText(cause instanceof Error ? cause.message : uiText('提交节点检测失败', 'Could not submit node probe.'))
      if (!postStarted) {
        ids.forEach(id => { probeSubmissionErrors.value[id] = message })
        return { ok: false, error: message }
      }
      if (cause instanceof ApiError && cause.status === 422 && (cause.code === 'invalid_probe_target' || manualSpeed && cause.code === 'invalid_speed_target')) {
        const feedback = uiText('本次未检测，节点可能已移出当前库存。已重新读取，请确认后再试。', 'Not probed. A node may have left the inventory. The selection was reloaded; review before retrying.')
        ids.forEach(id => { probeSubmissionErrors.value[id] = feedback })
        await refreshRejectedTargets(ids)
        return { ok: false, error: feedback }
      }
      if (cause instanceof ApiError && ['execution_owner_unconfirmed', 'execution_start_failed'].includes(cause.code) && cause.details && typeof cause.details === 'object') {
        const details = cause.details as Record<string, unknown>
        if (typeof details.run_id === 'string' && typeof details.state === 'string' && ['queued', 'running', 'succeeded', 'failed', 'cancelled', 'expired'].includes(details.state)) {
          const runId = details.run_id, state = details.state as ProbeRunState
          const sequence = ++acceptedProbeSequence
          if (target === 'all') fleetProbe = { runId, sequence }
          ids.forEach(id => { latestNodeRun.set(id, runId); latestNodeSequence.set(id, sequence) })
          recordRunState(ids, state, runId)
          for (const id of ids) probeReports.value[id] = { ...probeReports.value[id]!, executionNote: cause.code, deadlineAt: typeof details.deadline_at === 'string' ? details.deadline_at : undefined }
          if (!isTerminal(state)) trackActiveRun(runId, ids, state)
          else await readNodeReports(runId, ids)
          return { ok: false, runId, state, error: uiText('原检测已受理，但当前实例无法启动原计划；请查看本次检测，避免重复提交。', 'The original probe was accepted, but this instance cannot launch its plan. Inspect this run before submitting again.') }
        }
      }
      const rejected = cause instanceof ApiError && cause.status >= 400 && cause.status < 500
      const feedback = rejected ? message : uiText('请求未确认，请先刷新进度或查看检测记录，避免重复提交。', 'Request unconfirmed. Refresh progress or check probe history before submitting again.') + ' ' + message
      ids.forEach(id => { probeSubmissionErrors.value[id] = feedback })
      return { ok: false, error: feedback }
    } finally {
      if (submissionPending) {
        submittingProbes.value = false
        ids.forEach((id) => pendingProbeIds.value.delete(id))
      }
      projectProbeState()
    }
  }

  async function probeSingleNode(logicalId: string, kinds?: ProbeKind[]): Promise<Awaited<ReturnType<typeof submitProbe>>> {
    if (submittingProbes.value || pendingProbeIds.value.has(logicalId)) return { ok: false, error: uiText('检测请求正在提交，请稍候。', 'A probe request is being submitted. Please wait.') }
    const sequence = ++singleProbeSequence
    probingNodeId.value = logicalId
    try { return await submitProbe([logicalId], kinds, true) }
    finally { if (sequence === singleProbeSequence) probingNodeId.value = null }
  }

  // A separate explicit action: never inherits schedule kinds or expands to the fleet.
  async function measureNodeSpeed(logicalId: string): Promise<{ ok: boolean; error?: string }> {
    if (disposed) return { ok: false }
    if (speedingNodeId.value) return { ok: false, error: uiText('已有测速正在执行，请等待完成。', 'A bandwidth measurement is already running. Please wait.') }
    if (!logicalId || logicalId.trim() !== logicalId) return { ok: false, error: uiText('请选择有效节点。', 'Select a valid node.') }
    speedingNodeId.value = logicalId
    const target = (selectedNode.value?.logicalId === logicalId ? selectedNode.value : null)
      ?? items.value.find((node) => node.logicalId === logicalId)
    if (!nodeProbeEligibility(admissionTarget(logicalId)).eligible) {
      speedingNodeId.value = null
      return { ok: false, error: nodeProbeUnavailableReason(admissionTarget(logicalId)) }
    }
    const previousObservedAt = target?.capabilityDetails.speed?.observed_at
    const connectionRevision = target?.connectionRevision
    try {
      const created = await submitProbe([logicalId], ['speed'], false, 'selected', true)
      if (!created.runId) return { ok: false, error: created.error || uiText('未能创建测速任务，请重试。', 'Could not create bandwidth measurement. Retry.') }
      if (!created.ok && !isTerminal(created.state ?? '')) return { ok: false, error: created.error }
      const runId = created.runId
      let state = created.state!
      for (let attempt = 0; !disposed && attempt < 60 && !isTerminal(state); attempt++) {
        await new Promise((resolve) => setTimeout(resolve, 1000))
        if (disposed) break
        const run = await readRunStatus(runId)
        state = run.state
        recordRunState([logicalId], state, runId)
        await readNodeReports(runId, [logicalId], run)
      }
      if (disposed) return { ok: false }
      if (isTerminal(state)) {
        invalidateInventory()
        const nextRuns = new Map(activeRuns.value)
        nextRuns.delete(runId)
        activeRuns.value = nextRuns
      }
      const refreshed = await refreshNodeResult(logicalId)
      if (!isTerminal(state)) {
        return { ok: false, error: uiText('测速仍在执行，暂未获得本次结果；稍后刷新节点状态查看。', 'Bandwidth measurement is still running. Refresh node results later.') }
      }
      const report = probeReports.value[logicalId]
      const speedItem = report?.runId === runId && report.loaded && !report.stale && report.readRunState === state
        ? report.items.find(item => item.run_id === runId && item.node_logical_id === logicalId && item.kind === 'speed') : undefined
      if (!speedItem || speedItem.state !== 'completed' || speedItem.verdict !== 'available' || !speedItem.observation_id) {
        return { ok: false, error: uiText('本次测速尚无已确认的可用结果，请查看本次检测明细；历史结果不代表本次成功。', 'This measurement has no confirmed available result. Inspect this probe; previous results do not indicate success.') }
      }
      const observation = await api.get<ProbeObservation>(`/api/v1/probes/runs/${encodeURIComponent(runId)}/observations/${encodeURIComponent(speedItem.observation_id)}`)
      if (disposed) return { ok: false }
      if (!observation || observation.id !== speedItem.observation_id || observation.probe_run_id !== runId || observation.node_logical_id !== logicalId || observation.kind !== 'speed' || observation.verdict !== 'available') {
        return { ok: false, error: uiText('无法确认本次测速的来源，请重试读取检测明细。', 'Could not confirm this measurement’s source. Retry reading its details.') }
      }
      if (!refreshed || (connectionRevision != null && (refreshed.connectionRevision !== connectionRevision || observation.connection_revision !== connectionRevision || speedItem.connection_revision !== connectionRevision))) {
        return { ok: false, error: uiText('节点连接已变更或结果被更新，请重新测速。', 'The connection or result changed during measurement. Measure again.') }
      }
      const speed = refreshed.capabilityDetails.speed
      const observedAt = Date.parse(speed?.observed_at ?? '')
      const previousAt = Date.parse(previousObservedAt ?? '')
      // Compare server observations with each other, not the browser clock (which can drift).
      if (!Number.isFinite(observedAt) || observedAt !== Date.parse(observation.observed_at) || speed?.throughput !== observation.throughput || (Number.isFinite(previousAt) && observedAt <= previousAt)) {
        return { ok: false, error: uiText('任务已结束，但未取得新的测速证据；请刷新详情后重试。', 'The task ended without new speed evidence. Refresh details and retry.') }
      }
      if (!speed || speed.stale || speed.verdict !== 'available' || !Number.isFinite(speed.throughput) || (speed.throughput ?? 0) <= 0) {
        return { ok: false, error: speed?.stale
          ? uiText('本次结果已失效，请重新测速。', 'This result is stale. Measure again.')
          : uiText('本次测速未获得可用吞吐结果，请重试。', 'No usable bandwidth result was obtained. Retry.') }
      }
      return { ok: true }
    } catch (cause) {
      if (cause instanceof ApiError && cause.status === 422 && ['invalid_probe_target', 'invalid_speed_target'].includes(cause.code)) {
        await refreshRejectedTargets([logicalId])
        return { ok: false, error: uiText('本次未测速，节点已不可用或不支持测速。请检查重新读取的详情。', 'Not measured. The node is unavailable or does not support bandwidth measurement. Review its reloaded details.') }
      }
      return { ok: false, error: uiText('本次测速请求或结果刷新失败，历史结果不代表本次成功；请重试。', 'Bandwidth request or result refresh failed. Previous results do not indicate success; retry.') }
    } finally {
      speedingNodeId.value = null
    }
  }

  async function probeNodeKind(logicalId: string, kind: ProbeKind) {
    // A detail action submits only the requested kind. The backend owns the
    // fresh baseline dependency, including speed's explicit one-node contract.
    return submitProbe([logicalId], [kind], false, 'selected', kind === 'speed')
  }

  async function probeNodesBatch(logicalIds: string[], kinds?: ProbeKind[], target: 'selected' | 'all' = 'selected') {
    return submitProbe(logicalIds, kinds, false, target)
  }

  async function updateNodeConnection(
    logicalId: string,
    draft: Partial<NodeConnectionProfile> & {
      displayName?: string
    }
  ): Promise<{ ok: boolean; error?: string; node?: NormalizedNode }> {
    const target =
      (selectedNode.value?.logicalId === logicalId ? selectedNode.value : null) ??
      items.value.find((n) => n.logicalId === logicalId) ??
      null
    if (!target) {
      return { ok: false, error: uiText('未找到目标节点', 'Target node not found') }
    }

    const candidateConn: NodeConnectionProfile = {
      ...target.connection,
      ...draft,
    }

    const validationErr = validateNodeConnectionProfile(target.protocol, candidateConn)
    if (validationErr) {
      return { ok: false, error: validationErr }
    }

    const patchBody: Record<string, unknown> = {}
    if (draft.displayName !== undefined) {
      patchBody.display_name = draft.displayName.trim()
    }
    if (draft.server !== undefined) {
      patchBody.server = draft.server.trim()
    }
    if (draft.port !== undefined) {
      patchBody.port = draft.port
    }
    const proto = target.protocol.trim().toLowerCase()
    if (proto === 'wireguard') {
      if (draft.localAddress !== undefined) patchBody.local_address = draft.localAddress
      if (draft.publicKey !== undefined) patchBody.public_key = draft.publicKey.trim()
      if (draft.privateKey !== undefined) patchBody.private_key = draft.privateKey.trim()
      if (draft.preSharedKey !== undefined) patchBody.pre_shared_key = draft.preSharedKey.trim()
      if (draft.reserved !== undefined && draft.reserved.length > 0) patchBody.reserved = draft.reserved
      if (draft.mtu !== undefined) patchBody.mtu = draft.mtu
      if (draft.dns !== undefined) patchBody.dns = draft.dns
    } else if (proto === 'tuic') {
      if (draft.uuid !== undefined) patchBody.uuid = draft.uuid.trim()
      if (draft.password !== undefined) patchBody.password = draft.password.trim()
      if (draft.congestionControl !== undefined) patchBody.congestion_control = draft.congestionControl.trim()
      if (draft.udpRelayMode !== undefined) patchBody.udp_relay_mode = draft.udpRelayMode.trim()
      if (draft.alpn !== undefined) patchBody.alpn = draft.alpn
      if (draft.sni !== undefined) patchBody.sni = draft.sni.trim()
      if (draft.disableSni !== undefined) patchBody.disable_sni = draft.disableSni
    } else {
      if (draft.uuid !== undefined && draft.uuid.trim()) patchBody.uuid = draft.uuid.trim()
      if (draft.method !== undefined && draft.method.trim()) patchBody.method = draft.method.trim()
      if (draft.password !== undefined && draft.password.trim()) patchBody.password = draft.password.trim()
      if (draft.sni !== undefined) patchBody.sni = draft.sni.trim()
      if (draft.alpn !== undefined) patchBody.alpn = draft.alpn
      if (draft.disableSni !== undefined) patchBody.disable_sni = draft.disableSni
    }

    savingConnection.value = true
    nextResultRead(logicalId)
    const admissionRead = ++admissionSequence
    invalidateEligibility([logicalId], admissionRead)
    try {
      const res = await api.patch<NodeDetailResponse | NodeRecord>(
        `/api/v1/nodes/${encodeURIComponent(logicalId)}/connection`,
        patchBody
      )
      const rawNode = extractNodeRecord(res)
      if (!rawNode) {
        return { ok: false, error: uiText('服务器未返回更新后的节点详情', 'The server did not return updated node details') }
      }
      const updatedNode = adoptEligibility(applyPoolStateToNode(resolveListedNode(normalizeNode(rawNode), connectionUpdateSequence, target, admissionRead)), admissionRead)
      admissionNodes.set(logicalId, updatedNode)
      // 保存成功后失效化较早的节点读取，避免旧响应覆盖已接受的连接更新
      nextResultRead(logicalId)
      connectionUpdates.set(logicalId, { sequence: ++connectionUpdateSequence, node: updatedNode })
      const idx = items.value.findIndex((n) => n.logicalId === logicalId)
      if (idx >= 0) {
        items.value[idx] = updatedNode
      }
      if (selectedNode.value?.logicalId === logicalId) {
        selectedNode.value = updatedNode
      }
      invalidateInventory()
      return { ok: true, node: updatedNode }
    } catch (cause) {
      const msg = displayText(cause instanceof Error ? cause.message : uiText('保存节点连接参数失败', 'Failed to save node connection parameters'))
      return { ok: false, error: msg }
    } finally {
      savingConnection.value = false
    }
  }

  return {
    items,
    loading,
    loadingDetail,
    savingConnection,
    probingNodeId,
    speedingNodeId,
    measureNodeSpeed,
    probingNodeIds,
    queuedNodeIds,
    pendingProbeIds,
    probePendingIds,
    probeStates,
    probeReports,
    probeSubmissionErrors,
    submittingProbes,
    pendingResultRefreshIds,
    resultRefreshFailedIds,
    poolError,
    poolSnapshot,
    currentWorkRuns,
    poolSyncing,
    trackedRunsActive,
    poolSyncedAt,
    lastSyncedAt,
    error,
    failureMode,
    total,
    healthSummary,
    page,
    pageSize,
    pageCount,
    resolvedClamp,
    initialLoaded,
    protocolFilter,
    healthFilter,
    riskBandFilter,
    riskScoreMax,
    speedMinKiBS,
    searchQuery,
    selectedNode,
    nodeDetailError,
    isDetailStale,
    detailErrorMessage,
    globalProbeKinds,
    fetchGlobalScheduleKinds,
    load,
    goToPage,
    changePageSize,
    syncPoolStatus,
    syncNodes,
    fetchNodeDetail,
    invalidateNodeDetail,
    fetchNodeSourceHistory,
    rereadProbeTargets,
    probeSingleNode,
    probeNodeKind,
    probeNodesBatch,
    updateNodeConnection,
  }
}
