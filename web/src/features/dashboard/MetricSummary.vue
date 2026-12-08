<script setup lang="ts">
import { computed } from 'vue'
import {
  DocumentDuplicateIcon,
  ServerStackIcon,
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
].map(card => ({ ...card, metric: props.metrics[card.key] })))
</script>

<template>
  <div class="grid gap-2.5 grid-cols-2 lg:grid-cols-4" data-testid="metric-summary-grid">
    <button
      v-for="card in cards"
      :key="card.key"
      type="button"
      class="csp-metric-tile w-full min-w-0 p-3 flex flex-col justify-between gap-1.5 text-left hover:border-primary/45 touch-manipulation"
      :data-testid="`metric-card-${card.key}`"
      :aria-busy="card.metric.status === 'loading'"
      @click="emit('navigate', card.route)"
    >
      <div class="flex items-start justify-between gap-2 w-full">
        <span class="text-xs font-medium text-base-content/70 break-words">{{ card.label }}</span>
        <component :is="card.icon" class="w-4 h-4 shrink-0 text-primary/85" aria-hidden="true" />
      </div>

      <div class="csp-metric-value flex flex-wrap items-baseline gap-1.5 min-h-7" aria-live="polite">
        <span
          v-if="card.metric.status === 'loading' || card.metric.status === 'idle'"
          class="loading loading-spinner loading-xs text-primary"
          :data-testid="`metric-loading-${card.key}`"
        >
          <span class="sr-only">{{ uiText('正在加载', 'Loading') }}</span>
        </span>
        <span
          v-else-if="card.metric.status === 'error' && !card.metric.isStale"
          class="flex items-center gap-1 text-error text-xs font-medium"
          :data-testid="`metric-error-${card.key}`"
        >
          <ExclamationTriangleIcon class="w-3.5 h-3.5 shrink-0" aria-hidden="true" />
          {{ uiText('数据不可用', 'Unavailable') }}
        </span>
        <template v-else>
          <span class="text-xl sm:text-2xl font-semibold tracking-tight text-base-content tabular-nums" :data-testid="`metric-value-${card.key}`">
            {{ card.metric.value }}
          </span>
          <span v-if="card.metric.isStale" class="badge badge-warning badge-xs" :data-testid="`metric-stale-${card.key}`">
            {{ uiText('缓存', 'Stale') }}
          </span>
        </template>
      </div>

      <span
        v-if="card.metric.error"
        class="text-[11px] text-error whitespace-pre-wrap break-words [overflow-wrap:anywhere]"
        :data-testid="`metric-error-detail-${card.key}`"
      >
        {{ card.metric.isStale ? uiText('刷新失败，保留先前值：', 'Refresh failed; showing the previous count: ') : '' }}{{ card.metric.error }}
      </span>

      <div
        v-if="card.key === 'nodes'"
        class="flex flex-col items-start gap-0.5 text-[11px] text-base-content/65"
        data-testid="metric-active-nodes"
        aria-live="polite"
      >
        <span v-if="metrics.activeNodes.status === 'loading' || metrics.activeNodes.status === 'idle'" data-testid="metric-loading-activeNodes">
          {{ uiText('活跃子集：加载中…', 'Active subset: loading…') }}
        </span>
        <span v-else-if="metrics.activeNodes.value !== null" class="flex flex-wrap items-center gap-1">
          {{ uiText('活跃子集', 'Active subset') }}
          <span class="font-medium text-base-content tabular-nums" data-testid="metric-value-activeNodes">{{ metrics.activeNodes.value }}</span>
          <span v-if="metrics.activeNodes.isStale" class="badge badge-warning badge-xs" data-testid="metric-stale-activeNodes">{{ uiText('缓存', 'Stale') }}</span>
        </span>
        <span v-else class="text-warning" data-testid="metric-error-activeNodes">{{ uiText('活跃子集：数据不可用', 'Active subset: unavailable') }}</span>
        <span
          v-if="metrics.activeNodes.error"
          class="text-warning whitespace-pre-wrap break-words [overflow-wrap:anywhere]"
          data-testid="metric-error-detail-activeNodes"
        >
          {{ metrics.activeNodes.error }}
        </span>
        <span class="text-[10px] text-primary/90 break-words">{{ t('dashboard.nodesScopeEnabled') }}</span>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-x-2 gap-y-0.5 pt-1 border-t border-[var(--csp-border)] text-[11px] text-base-content/60">
        <span class="break-words">{{ card.description }}</span>
        <time v-if="card.metric.syncedAt" :datetime="card.metric.syncedAt" class="tabular-nums text-[10px]">
          {{ uiText('同步于', 'Synced') }} {{ new Date(card.metric.syncedAt).toLocaleTimeString() }}
        </time>
      </div>
    </button>
  </div>
</template>
