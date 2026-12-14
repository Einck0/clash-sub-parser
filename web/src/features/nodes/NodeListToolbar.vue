<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  ArrowPathIcon,
  BoltIcon,
  AdjustmentsHorizontalIcon,
  MagnifyingGlassIcon,
} from '@heroicons/vue/24/outline'
import PageToolbar from '../../ui/PageToolbar.vue'
import { SUPPORTED_NODE_PROTOCOLS, healthFilterLabel as healthLabel, riskFilterLabel as riskLabel } from './nodeView'
import { IP_RISK_BANDS } from '../policy/policyTypes'
import { t } from '../../locales'
import { uiText } from '../../locales/redesign'
import { toastStore } from '../../ui/toast'
import { parseSpeedMinimum } from './useNodes'

const props = defineProps<{
  total: number
  itemsCount: number
  canSelectPage: boolean
  initialLoaded: boolean
  loading: boolean
  failed: boolean
  page: number
  pageSize: number
  pageCount: number
  protocolFilter: string
  healthFilter: string
  riskBandFilter?: string
  riskScoreMax?: string
  speedMin?: string
  subscriptionId?: string
  activeOnly?: boolean
  latencyMaxMs?: string
  speedStatus?: string
  subscriptionOptions?: { id: string; label: string }[]
  subscriptionStatus?: 'idle' | 'loading' | 'ready' | 'error'
  searchQuery: string
  activeChips: { key: string; label: string }[]
  healthCounts: {
    all: number | null
    probing: number | null
    healthy: number | null
    unhealthy: number | null
    unknown: number | null
  }
  isAllVisibleSelected: boolean
  selectedCount: number
  visibleSelectedCount: number
  submittingProbes?: boolean
}>()

const emit = defineEmits<{
  (e: 'update:protocolFilter', proto: string): void
  (e: 'update:healthFilter', health: string): void
  (e: 'update:riskBandFilter', band: string): void
  (e: 'update:riskScoreMax', score: string): void
  (e: 'update:speedMin', speed: string): void
  (e: 'update:subscriptionId', id: string): void
  (e: 'retry-subscriptions'): void
  (e: 'update:activeOnly', active: boolean): void
  (e: 'update:latencyMaxMs', latency: string): void
  (e: 'update:speedStatus', status: string): void
  (e: 'reset-filters'): void
  (e: 'update:searchQuery', query: string): void
  (e: 'refresh'): void
  (e: 'search-submit'): void
  (e: 'toggle-select-all-visible'): void
  (e: 'clear-selection'): void
  (e: 'clear-invisible-selections'): void
  (e: 'probe-selected'): void
  (e: 'probe-all'): void
  (e: 'page-change', page: number): void
  (e: 'page-size-change', size: number): void
}>()

function changeSpeedMinimum(event: Event) {
  const input = event.target as HTMLInputElement
  const speed = parseSpeedMinimum(input.value)
  if (input.validity.badInput || (input.value !== '' && speed === '')) {
    input.value = props.speedMin ?? ''
    toastStore.push({ tone: 'error', message: uiText('请输入大于或等于 0 的有限测速值。', 'Enter a finite speed of zero or more.') })
    return
  }
  input.value = speed
  emit('update:speedMin', speed)
}

const advancedOpen = ref(false)
const filterButton = ref<HTMLButtonElement | null>(null)
function dismissFilters() {
  advancedOpen.value = false
  filterButton.value?.focus()
}
const paginationRef = ref<HTMLElement | null>(null)
function restorePaginationFocus(previous: HTMLElement | null, origin: 'top' | 'bottom') {
  const pagination = paginationRef.value
  if (!pagination) return
  const active = document.activeElement
  if (active instanceof HTMLElement && active !== document.body && active !== previous && active.isConnected) return
  const ownedFocus = previous !== null && pagination.contains(previous)
  if (origin === 'top' && !ownedFocus) return
  const target = ownedFocus && !previous.matches(':disabled')
    ? previous : pagination.querySelector<HTMLElement>('[data-testid="node-page-status"]')
  target?.focus({ preventScroll: true })
  // Origin is supplied by the control; pointer focus policy cannot imply it.
  if (origin === 'bottom') pagination.scrollIntoView?.({ block: 'start' })
}
defineExpose({ restorePaginationFocus })

function clearChip(key: string) {
  if (key === 'protocol') emit('update:protocolFilter', 'all')
  else if (key === 'health') emit('update:healthFilter', 'all')
  else if (key === 'risk') emit('update:riskBandFilter', 'all')
  else if (key === 'score') emit('update:riskScoreMax', '')
  else if (key === 'speed') emit('update:speedMin', '')
  else if (key === 'subscription') emit('update:subscriptionId', '')
  else if (key === 'active') emit('update:activeOnly', false)
  else if (key === 'latency') emit('update:latencyMaxMs', '')
  else if (key === 'speedStatus') emit('update:speedStatus', 'all')
  else { emit('update:searchQuery', ''); emit('search-submit') }
}

const totalBadgeText = computed(() => {
  if (props.failed) return uiText('列表读取失败', 'List unavailable')
  if (!props.initialLoaded) return uiText('正在读取节点…', 'Loading nodes…')
  const start = props.itemsCount === 0 ? 0 : (props.page - 1) * props.pageSize + 1
  const end = props.itemsCount === 0 ? 0 : Math.min(props.total, start + props.itemsCount - 1)
  return uiText(`第 ${start}–${end} 项 / 共 ${props.total} 个匹配节点`, `${start}–${end} of ${props.total} matching nodes`)
})

const pageInput = ref(String(props.page))
watch(() => props.page, value => { pageInput.value = String(value) })
function jumpToPage() {
  const value = /^[1-9]\d*$/.test(pageInput.value) ? Number(pageInput.value) : NaN
  if (!Number.isSafeInteger(value) || value > props.pageCount) {
    toastStore.push({ tone: 'warning', message: uiText(`请输入 1 到 ${props.pageCount} 的页码。`, `Enter a page from 1 to ${props.pageCount}.`) })
    pageInput.value = String(props.page)
    return
  }
  emit('page-change', value)
}
</script>

<template>
  <div class="node-tools space-y-4">
    <PageToolbar :title="uiText('节点', 'Nodes')">
      <template #actions>
        <button
          class="btn csp-btn-subtle btn-sm btn-square touch-manipulation"
          type="button"
          :title="t('common.refresh')"
          :aria-label="t('common.refresh')"
          data-testid="node-list-reload"
          :disabled="loading"
          :aria-busy="loading"
          @click="$emit('refresh')"
        >
          <ArrowPathIcon class="size-4" :class="{ 'animate-spin': loading }" />
        </button>
        <button type="button" data-testid="probe-all-btn" class="btn csp-btn-subtle btn-sm" :disabled="submittingProbes" @click="$emit('probe-all')">
          {{ uiText('检测全部', 'Probe all') }}
        </button>
        <button
          type="button"
          data-testid="probe-selected-btn"
          class="btn btn-primary btn-sm gap-1"
          :disabled="selectedCount === 0 || submittingProbes || loading"
          :title="selectedCount === 0 ? t('nodes.noNodeSelected') : t('nodes.probeSelected')"
          @click="$emit('probe-selected')"
        >
          <BoltIcon class="size-4" />
          {{ uiText('检测所选', 'Probe selected') }}
          <span v-if="selectedCount > 0" class="tabular-nums">({{ selectedCount }})</span>
        </button>
      </template>
    </PageToolbar>

    <div class="csp-control-surface space-y-3">
      <div class="flex flex-wrap items-center gap-2">
        <label class="relative w-full min-w-0 sm:w-auto sm:flex-[1_1_14rem] lg:max-w-96">
          <MagnifyingGlassIcon class="pointer-events-none absolute left-3 top-1/2 z-1 size-4 -translate-y-1/2 text-[var(--csp-text-muted)]" />
          <span class="sr-only">{{ uiText('搜索节点', 'Search nodes') }}</span>
          <input
            :value="searchQuery"
            data-testid="node-search-input"
            type="search"
            :placeholder="t('nodes.searchPlaceholder')"
            class="input input-sm w-full pl-9"
            @input="$emit('update:searchQuery', ($event.target as HTMLInputElement).value)"
            @keydown.enter="$emit('search-submit')"
          />
        </label>
        <select
          :value="healthFilter"
          data-testid="node-health-filter"
          :aria-label="uiText('按节点状态筛选', 'Filter by node health')"
          class="select select-sm min-w-0 w-auto grow sm:grow-0"
          @change="$emit('update:healthFilter', ($event.target as HTMLSelectElement).value)"
        >
          <option value="all">{{ healthLabel('all') }}</option>
          <option value="healthy">{{ healthLabel('healthy') }}</option>
          <option value="unhealthy">{{ healthLabel('unhealthy') }}</option>
          <option value="unknown">{{ healthLabel('unknown') }}</option>
        </select>
        <button
          type="button"
          ref="filterButton"
          data-testid="node-advanced-filters-toggle"
          class="btn btn-sm"
          :class="advancedOpen ? 'btn-soft btn-primary' : 'csp-btn-subtle'"
          :aria-expanded="advancedOpen"
          aria-controls="node-advanced-filters"
          @click="advancedOpen = !advancedOpen"
        >
          <AdjustmentsHorizontalIcon class="size-4" />
          {{ uiText('筛选与统计', 'Filters & counts') }}
        </button>
      </div>

      <!-- Active Filter Chips -->
      <div v-if="activeChips.length" class="flex flex-wrap gap-1.5 items-center" data-testid="node-active-filter-chips">
        <button v-for="chip in activeChips" :key="chip.key" type="button" class="btn btn-xs btn-soft h-auto min-h-6 max-w-full whitespace-normal break-words [overflow-wrap:anywhere]" :aria-label="uiText(`移除筛选 ${chip.label}`, `Remove filter ${chip.label}`)" @click="clearChip(chip.key)">{{ chip.label }} <span aria-hidden="true">×</span></button>
        <button type="button" class="btn btn-ghost btn-xs" data-testid="node-reset-filters" @click="$emit('reset-filters')">{{ uiText('重置筛选', 'Reset filters') }}</button>
      </div>

      <!-- Opt-in Advanced Filters & Counts -->
      <div v-show="advancedOpen" id="node-advanced-filters" class="space-y-3 pt-3 border-t border-[var(--csp-border)]" data-testid="node-filter-details" @keydown.esc.stop="dismissFilters">
        <div data-testid="node-protocol-filter" class="flex flex-wrap items-center gap-1 text-xs" role="group" :aria-label="uiText('协议筛选', 'Filter by protocol')">
          <button type="button" class="btn btn-xs font-mono" :class="protocolFilter === 'all' ? 'btn-primary' : 'btn-ghost bg-[var(--csp-surface-muted)]'" :aria-pressed="protocolFilter === 'all'" @click="$emit('update:protocolFilter', 'all')">{{ t('nodes.protocolAll') }}</button>
          <button v-for="proto in SUPPORTED_NODE_PROTOCOLS" :key="proto" type="button" class="btn btn-xs font-mono uppercase" :class="protocolFilter === proto ? 'btn-primary' : 'btn-ghost bg-[var(--csp-surface-muted)]'" :aria-pressed="protocolFilter === proto" @click="$emit('update:protocolFilter', proto)">{{ proto.toUpperCase() }}</button>
        </div>
        <div class="risk-fields grid sm:grid-cols-3 gap-3 text-xs" data-testid="node-risk-filters">
          <label class="flex items-center gap-1.5">
            <span>{{ uiText('IP 风险', 'IP risk') }}</span>
            <select :value="riskBandFilter || 'all'" data-testid="node-risk-band-filter" :aria-label="uiText('IP 风险等级', 'IP risk band')" class="select select-xs" @change="$emit('update:riskBandFilter', ($event.target as HTMLSelectElement).value)">
              <option value="all">{{ uiText('全部风险等级', 'All risk bands') }}</option>
              <option v-for="band in IP_RISK_BANDS" :key="band" :value="band">{{ riskLabel(band) }}</option>
            </select>
          </label>
          <label class="flex items-center gap-1.5">
            <span>{{ uiText('分数上限', 'Maximum score') }}</span>
            <input :value="riskScoreMax" type="number" min="0" max="100" step="1" :placeholder="uiText('不限', 'Any')" class="input input-xs w-20" data-testid="node-risk-score-max" :aria-label="uiText('风险分数上限', 'Maximum risk score')" @change="$emit('update:riskScoreMax', ($event.target as HTMLInputElement).value)" />
          </label>
          <label class="flex items-center gap-1.5">
            <span>{{ uiText('最低测速 (KiB/s)', 'Minimum speed (KiB/s)') }}</span>
            <input
              :value="speedMin" type="number" min="0" step="any" :placeholder="uiText('不限', 'Any')"
              class="input input-xs w-24" data-testid="node-speed-min" aria-describedby="node-speed-filter-help"
              @change="changeSpeedMinimum"
            />
          </label>
          <span id="node-speed-filter-help" class="text-[11px] text-base-content/60">{{ uiText('留空不限。设置下限只筛选当前连接已保存的最新测速；失败、失效或未测速的节点不匹配，不会发起测速。', 'Leave blank for any speed. A minimum uses only the latest saved speed for this connection; failed, stale or untested nodes do not match. No test is started.') }}</span>
          <span class="text-[11px] text-base-content/60">{{ uiText('未知表示当前无有效风险分数；分数上限不匹配未知。', 'Unknown means no valid current risk score; maximum-score filters exclude unknown scores.') }}</span>
          <label class="flex items-center gap-1.5">
            <span>{{ uiText('订阅来源', 'Subscription source') }}</span>
            <select :value="subscriptionId" data-testid="node-subscription-filter" :aria-label="uiText('按订阅来源筛选', 'Filter by subscription source')" class="select select-xs min-w-32" @change="$emit('update:subscriptionId', ($event.target as HTMLSelectElement).value)">
              <option value="">{{ uiText('全部来源', 'All sources') }}</option>
              <option v-if="subscriptionId && !subscriptionOptions?.some(source => source.id === subscriptionId)" :value="subscriptionId" disabled>{{ uiText('未知订阅', 'Unknown subscription') }}</option>
              <option v-for="source in subscriptionOptions || []" :key="source.id" :value="source.id">{{ source.label }}</option>
            </select>
          </label>
          <span v-if="subscriptionStatus === 'error'" role="status" data-testid="node-subscription-error" class="text-xs text-error">
            {{ uiText('未能读取订阅列表。', 'Could not load subscriptions.') }}
            <button type="button" class="btn btn-ghost btn-xs" @click="emit('retry-subscriptions')">{{ uiText('重试', 'Retry') }}</button>
          </span>
          <label class="flex items-center gap-1.5">
            <span>{{ uiText('延迟上限 (ms)', 'Maximum latency (ms)') }}</span>
            <input :value="latencyMaxMs" type="number" min="0" step="1" placeholder="—" class="input input-xs w-24" data-testid="node-latency-max-filter" :aria-label="uiText('延迟上限毫秒', 'Maximum latency in milliseconds')" @change="$emit('update:latencyMaxMs', ($event.target as HTMLInputElement).value)" />
          </label>
          <label class="active-filter flex min-h-11 items-center gap-2 cursor-pointer">
            <input type="checkbox" class="checkbox checkbox-primary checkbox-sm shrink-0" :checked="activeOnly" data-testid="node-active-filter" @change="$emit('update:activeOnly', ($event.target as HTMLInputElement).checked)" />
            <span>{{ uiText('仅活跃', 'Active only') }}</span>
          </label>
          <label class="flex items-center gap-1.5">
            <span>{{ uiText('测速状态', 'Speed status') }}</span>
            <select :value="speedStatus || 'all'" data-testid="node-speed-status-filter" class="select select-xs" :aria-label="uiText('按测速状态筛选', 'Filter by speed measurement status')" @change="$emit('update:speedStatus', ($event.target as HTMLSelectElement).value)">
              <option value="all">{{ uiText('不限', 'Any') }}</option>
              <option value="measured">{{ uiText('有当前有效测速', 'Current valid speed') }}</option>
              <option value="unmeasured">{{ uiText('无当前有效测速', 'No current valid speed') }}</option>
            </select>
          </label>
        </div>

        <div
          data-testid="node-health-pills"
          class="flex flex-wrap items-center gap-1.5 text-xs"
          role="group"
          :aria-label="uiText('节点状态筛选', 'Filter by node health')"
        >
          <span class="text-[var(--csp-text-muted)] mr-0.5 font-medium">{{ uiText('节点状态', 'Health') }}</span>
          <button
            type="button"
            data-testid="node-health-pill-all"
            class="btn btn-xs rounded-full"
            :class="healthFilter === 'all' ? 'btn-primary' : 'btn-ghost bg-[var(--csp-surface-muted)]'"
            :aria-pressed="healthFilter === 'all'"
            @click="$emit('update:healthFilter', 'all')"
          >
            {{ healthLabel('all') }} · {{ healthCounts.all ?? '—' }}
          </button>
          <button
            type="button"
            data-testid="node-health-pill-healthy"
            class="btn btn-xs rounded-full"
            :class="healthFilter === 'healthy' ? 'btn-success' : 'btn-ghost bg-[var(--csp-surface-muted)]'"
            :aria-pressed="healthFilter === 'healthy'"
            @click="$emit('update:healthFilter', 'healthy')"
          >
            {{ healthLabel('healthy') }} · {{ healthCounts.healthy ?? '—' }}
          </button>
          <button
            type="button"
            data-testid="node-health-pill-unhealthy"
            class="btn btn-xs rounded-full"
            :class="healthFilter === 'unhealthy' ? 'btn-error' : 'btn-ghost bg-[var(--csp-surface-muted)]'"
            :aria-pressed="healthFilter === 'unhealthy'"
            @click="$emit('update:healthFilter', 'unhealthy')"
          >
            {{ healthLabel('unhealthy') }} · {{ healthCounts.unhealthy ?? '—' }}
          </button>
          <button
            type="button"
            data-testid="node-health-pill-unknown"
            class="btn btn-xs rounded-full"
            :class="healthFilter === 'unknown' ? 'btn-neutral' : 'btn-ghost bg-[var(--csp-surface-muted)]'"
            :aria-pressed="healthFilter === 'unknown'"
            @click="$emit('update:healthFilter', 'unknown')"
          >
            {{ healthLabel('unknown') }} · {{ healthCounts.unknown ?? '—' }}
          </button>
          <span class="text-[var(--csp-text-muted)]">{{ uiText('统计不受状态选择或分页影响。— 表示统计暂不可用。', 'Counts exclude the health and page filters. — means counts are unavailable.') }}</span>
        </div>
      </div>

    </div>
    <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-[var(--csp-text-muted)]">
      <h2 id="nodes-title" class="csp-section-title text-base-content">{{ t('nodes.title') }}</h2>
      <span data-testid="nodes-scope-badge">{{ t('nodes.scopeEnabledBadge') }}</span>
      <span class="font-medium tabular-nums text-base-content sm:ml-auto" data-testid="nodes-total-badge">{{ totalBadgeText }}</span>
    </div>
    <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
        <div
          data-testid="node-selection-toolbar"
          class="flex flex-wrap items-center gap-2"
        >
          <label class="flex items-center gap-1.5 cursor-pointer text-xs font-medium select-none">
            <input
              type="checkbox"
              data-testid="select-all-visible-checkbox"
              class="checkbox checkbox-primary checkbox-sm"
              :checked="isAllVisibleSelected"
              :disabled="loading || !canSelectPage"
              :indeterminate="visibleSelectedCount > 0 && !isAllVisibleSelected"
              :aria-label="uiText('选择本页可检测节点', 'Select eligible nodes on this page')"
              @change="$emit('toggle-select-all-visible')"
            />
            <span>{{ uiText('选择本页可检测节点', 'Select eligible nodes on this page') }}</span>
          </label>

          <span
            data-testid="selected-count-badge"
            class="badge badge-xs h-auto max-w-full whitespace-normal break-words py-0.5 tabular-nums text-[11px]"
            :class="selectedCount > 0 ? 'badge-primary' : 'badge-ghost'"
          >
            {{ t('nodes.selectedCount', { count: selectedCount }) }}
            <span v-if="selectedCount > 0 && selectedCount !== visibleSelectedCount" class="opacity-80 font-normal ml-1">
              ({{ uiText('本页之外', 'Outside this page') }}: {{ selectedCount - visibleSelectedCount }})
            </span>
          </span>

          <button
            v-if="selectedCount > 0"
            type="button"
            data-testid="clear-selection-btn"
            class="btn btn-ghost btn-xs text-base-content/60 hover:text-base-content"
            @click="$emit('clear-selection')"
          >
            {{ t('nodes.clearSelection') }}
          </button>

          <button
            v-if="selectedCount > visibleSelectedCount"
            type="button"
            data-testid="clear-invisible-selection-btn"
            class="btn btn-ghost btn-xs text-warning hover:text-warning"
            :disabled="loading || failed"
            :title="uiText('清除不在当前页的所选节点', 'Clear selected nodes that are not on this page')"
            @click="$emit('clear-invisible-selections')"
          >
            {{ uiText('清除页外所选', 'Clear off-page selection') }} ({{ selectedCount - visibleSelectedCount }})
          </button>
        </div>

        <nav ref="paginationRef" class="flex flex-wrap items-center gap-1.5 text-xs" :aria-label="uiText('节点分页', 'Node pages')" data-testid="node-pagination" :aria-busy="loading">
          <p class="tabular-nums text-base-content/70 mr-1" role="status" aria-live="polite" data-testid="node-page-status" tabindex="-1">
            {{ !initialLoaded || failed ? totalBadgeText : uiText(`第 ${page} / ${pageCount} 页`, `Page ${page} of ${pageCount}`) }}
          </p>
          <label class="flex items-center gap-1">
            <span class="text-base-content/60">{{ uiText('每页', 'Per page') }}</span>
            <select :value="pageSize" class="select select-xs w-16" data-testid="node-page-size" :disabled="loading" @change="$emit('page-size-change', Number(($event.target as HTMLSelectElement).value))">
              <option :value="25">25</option><option :value="50">50</option><option :value="100">100</option>
            </select>
          </label>
          <button type="button" class="btn csp-btn-subtle btn-xs" data-testid="node-page-previous" :disabled="loading || !initialLoaded || page <= 1" @click="$emit('page-change', page - 1)">{{ uiText('上一页', 'Previous') }}</button>
          <button type="button" class="btn csp-btn-subtle btn-xs" data-testid="node-page-next" :disabled="loading || !initialLoaded || page >= pageCount" @click="$emit('page-change', page + 1)">{{ uiText('下一页', 'Next') }}</button>
          <form class="flex items-center gap-1" @submit.prevent="jumpToPage">
            <label class="sr-only" for="node-page-jump">{{ uiText('跳转页码', 'Go to page') }}</label>
            <input id="node-page-jump" v-model="pageInput" data-testid="node-page-jump" type="text" inputmode="numeric" class="input input-xs w-14 font-mono" :disabled="loading || !initialLoaded || failed" />
            <button type="submit" class="btn btn-xs btn-ghost" data-testid="node-page-go" :disabled="loading || !initialLoaded || failed">{{ uiText('跳转', 'Go') }}</button>
          </form>
        </nav>
      </div>
    <p v-if="submittingProbes" role="status" class="text-xs text-base-content/70">{{ uiText('正在提交检测，请勿重复操作…', 'Submitting probes. Please wait…') }}</p>
  </div>
</template>

<style scoped>
.risk-fields label:not(.active-filter) { min-width: 0; align-items: stretch; flex-direction: column; }
.risk-fields label :is(.input, .select) { width: 100%; min-width: 0; min-height: 2rem; font-size: .8125rem; }
.risk-fields > span { grid-column: 1 / -1; color: var(--csp-text-muted); font-size: .75rem; }
.node-tools nav { scroll-margin-top: var(--csp-sticky-top); }
@media (max-width: 40rem), (pointer: coarse) {
  .node-tools :is(button, input:not([type=checkbox]), select) { min-height: 2.25rem; }
}
</style>
