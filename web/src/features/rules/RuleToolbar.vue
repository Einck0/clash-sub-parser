<script setup lang="ts">
import {
  PlusIcon, MagnifyingGlassIcon, XMarkIcon, ShieldCheckIcon, FolderIcon,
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
defineProps<{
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
        <input id="rules-search-input" v-model="query" type="text" class="input input-sm w-full pl-9 pr-9" :placeholder="t('rules.searchPlaceholder')" />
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
  </PageToolbar>
</template>
