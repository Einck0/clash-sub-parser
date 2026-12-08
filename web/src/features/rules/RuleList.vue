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
  searchQuery: string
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
const sections = computed(() => {
  const list = props.categories.map((cat, index) => ({
    id: cat.id, name: cat.name, rules: props.rulesByCategory.map.get(cat.id) || [],
    categoryId: cat.id as string | undefined, canMoveUp: index > 0, canMoveDown: index < props.categories.length - 1,
  }))
  if (props.rulesByCategory.uncategorized.length) list.push({
    id: 'uncategorized', name: t('rules.uncategorized'), rules: props.rulesByCategory.uncategorized,
    categoryId: undefined, canMoveUp: false, canMoveDown: false,
  })
  return list.filter(section => !props.selectedCategoryId || props.selectedCategoryId === 'all' || props.selectedCategoryId === section.id)
})
function targetName(rule: PolicyRuleView) {
  return rule.builtin_target || (rule.target_group_id
    ? displayName(props.groupNameMap.get(rule.target_group_id), uiText('策略组不可用', 'Unavailable group'), rule.target_group_id) : '—')
}
function categoryName(rule: PolicyRuleView) {
  return props.categories.find(category => category.id === rule.category_id)?.name || rule.category || t('rules.uncategorized')
}
</script>

<template>
  <fieldset class="csp-rule-list space-y-5 min-w-0" :disabled="busy" :aria-busy="busy">
    <template v-if="isSearching">
      <header class="flex flex-wrap items-center justify-between gap-2 text-xs text-[var(--csp-text-muted)]"><p class="tabular-nums">{{ uiText('全部分类中搜索', 'Search across categories') }} · {{ filteredRules.length }} {{ uiText('项结果', 'results') }}</p><button type="button" class="btn btn-xs h-7 min-h-7 btn-ghost" @click="emit('clear-search')">{{ uiText('清除搜索', 'Clear search') }}</button></header>
      <p v-if="!filteredRules.length" class="csp-empty">{{ uiText('没有匹配的规则，请更换关键词。', 'No matching rules. Try another search.') }}</p>
      <div v-else class="csp-section csp-data-surface overflow-hidden" data-testid="rule-search-results">
        <RuleLedgerRow v-for="rule in filteredRules" :key="rule.id" :rule="rule" :target-name="targetName(rule)" :category-name="categoryName(rule)" @edit="emit('edit-rule', $event)" @delete="emit('delete-rule', $event)" @toggle="emit('toggle-enabled', $event)" />
      </div>
    </template>
    <template v-else>
      <section v-for="section in sections" :key="section.id" class="csp-section space-y-1.5" :data-testid="`rule-category-${section.id}`">
        <header class="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--csp-border)] pb-1.5" data-testid="category-header">
          <button type="button" class="flex items-center gap-1.5 min-w-0 text-left text-[13px] tracking-[-0.01em] font-semibold" :aria-expanded="!collapsedCategories[section.id]" :aria-controls="`rule-category-body-${section.id}`" data-testid="category-header-left" @click="emit('toggle-collapse', section.id)"><ChevronRightIcon v-if="collapsedCategories[section.id]" class="w-3.5 h-3.5 shrink-0 text-[var(--csp-text-muted)]" /><ChevronDownIcon v-else class="w-3.5 h-3.5 shrink-0 text-[var(--csp-text-muted)]" /><span class="break-words" data-testid="category-title">{{ section.name }}</span><span class="text-[11px] font-mono tabular-nums text-[var(--csp-text-muted)] font-normal">{{ section.rules.length }}</span></button>
          <div class="flex flex-wrap items-center gap-1">
            <template v-if="section.categoryId">
              <button type="button" class="btn btn-xs h-7 min-h-7 btn-ghost" :disabled="!section.canMoveUp" :aria-label="uiText('上移分类', 'Move category up')" data-testid="category-move-up" @click="emit('move-category', section.categoryId, 'up')"><ChevronUpIcon class="w-3.5 h-3.5" /></button>
              <button type="button" class="btn btn-xs h-7 min-h-7 btn-ghost" :disabled="!section.canMoveDown" :aria-label="uiText('下移分类', 'Move category down')" data-testid="category-move-down" @click="emit('move-category', section.categoryId, 'down')"><ChevronDownIcon class="w-3.5 h-3.5" /></button>
            </template>
            <button type="button" class="csp-btn-subtle btn btn-xs h-7 min-h-7 px-2" @click="emit('create-rule-for-category', section.categoryId)">{{ uiText('添加规则', 'Add rule') }}</button>
          </div>
        </header>
        <div v-show="!collapsedCategories[section.id]" :id="`rule-category-body-${section.id}`" :class="section.rules.length ? 'csp-data-surface overflow-hidden' : ''">
          <RuleLedgerRow v-for="(rule, index) in section.rules" :key="rule.id" :rule="rule" :target-name="targetName(rule)" reorder :can-move-up="index > 0" :can-move-down="index < section.rules.length - 1" @edit="emit('edit-rule', $event)" @delete="emit('delete-rule', $event)" @move="(id, direction) => emit('move-rule', id, direction)" @toggle="emit('toggle-enabled', $event)" />
          <p v-if="!section.rules.length" class="csp-empty text-xs py-4">{{ uiText('此分类还没有规则。', 'No rules in this category yet.') }}</p>
        </div>
      </section>
      <div v-if="!sections.length" class="csp-empty space-y-3"><p>{{ t('rules.emptyTitle') }}</p><button type="button" class="btn btn-primary btn-sm h-8 min-h-8" @click="emit('create-rule-for-category')">{{ uiText('添加规则', 'Add rule') }}</button></div>
    </template>
  </fieldset>
</template>
