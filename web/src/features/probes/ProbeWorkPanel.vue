<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '../../api/client'
import { uiText } from '../../locales'
import { displayText } from '../../utils/displayNames'
import ReadReceipt from '../../composables/ReadReceipt.vue'
import { probeKindLabel, probeSourceLabel, probeStateLabel, type ProbeRun, type ProbePoolStatus, type ScheduleTriggerResult } from './probeTypes'

const props = defineProps<{ pool: ProbePoolStatus | null; runs?: ProbeRun[]; busy?: boolean; syncedAt?: string; error?: string }>()
const emit = defineEmits<{ (e: 'refresh'): void; (e: 'history', runId?: string): void }>()
const checking = ref(false)
const triggerMessage = ref('')
const triggerError = ref(false)
const work = computed(() => {
  const groups = new Map<string, { id: string; running: number; queued: number; nodes: Set<string>; kinds: Set<string> }>()
  for (const task of props.pool?.tasks ?? []) {
    const group = groups.get(task.run_id) ?? { id: task.run_id, running: 0, queued: 0, nodes: new Set<string>(), kinds: new Set<string>() }
    group[task.state]++
    group.nodes.add(task.node_logical_id)
    group.kinds.add(task.kind)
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
        ? uiText(`已检查到期任务并受理批次；派发 ${result.dispatched_runs ?? '—'} 个运行。请在历史查看实际结果。`, `Due work accepted as a batch; ${result.dispatched_runs ?? '—'} runs dispatched. Inspect history for actual results.`)
        : uiText('检查请求已返回；请读取活动与历史确认结果。', 'The check request returned. Read activity and history to confirm its result.')
    emit('refresh')
  } catch (error) {
    triggerError.value = true
    triggerMessage.value = uiText('请求未确认，不自动重发；请先读取活动与历史。', 'Request unconfirmed; it will not be automatically repeated. Read activity and history first.') + ' ' + displayText(error instanceof Error ? error.message : '')
  } finally { checking.value = false }
}
</script>

<template>
  <section class="border border-base-300 bg-base-200/50 p-3 sm:p-4 space-y-3 min-w-0" aria-labelledby="probe-work-title" data-testid="probe-work-panel">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h2 id="probe-work-title" class="font-semibold text-sm">{{ uiText('当前检测工作', 'Current probe work') }}</h2>
      <div class="flex flex-wrap gap-2">
        <button type="button" class="btn btn-sm btn-ghost" :disabled="busy" @click="emit('refresh')">{{ uiText('读取活动', 'Read activity') }}</button>
        <button type="button" class="btn btn-sm btn-outline" :disabled="checking" @click="checkDue">{{ checking ? uiText('检查中…', 'Checking…') : uiText('检查到期任务', 'Check due work') }}</button>
        <button type="button" class="btn btn-sm btn-ghost" @click="emit('history')">{{ uiText('历史与取消', 'History and cancellation') }}</button>
      </div>
    </div>
    <ReadReceipt :busy="busy" :at="pool?.observed_at || syncedAt" :failed="!!error" :label="uiText('探测池快照', 'Probe pool snapshot')" />
    <p v-if="error" role="status" class="text-sm text-warning break-words">{{ error }}</p>
    <template v-if="pool">
      <dl class="grid grid-cols-2 sm:grid-cols-4 gap-3 text-sm tabular-nums">
        <div><dt class="text-base-content/70">{{ uiText('运行任务 / 工作槽', 'Running tasks / workers') }}</dt><dd>{{ pool.active_task_count ?? '—' }} / {{ pool.worker_limit ?? '—' }}</dd></div>
        <div><dt class="text-base-content/70">{{ uiText('排队任务 / 容量', 'Queued tasks / capacity') }}</dt><dd>{{ pool.queued_task_count ?? '—' }} / {{ pool.queue_limit ?? '—' }}</dd></div>
        <div><dt class="text-base-content/70">{{ uiText('运行 / 排队节点', 'Running / queued nodes') }}</dt><dd>{{ pool.probing_node_ids.length }} / {{ pool.queued_node_ids.length }}</dd></div>
        <div><dt class="text-base-content/70">{{ uiText('待完成回调 / 单运行配额', 'Outstanding callbacks / run quota') }}</dt><dd>{{ pool.callback_count ?? '—' }} / {{ pool.per_run_limit ?? '—' }}</dd></div>
      </dl>
      <details class="text-xs text-base-content/70 space-y-2">
        <summary class="cursor-pointer">{{ uiText('如何理解任务、节点和工作槽', 'About tasks, nodes and worker slots') }}</summary>
      <p class="text-xs text-base-content/70">{{ uiText('一个节点可有多个检测项。节点数、执行项与工作槽不是同一单位；运行状态不替换已保存的健康结果。', 'A node can have several probe items. Nodes, items and worker slots are different units; activity does not replace saved health evidence.') }}</p>
      <p class="text-xs text-base-content/70">{{ uiText('待完成回调包含排队和运行中的已接收任务；单运行配额为公平性配置，其他槽位空闲时可借用。数据库进度与池快照独立采样。', 'Outstanding callbacks include queued and running accepted tasks. The per-run quota is a fairness setting; idle worker slots can be borrowed. Ledger progress and pool snapshots are sampled independently.') }}</p>
      </details>
      <p v-if="pool.closed" class="text-warning text-sm">{{ uiText('探测池已关闭，不再接收新任务。', 'The pool is closed to new work.') }}</p>
      <p v-if="pool.draining_run_ids?.length" class="text-warning text-sm" data-testid="probe-draining">{{ uiText('正在回收资源的运行', 'Runs draining resources') }}: {{ pool.draining_run_ids.length }}. {{ uiText('取消已受理不代表工作槽已释放。', 'Cancellation acceptance does not mean worker slots are already released.') }}</p>
      <ul v-if="runs?.length" class="divide-y divide-base-300" data-testid="current-run-summaries">
        <li v-for="run in runs" :key="run.id" class="py-2 space-y-1 text-sm">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span>{{ probeSourceLabel(run.source) }} · {{ probeStateLabel(run.state) }}</span>
            <button type="button" class="btn btn-sm btn-outline" @click="emit('history', run.id)">{{ uiText('执行项与取消', 'Items and cancellation') }}</button>
          </div>
          <p v-if="run.progress_available && run.progress" class="break-words tabular-nums">{{ uiText('目标节点', 'Target nodes') }} {{ run.target_node_count ?? '—' }} · {{ run.kinds?.map(probeKindLabel).join(' / ') }} · {{ uiText('处理完毕 / 总执行项', 'Settled / total items') }} {{ run.progress.completed + run.progress.skipped + run.progress.failed + run.progress.cancelled + run.progress.expired }} / {{ run.progress.total }} · {{ uiText('等待 / 排队 / 运行', 'Pending / queued / running') }} {{ run.progress.pending }} / {{ run.progress.queued }} / {{ run.progress.running }}</p>
          <p v-else class="text-base-content/70">{{ uiText('执行计划未建立或旧记录，进度未知。', 'No plan yet or legacy record; progress unknown.') }}</p>
        </li>
      </ul>
      <p v-if="(runs?.length ?? 0) >= 5" class="text-xs text-base-content/70">{{ uiText('此处最多显示 5 个运行；完整清单见历史。', 'Up to five runs shown here; open history for the complete list.') }}</p>
      <details v-if="work.length" class="space-y-2">
        <summary class="cursor-pointer text-sm">{{ uiText('探测池已接收的工作（按运行）', 'Accepted pool work by run') }}</summary>
      <ul class="divide-y divide-base-300">
        <li v-for="run in work" :key="run.id" class="flex flex-wrap items-center justify-between gap-2 py-2 text-sm">
          <span class="min-w-0 break-words">{{ run.nodes.size }} {{ uiText('个活动节点', 'active nodes') }} · {{ [...run.kinds].map(probeKindLabel).join(' / ') }} · {{ uiText('运行 / 排队项', 'Running / queued items') }} {{ run.running }} / {{ run.queued }}</span>
          <button type="button" class="btn btn-sm btn-outline" @click="emit('history', run.id)">{{ uiText('查看此运行', 'Inspect this run') }}</button>
        </li>
      </ul>
      </details>
      <p v-else-if="pool.tasks" class="text-sm text-base-content/70">{{ uiText('池中暂无已接收任务；历史运行仍可能在准备或收尾。', 'No accepted work in the pool; runs may still be preparing or finishing.') }}</p>
      <p v-else class="text-sm text-base-content/70">{{ uiText('服务端尚未提供任务明细，不能推断进度为零。', 'Task detail is unavailable; progress cannot be assumed to be zero.') }}</p>
    </template>
    <p v-if="triggerMessage" role="status" class="text-sm break-words" :class="triggerError ? 'text-warning' : 'text-base-content/80'">{{ triggerMessage }}</p>
  </section>
</template>
