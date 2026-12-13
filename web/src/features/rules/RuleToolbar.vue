<script setup lang="ts">
import { ref } from 'vue'
import {
  PlusIcon, MagnifyingGlassIcon, XMarkIcon, ShieldCheckIcon, FolderIcon, AdjustmentsHorizontalIcon,
  ArrowsPointingInIcon, ArrowsPointingOutIcon,
} from '@heroicons/vue/24/outline'
import PageToolbar from '../../ui/PageToolbar.vue'
import { t } from '../../locales'
import { uiText } from '../../locales/redesign'
import type { RuleCategory } from './rulesTypes'

const query = defineModel<string>('searchQuery', { required: true })
const category = defineModel<string | null>('category', { required: true })
const status = defineModel<'all' | 'enabled' | 'disabled'>('status', { required: true })
const ordered = defineModel<boolean>('ordered', { required: true })
const ruleType = defineModel<string>('ruleType', { required: true })
const target = defineModel<string>('target', { required: true })
const noResolveOnly = defineModel<boolean>('noResolveOnly', { required: true })
const showMore = ref(false)
defineProps<{
  ruleTypes: string[]
  targets: Map<string, string>
  categories: RuleCategory[]
  categoryCounts: Map<string, number>
  totalRulesCount: number
  filteredCount: number
  isSearching: boolean
  loading: boolean
  saving: boolean
  validating: boolean
}>()
defineEmits<{
  'clear-search': []
  'new-rule': []
  'manage-categories': []
  'validate-rules': []
  'expand-all': []
  'collapse-all': []
}>()
</script>

<template>
  <PageToolbar :title="t('rules.title')">
    <template #actions>
      <button type="button" class="btn btn-sm csp-btn-subtle" :disabled="saving || loading" @click="$emit('manage-categories')">
        <FolderIcon class="size-4" />{{ t('rules.manageCategories') }}
      </button>
      <button type="button" class="btn btn-sm csp-btn-subtle" :disabled="saving || validating || loading" @click="$emit('validate-rules')">
        <span v-if="validating" class="loading loading-spinner loading-xs" />
        <ShieldCheckIcon v-else class="size-4" />{{ t('rules.validateRules') }}
      </button>
      <button type="button" class="btn btn-sm btn-primary" :disabled="saving || loading" @click="$emit('new-rule')">
        <PlusIcon class="size-4" />{{ t('rules.newRule') }}
      </button>
    </template>
    <div class="flex flex-wrap items-center gap-2 w-full min-w-0">
      <div class="relative flex-[1_1_16rem] min-w-0 max-sm:basis-full">
        <label for="rules-search-input" class="sr-only">{{ t('rules.searchPlaceholder') }}</label>
        <MagnifyingGlassIcon class="size-4 absolute left-3 top-1/2 -translate-y-1/2 pointer-events-none z-1 text-[var(--csp-text-muted)]" />
        <input id="rules-search-input" v-model="query" type="text" class="input input-sm w-full pl-9 pr-9" :placeholder="uiText('名称、匹配值、目标、#序号', 'Name, match, target, #position')" />
        <button v-if="query" type="button" data-testid="rules-clear-query" class="btn btn-sm btn-square btn-ghost absolute right-0 top-0 z-1"
          :aria-label="uiText('清除搜索', 'Clear search')" :title="uiText('清除搜索', 'Clear search')" @click="$emit('clear-search')">
          <XMarkIcon class="size-4" />
        </button>
      </div>
      <label for="rules-category-filter" class="sr-only">{{ uiText('选择分类', 'Select category') }}</label>
      <select id="rules-category-filter" v-model="category" class="select select-sm min-w-0 flex-[1_1_10rem] sm:max-w-64">
        <option :value="null">{{ uiText('全部分类', 'All categories') }}</option>
        <option v-for="cat in categories" :key="cat.id" :value="cat.id">{{ cat.name }} ({{ categoryCounts.get(cat.id) ?? 0 }})</option>
        <option v-if="categoryCounts.get('uncategorized')" value="uncategorized">{{ t('rules.uncategorized') }} ({{ categoryCounts.get('uncategorized') }})</option>
      </select>
      <select v-model="status" data-testid="rule-status" :aria-label="t('common.status')" class="select select-sm w-32">
        <option value="all">{{ uiText('全部状态', 'All states') }}</option>
        <option value="enabled">{{ uiText('已启用', 'Enabled') }}</option>
        <option value="disabled">{{ uiText('已停用', 'Disabled') }}</option>
      </select>
      <button type="button" class="btn btn-sm csp-btn-subtle" data-testid="rule-more-filters" :aria-expanded="showMore"
        aria-controls="rule-advanced-filters" @click="showMore = !showMore">
        <AdjustmentsHorizontalIcon class="size-4" />{{ uiText('更多筛选', 'More filters') }}
      </button>
      <div class="flex flex-wrap gap-2 min-w-0 items-center text-xs tabular-nums text-[var(--csp-text-muted)] sm:ml-auto" role="status">
        <span v-if="loading" class="loading loading-spinner loading-xs" />
        <template v-else>
          <span v-if="isSearching || category">{{ filteredCount }} /</span>
          <span>{{ uiText(`${totalRulesCount} 规则`, `${totalRulesCount} rules`) }}</span>·
          <span>{{ uiText(`${categories.length} 分类`, `${categories.length} categories`) }}</span>
        </template>
      </div>
      <div v-if="!isSearching" class="csp-tabs flex flex-wrap" role="group" :aria-label="uiText('规则视图', 'Rule view')">
        <button type="button" class="csp-tab" :class="{ 'csp-tab-active': !ordered }" :aria-pressed="!ordered" data-testid="rules-grouped" @click="ordered = false">{{ uiText('按分类', 'By category') }}</button>
        <button type="button" class="csp-tab" :class="{ 'csp-tab-active': ordered }" :aria-pressed="ordered" data-testid="rules-ordered" @click="ordered = true">{{ uiText('保存顺序', 'Saved order') }}</button>
      </div>
      <div v-if="!isSearching && !ordered" class="flex ml-auto sm:ml-0">
        <button type="button" class="btn btn-sm btn-ghost btn-square" :aria-label="t('rules.expandAll')" :title="t('rules.expandAll')" @click="$emit('expand-all')"><ArrowsPointingOutIcon class="size-4" /></button>
        <button type="button" class="btn btn-sm btn-ghost btn-square" :aria-label="t('rules.collapseAll')" :title="t('rules.collapseAll')" @click="$emit('collapse-all')"><ArrowsPointingInIcon class="size-4" /></button>
      </div>
    </div>
    <div v-show="showMore" id="rule-advanced-filters" class="flex flex-wrap items-center gap-2 min-w-0 w-full">
      <select v-model="ruleType" class="select select-sm flex-1 basis-44 min-w-0 sm:max-w-64" data-testid="rule-type-filter" :aria-label="t('rules.ruleType')">
        <option value="">{{ uiText('全部匹配类型', 'All match types') }}</option>
        <option v-if="ruleType && !ruleTypes.includes(ruleType)" :value="ruleType">{{ ruleType }}</option>
        <option v-for="type in ruleTypes" :key="type" :value="type">{{ type }}</option>
      </select>
      <select v-model="target" class="select select-sm flex-1 basis-44 min-w-0 sm:max-w-64" data-testid="rule-target-filter" :aria-label="t('rules.target')">
        <option value="">{{ uiText('全部目标', 'All targets') }}</option>
        <option v-if="target && !targets.has(target)" :value="target">{{ uiText('目标不可用', 'Unavailable target') }}</option>
        <option v-for="[key, name] in targets" :key="key" :value="key">{{ name }}</option>
      </select>
      <label class="flex items-center gap-2 text-sm min-h-11 cursor-pointer">
        <input type="checkbox" class="checkbox checkbox-sm" data-testid="rule-no-resolve-only" v-model="noResolveOnly" />
        {{ uiText('仅 no-resolve', 'Only no-resolve') }}
      </label>
    </div>
    <div v-if="ruleType || target || noResolveOnly" class="flex flex-wrap gap-2 min-w-0 w-full" data-testid="rule-active-filters">
      <button v-if="ruleType" type="button" class="btn btn-sm csp-btn-subtle" :aria-label="uiText(`移除类型筛选：${ruleType}`, `Remove type filter: ${ruleType}`)" @click="ruleType = ''">
        {{ ruleType }} <XMarkIcon class="size-4 shrink-0" />
      </button>
      <button v-if="target" type="button" class="btn btn-sm csp-btn-subtle max-w-full h-auto whitespace-normal [overflow-wrap:anywhere]" @click="target = ''">
        <span class="sr-only">{{ uiText('移除目标筛选：', 'Remove target filter: ') }}</span>
        {{ targets.get(target) || uiText('目标不可用', 'Unavailable target') }} <XMarkIcon class="size-4 shrink-0" />
      </button>
      <button v-if="noResolveOnly" type="button" class="btn btn-sm csp-btn-subtle" :aria-label="uiText('移除 no-resolve 筛选', 'Remove no-resolve filter')" @click="noResolveOnly = false">
        no-resolve <XMarkIcon class="size-4 shrink-0" />
      </button>
    </div>
  </PageToolbar>
</template>

<style scoped>
@media (max-width: 48rem), (pointer: coarse) {
  :is(.btn, .select, .input, .csp-tab) { min-height: 2.75rem; }
  .btn-square { min-width: 2.75rem; }
  :is(.select, .input) { font-size: 1rem; }
}
</style>
