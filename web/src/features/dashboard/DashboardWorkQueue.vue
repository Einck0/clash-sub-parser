<script setup lang="ts">
import { computed } from 'vue'
import { ArrowPathIcon, ArrowRightIcon, ExclamationTriangleIcon } from '@heroicons/vue/24/outline'
import { uiText } from '../../locales'
import type { DashboardMetrics } from './dashboardTypes'

type MetricKey = keyof DashboardMetrics

const props = defineProps<{
  metrics: DashboardMetrics
  retrying?: Partial<Record<MetricKey, boolean>>
}>()
const emit = defineEmits<{
  (event: 'navigate', routeName: string): void
  (event: 'retry', key: MetricKey): void
}>()

const entries: Array<{ key: MetricKey; routeName: string; label: string; description: string }> = [
  {
    key: 'subscriptions',
    routeName: 'subscriptions',
    label: uiText('订阅源', 'Subscriptions'),
    description: uiText('查看来源刷新状态', 'Review source refresh status'),
  },
  {
    key: 'nodes',
    routeName: 'nodes',
    label: uiText('节点库存', 'Node inventory'),
    description: uiText('检查当前节点和连通性', 'Inspect current nodes and connectivity'),
  },
  {
    key: 'policies',
    routeName: 'policy',
    label: uiText('策略组', 'Policy groups'),
    description: uiText('查看策略组配置', 'Review policy group configuration'),
  },
  {
    key: 'rules',
    routeName: 'rules',
    label: uiText('分流规则', 'Routing rules'),
    description: uiText('查看分流规则配置', 'Review routing rule configuration'),
  },
]

const actionable = computed(() => entries.filter(({ key }) => {
  const metric = props.metrics[key]
  return metric.status === 'error' || metric.isStale || metric.value === 0
}))

function itemStatus(key: MetricKey): string {
  const metric = props.metrics[key]
  if (props.retrying?.[key] || metric.status === 'loading') return uiText('正在重试…', 'Retrying…')
  if (metric.status === 'error') return metric.isStale
    ? uiText('刷新失败，显示缓存', 'Refresh failed; showing cached value')
    : uiText('读取失败', 'Read failed')
  return uiText('当前为空', 'Currently empty')
}
</script>

<template>
  <section class="csp-section space-y-3" aria-labelledby="overview-work-queue-title" data-testid="dashboard-work-queue">
    <div class="flex items-center justify-between gap-3">
      <h2 id="overview-work-queue-title" class="font-semibold text-sm">{{ uiText('需要处理', 'Needs attention') }}</h2>
      <span v-if="actionable.length" class="badge badge-warning badge-sm">{{ actionable.length }}</span>
    </div>
    <p v-if="!actionable.length" class="text-sm text-base-content/70" data-testid="dashboard-work-queue-empty">
      {{ uiText('概览数据已读取，没有待处理的统计项。', 'Overview data is available and no metric needs attention.') }}
    </p>
    <ul v-else class="space-y-2" data-testid="dashboard-work-queue-items">
      <li v-for="item in actionable" :key="item.key" class="rounded-xl border border-base-300 p-3 space-y-2">
        <div class="flex items-start gap-2">
          <ExclamationTriangleIcon class="mt-0.5 h-4 w-4 shrink-0 text-warning" aria-hidden="true" />
          <div class="min-w-0 flex-1">
            <p class="font-medium text-sm">{{ item.label }}</p>
            <p class="text-xs text-base-content/70">{{ itemStatus(item.key) }} · {{ item.description }}</p>
          </div>
        </div>
        <div class="flex flex-wrap gap-2 pl-6">
          <button type="button" class="btn btn-ghost btn-xs gap-1" :data-testid="`dashboard-work-queue-route-${item.key}`" @click="emit('navigate', item.routeName)">
            {{ uiText('打开', 'Open') }} <ArrowRightIcon class="h-3.5 w-3.5" aria-hidden="true" />
          </button>
          <button
            type="button"
            class="btn btn-outline btn-xs gap-1"
            :disabled="Boolean(props.retrying?.[item.key]) || props.metrics[item.key].status === 'loading'"
            :aria-busy="Boolean(props.retrying?.[item.key]) || props.metrics[item.key].status === 'loading'"
            :data-testid="`dashboard-work-queue-retry-${item.key}`"
            @click="emit('retry', item.key)"
          >
            <ArrowPathIcon class="h-3.5 w-3.5" :class="{ 'animate-spin': props.retrying?.[item.key] || props.metrics[item.key].status === 'loading' }" aria-hidden="true" />
            {{ props.retrying?.[item.key] || props.metrics[item.key].status === 'loading' ? uiText('读取中…', 'Reading…') : uiText('重试', 'Retry') }}
          </button>
        </div>
      </li>
    </ul>
  </section>
</template>
