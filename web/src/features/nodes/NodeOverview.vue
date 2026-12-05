<script setup lang="ts">
import { computed } from 'vue'
import { ArrowPathIcon, CheckCircleIcon, ExclamationTriangleIcon, ServerStackIcon } from '@heroicons/vue/24/outline'
import { uiText } from '../../locales/redesign'
import type { NodeHealthSummary } from './useNodes'

const props = defineProps<{
  total: number
  summary: NodeHealthSummary | null
  loading: boolean
  refreshing: boolean
  filterSummary: string
}>()

const healthyPercent = computed(() => {
  if (!props.summary) return null
  if (!props.summary.all) return 0
  return Math.round((props.summary.healthy / props.summary.all) * 100)
})
</script>

<template>
  <section class="csp-node-overview csp-data-surface" aria-labelledby="node-overview-title" data-testid="node-overview">
    <div class="csp-node-overview-header">
      <div class="flex items-start gap-3 min-w-0">
        <div class="csp-node-overview-icon" aria-hidden="true"><ServerStackIcon class="w-5 h-5" /></div>
        <div class="min-w-0">
          <p class="csp-eyebrow">{{ uiText('节点库存', 'Node inventory') }}</p>
          <h2 id="node-overview-title" class="text-lg sm:text-xl font-semibold tracking-tight">{{ uiText('可观测的节点台账', 'Observable node ledger') }}</h2>
          <p class="csp-page-description mt-1">{{ uiText('按服务端分页读取节点，并保留最近检测证据、资格与历史状态。', 'Server pagination keeps the ledger responsive while preserving eligibility, current evidence, and history.') }}</p>
        </div>
      </div>
      <div class="csp-refresh-state flex items-center gap-2 shrink-0" role="status" :aria-busy="props.refreshing">
        <ArrowPathIcon class="w-4 h-4" :class="{ 'animate-spin': props.refreshing }" />
        <span>{{ props.refreshing ? uiText('正在同步', 'Syncing') : uiText('已同步', 'Synced') }}</span>
      </div>
    </div>

    <div class="csp-node-metrics" :aria-label="uiText('节点健康摘要', 'Node health summary')">
      <div class="csp-node-metric">
        <span class="csp-metric-label">{{ uiText('节点总数', 'Total nodes') }}</span>
        <strong class="csp-metric-value">{{ props.loading && !props.summary ? '—' : props.total }}</strong>
        <span class="csp-metric-detail">{{ uiText('当前查询范围', 'Current query scope') }}</span>
      </div>
      <div class="csp-node-metric csp-node-metric-positive">
        <span class="csp-metric-label"><CheckCircleIcon class="w-3.5 h-3.5" />{{ uiText('正常', 'Healthy') }}</span>
        <strong class="csp-metric-value">{{ props.summary?.healthy ?? '—' }}</strong>
        <span class="csp-metric-detail">{{ healthyPercent === null ? '—' : `${healthyPercent}%` }} {{ uiText('最近证据', 'with recent evidence') }}</span>
      </div>
      <div class="csp-node-metric csp-node-metric-warning">
        <span class="csp-metric-label"><ExclamationTriangleIcon class="w-3.5 h-3.5" />{{ uiText('异常', 'Unhealthy') }}</span>
        <strong class="csp-metric-value">{{ props.summary?.unhealthy ?? '—' }}</strong>
        <span class="csp-metric-detail">{{ uiText('需要查看详情', 'Needs inspection') }}</span>
      </div>
      <div class="csp-node-metric">
        <span class="csp-metric-label">{{ uiText('未知或待检测', 'Unknown or pending') }}</span>
        <strong class="csp-metric-value">{{ props.summary?.unknown ?? '—' }}</strong>
        <span class="csp-metric-detail">{{ props.summary?.probing ?? '—' }} {{ uiText('检测中', 'probing') }}</span>
      </div>
    </div>

    <p v-if="props.filterSummary" class="csp-filter-context" data-testid="node-filter-context">
      <span>{{ uiText('当前筛选', 'Active filters') }}</span>
      <strong>{{ props.filterSummary }}</strong>
    </p>
  </section>
</template>
