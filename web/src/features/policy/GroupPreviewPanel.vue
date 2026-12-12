<script setup lang="ts">
import { computed, ref } from 'vue'
import { ArrowPathIcon } from '@heroicons/vue/24/outline'
import { sourceKindLabel, type GroupDraftPreviewResponse, type ResolverDiagnostic } from './policyTypes'
import { uiText } from '../../locales/redesign'
import { displayName, displayText } from '../../utils/displayNames'

const props = withDefaults(defineProps<{
  loading?: boolean
  snapshot: GroupDraftPreviewResponse | null
  error?: string
  diagnostics?: Array<ResolverDiagnostic | string>
  isDraft?: boolean
  invalid?: boolean
  sourcesCount?: number
}>(), { isDraft: true, sourcesCount: 0 })
const emit = defineEmits<{ refresh: [] }>()
const query = ref('')
const members = computed(() => (props.snapshot?.members || []).map((member, index) => {
  const isGroup = member.kind === 'group' || member.kind === 'group_ref'
  const fallback = isGroup ? uiText('未知策略组（引用已失效）', 'Unavailable group') : uiText('未命名节点', 'Unnamed node')
  return {
    index, isGroup, isNode: member.kind === 'node' || member.kind === 'manual_node',
    name: member.builtin_name || displayName(member.display_name, fallback, member.node_logical_id || member.group_id),
    type: sourceKindLabel(member.kind),
  }
}))
const visible = computed(() => {
  const q = query.value.trim().toLowerCase()
  return q ? members.value.filter(row => `${row.name} ${row.type}`.toLowerCase().includes(q)) : members.value
})
const direct = computed(() => members.value.filter(row => row.isNode).length)
const groups = computed(() => members.value.filter(row => row.isGroup).length)
const reasons = computed(() => {
  const snapshot = props.snapshot
  return snapshot?.excluded_reasons?.length ? snapshot.excluded_reasons
    : Object.entries(snapshot?.exclusion_summary || {}).map(([reason, count]) => `${reason}: ${count}`)
})
</script>

<template>
  <section class="space-y-4 text-[13px] min-w-0 [overflow-wrap:anywhere]" data-testid="group-preview-panel" :aria-busy="loading">
    <header class="flex flex-wrap items-center justify-between gap-2" data-testid="preview-header">
      <div class="flex flex-wrap items-center min-w-0 gap-2">
        <h3 class="csp-section-title">{{ uiText('成员预览', 'Member preview') }}</h3>
        <span class="text-xs text-[var(--csp-text-muted)] shrink-0" data-testid="preview-state">{{ isDraft ? uiText('草稿', 'Draft') : uiText('实时', 'Live') }}</span>
      </div>
      <button type="button" class="btn btn-sm csp-btn-subtle shrink-0" :disabled="invalid" data-testid="preview-refresh" @click="emit('refresh')">
        <ArrowPathIcon class="size-4" :class="{ 'animate-spin': loading }" />{{ uiText('刷新预览', 'Refresh preview') }}
      </button>
    </header>
    <p v-if="error" class="text-error whitespace-pre-wrap" role="alert">{{ displayText(error) }}</p>
    <p v-else-if="loading" class="text-[var(--csp-text-muted)]" role="status">{{ uiText('正在计算成员…', 'Resolving members…') }}</p>
    <div data-testid="stage-realtime-results" class="space-y-3" aria-live="polite">
      <div class="grid grid-cols-3 gap-2 border-y border-[var(--csp-border)] py-3 text-xs text-[var(--csp-text-muted)] tabular-nums">
        <div data-testid="candidate-count">{{ uiText('候选节点', 'Candidates') }}<div class="text-lg text-base-content">{{ snapshot?.candidate_count ?? '—' }}</div></div>
        <div data-testid="member-count">{{ uiText('实际成员', 'Members') }}<div class="text-lg text-base-content">{{ snapshot?.member_count ?? snapshot?.members?.length ?? '—' }}</div></div>
        <div data-testid="excluded-count">{{ uiText('排除节点', 'Excluded') }}<div class="text-lg text-base-content">{{ snapshot?.excluded_count ?? '—' }}</div></div>
      </div>
      <p v-if="snapshot?.members" data-testid="member-composition">{{ uiText('直接节点', 'Direct nodes') }} {{ direct }} · {{ uiText('子组引用', 'Child groups') }} {{ groups }} · {{ uiText('含子组节点', 'Nodes including child groups') }} {{ snapshot.node_count ?? '—' }}</p>
      <p v-if="!direct && groups" data-testid="group-reference-explanation" class="text-xs text-[var(--csp-text-muted)]">{{ uiText('没有直接节点，但保留了子组入口。排除子组内的节点不会移除该入口。', 'Child group choices remain when their nodes are excluded.') }}</p>
      <details v-if="snapshot?.excluded_count">
        <summary class="cursor-pointer">{{ uiText('排除原因明细', 'Exclusion breakdown') }}</summary>
        <p v-for="(reason, idx) in reasons" :key="idx">{{ displayText(reason) }}</p>
        <p v-if="!reasons.length">{{ uiText('未提供具体原因。', 'No reasons were provided.') }}</p>
      </details>
    </div>
    <div data-testid="stage-diagnostics" class="space-y-2">
      <p v-if="!sourcesCount" class="text-warning">{{ uiText('尚无成员来源，请先添加。', 'No member sources yet.') }}</p>
      <p v-else-if="snapshot?.node_count === 0 && !members.length">{{ uiText('无匹配节点，请调整来源或筛选条件。', 'No nodes match these sources or filters.') }}</p>
      <p v-for="(diag, idx) in diagnostics" :key="idx" :class="typeof diag !== 'string' && (diag.severity === 'error' ? 'text-error' : diag.severity === 'warning' ? 'text-warning' : '')">
        {{ displayText(typeof diag === 'string' ? diag : diag.message) }}
      </p>
    </div>
    <div v-if="members.length" data-testid="stage-resolved-members" class="space-y-2">
      <input type="search" v-model="query" class="input input-sm w-full" data-testid="preview-member-search" :aria-label="uiText('搜索预览成员', 'Search preview members')" :placeholder="uiText('搜索预览成员', 'Search preview members')" @keydown.enter.prevent />
      <p v-if="!visible.length" role="status">{{ uiText('没有匹配的成员。', 'No matching members.') }}</p>
      <ol class="divide-y divide-[var(--csp-border)]">
        <li v-for="row in visible" :key="row.index" class="flex flex-wrap gap-2 py-2 items-baseline">
          <span class="text-xs text-[var(--csp-text-muted)] tabular-nums">{{ row.index + 1 }}</span>
          <span class="flex-1 min-w-0 basis-24">{{ row.name }}</span>
          <span class="text-xs text-[var(--csp-text-muted)]">{{ row.type }}</span>
        </li>
      </ol>
    </div>
  </section>
</template>
