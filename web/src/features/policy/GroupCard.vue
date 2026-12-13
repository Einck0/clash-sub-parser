<script setup lang="ts">
import { computed, ref, useId } from 'vue'
import { ChevronDownIcon, ChevronUpIcon, TrashIcon, AdjustmentsHorizontalIcon } from '@heroicons/vue/24/outline'
import { groupTypeLabel, groupTypeSupportedTargets, normalizeGroupSources, sourceKindLabel, computeSourceSemantics, type PolicyGroup } from './policyTypes'
import { uiText } from '../../locales/redesign'
import { displayName } from '../../utils/displayNames'

const props = defineProps<{
  group: PolicyGroup
  availableGroups?: PolicyGroup[]
  availableNodes?: Array<{ logicalId?: string; logical_id?: string; displayName?: string; display_name?: string }>
  selected?: boolean
  canMoveUp?: boolean
  canMoveDown?: boolean
  busy?: boolean
}>()
const emit = defineEmits<{
  select: [group: PolicyGroup]
  delete: [id: string]
  'manage-edges': [group: PolicyGroup]
  move: [id: string, direction: 'up' | 'down']
}>()
const detailId = useId()
const expanded = ref(false)
const name = computed(() => displayName(props.group.name, uiText('未命名策略组', 'Unnamed group'), props.group.id))
const sources = computed(() => normalizeGroupSources(props.group))
const ordered = computed(() => computeSourceSemantics(sources.value))
function nodeName(id?: string) {
  const node = props.availableNodes?.find(n => (n.logicalId || n.logical_id) === id)
  return displayName(node?.displayName || node?.display_name, uiText('节点名称不可用', 'Node name unavailable'), id)
}
function groupName(id?: string) {
  return displayName(props.availableGroups?.find(g => g.id === id)?.name, uiText('策略组名称不可用', 'Group name unavailable'), id)
}
</script>

<template>
  <article class="csp-ledger-row min-w-0 [overflow-wrap:anywhere]" data-testid="group-card" :aria-current="!!selected">
    <div class="group-line">
      <div class="identity min-w-0 text-left">
        <button type="button" class="text-sm font-medium text-left hover:underline" data-testid="group-open-btn" :disabled="busy" @click="emit('select', group)">{{ name }}</button>
        <p class="text-xs text-[var(--csp-text-muted)] mt-1">
          <span class="tabular-nums">{{ uiText('顺序', 'Order') }} {{ group.position ?? '—' }}</span> ·
          <span v-if="group.inherit_global_filter === false" class="text-warning" data-testid="group-standalone-pool-badge">{{ uiText('不继承全局筛选', 'Global filter not inherited') }}</span>
          <span v-else>{{ uiText('继承全局筛选', 'Global filter inherited') }}</span>
        </p>
      </div>
      <span class="group-mode text-[13px] text-[var(--csp-text-muted)]">{{ groupTypeLabel(group.group_type) }}</span>
      <button type="button" class="source-count flex gap-1 items-center text-[13px] min-h-9 hover:underline text-left" :aria-expanded="expanded" :aria-controls="detailId" data-testid="group-disclosure-btn" @click="expanded = !expanded">
        <span v-if="sources.length" class="tabular-nums">{{ uiText('来源', 'Sources') }} {{ sources.length }}</span>
        <span v-else class="text-warning">{{ uiText('尚无成员来源', 'No member sources') }}</span>
        <ChevronDownIcon class="size-4 shrink-0" :class="{ 'rotate-180': expanded }" />
      </button>
      <div class="group-actions flex items-center flex-wrap gap-1">
        <button type="button" class="btn btn-sm csp-btn-subtle mr-auto" data-testid="group-sources-btn" :disabled="busy" @click="emit('manage-edges', group)"><AdjustmentsHorizontalIcon class="size-4" />{{ uiText('成员来源', 'Member sources') }}</button>
        <button type="button" class="btn btn-ghost btn-square btn-sm" :disabled="busy || !canMoveUp" :title="uiText('上移策略组', 'Move group up')" :aria-label="uiText('上移策略组：', 'Move group up: ') + name" data-testid="group-move-up-btn" @click="emit('move', group.id, 'up')"><ChevronUpIcon class="size-4" /></button>
        <button type="button" class="btn btn-ghost btn-square btn-sm" :disabled="busy || !canMoveDown" :title="uiText('下移策略组', 'Move group down')" :aria-label="uiText('下移策略组：', 'Move group down: ') + name" data-testid="group-move-down-btn" @click="emit('move', group.id, 'down')"><ChevronDownIcon class="size-4" /></button>
        <button type="button" class="btn btn-ghost btn-square btn-sm text-error" :disabled="busy" :title="uiText('删除策略组', 'Delete group')" :aria-label="uiText('删除策略组：', 'Delete group: ') + name" data-testid="group-delete-btn" @click="emit('delete', group.id)"><TrashIcon class="size-4" /></button>
      </div>
    </div>
    <div v-if="expanded" :id="detailId" class="bg-[var(--csp-surface-muted)] p-4 text-[13px] space-y-3">
      <ol class="list-decimal pl-5 space-y-2 marker:text-[var(--csp-text-muted)]">
        <li v-for="({ source, isReEntry }, index) in ordered" :key="source.id || index" class="pl-1">
          <span :class="source.operation === 'remove' ? 'text-warning' : ''">{{ source.operation === 'remove' ? uiText('移除', 'Remove') : uiText('加入', 'Add') }} · {{ sourceKindLabel(source.kind) }}</span> ·
          <span v-if="source.kind === 'manual_node'">{{ nodeName(source.node_logical_id) }}</span>
          <span v-else-if="source.kind === 'group_ref' || source.kind === 'group_nodes'">{{ groupName(source.target_group_id) }}</span>
          <code v-else-if="source.kind === 'regex'">{{ source.pattern }}</code>
          <span v-else-if="source.kind === 'filter'">{{ source.filter_spec?.conditions?.length || 0 }} {{ uiText('项条件', 'conditions') }}</span>
          <span v-else>{{ source.builtin_name }}</span>
          <span v-if="isReEntry"> · {{ uiText('移除后重新加入', 'Added again after removal') }}</span>
        </li>
      </ol>
      <p class="text-xs text-[var(--csp-text-muted)]">{{ uiText('支持客户端', 'Supported clients') }}: {{ groupTypeSupportedTargets(group.group_type).join(' / ') }}</p>
    </div>
  </article>
</template>

<style scoped>
[aria-current="true"] { background: var(--csp-surface-muted); }
.group-line { display: grid; align-items: center; grid-template-columns: minmax(0,1fr) minmax(0,.7fr) minmax(0,.46fr) auto; gap: 1rem; padding: .75rem 1rem; }
@media (max-width: 900px) {
  .group-line { grid-template-columns: minmax(0,1fr) auto; gap: .25rem .75rem; }
  .group-mode { grid-column: 1; grid-row: 2; }
  .source-count { grid-column: 2; grid-row: 1; justify-self: end; }
}
@media (max-width: 640px) {
  .group-line { padding: .75rem; }
  .identity, .group-actions { grid-column: 1 / -1; }
  .source-count { grid-row: 2; max-width: 9rem; }
}
</style>
