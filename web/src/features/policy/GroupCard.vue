<script setup lang="ts">
import { computed, ref } from 'vue'
import { ChevronDownIcon, ChevronUpIcon } from '@heroicons/vue/24/outline'
import type { PolicyGroup } from './policyTypes'
import { groupTypeLabel, groupTypeSupportedTargets, normalizeGroupSources, sourceKindLabel, computeSourceSemantics } from './policyTypes'
import { uiText } from '../../locales/redesign'
import { t } from '../../locales'
import { displayName } from '../../utils/displayNames'

const props = withDefaults(defineProps<{
  group: PolicyGroup
  availableGroups?: PolicyGroup[]
  availableNodes?: Array<{ logicalId?: string; logical_id?: string; displayName?: string; display_name?: string }>
  selected?: boolean
  canMoveUp?: boolean
  canMoveDown?: boolean
}>(), { availableGroups: () => [], availableNodes: () => [], selected: false, canMoveUp: false, canMoveDown: false })
const emit = defineEmits<{
  (e: 'select', group: PolicyGroup): void
  (e: 'edit', group: PolicyGroup): void
  (e: 'delete', id: string): void
  (e: 'manage-edges', group: PolicyGroup): void
  (e: 'move-up', group: PolicyGroup): void
  (e: 'move-down', group: PolicyGroup): void
}>()
const expanded = ref(false)
const sources = computed(() => normalizeGroupSources(props.group))
const sourceSemantics = computed(() => computeSourceSemantics(sources.value))
function nodeName(id?: string) {
  const node = props.availableNodes.find(n => (n.logicalId || n.logical_id) === id)
  return displayName(node?.displayName || node?.display_name, uiText('节点名称不可用', 'Node name unavailable'), id)
}
function groupName(id?: string) {
  return displayName(props.availableGroups.find(g => g.id === id)?.name, uiText('策略组名称不可用', 'Group name unavailable'), id)
}
</script>

<template>
  <article class="csp-ledger-row p-3 sm:px-3.5 sm:py-2.5 space-y-2.5 min-w-0 transition-colors hover:bg-[var(--csp-row-hover)]" :class="{ 'bg-base-200': selected }" data-testid="group-card">
    <div class="flex flex-wrap items-start justify-between gap-2.5">
      <div class="min-w-0 flex-1 basis-56">
        <button type="button" class="text-left text-[13px] tracking-[-0.01em] font-semibold hover:underline break-words" data-testid="group-open-btn" @click="emit('select', group)">{{ displayName(group.name, uiText('未命名策略组', 'Unnamed group'), group.id) }}</button>
        <div class="flex flex-wrap items-center gap-x-2.5 gap-y-1 mt-1 text-xs text-[var(--csp-text-muted)] tabular-nums">
          <span class="font-mono text-[11px] px-1.5 py-0.5 rounded bg-[var(--csp-surface-muted)] border border-[var(--csp-border)] text-base-content/75">{{ groupTypeLabel(group.group_type) }}</span>
          <span>{{ uiText('来源', 'Sources') }} {{ sources.length }}</span>
          <span v-if="group.inherit_global_filter === false" class="text-warning" data-testid="group-standalone-pool-badge">{{ uiText('不继承全局筛选', 'Global filter not inherited') }}</span>
          <span v-if="!sources.length">{{ uiText('尚无成员来源', 'No member sources') }}</span>
        </div>
      </div>
      <div class="flex flex-wrap items-center gap-1">
        <button type="button" class="csp-btn-subtle btn btn-xs h-7 min-h-7 px-2" data-testid="group-sources-btn" @click="emit('manage-edges', group)">{{ uiText('成员来源', 'Member sources') }}</button>
        <button type="button" class="btn btn-xs h-7 min-h-7 px-2 btn-ghost" :title="uiText('编辑策略组', 'Edit group')" @click="emit('edit', group)">{{ t('common.edit') }}</button>
        <button type="button" class="btn btn-xs h-7 min-h-7 px-2 btn-ghost text-error/80 hover:text-error" :title="uiText('删除策略组', 'Delete group')" @click="emit('delete', group.id)">{{ t('common.delete') }}</button>
      </div>
    </div>
    <div class="flex flex-wrap items-center gap-2 text-xs">
      <span class="text-base-content/65">{{ uiText('顺序', 'Order') }} {{ group.position ?? 0 }}</span>
      <button type="button" class="btn btn-ghost btn-xs" :disabled="!canMoveUp" :aria-label="uiText('上移策略组', 'Move group up')" data-testid="group-move-up-btn" @click="emit('move-up', group)"><ChevronUpIcon class="w-4 h-4" /></button>
      <button type="button" class="btn btn-ghost btn-xs" :disabled="!canMoveDown" :aria-label="uiText('下移策略组', 'Move group down')" data-testid="group-move-down-btn" @click="emit('move-down', group)"><ChevronDownIcon class="w-4 h-4" /></button>
      <button type="button" class="btn btn-xs btn-ghost ml-auto" :aria-expanded="expanded" :aria-controls="`group-sources-${group.id}`" data-testid="group-disclosure-btn" @click="expanded = !expanded">{{ expanded ? uiText('收起来源', 'Hide sources') : uiText('查看来源顺序', 'Review source order') }}</button>
    </div>
    <div v-if="expanded" :id="`group-sources-${group.id}`" class="border-t border-base-300 pt-3 space-y-2 min-w-0">
      <p class="text-xs text-base-content/65">{{ uiText('来源由上至下加入或移除成员；实际成员可在编辑器中预览。', 'Sources add or remove members from top to bottom. Preview resolved members in the editor.') }}</p>
      <ol class="list-decimal pl-5 space-y-2 text-xs">
        <li v-for="(item, index) in sourceSemantics" :key="item.source.id || index" class="pl-1 break-words">
          <span :class="item.source.operation === 'remove' ? 'text-warning' : ''">{{ item.source.operation === 'remove' ? uiText('移除', 'Remove') : uiText('加入', 'Add') }}</span>
          · {{ sourceKindLabel(item.source.kind) }} ·
          <span v-if="item.source.kind === 'manual_node'">{{ nodeName(item.source.node_logical_id) }}</span>
          <span v-else-if="item.source.kind === 'group_ref' || item.source.kind === 'group_nodes'">{{ groupName(item.source.target_group_id) }}</span>
          <code v-else-if="item.source.kind === 'regex'">{{ item.source.pattern }}</code>
          <span v-else-if="item.source.kind === 'filter'">{{ item.source.filter_spec?.conditions?.length || 0 }} {{ uiText('项条件', 'conditions') }}</span>
          <span v-else>{{ item.source.builtin_name }}</span>
          <span v-if="item.isReEntry" class="text-base-content/65"> · {{ uiText('移除后重新加入', 'Added again after removal') }}</span>
        </li>
      </ol>
      <p v-if="!sources.length" class="text-sm text-base-content/65">{{ uiText('添加节点、子策略组或匹配条件以组成此策略组。', 'Add nodes, child groups or matching conditions to populate this group.') }}</p>
      <p class="text-xs text-base-content/65">{{ uiText('支持客户端', 'Supported clients') }}: {{ groupTypeSupportedTargets(group.group_type).join(' / ') }}</p>
    </div>
  </article>
</template>
