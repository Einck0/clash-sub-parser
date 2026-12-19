<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { createVisibilityPoller } from '../../composables/visibilityPoller'
import {
  DocumentDuplicateIcon,
  ArrowPathIcon,
  MagnifyingGlassIcon,
  PlusIcon,
  XMarkIcon,
} from '@heroicons/vue/24/outline'
import PageToolbar from '../../ui/PageToolbar.vue'
import ConfirmModal from '../../ui/ConfirmModal.vue'
import EmptyState from '../../ui/EmptyState.vue'
import ErrorStateCard from '../../ui/ErrorStateCard.vue'
import { toastStore } from '../../ui/toast'
import SubscriptionConfigDrawer from './SubscriptionConfigDrawer.vue'
import SubscriptionEntriesDrawer from './SubscriptionEntriesDrawer.vue'
import SubscriptionCard from './SubscriptionCard.vue'
import ManualSubscriptionDrawer from './ManualSubscriptionDrawer.vue'
import { t } from '../../locales'
import { uiText } from '../../locales/redesign'
import { displayName, displayText } from '../../utils/displayNames'
import {
  useSubscriptions,
  type SubscriptionDraft,
  type SubscriptionRecord,
} from './useSubscriptions'

const {
  items,
  loading,
  saving,
  error,
  total,
  page,
  pageCount,
  lastSyncedAt,
  searchText,
  enabledOnly,
  setPage,
  search,
  load,
  save,
  remove,
  refresh,
  refreshingIDs,
  refreshResults,
  toggle,
  togglingIDs,
  setPrimary,
  settingPrimaryIDs,
  rowErrors,
  clearRowError,
} = useSubscriptions()

const drawerOpen = ref(false)
const editing = ref<SubscriptionRecord>()
const confirmDeleteOpen = ref(false)
const pendingDeleteSubscription = ref<SubscriptionRecord | null>(null)
const deleting = ref(false)
const entriesDrawerOpen = ref(false)
const manualDrawerOpen = ref(false)
const viewingEntriesSub = ref<SubscriptionRecord>()

const searchDraft = ref(searchText.value)

function submitSearch() {
  void search(searchDraft.value)
}

function resetFilters() {
  searchDraft.value = ''
  void search('', false)
}

async function handleSetPrimary(subscription: SubscriptionRecord) {
  try {
    await setPrimary(subscription)
  } catch {
    // handled with toast & rowErrors
  }
}

async function handleToggle(subscription: SubscriptionRecord) {
  try {
    await toggle(subscription)
  } catch {
    // handled with toast & rowErrors
  }
}

function openEntries(subscription: SubscriptionRecord) {
  viewingEntriesSub.value = subscription
  entriesDrawerOpen.value = true
}

function openCreate() {
  editing.value = undefined
  drawerOpen.value = true
}

function openEdit(subscription: SubscriptionRecord) {
  editing.value = subscription
  drawerOpen.value = true
}

async function handleDrawerSave(draft: SubscriptionDraft, settled: (error?: string) => void) {
  try {
    const saved = await save(draft, editing.value)
    if (!saved) {
      settled(uiText('正在保存，请稍候', 'A save is already in progress'))
      return
    }
    settled()
    drawerOpen.value = false
  } catch (cause) {
    settled(displayText(cause instanceof Error ? cause.message : uiText('保存订阅源失败', 'Failed to save subscription')))
  }
}

function confirmRemove(subscription: SubscriptionRecord) {
  pendingDeleteSubscription.value = subscription
  confirmDeleteOpen.value = true
}

async function handleConfirmDelete() {
  if (!pendingDeleteSubscription.value || deleting.value) return
  deleting.value = true
  try {
    const res = await remove(pendingDeleteSubscription.value)
    if (res.ok) {
      confirmDeleteOpen.value = false
      pendingDeleteSubscription.value = null
    }
  } finally {
    deleting.value = false
  }
}

async function copyReference(subscription: SubscriptionRecord) {
  const refText = subscription.source_url_secret_ref || subscription.name
  try {
    if (navigator?.clipboard?.writeText) {
      await navigator.clipboard.writeText(refText)
      toastStore.push({ message: t('common.copySuccess'), tone: 'success' })
    } else {
      throw new Error('剪贴板不可用')
    }
  } catch {
    toastStore.push({ message: t('common.copyFailed'), tone: 'error' })
  }
}

const poller = createVisibilityPoller(load, () => items.value.some(sub => sub.refresh_activity?.state === 'running') || refreshingIDs.value.size ? 2000 : 15000)
onMounted(() => { void load(); poller.start() })
onUnmounted(() => poller.stop())
</script>

<template>
  <section class="csp-workspace space-y-5" aria-labelledby="subscriptions-title" data-testid="subscriptions-view">
    <PageToolbar
      id="subscriptions-title"
      :title="t('subscriptions.title')"
    >

      <!-- Actions Slot: Add Subscription button -->
      <template #actions>
        <button
          class="csp-btn-subtle btn btn-sm gap-1.5 h-8 min-h-8"
          type="button"
          :disabled="loading"
          data-testid="subscription-list-reload"
          @click="load"
        >
          <ArrowPathIcon class="h-3.5 w-3.5" :class="{ 'animate-spin': loading }" />
          {{ uiText('刷新列表', 'Reload list') }}
        </button>
        <button
          class="csp-btn-subtle btn btn-sm gap-1.5 h-8 min-h-8"
          type="button"
          data-testid="subscription-add-manual"
          @click="manualDrawerOpen = true"
        >
          <PlusIcon class="h-3.5 w-3.5" />
          <span>{{ uiText('手动 HTTP', 'Manual HTTP') }}</span>
        </button>
        <button
          class="btn btn-primary btn-sm gap-1.5 h-8 min-h-8 touch-manipulation shadow-xs shrink-0 self-start sm:self-auto"
          type="button"
          data-testid="subscription-add"
          @click="openCreate"
        >
          <PlusIcon class="h-3.5 w-3.5" />
          <span>{{ t('subscriptions.add') }}</span>
        </button>
      </template>
    </PageToolbar>

    <div class="csp-data-surface" data-testid="subscription-workspace">
    <form class="flex flex-wrap items-center gap-2 p-4" role="search" @submit.prevent="submitSearch">
      <label for="subscription-search" class="input input-sm flex flex-1 basis-36 min-w-0 max-w-md">
        <MagnifyingGlassIcon aria-hidden="true" class="size-4 shrink-0 text-base-content/60" />
        <input
          id="subscription-search"
          v-model="searchDraft"
          type="search"
          class="min-w-0"
          :aria-label="uiText('搜索全部订阅源', 'Search all subscriptions')"
          :placeholder="uiText('订阅源名称', 'Subscription name')"
          data-testid="subscription-search-input"
        />
      </label>
      <button type="submit" class="csp-btn-subtle btn btn-sm h-8 min-h-8" :disabled="loading" data-testid="subscription-search-submit">
        {{ uiText('搜索', 'Search') }}
      </button>
      <label for="subscription-enabled-filter" class="sr-only">{{ uiText('订阅状态', 'Subscription status') }}</label>
      <select id="subscription-enabled-filter" :value="enabledOnly ? 'enabled' : 'all'" class="select select-sm min-w-0 w-auto" data-testid="subscription-enabled-filter"
        @change="search(searchDraft, ($event.target as HTMLSelectElement).value === 'enabled')">
        <option value="all">{{ uiText('全部状态', 'All states') }}</option>
        <option value="enabled">{{ uiText('仅启用', 'Enabled only') }}</option>
      </select>
      <button v-if="searchDraft || searchText || enabledOnly" type="button" class="btn btn-sm btn-ghost"
        data-testid="subscription-reset-filters" @click="resetFilters">
        {{ uiText('清空筛选', 'Reset filters') }}
      </button>
      <span v-if="loading && !lastSyncedAt" class="loading loading-spinner loading-xs text-primary ml-auto" />
      <span v-else-if="!error && lastSyncedAt" role="status" class="ml-auto whitespace-nowrap text-xs tabular-nums font-medium text-[var(--csp-text-muted)]" data-testid="toolbar-sources-count">
        {{ (searchText || enabledOnly) ? uiText(`匹配 ${total} 个订阅源`, `${total} matching sources`) : uiText(`共 ${total} 个订阅源`, `${total} sources total`) }}
      </span>
      <button v-if="searchText" type="button" data-testid="subscription-remove-query"
        class="btn btn-sm btn-ghost h-auto max-w-full text-xs whitespace-normal [overflow-wrap:anywhere]"
        :aria-label="uiText(`移除名称筛选：${searchText}`, `Remove name filter: ${searchText}`)" @click="searchDraft = ''; search('')">
        {{ uiText(`名称：${searchText}`, `Name: ${searchText}`) }} <XMarkIcon class="size-4 shrink-0" />
      </button>
    </form>

    <!-- Error State -->
    <ErrorStateCard
      v-if="error"
      :error="error"
      :description="items.length ? uiText('订阅列表更新失败，仍显示上次加载的内容。请重试。', 'Could not update subscriptions. The previously loaded list is still shown. Please retry.') : ''"
      :retrying="loading"
      @retry="load"
    />

    <!-- Initial Loading State (Skeletons) -->
    <div v-if="loading && !lastSyncedAt" class="space-y-2" role="status" :aria-label="uiText('正在读取订阅源', 'Loading subscriptions')">
      <div v-for="index in 3" :key="index" class="skeleton h-24 rounded-lg" />
    </div>

    <!-- Empty State -->
    <EmptyState
      v-else-if="lastSyncedAt && !error && items.length === 0"
      :icon="DocumentDuplicateIcon"
      :title="searchText || enabledOnly ? uiText('没有匹配的订阅源', 'No matching subscriptions') : t('subscriptions.emptyTitle')"
      :description="searchText || enabledOnly ? uiText('换个名称或清空筛选查看全部订阅源', 'Try another name or reset filters to see all sources') : t('subscriptions.emptyDesc')"
      :action-label="t('subscriptions.add')"
      @action="openCreate"
    >
      <template #action-icon>
        <PlusIcon class="h-4 w-4" />
      </template>
    </EmptyState>

    <div v-else class="sources w-full min-w-0" data-testid="subscription-ledger" :aria-busy="loading">
      <div v-if="items.length" aria-hidden="true" class="source-grid hidden lg:grid px-4 py-3 bg-[var(--csp-surface-muted)] text-xs font-medium text-[var(--csp-text-muted)]">
        <span>{{ uiText('订阅源', 'Source') }}</span>
        <span>{{ uiText('状态', 'Status') }}</span>
        <span>{{ uiText('节点', 'Nodes') }}</span>
        <span>{{ uiText('最近拉取', 'Last fetch') }}</span>
        <span class="text-right">{{ uiText('操作', 'Actions') }}</span>
      </div>
      <SubscriptionCard
        v-for="subscription in items"
        :key="subscription.id"
        :subscription="subscription"
        :refreshing="refreshingIDs.has(subscription.id) || subscription.refresh_activity?.state === 'running'"
        :refresh-result="refreshResults[subscription.id]"
        @read-status="load"
        :toggling="togglingIDs.has(subscription.id)"
        :setting-primary="settingPrimaryIDs.has(subscription.id)"
        :row-error="rowErrors[subscription.id]"
        @refresh="refresh(subscription)"
        @toggle="handleToggle(subscription)"
        @set-primary="handleSetPrimary(subscription)"
        @open-entries="openEntries(subscription)"
        @edit="openEdit(subscription)"
        @confirm-remove="confirmRemove(subscription)"
        @copy="copyReference(subscription)"
        @clear-error="clearRowError(subscription.id)"
      />
    </div>

    <!-- Total count footer -->
    <div v-if="items.length && !error" class="flex flex-wrap items-center justify-between gap-2 px-4 py-3 text-xs text-base-content/70">
      <span>{{ uiText('各来源独立计数，共享节点在全局只计一次。', 'Each source counts its own nodes. Shared nodes count once in the global inventory.') }}</span>
      <p data-testid="subscription-total-count">
        {{ t('subscriptions.totalOf', { count: items.length, total }) }}
      </p>
    </div>

    <nav v-if="total > 0 || page > 1" class="flex flex-wrap items-center justify-between gap-3 px-4 pb-3 text-xs" :aria-label="uiText('订阅源分页', 'Subscription pagination')">
      <span>{{ uiText(`第 ${page} / ${pageCount} 页 · 每页最多 50 个`, `Page ${page} / ${pageCount} · up to 50 per page`) }}</span>
      <div class="flex gap-2">
        <button type="button" class="btn btn-sm btn-ghost" :disabled="loading || page <= 1" data-testid="subscription-page-prev" @click="setPage(page - 1)">
          {{ uiText('上一页', 'Previous') }}
        </button>
        <button type="button" class="btn btn-sm btn-ghost" :disabled="loading || page >= pageCount" data-testid="subscription-page-next" @click="setPage(page + 1)">
          {{ uiText('下一页', 'Next') }}
        </button>
      </div>
    </nav>
    </div>

    <!-- Advanced Configuration Drawer -->
    <ManualSubscriptionDrawer v-model="manualDrawerOpen" @created="load" />

    <SubscriptionConfigDrawer
      v-model="drawerOpen"
      :subscription="editing"
      :saving="saving"
      @save="handleDrawerSave"
    />

    <!-- Source Entries Drawer -->
    <SubscriptionEntriesDrawer
      v-model="entriesDrawerOpen"
      :subscription="viewingEntriesSub"
    />

    <!-- Confirm Remove Modal -->
    <ConfirmModal
      v-model="confirmDeleteOpen"
      :title="t('subscriptions.deleteConfirmTitle')"
      :message="pendingDeleteSubscription ? t('subscriptions.deleteConfirmDesc', { name: displayName(pendingDeleteSubscription.name, uiText('未命名订阅', 'Unnamed subscription'), pendingDeleteSubscription.id) }) : ''"
      :confirm-text="t('common.delete')"
      :cancel-text="t('common.cancel')"
      tone="danger"
      :loading="deleting"
      @confirm="handleConfirmDelete"
    />
  </section>
</template>

<style scoped>
@media (max-width: 48rem), (pointer: coarse) {
  form :is(.btn, .select, .input), nav .btn { min-height: 2.75rem; }
  form :is(.select, input) { font-size: 1rem; }
}
@media (min-width: 64rem) {
  .sources :deep(.source-grid) {
    grid-template-columns: minmax(0, 1.2fr) 6rem 4rem minmax(0, 1fr) 20rem;
    gap: .75rem;
    align-items: center;
  }
}
</style>
