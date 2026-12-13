<script setup lang="ts">
import { computed } from 'vue'
import { ArrowUpRightIcon, ChevronRightIcon, CpuChipIcon, DocumentDuplicateIcon, ShieldCheckIcon } from '@heroicons/vue/24/outline'
import { t, uiText } from '../../locales'
import type { DashboardMetrics } from './dashboardTypes'
import MetricValue from './MetricValue.vue'

const props = defineProps<{ metrics: DashboardMetrics; refreshing?: boolean }>()
const emit = defineEmits<{ navigate: [route: string] }>()
const rows = [
  { key: 'subscriptions', route: 'subscriptions', icon: DocumentDuplicateIcon },
  { key: 'policies', route: 'policy', icon: CpuChipIcon },
  { key: 'rules', route: 'rules', icon: ShieldCheckIcon },
] as const

const activeRatio = computed(() => {
  const { nodes, activeNodes } = props.metrics
  if (props.refreshing || nodes.isStale || activeNodes.isStale || nodes.status !== 'success' || activeNodes.status !== 'success') return null
  if (!nodes.value || activeNodes.value === null || activeNodes.value > nodes.value) return null
  return activeNodes.value / nodes.value
})
</script>

<template>
  <div data-testid="metric-summary-grid" class="grid gap-5 lg:grid-cols-[1.25fr_1fr]">
    <button type="button" class="csp-data-surface p-5 sm:p-6 flex flex-col text-left gap-6"
            data-testid="metric-card-nodes" :aria-busy="refreshing" @click="emit('navigate', 'nodes')">
      <span class="flex items-center justify-between w-full gap-3 text-[var(--csp-text-muted)]">
        <span class="csp-section-title text-base-content">{{ t('nav.nodes') }}</span>
        <span class="flex items-center gap-2 text-[13px] text-primary">
          {{ uiText('连通性结果', 'Connectivity results') }}<ArrowUpRightIcon class="size-4" />
        </span>
      </span>
      <span class="grid grid-cols-2 gap-4 w-full">
        <span class="flex flex-col gap-2 min-w-0">
          {{ uiText('节点总数', 'Total nodes') }}
          <MetricValue :metric="metrics.nodes" name="nodes" class="text-3xl sm:text-4xl" />
        </span>
        <span class="flex flex-col gap-2 min-w-0">
          {{ uiText('活跃节点', 'Active nodes') }}
          <MetricValue :metric="metrics.activeNodes" name="activeNodes" class="text-3xl sm:text-4xl" />
        </span>
      </span>
      <span data-testid="metric-active-nodes" class="mt-auto w-full min-h-9 space-y-2 text-[13px] text-[var(--csp-text-muted)]">
        <span v-if="activeRatio !== null" class="block rounded-full h-2 bg-base-300 overflow-hidden" aria-hidden="true">
          <span class="block h-full bg-primary rounded-full" :style="{ width: `${activeRatio * 100}%` }" />
        </span>
        <span class="flex flex-wrap items-center justify-between gap-1">
          {{ t('dashboard.nodesScopeEnabled') }}
          <span v-if="activeRatio !== null" data-testid="active-share" class="tabular-nums">
            {{ uiText('活跃占比', 'Active share') }} {{ (activeRatio * 100).toFixed(1) }}%
          </span>
        </span>
      </span>
    </button>
    <div class="csp-data-surface grid">
      <button v-for="row in rows" :key="row.key" type="button" :data-testid="`metric-card-${row.key}`"
              :aria-busy="metrics[row.key].status === 'loading'" @click="emit('navigate', row.route)"
              class="csp-ledger-row grid grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-3 p-4 sm:px-6 text-left">
        <component :is="row.icon" class="size-5 text-[var(--csp-text-muted)]" />
        <span class="flex flex-wrap gap-2 justify-between items-center">
          {{ t(`nav.${row.route}`) }}
          <MetricValue :metric="metrics[row.key]" :name="row.key" class="items-end text-right text-lg" />
        </span>
        <ChevronRightIcon class="size-4 text-[var(--csp-text-muted)]" />
      </button>
    </div>
  </div>
</template>

<style scoped>
button.csp-data-surface:hover { background: var(--csp-surface-tint); }
</style>
