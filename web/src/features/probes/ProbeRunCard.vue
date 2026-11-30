<script setup lang="ts">
import { computed } from 'vue'
import {
  BoltIcon,
  ClockIcon,
  XCircleIcon,
  ChevronRightIcon,
} from '@heroicons/vue/24/outline'
import { formatObservationReasonLabel, probeStateLabel, probeKindLabel, probeSourceLabel, type ProbeRun } from './probeTypes'
import StatusBadge from '../../ui/StatusBadge.vue'
import { uiText } from '../../locales'

const props = withDefaults(defineProps<{
  run: ProbeRun
  cancelling?: boolean
  inspectable?: boolean
}>(), { inspectable: true })

const emit = defineEmits<{
  (e: 'inspect', run: ProbeRun): void
  (e: 'cancel', runId: string): void
}>()

const isTerminal = computed(() => {
  return ['succeeded', 'failed', 'cancelled', 'expired'].includes(props.run.state)
})

const formattedCreatedAt = computed(() => {
  try {
    const d = new Date(props.run.created_at)
    if (Number.isNaN(d.getTime())) return props.run.created_at
    return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit' })
  } catch {
    return props.run.created_at
  }
})

const durationLabel = computed(() => {
  try {
    const start = new Date(props.run.created_at).getTime()
    const end = new Date(props.run.updated_at || props.run.created_at).getTime()
    if (Number.isNaN(start) || Number.isNaN(end) || end < start) return ''
    const sec = Math.max(1, Math.round((end - start) / 1000))
    if (!isTerminal.value) return uiText('正在执行检测', 'Probe in progress')
    return uiText(`耗时 ${sec}s`, `Duration ${sec}s`)
  } catch {
    return ''
  }
})
</script>

<template>
  <article
    data-testid="probe-run-card"
    class="border border-base-300 bg-base-200"
  >
    <div class="card-body p-4 sm:p-5 gap-3">
      <div class="flex flex-wrap items-start justify-between gap-2">
        <div class="min-w-0">
          <div class="flex items-center gap-2">
            <div
              class="w-7 h-7 rounded-lg flex items-center justify-center text-xs shrink-0"
              :class="{
                'bg-primary/10 text-primary': run.state === 'running',
                'bg-warning/10 text-warning': run.state === 'queued',
                'bg-success/10 text-success': run.state === 'succeeded',
                'bg-error/10 text-error': run.state === 'failed',
                'bg-base-300 text-base-content/60': isTerminal && run.state !== 'succeeded' && run.state !== 'failed'
              }"
            >
              <BoltIcon class="w-4 h-4" :class="{ 'animate-pulse': run.state === 'running' }" />
            </div>
            <h3 class="text-xs sm:text-sm font-semibold truncate">
              {{ uiText('检测任务', 'Probe run') }} · {{ formattedCreatedAt }}
            </h3>
          </div>
          <p class="mt-1 text-xs opacity-65 truncate">
            {{ probeSourceLabel(run.source) }} · {{ durationLabel || probeStateLabel(run.state) }}
          </p>
        </div>
        <StatusBadge
          :label="run.state === 'failed' ? uiText('任务执行异常', 'Run execution error') : probeStateLabel(run.state)"
          :tone="run.state === 'succeeded' ? 'success' : run.state === 'failed' ? 'error' : run.state === 'queued' ? 'warning' : 'info'"
        />
      </div>

      <div v-if="run.progress_available && run.progress" class="space-y-2 text-xs" data-testid="run-progress">
        <p class="break-words">{{ uiText('目标节点', 'Target nodes') }}: {{ run.target_node_count ?? '—' }} · {{ run.kinds?.map(probeKindLabel).join(' / ') || '—' }}</p>
        <progress class="progress progress-primary w-full" :value="run.progress.completed + run.progress.skipped + run.progress.failed + run.progress.cancelled + run.progress.expired" :max="run.progress.total || 1" :aria-label="uiText('执行项处理进度（不是可用率）', 'Execution-item progress, not availability')" />
        <p class="tabular-nums break-words">{{ uiText('执行项', 'Execution items') }}: {{ run.progress.total }} · {{ uiText('等待', 'Pending') }} {{ run.progress.pending }} · {{ uiText('排队', 'Queued') }} {{ run.progress.queued }} · {{ uiText('运行', 'Running') }} {{ run.progress.running }} · {{ uiText('已保存观测', 'Saved') }} {{ run.progress.completed }}</p>
        <p class="tabular-nums break-words">{{ uiText('跳过 / 失败 / 取消 / 超时', 'Skipped / failed / cancelled / expired') }}: {{ run.progress.skipped }} / {{ run.progress.failed }} / {{ run.progress.cancelled }} / {{ run.progress.expired }}</p>
      </div>
      <p v-else class="text-xs text-base-content/70">{{ uiText('旧运行或执行计划未建立，目标与进度未知。', 'Legacy run or plan not established; targets and progress are unknown.') }}</p>
      <p v-if="run.execution_note" class="text-xs text-warning">{{ formatObservationReasonLabel(run.execution_note) }} · {{ uiText('截止时间', 'Deadline') }}: {{ new Date(run.deadline_at).toLocaleString() }}</p>
      <p v-if="run.state === 'failed'" class="text-xs text-warning">{{ uiText('执行原因', 'Execution reason') }}: {{ run.failure_reason ? formatObservationReasonLabel(run.failure_reason) : uiText('旧记录未提供具体原因，请查看逐项记录；不能据此判定每个节点失败。', 'This record has no specific reason. Inspect items; the run state cannot determine every node’s result.') }}</p>
      <p v-if="run.state === 'cancelled' || run.state === 'expired'" class="text-xs text-base-content/70">{{ uiText('未完成项目已停止；此前保存的观测保留。', 'Unfinished items stopped; previously saved observations remain available.') }}</p>
      <p v-if="run.state === 'succeeded'" class="text-xs text-base-content/70">{{ uiText('运行结束不代表所有节点或平台可用，请查看各项观测。', 'A completed run does not mean every node or platform is available. Inspect item observations.') }}</p>

      <div class="flex flex-wrap items-center justify-between gap-2 border-t border-base-300 pt-3 text-xs">
        <div class="flex items-center gap-1.5 opacity-60">
          <ClockIcon class="w-3.5 h-3.5" />
          <span>{{ formattedCreatedAt }}</span>
        </div>

        <div class="flex flex-wrap items-center gap-2 min-w-0" @click.stop>
          <button
            v-if="!isTerminal"
            type="button"
            data-testid="cancel-run-btn"
            class="btn btn-xs btn-ghost text-error gap-1"
            :disabled="cancelling"
            @click="!cancelling && emit('cancel', run.id)"
          >
            <XCircleIcon class="w-3.5 h-3.5" />
            {{ uiText('取消检测', 'Cancel probe') }}
          </button>
          <button
            type="button"
            v-if="inspectable !== false"
            data-testid="inspect-run-btn"
            class="btn btn-xs btn-primary btn-outline gap-1 h-auto min-h-8 whitespace-normal"
            @click="emit('inspect', run)"
          >
            <span>{{ uiText('查看执行项与证据', 'Inspect items and evidence') }}</span>
            <ChevronRightIcon class="w-3 h-3" />
          </button>
        </div>
      </div>
    </div>
  </article>
</template>
