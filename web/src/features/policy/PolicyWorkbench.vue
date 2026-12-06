<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ArrowPathIcon, CheckBadgeIcon, ExclamationTriangleIcon, GlobeAltIcon, PlusIcon, Squares2X2Icon } from '@heroicons/vue/24/outline'
import { api } from '../../api/client'
import { usePolicy } from './usePolicy'
import { useNodes } from '../nodes/useNodes'
import type { GroupType, MemberSource, PolicyGroup } from './policyTypes'
import { ALL_GROUP_TYPES, MODERN_RULE_CAPABILITY_MATRIX, normalizeGroupSources } from './policyTypes'
import GroupCard from './GroupCard.vue'
import PolicyEditorSheet from './PolicyEditorSheet.vue'
import GlobalNodeFilterSettings from '../settings/GlobalNodeFilterSettings.vue'
import ConfirmModal from '../../ui/ConfirmModal.vue'
import ModalDialog from '../../ui/ModalDialog.vue'
import ErrorStateCard from '../../ui/ErrorStateCard.vue'
import PageToolbar from '../../ui/PageToolbar.vue'
import { uiText } from '../../locales/redesign'
import { t } from '../../locales'
import { displayText } from '../../utils/displayNames'

const policy = usePolicy()
const { groups, allTopologyGroups, globalFilter, loading, lastSyncedAt, saving, validating, validationResult, validationState, validationStale, validationError, error, page, pageSize, searchQuery, totalGroups, topologyStatus, topologyError, isTopologyStale, reload, loadGroups, loadAllTopologyGroups, validateGraph, abortValidation, createGroup, updateGroup, deleteGroup } = policy
const { items: nodeItems, load: loadNodes } = useNodes()

const query = ref('')
let queryTimer: ReturnType<typeof setTimeout> | null = null
const validationIssues = computed(() => validationResult.value?.issues?.filter(issue => issue.severity === 'warning' || issue.severity === 'error') ?? [])
const validationTone = computed(() => validationState.value === 'incomplete' ? 'danger' : validationIssues.value.length ? 'warning' : 'success')
const topologyReady = computed(() => topologyStatus.value === 'ready' && !isTopologyStale.value)

function search(event: Event) {
  query.value = (event.target as HTMLInputElement).value
  if (queryTimer) clearTimeout(queryTimer)
  queryTimer = setTimeout(() => void loadGroups(1, pageSize.value, query.value), 300)
}
function previousPage() { if (page.value > 1) void loadGroups(page.value - 1, pageSize.value, query.value) }
function nextPage() { if (page.value * pageSize.value < totalGroups.value) void loadGroups(page.value + 1, pageSize.value, query.value) }

const sheetOpen = ref(false)
const sheetMode = ref<'group' | 'edges'>('group')
const activeGroup = ref<PolicyGroup | null>(null)
const selectedGroupId = ref<string | null>(null)
const conflict = ref<{ currentRevision: number | null; message: string } | null>(null)
const cycle = ref<{ cyclePath: string[]; message: string } | null>(null)
const sheetError = ref<string | null>(null)
const reloadingGroup = ref(false)
const deleteOpen = ref(false)
const deleteId = ref<string | null>(null)

function openGroup(group: PolicyGroup, mode: 'group' | 'edges' = 'group') {
  activeGroup.value = group
  selectedGroupId.value = group.id
  sheetMode.value = mode
  conflict.value = null
  cycle.value = null
  sheetError.value = null
  sheetOpen.value = true
}
function createNewGroup() {
  activeGroup.value = null
  selectedGroupId.value = null
  sheetMode.value = 'group'
  conflict.value = null
  cycle.value = null
  sheetError.value = null
  sheetOpen.value = true
}
function closeGroup() {
  sheetOpen.value = false
  selectedGroupId.value = null
  conflict.value = null
  cycle.value = null
  sheetError.value = null
}
async function reloadGroup(id: string) {
  reloadingGroup.value = true
  sheetError.value = null
  try {
    const latest = await api.get<PolicyGroup>(`/api/v1/policies/groups/${encodeURIComponent(id)}`)
    if (latest.id !== id || !Number.isInteger(latest.revision) || (latest.revision ?? 0) < 1) throw new Error(uiText('读取的策略组版本无效，草稿已保留，请重试。', 'The returned group revision is invalid. Your draft is preserved; retry.'))
    const normalized = { ...latest, sources: normalizeGroupSources(latest) }
    groups.value = groups.value.map(group => group.id === id ? normalized : group)
    allTopologyGroups.value = allTopologyGroups.value.map(group => group.id === id ? normalized : group)
    if (sheetOpen.value && activeGroup.value?.id === id) activeGroup.value = normalized
    conflict.value = null
    sheetError.value = null
  } catch (err) {
    sheetError.value = displayText(err instanceof Error ? err.message : uiText('重新读取策略组失败，草稿已保留。', 'Failed to reload the group. Your draft is preserved.'))
  } finally { reloadingGroup.value = false }
}
async function saveGroup(data: { name: string; type: GroupType; position?: number; emptyFallbackPass: boolean; inheritGlobalFilter?: boolean; urltest_interval?: number; urltest_tolerance?: number; sources: MemberSource[]; expectedRevision?: number }) {
  conflict.value = null; cycle.value = null; sheetError.value = null
  try {
    const payload = { name: data.name, group_type: data.type, position: data.position, empty_fallback_pass: data.emptyFallbackPass, inherit_global_filter: data.inheritGlobalFilter, ...(data.type === 'urltest' ? { urltest_interval: data.urltest_interval, urltest_tolerance: data.urltest_tolerance } : {}), expected_revision: data.expectedRevision ?? activeGroup.value?.revision, sources: data.sources }
    const updated = activeGroup.value ? await updateGroup(activeGroup.value.id, payload) : await createGroup(payload)
    activeGroup.value = updated
    selectedGroupId.value = updated.id
    closeGroup()
  } catch (err: any) {
    if (err?.status === 409 || err?.code === 'revision_conflict') {
      const raw = err.details?.current_revision ?? err.current_revision
      conflict.value = { currentRevision: Number.isInteger(raw) ? raw : null, message: displayText(err.message || uiText('策略组版本冲突，服务端已更新。', 'The policy group changed on the server.')) }
    } else if (err?.status === 422 && ((err.details as any)?.cycle_path || err?.code === 'cycle_detected')) {
      cycle.value = { cyclePath: (err.details as any)?.cycle_path ?? err.cycle_path ?? [], message: displayText(err.message || uiText('检测到循环依赖环路', 'A circular group dependency was detected.')) }
    } else sheetError.value = displayText(err instanceof Error ? err.message : uiText('保存策略组失败', 'Could not save the policy group'))
  }
}
function requestDelete(id: string) { deleteId.value = id; deleteOpen.value = true }
async function confirmDelete() { if (!deleteId.value) return; await deleteGroup(deleteId.value); deleteOpen.value = false; deleteId.value = null }
async function moveGroup(group: PolicyGroup, direction: 'up' | 'down') { await policy.moveGroup(group.id, direction) }

const filterOpen = ref(false)
const filterEditor = ref<{ dirty: boolean; busy: boolean } | null>(null)
function closeFilter() {
  if (filterEditor.value?.busy) return
  if (filterEditor.value?.dirty && !window.confirm(uiText('放弃未保存的全局筛选修改？', 'Discard unsaved global filter changes?'))) return
  filterOpen.value = false
}
async function filterSaved() { filterOpen.value = false; await reload() }

onMounted(() => { void reload(); void loadNodes() })
onUnmounted(() => { abortValidation(); if (queryTimer) clearTimeout(queryTimer) })
</script>

<template>
  <main class="csp-workspace space-y-5" data-testid="policy-workbench" aria-labelledby="policy-workbench-title">
    <PageToolbar :title="t('policy.title')" title-id="policy-title" :description="uiText('把策略组、来源流水线和校验状态放在同一个可恢复的工作台中。', 'Compose groups, source pipelines, and validation state in one recoverable workbench.')">
      <template #default>
        <label class="relative w-full max-w-sm">
          <span class="sr-only">{{ uiText('搜索策略组', 'Search policy groups') }}</span>
          <input :value="query" data-testid="policy-group-search-input" type="search" class="input input-sm w-full" :placeholder="uiText('按名称查找策略组', 'Find groups by name')" @input="search">
        </label>
        <span class="badge badge-ghost">{{ totalGroups }} {{ uiText('组', 'groups') }}</span>
      </template>
      <template #actions>
        <button type="button" class="btn btn-sm btn-outline" :disabled="loading || saving" @click="loadGroups()">{{ uiText('刷新', 'Refresh') }}</button>
        <a href="#/rules" class="btn btn-sm btn-outline" data-testid="rules-nav-link">{{ t('policy.routingRulesTab') }}</a>
        <button type="button" data-testid="global-filter-btn" class="btn btn-sm btn-outline gap-1" @click="filterOpen = true"><GlobeAltIcon class="w-4 h-4" />{{ t('policy.globalFilter') }}</button>
        <button type="button" data-testid="add-group-btn" class="btn btn-sm btn-primary gap-1" :disabled="loading || saving" @click="createNewGroup"><PlusIcon class="w-4 h-4" />{{ t('policy.addGroup') }}</button>
      </template>
    </PageToolbar>

    <section class="grid grid-cols-2 lg:grid-cols-4 gap-3" aria-label="Policy status">
      <div class="csp-data-surface p-3"><p class="text-xs text-base-content/60">{{ uiText('策略组', 'Groups') }}</p><strong class="text-xl">{{ totalGroups }}</strong></div>
      <div class="csp-data-surface p-3"><p class="text-xs text-base-content/60">{{ uiText('拓扑', 'Topology') }}</p><strong class="text-sm" :class="topologyReady ? 'text-success' : 'text-warning'">{{ topologyReady ? uiText('已就绪', 'Ready') : uiText('需重试', 'Needs retry') }}</strong></div>
      <div class="csp-data-surface p-3"><p class="text-xs text-base-content/60">{{ uiText('全局筛选', 'Global filter') }}</p><strong class="text-sm">{{ globalFilter?.spec?.conditions?.length ?? 0 }} {{ uiText('条件', 'conditions') }}</strong></div>
      <div class="csp-data-surface p-3"><p class="text-xs text-base-content/60">{{ uiText('最近校验', 'Validation') }}</p><strong class="text-sm" :class="`text-${validationTone}`">{{ validationState === 'incomplete' ? uiText('未完成', 'Incomplete') : validationIssues.length ? uiText('有提示', 'Review') : uiText('通过', 'Pass') }}</strong></div>
    </section>

    <section v-if="error" class="space-y-2"><ErrorStateCard :error="displayText(error)" :retrying="loading" @retry="reload" /></section>
    <section v-if="topologyStatus === 'error' || isTopologyStale" class="alert alert-warning flex-wrap" role="alert">
      <ExclamationTriangleIcon class="w-5 h-5 shrink-0" /><span class="min-w-0 flex-1 break-words">{{ displayText(topologyError) || uiText('策略组拓扑尚未就绪，来源保存会被阻止。', 'Policy topology is not ready; source saves are blocked.') }}</span>
      <button type="button" class="btn btn-xs btn-warning" :disabled="loading" @click="loadAllTopologyGroups(true)"><ArrowPathIcon class="w-4 h-4" />{{ uiText('重试', 'Retry') }}</button>
    </section>
    <section v-if="validationState === 'incomplete'" class="alert alert-warning flex-wrap" role="alert" data-testid="policy-validation-incomplete"><ExclamationTriangleIcon class="w-5 h-5 shrink-0" /><span class="flex-1">{{ uiText('校验未完成', 'Validation incomplete') }}</span><button type="button" class="btn btn-xs btn-warning" :disabled="validating" @click="validateGraph">{{ uiText('重试校验', 'Retry validation') }}</button></section>
    <section class="csp-data-surface p-3" :class="`border-${validationTone}/30`" data-testid="policy-validation-summary">
      <div class="flex flex-wrap items-center gap-2"><CheckBadgeIcon v-if="validationTone === 'success'" class="w-5 h-5 text-success" /><ExclamationTriangleIcon v-else class="w-5 h-5 text-warning" /><strong>{{ validationState === 'incomplete' ? uiText('拓扑校验未完成', 'Topology validation incomplete') : validationIssues.length ? uiText('拓扑需要复核', 'Topology needs review') : uiText('拓扑校验通过', 'Topology validated') }}</strong><button type="button" data-testid="manual-validate-btn" class="btn btn-xs btn-ghost ml-auto" :disabled="validating" @click="validateGraph">{{ validating ? uiText('校验中…', 'Validating…') : uiText('重新校验', 'Validate again') }}</button></div>
      <p v-if="validationError" class="mt-1 text-xs text-error break-words">{{ displayText(validationError) }}</p>
      <ul v-if="validationIssues.length" class="mt-2 space-y-1 text-xs"><li v-for="(issue, index) in validationIssues" :key="index" class="break-words"><span class="badge badge-xs" :class="issue.severity === 'error' ? 'badge-error' : 'badge-warning'">{{ issue.severity }}</span> {{ displayText(issue.message) }}</li></ul>
      <p v-else-if="validationStale" class="mt-1 text-xs text-base-content/60">{{ uiText('保存或刷新后将重新计算校验结果。', 'Validation will be recalculated after a save or refresh.') }}</p>
    </section>

    <section class="space-y-3" aria-labelledby="policy-ledger-title">
      <div class="flex flex-wrap items-center justify-between gap-2"><div><h2 id="policy-workbench-title" class="sr-only">{{ t('policy.title') }}</h2><h3 id="policy-ledger-title" class="text-base font-semibold">{{ uiText('策略组账本', 'Policy group ledger') }}</h3><p class="text-xs text-base-content/60">{{ uiText('顺序决定组处理顺序；展开来源可检查加入、移除和子组引用。', 'Order defines processing sequence; disclose sources to inspect additions, removals, and group references.') }}</p></div><div class="join"><button type="button" class="join-item btn btn-xs" :disabled="loading || page <= 1" @click="previousPage">{{ uiText('上一页', 'Previous') }}</button><button type="button" class="join-item btn btn-xs" :disabled="loading || page * pageSize >= totalGroups" @click="nextPage">{{ uiText('下一页', 'Next') }}</button></div></div>
      <div v-if="loading && !groups.length && !lastSyncedAt" class="space-y-2"><div v-for="i in 5" :key="i" class="skeleton h-28 rounded-xl" /></div>
      <div v-else-if="!groups.length" class="csp-data-surface p-10 text-center" data-testid="empty-state"><Squares2X2Icon class="w-10 h-10 mx-auto opacity-40" /><p class="mt-3 font-semibold">{{ t('policy.emptyTitle') }}</p><button type="button" class="btn btn-sm btn-primary mt-3" @click="createNewGroup">{{ t('policy.createGroup') }}</button></div>
      <div v-else class="csp-data-surface overflow-hidden" data-testid="policy-workbench-ledger"><GroupCard v-for="(group, index) in groups" :key="group.id" :group="group" :available-groups="allTopologyGroups" :available-nodes="nodeItems" :selected="selectedGroupId === group.id" :can-move-up="index > 0" :can-move-down="index < groups.length - 1" @select="openGroup($event)" @edit="openGroup($event)" @manage-edges="openGroup($event, 'edges')" @delete="requestDelete" @move-up="moveGroup($event, 'up')" @move-down="moveGroup($event, 'down')" /></div>
    </section>

    <details class="collapse collapse-arrow csp-data-surface"><summary class="collapse-title text-sm font-semibold">{{ uiText('客户端能力与导出边界', 'Client capabilities and export boundary') }}</summary><div class="collapse-content grid gap-3 md:grid-cols-2 text-xs"><div v-for="type in ALL_GROUP_TYPES" :key="type.type"><strong>{{ type.label }}</strong><span class="block text-base-content/60">{{ type.supportedTargets.join(', ') }} · {{ type.desc }}</span></div><div v-for="band in MODERN_RULE_CAPABILITY_MATRIX" :key="band.category"><strong>{{ band.category }}</strong><span class="block text-base-content/60">{{ band.ruleKinds.join(', ') }} → {{ band.supportedTargets.join(', ') }}</span></div></div></details>

    <ModalDialog :model-value="filterOpen" :title="t('policy.globalFilter')" @update:model-value="closeFilter"><GlobalNodeFilterSettings v-if="filterOpen" ref="filterEditor" @saved="filterSaved" /><template #footer><button type="button" class="btn btn-sm btn-ghost" @click="closeFilter">{{ t('common.close') }}</button></template></ModalDialog>
    <PolicyEditorSheet :open="sheetOpen" :group="activeGroup" :all-groups="allTopologyGroups" :available-nodes="nodeItems" :mode="sheetMode" :saving="saving" :reloading="reloadingGroup" :conflict-error="conflict" :cycle-error="cycle" :server-error="sheetError" :topology-status="topologyStatus" :topology-error="topologyError" :is-topology-stale="isTopologyStale" @retry-topology="loadAllTopologyGroups(true)" @close="closeGroup" @save-group="saveGroup" @reload-group="reloadGroup" @clear-conflict="conflict = null" />
    <ConfirmModal v-model="deleteOpen" title="确认删除策略组" message="确定要删除此策略组吗？关联的拓扑边和路由引用将一并移除。" confirm-text="删除策略组" cancel-text="取消" tone="danger" :loading="saving" @confirm="confirmDelete" />
  </main>
</template>
