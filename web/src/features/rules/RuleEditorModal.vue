<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import ModalDialog from '../../ui/ModalDialog.vue'
import {
  COMMON_RULE_TYPES,
  type CreateRulePayload,
  type PolicyRuleView,
  type RuleCategory,
  type UpdateRulePayload,
  parseRuleExpression,
  categoryIdsByName,
  ruleCategoryId,
} from './rulesTypes'
import type { PolicyGroupSummary } from './useRules'
import { t } from '../../locales'
import { uiText } from '../../locales/redesign'
import { useUnsavedChanges } from '../../composables/useUnsavedChanges'
import { displayName } from '../../utils/displayNames'

const props = defineProps<{
  modelValue: boolean
  rule: PolicyRuleView | null
  defaultCategoryId?: string
  categories: RuleCategory[]
  groups: PolicyGroupSummary[]
  saving: boolean
  error?: string
}>()

const emit = defineEmits<{
  'update:modelValue': [open: boolean]
  save: [payload: CreateRulePayload | UpdateRulePayload]
}>()

const isEditing = computed(() => !!props.rule)
const originalCategoryId = computed(() => props.rule ? ruleCategoryId(props.rule, categoryIdsByName(props.categories)) : '')

interface RuleFormState {
  category_id: string
  name: string
  rule_type: string
  rule_value: string
  target_kind: 'builtin' | 'group'
  builtin_target: string
  target_group_id: string
  no_resolve: boolean
}

const form = ref<RuleFormState>({
  category_id: '',
  name: '',
  rule_type: 'DOMAIN-SUFFIX',
  rule_value: '',
  target_kind: 'builtin',
  builtin_target: 'DIRECT',
  target_group_id: '',
  no_resolve: false,
})

const initialSnapshot = ref<string>('')
const expressionInput = ref<HTMLInputElement | null>(null)
const targetInput = ref<HTMLSelectElement | null>(null)
const submitted = ref(false)
const isTerminalRule = computed(() => form.value.rule_type === 'MATCH' || form.value.rule_type === 'FINAL')
const ruleTypes = computed(() => {
  const original = props.rule && parseRuleExpression(props.rule.expression).type
  return original && !COMMON_RULE_TYPES.some(type => type === original)
    ? [...COMMON_RULE_TYPES, original] : COMMON_RULE_TYPES
})
const expressionError = computed(() => {
  if (!submitted.value || isTerminalRule.value) return ''
  const value = form.value.rule_value.split(',')[0]?.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, '') ?? ''
  if (!value) return uiText('请输入规则匹配值。', 'Enter a rule matching value.')
  if (['DOMAIN', 'DOMAIN-SUFFIX'].includes(form.value.rule_type) && /\p{White_Space}/u.test(value)) {
    return uiText('域名匹配值中不能包含空白字符。', 'Domain matching values cannot contain whitespace.')
  }
  return ''
})
const noResolveRuleTypes = new Set(['IP-CIDR', 'IP-CIDR6', 'SRC-IP-CIDR', 'GEOIP', 'RULE-SET'])
const supportsNoResolve = computed(() => noResolveRuleTypes.has(form.value.rule_type))
const expression = computed(() => isTerminalRule.value ? form.value.rule_type
  : `${form.value.rule_type},${form.value.rule_value.trim()}${form.value.no_resolve ? ',no-resolve' : ''}`)
const targetLabel = computed(() => form.value.target_kind === 'builtin' ? form.value.builtin_target
  : displayName(props.groups.find(group => group.id === form.value.target_group_id)?.name,
    uiText('策略组不可用', 'Unavailable group'), form.value.target_group_id))
const targetError = computed(() => submitted.value && form.value.target_kind === 'group' &&
  !props.groups.some(group => group.id === form.value.target_group_id)
  ? uiText('请选择可用策略组。', 'Select an available group.') : '')

function resetForm() {
  submitted.value = false
  if (props.rule) {
    const parsed = parseRuleExpression(props.rule.expression)
    const isBuiltin = !!props.rule.builtin_target || !props.rule.target_group_id

    form.value = {
      category_id: originalCategoryId.value,
      name: props.rule.name || '',
      rule_type: parsed.type,
      rule_value: parsed.value,
      target_kind: isBuiltin ? 'builtin' : 'group',
      builtin_target: props.rule.builtin_target || 'DIRECT',
      target_group_id: props.rule.target_group_id || props.groups[0]?.id || '',
      no_resolve: parsed.noResolve,
    }
  } else {
    form.value = {
      category_id: props.defaultCategoryId ?? props.categories[0]?.id ?? '',
      name: '',
      rule_type: 'DOMAIN-SUFFIX',
      rule_value: '',
      target_kind: 'builtin',
      builtin_target: 'DIRECT',
      target_group_id: props.groups[0]?.id || '',
      no_resolve: false,
    }
  }
  initialSnapshot.value = JSON.stringify(form.value)
}

watch(
  () => props.modelValue,
  (open) => {
    if (open) {
      resetForm()
    }
  },
  { immediate: true }
)

const isDirty = computed(() => {
  if (!props.modelValue) return false
  return JSON.stringify(form.value) !== initialSnapshot.value
})

const { confirmDiscard } = useUnsavedChanges(isDirty,
  () => uiText('未保存的规则修改将会丢失，确定要放弃吗？', 'Unsaved rule changes will be lost. Discard?'))

function handleClose() {
  if (props.saving || !confirmDiscard()) return
  emit('update:modelValue', false)
}

function handleSubmit() {
  if (props.saving) return
  submitted.value = true
  if (expressionError.value) {
    expressionInput.value?.focus()
    return
  }
  if (targetError.value) { targetInput.value?.focus(); return }
  if (form.value.no_resolve && !supportsNoResolve.value) return
  const {
    category_id,
    name,
    target_kind,
    builtin_target,
    target_group_id,
  } = form.value

  const payload: CreateRulePayload | UpdateRulePayload = {
    category_id,
    category: props.rule && category_id === originalCategoryId.value ? props.rule.category || '' : '',
    name: name.trim(),
    expression: expression.value,
    builtin_target: target_kind === 'builtin' ? builtin_target : '',
    target_group_id: target_kind === 'group' ? target_group_id : '',
  }

  // Only a successful parent save closes the form; failed requests retain the dirty baseline.
  emit('save', payload)
}
</script>

<template>
  <ModalDialog :model-value="modelValue" :title="isEditing ? t('rules.editRule') : t('rules.newRule')"
    :close-on-backdrop="false" @update:model-value="handleClose">
    <p v-if="error" role="alert" class="alert alert-error text-sm [overflow-wrap:anywhere]" data-testid="rule-save-error">{{ error }}</p>
    <form id="rule-editor-form" class="rule-authoring" novalidate @submit.prevent="handleSubmit">
      <fieldset :disabled="saving" class="min-w-0 space-y-5">
        <section class="space-y-3">
          <h3 class="csp-section-title">{{ uiText('匹配条件', 'Match') }}</h3>
          <div class="space-y-1">
            <label for="rule-type-select">{{ t('rules.ruleType') }}</label>
            <select id="rule-type-select" v-model="form.rule_type" class="select select-sm w-full font-mono">
              <option v-for="type in ruleTypes" :key="type" :value="type">{{ type }}</option>
            </select>
          </div>
          <div class="space-y-1">
            <label for="rule-expression-input">{{ t('rules.expression') }}</label>
            <input v-if="!isTerminalRule" id="rule-expression-input" ref="expressionInput" v-model="form.rule_value" type="text"
              class="input input-sm w-full font-mono" placeholder="google.com" :aria-invalid="Boolean(expressionError)"
              :aria-describedby="expressionError ? 'rule-expression-error' : undefined" />
            <p v-else id="rule-expression-input" class="py-2 text-sm text-[var(--csp-text-muted)]">{{ uiText('匹配所有到达此处的请求', 'Matches all requests reaching this rule') }}</p>
            <p v-if="expressionError" id="rule-expression-error" role="alert" class="text-xs text-error" data-testid="rule-expression-error">{{ expressionError }}</p>
          </div>
          <label for="rule-no-resolve-field" class="flex items-center gap-2">
            <input id="rule-no-resolve-field" v-model="form.no_resolve" type="checkbox" class="checkbox checkbox-sm"
              :disabled="!supportsNoResolve && !form.no_resolve" :aria-describedby="supportsNoResolve ? undefined : 'rule-no-resolve-help'" />
            <span>no-resolve</span>
          </label>
          <p v-if="!supportsNoResolve" id="rule-no-resolve-help" class="text-xs" :class="form.no_resolve ? 'text-warning' : 'text-[var(--csp-text-muted)]'"
            :data-testid="form.no_resolve ? 'rule-no-resolve-warning' : 'rule-no-resolve-help'">
            {{ form.no_resolve ? uiText('当前类型不支持 no-resolve，请取消此选项。', 'Clear no-resolve for this rule type.') : uiText('当前类型不支持 no-resolve。', 'This rule type does not support no-resolve.') }}
          </p>
        </section>
        <section class="space-y-3">
          <h3 class="csp-section-title">{{ t('rules.target') }}</h3>
          <div class="flex flex-wrap gap-4">
            <label class="flex items-center gap-2"><input v-model="form.target_kind" type="radio" value="builtin" class="radio radio-sm radio-primary" />{{ t('rules.builtinTarget') }}</label>
            <label class="flex items-center gap-2"><input v-model="form.target_kind" type="radio" value="group" class="radio radio-sm radio-primary" />{{ t('rules.policyGroup') }}</label>
          </div>
          <div v-if="form.target_kind === 'builtin'">
            <label for="rule-builtin-target-select" class="sr-only">{{ t('rules.builtinTarget') }}</label>
            <select id="rule-builtin-target-select" v-model="form.builtin_target" class="select select-sm w-full font-mono">
              <option v-for="action in ['DIRECT', 'REJECT', 'REJECT-DROP', 'PASS']" :key="action" :value="action">{{ action }}</option>
            </select>
          </div>
          <div v-else>
            <label for="rule-target-group-select" class="sr-only">{{ t('rules.policyGroup') }}</label>
            <select id="rule-target-group-select" ref="targetInput" v-model="form.target_group_id" class="select select-sm w-full" :aria-invalid="Boolean(targetError)" :aria-describedby="targetError ? 'rule-target-error' : undefined">
              <option v-if="!groups.some(group => group.id === form.target_group_id)" :value="form.target_group_id" disabled>{{ uiText('请选择策略组', 'Select a group') }}</option>
              <option v-for="group in groups" :key="group.id" :value="group.id">{{ displayName(group.name, uiText('未命名策略组', 'Unnamed group'), group.id) }}</option>
            </select>
            <p v-if="targetError" id="rule-target-error" role="alert" class="text-xs text-error">{{ targetError }}</p>
          </div>
        </section>
        <section class="space-y-3">
          <h3 class="csp-section-title">{{ uiText('整理', 'Organize') }}</h3>
          <div class="space-y-1">
            <label for="rule-category-select">{{ t('rules.categoryLabel') }}</label>
            <select id="rule-category-select" v-model="form.category_id" class="select select-sm w-full">
              <option value="">{{ t('rules.uncategorized') }}</option>
              <option v-for="cat in categories" :key="cat.id" :value="cat.id">{{ cat.name }} · {{ cat.sort_order }}</option>
            </select>
          </div>
          <div class="space-y-1">
            <label for="rule-name-input">{{ t('rules.ruleName') }}</label>
            <input id="rule-name-input" v-model="form.name" type="text" class="input input-sm w-full" :placeholder="uiText('可选名称', 'Optional name')" />
          </div>
        </section>
      </fieldset>
      <section class="csp-code-preview p-3 mt-5 space-y-2" data-testid="rule-draft-preview" aria-live="polite">
        <h3 class="text-xs font-semibold text-[var(--csp-text-muted)]">{{ uiText('待保存配置', 'Draft configuration') }}</h3>
        <code class="block text-sm [overflow-wrap:anywhere] whitespace-pre-wrap">{{ expression }} → {{ targetLabel }}</code>
      </section>
    </form>
    <template #footer>
      <div class="flex flex-wrap items-center justify-between gap-2 w-full">
        <span class="text-xs text-[var(--csp-text-muted)]">{{ isDirty ? uiText('未保存修改', 'Unsaved changes') : uiText('规则草稿', 'Rule draft') }}</span>
        <div class="flex gap-2">
          <button type="button" class="btn btn-sm btn-ghost" :disabled="saving" @click="handleClose">{{ t('common.cancel') }}</button>
          <button type="submit" form="rule-editor-form" class="btn btn-sm btn-primary" :disabled="saving">
            <span v-if="saving" class="loading loading-spinner loading-xs" />{{ t('common.save') }}
          </button>
        </div>
      </div>
    </template>
  </ModalDialog>
</template>

<style scoped>
.rule-authoring { font-size: 14px; min-width: 0; }
.rule-authoring label { font-size: 13px; font-weight: 500; }
.rule-authoring section + section { border-top: 1px solid var(--csp-border); padding-top: 1rem; }
</style>
