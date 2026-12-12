<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  CheckCircleIcon,
  ExclamationTriangleIcon,
  XMarkIcon,
  ArrowPathIcon,
} from '@heroicons/vue/24/outline'
import { useRules } from './useRules'
import type {
  PolicyRuleView,
  RuleCategory,
  CreateRulePayload,
  UpdateRulePayload,
  CreateCategoryPayload,
  UpdateCategoryPayload,
} from './rulesTypes'
import RuleToolbar from './RuleToolbar.vue'
import RuleList from './RuleList.vue'
import RuleEditorModal from './RuleEditorModal.vue'
import RuleCategoryModal from './RuleCategoryModal.vue'
import ConfirmModal from '../../ui/ConfirmModal.vue'
import { toastStore } from '../../ui/toast'
import { t } from '../../locales'
import { displayText } from '../../utils/displayNames'
import { uiText } from '../../locales/redesign'

const {
  categories,
  groupsError,
  sortedCategories,
  rules,
  filteredRules,
  rulesByCategory,
  groups,
  groupNameMap,
  loading,
  saving,
  validating,
  error,
  refreshRequired,
  searchQuery,
  selectedCategoryId,
  validationResult,
  totalRulesCount,
  categoryRulesCountMap,
  loadData,
  createCategory,
  updateCategory,
  deleteCategory,
  moveCategory,
  createRule,
  updateRule,
  deleteRule,
  toggleRuleEnabled,
  moveRule,
  backfillRules,
  validateRules,
  syncToUrl,
} = useRules()

const validationWarnings = computed(() => validationResult.value?.issues?.filter(issue => issue.severity === 'warning') || [])
const validationErrors = computed(() => validationResult.value?.issues?.filter(issue => issue.severity === 'error') || [])
const validationClean = computed(() => validationResult.value?.valid && validationWarnings.value.length === 0)
const ruleSaveError = ref('')
const deleteRuleError = ref('')
const backfillError = ref('')
const categorySaveError = ref('')
const actionError = ref('')
const actionNotice = ref('')

async function handleToggleRule(rule: PolicyRuleView) {
  if (saving.value) return
  actionError.value = ''
  actionNotice.value = ''
  const enabled = !rule.enabled
  try {
    await toggleRuleEnabled(rule)
    validationResult.value = null
    if (!refreshRequired.value) actionNotice.value = enabled
      ? uiText('规则已启用，后续实时导出会使用它。', 'Rule enabled; live exports will use it.')
      : uiText('规则已停用，仍保留在列表中，但不参与实际导出。', 'Rule disabled; it remains editable here but is excluded from exports.')
  } catch (err) {
    actionError.value = displayText(err instanceof Error ? err.message : t('common.error'))
  }
}
async function handleMoveRule(id: string, direction: 'up' | 'down') {
  try { await moveRule(id, direction); validationResult.value = null }
  catch (err) { actionError.value = displayText(err instanceof Error ? err.message : t('common.error')) }
}
async function handleMoveCategory(id: string, direction: 'up' | 'down') {
  categorySaveError.value = ''
  try { await moveCategory(id, direction) }
  catch (err) {
    categorySaveError.value = displayText(err instanceof Error ? err.message : t('common.error'))
    actionError.value = categorySaveError.value
  }
}

onMounted(async () => {
  try {
    await loadData()
  } catch (err) {
    toastStore.push({
      message: err instanceof Error ? err.message : t('common.error'),
      tone: 'error',
    })
  }
})

// URL Sync on query/category changes
watch([searchQuery, selectedCategoryId], () => {
  syncToUrl()
})

// Cross-category search should not be truncated by a previously active category
watch(searchQuery, (newQ) => {
  if (newQ.trim()) {
    selectedCategoryId.value = null
  }
})

// If user explicitly chooses a category while search is active, clear search query to show that category
watch(selectedCategoryId, (newCat) => {
  if (newCat && newCat !== 'all' && searchQuery.value) {
    searchQuery.value = ''
  }
})

// Category accordion collapse state
const collapsedCategories = ref<Record<string, boolean>>({})

function toggleCategoryCollapse(catId: string) {
  collapsedCategories.value[catId] = !collapsedCategories.value[catId]
}

function expandAll() {
  collapsedCategories.value = {}
}

function collapseAll() {
  const map: Record<string, boolean> = {}
  for (const cat of categories.value) {
    map[cat.id] = true
  }
  map['uncategorized'] = true
  collapsedCategories.value = map
}

const status = ref<'all' | 'enabled' | 'disabled'>('all')
const ordered = ref(false)
const isSearching = computed(() => !!searchQuery.value.trim() || status.value !== 'all')
const matches = computed(() => status.value === 'all' ? filteredRules.value
  : filteredRules.value.filter(rule => rule.enabled === (status.value === 'enabled')))
const blocked = computed(() => saving.value || refreshRequired.value || validating.value || !!error.value)

watch(selectedCategoryId, id => {
  if (id) collapsedCategories.value[id] = false
})
watch([rules, categories], () => {
  validationResult.value = null
  actionError.value = ''
  actionNotice.value = ''
})

// Rule Editor Dialog
const ruleModalOpen = ref(false)
const editingRule = ref<PolicyRuleView | null>(null)
const defaultCategoryIdForNew = ref<string | undefined>(undefined)

function openCreateRuleModal(categoryId?: string) {
  if (refreshRequired.value || loading.value || saving.value) return
  ruleSaveError.value = ''
  editingRule.value = null
  const chosen = categoryId ?? selectedCategoryId.value ?? sortedCategories.value[0]?.id
  defaultCategoryIdForNew.value = categories.value.some(category => category.id === chosen) ? chosen : ''
  ruleModalOpen.value = true
}

function openEditRuleModal(rule: PolicyRuleView) {
  if (refreshRequired.value || loading.value || saving.value) return
  ruleSaveError.value = ''
  editingRule.value = rule
  ruleModalOpen.value = true
}

async function handleSaveRule(payload: CreateRulePayload | UpdateRulePayload) {
  if (saving.value) return
  ruleSaveError.value = ''
  try {
    if (editingRule.value) {
      await updateRule(editingRule.value.id, payload)
      if (!refreshRequired.value) toastStore.push({ message: t('common.success'), tone: 'success' })
    } else {
      await createRule(payload as CreateRulePayload)
      if (!refreshRequired.value) toastStore.push({ message: t('common.success'), tone: 'success' })
    }
    ruleModalOpen.value = false
    editingRule.value = null
    validationResult.value = null
  } catch (err) {
    ruleSaveError.value = displayText(err instanceof Error ? err.message : t('common.error'))
  }
}

// Delete Rule confirmation
const deleteRuleConfirmOpen = ref(false)
const ruleToDelete = ref<PolicyRuleView | null>(null)

function confirmDeleteRule(rule: PolicyRuleView) {
  deleteRuleError.value = ''
  ruleToDelete.value = rule
  deleteRuleConfirmOpen.value = true
}

async function handleDeleteRule() {
  if (!ruleToDelete.value || saving.value) return
  deleteRuleError.value = ''
  try {
    await deleteRule(ruleToDelete.value.id)
    deleteRuleConfirmOpen.value = false
    ruleToDelete.value = null
    validationResult.value = null
    if (!refreshRequired.value) toastStore.push({ message: t('common.success'), tone: 'success' })
  } catch (err) {
    deleteRuleError.value = displayText(err instanceof Error ? err.message : t('common.error'))
  }
}

// Category Management Modal
const categoryModalOpen = ref(false)
const categoryModal = ref<{
  createSucceeded: () => void
  updateSucceeded: () => void
  deleteSucceeded: () => void
} | null>(null)

function openCategoryModal() {
  categorySaveError.value = ''
  categoryModalOpen.value = true
}

async function handleCreateCategory(payload: CreateCategoryPayload) {
  categorySaveError.value = ''
  try {
    await createCategory(payload)
    categoryModal.value?.createSucceeded()
    if (!refreshRequired.value) toastStore.push({ message: t('common.success'), tone: 'success' })
  } catch (err) {
    categorySaveError.value = displayText(err instanceof Error ? err.message : t('common.error'))
  }
}

async function handleUpdateCategory(id: string, payload: UpdateCategoryPayload) {
  categorySaveError.value = ''
  try {
    await updateCategory(id, payload)
    categoryModal.value?.updateSucceeded()
    if (!refreshRequired.value) toastStore.push({ message: t('common.success'), tone: 'success' })
  } catch (err) {
    categorySaveError.value = displayText(err instanceof Error ? err.message : t('common.error'))
  }
}

async function handleDeleteCategory(cat: RuleCategory) {
  categorySaveError.value = ''
  try {
    await deleteCategory(cat.id)
    if (selectedCategoryId.value === cat.id) selectedCategoryId.value = null
    categoryModal.value?.deleteSucceeded()
    if (!refreshRequired.value) toastStore.push({ message: t('common.success'), tone: 'success' })
  } catch (err) {
    categorySaveError.value = displayText(err instanceof Error ? err.message : t('common.error'))
  }
}

// Backfill confirmation
const backfillConfirmOpen = ref(false)

function confirmBackfill() {
  backfillError.value = ''
  backfillConfirmOpen.value = true
}

async function handleBackfill() {
  if (saving.value) return
  backfillError.value = ''
  try {
    const res = await backfillRules()
    backfillConfirmOpen.value = false
    if (!refreshRequired.value) toastStore.push({
      message: t('rules.backfillSuccess', { count: res.count }),
      tone: 'success',
    })
  } catch (err) {
    backfillError.value = displayText(err instanceof Error ? err.message : t('common.error'))
  }
}

// Topology validation
async function handleValidateRules() {
  try {
    const res = await validateRules()
    if (res.valid && !res.issues?.some(issue => issue.severity === 'warning')) {
      toastStore.push({ message: t('rules.topologyValid'), tone: 'success' })
    } else {
      toastStore.push({ message: res.valid ? uiText('校验通过，有警告', 'Validation passed with warnings') : t('rules.topologyInvalid'), tone: 'warning' })
    }
  } catch (err) {
    toastStore.push({
      message: err instanceof Error ? err.message : t('common.error'),
      tone: 'error',
    })
  }
}

async function retryLoad() {
  try { await loadData() } catch { /* The persistent read error stays visible. */ }
}

function handleClearSearch() {
  searchQuery.value = ''
  selectedCategoryId.value = null
  status.value = 'all'
}
</script>

<template>
  <div class="csp-workspace space-y-5" data-testid="rules-root">
    <h2 id="rules-title" class="sr-only">{{ t('rules.title') }}</h2>

    <RuleToolbar
      v-model:search-query="searchQuery"
      v-model:category="selectedCategoryId"
      v-model:status="status"
      v-model:ordered="ordered"
      :categories="sortedCategories"
      :category-counts="categoryRulesCountMap"
      :total-rules-count="totalRulesCount"
      :filtered-count="matches.length"
      :is-searching="isSearching"
      :loading="loading"
      :saving="blocked"
      :validating="validating"
      @new-rule="openCreateRuleModal()"
      @manage-categories="openCategoryModal"
      @validate-rules="handleValidateRules"
      @expand-all="expandAll"
      @collapse-all="collapseAll"
      @clear-search="searchQuery = ''"
    />

    <div v-if="groupsError && !error" role="alert" class="flex flex-wrap items-center justify-between gap-2 text-sm text-warning" data-testid="rule-target-read-error">
      <p class="min-w-0 break-words">{{ uiText('目标名称未能更新；现有规则仍可查看。', 'Target names could not be updated; existing rules remain readable.') }} {{ displayText(groupsError) }}</p>
      <button type="button" class="btn btn-sm btn-ghost" :disabled="loading || saving" @click="retryLoad">{{ t('common.retry') }}</button>
    </div>
    <p v-if="actionNotice" role="status" class="alert alert-success text-sm break-words" data-testid="rule-action-notice">{{ actionNotice }}</p>
    <p v-if="actionError" role="alert" class="alert alert-error text-sm break-words" data-testid="rule-action-error">{{ actionError }}</p>

    <!-- Topology Validation Banner (if executed) -->
    <div
      v-if="validationResult"
      class="alert p-3 rounded-lg border flex items-start justify-between gap-3 [overflow-wrap:anywhere]" role="status"
      :class="validationClean ? 'bg-success/10 border-success/30 text-base-content' : 'bg-warning/10 border-warning/30 text-base-content'"
    >
      <div class="flex items-start gap-2.5">
        <CheckCircleIcon v-if="validationClean" class="w-5 h-5 text-success shrink-0 mt-0.5" />
        <ExclamationTriangleIcon v-else class="w-5 h-5 text-warning shrink-0 mt-0.5" />
        <div>
          <h4 class="font-semibold text-xs md:text-sm">
            {{ validationResult.valid ? (validationWarnings.length ? uiText('校验通过，有警告', 'Validation passed with warnings') : t('rules.topologyValid')) : t('rules.topologyInvalid') }}
          </h4>
          <p class="text-xs opacity-80 mt-0.5">
            {{ validationResult.valid ? (validationWarnings.length ? uiText('警告不会阻止保存或导出。', 'Warnings do not block saving or exporting.') : t('rules.topologyValidDesc')) : displayText(validationResult.errors?.join(', ') || t('rules.topologyInvalid')) }}
          </p>
          <ul v-if="validationWarnings.length" class="mt-2 space-y-1 text-xs" data-testid="rule-validation-warnings">
            <li v-for="(issue, index) in validationWarnings" :key="index">{{ displayText(issue.message) }}</li>
          </ul>
          <ul v-if="validationErrors.length" class="mt-2 space-y-1 text-xs text-error" data-testid="rule-validation-errors">
            <li v-for="(issue, index) in validationErrors" :key="index">{{ displayText(issue.message) }}</li>
          </ul>
        </div>
      </div>
      <button
        type="button"
        class="btn btn-xs btn-ghost self-end sm:self-center"
        :aria-label="uiText('关闭校验结果', 'Dismiss validation result')"
        :title="uiText('关闭校验结果', 'Dismiss validation result')"
        @click="validationResult = null"
      >
        <XMarkIcon class="w-4 h-4" />
      </button>
    </div>

    <!-- Error Banner (if initial load failed and no cached rules exist) -->
    <div
      v-if="error"
      class="alert bg-error/10 border border-error/30 text-base-content p-4 rounded-xl flex flex-wrap items-center justify-between gap-2"
      role="alert"
    >
      <div class="flex min-w-0 items-center gap-2">
        <ExclamationTriangleIcon class="w-5 h-5 text-error shrink-0" />
        <span class="text-xs whitespace-pre-wrap [overflow-wrap:anywhere]"><span v-if="!refreshRequired">{{ uiText('部分内容未能读取，现有内容仍保留。', 'Some content could not be loaded; existing content is retained.') }} </span>{{ displayText(error) }} <span v-if="groupsError">{{ uiText('目标名称也未能更新。', 'Target names also could not be updated.') }} {{ displayText(groupsError) }}</span></span>
      </div>
      <button type="button" class="btn btn-xs btn-outline" :disabled="loading || saving" @click="retryLoad">
        {{ t('common.retry') || 'Retry' }}
      </button>
    </div>

    <template v-if="rules.length || (!loading && !error)">
        <RuleList
          :categories="sortedCategories"
          :rules-by-category="rulesByCategory"
          :filtered-rules="matches"
          :selected-category-id="selectedCategoryId"
          :is-searching="isSearching"
          :ordered="ordered"
          :group-name-map="groupNameMap"
          :collapsed-categories="collapsedCategories"
          :busy="blocked || loading"
          @toggle-collapse="toggleCategoryCollapse"
          @create-rule-for-category="openCreateRuleModal"
          @edit-rule="openEditRuleModal"
          @delete-rule="confirmDeleteRule"
          @move-rule="handleMoveRule"
          @toggle-enabled="handleToggleRule"
          @move-category="handleMoveCategory"
          @clear-search="handleClearSearch"
        />
        <footer class="flex justify-end">
          <button type="button" class="btn btn-sm btn-ghost" :disabled="blocked || loading" @click="confirmBackfill">
            <ArrowPathIcon class="size-4" />{{ t('rules.backfillRules') }}
          </button>
        </footer>
    </template>

    <!-- Rule Editor Modal -->
    <RuleEditorModal
      v-model="ruleModalOpen"
      :rule="editingRule"
      :default-category-id="defaultCategoryIdForNew"
      :categories="sortedCategories"
      :groups="groups"
      :saving="saving"
      :error="ruleSaveError"
      @save="handleSaveRule"
    />

    <!-- Category Management Modal -->
    <RuleCategoryModal
      ref="categoryModal"
      v-model="categoryModalOpen"
      :categories="sortedCategories"
      :saving="saving"
      :blocked="loading || refreshRequired"
      :error="categorySaveError || error || ''"
      @retry="retryLoad"
      @create-category="handleCreateCategory"
      @update-category="handleUpdateCategory"
      @delete-category="handleDeleteCategory"
      @move-category="handleMoveCategory"
    />

    <!-- Delete Rule Confirm Modal -->
    <ConfirmModal
      v-model="deleteRuleConfirmOpen"
      :title="t('rules.deleteRuleConfirmTitle')"
      :message="`${ruleToDelete?.name || ruleToDelete?.expression || ''} · ${t('rules.deleteRuleConfirmDesc')}`"
      tone="danger"
      :loading="saving"
      @confirm="handleDeleteRule"
      @cancel="deleteRuleConfirmOpen = false"
    ><p v-if="deleteRuleError" role="alert" class="text-error text-sm [overflow-wrap:anywhere]">{{ deleteRuleError }}</p></ConfirmModal>

    <!-- Backfill Rules Confirm Modal -->
    <ConfirmModal
      v-model="backfillConfirmOpen"
      :title="t('rules.backfillConfirmTitle')"
      :message="t('rules.backfillConfirmDesc')"
      tone="warning"
      :loading="saving"
      @confirm="handleBackfill"
      @cancel="backfillConfirmOpen = false"
    ><p v-if="backfillError" role="alert" class="text-error text-sm [overflow-wrap:anywhere]">{{ backfillError }}</p></ConfirmModal>
  </div>
</template>
