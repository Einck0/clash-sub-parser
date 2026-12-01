<script setup lang="ts">
import { uiText } from '../../locales'
import { formatObservationReasonLabel, formatProbeRunReasonLabel, probeStateLabel, probeVerdictLabel } from '../probes/probeTypes'
import { nodeProbeItemLabel, nodeProbeReportSummary, type NodeProbeReport } from './nodeProbeOutcome'
defineProps<{ report: NodeProbeReport; previous?: boolean; refreshPending?: boolean; refreshFailed?: boolean; currentRevision?: number }>()
defineEmits<{ (e: 'inspect', runId: string): void }>()
</script>

<template>
  <section class="space-y-1 text-xs min-w-0 break-words [overflow-wrap:anywhere]" data-testid="node-probe-outcome">
    <p v-if="previous" class="text-warning">{{ uiText('以下是上次已受理的检测；新的提交尚未确认或被拒绝。', 'Below is the previously accepted probe; the new submission is unconfirmed or was rejected.') }}</p>
    <p class="text-base-content/70">{{ uiText('整次任务', 'Entire run') }}: {{ report.runState === 'failed' ? uiText('执行异常', 'Execution error') : probeStateLabel(report.runState) }} · {{ uiText('此节点结果见下方各项。', 'This node’s results are shown by item below.') }}</p>
    <p role="status">{{ nodeProbeReportSummary(report) }}</p>
    <p v-if="refreshPending || refreshFailed" class="text-warning">{{ uiText('节点当前结果尚未刷新；上方健康、延迟与能力仍是上次读取的证据。', 'Current node results have not refreshed; health, latency and capabilities above still use the previous read.') }}</p>
    <details v-if="report.items.length" class="text-base-content/80">
      <summary class="cursor-pointer py-1">{{ uiText('本次逐项结果与来源', 'Item results and source for this run') }}</summary>
      <ol class="space-y-2 mt-1">
        <li v-for="item in report.items" :key="item.id">
          <p>{{ nodeProbeItemLabel(item) }}</p>
          <p v-if="item.connection_revision == null || currentRevision == null" class="text-base-content/70">{{ uiText('本项或当前连接修订未知，不能确认结果是否适用于当前连接。', 'The item or current connection revision is unknown; applicability to the current connection is unconfirmed.') }}</p>
          <p v-else-if="item.connection_revision !== currentRevision" class="text-warning">{{ item.connection_revision < currentRevision ? uiText('本项使用先前连接修订，不能代表当前连接。', 'This item used an earlier connection revision and does not describe the current connection.') : uiText('本项连接修订与当前页面不同，请刷新节点详情确认。', 'This item’s connection revision differs from the current page; refresh node details to confirm.') }} · {{ uiText('本项 / 当前页面', 'Item / current page') }}: {{ item.connection_revision }} / {{ currentRevision }}</p>
          <ul v-if="item.platforms && Object.keys(item.platforms).length" class="pl-3 space-y-1">
            <li v-for="(result, name) in item.platforms" :key="name">{{ name }}: {{ probeVerdictLabel(result.verdict) }}<template v-if="result.reason"> · {{ formatObservationReasonLabel(result.reason) }}</template></li>
          </ul>
        </li>
      </ol>
    </details>
    <p v-if="report.failureReason" class="text-warning">{{ uiText('整次任务执行异常', 'Run execution error') }}: {{ formatProbeRunReasonLabel(report.failureReason) }} · {{ uiText('已保存的各项观测仍可查看。', 'Saved item observations remain available.') }}</p>
    <p class="text-base-content/70">{{ uiText('健康与能力取自各项最近保存的观测；本次检测以这里的项目为准。', 'Health and capabilities use the latest saved observations per kind; this run is described by the items here.') }}</p>
    <p v-if="report.createdAt" class="text-base-content/70">{{ uiText('本次受理', 'Accepted') }}: {{ new Date(report.createdAt).toLocaleString() }}<template v-if="report.syncedAt"> · {{ uiText('明细读取', 'Items read') }}: {{ new Date(report.syncedAt).toLocaleTimeString() }}</template></p>
    <p v-if="report.executionNote && report.deadlineAt">{{ uiText('任务截止时间', 'Run deadline') }}: {{ new Date(report.deadlineAt).toLocaleString() }}</p>
    <button type="button" class="btn btn-ghost btn-xs h-auto min-h-8 whitespace-normal" @click="$emit('inspect', report.runId)">{{ uiText('查看本次检测', 'Inspect this probe') }}</button>
  </section>
</template>
