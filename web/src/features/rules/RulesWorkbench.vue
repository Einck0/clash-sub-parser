<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { ApiError } from '../../api/client'
import { CheckCircleIcon, ExclamationTriangleIcon, PlusIcon, ShieldCheckIcon } from '@heroicons/vue/24/outline'
import { useRules } from './useRules'
import type { CreateCategoryPayload, CreateRulePayload, PolicyRuleView, RuleCategory, UpdateCategoryPayload, UpdateRulePayload } from './rulesTypes'
import RuleCategoryNav from './RuleCategoryNav.vue'
import RuleList from './RuleList.vue'
import RuleEditorModal from './RuleEditorModal.vue'
import RuleCategoryModal from './RuleCategoryModal.vue'
import ConfirmModal from '../../ui/ConfirmModal.vue'
import PageToolbar from '../../ui/PageToolbar.vue'
import { toastStore } from '../../ui/toast'
import { displayText } from '../../utils/displayNames'
import { uiText } from '../../locales/redesign'
import { t } from '../../locales'

const rules = useRules()
const { categories, groupsError, sortedCategories, filteredRules, rulesByCategory, groups, groupNameMap, loading, saving, validating, error, refreshRequired, searchQuery, selectedCategoryId, validationResult, totalRulesCount, totalCategoriesCount, categoryRulesCountMap, loadData, createCategory, updateCategory, deleteCategory, moveCategory, createRule, updateRule, deleteRule, toggleRuleEnabled, moveRule, backfillRules, validateRules, syncToUrl } = rules
const warnings = computed(() => validationResult.value?.issues?.filter(issue => issue.severity === 'warning') ?? [])
const validationStatus = computed(() => !validationResult.value ? 'idle' : validationResult.value.valid && !warnings.value.length ? 'pass' : validationResult.value.valid ? 'warning' : 'error')
const collapsed = ref<Record<string, boolean>>({})
const ruleError = ref('')
const categoryError = ref('')
const actionError = ref('')
const actionNotice = ref('')

function toggleCategory(id: string) { collapsed.value[id] = !collapsed.value[id] }
function expandAll() { collapsed.value = {} }
function collapseAll() { collapsed.value = Object.fromEntries([...categories.value.map(category => [category.id, true]), ['uncategorized', true]]) }
function clearSearch() { searchQuery.value = '' }
function displayActionError(err: unknown): string {
  if (err instanceof ApiError && err.status === 409) {
    return uiText('规则或分类已被其他操作修改。请重新读取后检查本地草稿，再决定是否保存。', 'Rules or categories changed elsewhere. Reload, review the local draft, then decide whether to save.')
  }
  return displayText(err instanceof Error ? err.message : t('common.error'))
}

async function toggleRule(rule: PolicyRuleView) {
  if (saving.value) return
  actionError.value = ''; actionNotice.value = ''
  try { await toggleRuleEnabled(rule); validationResult.value = null; actionNotice.value = !rule.enabled ? uiText('规则已启用，后续实时导出会使用它。', 'Rule enabled; live exports will use it.') : uiText('规则已停用，但仍保留在账本中。', 'Rule disabled; it remains in the ledger.') }
  catch (err) { actionError.value = displayActionError(err) }
}
async function moveRuleItem(id: string, direction: 'up' | 'down') { try { await moveRule(id, direction); validationResult.value = null } catch (err) { actionError.value = displayActionError(err) } }
async function moveCategoryItem(id: string, direction: 'up' | 'down') { categoryError.value = ''; try { await moveCategory(id, direction) } catch (err) { categoryError.value = displayActionError(err); actionError.value = categoryError.value } }

const ruleModalOpen = ref(false)
const editingRule = ref<PolicyRuleView | null>(null)
const defaultCategory = ref<string | undefined>()
function newRule(categoryId?: string) { if (refreshRequired.value || loading.value || saving.value) return; ruleError.value = ''; editingRule.value = null; defaultCategory.value = categoryId || selectedCategoryId.value || categories.value[0]?.id; ruleModalOpen.value = true }
function editRule(rule: PolicyRuleView) { if (refreshRequired.value || loading.value || saving.value) return; ruleError.value = ''; editingRule.value = rule; ruleModalOpen.value = true }
async function saveRule(payload: CreateRulePayload | UpdateRulePayload) { ruleError.value = ''; try { if (editingRule.value) await updateRule(editingRule.value.id, payload); else await createRule(payload as CreateRulePayload); ruleModalOpen.value = false; editingRule.value = null; validationResult.value = null; toastStore.push({ message: t('common.success'), tone: 'success' }) } catch (err) { ruleError.value = displayActionError(err); actionError.value = ruleError.value } }

const deleteRuleOpen = ref(false)
const ruleToDelete = ref<PolicyRuleView | null>(null)
function askDelete(rule: PolicyRuleView) { ruleToDelete.value = rule; deleteRuleOpen.value = true }
async function confirmDeleteRule() { if (!ruleToDelete.value) return; try { await deleteRule(ruleToDelete.value.id); deleteRuleOpen.value = false; ruleToDelete.value = null; validationResult.value = null } catch (err) { actionError.value = displayActionError(err) } }

const categoryModalOpen = ref(false)
const categoryModal = ref<{ createSucceeded: () => void; updateSucceeded: () => void; deleteSucceeded: () => void } | null>(null)
async function createCategoryItem(payload: CreateCategoryPayload) { categoryError.value = ''; try { await createCategory(payload); categoryModal.value?.createSucceeded(); toastStore.push({ message: t('common.success'), tone: 'success' }) } catch (err) { categoryError.value = displayActionError(err); actionError.value = categoryError.value } }
async function updateCategoryItem(id: string, payload: UpdateCategoryPayload) { categoryError.value = ''; try { await updateCategory(id, payload); categoryModal.value?.updateSucceeded(); toastStore.push({ message: t('common.success'), tone: 'success' }) } catch (err) { categoryError.value = displayActionError(err); actionError.value = categoryError.value } }
async function deleteCategoryItem(category: RuleCategory) { categoryError.value = ''; try { await deleteCategory(category.id); categoryModal.value?.deleteSucceeded(); toastStore.push({ message: t('common.success'), tone: 'success' }) } catch (err) { categoryError.value = displayActionError(err); actionError.value = categoryError.value } }

const backfillOpen = ref(false)
async function runBackfill() { try { const result = await backfillRules(); if (!refreshRequired.value) toastStore.push({ message: t('rules.backfillSuccess', { count: result.count }), tone: 'success' }) } catch (err) { actionError.value = displayActionError(err) } finally { backfillOpen.value = false } }
async function validate() { try { const result = await validateRules(); toastStore.push({ message: result.valid ? (warnings.value.length ? uiText('校验通过，有警告', 'Validation passed with warnings') : t('rules.topologyValid')) : t('rules.topologyInvalid'), tone: result.valid && !warnings.value.length ? 'success' : 'warning' }) } catch (err) { actionError.value = displayActionError(err) } }
async function retry() {
  try {
    await loadData()
    actionError.value = ''
  } catch {
    // The persistent read error stays visible.
  }
}

onMounted(async () => { try { await loadData() } catch (err) { actionError.value = displayText(err instanceof Error ? err.message : t('common.error')) } })
watch([searchQuery, selectedCategoryId], syncToUrl)
watch(searchQuery, query => { if (query.trim()) selectedCategoryId.value = null })
watch(selectedCategoryId, category => { if (category && category !== 'all' && searchQuery.value) searchQuery.value = '' })
</script>

<template>
  <main class="csp-workspace space-y-5" data-testid="rules-root" aria-labelledby="rules-workbench-title">
    <PageToolbar :title="t('rules.title')" title-id="rules-title" :description="uiText('把规则分类、账本顺序、启用状态和服务端诊断放在一条可追踪的工作流中。', 'Track categories, ledger order, enabled state, and server diagnostics in one workflow.')">
      <template #default>
        <div data-testid="toolbar-controls" class="flex flex-wrap items-stretch gap-3 w-full max-w-xl min-w-0 sm:flex-[1_1_20rem]">
          <div class="relative flex-[1_1_12rem] min-w-0">
            <label for="rules-search-input" class="sr-only">{{ t('rules.searchPlaceholder') }}</label>
            <input id="rules-search-input" v-model="searchQuery" type="text" class="input input-sm w-full" :placeholder="t('rules.searchPlaceholder')">
            <button v-if="searchQuery" type="button" class="btn btn-ghost btn-xs absolute right-1 top-1/2 -translate-y-1/2" aria-label="Clear search" @click="clearSearch">×</button>
          </div>
          <div class="flex flex-wrap items-center gap-2 text-xs text-base-content/70 shrink-0 min-w-0 max-w-full">
            <span class="badge badge-ghost">{{ totalRulesCount }} {{ uiText('规则', 'rules') }}</span><span class="badge badge-ghost">{{ totalCategoriesCount }} {{ uiText('分类', 'categories') }}</span>
          </div>
        </div>
      </template>
      <template #actions>
        <button type="button" class="btn btn-sm btn-outline gap-1" :disabled="validating || loading" @click="validate"><ShieldCheckIcon class="w-4 h-4" />{{ t('rules.validateRules') }}</button>
        <button type="button" class="btn btn-sm btn-primary gap-1" :disabled="saving || loading || refreshRequired" @click="newRule()"><PlusIcon class="w-4 h-4" />{{ t('rules.newRule') }}</button>
      </template>
    </PageToolbar>

    <section class="grid grid-cols-2 lg:grid-cols-4 gap-3" aria-label="Rules status">
      <div class="csp-data-surface p-3"><p class="text-xs text-base-content/60">{{ uiText('全部规则', 'All rules') }}</p><strong class="text-xl">{{ totalRulesCount }}</strong></div>
      <div class="csp-data-surface p-3"><p class="text-xs text-base-content/60">{{ uiText('分类', 'Categories') }}</p><strong class="text-xl">{{ totalCategoriesCount }}</strong></div>
      <div class="csp-data-surface p-3"><p class="text-xs text-base-content/60">{{ uiText('当前结果', 'Current results') }}</p><strong class="text-xl">{{ filteredRules.length }}</strong></div>
      <div class="csp-data-surface p-3"><p class="text-xs text-base-content/60">{{ uiText('服务端诊断', 'Server diagnostics') }}</p><strong class="text-sm" :class="validationStatus === 'pass' ? 'text-success' : validationStatus === 'idle' ? 'text-base-content' : 'text-warning'">{{ validationStatus === 'pass' ? uiText('通过', 'Pass') : validationStatus === 'idle' ? uiText('未运行', 'Not run') : uiText('需复核', 'Review') }}</strong></div>
    </section>

    <section v-if="error || groupsError" class="alert alert-error flex-wrap" role="alert" data-testid="rule-target-read-error"><span class="min-w-0 flex-1 break-words"><template v-if="groupsError">{{ uiText('目标名称未能更新；现有规则仍可查看。', 'Target names could not be updated; existing rules remain readable.') }} {{ displayText(groupsError) }}</template><template v-if="error">{{ error }} {{ displayText(error) }}</template></span><button type="button" class="btn btn-xs btn-outline" @click="retry">{{ t('common.retry') }}</button></section>
    <section v-if="actionError && !error && !groupsError" class="alert alert-error flex-wrap" role="alert"><span class="flex-1">{{ actionError }}</span><button type="button" class="btn btn-xs btn-outline" @click="retry">{{ t('common.retry') }}</button></section>
    <section v-if="actionNotice" class="alert alert-success" role="status">{{ actionNotice }}</section>

    <section v-if="validationResult" class="csp-data-surface p-4" data-testid="rules-validation-summary">
      <div class="flex items-start gap-2"><CheckCircleIcon v-if="validationStatus === 'pass'" class="w-5 h-5 text-success shrink-0" /><ExclamationTriangleIcon v-else class="w-5 h-5 text-warning shrink-0" /><div class="min-w-0"><strong>{{ validationResult.valid ? (warnings.length ? uiText('校验通过，有警告', 'Validation passed with warnings') : t('rules.topologyValid')) : t('rules.topologyInvalid') }}</strong><p v-if="validationResult.errors?.length" class="mt-1 text-xs break-words">{{ displayText(validationResult.errors.join(', ')) }}</p><ul v-if="warnings.length" class="mt-2 space-y-1 text-xs" data-testid="rule-validation-warnings"><li v-for="(issue, index) in warnings" :key="index" class="break-words">{{ displayText(issue.message) }}</li></ul><p v-if="warnings.length" class="mt-2 text-xs text-base-content/70">{{ uiText('警告不会阻止保存或导出', 'Warnings do not block saving or export') }}</p></div></div>
    </section>

    <section class="grid grid-cols-1 md:grid-cols-[15rem_minmax(0,1fr)] gap-5 items-start" aria-labelledby="rules-ledger-title">
      <aside class="md:sticky md:top-20 min-w-0"><RuleCategoryNav v-model:selected-category-id="selectedCategoryId" :categories="sortedCategories" :category-counts="categoryRulesCountMap" :total-count="totalRulesCount" /></aside>
      <div class="min-w-0 space-y-3"><div class="flex flex-wrap items-center justify-between gap-2"><div><h2 id="rules-workbench-title" class="sr-only">{{ t('rules.title') }}</h2><h3 id="rules-ledger-title" class="text-base font-semibold">{{ searchQuery.trim() ? uiText('搜索结果账本', 'Search result ledger') : uiText('规则顺序账本', 'Rule order ledger') }}</h3><p class="text-xs text-base-content/60">{{ uiText('每一行保留启用状态、目标、表达式和顺序操作。', 'Each row keeps enabled state, target, expression, and ordering actions visible.') }}</p></div><div class="flex flex-wrap gap-1"><button type="button" class="btn btn-xs btn-ghost" @click="expandAll">{{ t('rules.expandAll') }}</button><button type="button" class="btn btn-xs btn-ghost" @click="collapseAll">{{ t('rules.collapseAll') }}</button><button type="button" class="btn btn-xs btn-outline" @click="categoryModalOpen = true">{{ t('rules.manageCategories') }}</button></div></div><RuleList :categories="sortedCategories" :rules-by-category="rulesByCategory" :filtered-rules="filteredRules" :selected-category-id="selectedCategoryId" :is-searching="!!searchQuery.trim()" :search-query="searchQuery" :group-name-map="groupNameMap" :collapsed-categories="collapsed" :busy="saving || loading || refreshRequired" @toggle-collapse="toggleCategory" @create-rule-for-category="newRule" @edit-rule="editRule" @delete-rule="askDelete" @move-rule="moveRuleItem" @toggle-enabled="toggleRule" @move-category="moveCategoryItem" @clear-search="clearSearch" /></div>
    </section>

    <section class="flex flex-wrap justify-end gap-2 border-t border-base-300 pt-3"><button type="button" class="btn btn-sm btn-outline" :disabled="saving" @click="backfillOpen = true">{{ t('rules.backfillRules') }}</button></section>

    <RuleEditorModal v-model="ruleModalOpen" :rule="editingRule" :default-category-id="defaultCategory" :categories="sortedCategories" :groups="groups" :saving="saving" :error="ruleError" @save="saveRule" />
    <RuleCategoryModal ref="categoryModal" v-model="categoryModalOpen" :categories="sortedCategories" :saving="saving" :blocked="loading || refreshRequired" :error="categoryError || error || ''" @retry="retry" @create-category="createCategoryItem" @update-category="updateCategoryItem" @delete-category="deleteCategoryItem" @move-category="moveCategoryItem" />
    <ConfirmModal v-model="deleteRuleOpen" :title="t('rules.deleteRuleConfirmTitle')" :message="t('rules.deleteRuleConfirmDesc')" tone="danger" :loading="saving" @confirm="confirmDeleteRule" @cancel="deleteRuleOpen = false" />
    <ConfirmModal v-model="backfillOpen" :title="t('rules.backfillConfirmTitle')" :message="t('rules.backfillConfirmDesc')" tone="warning" :loading="saving" @confirm="runBackfill" @cancel="backfillOpen = false" />
  </main>
</template>
