<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../../api/client'
import { uiText } from '../../locales'
import { displayText } from '../../utils/displayNames'
import ReadReceipt from '../../composables/ReadReceipt.vue'
import ProbeProgressBar from './ProbeProgressBar.vue'
import { probeKindLabel, probeSourceLabel, probeStateLabel, type ProbeRun, type ProbePoolStatus, type ScheduleTriggerResult } from './probeTypes'

const props = defineProps<{ pool: ProbePoolStatus | null; runs?: ProbeRun[]; busy?: boolean; pending?: boolean; syncedAt?: string; error?: string }>()
const emit = defineEmits<{ (e: 'refresh'): void; (e: 'history', runId?: string): void }>()
const checking = ref(false)
const triggerMessage = ref('')
const triggerError = ref(false)
const idleDetailsOpen = ref(false)
// Only compact a confirmed idle snapshot, never a missing read or unfinished work.
const idle = computed(() => {
  const pool = props.pool
  return !!pool && !!(pool.observed_at || props.syncedAt) && !props.busy && !props.pending && !props.error
    && !checking.value && !triggerMessage.value && !props.runs?.length && !pool.closed
    && pool.probing_node_ids.length === 0 && pool.queued_node_ids.length === 0
    && pool.active_task_count === 0 && pool.queued_task_count === 0 && pool.callback_count === 0
    && !pool.tasks?.length && !pool.draining_run_ids?.length
    && pool.batch_state !== 'pending' && pool.batch_state !== 'running'
})
const detailsVisible = computed(() => !idle.value || idleDetailsOpen.value)
const work = computed(() => {
  const groups = new Map<string, { id: string; running: number; queued: number; nodes: Set<string>; kinds: Set<string> }>()
  for (const task of props.pool?.tasks ?? []) {
    const group = groups.get(task.run_id) ?? { id: task.run_id, running: 0, queued: 0, nodes: new Set<string>(), kinds: new Set<string>() }
    group[task.state]++
    group.nodes.add(task.node_logical_id)
    for (const kind of task.selected_kinds) group.kinds.add(kind)
    groups.set(task.run_id, group)
  }
  return [...groups.values()]
})
async function checkDue() {
  if (checking.value) return
  checking.value = true
  triggerError.value = false
  triggerMessage.value = ''
  try {
    const result = await api.post<ScheduleTriggerResult>('/api/v1/probes/schedule/trigger')
    triggerMessage.value = result.no_due_tasks
      ? uiText('当前没有到期任务；未执行全量检测。', 'No tasks are due; no full-inventory probe was performed.')
      : result.batch_id
        ? uiText(`已受理到期节点检查，创建 ${result.dispatched_runs ?? '—'} 次检测。请在检测记录查看结果。`, `Due-node checks accepted; ${result.dispatched_runs ?? '—'} probes created. See probe history for results.`)
        : uiText('检查请求已返回；请查看进度与检测记录确认结果。', 'The check request returned. See progress and probe history to confirm its result.')
    emit('refresh')
  } catch (error) {
    triggerError.value = true
    triggerMessage.value = uiText('请求未确认，不自动重发；请先刷新进度或查看检测记录。', 'Request unconfirmed; it will not be automatically repeated. Refresh progress or check probe history first.') + ' ' + displayText(error instanceof Error ? error.message : '')
  } finally { checking.value = false }
}
</script>

<template>
  <section class="border border-base-300 bg-base-200/50 p-3 min-w-0" aria-labelledby="probe-work-title" data-testid="probe-work-panel">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h2 id="probe-work-title" class="font-semibold text-sm">{{ idle ? uiText('检测空闲', 'Probes idle') : uiText('当前检测工作', 'Current probe work') }}</h2>
      <div class="flex flex-wrap gap-2">
        <button v-if="idle" type="button" class="btn btn-xs btn-ghost" data-testid="probe-idle-details-toggle" :aria-expanded="detailsVisible" aria-controls="probe-work-details" @click="idleDetailsOpen = !idleDetailsOpen">{{ uiText('详情', 'Details') }}</button>
        <button type="button" class="btn btn-xs btn-ghost" :disabled="busy" @click="emit('refresh')">{{ uiText('刷新进度', 'Refresh progress') }}</button>
        <button type="button" class="btn btn-xs btn-ghost" @click="emit('history')">{{ uiText('记录或停止', 'History or stop') }}</button>
      </div>
    </div>
    <div v-show="detailsVisible" id="probe-work-details" class="space-y-3 pt-3" data-testid="probe-work-details">
    <ReadReceipt :busy="busy" :at="pool?.observed_at || syncedAt" :failed="!!error" :label="uiText('检测进度', 'Probe progress')" />
    <p v-if="error" role="status" class="text-sm text-warning break-words">{{ error }}</p>
    <p v-if="!pool" role="status" class="text-sm text-base-content/70">{{ busy ? uiText('正在读取检测进度…', 'Reading probe progress…') : uiText('检测进度暂不可用，请刷新重试；不能据此判断没有检测。', 'Probe progress is unavailable. Refresh to retry; this does not mean no probes are running.') }}</p>
    <p v-if="!runs?.length && (pending || pool?.batch_state === 'pending' || pool?.batch_state === 'running')" role="status" class="text-sm" data-testid="probe-pending-work">{{ uiText('检测请求正在提交、准备或确认结果；请勿重复提交。', 'Probe work is being submitted, prepared or its results confirmed. Do not submit again.') }}</p>
    <template v-if="pool">
      <dl class="grid grid-cols-2 gap-3 text-sm tabular-nums">
        <div><dt class="text-base-content/70">{{ uiText('正在检测的节点', 'Nodes being probed') }}</dt><dd>{{ pool.probing_node_ids.length }}</dd></div>
        <div><dt class="text-base-content/70">{{ uiText('等待检测的节点', 'Nodes waiting') }}</dt><dd>{{ pool.queued_node_ids.length }}</dd></div>
      </dl>
      <details class="text-xs text-base-content/70 space-y-2" data-testid="probe-work-diagnostics">
        <summary class="cursor-pointer">{{ uiText('技术诊断', 'Technical diagnostics') }}</summary>
        <button type="button" class="btn btn-sm btn-outline" :disabled="checking" @click="checkDue">{{ checking ? uiText('检查中…', 'Checking…') : uiText('检查到期任务', 'Check due work') }}</button>
      <dl class="grid grid-cols-2 sm:grid-cols-4 gap-3 text-sm tabular-nums">
        <div><dt class="text-base-content/70">{{ uiText('运行节点 / 节点槽', 'Running nodes / node slots') }}</dt><dd>{{ pool.active_task_count ?? '—' }} / {{ pool.worker_limit ?? '—' }}</dd></div>
        <div><dt class="text-base-content/70">{{ uiText('排队节点计划 / 容量', 'Queued node plans / capacity') }}</dt><dd>{{ pool.queued_task_count ?? '—' }} / {{ pool.queue_limit ?? '—' }}</dd></div>
        <div><dt class="text-base-content/70">{{ uiText('运行 / 排队节点', 'Running / queued nodes') }}</dt><dd>{{ pool.probing_node_ids.length }} / {{ pool.queued_node_ids.length }}</dd></div>
        <div><dt class="text-base-content/70">{{ uiText('待收尾节点计划 / 公平份额', 'Outstanding node plans / fair share') }}</dt><dd>{{ pool.callback_count ?? '—' }} / {{ pool.per_run_limit ?? '—' }}</dd></div>
      </dl>
      <p class="text-xs text-base-content/70">{{ uiText('每个节点从基础连通检测到所选子项及清理结束，占用一个节点槽。同一节点的其他计划等待，不覆盖既有计划。检测项进度与节点槽数量分别统计。', 'One node slot is held from baseline through selected checks and cleanup. Other plans for the same node wait without replacing accepted work. Check progress and node slots use different units.') }}</p>
      <p class="text-xs text-base-content/70">{{ uiText('公平份额按节点在不同运行之间分配，空闲份额可借用；节点内仅遵循基础连通和选中归属地检测的真实依赖，不另限子项并发。数据库进度与池快照独立采样。', 'Fair shares allocate node slots across runs; idle shares can be borrowed. Child checks follow baseline and selected geo dependencies without a separate concurrency limit. Ledger progress and pool snapshots are sampled independently.') }}</p>
      </details>
      <p v-if="pool.closed" class="text-warning text-sm">{{ uiText('检测服务已停止接收请求，请稍后重试。', 'The probe service is not accepting requests. Retry later.') }}</p>
      <p v-if="pool.draining_run_ids?.length" class="text-warning text-sm" data-testid="probe-draining">{{ uiText('正在停止检测', 'Stopping probes') }}: {{ pool.draining_run_ids.length }}. {{ uiText('停止请求已受理，正在结束剩余操作。', 'Stop accepted; remaining operations are finishing.') }}</p>
    </template>
      <ul v-if="runs?.length" class="divide-y divide-base-300" data-testid="current-run-summaries">
        <li v-for="run in runs" :key="run.id" :data-run-id="run.id" class="py-3 space-y-2 text-sm">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span>{{ probeSourceLabel(run.source) }} · {{ probeStateLabel(run.state) }}</span>
            <button type="button" class="btn btn-sm btn-outline" @click="emit('history', run.id)">{{ uiText('查看结果或停止', 'Results or stop') }}</button>
          </div>
          <div class="min-w-0 text-xs text-base-content/70 break-words [overflow-wrap:anywhere]">
            <time>{{ new Date(run.created_at).toLocaleString() }}</time>
          </div>
          <p class="break-words text-xs text-base-content/70">{{ uiText('目标节点', 'Target nodes') }} {{ run.target_node_count ?? '—' }} · {{ run.kinds?.map(probeKindLabel).join(' / ') || '—' }}</p>
          <ProbeProgressBar :run="run" :stale="!!error || !pool" />
        </li>
      </ul>
      <p v-if="(runs?.length ?? 0) >= 5" class="text-xs text-base-content/70">{{ uiText('此处最多显示 5 次检测；完整清单见检测记录。', 'Up to five probes shown here; see probe history for the complete list.') }}</p>
    <template v-if="pool">
      <p v-if="!runs?.length && (pool.active_task_count || pool.queued_task_count || pool.callback_count || pool.tasks?.length)" role="status" class="text-sm" data-testid="probe-accepted-work">{{ uiText('仍有已接收的检测项；请查看记录确认进度或停止。', 'Accepted checks remain. Check history for progress or to stop.') }}</p>
      <details v-if="work.length" class="space-y-2" data-testid="probe-work-items-diagnostics">
        <summary class="cursor-pointer text-sm">{{ uiText('技术明细：已接收的检测项', 'Technical detail: accepted checks') }}</summary>
      <ul class="divide-y divide-base-300">
        <li v-for="run in work" :key="run.id" class="flex flex-wrap items-center justify-between gap-2 py-2 text-sm">
          <span class="min-w-0 break-words">{{ run.nodes.size }} {{ uiText('个活动节点', 'active nodes') }} · {{ [...run.kinds].map(probeKindLabel).join(' / ') }} · {{ uiText('运行 / 排队节点计划', 'Running / queued node plans') }} {{ run.running }} / {{ run.queued }}</span>
          <button type="button" class="btn btn-sm btn-outline" @click="emit('history', run.id)">{{ uiText('查看此运行', 'Inspect this run') }}</button>
        </li>
      </ul>
      </details>
      <p v-if="pool.probing_node_ids.length === 0 && pool.queued_node_ids.length === 0" class="text-sm text-base-content/70">{{ uiText('目前没有正在检测或等待的节点；记录中的检测可能仍在准备或结束。', 'No nodes are probing or waiting; recorded probes may still be preparing or finishing.') }}</p>
      <p v-else-if="!pool.tasks?.length" class="text-sm text-base-content/70">{{ uiText('检测项明细暂不可用，不能据此判断没有检测。', 'Check details are unavailable; this does not mean no probes are running.') }}</p>
    </template>
    <p v-if="triggerMessage" role="status" class="text-sm break-words" :class="triggerError ? 'text-warning' : 'text-base-content/80'">{{ triggerMessage }}</p>
    </div>
  </section>
</template>
