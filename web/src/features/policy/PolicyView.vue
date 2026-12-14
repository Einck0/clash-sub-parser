<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import {
  ArrowPathIcon, ArrowUpRightIcon, CheckBadgeIcon, ChevronLeftIcon, ChevronRightIcon,
  ExclamationTriangleIcon, FunnelIcon, MagnifyingGlassIcon, PlusIcon, XMarkIcon,
} from '@heroicons/vue/24/outline'
import { api } from '../../api/client'
import { usePolicy } from './usePolicy'
import { ALL_GROUP_TYPES, MODERN_RULE_CAPABILITY_MATRIX, groupTypeLabel, normalizeGroupSources,
  type MemberSource, type GroupType, type PolicyGroup } from './policyTypes'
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
import { displayName, displayText } from '../../utils/displayNames'

const {
  groups, lastSyncedAt, globalFilter, loading, loadingGlobalFilter, saving, validating, error,
  validationResult, validationState, validationStale, validationError,
  page, pageSize, searchQuery, totalGroups, allTopologyGroups, topologyStatus, topologyError,
  isTopologyStale, groupWriteSyncPending, groupWriteSyncNotice, loadGroups, loadAllTopologyGroups, reload, createGroup, updateGroup,
  moveGroup, deleteGroup, validateGraph, orderReadRequired, orderWarning, orderFailure, retryOrderRead,
} = usePolicy()
const { items: nodeItems, load: loadNodes } = useNodes()
const groupNames = computed(() => new Map(allTopologyGroups.value.map(group => [group.id, group.name])))
const nodeNames = computed(() => new Map(nodeItems.value.map(node => [node.logicalId, node.displayName])))
const query = ref('')
const pages = computed(() => Math.max(1, Math.ceil(totalGroups.value / pageSize.value)))
const canReorder = computed(() => !query.value.trim() && !searchQuery.value.trim() && !error.value)
const writesLocked = computed(() => saving.value || orderReadRequired.value || groupWriteSyncPending.value)
const syncingGroups = computed(() => loading.value || loadingGlobalFilter.value || topologyStatus.value === 'loading' || validating.value)
let searchTimer: ReturnType<typeof setTimeout> | undefined
function search() {
  clearTimeout(searchTimer)
  searchTimer = setTimeout(() => loadGroups(1, pageSize.value, query.value), 300)
}
function refreshList(clear = false) {
  clearTimeout(searchTimer)
  if (orderReadRequired.value) return retryOrderRead()
  if (clear) query.value = ''
  return loadGroups(clear || query.value !== searchQuery.value ? 1 : page.value, pageSize.value, query.value)
}
async function retry() {
  clearTimeout(searchTimer)
  if (query.value !== searchQuery.value && !await refreshList()) return
  await reload()
}
const globalFilterModalOpen = ref(false)
const globalFilterEditor = ref<{ dirty: boolean; busy: boolean } | null>(null)
function closeGlobalFilterModal() {
  if (globalFilterEditor.value?.busy) return
  if (globalFilterEditor.value?.dirty && !window.confirm(uiText('放弃未保存的全局筛选修改？', 'Discard unsaved global filter changes?'))) return
  globalFilterModalOpen.value = false
}
async function globalFilterSaved() {
  globalFilterModalOpen.value = false
  await reload()
}

const sheetOpen = ref(false)
const sheetMode = ref<'group' | 'edges'>('group')
const activeGroup = ref<PolicyGroup | null>(null)
const conflictData = ref<{ currentRevision: number | null; message: string } | null>(null)
const cycleData = ref<{ cyclePath: string[]; message: string } | null>(null)
const sheetServerError = ref<string | null>(null)
const reloadingGroup = ref(false)
function clearErrors() {
  conflictData.value = null
  cycleData.value = null
  sheetServerError.value = null
}
function openEditor(group: PolicyGroup | null, mode: 'group' | 'edges' = 'group') {
  if (writesLocked.value) return
  clearErrors()
  activeGroup.value = group
  sheetMode.value = mode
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
    clearErrors()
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
  name: string; type: GroupType; position?: number; inheritGlobalFilter: boolean
  urltest_interval?: number; urltest_tolerance?: number; sources: MemberSource[]; expectedRevision?: number
}) {
  if (writesLocked.value || reloadingGroup.value) return
  clearErrors()
  const payload = {
    name: data.name, group_type: data.type, position: data.position,
    inherit_global_filter: data.inheritGlobalFilter, sources: data.sources,
    ...(data.type === 'urltest' ? { urltest_interval: data.urltest_interval, urltest_tolerance: data.urltest_tolerance } : {}),
  }
  try {
    const group = activeGroup.value
    if (group) await updateGroup(group.id, { ...payload, expected_revision: data.expectedRevision ?? group.revision })
    else await createGroup(payload)
    sheetOpen.value = false
  } catch (err: any) {
    if (err?.status === 409 || err?.code === 'revision_conflict') {
      const revision = err.details?.current_revision ?? err.current_revision
      conflictData.value = {
        currentRevision: Number.isInteger(revision) && revision > 0 ? revision : null,
        message: displayText(err.message || uiText('策略组版本冲突，服务端已更新。', 'The group changed on the server.')),
      }
    } else if (err?.status === 422 && (err.details?.cycle_path || err.code === 'cycle_detected')) {
      cycleData.value = { cyclePath: err.details?.cycle_path ?? err.cycle_path ?? [], message: displayText(err.message || uiText('检测到循环依赖', 'Circular dependency detected')) }
    } else sheetServerError.value = displayText(err instanceof Error ? err.message : uiText('保存策略组失败', 'Group save failed'))
  }
}

const pendingDelete = ref<PolicyGroup | null>(null)
const deleteError = ref('')
function confirmDelete(group: PolicyGroup) {
  if (writesLocked.value) return
  deleteError.value = ''
  pendingDelete.value = group
}
async function removeGroup() {
  if (!pendingDelete.value || writesLocked.value) return
  deleteError.value = ''
  try {
    await deleteGroup(pendingDelete.value.id)
    pendingDelete.value = null
    if (!error.value && page.value > pages.value) await loadGroups(pages.value)
  } catch (err) {
    deleteError.value = displayText(err instanceof Error ? err.message : t('common.error'))
  }
}
onMounted(() => {
  void reload()
  void loadNodes()
})
onUnmounted(() => clearTimeout(searchTimer))
</script>

<template>
  <section class="csp-workspace space-y-5 [overflow-wrap:anywhere]" aria-labelledby="policy-title">
    <h2 id="policy-title" class="sr-only">{{ t('policy.title') }}</h2>
    <PageToolbar :title="t('policy.title')">
      <template #actions>
        <a href="#/rules" class="btn btn-sm btn-ghost" data-testid="rules-nav-link">{{ t('policy.routingRulesTab') }}<ArrowUpRightIcon class="size-4" /></a>
        <button type="button" class="btn btn-sm csp-btn-subtle" data-testid="global-filter-btn" :disabled="saving" @click="globalFilterModalOpen = true">
          <FunnelIcon class="size-4" />{{ t('policy.globalFilter') }}<span v-if="globalFilter?.spec?.conditions?.length" class="tabular-nums">{{ globalFilter.spec.conditions.length }}</span>
        </button>
        <button type="button" class="btn btn-primary btn-sm" data-testid="add-group-btn" :disabled="writesLocked" @click="openEditor(null)"><PlusIcon class="size-4" />{{ t('policy.addGroup') }}</button>
      </template>
      <div class="flex flex-wrap w-full items-center min-w-0 gap-2" data-testid="policy-groups-toolbar">
        <div class="relative min-w-0 flex-[1_1_15rem] sm:max-w-sm">
          <MagnifyingGlassIcon class="size-4 absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none z-1 text-[var(--csp-text-muted)]" />
          <input v-model="query" data-testid="policy-group-search-input" type="search" :disabled="writesLocked" :placeholder="uiText('搜索策略组名称或类型', 'Find groups by name or type')" :aria-label="uiText('搜索策略组', 'Search groups')" class="input input-sm w-full pl-9" @input="search" @keydown.enter.prevent="refreshList()" />
        </div>
        <button type="button" class="btn btn-sm btn-square btn-ghost" :title="uiText('刷新列表', 'Reload list')" :aria-label="uiText('刷新列表', 'Reload list')" data-testid="policy-reload-list" :disabled="loading || saving" @click="refreshList()"><ArrowPathIcon class="size-4" :class="{ 'animate-spin': loading }" /></button>
        <button type="button" class="btn btn-sm csp-btn-subtle" data-testid="manual-validate-btn" :disabled="validating || loading || saving" @click="validateGraph()"><CheckBadgeIcon class="size-4" />{{ t('policy.manualValidate') }}</button>
        <div v-if="lastSyncedAt" class="flex items-center gap-2 text-[13px] text-[var(--csp-text-muted)] ml-auto tabular-nums">
          <span role="status">{{ totalGroups }} {{ uiText('组', 'groups') }}</span>
          <template v-if="pages > 1 && !orderReadRequired">
            <button type="button" class="btn btn-square btn-sm btn-ghost" data-testid="policy-prev-page-btn" :disabled="page <= 1 || saving || loading || query !== searchQuery" :title="uiText('上一页', 'Previous')" :aria-label="uiText('上一页', 'Previous')" @click="loadGroups(page - 1)"><ChevronLeftIcon class="size-4" /></button>
            {{ page }} / {{ pages }}
            <button type="button" class="btn btn-square btn-sm btn-ghost" data-testid="policy-next-page-btn" :disabled="page >= pages || saving || loading || query !== searchQuery" :title="uiText('下一页', 'Next')" :aria-label="uiText('下一页', 'Next')" @click="loadGroups(page + 1)"><ChevronRightIcon class="size-4" /></button>
          </template>
        </div>
      </div>
    </PageToolbar>

    <ErrorStateCard v-if="error && !groupWriteSyncPending && !sheetOpen && !pendingDelete" :error="displayText(error)" :retrying="loading" @retry="retry" />
    <div v-if="groupWriteSyncNotice" role="alert" data-testid="group-write-sync-notice" class="csp-control-surface flex flex-wrap items-center gap-3 text-sm">
      <ExclamationTriangleIcon class="size-5 shrink-0 text-warning" />
      <p class="min-w-0 flex-1 basis-48">{{ groupWriteSyncNotice }}</p>
      <button type="button" class="btn btn-sm csp-btn-subtle" data-testid="group-write-sync-retry" :disabled="syncingGroups" @click="retry">
        <ArrowPathIcon class="size-4" :class="{ 'animate-spin': syncingGroups }" />{{ uiText('重新读取', 'Retry read') }}
      </button>
    </div>
    <div v-if="orderWarning" role="alert" data-testid="group-order-warning" class="csp-control-surface flex flex-wrap items-center gap-3 text-sm">
      <ExclamationTriangleIcon class="size-5 shrink-0 text-warning" />
      <div class="min-w-0 flex-1 basis-48 space-y-1">
        <p class="font-medium">{{ uiText('排序修改可能仅部分生效。', 'The order change may have applied only partially.') }}</p>
        <p v-if="orderReadRequired">{{ saving ? uiText('正在核对排序和版本…', 'Checking order and revisions…') : uiText('无法确认最新排序和版本，已暂停策略组修改。', 'Order and revisions could not be verified. Group changes are paused.') }}</p>
        <p v-else>{{ uiText('已读取服务端当前排序和版本，请核对结果。', 'Current order and revisions were reloaded. Check the resulting order.') }}</p>
        <p v-if="orderFailure" class="text-xs">{{ orderFailure }}</p>
        <p v-if="orderReadRequired && topologyError" class="text-xs">{{ displayText(topologyError) }}</p>
      </div>
      <button v-if="orderReadRequired" type="button" class="btn btn-sm csp-btn-subtle" data-testid="group-order-retry" :disabled="saving" @click="retryOrderRead()">
        <ArrowPathIcon class="size-4" :class="{ 'animate-spin': saving }" />{{ uiText('重新读取排序', 'Reload order') }}
      </button>
      <button v-else type="button" class="btn btn-sm btn-square btn-ghost" :aria-label="t('common.close')" :title="t('common.close')" @click="orderWarning = false"><XMarkIcon class="size-4" /></button>
    </div>
    <div v-if="topologyStatus === 'error' && !orderReadRequired && !groupWriteSyncPending" data-testid="topology-error-banner" role="alert" class="flex flex-wrap items-center justify-between gap-2 text-sm">
      <p class="min-w-0 flex-1 basis-48">{{ displayText(topologyError) }} {{ isTopologyStale ? uiText('拓扑缓存已过期。', 'Topology cache is stale.') : uiText('拓扑未就绪，无法保存。', 'Cannot save until topology is ready.') }}</p>
      <button type="button" class="btn btn-sm csp-btn-subtle" data-testid="topology-retry-btn" @click="loadAllTopologyGroups(true)">{{ t('common.retry') }}</button>
    </div>
    <div data-testid="validation-status-region" aria-live="polite" class="text-[13px] space-y-2">
      <p v-if="validating" class="text-[var(--csp-text-muted)]">{{ t('policy.validating') }}</p>
      <div v-else-if="validationState === 'incomplete' && !loading && !error && topologyStatus === 'ready'" role="alert" class="flex flex-wrap gap-2 items-center">
        <ExclamationTriangleIcon class="size-4 text-warning" />{{ t('policy.validationIncomplete') }} {{ displayText(validationError) }}
        <button type="button" class="btn btn-sm csp-btn-subtle" :disabled="saving" @click="validateGraph()">{{ t('policy.retryValidate') }}</button>
      </div>
      <p v-else-if="validationStale && !loading && !saving && validationResult">{{ t('policy.validationStaleNotice') }}</p>
      <template v-else-if="validationResult && !validationStale">
        <div class="flex gap-2 items-center">
          <CheckBadgeIcon v-if="validationState === 'success'" class="size-5 text-success shrink-0" />
          <ExclamationTriangleIcon v-else class="size-5 shrink-0" :class="validationResult.valid ? 'text-warning' : 'text-error'" />
          <span>{{ validationResult.valid ? (validationState === 'warning' ? uiText('拓扑校验通过（存在配置警告）', 'Topology validation passed with configuration warnings') : uiText('拓扑与分流校验通过', 'Topology and routing validation passed')) : uiText('拓扑与分流校验存在阻断问题', 'Topology and routing validation found blocking issues') }}</span>
          <button type="button" class="btn btn-sm btn-square btn-ghost ml-auto" :aria-label="uiText('关闭校验结果', 'Dismiss validation result')" :title="uiText('关闭校验结果', 'Dismiss validation result')" @click="validationResult = null"><XMarkIcon class="size-4" /></button>
        </div>
        <ul v-if="validationResult.issues?.length" class="space-y-2 pl-7 max-h-48 overflow-auto">
          <li v-for="(issue, index) in validationResult.issues" :key="index">
            <span class="font-medium">{{ issue.severity === 'error' ? uiText('错误', 'Error') : uiText('警告', 'Warning') }}</span>
            <span v-if="issue.position != null"> #{{ issue.position + 1 }}</span> {{ issue.type }} {{ displayText(issue.target_group_name || '') }} · {{ displayText(issue.message) }}
          </li>
        </ul>
        <ul v-else><li v-for="(message, index) in validationResult.errors" :key="index">{{ displayText(message) }}</li></ul>
      </template>
    </div>

    <div v-if="loading && !lastSyncedAt" class="space-y-2">
      <div v-for="i in 5" :key="i" class="skeleton h-16 rounded-lg" />
    </div>
    <div v-else-if="groups.length" class="csp-data-surface" data-testid="policy-group-ledger" :aria-busy="loading || saving">
      <GroupCard v-for="(grp, idx) in groups" :key="grp.id" :group="grp" :group-names="groupNames" :node-names="nodeNames"
        :selected="sheetOpen && activeGroup?.id === grp.id" :busy="loading || writesLocked"
        :can-move-up="canReorder && idx > 0" :can-move-down="canReorder && idx < groups.length - 1"
        @select="openEditor($event)" @manage-edges="openEditor($event, 'edges')" @delete="confirmDelete(grp)" @move="moveGroup" />
    </div>
    <div v-else-if="lastSyncedAt && !error" data-testid="empty-state" class="csp-empty space-y-3">
      <template v-if="searchQuery.trim()">
        <p>{{ uiText('找不到匹配的策略组。', 'No matching policy groups.') }}</p>
        <button type="button" class="btn btn-sm csp-btn-subtle" data-testid="policy-clear-search" @click="refreshList(true)">{{ uiText('清除搜索', 'Clear search') }}</button>
      </template>
      <template v-else>
        <p>{{ t('policy.emptyTitle') }}</p>
        <button type="button" class="btn btn-sm csp-btn-subtle" :disabled="writesLocked" @click="openEditor(null)">{{ t('policy.createGroup') }}</button>
      </template>
    </div>

    <details data-testid="policy-capability-boundary" class="text-[13px] text-[var(--csp-text-muted)]">
      <summary class="cursor-pointer py-2">{{ uiText('客户端兼容性', 'Client compatibility') }}</summary>
      <div class="grid gap-4 md:grid-cols-2 py-2">
        <div><p v-for="gt in ALL_GROUP_TYPES" :key="gt.type">{{ groupTypeLabel(gt.type) }} → {{ gt.supportedTargets.join(', ') }}</p></div>
        <div><p v-for="band in MODERN_RULE_CAPABILITY_MATRIX" :key="band.category"><code>{{ band.ruleKinds.join(', ') }}</code> → {{ band.supportedTargets.join(', ') }}</p></div>
      </div>
    </details>

    <ModalDialog :model-value="globalFilterModalOpen" :title="t('policy.globalFilter')" @update:model-value="closeGlobalFilterModal">
      <GlobalNodeFilterSettings v-if="globalFilterModalOpen" ref="globalFilterEditor" @saved="globalFilterSaved" />
      <template #footer>
        <button type="button" class="btn btn-ghost btn-sm" :disabled="globalFilterEditor?.busy" @click="closeGlobalFilterModal">{{ t('common.close') }}</button>
      </template>
    </ModalDialog>
    <PolicyEditorSheet :open="sheetOpen" :group="activeGroup" :all-groups="allTopologyGroups" :available-nodes="nodeItems"
      :mode="sheetMode" :saving="saving" :reloading="reloadingGroup" :conflict-error="conflictData" :cycle-error="cycleData"
      :server-error="sheetServerError" :topology-status="topologyStatus" :topology-error="topologyError" :is-topology-stale="isTopologyStale"
      @retry-topology="loadAllTopologyGroups(true)" @close="sheetOpen = false" @save-group="handleSaveGroup"
      @reload-group="handleReloadGroup" @clear-conflict="conflictData = null" />
    <ConfirmModal :model-value="!!pendingDelete" :title="uiText('确认删除策略组', 'Delete policy group')"
      :message="uiText('将删除此策略组及关联引用：', 'Delete this group and associated references: ') + displayName(pendingDelete?.name, uiText('未命名策略组', 'Unnamed group'), pendingDelete?.id)"
      :confirm-text="uiText('删除策略组', 'Delete group')" tone="danger" :loading="saving" @confirm="removeGroup" @cancel="pendingDelete = null">
      <p v-if="deleteError" role="alert" class="text-error text-sm">{{ deleteError }}</p>
    </ConfirmModal>
  </section>
</template>
