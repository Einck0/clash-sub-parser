<script setup lang="ts">
import { computed, onScopeDispose, ref } from 'vue'
import { useQuery } from '@tanstack/vue-query'
import { useI18n } from 'vue-i18n'
import { useServices } from '../../shared/services'
import { useLeaveGuard } from '../../shared/forms/useLeaveGuard'
import { useInlineEditorFocus } from '../../shared/forms/useInlineEditorFocus'
import WorkspacePage from '../../shared/ui/WorkspacePage.vue'
import QueryState from '../../shared/ui/QueryState.vue'
import UiButton from '../../shared/ui/UiButton.vue'
import UiDialog from '../../shared/ui/UiDialog.vue'
import UiConfirm from '../../shared/ui/UiConfirm.vue'
import { allGroups, moveItem } from '../groups/groupModel'
import RuleWriteFeedback from './RuleWriteFeedback.vue'
import { useRuleDesk } from './useRuleDesk'
import { blankRule, canEditNoResolve, categoryID, changeType, hasNoResolve, ruleDraft, rulePayload, setNoResolve, validRule, type CategoryDraft, type PolicyRuleView, type RuleCategory } from './ruleModel'
import { COMMON_RULE_TYPES } from './rulesTypes'
const { t } = useI18n()
const { api, session } = useServices()
const desk = useRuleDesk()
const { snapshot, busy, pending, validation, validating } = desk
const groups = useQuery({ queryKey: computed(() => ['groups', 'rule-targets', session.epoch.value]), enabled: session.canRead, queryFn: ({ signal }) => allGroups(api, signal) })
const categories = computed(() => snapshot.data.value?.categories ?? [])
const rules = computed(() => snapshot.data.value?.rules ?? [])
const search = ref('')
const selected = ref<string | null>(null)
const collapsed = ref(new Set<string>())
const editing = ref(false)
const workspaceAction = ref<InstanceType<typeof UiButton>>()
const writeFeedback = ref<InstanceType<typeof RuleWriteFeedback>>()
const { heading: editorHeading, enter: enterEditor } = useInlineEditorFocus(editing, () => workspaceAction.value?.$el as HTMLElement | undefined)
const editingID = ref('')
const draft = ref(blankRule())
const baseline = ref(JSON.stringify(draft.value))
const categoryOpen = ref(false)
const categoryEditID = ref('')
const categoryDraft = ref<CategoryDraft>({ name: '', sort_order: 0 })
const categoryBaseline = ref(JSON.stringify(categoryDraft.value))
const dirty = computed(() => pending.value || (editing.value && baseline.value !== JSON.stringify(draft.value)) || (categoryOpen.value && categoryBaseline.value !== JSON.stringify(categoryDraft.value)))
const guard = useLeaveGuard(dirty)
const locked = computed(() => busy.value || pending.value || snapshot.isFetching.value)
const confirmation = ref<{ kind: 'rule'; rule: PolicyRuleView } | { kind: 'category'; category: RuleCategory } | { kind: 'backfill' } | null>(null)
const confirmationOrigin = ref<HTMLElement>()
function requestConfirmation(action: NonNullable<typeof confirmation.value>, event: Event) {
  confirmationOrigin.value = event.currentTarget as HTMLElement
  confirmation.value = action
}
const categoryOptions = computed(() => [...categories.value.map(c => ({ ...c, count: rules.value.filter(r => categoryID(r, categories.value) === c.id).length })), { id: '', name: t('ruleDesk.uncategorized'), sort_order: 999999, count: rules.value.filter(r => !categoryID(r, categories.value)).length }])
const matched = computed(() => {
  const query = search.value.trim().toLocaleLowerCase()
  return rules.value.filter(rule => {
    const category = categoryID(rule, categories.value)
    if (query) return [rule.expression, rule.name, rule.builtin_target, categories.value.find(c => c.id === category)?.name, groups.data.value?.find(g => g.id === rule.target_group_id)?.name, rule.target_group_id].some(value => value?.toLocaleLowerCase().includes(query))
    return (selected.value === null || selected.value === category) && !collapsed.value.has(category)
  })
})
function toggleCategory(id: string) { const next = new Set(collapsed.value); next.has(id) ? next.delete(id) : next.add(id); collapsed.value = next }
function categoryLabel(rule: PolicyRuleView) { return categoryOptions.value.find(c => c.id === categoryID(rule, categories.value))?.name ?? t('ruleDesk.uncategorized') }
function targetLabel(rule: PolicyRuleView) { return rule.target_group_id ? groups.data.value?.find(g => g.id === rule.target_group_id)?.name || rule.target_group_id : rule.builtin_target }
function editRule(rule?: PolicyRuleView, event?: Event) {
  if (locked.value || !guard.confirm()) return
  editingID.value = rule?.id ?? ''; draft.value = rule ? ruleDraft(rule, categories.value) : { ...blankRule(), category_id: selected.value ?? '', position: Math.max(-1, ...rules.value.map(r => r.position)) + 1 }
  baseline.value = JSON.stringify(draft.value); editing.value = true
  void enterEditor(event)
}
function closeRule() { if (!locked.value && guard.confirm()) editing.value = false }
async function saveRule() {
  if (!validRule(draft.value) || locked.value) return
  const body = rulePayload(draft.value, categories.value)
  const done = () => { editing.value = false; baseline.value = JSON.stringify(draft.value) }
  if (editingID.value) await desk.updateRule(editingID.value, body, done)
  else await desk.createRule({ ...body, kind: 'policy', revision_id: snapshot.data.value?.revision }, done)
}
function editCategory(category?: RuleCategory) {
  if (locked.value || !guard.confirm()) return
  categoryEditID.value = category?.id ?? ''; categoryDraft.value = category ? { name: category.name, sort_order: category.sort_order } : { name: '', sort_order: Math.max(-1, ...categories.value.map(c => c.sort_order)) + 1 }
  categoryBaseline.value = JSON.stringify(categoryDraft.value); categoryOpen.value = true
}
function closeCategory(value: boolean) { if (value || (!locked.value && guard.confirm())) categoryOpen.value = value }
async function saveCategory() {
  if (!categoryDraft.value.name.trim() || !Number.isInteger(categoryDraft.value.sort_order) || locked.value) return
  const done = () => { categoryOpen.value = false; categoryBaseline.value = JSON.stringify(categoryDraft.value) }
  if (categoryEditID.value) await desk.updateCategory(categoryEditID.value, { ...categoryDraft.value }, done)
  else await desk.createCategory({ ...categoryDraft.value }, done)
}
function categoryRules(rule: PolicyRuleView) { return rules.value.filter(r => categoryID(r, categories.value) === categoryID(rule, categories.value)) }
function canMove(rule: PolicyRuleView, direction: number) { const entries = categoryRules(rule); const index = entries.findIndex(r => r.id === rule.id); return !locked.value && !search.value.trim() && index + direction >= 0 && index + direction < entries.length }
async function moveRule(rule: PolicyRuleView, direction: number) {
  if (!canMove(rule, direction)) return
  const category = categoryID(rule, categories.value)
  const entries = categoryRules(rule)
  const index = entries.findIndex(r => r.id === rule.id)
  const reordered = moveItem(entries, index, index + direction)
  // Empty category on this endpoint means the entire revision, not uncategorized.
  let cursor = 0
  const order = category ? reordered : rules.value.map(r => categoryID(r, categories.value) ? r : reordered[cursor++]!)
  await desk.reorderRules(category, order.map(r => r.id))
}
async function moveCategory(id: string, direction: number) { const index = categories.value.findIndex(c => c.id === id); await desk.reorderCategories(moveItem(categories.value, index, index + direction).map(c => c.id)) }
async function confirmAction() {
  const action = confirmation.value
  if (!action) return
  const success = action.kind === 'rule' ? await desk.deleteRule(action.rule.id) : action.kind === 'category' ? await desk.deleteCategory(action.category.id) : await desk.backfill()
  if (success) confirmation.value = null
}
const confirmDescription = computed(() => {
  const action = confirmation.value
  if (!action) return ''
  return action.kind === 'rule' ? t('ruleDesk.deleteRulePrompt', { name: action.rule.name || action.rule.expression }) : action.kind === 'category' ? t('ruleDesk.deleteCategoryPrompt', { name: action.category.name }) : t('ruleDesk.backfillPrompt')
})
function changeTarget(event: Event) { const value = (event.target as HTMLSelectElement).value; draft.value.target_group_id = value.startsWith('group:') ? value.slice(6) : ''; draft.value.builtin_target = value.startsWith('group:') ? '' : value }
const unregister = session.registerCleanup(() => { editing.value = false; categoryOpen.value = false; draft.value = blankRule(); baseline.value = JSON.stringify(draft.value); categoryDraft.value = { name: '', sort_order: 0 }; categoryBaseline.value = JSON.stringify(categoryDraft.value); confirmation.value = null; search.value = ''; selected.value = null; collapsed.value = new Set() })
onScopeDispose(unregister)
</script>
<template>
  <WorkspacePage :description="t('ruleDesk.intro')">
    <div class="rules-toolbar"><label>{{ t('ruleDesk.search') }}<input v-model="search" type="search" /></label><UiButton ref="workspaceAction" variant="primary" :disabled="locked || !snapshot.data.value" @click="editRule(undefined, $event)">{{ t('ruleDesk.createRule') }}</UiButton><UiButton :disabled="locked" @click="snapshot.refetch()">{{ t('ruleDesk.refresh') }}</UiButton></div>
    <p v-if="search.trim()" class="muted">{{ t('ruleDesk.crossSearch') }}</p>
    <div class="rules-layout">
      <aside class="category-nav" :aria-label="t('ruleDesk.categories')">
        <div class="category-heading"><h2>{{ t('ruleDesk.categories') }}</h2><UiButton :disabled="locked || !snapshot.data.value" @click="editCategory()">{{ t('ruleDesk.addCategory') }}</UiButton></div>
        <button type="button" class="category-select" :aria-pressed="selected === null" @click="selected = null">{{ t('ruleDesk.all') }} <span>{{ rules.length }}</span></button>
        <div v-for="category in categoryOptions" :key="category.id" class="category-entry">
          <div class="category-main"><button type="button" class="category-select" :aria-pressed="selected === category.id" @click="selected = category.id">{{ category.name }} <span>{{ category.count }}</span></button><button type="button" class="icon-button" :aria-expanded="!collapsed.has(category.id)" :aria-label="t('ruleDesk.foldCategory', { name: category.name })" @click="toggleCategory(category.id)">{{ collapsed.has(category.id) ? '+' : '−' }}</button></div>
          <div v-if="category.id" class="category-tools"><UiButton :disabled="locked || categories[0]?.id === category.id" :aria-label="t('ruleDesk.up')" @click="moveCategory(category.id, -1)">↑</UiButton><UiButton :disabled="locked || categories[categories.length - 1]?.id === category.id" :aria-label="t('ruleDesk.down')" @click="moveCategory(category.id, 1)">↓</UiButton><UiButton :disabled="locked" @click="editCategory(category)">{{ t('ruleDesk.edit') }}</UiButton><UiButton :disabled="locked" @click="requestConfirmation({ kind: 'category', category }, $event)">{{ t('ruleDesk.delete') }}</UiButton></div>
        </div>
        <div class="category-tools"><UiButton @click="collapsed = new Set()">{{ t('ruleDesk.expandAll') }}</UiButton><UiButton @click="collapsed = new Set(categoryOptions.map(c => c.id))">{{ t('ruleDesk.collapseAll') }}</UiButton></div>
      </aside>
      <section class="rules-main">
        <form v-if="editing" class="rule-editor" @submit.prevent="saveRule">
          <div class="editor-heading"><h2 ref="editorHeading" tabindex="-1">{{ editingID ? t('ruleDesk.editRule') : t('ruleDesk.createRule') }}</h2><UiButton :disabled="locked" @click="closeRule">{{ t('ruleDesk.close') }}</UiButton></div>
          <fieldset :disabled="locked" class="rule-fields">
            <label>{{ t('ruleDesk.name') }}<input v-model="draft.name" autocomplete="off" /></label>
            <label>{{ t('ruleDesk.category') }}<select v-model="draft.category_id"><option v-for="category in categoryOptions" :key="category.id" :value="category.id">{{ category.name }}</option></select></label>
            <label>{{ t('ruleDesk.type') }}<select :value="draft.expression.split(',')[0]?.trim().toUpperCase()" @change="draft.expression = changeType(draft.expression, ($event.target as HTMLSelectElement).value)"><option v-if="!COMMON_RULE_TYPES.some(type => type === draft.expression.split(',')[0]?.trim().toUpperCase())" :value="draft.expression.split(',')[0]?.trim().toUpperCase()">{{ draft.expression.split(',')[0] }}</option><option v-for="type in COMMON_RULE_TYPES" :key="type">{{ type }}</option></select></label>
            <label>{{ t('ruleDesk.target') }}<select :value="draft.target_group_id ? `group:${draft.target_group_id}` : draft.builtin_target" @change="changeTarget"><optgroup :label="t('ruleDesk.builtin')"><option v-for="action in ['DIRECT', 'REJECT', 'REJECT-DROP', 'PASS']" :key="action">{{ action }}</option></optgroup><optgroup :label="t('ruleDesk.groups')"><option v-if="draft.target_group_id && !groups.data.value?.some(g => g.id === draft.target_group_id)" :value="`group:${draft.target_group_id}`">{{ draft.target_group_id }}</option><option v-for="group in groups.data.value" :key="group.id" :value="`group:${group.id}`">{{ group.name }}</option></optgroup></select></label>
            <label class="wide">{{ t('ruleDesk.expression') }}<textarea v-model="draft.expression" rows="3" required spellcheck="false" /><span class="muted">{{ t('ruleDesk.expressionNote') }}</span></label>
            <label>{{ t('ruleDesk.position') }}<input v-model.number="draft.position" type="number" min="0" step="1" required /></label>
            <label class="check-label"><input type="checkbox" :disabled="!canEditNoResolve(draft.expression)" :checked="hasNoResolve(draft.expression)" @change="draft.expression = setNoResolve(draft.expression, ($event.target as HTMLInputElement).checked)" />no-resolve</label>
            <label class="check-label"><input v-model="draft.enabled" type="checkbox" />{{ t('ruleDesk.enabled') }}</label>
          </fieldset>
          <p v-if="groups.isError.value" class="field-error">{{ t('ruleDesk.groupsFailed') }} <UiButton @click="groups.refetch()">{{ t('ruleDesk.retry') }}</UiButton></p>
          <div class="editor-actions"><UiButton type="submit" variant="primary" :busy="busy" :disabled="locked || !validRule(draft)">{{ t('ruleDesk.save') }}</UiButton><span class="muted">{{ dirty ? t('ruleDesk.dirty') : t('ruleDesk.clean') }}</span></div>
        </form>
        <QueryState :pending="snapshot.isPending.value" :fetching="snapshot.isFetching.value" :error="snapshot.isError.value" :has-data="!!snapshot.data.value" :empty="snapshot.data.value?.rules.length === 0" @retry="snapshot.refetch()">
          <div class="rule-list-heading"><h2>{{ t('ruleDesk.orderedRules') }}</h2><span class="muted">{{ t('ruleDesk.count', { n: matched.length }) }}</span></div>
          <p class="muted">{{ t('ruleDesk.orderNote') }}</p>
          <p v-if="matched.length === 0" class="muted">{{ t('ruleDesk.noMatches') }}</p>
          <ol class="rule-list">
            <li v-for="rule in matched" :key="rule.id" class="rule-row" :class="{ 'rule-disabled': !rule.enabled }">
              <div class="rule-description"><div class="rule-meta"><span>{{ categoryLabel(rule) }}</span><span>#{{ rule.position }}</span><span>{{ rule.enabled ? t('ruleDesk.enabled') : t('ruleDesk.disabled') }}</span></div><h3 v-if="rule.name">{{ rule.name }}</h3><code>{{ rule.expression }}</code><p class="rule-target">→ {{ targetLabel(rule) }}</p></div>
              <div class="rule-actions"><UiButton :disabled="locked" @click="desk.updateRule(rule.id, { enabled: !rule.enabled })">{{ rule.enabled ? t('ruleDesk.disable') : t('ruleDesk.enable') }}</UiButton><UiButton :disabled="locked" @click="editRule(rule, $event)">{{ t('ruleDesk.edit') }}</UiButton><UiButton :disabled="!canMove(rule, -1)" :aria-label="t('ruleDesk.up')" @click="moveRule(rule, -1)">↑</UiButton><UiButton :disabled="!canMove(rule, 1)" :aria-label="t('ruleDesk.down')" @click="moveRule(rule, 1)">↓</UiButton><UiButton :disabled="locked" @click="requestConfirmation({ kind: 'rule', rule }, $event)">{{ t('ruleDesk.delete') }}</UiButton></div>
            </li>
          </ol>
        </QueryState>
      </section>
    </div>
    <section class="validation-panel"><div class="validation-heading"><h2>{{ t('ruleDesk.validationTitle') }}</h2><UiButton :busy="validating" :disabled="locked" @click="desk.validate()">{{ t('ruleDesk.validate') }}</UiButton><UiButton :disabled="locked || !snapshot.data.value" @click="requestConfirmation({ kind: 'backfill' }, $event)">{{ t('ruleDesk.backfill') }}</UiButton></div><p class="muted">{{ t('ruleDesk.validationNote') }}</p>
      <template v-if="validation"><p>{{ validation.valid ? t('ruleDesk.valid') : t('ruleDesk.invalid') }}</p><ul><li v-for="(issue, index) in validation.issues" :key="index" :class="issue.severity === 'error' ? 'field-error' : 'text-caution'"><strong>{{ issue.severity === 'error' ? t('ruleDesk.error') : t('ruleDesk.warning') }}</strong> · {{ issue.code }}<template v-if="issue.rule_id"> · {{ issue.rule_id }}</template><template v-if="issue.position !== undefined"> · #{{ issue.position }}</template></li></ul></template>
    </section>
    <RuleWriteFeedback v-if="!categoryOpen" ref="writeFeedback" :desk="desk" />
    <UiDialog :open="categoryOpen" :title="categoryEditID ? t('ruleDesk.editCategory') : t('ruleDesk.addCategory')" :description="t('ruleDesk.categoryNote')" @update:open="closeCategory"><RuleWriteFeedback :desk="desk" /><form class="category-form" @submit.prevent="saveCategory"><fieldset :disabled="locked"><label>{{ t('ruleDesk.name') }}<input v-model="categoryDraft.name" required /></label><label>{{ t('ruleDesk.weight') }}<input v-model.number="categoryDraft.sort_order" type="number" step="1" required /></label></fieldset><UiButton type="submit" variant="primary" :busy="busy" :disabled="locked || !categoryDraft.name.trim()">{{ t('ruleDesk.save') }}</UiButton></form></UiDialog>
    <UiConfirm :open="!!confirmation" :return-focus="{ origin: confirmationOrigin, fallback: pending ? writeFeedback?.readResultElement() : workspaceAction?.$el }" :title="confirmation?.kind === 'backfill' ? t('ruleDesk.backfill') : t('ruleDesk.delete')" :description="confirmDescription" :busy="busy" @update:open="!$event && (confirmation = null)" @confirm="confirmAction" />
  </WorkspacePage>
</template>
<style scoped>
.rules-toolbar, .category-heading, .category-main, .category-tools, .editor-heading, .editor-actions, .rule-actions, .rule-list-heading, .validation-heading { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.rules-toolbar { align-items: end; gap: 12px; }
.rules-toolbar label { flex: 1 1 240px; }
label { display: grid; gap: 4px; min-width: 0; }
.rules-layout { display: grid; grid-template-columns: 260px minmax(0, 1fr); gap: 24px; align-items: start; }
.category-nav { border: 1px solid var(--line); border-radius: var(--radius-surface); background: var(--surface); padding: 12px; display: grid; gap: 12px; min-width: 0; }
.category-heading { justify-content: space-between; }
.category-entry { border-top: 1px solid var(--line); padding-top: 8px; display: grid; gap: 6px; }
.category-select { padding: 8px; min-height: 44px; background: transparent; border-radius: var(--radius-control); text-align: left; flex: 1; display: flex; gap: 8px; justify-content: space-between; align-items: center; min-width: 0; overflow-wrap: anywhere; }
.category-select[aria-pressed='true'] { background: var(--surface-muted); color: var(--accent); font-weight: 600; }
.category-select span { font-variant-numeric: tabular-nums; }
.category-tools { gap: 6px; }
.category-tools .button { padding-inline: 10px; }
.rules-main { min-width: 0; display: grid; gap: 20px; }
.rule-editor { display: grid; gap: 16px; border: 1px solid var(--control-line); border-radius: var(--radius-surface); padding: 20px; background: var(--surface); }
.editor-heading { justify-content: space-between; }
.rule-fields { margin: 0; padding: 0; border: 0; display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; min-width: 0; }
.wide { grid-column: 1 / -1; }
textarea { width: 100%; resize: vertical; min-height: 100px; border: 1px solid var(--control-line); border-radius: var(--radius-control); background: var(--surface); color: var(--ink); padding: 10px; font: 14px/1.6 var(--font-code); }
.check-label { display: flex; align-items: center; gap: 10px; }
.check-label input { width: 20px; min-height: 20px; accent-color: var(--accent); }
.rule-list-heading { justify-content: space-between; }
.rule-list { list-style: none; margin: 0; padding: 0; }
.rule-row { border-bottom: 1px solid var(--line); display: grid; gap: 12px; padding-block: 16px; min-width: 0; }
.rule-description { display: grid; gap: 6px; min-width: 0; }
.rule-meta { color: var(--ink-muted); display: flex; flex-wrap: wrap; gap: 12px; font-size: 12px; }
.rule-description h3 { font-size: 15px; margin: 0; overflow-wrap: anywhere; }
.rule-description code { font: 13px/1.6 var(--font-code); overflow-wrap: anywhere; white-space: pre-wrap; }
.rule-disabled .rule-description { color: var(--ink-muted); }
.rule-target { color: var(--accent); overflow-wrap: anywhere; }
.validation-panel { display: grid; gap: 12px; padding: 20px; border: 1px solid var(--line); border-radius: var(--radius-surface); background: var(--surface); }
.validation-heading h2 { flex: 1 1 200px; }
.validation-panel ul { padding-left: 20px; margin: 0; overflow-wrap: anywhere; }
.rules-feedback { min-height: 48px; display: grid; gap: 8px; }
.rules-feedback > .button { justify-self: start; }
.category-form, .category-form fieldset { display: grid; gap: 16px; }
.category-form fieldset { border: 0; margin: 0; padding: 0; }
@media (max-width: 1100px) { .rules-layout { grid-template-columns: 1fr; } .category-nav { grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); } .category-heading { grid-column: 1 / -1; } }
@media (max-width: 600px) { .rule-fields { grid-template-columns: 1fr; } .rule-editor, .validation-panel { padding: 16px; } textarea { font-size: 16px; } }
</style>
