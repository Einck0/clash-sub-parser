<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  PlusIcon,
  TrashIcon,
  MagnifyingGlassIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  ChevronUpIcon,
  ChevronDownIcon,
  Bars3Icon,
  ExclamationTriangleIcon,
} from '@heroicons/vue/24/outline'
import type {
  BuiltinName,
  GroupType,
  MemberSource,
  NodeFilterSpec,
  PolicyGroup,
  SourceOperation,
} from './policyTypes'
import {
  ALL_GROUP_TYPES,
  VALID_BUILTIN_NAMES,
  groupTypeLabel,
  sourceKindLabel,
  validateSourceInput,
} from './policyTypes'
import { getSourceKey } from './useGroupDraft'
import StructuredFilterEditor from './StructuredFilterEditor.vue'
import { api } from '../../api/client'
import { uiText } from '../../locales/redesign'
import { displayName, displayText } from '../../utils/displayNames'

const props = withDefaults(
  defineProps<{
    name: string
    groupType: GroupType
    position: number
    inheritGlobalFilter: boolean
    pendingPattern?: string
    sources: MemberSource[]
    hasInvalidFilterSources?: boolean
    formError?: string
    allGroups?: PolicyGroup[]
    availableNodes?: any[]
    groupId?: string
    mode?: 'group' | 'edges'
    topologyStatus?: 'idle' | 'loading' | 'error' | 'ready'
    disabled?: boolean
  }>(),
  {
    pendingPattern: '',
    hasInvalidFilterSources: false,
    formError: '',
    allGroups: () => [],
    availableNodes: () => [],
    groupId: '',
    mode: 'group',
    topologyStatus: 'ready',
    disabled: false,
  }
)

const emit = defineEmits<{
  (e: 'update:name', val: string): void
  (e: 'update:groupType', val: GroupType): void
  (e: 'update:position', val: number): void
  (e: 'update:inheritGlobalFilter', val: boolean): void
  (e: 'update:pendingPattern', val: string): void
  (e: 'add-source', source: MemberSource): void
  (e: 'add-filter', op: SourceOperation): void
  (e: 'remove-source', index: number): void
  (e: 'move-source-up', index: number): void
  (e: 'move-source-down', index: number): void
  (e: 'move-source', fromIndex: number, toIndex: number): void
  (e: 'toggle-source-op', index: number): void
  (e: 'filter-invalid', key: string, isInvalid: boolean): void
}>()

// Candidate selection form state
const sourceKinds = [
  { key: 'filter', kind: 'filter' }, { key: 'node', kind: 'manual_node' },
  { key: 'group', kind: 'group_ref' }, { key: 'group_nodes', kind: 'group_nodes' },
  { key: 'regex', kind: 'regex' }, { key: 'typed_builtin', kind: 'typed_builtin' },
] as const
const selectedSourceKind = ref<typeof sourceKinds[number]['key']>('filter')
const newSourceOp = ref<SourceOperation>('add')
const newEdgeTarget = ref('')
const childTarget = ref('')
const groupQuery = ref('')
const newSourcePattern = ref(props.pendingPattern || '')
const newSourceBuiltin = ref<BuiltinName>('DIRECT')
const localValidationError = ref('')

watch(
  () => props.pendingPattern,
  (val) => {
    if (val !== undefined && val !== newSourcePattern.value) {
      newSourcePattern.value = val
    }
    if (!val) {
      localValidationError.value = ''
    }
  }
)

function onPatternInput(e: Event) {
  const val = (e.target as HTMLInputElement).value
  newSourcePattern.value = val
  emit('update:pendingPattern', val)
}

// Candidate nodes query
const nodeSearchQuery = ref('')
function emptyCandidateFilters() {
  return {
    protocol: '', health_status: '', ip_risk_band: '', speed_status: '', subscription_id: '',
    latency_max_ms: '' as number | '', ip_risk_score_max: '' as number | '', speed_min_kib_s: '' as number | '',
  }
}
type CandidateFilters = ReturnType<typeof emptyCandidateFilters>
const nodeFilters = ref(emptyCandidateFilters())
const appliedNodeFilters = ref(emptyCandidateFilters())
watch(() => nodeFilters.value.speed_status, status => {
  if (status === 'unmeasured') nodeFilters.value.speed_min_kib_s = ''
}, { flush: 'sync' })
const healthLabels = computed<Record<string, string>>(() => ({
  healthy: uiText('健康', 'Healthy'), unhealthy: uiText('不健康', 'Unhealthy'), unknown: uiText('未知', 'Unknown'),
}))
const riskLabels = computed<Record<string, string>>(() => ({
  low: uiText('低风险', 'Low risk'), medium: uiText('中风险', 'Medium risk'),
  high: uiText('高风险', 'High risk'), unknown: uiText('未知', 'Unknown'),
}))
const speedLabels = computed<Record<string, string>>(() => ({
  measured: uiText('有当前有效测速', 'Current valid speed'),
  unmeasured: uiText('无当前有效测速', 'No current valid speed'),
}))

const candidateSubscriptions = ref<{ id: string; name: string }[]>([])
const subscriptionStatus = ref<'idle' | 'loading' | 'ready' | 'error'>('idle')
const subscriptionRequest = new AbortController()
async function loadCandidateSubscriptions() {
  if (subscriptionStatus.value === 'loading' || subscriptionStatus.value === 'ready') return
  subscriptionStatus.value = 'loading'
  try {
    const options: { id: string; name: string }[] = []
    let received = 0
    for (let page = 1; ; page++) {
      const { items, total } = await api.get<{
        items: { id: string; name?: string; enabled?: boolean }[]; total: number
      }>('/api/v1/subscriptions', {
        params: { page, page_size: 100, enabled_only: 'true' }, signal: subscriptionRequest.signal,
      })
      if (subscriptionRequest.signal.aborted) return
      if (!Array.isArray(items) || !Number.isInteger(total) || (!items.length && received < total)) {
        throw new Error('Incomplete subscription list')
      }
      for (const item of items) {
        if (!item.id || item.enabled === false) continue
        const name = displayName(item.name, '', item.id)
        options.push({ id: item.id, name: /:\/\/|\bwww\./i.test(name) ? '' : name })
      }
      received += items.length
      if (received >= total) break
    }
    candidateSubscriptions.value = options
    subscriptionStatus.value = 'ready'
  } catch {
    subscriptionStatus.value = 'error'
  }
}
watch(selectedSourceKind, kind => {
  if (kind === 'node') void loadCandidateSubscriptions()
})
const subscriptionChoices = computed(() => candidateSubscriptions.value.map(({ id, name }, index) => ({
  id, label: name || uiText(`未命名订阅 ${index + 1}`, `Unnamed subscription ${index + 1}`),
})))
const appliedChips = computed(() => {
  const filters = appliedNodeFilters.value
  const labels: Record<keyof CandidateFilters, string> = {
    protocol: filters.protocol,
    health_status: `${uiText('健康状态', 'Health')} · ${healthLabels.value[filters.health_status]}`,
    latency_max_ms: `${uiText('延迟', 'Latency')} ≤ ${filters.latency_max_ms} ms`,
    ip_risk_band: `IP · ${riskLabels.value[filters.ip_risk_band]}`,
    ip_risk_score_max: `${uiText('风险分', 'Risk score')} ≤ ${filters.ip_risk_score_max}`,
    speed_status: speedLabels.value[filters.speed_status],
    speed_min_kib_s: `${uiText('速度', 'Speed')} ≥ ${filters.speed_min_kib_s} KiB/s`,
    subscription_id: subscriptionChoices.value.find(item => item.id === filters.subscription_id)?.label || uiText('来源订阅', 'Source subscription'),
  }
  return (Object.keys(labels) as (keyof CandidateFilters)[])
    .filter(key => filters[key] !== '').map(key => ({ key, label: labels[key] }))
})
const nodePage = ref(1)
const nodePageSize = 50
const nodeTotal = ref(0)
const internalNodes = ref<Array<{ logicalId: string; displayName: string; active: boolean; protocol?: string }>>([])
const loadingNodes = ref(false)
const candidateNodesError = ref('')
const bulkNodesError = ref('')
let requestedNodePage = 1
const knownNodes = ref<Map<string, { logicalId: string; displayName: string; active: boolean; protocol?: string }>>(new Map())

let candidateSearchDebounceTimer: ReturnType<typeof setTimeout> | null = null
let candidateQuerySeq = 0
let bulkQuerySeq = 0

function registerKnownNode(n: { logicalId: string; displayName: string; active?: boolean; protocol?: string }) {
  if (n.logicalId) {
    knownNodes.value.set(n.logicalId, {
      logicalId: n.logicalId,
      displayName: displayName(n.displayName, '未命名节点', n.logicalId),
      active: n.active !== false,
      protocol: n.protocol,
    })
  }
}

function candidateParams(page: number, pageSize: number): Record<string, string | number> {
  const params: Record<string, string | number> = {
    page, page_size: pageSize, scope: 'enabled_subscriptions', active_only: 'true',
  }
  const search = nodeSearchQuery.value.trim()
  if (search) params.search = search
  for (const [key, value] of Object.entries(appliedNodeFilters.value)) {
    if (value !== '') params[key] = value
  }
  return params
}

const candidateFilterError = ref('')
const filterSummary = ref<HTMLElement | null>(null)
function clearCandidateFilters() {
  nodeFilters.value = emptyCandidateFilters()
  applyCandidateFilters()
}

function removeCandidateFilter(key: keyof CandidateFilters) {
  nodeFilters.value[key] = ''
  commitCandidateFilters({ ...appliedNodeFilters.value, [key]: '' })
  filterSummary.value?.focus()
}

function applyCandidateFilters() {
  const draft = { ...nodeFilters.value, protocol: nodeFilters.value.protocol.trim() }
  const { latency_max_ms: latency, ip_risk_score_max: risk, speed_min_kib_s: speed } = draft
  if ((latency !== '' && (!Number.isSafeInteger(latency) || latency < 0))
    || (risk !== '' && (!Number.isInteger(risk) || risk < 0 || risk > 100))
    || (speed !== '' && (!Number.isFinite(speed) || speed < 0))) {
    candidateFilterError.value = uiText('延迟需为非负整数，风险分数为 0–100 的整数，速度需为非负数字。', 'Use whole numbers for latency (≥ 0) and risk (0–100), and a non-negative speed.')
    return
  }
  nodeFilters.value = draft
  commitCandidateFilters({ ...draft })
}

function commitCandidateFilters(filters: CandidateFilters) {
  candidateFilterError.value = ''
  if ((Object.keys(filters) as (keyof CandidateFilters)[]).some(key => filters[key] !== appliedNodeFilters.value[key])) {
    newEdgeTarget.value = ''
  }
  appliedNodeFilters.value = filters
  resetCandidateQuery()
  void fetchCandidateNodes()
}

async function fetchCandidateNodes(p = 1) {
  const seq = ++candidateQuerySeq
  requestedNodePage = p
  loadingNodes.value = true
  internalNodes.value = []
  candidateNodesError.value = ''
  try {
    const params = candidateParams(p, nodePageSize)
    const result = await api.get<{
      items: Array<{ logical_id: string; display_name: string; active: boolean; protocol?: string }>
      page?: number
      total?: number
    }>('/api/v1/nodes', { params })

    if (seq !== candidateQuerySeq) return

    if (!result || !Array.isArray(result.items)) {
      throw new Error(uiText('候选节点响应无效，请重试。', 'The candidate node response is invalid. Retry.'))
    }
    if (result && Array.isArray(result.items)) {
      const mapped = result.items.map((n) => ({
        logicalId: n.logical_id,
        displayName: displayName(n.display_name, '未命名节点', n.logical_id),
        protocol: n.protocol,
        active: n.active !== false,
      }))
      mapped.forEach(registerKnownNode)
      internalNodes.value = mapped
      nodePage.value = result.page || p
      nodeTotal.value = typeof result.total === 'number' ? result.total : mapped.length
    }
  } catch (err) {
    if (seq === candidateQuerySeq) {
      candidateNodesError.value = displayText(err instanceof Error ? err.message : uiText('读取候选节点失败，请重试。', 'Failed to load candidate nodes. Retry.'))
    }
  } finally {
    if (seq === candidateQuerySeq) {
      loadingNodes.value = false
    }
  }
}

function resetCandidateQuery() {
  if (candidateSearchDebounceTimer) clearTimeout(candidateSearchDebounceTimer)
  nodePage.value = 1
  nodeTotal.value = 0
  candidateQuerySeq++
  bulkQuerySeq++
  loadingAllCandidates.value = false
  bulkNodesError.value = ''
  loadingNodes.value = true
  internalNodes.value = []
  candidateNodesError.value = ''
}

function onNodeSearchInput(e: Event) {
  const query = (e.target as HTMLInputElement).value
  if (query.trim() && query.trim() !== nodeSearchQuery.value.trim()) newEdgeTarget.value = ''
  nodeSearchQuery.value = query
  resetCandidateQuery()
  candidateSearchDebounceTimer = setTimeout(() => void fetchCandidateNodes(), 300)
}

function prevCandidatePage() {
  if (nodePage.value > 1) {
    fetchCandidateNodes(nodePage.value - 1)
  }
}

function nextCandidatePage() {
  if (nodePage.value * nodePageSize < nodeTotal.value) {
    fetchCandidateNodes(nodePage.value + 1)
  }
}

// Candidate groups cache for group_ref / group_nodes (supports 150+ groups)
const candidateGroups = ref<PolicyGroup[]>([])
const loadingCandidateGroups = ref(false)
const candidateGroupsError = ref('')
let candidateGroupsSeq = 0

async function fetchCandidateGroups() {
  const seq = ++candidateGroupsSeq
  loadingCandidateGroups.value = true
  candidateGroups.value = []
  candidateGroupsError.value = ''
  try {
    const all: PolicyGroup[] = []
    let p = 1
    const ps = 100
    while (true) {
      const res = await api.get<{
        items?: PolicyGroup[]
        groups?: PolicyGroup[]
        total?: number
      }>('/api/v1/policies/groups', {
        params: { page: p, page_size: ps },
      })
      if (seq !== candidateGroupsSeq) return
      if (!Array.isArray(res.items) && !Array.isArray(res.groups)) {
        throw new Error(uiText('策略组候选响应无效，请重试。', 'The candidate group response is invalid. Retry.'))
      }
      const items = res.items || res.groups || []
      all.push(...items)
      const total = typeof res.total === 'number' ? res.total : all.length
      if (all.length >= total || items.length === 0) {
        if (all.length < total) {
          throw new Error(uiText('策略组分页结果不完整，请重试。', 'The policy group pages are incomplete. Retry.'))
        }
        break
      }
      if (items.length < ps) {
        throw new Error(uiText('策略组分页结果不完整，请重试。', 'The policy group pages are incomplete. Retry.'))
      }
      p++
    }
    candidateGroups.value = all
  } catch (err) {
    if (seq === candidateGroupsSeq) {
      candidateGroupsError.value = displayText(err instanceof Error ? err.message : uiText('读取候选策略组失败，请重试。', 'Failed to load candidate groups. Retry.'))
    }
  } finally {
    if (seq === candidateGroupsSeq) loadingCandidateGroups.value = false
  }
}

// Watch props.availableNodes
watch(
  () => props.availableNodes,
  (avail) => {
    if (avail && avail.length > 0) {
      avail.forEach((n) => {
        const id = ('logicalId' in n ? n.logicalId : undefined) || ('logical_id' in n ? n.logical_id : undefined) || ''
        const name = displayName(('displayName' in n ? n.displayName : undefined) || ('display_name' in n ? n.display_name : undefined), '未命名节点', id)
        if (id) {
          registerKnownNode({ logicalId: id, displayName: name, active: n.active !== false, protocol: n.protocol })
        }
      })
    }
  },
  { immediate: true }
)

watch(
  () => props.allGroups,
  () => {
    fetchCandidateGroups()
  },
  { deep: true }
)

const activeNodes = computed(() => internalNodes.value)

const availableChildGroups = computed(() => {
  const pool = candidateGroups.value
  return pool.filter((g) => g.id !== props.groupId)
})
const filteredChildren = computed(() => {
  const q = groupQuery.value.toLowerCase().trim()
  return availableChildGroups.value.filter(g => !q || displayName(g.name, '', g.id).toLowerCase().includes(q))
})
const selectedChild = computed(() => filteredChildren.value.find(group => group.id === childTarget.value))
watch(groupQuery, () => { if (!selectedChild.value) childTarget.value = '' })

function getGroupName(id?: string): string {
  if (!id) return ''
  const g = availableChildGroups.value.find((x) => x.id === id) || (props.allGroups || []).find((x) => x.id === id)
  return g ? `${displayName(g.name, '未命名策略组', id)} (${groupTypeLabel(g.group_type)})` : '未知策略组（引用已失效）'
}

function getNodeDisplayName(logicalId?: string): string {
  if (!logicalId) return ''
  const known = knownNodes.value.get(logicalId)
  if (known) {
    return displayName(known.displayName, '未命名节点', logicalId)
  }
  const n = activeNodes.value.find((x) => x.logicalId === logicalId)
  return displayName(n?.displayName, '未知节点（来源不可用）', logicalId)
}

// Regex presets
const COMMON_REGEX_PRESETS = [
  { label: '香港', english: 'Hong Kong', pattern: '.*(HK|HongKong|香港).*' },
  { label: '日本', english: 'Japan', pattern: '.*(JP|Japan|日本).*' },
  { label: '美国', english: 'United States', pattern: '.*(US|USA|United States|美国).*' },
  { label: '新加坡', english: 'Singapore', pattern: '.*(SG|Singapore|狮城|新加坡).*' },
  { label: '加拿大', english: 'Canada', pattern: '.*(CA|Canada|加拿大).*' },
  { label: '台湾', english: 'Taiwan', pattern: '.*(TW|Taiwan|台湾).*' },
]

function applyRegexPreset(pattern: string) {
  newSourcePattern.value = pattern
  emit('update:pendingPattern', pattern)
}

function handleAddSourceItem() {
  if (props.disabled || loadingAllCandidates.value) return
  localValidationError.value = ''
  const actualKind = sourceKinds.find(item => item.key === selectedSourceKind.value)!.kind
  const newSource: MemberSource = {
    operation: newSourceOp.value,
    kind: actualKind,
    position: props.sources.length,
  }

  if (actualKind === 'manual_node') {
    newSource.node_logical_id = newEdgeTarget.value.trim()
  } else if (actualKind === 'group_ref' || actualKind === 'group_nodes') {
    if (!selectedChild.value || props.topologyStatus !== 'ready') return
    newSource.target_group_id = selectedChild.value.id
  } else if (actualKind === 'regex') {
    newSource.pattern = newSourcePattern.value.trim()
  } else if (actualKind === 'filter') {
    emit('add-filter', newSourceOp.value)
    return
  } else if (actualKind === 'typed_builtin') {
    newSource.builtin_name = newSourceBuiltin.value
  }

  const err = validateSourceInput(newSource, props.groupId)
  if (err) {
    localValidationError.value = err
    return
  }

  emit('add-source', newSource)
  if (actualKind === 'regex') {
    newSourcePattern.value = ''
    emit('update:pendingPattern', '')
  }
}

// Select all on current page
function selectAllCurrentPageNodes() {
  if (props.disabled || loadingAllCandidates.value || activeNodes.value.length === 0) return
  for (const node of activeNodes.value) {
    emit('add-source', {
      operation: newSourceOp.value,
      kind: 'manual_node',
      position: props.sources.length,
      node_logical_id: node.logicalId,
    })
  }
}

// Select all filtered across pages
const loadingAllCandidates = ref(false)
watch([selectedSourceKind, newSourceOp, () => props.disabled], () => {
  bulkQuerySeq++
  loadingAllCandidates.value = false
  bulkNodesError.value = ''
  localValidationError.value = ''
}, { flush: 'sync' })
async function selectAllFilteredNodes() {
  if (props.disabled || loadingAllCandidates.value || loadingNodes.value || candidateNodesError.value) return
  loadingAllCandidates.value = true
  bulkNodesError.value = ''
  const seq = ++bulkQuerySeq
  try {
    const allNodes: Array<{ logicalId: string; displayName: string }> = []
    let expectedTotal = 0
    let p = 1
    const ps = 100
    while (true) {
      const params = candidateParams(p, ps)
      const res = await api.get<{
        items?: Array<{ logical_id: string; display_name: string; active?: boolean; protocol?: string }>
        total?: number
      }>('/api/v1/nodes', { params })

      if (seq !== bulkQuerySeq) return
      if (res && Array.isArray(res.items)) {
        res.items.forEach((n) => {
          registerKnownNode({ logicalId: n.logical_id, displayName: displayName(n.display_name, '未命名节点', n.logical_id), active: n.active !== false, protocol: n.protocol })
          allNodes.push({ logicalId: n.logical_id, displayName: displayName(n.display_name, '未命名节点', n.logical_id) })
        })
        expectedTotal = typeof res.total === 'number' ? res.total : allNodes.length
        if (allNodes.length >= expectedTotal) break
        if (res.items.length < ps) {
          throw new Error(uiText('候选节点分页结果不完整，未添加任何节点。请重试。', 'Candidate node pages are incomplete. No nodes were added; retry.'))
        }
      } else {
        throw new Error(uiText('候选节点响应无效，未添加任何节点。请重试。', 'The candidate node response is invalid. No nodes were added; retry.'))
      }
      p++
    }

    if (seq !== bulkQuerySeq) return
    if (allNodes.length !== expectedTotal || new Set(allNodes.map(node => node.logicalId)).size !== expectedTotal) {
      throw new Error(uiText('候选节点分页结果不完整，未添加任何节点。请重试。', 'Candidate node pages are incomplete. No nodes were added; retry.'))
    }

    for (const node of allNodes) {
      emit('add-source', {
        operation: newSourceOp.value,
        kind: 'manual_node',
        position: props.sources.length,
        node_logical_id: node.logicalId,
      })
    }
  } catch (err) {
    if (seq === bulkQuerySeq) {
      bulkNodesError.value = displayText(err instanceof Error ? err.message : uiText('读取全部匹配节点失败，未添加任何节点。请重试。', 'Failed to load all matching nodes. No nodes were added; retry.'))
    }
  } finally {
    if (seq === bulkQuerySeq) {
      loadingAllCandidates.value = false
    }
  }
}

function ensureFilterSpec(source: MemberSource): NodeFilterSpec {
  if (!source.filter_spec) {
    source.filter_spec = { conditions: [] }
  }
  if (!source.filter_spec.conditions) {
    source.filter_spec.conditions = []
  }
  return source.filter_spec
}

// Drag & drop
const draggedIndex = ref<number | null>(null)

function onDragStart(idx: number, e: DragEvent) {
  if (props.disabled) {
    e.preventDefault()
    return
  }
  draggedIndex.value = idx
  if (e.dataTransfer) {
    e.dataTransfer.effectAllowed = 'move'
    e.dataTransfer.setData('text/plain', String(idx))
  }
}

function onDragOver(idx: number, e: DragEvent) {
  e.preventDefault()
  if (e.dataTransfer) {
    e.dataTransfer.dropEffect = 'move'
  }
}

function onDrop(idx: number, e: DragEvent) {
  e.preventDefault()
  if (props.disabled || draggedIndex.value === null || draggedIndex.value === idx) return
  emit('move-source', draggedIndex.value, idx)
  draggedIndex.value = null
}

onUnmounted(() => {
  subscriptionRequest.abort()
  candidateQuerySeq++
  candidateGroupsSeq++
  bulkQuerySeq++
  if (candidateSearchDebounceTimer) clearTimeout(candidateSearchDebounceTimer)
})

onMounted(() => {
  fetchCandidateNodes()
  fetchCandidateGroups()
})
</script>

<template>
  <div class="space-y-5 text-[13px] min-w-0 [overflow-wrap:anywhere]" data-testid="source-pipeline-editor">
    <!-- Validation error alert -->
    <div
      v-if="formError"
      role="alert"
      class="p-2.5 rounded-lg bg-error/10 border border-error/30 text-error text-xs flex items-center gap-2"
    >
      <ExclamationTriangleIcon class="w-4 h-4 shrink-0" />
      <span>{{ formError }}</span>
    </div>

    <!-- 1. Stage Candidate Scope: Name, Type, Position, and Candidate Scope (Inherit vs All) -->
    <div data-testid="stage-candidate-scope" class="space-y-4">
      <!-- Row 1: Name, Type (<select>), Position -->
      <div class="grid grid-cols-1 sm:grid-cols-12 gap-3 [&_input]:w-full [&_label]:min-w-0">
        <label class="flex flex-col gap-1 sm:col-span-6">
          <span class="text-xs font-semibold">{{ uiText('策略组名称', 'Group name') }}</span>
          <input
            :value="name"
            required
            type="text"
            :placeholder="uiText('例如：节点选择', 'e.g. Proxy')"
            class="input input-sm mt-1"
            @input="emit('update:name', ($event.target as HTMLInputElement).value)"
          />
        </label>

        <label class="flex flex-col gap-1 sm:col-span-4">
          <span class="text-xs font-semibold">{{ uiText('策略组类型', 'Group type') }}</span>
          <select
            :value="groupType"
            class="select select-sm mt-1 w-full text-xs font-medium"
            data-testid="group-type-select"
            @change="emit('update:groupType', ($event.target as HTMLSelectElement).value as GroupType)"
          >
            <option v-for="item in ALL_GROUP_TYPES" :key="item.type" :value="item.type">
              {{ groupTypeLabel(item.type) }}
            </option>
          </select>
        </label>

        <label class="flex flex-col gap-1 sm:col-span-2">
          <span class="text-xs font-semibold">{{ uiText('排序', 'Order') }}</span>
          <input
            :value="position"
            type="number"
            min="0"
            placeholder="0"
            class="input input-sm mt-1 font-mono"
            data-testid="group-position-input"
            @input="emit('update:position', Number(($event.target as HTMLInputElement).value) || 0)"
          />
        </label>
      </div>

      <!-- Row 2: Candidate Scope (Inherit vs All Candidates) -->
      <div class="space-y-1.5 pt-2 border-t border-base-300/50">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <span class="text-xs font-semibold">{{ uiText('全局筛选', 'Global filters') }}</span>
          <div class="flex flex-wrap items-center gap-3 text-xs">
            <label
              data-testid="scope-inherit"
              class="flex items-center gap-1.5 cursor-pointer"
            >
              <input
                type="radio"
                name="candidate-scope"
                value="true"
                :checked="inheritGlobalFilter === true"
                class="radio radio-primary radio-xs"
                @change="emit('update:inheritGlobalFilter', true)"
              />
              <span class="font-medium">{{ uiText('继承全局筛选', 'Use global filters') }}</span>
            </label>

            <label
              data-testid="scope-all"
              class="flex items-center gap-1.5 cursor-pointer"
            >
              <input
                type="radio"
                name="candidate-scope"
                value="false"
                :checked="inheritGlobalFilter === false"
                class="radio radio-primary radio-xs"
                @change="emit('update:inheritGlobalFilter', false)"
              />
              <span class="font-medium">{{ uiText('不应用全局筛选', 'Use group filters only') }}</span>
            </label>
          </div>
        </div>
        <p class="text-[11px] opacity-70 leading-snug">
          {{ inheritGlobalFilter ? uiText('先应用全局筛选，再按本组来源选择成员。', 'Global filters apply before this group selects its members.') : uiText('仅使用本组条件；停用节点、禁用订阅和风险排除仍然生效。', 'Only group conditions apply; disabled nodes, disabled subscriptions and risk exclusions still apply.') }}
        </p>
      </div>
    </div>

    <section data-testid="ordered-source-editor" class="space-y-4">
      <details class="rounded-lg bg-[var(--csp-surface-muted)]" data-testid="member-source-picker">
        <summary class="p-3 cursor-pointer text-sm font-medium text-primary">{{ uiText('添加成员来源', 'Add member source') }}</summary>
        <div data-testid="stage-add-members" class="px-3 pb-4 space-y-4">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="text-xs text-base-content/70">{{ uiText('操作', 'Action') }}</span>
            <div class="flex items-center gap-2 text-xs">
              <label class="flex items-center gap-1 cursor-pointer">
                <input
                  v-model="newSourceOp"
                  name="source-operation"
                  type="radio"
                  value="add"
                  class="radio radio-primary radio-xs"
                />
                <span class="font-semibold text-primary">{{ uiText('加入', 'Add') }}</span>
              </label>
              <label class="flex items-center gap-1 cursor-pointer">
                <input
                  v-model="newSourceOp"
                  name="source-operation"
                  type="radio"
                  value="remove"
                  class="radio radio-error radio-xs"
                />
                <span class="font-semibold text-error">{{ uiText('排除', 'Exclude') }}</span>
              </label>
            </div>
          </div>

          <div role="radiogroup" :aria-label="uiText('来源类型', 'Source type')" class="grid grid-cols-2 sm:grid-cols-3 gap-1">
            <label v-for="item in sourceKinds" :key="item.key" class="cursor-pointer flex gap-2 items-center rounded-md px-2 min-h-9 text-xs" :class="selectedSourceKind === item.key ? 'bg-primary/10 font-medium text-primary' : 'hover:bg-[var(--csp-row-hover)]'">
              <input v-model="selectedSourceKind" name="source-kind" type="radio" :value="item.key" class="radio radio-primary radio-xs shrink-0" />
              {{ sourceKindLabel(item.kind) }}
            </label>
          </div>

          <!-- Dynamic input per kind -->
          <!-- 1. Node -->
          <div v-if="selectedSourceKind === 'node'" class="space-y-2">
            <div class="flex flex-col sm:flex-row gap-2">
              <div class="relative flex-1">
                <input
                  :value="nodeSearchQuery"
                  type="search"
                  data-testid="candidate-node-search-input"
                  :placeholder="uiText('搜索节点名称或逻辑 ID', 'Find nodes by name or logical ID')"
                  :aria-label="uiText('搜索候选节点', 'Search candidate nodes')"
                  class="input input-xs sm:input-sm w-full pl-7 text-xs font-mono"
                  @input="onNodeSearchInput"
                  @keydown.enter.prevent
                />
                <MagnifyingGlassIcon class="w-3.5 h-3.5 opacity-50 absolute left-2 top-1/2 -translate-y-1/2 pointer-events-none" />
              </div>

              <div class="flex items-center gap-1 text-[11px] font-mono opacity-80 shrink-0">
                <button
                  type="button"
                  data-testid="candidate-prev-page"
                  :title="uiText('上一页候选节点', 'Previous candidate nodes')"
                  :aria-label="uiText('上一页候选节点', 'Previous candidate nodes')"
                  class="btn btn-ghost btn-xs"
                  :disabled="loadingNodes || !!candidateNodesError || nodePage <= 1"
                  @click="prevCandidatePage"
                >
                  <ChevronLeftIcon class="w-3.5 h-3.5" />
                </button>
                <span>{{ nodePage }} / {{ Math.max(1, Math.ceil(nodeTotal / nodePageSize)) }}</span>
                <button
                  type="button"
                  data-testid="candidate-next-page"
                  :title="uiText('下一页候选节点', 'Next candidate nodes')"
                  :aria-label="uiText('下一页候选节点', 'Next candidate nodes')"
                  class="btn btn-ghost btn-xs"
                  :disabled="loadingNodes || !!candidateNodesError || nodePage * nodePageSize >= nodeTotal"
                  @click="nextCandidatePage"
                >
                  <ChevronRightIcon class="w-3.5 h-3.5" />
                </button>
              </div>
            </div>

            <details data-testid="candidate-node-filters" class="rounded-lg bg-[var(--csp-surface)] px-3 py-2 text-xs">
              <summary ref="filterSummary" class="cursor-pointer select-none font-medium text-primary">
                {{ uiText('更多筛选', 'More filters') }}{{ appliedChips.length ? ` (${appliedChips.length})` : '' }}
              </summary>
              <div class="grid grid-cols-[repeat(auto-fit,minmax(min(100%,10rem),1fr))] gap-3 pt-3 [&_label]:min-w-0 [&_select]:w-full [&_input]:w-full">
                <label>{{ uiText('协议', 'Protocol') }}
                  <input v-model="nodeFilters.protocol" class="input input-sm mt-1" placeholder="ss,vmess" data-testid="candidate-filter-protocol" @keydown.enter.prevent="applyCandidateFilters" />
                </label>
                <label>{{ uiText('来源订阅', 'Source subscription') }}
                  <select v-model="nodeFilters.subscription_id" class="select select-sm mt-1" data-testid="candidate-filter-subscription" :disabled="subscriptionStatus !== 'ready' || !subscriptionChoices.length">
                    <option value="">{{ subscriptionStatus === 'loading' ? uiText('加载中…', 'Loading…') : subscriptionStatus === 'ready' && !subscriptionChoices.length ? uiText('没有启用的订阅', 'No enabled subscriptions') : uiText('不限', 'Any') }}</option>
                    <option v-for="source in subscriptionChoices" :key="source.id" :value="source.id">{{ source.label }}</option>
                  </select>
                </label>
                <label>{{ uiText('健康状态', 'Health') }}
                  <select v-model="nodeFilters.health_status" class="select select-sm mt-1" data-testid="candidate-filter-health">
                    <option value="">{{ uiText('不限', 'Any') }}</option>
                    <option v-for="(label, value) in healthLabels" :key="value" :value="value">{{ label }}</option>
                  </select>
                </label>
                <label>{{ uiText('最大延迟 (ms)', 'Max latency (ms)') }}
                  <input v-model="nodeFilters.latency_max_ms" type="number" min="0" step="1" class="input input-sm mt-1" data-testid="candidate-filter-latency" @keydown.enter.prevent="applyCandidateFilters" />
                </label>
                <label>{{ uiText('测速状态', 'Speed status') }}
                  <select v-model="nodeFilters.speed_status" class="select select-sm mt-1" data-testid="candidate-filter-speed-status">
                    <option value="">{{ uiText('不限', 'Any') }}</option>
                    <option v-for="(label, value) in speedLabels" :key="value" :value="value">{{ label }}</option>
                  </select>
                </label>
                <label>{{ uiText('最低速度 (KiB/s)', 'Minimum speed (KiB/s)') }}
                  <input v-model="nodeFilters.speed_min_kib_s" type="number" min="0" step="any" :disabled="nodeFilters.speed_status === 'unmeasured'" class="input input-sm mt-1" data-testid="candidate-filter-speed" @keydown.enter.prevent="applyCandidateFilters" />
                </label>
                <label>{{ uiText('IP 风险', 'IP risk') }}
                  <select v-model="nodeFilters.ip_risk_band" class="select select-sm mt-1" data-testid="candidate-filter-risk">
                    <option value="">{{ uiText('不限', 'Any') }}</option>
                    <option v-for="(label, value) in riskLabels" :key="value" :value="value">{{ label }}</option>
                  </select>
                </label>
                <label>{{ uiText('IP 风险最高分', 'Maximum IP risk score') }}
                  <input v-model="nodeFilters.ip_risk_score_max" type="number" min="0" max="100" step="1" class="input input-sm mt-1" data-testid="candidate-filter-risk-score" @keydown.enter.prevent="applyCandidateFilters" />
                </label>
              </div>
              <p v-if="subscriptionStatus === 'error'" role="alert" class="pt-2 text-error" data-testid="candidate-subscription-error">
                {{ uiText('无法读取订阅名称。', 'Could not load subscription names.') }}
                <button type="button" class="btn btn-ghost btn-sm" @click="loadCandidateSubscriptions">{{ uiText('重试', 'Retry') }}</button>
              </p>
              <p v-if="candidateFilterError" role="alert" class="pt-2 text-error" data-testid="candidate-filter-error">{{ candidateFilterError }}</p>
              <div class="flex flex-wrap justify-end gap-2 pt-2">
                <button type="button" class="btn btn-ghost btn-sm" data-testid="candidate-filter-clear" @click="clearCandidateFilters">{{ uiText('清除', 'Clear') }}</button>
                <button type="button" class="btn btn-primary btn-sm" data-testid="candidate-filter-apply" @click="applyCandidateFilters">{{ uiText('应用筛选', 'Apply filters') }}</button>
              </div>
            </details>
            <div v-if="appliedChips.length" class="flex flex-wrap gap-1" data-testid="candidate-applied-filters">
              <button v-for="chip in appliedChips" :key="chip.key" type="button" class="btn btn-sm csp-btn-subtle max-w-full h-auto py-1 text-xs"
                :aria-label="uiText('移除筛选：', 'Remove filter: ') + chip.label" :data-testid="`candidate-remove-${chip.key}`" @click="removeCandidateFilter(chip.key)">
                <span class="min-w-0 whitespace-normal">{{ chip.label }}</span><span aria-hidden="true">×</span>
              </button>
              <button type="button" class="btn btn-ghost btn-sm text-xs" data-testid="candidate-filter-clear-all" @click="clearCandidateFilters(); filterSummary?.focus()">{{ uiText('清除全部筛选', 'Clear all filters') }}</button>
            </div>

            <div v-if="candidateNodesError" role="alert" data-testid="candidate-node-error" class="rounded-lg border border-error/30 bg-error/10 p-2 text-error flex flex-wrap items-start gap-2">
              <span class="min-w-0 flex-1 whitespace-pre-wrap break-words">{{ candidateNodesError }}</span>
              <button type="button" class="btn btn-xs btn-outline shrink-0" data-testid="candidate-node-retry" @click="fetchCandidateNodes(requestedNodePage)">
                {{ uiText('重试', 'Retry') }}
              </button>
            </div>
            <div v-if="bulkNodesError" role="alert" data-testid="candidate-bulk-error" class="rounded-lg border border-error/30 bg-error/10 p-2 text-error flex flex-wrap items-start gap-2">
              <span class="min-w-0 flex-1 whitespace-pre-wrap break-words">{{ bulkNodesError }} {{ uiText('未添加任何节点。', 'No nodes were added.') }}</span>
              <button type="button" class="btn btn-xs btn-outline shrink-0" :disabled="loadingAllCandidates || loadingNodes || !!candidateNodesError" @click="selectAllFilteredNodes">
                {{ uiText('重试全选', 'Retry select all') }}
              </button>
            </div>
            <div class="flex gap-2">
              <select
                v-model="newEdgeTarget"
                class="select select-sm flex-1 min-w-0 text-xs font-mono"
                data-testid="edge-node-select"
                :aria-label="uiText('选择节点', 'Select node')"
                :disabled="loadingNodes || !!candidateNodesError"
              >
                <option disabled value="">
                  {{ loadingNodes ? uiText('加载候选节点中...', 'Loading candidate nodes...') : candidateNodesError ? uiText('候选节点读取失败，请重试', 'Candidate node read failed; retry') : (activeNodes.length ? uiText('请选择活跃节点...', 'Select an active node...') : uiText('暂无匹配候选节点', 'No matching candidate nodes')) }}
                </option>
                <option
                  v-if="newEdgeTarget && !activeNodes.some((n) => n.logicalId === newEdgeTarget)"
                  :value="newEdgeTarget"
                >
                  {{ getNodeDisplayName(newEdgeTarget) }} ({{ uiText('已选，来自其他页', 'Selected on another page') }})
                </option>
                <option
                  v-for="node in activeNodes"
                  :key="node.logicalId"
                  :value="node.logicalId"
                >
                  {{ displayName(node.displayName, '未命名节点', node.logicalId) }} {{ node.protocol ? `[${node.protocol}]` : '' }}
                </option>
              </select>

              <button
                type="button"
                class="btn btn-primary btn-sm gap-1 shrink-0 condition-action-btn"
                data-testid="add-edge-btn"
                :disabled="!newEdgeTarget.trim() || loadingAllCandidates"
                @click="handleAddSourceItem"
              >
                <PlusIcon class="w-4 h-4" />
                {{ uiText('添加节点', 'Add node') }}
              </button>
            </div>

            <!-- Locked selection confirmation box -->
            <div
              v-if="newEdgeTarget"
              class="text-xs py-1 flex flex-wrap items-center justify-between gap-2"
            >
              <span class="min-w-0">
                {{ uiText('已选节点：', 'Selected node:') }}<strong class="text-primary">{{ getNodeDisplayName(newEdgeTarget) }}</strong>
              </span>
              <span class="text-xs text-base-content/65 shrink-0">{{ uiText('跨页保留', 'Kept across pages') }}</span>
            </div>

            <div class="flex flex-wrap items-center justify-between gap-2 pt-1">
              <div class="flex flex-wrap gap-2">
                <button
                  type="button"
                  class="btn btn-ghost btn-xs"
                  :disabled="loadingAllCandidates || loadingNodes || !!candidateNodesError || activeNodes.length === 0"
                  @click="selectAllCurrentPageNodes"
                >
                  {{ uiText('全选当页', 'Select this page') }} ({{ activeNodes.length }})
                </button>
                <button
                  type="button"
                  class="btn btn-ghost btn-xs"
                  data-testid="candidate-select-all"
                  :disabled="loadingAllCandidates || loadingNodes || !!candidateNodesError || nodeTotal === 0"
                  @click="selectAllFilteredNodes"
                >
                  {{ loadingAllCandidates ? uiText('正在全选…', 'Selecting…') : uiText(`全选匹配节点 (${nodeTotal})`, `Select all matches (${nodeTotal})`) }}
                </button>
              </div>
            </div>
          </div>

          <!-- 2. Regex -->
          <div v-else-if="selectedSourceKind === 'regex'" class="space-y-2">
            <div class="flex gap-2">
              <input
                :value="newSourcePattern"
                type="text"
                :aria-label="uiText('节点名称正则', 'Node name pattern')"
                class="input input-sm min-w-0 flex-1 font-mono text-xs"
                data-testid="regex-pattern-input"
                @input="onPatternInput"
              />
              <button
                type="button"
                class="btn btn-primary btn-sm gap-1 shrink-0 condition-action-btn"
                data-testid="add-edge-btn"
                :disabled="!newSourcePattern.trim()"
                @click="handleAddSourceItem"
              >
                <PlusIcon class="w-4 h-4" />
                {{ newSourceOp === 'remove' ? uiText('添加排除正则', 'Add exclusion pattern') : uiText('添加加入正则', 'Add matching pattern') }}
              </button>
            </div>

            <div class="flex flex-wrap items-center gap-1.5">
              <span class="text-[11px] opacity-70">{{ uiText('常用地区', 'Regions') }}</span>
              <button
                v-for="pre in COMMON_REGEX_PRESETS"
                :key="pre.label"
                type="button"
                class="btn btn-ghost btn-xs"
                @click="applyRegexPreset(pre.pattern)"
              >
                {{ uiText(pre.label, pre.english) }}
              </button>
            </div>
          </div>

          <!-- 3. Group ref or unpack -->
          <div v-else-if="selectedSourceKind === 'group' || selectedSourceKind === 'group_nodes'" class="space-y-2">
            <p class="text-xs opacity-80">{{ uiText('引用保留子组入口；展开只选择子组内的节点。排除展开节点不会移除子组入口。', 'A reference keeps the child group as a choice; expanded members select its nodes. Excluding expanded nodes keeps the group reference.') }}</p>
            <div v-if="topologyStatus === 'loading' || topologyStatus === 'idle'" class="text-xs text-info flex items-center gap-1.5 py-1">
              <span class="loading loading-spinner loading-xs" />
              <span>{{ uiText('正在读取策略组…', 'Loading groups…') }}</span>
            </div>
            <div v-else-if="topologyStatus === 'error'" class="text-xs text-error py-1" data-testid="topology-ref-error">
              {{ uiText('未能读取策略组，请重试后添加引用。', 'Could not load groups. Retry before adding a reference.') }}
            </div>
            <div v-if="loadingCandidateGroups" role="status" class="text-info">{{ uiText('正在加载候选策略组...', 'Loading candidate groups...') }}</div>
            <div v-else-if="candidateGroupsError" role="alert" data-testid="candidate-group-error" class="rounded-lg border border-error/30 bg-error/10 p-2 text-error flex flex-wrap items-start gap-2">
              <span class="min-w-0 flex-1 whitespace-pre-wrap break-words">{{ candidateGroupsError }}</span>
              <button type="button" class="btn btn-xs btn-outline shrink-0" data-testid="candidate-group-retry" @click="fetchCandidateGroups">
                {{ uiText('重试', 'Retry') }}
              </button>
            </div>
            <input v-model="groupQuery" data-testid="child-group-search" type="search" class="input input-sm w-full" :placeholder="uiText('搜索子组', 'Find a child group')" :aria-label="uiText('搜索子组', 'Find a child group')" @keydown.enter.prevent />
            <div class="flex flex-wrap gap-2">
              <select
                v-model="childTarget"
                class="select select-sm flex-[1_1_9rem] min-w-0"
                data-testid="edge-group-select"
                :aria-label="uiText('选择子组', 'Select child group')"
                :disabled="topologyStatus !== 'ready' || loadingCandidateGroups || !!candidateGroupsError"
              >
                <option disabled value="">{{ candidateGroupsError || topologyStatus === 'error' ? uiText('未能读取策略组，请重试', 'Could not load groups; retry') : (topologyStatus !== 'ready' || loadingCandidateGroups ? uiText('正在读取策略组…', 'Loading groups…') : uiText('选择子组', 'Select child group')) }}</option>
                <option
                  v-for="cg in filteredChildren"
                  :key="cg.id"
                  :value="cg.id"
                >
                  {{ displayName(cg.name, '未命名策略组', cg.id) }} ({{ groupTypeLabel(cg.group_type) }})
                </option>
              </select>
              <button
                type="button"
                class="btn btn-primary btn-sm gap-1 shrink-0"
                data-testid="add-edge-btn"
                :disabled="!selectedChild || topologyStatus !== 'ready' || loadingCandidateGroups || !!candidateGroupsError"
                @click="handleAddSourceItem"
              >
                <PlusIcon class="w-4 h-4" />
                {{ selectedSourceKind === 'group_nodes' ? uiText('添加子组内节点', 'Add nodes from group') : uiText('添加引用', 'Add group reference') }}
              </button>
            </div>
          </div>

          <!-- 4. Typed Builtin -->
          <div v-else-if="selectedSourceKind === 'typed_builtin'" class="space-y-2">
            <div class="flex gap-2">
              <select
                v-model="newSourceBuiltin"
                :aria-label="uiText('内置动作', 'Built-in action')"
                class="select select-sm flex-1 text-xs font-mono font-bold"
              >
                <option v-for="b in VALID_BUILTIN_NAMES" :key="b" :value="b">
                  {{ b }}
                </option>
              </select>
              <button
                type="button"
                class="btn btn-primary btn-sm gap-1 shrink-0"
                data-testid="add-edge-btn"
                @click="handleAddSourceItem"
              >
                <PlusIcon class="w-4 h-4" />
                {{ uiText('添加内置动作', 'Add action') }}
              </button>
            </div>
          </div>

          <!-- 5. Filter -->
          <div v-else-if="selectedSourceKind === 'filter'" class="flex flex-wrap items-center justify-between gap-2">
            <span class="text-xs opacity-80">{{ uiText('同一项中的条件需全部满足；多个加入项合并匹配节点。', 'All conditions within a source must match; separate add sources combine their matches.') }}</span>
            <button
              type="button"
              class="btn btn-primary btn-sm gap-1 shrink-0 condition-action-btn"
              data-testid="add-edge-btn"
              @click="handleAddSourceItem"
            >
              <PlusIcon class="w-4 h-4" />
              {{ uiText('添加属性筛选', 'Add node filters') }}
            </button>
          </div>

          <!-- Add Source Local Error Message -->
          <p v-if="localValidationError" role="alert" class="text-error text-xs pt-1 font-medium">
            {{ localValidationError }}
          </p>
        </div>
      </details>

        <!-- Ordered member sources -->
        <div data-testid="stage-exclude-members" class="space-y-3">
          <div class="flex items-center justify-between">
            <h3 class="csp-section-title">{{ uiText('成员来源', 'Member sources') }}</h3>
            <span class="text-xs text-base-content/65">{{ sources.length }} {{ uiText('项', 'sources') }}</span>
          </div>
          <p data-testid="source-order-help" class="text-xs text-base-content/70">{{ uiText('按顺序加入或排除；排除仅影响此前加入的成员，之后仍可重新加入。', 'Sources add or exclude in order. Exclusion affects previously added members; later sources can add them again.') }}</p>

          <div v-if="sources.length === 0" class="py-5 text-center text-[var(--csp-text-muted)]">
            {{ uiText('尚无成员来源，请添加节点、筛选条件或子组。', 'No member sources yet. Add nodes, filters or child groups.') }}
          </div>

          <div v-else class="divide-y divide-[var(--csp-border)]">
            <div
              v-for="(source, idx) in sources"
              :key="getSourceKey(source)"
              data-testid="source-row"
              class="py-3 space-y-2"
              :class="{ 'opacity-50 border-primary': draggedIndex === idx }"
              @dragover="onDragOver(idx, $event)"
              @drop="onDrop(idx, $event)"
            >
              <!-- Row Header & Reorder Controls -->
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="flex flex-wrap items-center gap-2 min-w-0 flex-1 basis-56">
                  <span class="text-xs tabular-nums text-[var(--csp-text-muted)]">{{ idx + 1 }}</span>
                  <span :draggable="!disabled" class="cursor-grab active:cursor-grabbing text-base-content/40 hover:text-base-content" :title="uiText('拖动排序', 'Drag to reorder')" @dragstart="onDragStart(idx, $event)" @dragend="draggedIndex = null">
                    <Bars3Icon class="w-4 h-4" />
                  </span>

                  <!-- Operation toggle (+ / -) -->
                  <button
                    type="button"
                    class="btn btn-sm btn-ghost shrink-0"
                    :class="source.operation === 'remove' ? 'text-warning' : 'text-primary'"
                    :title="uiText('切换加入或排除', 'Toggle add or exclude')"
                    :aria-label="source.operation === 'remove' ? uiText('改为加入此来源', 'Add this source instead') : uiText('改为排除此来源', 'Exclude this source instead')"
                    @click="emit('toggle-source-op', idx)"
                  >
                    {{ source.operation === 'remove' ? uiText('排除', 'Exclude') : uiText('加入', 'Add') }}
                  </button>

                  <span class="text-[13px] font-medium">
                    {{ sourceKindLabel(source.kind) }}
                  </span>

                  <!-- Target Summary -->
                  <div class="min-w-0 break-words text-[13px] flex-1 basis-24">
                    <span v-if="source.kind === 'manual_node'" class="text-primary">
                      {{ getNodeDisplayName(source.node_logical_id) }}
                    </span>
                    <span v-else-if="source.kind === 'group_ref' || source.kind === 'group_nodes'" class="text-secondary">
                      {{ getGroupName(source.target_group_id) }}
                    </span>
                    <code v-else-if="source.kind === 'regex'" class="text-accent [overflow-wrap:anywhere]">
                      {{ source.pattern }}
                    </code>
                    <span v-else-if="source.kind === 'typed_builtin'" class="text-warning font-semibold">
                      {{ source.builtin_name }}
                    </span>
                    <span v-else-if="source.kind === 'filter'" class="text-info">
                      {{ source.filter_spec?.conditions?.length || 0 }} {{ uiText('项条件', 'conditions') }}
                    </span>
                  </div>
                </div>

                <!-- Reorder and delete -->
                <div class="flex items-center gap-1 shrink-0 ml-auto">
                  <button
                    type="button"
                    class="btn btn-ghost btn-xs p-1"
                    :title="uiText('上移', 'Move up')"
                    :aria-label="uiText('上移来源', 'Move source up')"
                    data-testid="source-move-up"
                    :disabled="idx === 0"
                    @click="emit('move-source-up', idx)"
                  >
                    <ChevronUpIcon class="w-3.5 h-3.5" />
                  </button>

                  <button
                    type="button"
                    class="btn btn-ghost btn-xs p-1"
                    :title="uiText('下移', 'Move down')"
                    :aria-label="uiText('下移来源', 'Move source down')"
                    data-testid="source-move-down"
                    :disabled="idx === sources.length - 1"
                    @click="emit('move-source-down', idx)"
                  >
                    <ChevronDownIcon class="w-3.5 h-3.5" />
                  </button>

                  <button
                    type="button"
                    class="btn btn-ghost btn-xs text-error p-1"
                    :title="uiText('删除', 'Delete')"
                    :aria-label="uiText('删除来源', 'Delete source')"
                    data-testid="source-delete"
                    @click="emit('remove-source', idx)"
                  >
                    <TrashIcon class="w-3.5 h-3.5" />
                  </button>
                </div>
              </div>

              <details v-if="source.kind === 'filter'" data-testid="inline-filter-editor" class="border-t border-base-300 pt-2">
                <summary class="cursor-pointer select-none text-xs font-medium">{{ uiText('编辑筛选条件', 'Edit filter conditions') }} · {{ source.filter_spec?.conditions?.length || 0 }}</summary>
                <div class="pt-2 space-y-2">
                  <p class="text-xs text-base-content/70">{{ uiText('以下条件需全部满足；空条件匹配全部候选节点。', 'All conditions below must match. Empty conditions match all candidate nodes.') }}</p>
                  <StructuredFilterEditor
                    inline
                    v-model="ensureFilterSpec(source).conditions"
                    @invalid="(inv) => emit('filter-invalid', getSourceKey(source), inv)"
                  />
                </div>
              </details>
            </div>
          </div>
        </div>
    </section>
  </div>
</template>
