<script setup lang="ts">
import { computed } from 'vue'
import { ChevronUpIcon, ChevronDownIcon } from '@heroicons/vue/24/outline'
import { type PolicyRuleView, parseRuleExpression } from './rulesTypes'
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
function toggle(event: Event) {
  // The saved value stays visible until the server acknowledges the change.
  ;(event.target as HTMLInputElement).checked = props.rule.enabled
  emit('toggle', props.rule)
}
</script>
<template>
  <article class="csp-rule-row csp-ledger-row transition-colors hover:bg-[var(--csp-row-hover)]" :class="{ 'text-base-content/50': !rule.enabled }" data-testid="rule-ledger-row">
    <label class="flex items-center gap-2 text-xs">
      <input type="checkbox" class="toggle toggle-xs toggle-primary" :checked="rule.enabled" :aria-label="uiText('启用规则：', 'Enable rule: ') + (rule.name || rule.expression)" data-testid="rule-enabled" @change="toggle" />
      <span class="sr-only">{{ t('common.status') }}</span>
      <span class="font-mono text-[11px] tabular-nums text-[var(--csp-text-subtle)]">{{ rule.position }}</span>
    </label>
    <div class="min-w-0 space-y-0.5">
      <button type="button" class="text-left text-[13px] font-medium break-words hover:underline" data-testid="rule-edit" @click="emit('edit', rule)">{{ rule.name || parsed.value || rule.expression }}</button>
      <p class="text-[11.5px] break-words text-[var(--csp-text-muted)] flex flex-wrap items-center gap-x-1.5 gap-y-0.5"><span class="font-mono text-[10.5px] px-1.5 py-px rounded bg-[var(--csp-surface-muted)] border border-[var(--csp-border)] text-base-content/75">{{ parsed.type }}</span><span v-if="rule.name" class="font-mono text-[11px]">{{ parsed.value || rule.expression }}</span><span v-if="parsed.noResolve" class="font-mono text-[11px]">· no-resolve</span><span v-if="categoryName">· {{ categoryName }}</span></p>
    </div>
    <div class="text-xs font-medium break-words min-w-0"><span class="md:sr-only text-[var(--csp-text-muted)]">{{ t('rules.target') }} · </span>{{ targetName }}</div>
    <div class="flex items-center justify-end gap-0.5">
      <template v-if="reorder">
        <button type="button" class="btn btn-xs h-7 min-h-7 btn-ghost" :disabled="!canMoveUp" :aria-label="uiText('上移规则', 'Move rule up')" data-testid="rule-move-up" @click="emit('move', rule.id, 'up')"><ChevronUpIcon class="w-3.5 h-3.5" /></button>
        <button type="button" class="btn btn-xs h-7 min-h-7 btn-ghost" :disabled="!canMoveDown" :aria-label="uiText('下移规则', 'Move rule down')" data-testid="rule-move-down" @click="emit('move', rule.id, 'down')"><ChevronDownIcon class="w-3.5 h-3.5" /></button>
      </template>
      <button type="button" class="btn btn-xs h-7 min-h-7 btn-ghost text-error/80 hover:text-error" :aria-label="uiText('删除规则：', 'Delete rule: ') + (rule.name || rule.expression)" data-testid="rule-delete" @click="emit('delete', rule)">{{ t('common.delete') }}</button>
    </div>
  </article>
</template>
