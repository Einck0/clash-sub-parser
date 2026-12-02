<script setup lang="ts">
import { computed } from 'vue'
import ReadReceipt from '../../composables/ReadReceipt.vue'
import DrawerCard from '../../ui/DrawerCard.vue'
import ProbeEvidenceSheet from './ProbeEvidenceSheet.vue'
import ProbeRunCard from './ProbeRunCard.vue'
import { uiText } from '../../locales'
import { displayName, displayText } from '../../utils/displayNames'
import type { NormalizedNode } from '../nodes/nodeView'
import { formatObservationReasonLabel, probeKindLabel, probeStateLabel, probeVerdictLabel, type ProbeItem, type ProbeObservation, type ProbeRun } from './probeTypes'
const props = defineProps<{
  open: boolean
  nodeMap?: Record<string, NormalizedNode>
  run: ProbeRun | null
  items: ProbeItem[]
  total: number
  page: number
  pageSize: number
  requestedPage: number
  loaded: boolean
  syncedAt?: string
  loading: boolean
  stale: boolean
  error: string
  selectedItem: ProbeItem | null
  observation: ProbeObservation | null
  observationLoading: boolean
  observationError: string
  cancelling?: boolean
}>()
const emit = defineEmits<{
  (e: 'page', page: number): void
  (e: 'inspect', item: ProbeItem): void
  (e: 'open-node'): void
  (e: 'close'): void
  (e: 'close-observation'): void
  (e: 'cancel', id: string): void
}>()
const maxPage = computed(() => Math.max(1, Math.ceil(props.total / props.pageSize)))
</script>
<template>
  <DrawerCard :model-value="open" :title="uiText('运行执行项', 'Run execution items')" :description="uiText('每个节点 × 检测类型独立记录。执行状态与检测结论分开展示。', 'Each node × probe kind is recorded separately. Execution state and verdict are separate.')" width-class="max-w-3xl" @update:model-value="!$event && emit('close')">
    <div class="space-y-4 min-w-0">
      <ProbeRunCard v-if="run" :run="run" :stale="stale || !!error" :inspectable="false" :cancelling="cancelling" @cancel="emit('cancel', $event)" @inspect="emit('page', page)" />
      <div class="flex flex-wrap items-center justify-between gap-2">
        <h3 class="font-semibold text-sm">{{ uiText('执行项', 'Execution items') }} · {{ loaded ? total : '—' }}</h3>
        <button type="button" class="btn btn-sm btn-ghost" :disabled="loading" @click="emit('page', requestedPage)">{{ uiText('重新读取执行项', 'Reload items') }}</button>
      </div>
      <ReadReceipt :at="syncedAt" :busy="loading" :failed="!!error" />
      <p v-if="error" role="alert" class="text-error text-sm break-words">{{ displayText(error) }}</p>
      <p v-if="stale" class="text-warning text-sm">{{ uiText('仍显示上一份快照；读取成功前不视为最新。', 'Showing the previous snapshot until the next read succeeds.') }}</p>
      <p v-if="loading && !loaded" role="status">{{ uiText('正在读取执行项…', 'Loading execution items…') }}</p>
      <p v-else-if="loaded && !items.length && !error" class="text-sm text-base-content/70">{{ uiText('此运行暂无执行项。', 'No execution items for this run.') }}</p>
      <ol class="divide-y divide-base-300">
        <li v-for="(item, index) in items" :key="item.id" class="py-3 space-y-2 text-sm" data-testid="probe-item-row">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="font-semibold">{{ probeKindLabel(item.kind) }} · {{ probeStateLabel(item.state) }}</span>
            <span v-if="item.verdict" class="badge badge-outline badge-sm">{{ uiText('观测', 'Verdict') }}: {{ probeVerdictLabel(item.verdict) }}</span>
          </div>
          <p class="break-words text-sm">{{ displayName(nodeMap?.[item.node_logical_id]?.displayName, uiText(`节点 ${(page - 1) * pageSize + index + 1}（名称不可用）`, `Node ${(page - 1) * pageSize + index + 1} (name unavailable)`), item.node_logical_id) }} · {{ uiText('连接修订', 'Connection revision') }} {{ item.connection_revision ?? uiText('未知', 'unknown') }}</p>
          <p v-if="item.reason || item.observation_reason" class="break-words text-base-content/80">{{ displayText(formatObservationReasonLabel(item.reason || item.observation_reason)) }}</p>
          <p v-if="item.result_error" class="break-words text-warning">{{ formatObservationReasonLabel(item.result_error) }}</p>
          <ul v-if="item.platforms && Object.keys(item.platforms).length" class="space-y-1 text-xs break-words">
            <li v-for="(result, name) in item.platforms" :key="name">{{ name }}: {{ probeVerdictLabel(result.verdict) }}<template v-if="result.reason"> · {{ formatObservationReasonLabel(result.reason) }}</template></li>
          </ul>
          <time v-if="item.finished_at || item.started_at" class="text-xs tabular-nums">{{ new Date(item.finished_at || item.started_at || '').toLocaleString() }}</time>
          <div class="flex flex-wrap gap-2">
            <a class="btn btn-sm btn-ghost" @click="emit('open-node')" :href="`#/nodes?node=${encodeURIComponent(item.node_logical_id)}`">{{ uiText('打开节点当前详情', 'Open current node details') }}</a>
            <button v-if="item.observation_id" type="button" class="btn btn-sm btn-outline" @click="emit('inspect', item)">{{ uiText('查看该项精确观测', 'Inspect exact observation') }}</button>
            <span v-else class="text-xs text-base-content/70 self-center">{{ uiText('无已关联观测；不能解释为节点不可用。', 'No linked observation; this does not imply an unavailable node.') }}</span>
          </div>
        </li>
      </ol>
      <nav v-if="loaded && total > pageSize" class="flex flex-wrap items-center justify-between gap-2" :aria-label="uiText('执行项分页', 'Item pagination')">
        <button type="button" class="btn btn-sm" :disabled="loading || page <= 1" @click="emit('page', page - 1)">{{ uiText('上一页', 'Previous') }}</button>
        <span class="text-sm tabular-nums">{{ page }} / {{ maxPage }}</span>
        <button type="button" class="btn btn-sm" :disabled="loading || page >= maxPage" @click="emit('page', page + 1)">{{ uiText('下一页', 'Next') }}</button>
      </nav>
      <ProbeEvidenceSheet :node-map="nodeMap" :open="!!selectedItem?.observation_id" :run="run" :observations="observation ? [observation] : []" :loading="observationLoading" :error="observationError" :total="observation ? 1 : 0" :page="1" :page-size="1" @page="selectedItem && emit('inspect', selectedItem)" @close="emit('close-observation')" />
    </div>
  </DrawerCard>
</template>
