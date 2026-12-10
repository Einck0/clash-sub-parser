<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import {
  PlusIcon,
  CheckBadgeIcon,
  ExclamationTriangleIcon,
  CpuChipIcon,
  Squares2X2Icon,
  GlobeAltIcon,
  ArrowPathIcon,
  MagnifyingGlassIcon,
} from '@heroicons/vue/24/outline'
import { api } from '../../api/client'
import { usePolicy } from './usePolicy'
import type {
  MemberSource,
  GroupType,
  PolicyGroup,
} from './policyTypes'
import {
  ALL_GROUP_TYPES,
  MODERN_RULE_CAPABILITY_MATRIX,
  normalizeGroupSources,
} from './policyTypes'
import GroupCard from './GroupCard.vue'
import PolicyEditorSheet from './PolicyEditorSheet.vue'
import GlobalNodeFilterSettings from '../settings/GlobalNodeFilterSettings.vue'
import ConfirmModal from '../../ui/ConfirmModal.vue'
import ModalDialog from '../../ui/ModalDialog.vue'
import ErrorStateCard from '../../ui/ErrorStateCard.vue'
import PageToolbar from '../../ui/PageToolbar.vue'
import { useNodes } from '../nodes/useNodes'
import { uiText } from '../../locales/redesign'
import { t } from '../../locales'
import { displayText } from '../../utils/displayNames'

const {
  groups,
  lastSyncedAt,
  globalFilter,
  loading,
  saving,
  validating,
  validationResult,
  validationState,
  validationStale,
  validationError,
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
  loadGroups,
  loadAllTopologyGroups,
  reload,
  createGroup,
  updateGroup,
  moveGroup,
  deleteGroup,
  validateGraph,
  loadGlobalFilter,
} = usePolicy()

const hasWarningOrErrorIssues = computed(() => {
  return validationResult.value?.issues?.some(
    (issue) => issue.severity === 'warning' || issue.severity === 'error'
  ) ?? false
})

const groupSearchInput = ref('')
let groupSearchDebounceTimer: ReturnType<typeof setTimeout> | null = null

function onGroupSearchInput(e: Event) {
  const val = (e.target as HTMLInputElement).value
  groupSearchInput.value = val
  if (groupSearchDebounceTimer) clearTimeout(groupSearchDebounceTimer)
  groupSearchDebounceTimer = setTimeout(() => {
    loadGroups(1, pageSize.value, val)
  }, 300)
}

function handlePrevPage() {
  if (page.value > 1) {
    loadGroups(page.value - 1, pageSize.value, groupSearchInput.value)
  }
}

function handleNextPage() {
  if (page.value * pageSize.value < totalGroups.value) {
    loadGroups(page.value + 1, pageSize.value, groupSearchInput.value)
  }
}

const retryingTopology = ref(false)

async function handleRetryTopology() {
  retryingTopology.value = true
  try {
    await loadAllTopologyGroups(true)
  } finally {
    retryingTopology.value = false
  }
}

// Reuse the settings editor so the quick-access path has the same persistence and draft safety.
const globalFilterModalOpen = ref(false)
const globalFilterEditor = ref<{ dirty: boolean; busy: boolean } | null>(null)

function openGlobalFilterModal() {
  globalFilterModalOpen.value = true
}

function closeGlobalFilterModal() {
  if (globalFilterEditor.value?.busy) return
  if (globalFilterEditor.value?.dirty && !window.confirm(uiText('放弃未保存的全局筛选修改？', 'Discard unsaved global filter changes?'))) return
  globalFilterModalOpen.value = false
}

async function globalFilterSaved() {
  globalFilterModalOpen.value = false
  await reload()
}

// Group / Edges Sheet State
const sheetOpen = ref(false)
const sheetMode = ref<'group' | 'edges'>('group')
const activeGroup = ref<PolicyGroup | null>(null)
const selectedGroupId = ref<string | null>(null)
const conflictData = ref<{ currentRevision: number | null; message: string } | null>(null)
const reloadingGroup = ref(false)
const cycleData = ref<{ cyclePath: string[]; message: string } | null>(null)
const sheetServerError = ref<string | null>(null)

function selectGroup(group: PolicyGroup) {
  selectedGroupId.value = group.id
  openEditGroup(group)
}

function handleSheetClose() {
  sheetOpen.value = false
  // Clean up selected group pointer on close so UI doesn't leave stale error state
  selectedGroupId.value = null
  conflictData.value = null
  cycleData.value = null
  sheetServerError.value = null
}

function openCreateGroup() {
  activeGroup.value = null
  selectedGroupId.value = null
  sheetMode.value = 'group'
  conflictData.value = null
  cycleData.value = null
  sheetServerError.value = null
  sheetOpen.value = true
}

function openEditGroup(group: PolicyGroup) {
  activeGroup.value = group
  selectedGroupId.value = group.id
  sheetMode.value = 'group'
  conflictData.value = null
  cycleData.value = null
  sheetServerError.value = null
  sheetOpen.value = true
}

function openManageEdges(group: PolicyGroup) {
  activeGroup.value = group
  selectedGroupId.value = group.id
  sheetMode.value = 'edges'
  conflictData.value = null
  cycleData.value = null
  sheetServerError.value = null
  sheetOpen.value = true
}

async function handleReloadGroup(groupId: string) {
  if (reloadingGroup.value || saving.value) return
  reloadingGroup.value = true
  sheetServerError.value = null
  try {
    const latest = await api.get<PolicyGroup>(`/api/v1/policies/groups/${encodeURIComponent(groupId)}`)
    if (latest.id !== groupId || !Number.isInteger(latest.revision) || (latest.revision ?? 0) < 1) {
      throw new Error(uiText('读取的策略组版本无效，草稿已保留，请重试。', 'The returned group revision is invalid. Your draft is preserved; retry.'))
    }
    if (!sheetOpen.value || activeGroup.value?.id !== groupId) return
    conflictData.value = null
    cycleData.value = null
    sheetServerError.value = null
    const normalized = { ...latest, sources: normalizeGroupSources(latest) }
    groups.value = groups.value.map(group => group.id === groupId ? normalized : group)
    allTopologyGroups.value = allTopologyGroups.value.map(group => group.id === groupId ? normalized : group)
    activeGroup.value = normalized
  } catch (err) {
    if (sheetOpen.value && activeGroup.value?.id === groupId) {
      sheetServerError.value = displayText(err instanceof Error ? err.message : uiText('重新读取策略组失败，草稿已保留。', 'Failed to reload the group. Your draft is preserved.'))
    }
  } finally {
    reloadingGroup.value = false
  }
}

async function handleSaveGroup(data: {
  name: string
  type: GroupType
  position?: number
  emptyFallbackPass: boolean
  inheritGlobalFilter?: boolean
  urltest_interval?: number
  urltest_tolerance?: number
  sources: MemberSource[]
  expectedRevision?: number
}) {
  conflictData.value = null
  cycleData.value = null
  sheetServerError.value = null
  try {
    if (activeGroup.value) {
      const updated = await updateGroup(activeGroup.value.id, {
        name: data.name,
        group_type: data.type,
        position: data.position,
        inherit_global_filter: data.inheritGlobalFilter,
        ...(data.type === 'urltest'
          ? {
              urltest_interval: data.urltest_interval,
              urltest_tolerance: data.urltest_tolerance,
            }
          : {}),
        expected_revision: data.expectedRevision ?? activeGroup.value.revision,
        sources: data.sources,
      })
      activeGroup.value = updated
      selectedGroupId.value = updated.id
    } else {
      const created = await createGroup({
        name: data.name,
        group_type: data.type,
        position: data.position,
        inherit_global_filter: data.inheritGlobalFilter,
        ...(data.type === 'urltest'
          ? {
              urltest_interval: data.urltest_interval,
              urltest_tolerance: data.urltest_tolerance,
            }
          : {}),
        sources: data.sources,
      })
      activeGroup.value = created
      selectedGroupId.value = created.id
    }
    sheetOpen.value = false
  } catch (err: any) {
    if (err?.status === 409 || err?.code === 'revision_conflict') {
      const rawRevision = err.details?.current_revision ?? err.current_revision
      const revision = typeof rawRevision === 'number' && Number.isInteger(rawRevision) && rawRevision > 0 ? rawRevision : null
      conflictData.value = {
        currentRevision: revision,
        message: displayText(err.message || '策略组版本冲突，服务端已更新。'),
      }
    } else if (err?.status === 422 && ((err.details as any)?.cycle_path || err?.code === 'cycle_detected')) {
      cycleData.value = {
        cyclePath: (err.details as any)?.cycle_path ?? err.cycle_path ?? [],
        message: displayText(err.message || '检测到循环依赖环路'),
      }
    } else {
      sheetServerError.value = displayText(err instanceof Error ? err.message : '保存策略组失败')
    }
  }
}

const { items: nodeItems, load: loadNodes } = useNodes()
const confirmDeleteGroupOpen = ref(false)
const pendingDeleteGroupId = ref<string | null>(null)
const deletingGroup = ref(false)

async function handleMoveUp(grp: PolicyGroup) {
  await moveGroup(grp.id, 'up')
}

async function handleMoveDown(grp: PolicyGroup) {
  await moveGroup(grp.id, 'down')
}

function handleDeleteGroup(id: string) {
  pendingDeleteGroupId.value = id
  confirmDeleteGroupOpen.value = true
}

async function handleConfirmDeleteGroup() {
  if (!pendingDeleteGroupId.value) return
  deletingGroup.value = true
  try {
    await deleteGroup(pendingDeleteGroupId.value)
    confirmDeleteGroupOpen.value = false
    pendingDeleteGroupId.value = null
  } finally {
    deletingGroup.value = false
  }
}

onMounted(() => {
  void reload()
  loadNodes()
})

onUnmounted(() => {
  abortValidation()
})
</script>

<template>
  <section class="csp-workspace space-y-4" aria-labelledby="policy-title">
    <h2 id="policy-title" class="sr-only">{{ t('policy.title') }}</h2>

    <!-- Header with PageToolbar & Main Actions -->
    <PageToolbar :title="t('policy.title')">
      <template #actions>
        <button type="button" class="csp-btn-subtle btn btn-sm h-8 min-h-8" :disabled="loading || saving" data-testid="policy-reload-list" @click="loadGroups()">{{ uiText('刷新列表', 'Reload list') }}</button>
        <a
          href="#/rules"
          data-testid="rules-nav-link"
          class="csp-btn-subtle btn btn-sm h-8 min-h-8 gap-1.5"
        >
          <ArrowPathIcon class="w-3.5 h-3.5 text-primary" />
          {{ t('policy.routingRulesTab') }}
        </a>

        <button
          type="button"
          data-testid="global-filter-btn"
          class="csp-btn-subtle btn btn-sm h-8 min-h-8 gap-1.5"
          @click="openGlobalFilterModal"
        >
          <GlobeAltIcon class="w-3.5 h-3.5 text-primary" />
          {{ t('policy.globalFilter') }}
          <span
            v-if="globalFilter?.spec?.conditions && globalFilter.spec.conditions.length > 0"
            class="badge badge-primary badge-xs tabular-nums"
          >
            {{ globalFilter.spec.conditions.length }}
          </span>
        </button>

        <button
          type="button"
          data-testid="manual-validate-btn"
          class="csp-btn-subtle btn btn-sm h-8 min-h-8 gap-1.5"
          :class="{ loading: validating }"
          :disabled="validating || saving"
          @click="validateGraph"
        >
          <CheckBadgeIcon class="w-3.5 h-3.5 text-success" />
          {{ t('policy.manualValidate') }}
        </button>

        <button
          type="button"
          data-testid="add-group-btn"
          class="btn btn-primary btn-sm h-8 min-h-8 gap-1.5"
          @click="openCreateGroup"
        >
          <PlusIcon class="w-3.5 h-3.5" />
          {{ t('policy.addGroup') }}
        </button>
      </template>
    </PageToolbar>

    <!-- Error Alert / Degraded State Card -->
    <ErrorStateCard
      v-if="error"
      :error="displayText(error)"
      :retrying="loading"
      @retry="reload"
    />

    <!-- Single Unified Validation Status Region (never stacks stale + incomplete + result alerts) -->
    <div data-testid="validation-status-region" class="space-y-2">
      <!-- Priority 1: Incomplete validation (request error / timeout / network failure) -->
      <div
        v-if="validationState === 'incomplete'"
        role="alert"
        aria-live="polite"
        class="p-3.5 rounded-xl border border-error/30 bg-error/10 text-error text-xs flex items-center justify-between gap-3"
      >
        <div class="flex items-center gap-2 min-w-0">
          <ExclamationTriangleIcon class="w-5 h-5 shrink-0" />
          <div class="min-w-0">
            <span class="font-bold">{{ t('policy.validationIncomplete') }}</span>
            <p class="opacity-80 mt-0.5 whitespace-pre-wrap break-words [overflow-wrap:anywhere]">
              {{ displayText(validationError) || uiText('校验服务请求失败 (网络/服务异常)，非策略无效，请点击右侧重试', 'Validation request failed (network/service error), draft is not invalid. Please retry.') }}
            </p>
          </div>
        </div>
        <button
          type="button"
          class="btn btn-error btn-xs shrink-0"
          :disabled="validating"
          @click="validateGraph"
        >
          {{ t('policy.retryValidate') }}
        </button>
      </div>

      <!-- Priority 2: Stale validation notification (when not validating and not incomplete) -->
      <div
        v-else-if="validationStale && validationState !== 'validating'"
        class="p-2.5 rounded-lg border border-warning/30 bg-warning/10 text-warning text-xs flex items-center justify-between"
      >
        <div class="flex items-center gap-2">
          <ArrowPathIcon class="w-4 h-4 animate-spin shrink-0" />
          <span>{{ t('policy.validationStaleNotice') }}</span>
        </div>
        <button
          type="button"
          class="btn btn-warning btn-xs btn-outline shrink-0"
          :disabled="validating"
          @click="validateGraph"
        >
          {{ uiText('重新校验', 'Re-validate') }}
        </button>
      </div>

      <!-- Priority 3: Currently validating -->
      <div
        v-else-if="validationState === 'validating'"
        class="p-2.5 rounded-lg border border-info/30 bg-info/10 text-info text-xs flex items-center gap-2"
      >
        <ArrowPathIcon class="w-4 h-4 animate-spin shrink-0" />
        <span>{{ uiText('正在校验策略拓扑与分流规则...', 'Validating policy topology and routing rules...') }}</span>
      </div>

      <!-- Priority 4: Clean validation result banner (when not stale and not incomplete) -->
      <Transition
        enter-active-class="transition-all duration-200 ease-out"
        enter-from-class="opacity-0 -translate-y-2"
        enter-to-class="opacity-100 translate-y-0"
      >
        <div
          v-if="validationResult"
          class="p-4 rounded-xl border text-sm flex items-start justify-between gap-3"
          :class="validationResult.valid ? (hasWarningOrErrorIssues ? 'bg-warning/10 border-warning/30 text-warning' : 'bg-success/10 border-success/30 text-success') : 'bg-error/10 border-error/30 text-error'"
        >
          <div class="flex items-start gap-2.5 min-w-0">
            <CheckBadgeIcon v-if="validationResult.valid && !hasWarningOrErrorIssues" class="w-5 h-5 shrink-0 mt-0.5" />
            <ExclamationTriangleIcon v-else class="w-5 h-5 shrink-0 mt-0.5" />
            <div class="min-w-0 space-y-1">
              <h4 class="font-bold">
                {{ validationResult.valid ? (hasWarningOrErrorIssues ? uiText('拓扑校验通过（存在配置警告）', 'Topology validation passed with configuration warnings') : uiText('拓扑与分流校验通过', 'Topology and routing validation passed')) : uiText('拓扑与分流校验存在阻断问题', 'Topology and routing validation found blocking issues') }}
              </h4>
              <p v-if="validationResult.valid && !hasWarningOrErrorIssues" class="text-xs opacity-90 mt-0.5">
                {{ t('policy.validationSuccess') }}
              </p>
              <div v-else-if="validationResult.issues && validationResult.issues.length > 0" class="space-y-1.5 mt-1.5">
                <div
                  v-for="(iss, idx) in validationResult.issues"
                  :key="idx"
                  class="text-xs flex flex-wrap items-center gap-1.5 p-1.5 rounded bg-base-100/60 border border-base-300/40"
                >
                  <span
                    class="badge badge-xs font-bold"
                    :class="iss.severity === 'error' ? 'badge-error' : 'badge-warning'"
                  >
                    {{ iss.severity === 'error' ? uiText('错误', 'Error') : uiText('警告', 'Warning') }}
                  </span>
                  <span v-if="iss.position !== undefined" class="badge badge-ghost badge-xs font-mono">
                    #{{ iss.position + 1 }}
                  </span>
                  <span v-if="iss.type" class="badge badge-outline badge-xs font-mono">
                    {{ iss.type }}
                  </span>
                  <span v-if="iss.target_group_name" class="badge badge-neutral badge-xs">
                    {{ displayText(iss.target_group_name) }}
                  </span>
                  <span class="opacity-90">{{ displayText(iss.message) }}</span>
                </div>
              </div>
              <ul v-else class="mt-1 text-xs list-disc list-inside space-y-0.5 font-mono">
                <li v-for="(err, idx) in validationResult.errors" :key="idx">{{ displayText(err) }}</li>
              </ul>
            </div>
          </div>
          <button
            type="button"
            class="btn btn-ghost btn-xs btn-circle"
            :aria-label="uiText('关闭校验结果', 'Dismiss validation result')"
            @click="validationResult = null"
          >
            ✕
          </button>
        </div>
      </Transition>
    </div>

    <!-- Group & Routing Rule Target Capability Boundary (On-Demand Accessible Details, not a permanent giant banner) -->
    <details
      data-testid="policy-capability-boundary"
      class="collapse collapse-arrow rounded-lg border border-[var(--csp-border)] bg-[var(--csp-surface-muted)] text-xs min-w-0 w-full"
    >
      <summary class="collapse-title text-xs font-medium py-2 pl-3.5 pr-9 min-h-0 flex flex-wrap items-center justify-between gap-2 cursor-pointer select-none">
        <span>{{ uiText('客户端兼容性', 'Client compatibility') }}</span>
        <span class="text-[var(--csp-text-muted)] ml-2">{{ uiText('Mihomo 支持完整配置', 'Mihomo supports the complete configuration') }}</span>
      </summary>
      <div class="collapse-content space-y-2.5 pt-2">
        <div class="grid grid-cols-1 md:grid-cols-2 gap-2 text-[11px] font-mono">
          <div class="p-2.5 rounded-md bg-[var(--csp-surface)] border border-[var(--csp-border)] space-y-1">
            <span class="font-sans font-semibold opacity-75 block">策略组类型支持目标</span>
            <div
              v-for="gt in ALL_GROUP_TYPES"
              :key="gt.type"
              class="flex flex-wrap items-center justify-between gap-1"
            >
              <span class="text-primary font-semibold">{{ gt.label }}</span>
              <span class="opacity-80">{{ gt.supportedTargets.join(', ') }}</span>
            </div>
          </div>
          <div class="p-2.5 rounded-md bg-[var(--csp-surface)] border border-[var(--csp-border)] space-y-1">
            <span class="font-sans font-semibold opacity-75 block">分流规则子集支持目标</span>
            <div
              v-for="band in MODERN_RULE_CAPABILITY_MATRIX"
              :key="band.category"
              class="leading-snug"
            >
              <span class="font-sans opacity-75 mr-1">{{ band.category }}：</span>
              <span class="text-secondary font-semibold">{{ band.ruleKinds.join(', ') }}</span> →
              <span class="opacity-80">{{ band.supportedTargets.join(', ') }}</span>
            </div>
          </div>
        </div>
      </div>
    </details>

    <!-- Topology Error Alert Banner with In-Place Retry -->
    <div
      v-if="topologyStatus === 'error' || retryingTopology"
      data-testid="topology-error-banner"
      class="alert alert-warning shadow-sm flex items-center justify-between"
    >
      <div class="flex items-center gap-2 min-w-0">
        <ExclamationTriangleIcon class="w-5 h-5 text-warning shrink-0" />
        <span class="min-w-0 text-xs whitespace-pre-wrap break-words [overflow-wrap:anywhere]">
          {{ displayText(topologyError) || '全量策略组拓扑加载失败' }}
          {{ isTopologyStale ? '（当前显示为过期拓扑缓存，请重试以恢复组引用修改与保存）' : '（拓扑未就绪，禁止保存策略组来源）' }}
        </span>
      </div>
      <button
        type="button"
        data-testid="topology-retry-btn"
        class="btn btn-warning btn-xs shrink-0 gap-1"
        :disabled="retryingTopology"
        @click="handleRetryTopology"
      >
        <ArrowPathIcon class="w-3.5 h-3.5" :class="{ 'animate-spin': retryingTopology }" />
        <span>{{ retryingTopology ? '重试中...' : '重试' }}</span>
      </button>
    </div>

    <!-- Policy Groups View -->
    <div class="space-y-4">
      <!-- Search & Pagination Controls Bar -->
      <div
        data-testid="policy-groups-toolbar"
        class="csp-control-surface flex flex-col sm:flex-row items-stretch sm:items-center justify-between gap-2.5 p-2.5 sm:px-3"
      >
        <div class="relative flex-1 max-w-xs sm:max-w-sm">
          <input
            :value="groupSearchInput"
            data-testid="policy-group-search-input"
            type="search"
            :placeholder="uiText('搜索策略组名称或类型', 'Find groups by name or type')"
            :aria-label="uiText('搜索策略组', 'Search groups')"
            class="input input-sm h-8 w-full pl-8 font-mono text-xs"
            @input="onGroupSearchInput"
          />
          <MagnifyingGlassIcon class="w-4 h-4 opacity-50 absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
        </div>

        <div class="flex items-center justify-between sm:justify-end gap-2.5 text-xs font-mono tabular-nums text-[var(--csp-text-muted)]">
          <span>{{ page }} / {{ Math.max(1, Math.ceil(totalGroups / pageSize)) }} · {{ totalGroups }} {{ uiText('组', 'groups') }}</span>
          <div class="flex items-center gap-1">
            <button
              type="button"
              data-testid="policy-prev-page-btn"
              class="csp-btn-subtle btn btn-xs h-7 min-h-7 px-2"
              :disabled="loading || page <= 1"
              @click="handlePrevPage"
            >
              {{ uiText('上一页', 'Previous') }}
            </button>
            <button
              type="button"
              data-testid="policy-next-page-btn"
              class="csp-btn-subtle btn btn-xs h-7 min-h-7 px-2"
              :disabled="loading || page * pageSize >= totalGroups"
              @click="handleNextPage"
            >
              {{ uiText('下一页', 'Next') }}
            </button>
          </div>
        </div>
      </div>

      <div v-if="loading && !lastSyncedAt" class="space-y-2">
        <div v-for="i in 6" :key="i" class="skeleton h-28 rounded-lg" />
      </div>

      <div
        v-else-if="lastSyncedAt && groups.length === 0 && !error"
        class="rounded-xl border border-dashed border-[var(--csp-border-strong)] p-10 text-center"
        data-testid="empty-state"
      >
        <Squares2X2Icon class="w-10 h-10 mx-auto opacity-40 text-primary" />
        <p class="mt-3 font-semibold text-base">{{ t('policy.emptyTitle') }}</p>
        <p class="mt-1 text-sm opacity-60">
          {{ t('policy.emptyDesc') }}
        </p>
        <button
          type="button"
          class="btn btn-primary btn-sm mt-4 gap-2"
          @click="openCreateGroup"
        >
          <PlusIcon class="w-4 h-4" />
          {{ t('policy.createGroup') }}
        </button>
      </div>

      <div v-else-if="groups.length" class="csp-data-surface" data-testid="policy-group-ledger" :aria-busy="loading">
        <GroupCard
          v-for="(grp, idx) in groups"
          :key="grp.id"
          :group="grp"
          :available-groups="allTopologyGroups"
          :available-nodes="nodeItems"
          :selected="selectedGroupId === grp.id"
          :can-move-up="idx > 0"
          :can-move-down="idx < groups.length - 1"
          @select="selectGroup"
          @edit="openEditGroup"
          @delete="handleDeleteGroup"
          @manage-edges="openManageEdges"
          @move-up="handleMoveUp"
          @move-down="handleMoveDown"
        />
      </div>
    </div>

    <!-- Global Filter Modal Dialog -->
    <ModalDialog
      :model-value="globalFilterModalOpen"
      :title="t('policy.globalFilter')"
      @update:model-value="closeGlobalFilterModal"
    >
      <GlobalNodeFilterSettings v-if="globalFilterModalOpen" ref="globalFilterEditor" @saved="globalFilterSaved" />
      <template #footer>
        <button type="button" class="btn btn-ghost btn-sm" :disabled="globalFilterEditor?.busy" @click="closeGlobalFilterModal">{{ t('common.close') }}</button>
      </template>
    </ModalDialog>

    <!-- Policy Group / Edges Bottom Sheet -->
    <PolicyEditorSheet
      :open="sheetOpen"
      :group="activeGroup"
      :all-groups="allTopologyGroups"
      :available-nodes="nodeItems"
      :mode="sheetMode"
      :saving="saving"
      :reloading="reloadingGroup"
      :conflict-error="conflictData"
      :cycle-error="cycleData"
      :server-error="sheetServerError"
      :topology-status="topologyStatus"
      :topology-error="topologyError"
      :is-topology-stale="isTopologyStale"
      @retry-topology="loadAllTopologyGroups(true)"
      @close="handleSheetClose"
      @save-group="handleSaveGroup"
      @reload-group="handleReloadGroup"
      @clear-conflict="conflictData = null"
    />

    <!-- Confirm Delete Policy Group Modal -->
    <ConfirmModal
      v-model="confirmDeleteGroupOpen"
      title="确认删除策略组"
      message="确定要删除此策略组吗？关联的有向拓扑边和路由引用将一并移除。"
      confirm-text="删除策略组"
      cancel-text="取消"
      tone="danger"
      :loading="deletingGroup"
      @confirm="handleConfirmDeleteGroup"
    />
  </section>
</template>
