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
  FilterCondition,
  GroupType,
  MemberSource,
  MemberSourceKind,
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
import { t } from '../../locales'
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
const selectedSourceKind = ref<'filter' | 'node' | 'group' | 'group_nodes' | 'regex' | 'typed_builtin'>('filter')
const newSourceOp = ref<SourceOperation>('add')
const newEdgeTarget = ref('')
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

async function fetchCandidateNodes(p = 1, search = nodeSearchQuery.value) {
  const seq = ++candidateQuerySeq
  requestedNodePage = p
  loadingNodes.value = true
  internalNodes.value = []
  candidateNodesError.value = ''
  try {
    const params: Record<string, string | number> = {
      page: p,
      page_size: nodePageSize,
      scope: 'enabled_subscriptions',
      active_only: 'true',
    }
    if (search && search.trim()) {
      params.search = search.trim()
    }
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

function onNodeSearchInput(e: Event) {
  const target = e.target as HTMLInputElement
  const query = target.value
  nodeSearchQuery.value = query
  candidateQuerySeq++
  bulkQuerySeq++
  loadingAllCandidates.value = false
  bulkNodesError.value = ''
  loadingNodes.value = true
  internalNodes.value = []
  candidateNodesError.value = ''
  if (candidateSearchDebounceTimer) clearTimeout(candidateSearchDebounceTimer)
  candidateSearchDebounceTimer = setTimeout(() => {
    nodePage.value = 1
    fetchCandidateNodes(1, query)
  }, 300)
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
  { label: '🇭🇰 香港', pattern: '.*(HK|HongKong|香港).*' },
  { label: '🇯🇵 日本', pattern: '.*(JP|Japan|日本).*' },
  { label: '🇺🇸 美国', pattern: '.*(US|USA|United States|美国).*' },
  { label: '🇸🇬 新加坡', pattern: '.*(SG|Singapore|狮城|新加坡).*' },
  { label: '🇨🇦 加拿大', pattern: '.*(CA|Canada|加拿大).*' },
  { label: '🇹🇼 台湾', pattern: '.*(TW|Taiwan|台湾).*' },
]

function applyRegexPreset(pattern: string) {
  newSourcePattern.value = pattern
  emit('update:pendingPattern', pattern)
}

function handleAddSourceItem() {
  localValidationError.value = ''
  let actualKind: MemberSourceKind = 'manual_node'
  if (selectedSourceKind.value === 'node') actualKind = 'manual_node'
  else if (selectedSourceKind.value === 'group') actualKind = 'group_ref'
  else actualKind = selectedSourceKind.value as MemberSourceKind

  const target = newEdgeTarget.value.trim()
  const newSource: MemberSource = {
    operation: newSourceOp.value,
    kind: actualKind,
    position: props.sources.length,
  }

  if (actualKind === 'manual_node') {
    newSource.node_logical_id = target
  } else if (actualKind === 'group_ref' || actualKind === 'group_nodes') {
    newSource.target_group_id = target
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
  if (activeNodes.value.length === 0) return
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
async function selectAllFilteredNodes() {
  if (loadingAllCandidates.value || loadingNodes.value || candidateNodesError.value) return
  loadingAllCandidates.value = true
  bulkNodesError.value = ''
  const seq = ++bulkQuerySeq
  const query = nodeSearchQuery.value.trim()
  try {
    const allNodes: Array<{ logicalId: string; displayName: string }> = []
    let expectedTotal = 0
    let p = 1
    const ps = 100
    while (true) {
      const params: Record<string, string | number> = {
        page: p,
        page_size: ps,
        scope: 'enabled_subscriptions',
        active_only: 'true',
      }
      if (query) {
        params.search = query
      }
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
    if (allNodes.length !== expectedTotal) {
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
  candidateQuerySeq++
  candidateGroupsSeq++
  bulkQuerySeq++
  if (candidateSearchDebounceTimer) clearTimeout(candidateSearchDebounceTimer)
})

onMounted(() => {
  fetchCandidateNodes(1, '')
  fetchCandidateGroups()
})
</script>

<template>
  <div class="space-y-4 text-xs font-sans min-w-0" data-testid="source-pipeline-editor">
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
    <div data-testid="stage-candidate-scope" class="p-3.5 rounded-xl bg-base-200/80 border border-base-300 space-y-3">
      <!-- Row 1: Name, Type (<select>), Position -->
      <div class="grid grid-cols-1 sm:grid-cols-12 gap-3">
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
      <details class="rounded-xl border border-base-300" data-testid="member-source-picker">
        <summary class="p-3 cursor-pointer text-sm font-semibold">{{ uiText('添加成员来源', 'Add member source') }}</summary>
        <div data-testid="stage-add-members" class="p-3 pt-0 space-y-3">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="text-xs text-base-content/70">{{ uiText('操作', 'Action') }}</span>
            <div class="flex items-center gap-2 text-xs">
              <label class="flex items-center gap-1 cursor-pointer">
                <input
                  v-model="newSourceOp"
                  type="radio"
                  value="add"
                  class="radio radio-primary radio-xs"
                />
                <span class="font-semibold text-primary">{{ uiText('加入', 'Add') }}</span>
              </label>
              <label class="flex items-center gap-1 cursor-pointer">
                <input
                  v-model="newSourceOp"
                  type="radio"
                  value="remove"
                  class="radio radio-error radio-xs"
                />
                <span class="font-semibold text-error">{{ uiText('排除', 'Exclude') }}</span>
              </label>
            </div>
          </div>

          <!-- Kind Radio Selector -->
          <div class="flex flex-wrap items-center gap-3">
            <label class="flex items-center gap-1.5 cursor-pointer">
              <input
                v-model="selectedSourceKind"
                type="radio"
                value="filter"
                class="radio radio-primary radio-xs"
              />
              <span class="font-medium text-xs">{{ sourceKindLabel('filter') }}</span>
            </label>

            <label class="flex items-center gap-1.5 cursor-pointer">
              <input
                v-model="selectedSourceKind"
                type="radio"
                value="node"
                class="radio radio-primary radio-xs"
              />
              <span class="font-medium text-xs">{{ sourceKindLabel('manual_node') }}</span>
            </label>

            <label class="flex items-center gap-1.5 cursor-pointer">
              <input
                v-model="selectedSourceKind"
                type="radio"
                value="group"
                class="radio radio-primary radio-xs"
              />
              <span class="font-medium text-xs">{{ sourceKindLabel('group_ref') }}</span>
            </label>

            <label class="flex items-center gap-1.5 cursor-pointer">
              <input
                v-model="selectedSourceKind"
                type="radio"
                value="group_nodes"
                class="radio radio-primary radio-xs"
              />
              <span class="font-medium text-xs">{{ sourceKindLabel('group_nodes') }}</span>
            </label>

            <label class="flex items-center gap-1.5 cursor-pointer">
              <input
                v-model="selectedSourceKind"
                type="radio"
                value="regex"
                class="radio radio-primary radio-xs"
              />
              <span class="font-medium text-xs">{{ sourceKindLabel('regex') }}</span>
            </label>

            <label class="flex items-center gap-1.5 cursor-pointer">
              <input
                v-model="selectedSourceKind"
                type="radio"
                value="typed_builtin"
                class="radio radio-primary radio-xs"
              />
              <span class="font-medium text-xs">{{ sourceKindLabel('typed_builtin') }}</span>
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
                  :placeholder="uiText('搜索候选节点名称或协议', 'Find candidate nodes by name or protocol')"
                  :aria-label="uiText('搜索候选节点', 'Search candidate nodes')"
                  class="input input-xs sm:input-sm w-full pl-7 text-xs font-mono"
                  @input="onNodeSearchInput"
                />
                <MagnifyingGlassIcon class="w-3.5 h-3.5 opacity-50 absolute left-2 top-1/2 -translate-y-1/2 pointer-events-none" />
              </div>

              <div class="flex items-center gap-1 text-[11px] font-mono opacity-80 shrink-0">
                <button
                  type="button"
                  data-testid="candidate-prev-page"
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
                  :aria-label="uiText('下一页候选节点', 'Next candidate nodes')"
                  class="btn btn-ghost btn-xs"
                  :disabled="loadingNodes || !!candidateNodesError || nodePage * nodePageSize >= nodeTotal"
                  @click="nextCandidatePage"
                >
                  <ChevronRightIcon class="w-3.5 h-3.5" />
                </button>
              </div>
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
                :disabled="!newEdgeTarget.trim()"
                @click="handleAddSourceItem"
              >
                <PlusIcon class="w-4 h-4" />
                {{ uiText('添加节点', 'Add node') }}
              </button>
            </div>

            <!-- Locked selection confirmation box -->
            <div
              v-if="newEdgeTarget"
              class="text-[11px] p-2 rounded-lg bg-base-100 border border-base-300 flex items-center justify-between gap-2"
            >
              <span class="truncate">
                {{ uiText('已选节点：', 'Selected node:') }}<strong class="text-primary">{{ getNodeDisplayName(newEdgeTarget) }}</strong>
              </span>
              <span class="text-xs text-base-content/65 shrink-0">{{ uiText('跨页保留', 'Kept across pages') }}</span>
            </div>

            <div class="flex flex-wrap items-center justify-between gap-2 pt-1">
              <div class="flex gap-2">
                <button
                  type="button"
                  class="btn btn-ghost btn-xs"
                  :disabled="loadingNodes || !!candidateNodesError || activeNodes.length === 0"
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
                class="input input-sm flex-1 font-mono text-xs"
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
                {{ pre.label }}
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
            <div class="flex gap-2">
              <select
                v-model="newEdgeTarget"
                class="select select-sm flex-1 min-w-0 text-xs font-mono"
                data-testid="edge-group-select"
                :aria-label="uiText('选择子组', 'Select child group')"
                :disabled="topologyStatus !== 'ready' || loadingCandidateGroups || !!candidateGroupsError"
              >
                <option disabled value="">{{ candidateGroupsError || topologyStatus === 'error' ? uiText('未能读取策略组，请重试', 'Could not load groups; retry') : (topologyStatus !== 'ready' || loadingCandidateGroups ? uiText('正在读取策略组…', 'Loading groups…') : uiText('选择子组', 'Select child group')) }}</option>
                <option
                  v-for="cg in availableChildGroups"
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
                :disabled="!newEdgeTarget.trim() || topologyStatus !== 'ready' || loadingCandidateGroups || !!candidateGroupsError"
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
            <span class="font-semibold text-xs">{{ uiText('成员来源（从上到下）', 'Member sources (top to bottom)') }}</span>
            <span class="text-xs text-base-content/65">{{ sources.length }} {{ uiText('项', 'sources') }}</span>
          </div>
          <p data-testid="source-order-help" class="text-xs text-base-content/70">{{ uiText('按顺序加入或排除；排除仅影响此前加入的成员，之后仍可重新加入。', 'Sources add or exclude in order. Exclusion affects previously added members; later sources can add them again.') }}</p>

          <div v-if="sources.length === 0" class="p-6 rounded-xl border border-dashed border-base-300 text-center text-xs opacity-60">
            {{ uiText('尚无成员来源，请添加节点、筛选条件或子组。', 'No member sources yet. Add nodes, filters or child groups.') }}
          </div>

          <div v-else class="space-y-2">
            <div
              v-for="(source, idx) in sources"
              :key="getSourceKey(source)"
              data-testid="source-row"
              class="p-3 rounded-xl bg-base-200/60 border border-base-300 space-y-2 transition-all duration-150 ease-out"
              :class="{ 'opacity-50 border-primary': draggedIndex === idx }"
              @dragover="onDragOver(idx, $event)"
              @drop="onDrop(idx, $event)"
            >
              <!-- Row Header & Reorder Controls -->
              <div class="flex flex-wrap items-center justify-between gap-2">
                <div class="flex items-center gap-2 min-w-0 flex-1">
                  <span :draggable="!disabled" class="cursor-grab active:cursor-grabbing text-base-content/40 hover:text-base-content" :title="uiText('拖动排序', 'Drag to reorder')" @dragstart="onDragStart(idx, $event)" @dragend="draggedIndex = null">
                    <Bars3Icon class="w-4 h-4" />
                  </span>

                  <!-- Operation toggle (+ / -) -->
                  <button
                    type="button"
                    class="badge badge-sm font-bold cursor-pointer shrink-0 transition-colors"
                    :class="source.operation === 'remove' ? 'badge-error text-error-content' : 'badge-primary text-primary-content'"
                    :title="uiText('切换加入或排除', 'Toggle add or exclude')"
                    :aria-label="source.operation === 'remove' ? uiText('改为加入此来源', 'Add this source instead') : uiText('改为排除此来源', 'Exclude this source instead')"
                    @click="emit('toggle-source-op', idx)"
                  >
                    {{ source.operation === 'remove' ? uiText('排除', 'Exclude') : uiText('加入', 'Add') }}
                  </button>

                  <span class="badge badge-xs badge-outline shrink-0 font-sans">
                    {{ sourceKindLabel(source.kind) }}
                  </span>

                  <!-- Target Summary -->
                  <div class="min-w-0 break-words text-xs flex-1">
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
                <div class="flex items-center gap-1 shrink-0">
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

              <div v-if="source.kind === 'filter'" data-testid="inline-filter-editor" class="border-t border-base-300 pt-2 space-y-2">
                <p class="text-xs text-base-content/70">{{ uiText('以下条件需全部满足；空条件匹配全部候选节点。', 'All conditions below must match. Empty conditions match all candidate nodes.') }}</p>
                <StructuredFilterEditor
                  inline
                  v-model="ensureFilterSpec(source).conditions"
                  @invalid="(inv) => emit('filter-invalid', getSourceKey(source), inv)"
                />
              </div>
            </div>
          </div>
        </div>
    </section>
  </div>
</template>
