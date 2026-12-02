<script setup lang="ts">
import { computed } from 'vue'
import { uiText } from '../../locales'
import type { ProbeRun } from './probeTypes'

const props = defineProps<{ run: ProbeRun; stale?: boolean }>()
const counts = computed(() => {
  const p = props.run.progress
  if (!props.run.progress_available || !p) return null
  const values = [p.pending, p.queued, p.running, p.completed, p.skipped, p.failed, p.cancelled, p.expired]
  if (!Number.isSafeInteger(p.total) || p.total < 0 || values.some(n => !Number.isSafeInteger(n) || n < 0)
    || values.reduce((sum, n) => sum + n, 0) !== p.total) return null
  return { ...p, processed: p.completed + p.skipped + p.failed + p.cancelled + p.expired }
})
const progressText = computed(() => counts.value && counts.value.total > 0
  ? uiText(`已处理 ${counts.value.processed} / ${counts.value.total} 项`, `${counts.value.processed} / ${counts.value.total} checks processed`)
  : counts.value ? uiText('暂无检测项', 'No checks planned') : uiText('正在准备检测，项目数量待确认', 'Preparing checks; total not yet available'))
</script>

<template>
  <div data-testid="probe-progress" class="min-w-0 space-y-2 text-xs">
    <div class="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
      <span class="font-semibold tabular-nums" data-testid="probe-progress-count">{{ progressText }}</span>
      <span v-if="stale" class="text-warning" data-testid="probe-progress-stale">{{ uiText('上次读取，等待同步', 'Last reading; awaiting sync') }}</span>
      <span v-else-if="counts && counts.total > 0" class="tabular-nums">{{ Math.floor(counts.processed / counts.total * 100) }}%</span>
    </div>
    <progress
      v-if="counts && counts.total > 0"
      class="progress progress-primary w-full"
      :value="counts.processed"
      :max="counts.total"
      :aria-label="uiText('检测进度', 'Probe progress')"
      :aria-valuetext="stale ? uiText(`上次读取：${progressText}`, `Last reading: ${progressText}`) : progressText"
    />
    <progress v-else-if="!counts" class="progress w-full" :aria-label="uiText('正在准备检测', 'Preparing checks')" :aria-valuetext="progressText" />
    <template v-if="counts">
      <p class="flex flex-wrap gap-x-3 gap-y-1 tabular-nums" data-testid="probe-progress-outcomes">
        <span>{{ uiText('已检测', 'Checked') }} {{ counts.completed }}</span>
        <span>{{ uiText('跳过', 'Skipped') }} {{ counts.skipped }}</span>
        <span :class="{ 'text-error': counts.failed > 0 }">{{ uiText('失败', 'Failed') }} {{ counts.failed }}</span>
        <span>{{ uiText('取消', 'Cancelled') }} {{ counts.cancelled }}</span>
        <span>{{ uiText('超时', 'Expired') }} {{ counts.expired }}</span>
      </p>
      <p v-if="counts.pending || counts.queued || counts.running" class="flex flex-wrap gap-x-3 gap-y-1 tabular-nums text-base-content/70">
        <span>{{ uiText('等待', 'Pending') }} {{ counts.pending }}</span>
        <span>{{ uiText('排队', 'Queued') }} {{ counts.queued }}</span>
        <span>{{ uiText('检测中', 'Running') }} {{ counts.running }}</span>
      </p>
    </template>
  </div>
</template>
