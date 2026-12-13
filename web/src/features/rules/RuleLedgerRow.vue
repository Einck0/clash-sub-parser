<script setup lang="ts">
import { computed } from 'vue'
import { ChevronUpIcon, ChevronDownIcon, TrashIcon } from '@heroicons/vue/24/outline'
import { type PolicyRuleView, parseRuleExpression, ruleTitle } from './rulesTypes'
import { uiText } from '../../locales/redesign'
import { t } from '../../locales'
const props = defineProps<{
  rule: PolicyRuleView
  targetName: string
  categoryName?: string
  canMoveUp?: boolean
  canMoveDown?: boolean
  reorder?: boolean
}>()
const emit = defineEmits<{
  edit: [rule: PolicyRuleView]
  delete: [rule: PolicyRuleView]
  move: [id: string, direction: 'up' | 'down']
  toggle: [rule: PolicyRuleView]
}>()
const parsed = computed(() => parseRuleExpression(props.rule.expression))
const title = computed(() => ruleTitle(props.rule))
function toggle(event: Event) {
  // The saved value stays visible until the server acknowledges the change.
  ;(event.target as HTMLInputElement).checked = props.rule.enabled
  emit('toggle', props.rule)
}
</script>
<template>
  <article class="csp-rule-row csp-ledger-row" data-testid="rule-ledger-row">
    <label class="rule-state flex items-center gap-2 text-xs">
      <input type="checkbox" class="toggle toggle-sm toggle-primary" :checked="rule.enabled" :aria-label="uiText('启用规则：', 'Enable rule: ') + title" data-testid="rule-enabled" @change="toggle" />
      <span class="sr-only">{{ t('common.status') }}</span>
      <span class="font-mono text-[11px] tabular-nums text-[var(--csp-text-subtle)]">{{ rule.position }}</span>
    </label>
    <div class="rule-match min-w-0 space-y-1" :class="{ 'text-[var(--csp-text-muted)]': !rule.enabled }">
      <button type="button" class="text-left text-sm font-medium break-words [overflow-wrap:anywhere] hover:underline" data-testid="rule-edit" @click="emit('edit', rule)">{{ title }}</button>
      <p class="text-xs break-words [overflow-wrap:anywhere] text-[var(--csp-text-muted)] flex flex-wrap items-center gap-x-2 gap-y-1"><span class="font-mono font-medium text-base-content">{{ parsed.type }}</span><span v-if="parsed.value && title !== parsed.value" class="font-mono">{{ parsed.value }}</span><span v-if="parsed.noResolve" class="font-mono">· no-resolve</span><span v-if="categoryName">· {{ categoryName }}</span><span v-if="!rule.enabled">· {{ uiText('已停用', 'Disabled') }}</span></p>
    </div>
    <div class="rule-target text-sm font-medium break-words [overflow-wrap:anywhere] min-w-0" :class="rule.builtin_target === 'DIRECT' ? 'text-success' : rule.builtin_target?.startsWith('REJECT') ? 'text-error' : 'text-primary'"><span class="sr-only">{{ t('rules.target') }} · </span>→ {{ targetName }}</div>
    <div class="rule-actions flex items-center justify-end gap-0.5">
      <template v-if="reorder">
        <button type="button" class="btn btn-sm btn-square btn-ghost" :disabled="!canMoveUp" :title="t('rules.moveUp')" :aria-label="uiText('上移规则', 'Move rule up')" data-testid="rule-move-up" @click="emit('move', rule.id, 'up')"><ChevronUpIcon class="size-4" /></button>
        <button type="button" class="btn btn-sm btn-square btn-ghost" :disabled="!canMoveDown" :title="t('rules.moveDown')" :aria-label="uiText('下移规则', 'Move rule down')" data-testid="rule-move-down" @click="emit('move', rule.id, 'down')"><ChevronDownIcon class="size-4" /></button>
      </template>
      <button type="button" class="btn btn-sm btn-square btn-ghost text-error" :title="t('common.delete')" :aria-label="uiText('删除规则：', 'Delete rule: ') + title" data-testid="rule-delete" @click="emit('delete', rule)"><TrashIcon class="size-4" /></button>
    </div>
  </article>
</template>

<style scoped>
.csp-rule-row { display: grid; grid-template-columns: auto minmax(0, 1fr) minmax(8rem, .45fr) auto; align-items: center; gap: .75rem; padding: .5rem 1rem; }
.rule-state { min-width: 4.5rem; cursor: pointer; }
.csp-rule-row:hover { background: var(--csp-row-hover); }
@media (max-width: 48rem), (pointer: coarse) {
  .rule-state, .rule-actions button, .rule-match button { min-height: 2.75rem; }
  .rule-actions button { min-width: 2.75rem; }
}
@media (max-width: 639px) {
  .csp-rule-row { grid-template-columns: minmax(0, 1fr) auto; gap: .5rem; padding: .75rem; }
  .rule-match { grid-column: 1 / -1; grid-row: 1; }
  .rule-target { grid-column: 1 / -1; }
}
</style>
