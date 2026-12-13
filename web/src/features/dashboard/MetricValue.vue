<script setup lang="ts">
import { uiText } from '../../locales'
import type { MetricItem } from './dashboardTypes'

defineProps<{ metric: MetricItem; name: string }>()
</script>

<template>
  <span class="flex min-w-0 min-h-[calc(1.25em+1.25rem)] flex-col gap-1 [overflow-wrap:anywhere]" aria-live="polite">
    <span v-if="metric.status === 'loading' || metric.status === 'idle'" :data-testid="`metric-loading-${name}`"
          class="loading loading-dots loading-sm text-primary">
      <span class="sr-only">{{ uiText('正在读取', 'Loading') }}</span>
    </span>
    <span v-else-if="metric.value === null" class="text-sm text-error" :data-testid="`metric-error-${name}`">
      {{ uiText('数据不可用', 'Unavailable') }}
    </span>
    <span v-else class="inline-flex min-w-0 flex-wrap items-center gap-2 tabular-nums font-medium">
      <span :data-testid="`metric-value-${name}`">{{ metric.value }}</span>
      <span v-if="metric.isStale" class="text-xs text-warning" :data-testid="`metric-stale-${name}`">{{ uiText('缓存', 'Stale') }}</span>
    </span>
    <time v-if="metric.syncedAt" :datetime="metric.syncedAt" class="text-xs tabular-nums text-[var(--csp-text-muted)]">
      {{ uiText('同步于', 'Synced') }} {{ new Date(metric.syncedAt).toLocaleTimeString() }}
    </time>
    <span v-if="metric.error" class="text-error text-xs whitespace-pre-wrap" :data-testid="`metric-error-detail-${name}`">{{ metric.error }}</span>
  </span>
</template>
