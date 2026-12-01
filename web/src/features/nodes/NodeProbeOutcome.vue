<script setup lang="ts">
import { uiText } from '../../locales'
import { formatObservationReasonLabel, formatProbeRunReasonLabel, probeStateLabel, probeVerdictLabel } from '../probes/probeTypes'
import { nodeProbeItemLabel, nodeProbeReportSummary, type NodeProbeReport } from './nodeProbeOutcome'
defineProps<{ report: NodeProbeReport; previous?: boolean; refreshPending?: boolean; refreshFailed?: boolean; currentRevision?: number }>()
defineEmits<{ (e: 'inspect', runId: string): void }>()
</script>

<template>
  <section class="space-y-1 text-xs min-w-0 break-words [overflow-wrap:anywhere]" data-testid="node-probe-outcome">
    <p v-if="previous" class="text-warning">{{ uiText('这是上次检测结果，本次请求尚未受理。', 'Previous probe results; the new request has not been accepted.') }}</p>
    <p class="text-base-content/70" data-testid="node-probe-run-status">{{ uiText('任务状态', 'Task status') }}: {{ report.runState === 'failed' ? uiText('执行异常', 'Execution error') : probeStateLabel(report.runState) }}</p>
    <p role="status">{{ nodeProbeReportSummary(report) }}</p>
    <p v-if="refreshPending || refreshFailed" class="text-warning">{{ uiText('结果尚未读取，请刷新重试。', 'Results have not loaded. Refresh to retry.') }}</p>
    <details v-if="report.items.length" class="text-base-content/80">
      <summary class="cursor-pointer py-1">{{ uiText('检测明细', 'Probe details') }}</summary>
      <ol class="space-y-2 mt-1">
        <li v-for="item in report.items" :key="item.id">
          <p>{{ nodeProbeItemLabel(item) }}</p>
          <p v-if="item.connection_revision == null || currentRevision == null || item.connection_revision !== currentRevision" class="text-warning">{{ uiText('连接信息已变更或尚未确认，请重新检测。', 'Connection details changed or could not be confirmed. Please probe again.') }}</p>
          <ul v-if="item.platforms && Object.keys(item.platforms).length" class="pl-3 space-y-1">
            <li v-for="(result, name) in item.platforms" :key="name">{{ name }}: {{ probeVerdictLabel(result.verdict) }}<template v-if="result.reason"> · {{ formatObservationReasonLabel(result.reason) }}</template></li>
          </ul>
        </li>
      </ol>
    </details>
    <p v-if="report.failureReason" class="text-warning">{{ uiText('检测未完成', 'Probe incomplete') }}: {{ formatProbeRunReasonLabel(report.failureReason) }}</p>
    <p v-if="report.createdAt" class="text-base-content/70">{{ new Date(report.createdAt).toLocaleString() }}</p>
    <button type="button" class="btn btn-ghost btn-xs h-auto min-h-8 whitespace-normal" @click="$emit('inspect', report.runId)">{{ uiText('查看本次检测', 'Inspect this probe') }}</button>
  </section>
</template>
