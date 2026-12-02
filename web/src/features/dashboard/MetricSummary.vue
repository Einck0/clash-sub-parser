<script setup lang="ts">
import { computed } from 'vue'
import {
  DocumentDuplicateIcon,
  ServerStackIcon,
  BoltIcon,
  CpuChipIcon,
  ShieldCheckIcon,
  ExclamationTriangleIcon,
} from '@heroicons/vue/24/outline'
import { t, uiText } from '../../locales'
import type { DashboardMetrics } from './dashboardTypes'

const props = defineProps<{ metrics: DashboardMetrics }>()
const emit = defineEmits<{ (e: 'navigate', routeName: string): void }>()
const cards = computed(() => [
  { key: 'subscriptions' as const, route: 'subscriptions', icon: DocumentDuplicateIcon,
    label: uiText('订阅源', 'Subscriptions'), description: uiText('已配置上游源', 'Configured upstreams') },
  { key: 'nodes' as const, route: 'nodes', icon: ServerStackIcon,
    label: uiText('节点总数', 'Nodes'), description: uiText('进入列表查看检测结果', 'Open the list for connectivity results') },
  { key: 'policies' as const, route: 'policy', icon: CpuChipIcon,
    label: uiText('策略组', 'Policy groups'), description: uiText('管理节点来源与故障转移', 'Manage sources and failover') },
  { key: 'rules' as const, route: 'rules', icon: ShieldCheckIcon,
    label: uiText('分流规则', 'Routing Rules'), description: uiText('域名与IP分流规则', 'Domain & IP rules') },
  { key: 'probes' as const, route: 'nodes', icon: BoltIcon,
    label: uiText('检测记录', 'Probe history'), description: uiText('已发起的检查，不代表健康节点数', 'Checks started, not a count of healthy nodes') },
].map(card => ({ ...card, metric: props.metrics[card.key] })))
</script>

<template>
  <div class="divide-y divide-base-300 border-y border-base-300" data-testid="metric-summary-grid">
    <button
      v-for="card in cards"
      :key="card.key"
      type="button"
      class="w-full min-w-0 grid grid-cols-[minmax(8rem,1fr)_auto] items-center text-left gap-x-4 gap-y-1 py-4 px-2 hover:bg-base-200/50 touch-manipulation"
      :data-testid="`metric-card-${card.key}`"
      :aria-busy="card.metric.status === 'loading'"
      @click="emit('navigate', card.route)"
    >
      <span class="flex items-start justify-between gap-2">
        <span class="text-xs font-medium text-base-content/70 break-words">{{ card.label }}</span>
        <component :is="card.icon" class="w-5 h-5 shrink-0 text-primary" aria-hidden="true" />
      </span>
      <span class="flex flex-wrap items-baseline justify-end gap-2 min-h-9 row-span-2" aria-live="polite">
        <span v-if="card.metric.status === 'loading' || card.metric.status === 'idle'"
          class="loading loading-spinner loading-sm text-primary" :data-testid="`metric-loading-${card.key}`">
          <span class="sr-only">{{ uiText('正在加载', 'Loading') }}</span>
        </span>
        <span v-else-if="card.metric.status === 'error' && !card.metric.isStale"
          class="flex items-center gap-1 text-error text-xs font-medium" :data-testid="`metric-error-${card.key}`">
          <ExclamationTriangleIcon class="w-4 h-4 shrink-0" aria-hidden="true" />
          {{ uiText('数据不可用', 'Unavailable') }}
        </span>
        <template v-else>
          <span class="text-xl sm:text-2xl font-semibold text-base-content" :data-testid="`metric-value-${card.key}`">
            {{ card.metric.value }}
          </span>
          <span v-if="card.metric.isStale" class="badge badge-warning badge-xs" :data-testid="`metric-stale-${card.key}`">
            {{ uiText('缓存', 'Stale') }}
          </span>
        </template>
      </span>
      <span v-if="card.metric.error" class="text-[11px] text-error whitespace-pre-wrap break-words [overflow-wrap:anywhere]" :data-testid="`metric-error-detail-${card.key}`">
        {{ card.metric.isStale ? uiText('刷新失败，保留先前值：', 'Refresh failed; showing the previous count: ') : '' }}{{ card.metric.error }}
      </span>

      <span v-if="card.key === 'nodes'" class="flex flex-col items-start gap-1 text-xs text-base-content/65" data-testid="metric-active-nodes" aria-live="polite">
        <span v-if="metrics.activeNodes.status === 'loading' || metrics.activeNodes.status === 'idle'" data-testid="metric-loading-activeNodes">
          {{ uiText('活跃子集：加载中…', 'Active subset: loading…') }}
        </span>
        <span v-else-if="metrics.activeNodes.value !== null" class="flex flex-wrap items-center gap-1">
          {{ uiText('活跃子集', 'Active subset') }} <span data-testid="metric-value-activeNodes">{{ metrics.activeNodes.value }}</span>
          <span v-if="metrics.activeNodes.isStale" class="badge badge-warning badge-xs" data-testid="metric-stale-activeNodes">{{ uiText('缓存', 'Stale') }}</span>
        </span>
        <span v-else class="text-warning" data-testid="metric-error-activeNodes">{{ uiText('活跃子集：数据不可用', 'Active subset: unavailable') }}</span>
        <span v-if="metrics.activeNodes.error" class="text-warning whitespace-pre-wrap break-words [overflow-wrap:anywhere]" data-testid="metric-error-detail-activeNodes">{{ metrics.activeNodes.error }}</span>
        <span class="text-[10px] text-primary break-words">{{ t('dashboard.nodesScopeEnabled') }}</span>
      </span>
      <time v-if="card.metric.syncedAt" :datetime="card.metric.syncedAt" class="text-[11px] text-base-content/60 tabular-nums">{{ uiText('同步于', 'Synced') }} {{ new Date(card.metric.syncedAt).toLocaleTimeString() }}</time>
      <span class="text-xs text-base-content/60 break-words">{{ card.description }}</span>
    </button>
  </div>
</template>
