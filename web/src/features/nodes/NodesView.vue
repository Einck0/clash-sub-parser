<script setup lang="ts">
import { computed, inject, nextTick, onMounted, onUnmounted, ref, watch, type VNodeRef } from 'vue'
import { matchedRouteKey, onBeforeRouteLeave, onBeforeRouteUpdate, routeLocationKey, routerKey } from 'vue-router'
import {
  ExclamationTriangleIcon,
  EyeIcon,
} from '@heroicons/vue/24/outline'
import { useWindowVirtualizer, windowScroll } from '@tanstack/vue-virtual'
import { useWindowListGeometry } from '../../composables/useWindowListGeometry'
import { useWindowListReadingAnchor } from '../../composables/useWindowListReadingAnchor'
import EmptyState from '../../ui/EmptyState.vue'
import ErrorStateCard from '../../ui/ErrorStateCard.vue'
import ConfirmModal from '../../ui/ConfirmModal.vue'
import NodeListToolbar from './NodeListToolbar.vue'
import NodeCompactRow from './NodeCompactRow.vue'
import NodeDetailDrawer from './NodeDetailDrawer.vue'
import { toastStore } from '../../ui/toast'
import type { NodeSourceHistoryData } from './sourceHistoryTypes'
import { ApiError, api } from '../../api/client'
import {
  SUPPORTED_NODE_PROTOCOLS,
  healthFilterLabel,
  riskFilterLabel,
  resolveNodeProbeState,
  nodeProbeEligibility,
  getNodeSpeedBadge,
  type NormalizedNode,
} from './nodeView'
import { createVisibilityPoller } from '../../composables/visibilityPoller'
import { parseSpeedMinimum, useNodes, type HealthFilterType } from './useNodes'
import { probeKindLabel, type ProbeKind } from '../probes/probeTypes'
import { IP_RISK_BANDS } from '../policy/policyTypes'
import { t } from '../../locales'
import { uiText } from '../../locales/redesign'
import { displayName, displayText } from '../../utils/displayNames'

const GAP = 0

const {
  items,
  loading,
  interactiveLoading,
  loadingDetail,
  nodeDetailError,
  isDetailStale,
  detailErrorMessage,
  savingConnection,
  probingNodeId,
  speedingNodeId,
  measureNodeSpeed,
  probingNodeIds,
  queuedNodeIds,
  probePendingIds,
  submittingProbes,
  probeStates,
  probeSubmissionErrors,
  pendingResultRefreshIds,
  resultRefreshFailedIds,
  poolError,
  trackedRunsActive,
  error,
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
  subscriptionId,
  activeOnly,
  latencyMaxMs,
  speedStatus,
  searchQuery: inventorySearch,
  selectedNode,
  load: loadNodes,
  goToPage,
  changePageSize,
  syncNodes,
  fetchNodeDetail,
  invalidateNodeDetail,
  fetchNodeSourceHistory,
  rereadProbeTargets,
  probeSingleNode,
  probeNodeKind,
  fetchGlobalScheduleKinds,
  probeNodesBatch,
  updateNodeConnection,
} = useNodes()

const route = inject(routeLocationKey, undefined)
const router = inject(routerKey, undefined)

function queryNodeId(value: unknown): string {
  return typeof value === 'string' ? value.trim() : ''
}

// URL query normalization and safe fallbacks
function parseQueryProtocol(queryProto: unknown): string {
  if (typeof queryProto === 'string') {
    const norm = queryProto.trim().toLowerCase()
    if (norm === 'all' || (SUPPORTED_NODE_PROTOCOLS as readonly string[]).includes(norm)) {
      return norm
    }
  }
  return 'all'
}

function parseQueryHealth(queryHealth: unknown): HealthFilterType {
  if (typeof queryHealth === 'string') {
    const norm = queryHealth.trim().toLowerCase()
    // Preserve old deep links as aliases, not extra user-facing health states.
    if (norm === 'degraded') return 'healthy'
    if (norm === 'undetermined' || norm === 'untested') return 'unknown'
    const valid: HealthFilterType[] = ['all', 'healthy', 'unhealthy', 'unknown']
    if (valid.includes(norm as HealthFilterType)) {
      return norm as HealthFilterType
    }
  }
  return 'all'
}

function parseQueryRiskBand(value: unknown): string {
  return typeof value === 'string' && (IP_RISK_BANDS as readonly string[]).includes(value) ? value : 'all'
}

function parseQueryRiskScore(value: unknown): string {
  return typeof value === 'string' && /^(0|[1-9]\d?|100)$/.test(value) ? value : ''
}

function parseQuerySearch(querySearch: unknown): string {
  if (typeof querySearch === 'string') {
    return querySearch.trim()
  }
  return ''
}

function setSpeedFilters(status: unknown, minimum: unknown) {
  const nextStatus = status === 'measured' || status === 'unmeasured' ? status : 'all'
  const nextMinimum = nextStatus === 'unmeasured' ? '' : parseSpeedMinimum(minimum)
  const changed = speedStatus.value !== nextStatus || speedMinKiBS.value !== nextMinimum
  speedStatus.value = nextStatus
  speedMinKiBS.value = nextMinimum
  return changed
}

function restoreSpeedFilters(status: unknown, minimum: unknown) {
  const changed = setSpeedFilters(status, minimum)
  if (router && route && status === 'unmeasured' && minimum !== undefined) {
    // Preserve the node deep link even before its drawer has opened.
    const query = { ...route.query }
    delete query.speed_min_kib_s
    browseRouteWrite = router.replace({ query, hash: route.hash }).catch(() => {})
  }
  return changed
}

function syncUrlFromState(push = false) {
  if (!router || !route) return
  const query: Record<string, string> = {}

  if (appliedSearchQuery.value) {
    query.q = appliedSearchQuery.value
  }
  if (page.value > 1) query.page = String(page.value)
  if (pageSize.value !== 50) query.page_size = String(pageSize.value)
  if (protocolFilter.value && protocolFilter.value !== 'all') {
    query.protocol = protocolFilter.value
  }
  if (healthFilter.value && healthFilter.value !== 'all') {
    query.health = healthFilter.value
  }
  if (riskBandFilter.value !== 'all') query.ip_risk_band = riskBandFilter.value
  if (riskScoreMax.value !== '') query.ip_risk_score_max = riskScoreMax.value
  if (speedMinKiBS.value !== '') query.speed_min_kib_s = speedMinKiBS.value
  if (subscriptionId.value) query.subscription_id = subscriptionId.value
  if (activeOnly.value) query.active_only = 'true'
  if (latencyMaxMs.value !== '') query.latency_max_ms = latencyMaxMs.value
  if (speedStatus.value !== 'all') query.speed_status = speedStatus.value
  if (drawerOpen.value && selectedNode.value?.logicalId) {
    query.node = selectedNode.value.logicalId
  }

  const currentQuery = route.query || {}
  const allKeys = new Set([...Object.keys(currentQuery), ...Object.keys(query)])
  let hasDiff = false
  for (const k of allKeys) {
    if ((currentQuery[k] || '') !== (query[k] || '')) {
      hasDiff = true
      break
    }
  }

  if (hasDiff) return Promise.resolve(push ? router.push({ query }) : router.replace({ query })).catch(() => {})
}

let browseRouteWrite: ReturnType<typeof syncUrlFromState>
function pushBrowseUrl() {
  browseRouteWrite = syncUrlFromState(true) ?? browseRouteWrite
}

const drawerOpen = ref(false)
const nodeDrawer = ref<InstanceType<typeof NodeDetailDrawer> | null>(null)
const routeRecord = inject(matchedRouteKey, null)
if (routeRecord?.value) {
  // Finish the in-flight save before allowing navigation; the drawer owns discard prompts.
  onBeforeRouteLeave(() => !drawerOpen.value || !savingConnection.value)
  onBeforeRouteUpdate((to, from) => {
    const targetId = queryNodeId(to.query.node)
    if (targetId === queryNodeId(from.query.node) || !drawerOpen.value || targetId === selectedNode.value?.logicalId) return true
    return nodeDrawer.value?.confirmNavigation() ?? true
  })
}
const probeFeedbackTarget = ref('')
const speedFeedbackTarget = ref('')
const probeFeedback = ref('')
const selectedProbeFeedback = computed(() => {
  const id = selectedNode.value?.logicalId
  if (!id) return ''
  if (preparingManual.value) return uiText('正在读取全局检测项…', 'Reading global probe kinds…')
  if (probePendingIds.value.has(id)) return uiText('正在提交普通检测…', 'Submitting probe…')
  if (probeSubmissionErrors.value[id]) return probeSubmissionErrors.value[id]!
  return probeFeedbackTarget.value === id ? probeFeedback.value : ''
})
const speedTarget = ref<NormalizedNode | null>(null)
const speedFeedback = ref('')
// A failed action may mask the result that existed when it began, not future
// current-node measurements. Keep its separate feedback even after retirement.
const speedFailureSnapshots = ref(new Map<string, string>())
const speedFailedIds = computed(() => new Set(speedFailureSnapshots.value.keys()))
function speedResultIdentity(node: NormalizedNode): string {
  return JSON.stringify([node.connectionRevision ?? null, node.capabilityDetails.speed?.observed_at ?? null])
}
watch(() => ({
  failures: speedFailureSnapshots.value,
  current: [...items.value, ...(selectedNode.value ? [selectedNode.value] : [])].map(node => ({
    id: node.logicalId,
    identity: node.capabilityDetails.speed?.observed_at && getNodeSpeedBadge(node) ? speedResultIdentity(node) : null,
  })),
}), ({ failures, current }) => {
  const remaining = new Map(failures)
  for (const { id, identity } of current) {
    if (identity && remaining.has(id) && remaining.get(id) !== identity) remaining.delete(id)
  }
  if (remaining.size !== failures.size) speedFailureSnapshots.value = remaining
})

function requestSpeed(node: NormalizedNode) {
  if (speedingNodeId.value || preparingManual.value || submittingProbes.value || manualIntent.value || !nodeProbeEligibility(node).eligible) return
  speedTarget.value = node
}

async function handleProbeKind(node: NormalizedNode, kind: ProbeKind) {
  if (preparingManual.value || submittingProbes.value || manualIntent.value || detailKindRequest.value || !nodeProbeEligibility(node).eligible) return
  if (kind === 'speed') { requestSpeed(node); return }
  const request = { id: node.logicalId, kind }
  detailKindRequest.value = request
  probeFeedbackTarget.value = node.logicalId
  probeFeedback.value = uiText(`正在提交${probeKindLabel(kind)}…`, `Submitting ${probeKindLabel(kind)}…`)
  try {
    const result = await probeNodeKind(node.logicalId, kind)
    if (disposed || detailKindRequest.value?.id !== request.id || detailKindRequest.value?.kind !== request.kind) return
    probeFeedback.value = result.runId ? '' : result.error || uiText('未提交检测，请重试。', 'No probe submitted. Retry.')
  } finally {
    if (detailKindRequest.value?.id === request.id && detailKindRequest.value?.kind === request.kind) detailKindRequest.value = null
  }
}

async function confirmSpeed() {
  const node = speedTarget.value
  if (!node || speedingNodeId.value) return
  speedTarget.value = null
  speedFailureSnapshots.value = new Map([...speedFailureSnapshots.value].filter(([id]) => id !== node.logicalId))
  const currentNode = (selectedNode.value?.logicalId === node.logicalId ? selectedNode.value : null)
    ?? items.value.find(item => item.logicalId === node.logicalId) ?? node
  const previousResult = speedResultIdentity(currentNode)
  speedFeedbackTarget.value = node.logicalId
  speedFeedback.value = uiText(`正在对「${node.displayName}」进行单次带宽测速…`, `Measuring bandwidth once for “${node.displayName}”…`)
  const result = await measureNodeSpeed(node.logicalId)
  if (disposed) return
  if (speedMinKiBS.value !== '') await load()
  if (!result.ok && !result.unconfirmed) speedFailureSnapshots.value = new Map(speedFailureSnapshots.value).set(node.logicalId, previousResult)
  speedFeedback.value = result.ok ? uiText(`「${node.displayName}」测速结果已保存并刷新。`, `Bandwidth result for “${node.displayName}” was saved and refreshed.`) : (result.error || uiText('本次测速失败，请重试。', 'Bandwidth measurement failed. Retry.'))
}
const sourceHistory = ref<NodeSourceHistoryData | null>(null)
const loadingSourceHistory = ref(false)
const sourceHistoryError = ref('')
const currentHistoryTargetId = ref('')
const deepLinkError = ref('')
const lastDeepLinkId = ref('')
const loadingDeepLink = ref(false)
let deepLinkSeq = 0

function invalidateDeepLink() {
  deepLinkSeq++
  invalidateNodeDetail()
  loadingDeepLink.value = false
  deepLinkError.value = ''
  lastDeepLinkId.value = ''
}

const selectedIds = ref<Set<string>>(new Set())
const confirmProbeAllOpen = ref(false)
const confirmProbeSelectedOpen = ref(false)
const confirmProbeSingleOpen = ref(false)
type ManualIntent = { target: 'selected' | 'all'; ids: string[]; kinds: ProbeKind[]; node?: NormalizedNode }
const manualIntent = ref<ManualIntent | null>(null)
const preparingManual = ref(false)
const manualPreparationError = ref('')
const failedManualAction = ref<Omit<ManualIntent, 'kinds'> | null>(null)
const detailKindRequest = ref<{ id: string; kind: ProbeKind } | null>(null)
let manualPreparationSequence = 0
const manualKindsDescription = computed(() => {
  const kinds = manualIntent.value?.kinds ?? []
  const labels = kinds.map(probeKindLabel).join('、')
  const dependency = uiText('其他检查开始前会先验证基础连通性，不通过则跳过。', 'Fresh connectivity is checked before other checks; failed connectivity skips them.')
  const traffic = kinds.includes('speed') ? uiText('包含带宽测速，会产生真实流量（每节点测速响应体上限 5 MiB，单次最长 10 秒；不代表计费上限）。', 'Includes bandwidth measurement and real traffic (up to 5 MiB of speed response data per node, ten seconds per request; not a billing limit).') : ''
  return `${uiText('本次检测项', 'Checks this time')}: ${labels}。${dependency} ${traffic}`
})
function cancelManualPreparation() {
  manualPreparationSequence++
  preparingManual.value = false
  manualIntent.value = null
  confirmProbeAllOpen.value = false
  confirmProbeSelectedOpen.value = false
  confirmProbeSingleOpen.value = false
}
async function prepareManual(target: 'selected' | 'all', ids: string[], node?: NormalizedNode) {
  if (preparingManual.value || submittingProbes.value || manualIntent.value) return
  const sequence = ++manualPreparationSequence
  const frozenIds = [...ids]
  if (node) { probeFeedbackTarget.value = node.logicalId; probeFeedback.value = '' }
  frozenIds.forEach(id => { delete probeSubmissionErrors.value[id] })
  preparingManual.value = true
  manualPreparationError.value = ''
  failedManualAction.value = null
  try {
    const kinds = await fetchGlobalScheduleKinds()
    if (disposed || sequence !== manualPreparationSequence) return
    manualIntent.value = { target, ids: frozenIds, kinds: [...kinds], node }
    if (target === 'all') confirmProbeAllOpen.value = true
    else if (node) confirmProbeSingleOpen.value = true
    else confirmProbeSelectedOpen.value = true
  } catch (cause) {
    if (disposed || sequence !== manualPreparationSequence) return
    const message = displayText(cause instanceof Error ? cause.message : uiText('无法读取全局检测项，请重试。', 'Could not read global probe kinds. Retry.'))
    manualPreparationError.value = message
    failedManualAction.value = { target, ids: frozenIds, node }
    if (node) { probeFeedbackTarget.value = node.logicalId; probeFeedback.value = message }
    for (const id of frozenIds) probeSubmissionErrors.value[id] = message
    toastStore.push({ message, tone: 'error' })
  } finally {
    if (sequence === manualPreparationSequence) preparingManual.value = false
  }
}
function retryManualPreparation() {
  const action = failedManualAction.value
  if (action) void prepareManual(action.target, action.ids, action.node)
}
async function executePreparedManual() {
  const intent = manualIntent.value
  if (!intent || submittingProbes.value) return
  cancelManualPreparation()
  if (intent.node) await handleProbeSelectedNode(intent.node, intent.kinds)
  else if (intent.target === 'all') await confirmExecuteProbeAll(intent.kinds)
  else await executeProbeSelected(intent.ids, intent.kinds)
}

function toggleSelectNode(id: string) {
  const set = new Set(selectedIds.value)
  if (set.has(id)) {
    set.delete(id)
  } else {
    const node = items.value.find(item => item.logicalId === id)
    if (!nodeProbeEligibility(node).eligible) return
    set.add(id)
  }
  selectedIds.value = set
}

const pageEligibleItems = computed(() => filteredItems.value.filter(node => nodeProbeEligibility(node).eligible))
const isAllVisibleSelected = computed(() => pageEligibleItems.value.length > 0
  && pageEligibleItems.value.every(node => selectedIds.value.has(node.logicalId)))

const visibleSelectedCount = computed(() => {
  return filteredItems.value.filter((n) => selectedIds.value.has(n.logicalId)).length
})

const selectedScopeConfirmMessage = computed(() => {
  const total = manualIntent.value?.ids.length ?? selectedIds.value.size
  const visible = manualIntent.value ? manualIntent.value.ids.filter(id => filteredItems.value.some(node => node.logicalId === id)).length : visibleSelectedCount.value
  const hidden = total - visible
  return uiText(
    `当前已选 ${total} 个节点（其中本页 ${visible} 项，本页之外 ${hidden} 项）。确认对全部 ${total} 个节点发起普通检测？`,
    `Selected ${total} nodes (${visible} on this page, ${hidden} outside this page). Probe all ${total} nodes?`
  )
})

function toggleSelectAllVisible() {
  if (interactiveLoading.value) return
  const set = new Set(selectedIds.value)
  if (isAllVisibleSelected.value) {
    for (const n of filteredItems.value) {
      set.delete(n.logicalId)
    }
  } else {
    for (const n of filteredItems.value) {
      if (nodeProbeEligibility(n).eligible) set.add(n.logicalId)
    }
  }
  selectedIds.value = set
}

function clearSelection() {
  selectedIds.value = new Set()
}

function clearInvisibleSelections() {
  if (interactiveLoading.value || error.value) return
  const visibleIds = new Set(filteredItems.value.map((n) => n.logicalId))
  const next = new Set<string>()
  for (const id of selectedIds.value) {
    if (visibleIds.has(id)) {
      next.add(id)
    }
  }
  selectedIds.value = next
}

// Keep removed/unconfirmed selections explicit; never silently submit a subset.
const confirmingSelection = ref(false)
async function rereadSelection() {
  if (confirmingSelection.value) return
  confirmingSelection.value = true
  try { await rereadProbeTargets([...selectedIds.value]) }
  finally { confirmingSelection.value = false }
}

function handleProbeSelectedClick() {
  if (interactiveLoading.value || preparingManual.value || submittingProbes.value) return
  if (selectedIds.value.size === 0) {
    toastStore.push({
      message: t('nodes.noNodeSelected') || uiText('请先勾选需要检测的节点', 'Select nodes to probe first'),
      tone: 'warning',
    })
    return
  }
  void prepareManual('selected', [...selectedIds.value])
}

async function executeProbeSelected(ids: string[], kinds: ProbeKind[]) {
  const res = await probeNodesBatch(ids, kinds)
  if (res.ok) {
    toastStore.push({
      message: uiText(
        `已对所选 ${ids.length} 个节点提交普通检测`,
        `Submitted probes for ${ids.length} selected nodes`
      ),
      tone: 'success',
    })
  } else {
    toastStore.push({ message: res.error || uiText('提交普通检测失败', 'Could not submit probes.'), tone: 'error' })
  }
}

function handleProbeAllClick() {
  void prepareManual('all', [])
}

async function confirmExecuteProbeAll(kinds: ProbeKind[]) {
  const res = await probeNodesBatch([], kinds, 'all')
  if (res.ok) {
    toastStore.push({
      message: uiText('已按本次确认的检测项提交全部启用订阅节点检测。', 'Submitted the confirmed checks for all enabled-subscription nodes.'),
      tone: 'success',
    })
  } else {
    toastStore.push({ message: res.error || uiText('全量检测提交失败', 'Could not submit fleet probes.'), tone: 'error' })
  }
}

function getNodeProbeState(node: NormalizedNode): 'probing' | 'queued' | 'idle' {
  return resolveNodeProbeState(node, probingNodeIds.value, queuedNodeIds.value)
}

const healthCounts = computed(() => ({
  all: healthSummary.value?.all ?? null,
  probing: healthSummary.value?.probing ?? null,
  healthy: healthSummary.value?.healthy ?? null,
  unhealthy: healthSummary.value?.unhealthy ?? null,
  unknown: healthSummary.value?.unknown ?? null,
}))

// The API applies all active filters before counting and paginating.
const filteredItems = computed(() => items.value)

const searchQuery = ref('')
const appliedSearchQuery = ref('')

function applySearchDraft() {
  appliedSearchQuery.value = searchQuery.value.trim()
  inventorySearch.value = appliedSearchQuery.value
}

function load() {
  return loadNodes(false)
}

function parseQueryPage(value: unknown): number {
  const parsed = typeof value === 'string' && /^[1-9]\d*$/.test(value) ? Number(value) : 1
  return Number.isSafeInteger(parsed) ? parsed : 1
}

function parseQueryPageSize(value: unknown): number {
  const parsed = typeof value === 'string' ? Number(value) : 50
  return [25, 50, 100].includes(parsed) ? parsed : 50
}

const listToolbar = ref<{ restorePaginationFocus: (previous: HTMLElement | null, origin: 'top' | 'bottom') => void } | null>(null)

async function handlePageChange(value: number, origin: 'top' | 'bottom') {
  if (interactiveLoading.value || value === page.value) return
  const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null
  const pending = goToPage(value)
  pushBrowseUrl()
  await pending
  await nextTick()
  listToolbar.value?.restorePaginationFocus(previous, origin)
}

function handlePageSizeChange(value: number) {
  const pending = changePageSize(value)
  pushBrowseUrl()
  return pending
}

watch(resolvedClamp, async clamp => {
  if (!clamp || !route) return
  await browseRouteWrite
  if (clamp === resolvedClamp.value && page.value === clamp.page && parseQueryPage(route.query.page) === clamp.requested) {
    void syncUrlFromState()
  }
})

const subscriptionOptions = ref<{ id: string; name: string }[]>([])
const subscriptionChoices = computed(() => subscriptionOptions.value.map(({ id, name }) => ({
  id, name: displayName(name, uiText('未知订阅', 'Unknown subscription'), id),
})))

const activeChips = computed(() => {
  const chips: { key: string; label: string }[] = []
  if (protocolFilter.value !== 'all') {
    chips.push({ key: 'protocol', label: `${uiText('协议', 'Protocol')}: ${protocolFilter.value.toUpperCase()}` })
  }
  if (healthFilter.value !== 'all') {
    chips.push({ key: 'health', label: `${uiText('状态', 'Health')}: ${healthFilterLabel(healthFilter.value)}` })
  }
  if (riskBandFilter.value !== 'all') {
    chips.push({ key: 'risk', label: `${uiText('IP 风险', 'IP risk')}: ${riskFilterLabel(riskBandFilter.value)}` })
  }
  if (riskScoreMax.value !== '') {
    chips.push({ key: 'score', label: `${uiText('风险分数', 'Risk score')} ≤ ${riskScoreMax.value}` })
  }
  if (speedMinKiBS.value !== '') {
    chips.push({ key: 'speed', label: `≥ ${speedMinKiBS.value} KiB/s` })
  }
  if (subscriptionId.value) {
    const name = subscriptionChoices.value.find(item => item.id === subscriptionId.value)?.name || uiText('未知订阅', 'Unknown subscription')
    chips.push({ key: 'subscription', label: `${uiText('来源', 'Source')}: ${name}` })
  }
  if (activeOnly.value) chips.push({ key: 'active', label: uiText('仅活跃节点', 'Active nodes only') })
  if (latencyMaxMs.value !== '') {
    chips.push({ key: 'latency', label: `${uiText('延迟上限', 'Latency ≤')} ${latencyMaxMs.value} ms` })
  }
  if (speedStatus.value !== 'all') {
    const label = speedStatus.value === 'measured' ? uiText('有当前有效测速', 'Current valid speed') : uiText('无当前有效测速', 'No current valid speed')
    chips.push({ key: 'speedStatus', label: `${uiText('测速', 'Speed')}: ${label}` })
  }
  if (appliedSearchQuery.value) {
    chips.push({ key: 'search', label: `${uiText('搜索', 'Search')}: ${appliedSearchQuery.value}` })
  }
  return chips
})
const activeFilterSummary = computed(() => activeChips.value.map(chip => chip.label).join(' · '))

function requestDefaultNodeProbe(node: NormalizedNode) {
  if (!nodeProbeEligibility(node).eligible) return
  void prepareManual('selected', [node.logicalId], node)
}

async function handleProbeSelectedNode(node: NormalizedNode, kinds: ProbeKind[]) {
  probeFeedbackTarget.value = node.logicalId
  probeFeedback.value = uiText(`正在为「${node.displayName}」提交普通检测…`, `Submitting a probe for “${node.displayName}”…`)
  const res = await probeSingleNode(node.logicalId, kinds)
  if (disposed || selectedNode.value?.logicalId !== node.logicalId) return
  if (!res.ok) {
    probeFeedback.value = res.error || uiText('普通检测提交失败', 'Probe submission failed.')
  } else if (res.state === 'queued') {
    probeFeedback.value = uiText('检测请求已受理，结果完成后会自动刷新。', 'Probe request accepted. Results refresh when ready.')
  } else if (res.state === 'running') {
    probeFeedback.value = uiText('检测请求已受理，结果完成后会自动刷新。', 'Probe request accepted. Results refresh when ready.')
  } else if (res.state === 'succeeded') {
    probeFeedback.value = res.refreshed
      ? uiText('检测已完成并刷新结果。', 'Probe completed and results refreshed.')
      : uiText('普通检测已完成，但结果刷新失败，请重试详情。', 'Probe completed, but result refresh failed. Retry node details.')
  } else {
    probeFeedback.value = uiText('检测状态尚未确认，请刷新节点重试。', 'Probe completion is not confirmed. Refresh the node to retry.')
  }
}

let sourceHistorySeq = 0

async function fetchSourceHistory(logicalId: string) {
  const seq = ++sourceHistorySeq
  currentHistoryTargetId.value = logicalId
  sourceHistory.value = null
  sourceHistoryError.value = ''
  loadingSourceHistory.value = true
  try {
    const data = await fetchNodeSourceHistory(logicalId)
    if (!data) throw new Error(uiText('来源历史响应无效，请重试。', 'Invalid source history response. Retry.'))
    if (seq === sourceHistorySeq && currentHistoryTargetId.value === logicalId) {
      sourceHistory.value = data
    }
  } catch (err: any) {
    if (seq === sourceHistorySeq && currentHistoryTargetId.value === logicalId) {
      if (err?.status === 404 || (err instanceof ApiError && err.status === 404)) {
        sourceHistoryError.value = uiText('未找到该节点的来源历史记录 (404)', 'Source history for this node was not found (404)')
      } else if (err?.status === 401 || (err instanceof ApiError && err.status === 401)) {
        sourceHistoryError.value = uiText('鉴权失败，无法获取来源历史', 'Authentication failed. Source history could not be loaded.')
      } else {
        sourceHistoryError.value = displayText(err instanceof Error ? err.message : uiText('获取来源历史失败', 'Failed to load source history'))
      }
    }
  } finally {
    if (seq === sourceHistorySeq && currentHistoryTargetId.value === logicalId) {
      loadingSourceHistory.value = false
    }
  }
}

async function openNodeDetail(node: NormalizedNode, navigationConfirmed = false) {
  if (!navigationConfirmed && drawerOpen.value && selectedNode.value?.logicalId !== node.logicalId && nodeDrawer.value?.confirmNavigation() === false) return
  invalidateDeepLink()
  selectedNode.value = node
  probeFeedback.value = ''
  drawerOpen.value = true
  syncUrlFromState()

  await Promise.all([
    (async () => {
      await fetchNodeDetail(node.logicalId)
    })(),
    fetchSourceHistory(node.logicalId),
  ])
}

async function openNodeByLogicalId(logicalId: string) {
  if (!logicalId) return
  const seq = ++deepLinkSeq
  deepLinkError.value = ''
  lastDeepLinkId.value = logicalId

  const localMatch = items.value.find((n) => n.logicalId === logicalId)
  if (localMatch) {
    await openNodeDetail(localMatch, true)
    return
  }

  loadingDeepLink.value = true
  try {
    const detailed = await fetchNodeDetail(logicalId)
    if (seq !== deepLinkSeq) return
    if (detailed && (!nodeDetailError.value || nodeDetailError.value.logicalId !== logicalId || !nodeDetailError.value.status)) {
      await openNodeDetail(detailed, true)
    } else {
      const err = nodeDetailError.value
      if (err && err.logicalId === logicalId) {
        if (err.status === 404) {
          deepLinkError.value = uiText('未找到该节点（可能已移除），请刷新台账 (404)', 'Node not found (it may have been removed). Refresh the ledger (404)')
        } else if (err.status >= 500) {
          deepLinkError.value = uiText(`获取节点详情失败 (${err.status})`, `Failed to load node details (${err.status})`)
        } else if (err.status === 0) {
          deepLinkError.value = uiText('网络连接失败，请检查网络后重试', 'Network connection failed. Check your connection and retry.')
        } else {
          deepLinkError.value = displayText(err.message) || uiText(`获取节点详情失败 (${err.status})`, `Failed to load node details (${err.status})`)
        }
      } else {
        deepLinkError.value = uiText('未找到该节点（可能已移除），请刷新台账 (404)', 'Node not found (it may have been removed). Refresh the ledger (404)')
      }
    }
  } catch (err: any) {
    if (seq !== deepLinkSeq) return
    const status = err?.status || (err instanceof ApiError ? err.status : 0)
    if (status === 404) {
      deepLinkError.value = uiText('未找到该节点（可能已移除），请刷新台账 (404)', 'Node not found (it may have been removed). Refresh the ledger (404)')
    } else if (status >= 500) {
      deepLinkError.value = uiText(`获取节点详情失败 (${status})`, `Failed to load node details (${status})`)
    } else if (status === 0) {
      deepLinkError.value = uiText('网络连接失败，请检查网络后重试', 'Network connection failed. Check your connection and retry.')
    } else {
      deepLinkError.value = displayText(err?.message) || uiText(`获取节点详情失败 (${status})`, `Failed to load node details (${status})`)
    }
  } finally {
    if (seq === deepLinkSeq) {
      loadingDeepLink.value = false
    }
  }
}

async function handleSaveConnectionPayload({
  draft,
  onSuccess,
  onError,
}: {
  draft: any
  onSuccess: (node: NormalizedNode) => void
  onError: (err: string) => void
}) {
  if (!selectedNode.value) return
  const res = await updateNodeConnection(selectedNode.value.logicalId, draft)
  if (!res.ok) {
    onError(res.error || uiText('连接参数无效', 'Invalid connection parameters'))
    return
  }
  if (res.node) {
    onSuccess(res.node)
    if (speedMinKiBS.value !== '') await load()
  }
}

async function loadSubscriptionOptions() {
  try {
    const first = await api.get<{ items: { id: string; name: string }[]; total: number }>('/api/v1/subscriptions', { params: { page: 1, page_size: 100 } })
    if (disposed) return
    const options = [...(first.items || [])].map(({ id, name }) => ({ id, name }))
    const pages = Math.ceil(first.total / 100)
    for (let page = 2; page <= pages; page++) {
      if (disposed) return
      const result = await api.get<{ items: { id: string; name: string }[]; total: number }>('/api/v1/subscriptions', { params: { page, page_size: 100 } })
      if (disposed) return
      options.push(...(result.items || []).map(({ id, name }) => ({ id, name })))
    }
    if (!disposed) subscriptionOptions.value = options
  } catch {
    // Keep the source filter optional if labels cannot be loaded.
  }
}

function applyFilters() {
  applySearchDraft()
  void loadNodes()
  pushBrowseUrl()
}

function handleProtocolFilterChange(proto: string) {
  protocolFilter.value = proto
  applyFilters()
}

function handleHealthFilterChange(health: string) {
  healthFilter.value = health as HealthFilterType
  applyFilters()
}

function handleRiskBandChange(band: string) {
  riskBandFilter.value = parseQueryRiskBand(band)
  applyFilters()
}

function handleRiskScoreChange(score: string) {
  if (score !== '' && parseQueryRiskScore(score) === '') {
    toastStore.push({ tone: 'error', message: uiText('风险分数上限必须为 0 到 100 的整数', 'Maximum risk score must be an integer from 0 to 100') })
    return
  }
  riskScoreMax.value = score
  applyFilters()
}

function handleSpeedMinChange(speed: string) {
  const status = speed !== '' && speedStatus.value === 'unmeasured' ? 'all' : speedStatus.value
  setSpeedFilters(status, speed)
  applyFilters()
}

function handleSubscriptionChange(id: string) {
  subscriptionId.value = id
  applyFilters()
}

function handleActiveOnlyChange(active: boolean) {
  activeOnly.value = active
  applyFilters()
}

function handleLatencyMaxChange(value: string) {
  if (value !== '' && (!/^(0|[1-9]\d*)$/.test(value) || !Number.isSafeInteger(Number(value)))) {
    toastStore.push({ tone: 'error', message: uiText('延迟上限必须为大于或等于 0 的整数毫秒', 'Maximum latency must be a non-negative integer in milliseconds') })
    return
  }
  latencyMaxMs.value = value
  applyFilters()
}

function handleSpeedStatusChange(value: string) {
  setSpeedFilters(value, speedMinKiBS.value)
  applyFilters()
}

function resetFilters() {
  protocolFilter.value = 'all'
  healthFilter.value = 'all'
  riskBandFilter.value = 'all'
  riskScoreMax.value = ''
  setSpeedFilters('all', '')
  subscriptionId.value = ''
  activeOnly.value = false
  latencyMaxMs.value = ''
  searchQuery.value = ''
  applyFilters()
}

function handleSearchQueryChange(query: string) {
  searchQuery.value = query
}

function handleSearchSubmit() {
  applyFilters()
}

const workspaceRef = ref<HTMLElement | null>(null)
const rowCanvasRef = ref<HTMLElement | null>(null)
const { width, scrollMargin } = useWindowListGeometry(rowCanvasRef, workspaceRef)
const rowCount = computed(() => filteredItems.value.length)

function getRowItems(rowIndex: number) {
  return filteredItems.value.slice(rowIndex, rowIndex + 1)
}

const rowVirtualizer = useWindowVirtualizer(
  computed(() => ({
    count: rowCount.value,
    getItemKey: (index: number) => filteredItems.value[index]?.logicalId ?? index,
    estimateSize: () => (width.value >= 1024 ? 76 : 216) + GAP,
    overscan: 4,
    scrollMargin: scrollMargin.value,
    useAnimationFrameWithResizeObserver: true,
    scrollToFn: (offset, options, instance) => {
      if (
        typeof window !== 'undefined' &&
        typeof window.scrollTo === 'function' &&
        !navigator.userAgent.includes('jsdom')
      ) {
        windowScroll(offset, options, instance)
      }
    },
  }))
)

useWindowListReadingAnchor(
  rowCanvasRef, workspaceRef, loading,
  () => filteredItems.value.map(node => node.logicalId),
  () => ({
    scrollMargin: scrollMargin.value,
    scrollOffset: rowVirtualizer.value.scrollOffset,
    rows: rowVirtualizer.value.getVirtualItems(),
  }),
)

const measureRow: VNodeRef = (element) => {
  if (element instanceof HTMLElement) {
    rowVirtualizer.value.measureElement(element)
  }
}

watch(width, () => {
  nextTick(() => {
    rowVirtualizer.value.measure()
  })
})

watch(healthFilter, () => {
  nextTick(() => {
    rowVirtualizer.value.measure()
  })
})

watch(drawerOpen, (isOpen) => {
  if (!isOpen) {
    syncUrlFromState()
    sourceHistorySeq++
    currentHistoryTargetId.value = ''
    invalidateNodeDetail()
    sourceHistory.value = null
    sourceHistoryError.value = ''
    loadingSourceHistory.value = false
  }
})

if (route) {
  watch(
    () => queryNodeId(route.query?.node),
    async (targetId) => {
      if (!targetId) {
        invalidateDeepLink()
        drawerOpen.value = false
        return
      }
      if (selectedNode.value?.logicalId === targetId && drawerOpen.value) {
        return
      }
      await openNodeByLogicalId(targetId)
    }
  )

  watch(
    () => [route.query?.q, route.query?.protocol, route.query?.health, route.query?.ip_risk_band, route.query?.ip_risk_score_max, route.query?.speed_min_kib_s, route.query?.subscription_id, route.query?.active_only, route.query?.latency_max_ms, route.query?.speed_status, route.query?.page, route.query?.page_size],
    ([newQ, newProto, newHealth, newRiskBand, newRiskScore, newSpeed, newSubscription, newActive, newLatency, newSpeedStatus, newPage, newPageSize]) => {
      const safeQ = parseQuerySearch(newQ)
      const safeProto = parseQueryProtocol(newProto)
      const safeHealth = parseQueryHealth(newHealth)

      let needReload = false
      if (safeQ !== appliedSearchQuery.value) {
        searchQuery.value = safeQ
        needReload = true
      }
      if (safeProto !== protocolFilter.value) {
        protocolFilter.value = safeProto
        needReload = true
      }
      if (safeHealth !== healthFilter.value) {
        healthFilter.value = safeHealth
        needReload = true
      }
      const safeBand = parseQueryRiskBand(newRiskBand)
      const safeScore = parseQueryRiskScore(newRiskScore)
      if (safeBand !== riskBandFilter.value || safeScore !== riskScoreMax.value) {
        riskBandFilter.value = safeBand
        riskScoreMax.value = safeScore
        needReload = true
      }
      if (restoreSpeedFilters(newSpeedStatus, newSpeed)) needReload = true
      const safeSubscription = typeof newSubscription === 'string' ? newSubscription : ''
      const safeActive = newActive === 'true'
      const safeLatency = typeof newLatency === 'string' && /^(0|[1-9]\d*)$/.test(newLatency) ? newLatency : ''
      if (safeSubscription !== subscriptionId.value || safeActive !== activeOnly.value || safeLatency !== latencyMaxMs.value) {
        subscriptionId.value = safeSubscription
        activeOnly.value = safeActive
        latencyMaxMs.value = safeLatency
        needReload = true
      }
      const safePage = parseQueryPage(newPage)
      const safePageSize = parseQueryPageSize(newPageSize)
      if (safePage !== page.value || safePageSize !== pageSize.value) {
        page.value = safePage
        pageSize.value = safePageSize
        needReload = true
      }
      if (needReload) {
        if (safeQ !== appliedSearchQuery.value) applySearchDraft()
        void load()
      }
    }
  )
}

let disposed = false

function hasActiveRuns(): boolean {
  return (
    trackedRunsActive.value ||
    probingNodeIds.value.size > 0 ||
    queuedNodeIds.value.size > 0 ||
    probePendingIds.value.size > 0 ||
    pendingResultRefreshIds.value.size > 0 ||
    probingNodeId.value !== null
  )
}

// Also discover work started by another tab or the scheduler while this page
// looks idle. Completion-driven reads do not accumulate on a slow connection.
const poolPoller = createVisibilityPoller(syncNodes, () => hasActiveRuns() || poolError.value ? 2000 : 10000)

onMounted(async () => {
  // Restore initial URL query params if present
  if (route?.query) {
    const initQ = parseQuerySearch(route.query.q)
    const initProto = parseQueryProtocol(route.query.protocol)
    const initHealth = parseQueryHealth(route.query.health)

    if (initQ) searchQuery.value = initQ
    if (initProto !== 'all') protocolFilter.value = initProto
    if (initHealth !== 'all') healthFilter.value = initHealth
    riskBandFilter.value = parseQueryRiskBand(route.query.ip_risk_band)
    riskScoreMax.value = parseQueryRiskScore(route.query.ip_risk_score_max)
    restoreSpeedFilters(route.query.speed_status, route.query.speed_min_kib_s)
    subscriptionId.value = typeof route.query.subscription_id === 'string' ? route.query.subscription_id : ''
    activeOnly.value = route.query.active_only === 'true'
    latencyMaxMs.value = typeof route.query.latency_max_ms === 'string' && /^(0|[1-9]\d*)$/.test(route.query.latency_max_ms) ? route.query.latency_max_ms : ''
    page.value = parseQueryPage(route.query.page)
    pageSize.value = parseQueryPageSize(route.query.page_size)
  }

  applySearchDraft()
  const initialInventory = load()
  void loadSubscriptionOptions()
  await initialInventory
  if (disposed) return
  poolPoller.start()

  const initialNodeId = queryNodeId(route?.query?.node)
  if (initialNodeId) {
    await openNodeByLogicalId(initialNodeId)
  }
})

onUnmounted(() => {
  disposed = true
  cancelManualPreparation()
  invalidateDeepLink()
  sourceHistorySeq++
  poolPoller.stop()
})
</script>

<template>
  <section ref="workspaceRef" class="csp-workspace space-y-5" :aria-label="uiText('节点列表与检测', 'Node management and probing')">
    <NodeListToolbar
      ref="listToolbar"
      :total="total"
      :items-count="items.length"
      :can-select-page="pageEligibleItems.length > 0"
      :page="page"
      :page-size="pageSize"
      :page-count="pageCount"
      :failed="Boolean(error)"
      @page-change="handlePageChange($event, 'top')"
      @page-size-change="handlePageSizeChange"
      :initial-loaded="initialLoaded"
      :loading="interactiveLoading"
      :protocol-filter="protocolFilter"
      :health-filter="healthFilter"
      :risk-band-filter="riskBandFilter"
      :risk-score-max="riskScoreMax"
      :speed-min="speedMinKiBS"
      :subscription-id="subscriptionId"
      :subscription-options="subscriptionChoices"
      :active-only="activeOnly"
      :latency-max-ms="latencyMaxMs"
      :speed-status="speedStatus"
      :active-chips="activeChips"
      @update:subscription-id="handleSubscriptionChange"
      @update:active-only="handleActiveOnlyChange"
      @update:latency-max-ms="handleLatencyMaxChange"
      @update:speed-status="handleSpeedStatusChange"
      @update:speed-min="handleSpeedMinChange"
      @update:risk-band-filter="handleRiskBandChange"
      @update:risk-score-max="handleRiskScoreChange"
      @reset-filters="resetFilters"
      :search-query="searchQuery"
      :health-counts="healthCounts"
      :is-all-visible-selected="isAllVisibleSelected"
      :selected-count="selectedIds.size"
      :visible-selected-count="visibleSelectedCount"
      :submitting-probes="submittingProbes || preparingManual"
      @update:protocol-filter="handleProtocolFilterChange"
      @update:health-filter="handleHealthFilterChange"
      @update:search-query="handleSearchQueryChange"
      @refresh="load()"
      @search-submit="handleSearchSubmit"
      @toggle-select-all-visible="toggleSelectAllVisible"
      @clear-selection="clearSelection"
      @clear-invisible-selections="clearInvisibleSelections"
      @probe-selected="handleProbeSelectedClick"
      @probe-all="handleProbeAllClick"
    />

    <div v-if="preparingManual" class="flex flex-wrap items-center gap-2 text-sm" role="status" data-testid="manual-kinds-loading">
      <span>{{ uiText('正在读取本次全局检测项…', 'Reading current global probe kinds…') }}</span>
      <button type="button" class="btn btn-ghost btn-sm" data-testid="manual-kinds-cancel" @click="cancelManualPreparation">{{ uiText('取消', 'Cancel') }}</button>
    </div>
    <div v-if="manualPreparationError" class="text-sm text-error space-y-1" role="alert" data-testid="manual-kinds-error">
      <p>{{ manualPreparationError }}</p>
      <button type="button" class="btn btn-outline btn-sm" :disabled="preparingManual || submittingProbes" data-testid="manual-kinds-retry" @click="retryManualPreparation">{{ uiText('重新读取检测项', 'Retry reading probe kinds') }}</button>
    </div>
    <div v-if="selectedIds.size" class="flex justify-end" data-testid="node-selection-review">
      <button type="button" class="btn btn-xs btn-ghost" :disabled="confirmingSelection || submittingProbes" data-testid="node-reread-selection" @click="rereadSelection">{{ confirmingSelection ? uiText('确认中…', 'Confirming…') : uiText('重新确认所选节点', 'Recheck selected nodes') }}</button>
    </div>
    <!-- Deep Link Error Alert -->
    <div
      v-if="deepLinkError"
      data-testid="node-deep-link-error"
      class="alert alert-warning flex flex-wrap items-center justify-between [overflow-wrap:anywhere]"
    >
      <div class="flex items-center gap-2">
        <ExclamationTriangleIcon class="w-5 h-5 shrink-0" />
        <span>{{ deepLinkError }}</span>
      </div>
      <div class="flex items-center gap-2">
        <button
          v-if="lastDeepLinkId && !deepLinkError.includes('(404)')"
          type="button"
          data-testid="node-deep-link-retry-btn"
          class="btn btn-warning btn-xs"
          :disabled="loadingDeepLink"
          @click="openNodeByLogicalId(lastDeepLinkId)"
        >
          {{ uiText('重试', 'Retry') }}
        </button>
        <button
          type="button"
          class="btn btn-ghost btn-xs"
          @click="deepLinkError = ''"
        >
          {{ uiText('关闭', 'Close') }}
        </button>
      </div>
    </div>

    <!-- Error Alert / Degraded State Card -->
    <ErrorStateCard
      v-if="error"
      :error="error"
      :retrying="interactiveLoading"
      @retry="load()"
    />

    <!-- Skeleton Loading during initial fetch -->
    <div
      v-if="interactiveLoading && !initialLoaded"
      class="space-y-2"
      role="status"
      :aria-label="uiText('正在读取节点', 'Loading nodes')"
    >
      <div v-for="index in 6" :key="index" class="skeleton h-20 rounded-lg" />
    </div>

    <!-- Virtualized Responsive Node List: Desktop Compact Row & Mobile Streamlined Card -->
    <div v-else class="node-ledger csp-data-surface w-full min-w-0" :aria-busy="interactiveLoading">
      <!-- Desktop Table Header -->
      <div
        v-if="filteredItems.length > 0"
        class="node-columns hidden lg:grid items-center gap-2.5 px-4 py-3 text-xs font-medium text-[var(--csp-text-muted)] bg-[var(--csp-surface-muted)] border-b border-[var(--csp-border)] rounded-t-[inherit]"
        data-testid="node-ledger-header"
      >
        <div class="pl-9">{{ uiText('节点信息', 'Node') }}</div>
        <div>{{ uiText('健康与延迟', 'Health & latency') }}</div>
        <div>{{ uiText('带宽采样', 'Bandwidth') }}</div>
        <div>{{ uiText('出口风险', 'Exit risk') }}</div>
        <div class="shrink-0 text-right">{{ uiText('检测与详情', 'Probe and details') }}</div>
      </div>

      <div
        v-if="filteredItems.length > 0"
        ref="rowCanvasRef"
        class="relative w-full"
        :style="{ height: `${rowVirtualizer.getTotalSize()}px`, overflowAnchor: 'none' }"
      >
        <div
          v-for="virtualRow in rowVirtualizer.getVirtualItems()"
          :key="String(virtualRow.key)"
          :ref="measureRow"
          :data-index="virtualRow.index"
          class="absolute left-0 top-0 w-full"
          :style="{
            transform: `translateY(${virtualRow.start - scrollMargin}px)`,
            paddingBottom: `${GAP}px`,
          }"
        >
          <div class="w-full min-w-0">
            <NodeCompactRow
              v-for="node in getRowItems(virtualRow.index)"
              :key="node.logicalId"
              :node="node"
              :selected="selectedIds.has(node.logicalId)"
              :probe-state="getNodeProbeState(node)"
              :probe-pending="probePendingIds.has(node.logicalId)"
              :manual-action-busy="preparingManual || submittingProbes || Boolean(manualIntent)"
              :probe-run-state="probeStates[node.logicalId]"
              :probe-feedback="probeSubmissionErrors[node.logicalId]"
              :result-refresh-pending="pendingResultRefreshIds.has(node.logicalId)"
              :result-refresh-failed="resultRefreshFailedIds.has(node.logicalId)"
              :speed-busy="speedingNodeId === node.logicalId"
              :speed-disabled="Boolean(speedingNodeId)"
              :speed-failed="speedFailedIds.has(node.logicalId)"
              @speed-node="requestSpeed"
              @toggle-select="toggleSelectNode"
              @open-detail="openNodeDetail"
              @probe-node="requestDefaultNodeProbe"
            />
          </div>
        </div>
      </div>

      <nav v-if="initialLoaded && total > pageSize" class="flex flex-wrap items-center justify-center gap-3 py-4" :aria-label="uiText('列表末尾翻页', 'Pagination at end of list')" :style="{ paddingBottom: 'var(--content-dock-inset, 32px)' }">
        <button type="button" class="btn btn-sm btn-outline" data-testid="node-page-previous-bottom" :disabled="interactiveLoading || page <= 1" @click="handlePageChange(page - 1, 'bottom')">{{ uiText('上一页', 'Previous') }}</button>
        <span class="text-sm tabular-nums">{{ page }} / {{ pageCount }}</span>
        <button type="button" class="btn btn-sm btn-outline" data-testid="node-page-next-bottom" :disabled="interactiveLoading || page >= pageCount" @click="handlePageChange(page + 1, 'bottom')">{{ uiText('下一页', 'Next') }}</button>
      </nav>

      <!-- Empty state for the server-applied filters -->
      <div v-if="!filteredItems.length && initialLoaded && !error" aria-live="polite">
        <EmptyState
          :icon="EyeIcon"
          :title="activeFilterSummary ? uiText('没有匹配当前条件的节点', 'No nodes match the current filters') : t('nodes.emptyTitle')"
          :description="activeFilterSummary ? uiText('尝试调整条件，或重置筛选查看节点。', 'Adjust the conditions or reset filters to view nodes.') : t('nodes.emptyDesc')"
          :action-label="activeFilterSummary ? uiText('重置筛选', 'Reset filters') : ''"
          @action="resetFilters"
        >
          <p v-if="activeFilterSummary" data-testid="node-empty-filter-summary" class="mt-3 max-w-lg text-xs text-base-content/70 break-words [overflow-wrap:anywhere]">
            {{ activeFilterSummary }}
          </p>
        </EmptyState>
      </div>
    </div>

    <!-- Node Detail, Edit & Preview Drawer -->
    <NodeDetailDrawer
      ref="nodeDrawer"
      v-model="drawerOpen"
      :node="selectedNode"
      :source-history="sourceHistory"
      :loading-source-history="loadingSourceHistory"
      :source-history-error="sourceHistoryError"
      :probe-state="selectedNode ? getNodeProbeState(selectedNode) : 'idle'"
      :probe-feedback="selectedProbeFeedback"
      :probe-pending="Boolean(selectedNode && probePendingIds.has(selectedNode.logicalId))"
      :manual-action-busy="preparingManual || submittingProbes || Boolean(manualIntent)"
      :probe-kind-pending="detailKindRequest?.id === selectedNode?.logicalId ? detailKindRequest?.kind : undefined"
      @probe-kind="handleProbeKind"
      :probe-run-state="selectedNode ? probeStates[selectedNode.logicalId] : undefined"
      :result-refresh-pending="Boolean(selectedNode && pendingResultRefreshIds.has(selectedNode.logicalId))"
      :result-refresh-failed="Boolean(selectedNode && (resultRefreshFailedIds.has(selectedNode.logicalId) || isDetailStale))"
      :speed-busy="speedingNodeId === selectedNode?.logicalId"
      :speed-disabled="Boolean(speedingNodeId)"
      :speed-failed="Boolean(selectedNode && speedFailedIds.has(selectedNode.logicalId))"
      :speed-feedback="speedFeedbackTarget === selectedNode?.logicalId ? speedFeedback : ''"
      @speed-node="requestSpeed"
      :saving-connection="savingConnection"
      :loading-detail="loadingDetail"
      :detail-stale="isDetailStale"
      :detail-error-message="detailErrorMessage"
      @probe-node="requestDefaultNodeProbe"
      @retry-source-history="selectedNode ? fetchSourceHistory(selectedNode.logicalId) : undefined"
      @retry-detail="fetchNodeDetail"
      @save-connection="handleSaveConnectionPayload"
    />

    <p v-if="speedFeedback" data-testid="node-speed-feedback" class="text-sm break-words [overflow-wrap:anywhere]" role="status">{{ speedFeedback }}</p>
    <ConfirmModal
      :model-value="Boolean(speedTarget)"
      :title="uiText('确认单节点带宽测速', 'Confirm single-node speed measurement')"
      :message="uiText(`仅对「${speedTarget?.displayName || ''}」测速一次，将产生真实流量（应用响应体上限 5 MiB，测速请求最长 10 秒；不代表网卡计费上限）。结果保存到节点状态，不创建自动测速计划。`, `Measure bandwidth once for “${speedTarget?.displayName || ''}”. This uses real traffic (application response body limit 5 MiB, request timeout 10 seconds; not a network billing limit). The result is saved without scheduling automatic measurements.`)"
      :confirm-text="uiText('开始测速', 'Measure speed')"
      tone="warning"
      data-testid="confirm-node-speed-modal"
      @confirm="confirmSpeed"
      @update:model-value="!$event && (speedTarget = null)"
    />

    <!-- Full Fleet Probe Confirmation Modal -->
    <ConfirmModal
      :model-value="confirmProbeAllOpen"
      :title="uiText('确认检测全部启用订阅节点', 'Probe all enabled-subscription nodes?')"
      :message="uiText('将检测全部启用订阅节点，不受当前筛选和分页限制。', 'Probe all nodes from enabled subscriptions, regardless of filters or pagination.') + ' ' + manualKindsDescription"
      tone="warning"
      data-testid="confirm-probe-all-modal"
      @confirm="executePreparedManual"
      @update:model-value="!$event && cancelManualPreparation()"
    />

    <!-- Scope Confirmation Modal for Selected Probes when hidden nodes exist -->
    <ConfirmModal
      :model-value="confirmProbeSelectedOpen"
      :title="uiText('确认发起所选普通检测', 'Confirm selected node probes')"
      :message="selectedScopeConfirmMessage + ' ' + manualKindsDescription"
      tone="warning"
      data-testid="confirm-probe-selected-modal"
      @confirm="executePreparedManual"
      @update:model-value="!$event && cancelManualPreparation()"
    />
    <ConfirmModal
      :model-value="confirmProbeSingleOpen"
      :title="uiText('确认节点检测', 'Confirm node probe')"
      :message="(manualIntent?.node?.displayName || '') + ' · ' + manualKindsDescription"
      tone="primary"
      data-testid="confirm-probe-single-modal"
      @confirm="executePreparedManual"
      @update:model-value="!$event && cancelManualPreparation()"
    />

  </section>
</template>

<style scoped>
@media (min-width: 64rem) {
  .node-ledger :deep(.node-columns) {
    grid-template-columns: minmax(0, 1.25fr) minmax(0, 1.15fr) minmax(0, 1fr) minmax(0, .9fr) 16rem;
  }
}
</style>
