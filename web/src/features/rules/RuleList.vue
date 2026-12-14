<script setup lang="ts">
import { computed } from 'vue'
import { ChevronDownIcon, ChevronRightIcon, ChevronUpIcon } from '@heroicons/vue/24/outline'
import { type PolicyRuleView, type RuleCategory } from './rulesTypes'
import RuleLedgerRow from './RuleLedgerRow.vue'
import { t } from '../../locales'
import { uiText } from '../../locales/redesign'
import { displayName } from '../../utils/displayNames'
const props = defineProps<{
  categories: RuleCategory[]
  rulesByCategory: { map: Map<string, PolicyRuleView[]>; uncategorized: PolicyRuleView[] }
  filteredRules: PolicyRuleView[]
  selectedCategoryId: string | null
  isSearching: boolean
  ordered?: boolean
  groupNameMap: Map<string, string>
  collapsedCategories: Record<string, boolean>
  busy?: boolean
}>()
const emit = defineEmits<{
  'toggle-collapse': [catId: string]
  'create-rule-for-category': [catId?: string]
  'edit-rule': [rule: PolicyRuleView]
  'delete-rule': [rule: PolicyRuleView]
  'move-rule': [ruleId: string, direction: 'up' | 'down']
  'toggle-enabled': [rule: PolicyRuleView]
  'move-category': [categoryId: string, direction: 'up' | 'down']
  'clear-search': []
}>()
const categoryNames = computed(() => new Map(props.categories.map(category => [category.id, category.name])))
const sections = computed(() => {
  const list = props.categories.map((cat, index) => ({
    id: cat.id, name: cat.name, weight: cat.sort_order as number | undefined, rules: props.rulesByCategory.map.get(cat.id) || [],
    categoryId: cat.id as string | undefined, canMoveUp: index > 0, canMoveDown: index < props.categories.length - 1,
  }))
  if (props.rulesByCategory.uncategorized.length) list.push({
    id: 'uncategorized', name: t('rules.uncategorized'), rules: props.rulesByCategory.uncategorized,
    categoryId: undefined, weight: undefined, canMoveUp: false, canMoveDown: false,
  })
  return list.filter(section => !props.selectedCategoryId || props.selectedCategoryId === 'all' || props.selectedCategoryId === section.id)
})
function targetName(rule: PolicyRuleView) {
  return rule.builtin_target || (rule.target_group_id
    ? displayName(props.groupNameMap.get(rule.target_group_id), uiText('策略组不可用', 'Unavailable group'), rule.target_group_id) : '—')
}
function categoryName(rule: PolicyRuleView) {
  return categoryNames.value.get(rule.category_id || '') || rule.category || t('rules.uncategorized')
}
</script>

<template>
  <fieldset class="csp-data-surface min-w-0" :disabled="busy" :aria-busy="busy">
    <template v-if="isSearching || ordered">
      <header class="flex flex-wrap items-center justify-between gap-2 px-4 py-2 bg-[var(--csp-surface-muted)]">
        <h3 class="font-semibold text-sm">{{ isSearching ? uiText('筛选结果', 'Filtered rules') : uiText('保存顺序', 'Saved order') }} · {{ filteredRules.length }}</h3>
        <button v-if="isSearching || selectedCategoryId" type="button" class="btn btn-sm btn-ghost" data-testid="rules-reset-filters" @click="emit('clear-search')">{{ uiText('清空筛选', 'Reset filters') }}</button>
      </header>
      <p v-if="!filteredRules.length" class="csp-empty">{{ isSearching ? uiText('没有匹配的规则，请更换关键词。', 'No matching rules. Try another search.') : t('rules.emptyTitle') }}</p>
      <div v-else :data-testid="isSearching ? 'rule-search-results' : 'rule-saved-order'">
        <RuleLedgerRow v-for="rule in filteredRules" :key="rule.id" :rule="rule" :target-name="targetName(rule)" :category-name="categoryName(rule)" @edit="emit('edit-rule', $event)" @delete="emit('delete-rule', $event)" @toggle="emit('toggle-enabled', $event)" />
      </div>
    </template>
    <template v-else>
      <section v-for="section in sections" :key="section.id" :data-testid="`rule-category-${section.id}`">
        <header class="flex flex-wrap items-center justify-between gap-2 bg-[var(--csp-surface-muted)] px-3 py-2 border-b border-[var(--csp-border)]" data-testid="category-header">
          <button type="button" class="flex flex-1 items-center gap-2 min-w-0 basis-48 text-left text-sm min-h-9 font-semibold"
            :aria-expanded="!collapsedCategories[section.id]" :aria-controls="`rule-category-body-${section.id}`" data-testid="category-header-left" @click="emit('toggle-collapse', section.id)">
            <component :is="collapsedCategories[section.id] ? ChevronRightIcon : ChevronDownIcon" class="size-4 shrink-0" />
            <span class="break-words [overflow-wrap:anywhere]" data-testid="category-title">{{ section.name }}</span>
            <span class="text-xs font-normal tabular-nums text-[var(--csp-text-muted)]">{{ section.rules.length }}</span>
            <span v-if="section.weight != null" class="text-xs font-normal tabular-nums text-[var(--csp-text-muted)]">· {{ t('rules.categoryWeight') }} {{ section.weight }}</span>
          </button>
          <div class="flex flex-wrap items-center gap-1">
            <template v-if="section.categoryId">
              <button type="button" class="btn btn-sm btn-square btn-ghost" :disabled="!section.canMoveUp" :title="t('rules.moveUp')" :aria-label="uiText('上移分类', 'Move category up')" data-testid="category-move-up" @click="emit('move-category', section.categoryId, 'up')"><ChevronUpIcon class="size-4" /></button>
              <button type="button" class="btn btn-sm btn-square btn-ghost" :disabled="!section.canMoveDown" :title="t('rules.moveDown')" :aria-label="uiText('下移分类', 'Move category down')" data-testid="category-move-down" @click="emit('move-category', section.categoryId, 'down')"><ChevronDownIcon class="size-4" /></button>
            </template>
            <button type="button" class="btn btn-sm csp-btn-subtle" @click="emit('create-rule-for-category', section.categoryId ?? '')">{{ uiText('添加规则', 'Add rule') }}</button>
          </div>
        </header>
        <div v-show="!collapsedCategories[section.id]" :id="`rule-category-body-${section.id}`">
          <RuleLedgerRow v-for="(rule, index) in section.rules" :key="rule.id" :rule="rule" :target-name="targetName(rule)" reorder :can-move-up="index > 0" :can-move-down="index < section.rules.length - 1" @edit="emit('edit-rule', $event)" @delete="emit('delete-rule', $event)" @move="(id, direction) => emit('move-rule', id, direction)" @toggle="emit('toggle-enabled', $event)" />
          <p v-if="!section.rules.length" class="csp-empty text-xs py-4">{{ uiText('此分类还没有规则。', 'No rules in this category yet.') }}</p>
        </div>
      </section>
      <div v-if="!sections.length" class="csp-empty space-y-3"><p>{{ t('rules.emptyTitle') }}</p><button type="button" class="btn btn-primary btn-sm h-8 min-h-8" @click="emit('create-rule-for-category')">{{ uiText('添加规则', 'Add rule') }}</button></div>
    </template>
  </fieldset>
</template>
