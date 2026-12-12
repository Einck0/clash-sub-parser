<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ArrowPathIcon, PlusIcon, PencilSquareIcon, TrashIcon, MagnifyingGlassIcon } from '@heroicons/vue/24/outline'
import PageToolbar from '../../ui/PageToolbar.vue'
import ConfirmModal from '../../ui/ConfirmModal.vue'
import SectionState from '../../ui/SectionState.vue'
import { useUnsavedChanges } from '../../composables/useUnsavedChanges'
import { uiText } from '../../locales/redesign'
import { displayText } from '../../utils/displayNames'
import { useChains } from './useChains'
import { useChainDraft } from './useChainDraft'
import ChainDrawer from './ChainDrawer.vue'
import ChainEffectLedger from './ChainEffectLedger.vue'
import { getTargetDisplayName, getDialerDisplayName, getTargetTypeLabel, getDialerTypeLabel, getPriorityRank, type ProxyChainBinding } from './types'

const {
  syncedAt, bindings, configVersion, loading, error, options, optionsLoading, optionsLoaded, optionsError,
  effects, nodes, effectsLoading, effectsLoaded, effectsVersion, effectsError, rowBusy, rowError,
  isDeleteModalOpen, bindingToDelete, deleteLoading, deleteError, loadBindings, loadOptions, loadEffects, loadAll,
  toggleEnabled, openDeleteConfirm, closeDeleteConfirm, confirmDelete, onBindingSaved,
} = useChains()
const manager = useChainDraft({
  getConfigVersion: () => configVersion.value,
  getOptions: () => options.value,
  onSaved: onBindingSaved,
})
const workspace = ref<'bindings' | 'effects'>('bindings')
const query = ref('')
const status = ref('all')
const limit = ref(50)
const recovering = ref(false)
const recoveryError = ref('')
const verified = computed(() => optionsLoaded.value && !optionsLoading.value && !optionsError.value)
const updating = computed(() => loading.value || optionsLoading.value || effectsLoading.value || recovering.value)
const writing = computed(() => deleteLoading.value || manager.saving.value || Object.values(rowBusy.value).some(Boolean))
const canWrite = computed(() => !!configVersion.value && !loading.value && !writing.value)
const stale = computed(() => !configVersion.value || effectsVersion.value !== configVersion.value || !!error.value)
const currentEffects = computed(() => new Map(
  (stale.value || effectsLoading.value || effectsError.value ? [] : effects.value).map(item => [item.binding_id, item]),
))
const rows = computed(() => bindings.value.map(binding => {
  const target = getTargetDisplayName(binding.target_type, binding.target_id, options.value, verified.value)
  const dialer = getDialerDisplayName(binding.dialer_type, binding.dialer_id, options.value, verified.value)
  return {
    binding, target, dialer, missing: target.isMissing || dialer.isMissing,
    priority: getPriorityRank(binding.target_type), effect: currentEffects.value.get(binding.id),
  }
}).sort((a, b) => a.priority - b.priority || a.binding.sort_order - b.binding.sort_order || a.binding.id.localeCompare(b.binding.id)))
const filtered = computed(() => {
  const term = query.value.trim().toLocaleLowerCase()
  return rows.value.filter(({ binding, target, dialer, missing }) => {
    if (status.value === 'missing' && !missing) return false
    if (status.value === 'enabled' && !binding.enabled) return false
    if (status.value === 'disabled' && binding.enabled) return false
    return !term || [target.name, dialer.name, binding.note, getTargetTypeLabel(binding.target_type), getDialerTypeLabel(binding.dialer_type)]
      .some(value => value?.toLocaleLowerCase().includes(term))
  })
})
const deleting = computed(() => rows.value.find(row => row.binding.id === bindingToDelete.value?.id))
const editableIds = computed(() => new Set(canWrite.value && !stale.value && !effectsLoading.value && !effectsError.value
  ? bindings.value.map(item => item.id) : []))
watch([query, status], () => { limit.value = 50 })
function refresh() {
  if (!updating.value && !writing.value) void loadAll()
}
function open(binding?: ProxyChainBinding) {
  if (!canWrite.value) return
  recoveryError.value = ''
  if (binding) manager.openEdit(binding)
  else if (verified.value) manager.openCreate()
}
function editSource(id: string) {
  const binding = bindings.value.find(item => item.id === id)
  if (binding && editableIds.value.has(id)) open(binding)
}
function toggle(event: Event, binding: ProxyChainBinding) {
  const input = event.target as HTMLInputElement
  input.checked = binding.enabled
  if (canWrite.value) void toggleEnabled(binding)
}
const discardPrompt = () => uiText('放弃当前链路草稿中的未保存修改？', 'Discard unsaved changes to this binding?')
useUnsavedChanges(manager.isDirty, discardPrompt)
function close() {
  if (manager.saving.value || recovering.value) return
  if (!manager.isDirty.value || window.confirm(discardPrompt())) manager.close()
}
async function recover(keep: boolean) {
  if (recovering.value || manager.saving.value) return
  if (!keep && manager.isDirty.value && !window.confirm(discardPrompt())) return
  recovering.value = true
  recoveryError.value = ''
  try {
    const success = keep ? await loadBindings() : await loadAll()
    if (!success || !configVersion.value) {
      recoveryError.value = uiText('读取失败，草稿已保留。', 'Read failed; draft retained. ') + (error.value || optionsError.value || effectsError.value || '')
      return
    }
    if (!keep) return manager.close()
    const saved = bindings.value.find(row => row.id === manager.draft.value.id)
    if (manager.isEditing.value && !saved) {
      recoveryError.value = uiText('绑定已删除，草稿已保留。', 'Binding deleted; draft retained.')
      return
    }
    manager.rebaseAndKeepDraft(configVersion.value, saved?.revision)
  } finally {
    recovering.value = false
  }
}
onMounted(refresh)
</script>

<template>
  <section class="csp-workspace space-y-5 [overflow-wrap:anywhere]" data-testid="chains-view">
    <PageToolbar :title="uiText('链式代理', 'Proxy Chains')" data-testid="chains-toolbar">
      <template #actions>
        <button type="button" class="btn btn-sm csp-btn-subtle" data-testid="refresh-chains-btn" :aria-disabled="updating || writing" :aria-busy="updating" style="pointer-events: auto" @click="refresh">
          <ArrowPathIcon class="size-4" :class="{ 'animate-spin': updating }" />{{ uiText('刷新', 'Refresh') }}
        </button>
        <button type="button" class="btn btn-sm btn-primary" :disabled="!canWrite || !verified" data-testid="new-chain-btn" @click="open()">
          <PlusIcon class="size-4" />{{ uiText('新建绑定', 'New binding') }}
        </button>
      </template>
      <nav class="csp-tabs" :aria-label="uiText('链式代理工作区', 'Proxy chain workspace')">
        <button type="button" class="csp-tab" data-testid="chain-bindings-tab" :aria-pressed="workspace === 'bindings'" :class="{ 'csp-tab-active': workspace === 'bindings' }" @click="workspace = 'bindings'">
          {{ uiText('绑定', 'Bindings') }} <span class="tabular-nums">{{ syncedAt.bindings ? bindings.length : '—' }}</span>
        </button>
        <button type="button" class="csp-tab" data-testid="chain-effects-tab" :aria-pressed="workspace === 'effects'" :class="{ 'csp-tab-active': workspace === 'effects' }" @click="workspace = 'effects'">
          {{ uiText('节点连接路径', 'Node paths') }} <span class="tabular-nums">{{ effectsLoaded ? nodes.length : '—' }}</span>
        </button>
      </nav>
    </PageToolbar>
    <div v-if="optionsError" role="alert" class="alert alert-warning flex flex-wrap text-sm" data-testid="chain-options-error">
      <span class="flex-1 basis-56">{{ optionsError }} {{ uiText('候选待确认，名称可能来自缓存。', 'Options unverified. Names may be cached.') }}</span>
      <button type="button" class="btn btn-ghost btn-sm" :disabled="optionsLoading" @click="loadOptions()">{{ uiText('重试候选读取', 'Retry options') }}</button>
    </div>
    <p v-if="workspace === 'effects' && error" class="text-error text-sm" role="alert">{{ error }}</p>
    <section v-show="workspace === 'bindings'" data-testid="chain-bindings-panel" class="space-y-3">
      <div class="flex flex-wrap items-center gap-3">
        <label class="input input-sm flex-1 basis-56 min-w-0 max-w-md">
          <MagnifyingGlassIcon class="size-4 shrink-0" />
          <input v-model="query" type="search" data-testid="chain-binding-search" :aria-label="uiText('搜索绑定', 'Search bindings')" :placeholder="uiText('目标、跳板或备注', 'Target, dialer or note')" />
        </label>
        <select v-model="status" class="select select-sm w-auto max-w-full" :aria-label="uiText('绑定状态筛选', 'Filter binding status')" data-testid="chain-binding-status">
          <option value="all">{{ uiText('全部状态', 'All statuses') }}</option>
          <option value="enabled">{{ uiText('已启用', 'Enabled') }}</option>
          <option value="disabled">{{ uiText('已停用', 'Disabled') }}</option>
          <option value="missing">{{ uiText('引用失效', 'Missing references') }}</option>
        </select>
        <span v-if="syncedAt.bindings" role="status" class="text-xs text-[var(--csp-text-muted)] tabular-nums">{{ filtered.length }} / {{ bindings.length }}</span>
      </div>
      <p class="text-xs text-[var(--csp-text-muted)]">{{ uiText('单节点优先于策略组，策略组优先于订阅。同级排序值越小越优先。', 'Node overrides group, group overrides subscription. Lower order wins within each type.') }}</p>
      <SectionState :loading="loading" :loaded="!!syncedAt.bindings" :error="error" :empty="!bindings.length" :empty-title="uiText('暂无跳板绑定', 'No bindings yet')" @retry="loadAll()">
        <template #loading><div class="skeleton h-24 w-full" /></template>
        <div v-if="filtered.length" class="csp-data-surface" data-testid="chains-table">
          <div class="binding-grid hidden lg:grid text-xs text-[var(--csp-text-muted)]">
            <span>{{ uiText('启用', 'Active') }}</span><span>{{ uiText('出口目标', 'Target') }}</span><span>{{ uiText('前置跳板', 'Dialer') }}</span>
            <span>{{ uiText('优先级 / 排序', 'Priority / order') }}</span><span>{{ uiText('生效 / 覆盖目标', 'Winning / targets') }}</span><span class="text-end">{{ uiText('操作', 'Actions') }}</span>
          </div>
          <article v-for="{ binding, target, dialer, priority, effect, missing } in filtered.slice(0, limit)" :key="binding.id" class="binding-grid grid csp-ledger-row text-sm" :data-testid="`chain-row-${binding.id}`">
            <input type="checkbox" class="toggle toggle-sm toggle-primary" :checked="binding.enabled" :disabled="!canWrite" :aria-label="uiText('启用绑定：', 'Enable binding: ') + target.name" :data-testid="`chain-toggle-${binding.id}`" @change="toggle($event, binding)" />
            <div class="min-w-0 col-span-2 lg:col-span-1">
              <h3 class="font-medium">{{ target.name }}</h3>
              <p class="text-xs text-[var(--csp-text-muted)]">{{ getTargetTypeLabel(binding.target_type) }}</p>
              <span v-if="missing" class="text-warning text-xs">{{ uiText('引用失效', 'Missing reference') }}</span>
              <span v-else-if="!verified" class="text-warning text-xs">{{ uiText('待确认', 'Unverified') }}</span>
            </div>
            <div class="min-w-0 max-lg:col-start-2 max-lg:col-span-2">
              {{ dialer.name }}<p class="text-xs text-[var(--csp-text-muted)]">{{ getDialerTypeLabel(binding.dialer_type) }}</p>
            </div>
            <span class="text-xs tabular-nums">P{{ priority }} / {{ binding.sort_order }}</span>
            <span class="text-xs tabular-nums"><span class="lg:hidden">{{ uiText('生效 / 目标 ', 'Winning / targets ') }}</span>{{ effect ? `${effect.chain_count} / ${effect.target_count}` : '—' }}</span>
            <div class="flex justify-end gap-1">
              <button type="button" class="btn btn-sm btn-square btn-ghost" :disabled="!canWrite" :title="uiText('编辑绑定', 'Edit binding')" :aria-label="uiText('编辑：', 'Edit: ') + target.name" :data-testid="`chain-edit-btn-${binding.id}`" @click="open(binding)"><PencilSquareIcon class="size-4" /></button>
              <button type="button" class="btn btn-sm btn-square btn-ghost text-error" :disabled="!canWrite" :title="uiText('删除绑定', 'Delete binding')" :aria-label="uiText('删除：', 'Delete: ') + target.name" :data-testid="`chain-delete-btn-${binding.id}`" @click="openDeleteConfirm(binding)"><TrashIcon class="size-4" /></button>
            </div>
            <p v-if="binding.note" class="col-span-full lg:col-start-2 text-xs text-[var(--csp-text-muted)]">{{ displayText(binding.note) }}</p>
            <p v-if="rowError[binding.id]" class="col-span-full text-sm text-error" role="alert">{{ rowError[binding.id] }}</p>
          </article>
        </div>
        <p v-else class="py-6 text-center text-sm" role="status">{{ !verified && status === 'missing' ? uiText('引用状态尚未确认', 'References unverified') : uiText('没有匹配的绑定', 'No matching bindings') }}</p>
        <button v-if="filtered.length > limit" type="button" class="btn btn-sm btn-ghost mt-2" @click="limit += 50">{{ uiText('显示更多绑定', 'More bindings') }} ({{ limit }}/{{ filtered.length }})</button>
      </SectionState>
    </section>
    <ChainEffectLedger v-show="workspace === 'effects'" :nodes="nodes" :options="options" :loading="effectsLoading" :loaded="effectsLoaded" :stale="stale" :error="effectsError" :editable-ids="editableIds" @edit="editSource" @retry="loadEffects()" />
    <ChainDrawer :draft-manager="manager" :options="options" :options-verified="verified" :options-loading="optionsLoading" :recovering="recovering" :recovery-error="recoveryError" @close="close" @reload="recover(false)" @rebase="recover(true)" @retry-options="loadOptions()" />
    <ConfirmModal :model-value="isDeleteModalOpen" :title="uiText('删除绑定？', 'Delete binding?')" tone="danger" :confirm-text="uiText('确认删除', 'Delete')" :cancel-text="uiText('取消', 'Cancel')" :loading="deleteLoading" data-testid="chain-delete-modal" @update:model-value="(show: boolean) => { if (!show) closeDeleteConfirm() }" @confirm="confirmDelete()">
      <div class="text-sm space-y-3 [overflow-wrap:anywhere]">
        <p v-if="deleting" class="font-medium">{{ deleting.target.name }} · {{ deleting.dialer.name }}</p>
        <p>{{ uiText('删除后，较低优先级的绑定可能生效。', 'Lower priority bindings may take effect after deletion.') }}</p>
        <p v-if="deleteError" class="text-error" role="alert" data-testid="chain-delete-error">{{ deleteError }}</p>
      </div>
    </ConfirmModal>
  </section>
</template>

<style scoped>
.binding-grid {
  grid-template-columns: 3.5rem minmax(0, 1fr) auto;
  align-items: center;
  gap: .625rem;
  padding: .875rem 1rem;
}
@media (min-width: 64rem) {
  .binding-grid { grid-template-columns: 3.5rem minmax(0, 1fr) minmax(0, 1fr) 7.5rem 8rem 4.5rem; }
}
</style>
