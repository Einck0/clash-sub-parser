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
const submitted = ref(false)
const isTerminalRule = computed(() => form.value.rule_type === 'MATCH' || form.value.rule_type === 'FINAL')
const ruleTypes = computed(() => COMMON_RULE_TYPES.some(type => type === form.value.rule_type)
  ? COMMON_RULE_TYPES
  : [...COMMON_RULE_TYPES, form.value.rule_type])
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

function resetForm() {
  submitted.value = false
  if (props.rule) {
    const parsed = parseRuleExpression(props.rule.expression)
    const isBuiltin = !!props.rule.builtin_target || !props.rule.target_group_id

    form.value = {
      category_id: props.rule.category_id || '',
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
      category_id: props.defaultCategoryId || props.categories[0]?.id || '',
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

// Unsaved changes guard
let unsavedGuard: ReturnType<typeof useUnsavedChanges> | null = null
try {
  unsavedGuard = useUnsavedChanges(
    isDirty,
    () => uiText('未保存的规则修改将会丢失，确定要放弃吗？', 'Unsaved rule changes will be lost. Discard?')
  )
} catch {
  // Graceful fallback if composable unavailable in bare test harness
}

function handleClose() {
  if (props.saving) return
  if (unsavedGuard && typeof unsavedGuard.confirmDiscard === 'function') {
    if (!unsavedGuard.confirmDiscard()) {
      return
    }
  } else if (isDirty.value) {
    const ok = window.confirm(
      uiText('未保存的规则修改将会丢失，确定要放弃吗？', 'Unsaved rule changes will be lost. Discard?')
    )
    if (!ok) return
  }
  emit('update:modelValue', false)
}

function handleSubmit() {
  if (props.saving) return
  submitted.value = true
  if (expressionError.value) {
    expressionInput.value?.focus()
    return
  }
  if (form.value.no_resolve && !supportsNoResolve.value) return
  const {
    category_id,
    name,
    rule_type,
    rule_value,
    target_kind,
    builtin_target,
    target_group_id,
    no_resolve,
  } = form.value

  let expression = ''
  if (isTerminalRule.value) {
    expression = rule_type
  } else {
    expression = `${rule_type},${rule_value.trim()}`
    if (no_resolve) {
      expression += ',no-resolve'
    }
  }

  const payload: CreateRulePayload | UpdateRulePayload = {
    category_id: category_id || undefined,
    name: name.trim() || undefined,
    expression,
    builtin_target: target_kind === 'builtin' ? builtin_target : '',
    target_group_id: target_kind === 'group' ? target_group_id : '',
  }

  // Only a successful parent save closes the form; failed requests retain the dirty baseline.
  emit('save', payload)
}
</script>

<template>
  <ModalDialog
    :model-value="modelValue"
    :title="isEditing ? t('rules.editRule') : t('rules.newRule')"
    :close-on-backdrop="false"
    @update:model-value="handleClose"
  >
    <p v-if="error" role="alert" class="alert alert-error text-sm whitespace-pre-wrap [overflow-wrap:anywhere]" data-testid="rule-save-error">{{ error }}</p>
    <form id="rule-editor-form" class="space-y-4" novalidate @submit.prevent="handleSubmit">
      <fieldset :disabled="saving" class="space-y-4 min-w-0">
      <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
        <!-- Category Selection -->
        <div class="sm:col-span-2 space-y-1.5">
          <label for="rule-category-select" class="block text-xs font-semibold text-base-content/80">
            {{ t('rules.categoryLabel') }}
          </label>
          <select
            id="rule-category-select"
            v-model="form.category_id"
            class="select select-sm border border-base-300 w-full text-xs rounded-lg"
          >
            <option
              v-for="cat in categories"
              :key="cat.id"
              :value="cat.id"
            >
              {{ cat.name }} ({{ t('rules.categoryWeight') }} {{ cat.sort_order }})
            </option>
          </select>
        </div>

        <!-- Rule Name (Optional) -->
        <div class="sm:col-span-2 space-y-1.5">
          <label for="rule-name-input" class="block text-xs font-semibold text-base-content/80">
            {{ t('rules.ruleName') }}
          </label>
          <input
            id="rule-name-input"
            v-model="form.name"
            type="text"
            class="input input-sm border border-base-300 w-full text-xs rounded-lg"
            :placeholder="t('rules.ruleNamePlaceholder')"
          />
        </div>

        <!-- Rule Type -->
        <div class="space-y-1.5">
          <label for="rule-type-select" class="block text-xs font-semibold text-base-content/80">
            {{ t('rules.ruleType') }}
          </label>
          <select
            id="rule-type-select"
            v-model="form.rule_type"
            class="select select-sm border border-base-300 w-full text-xs font-mono rounded-lg"
          >
            <option
              v-for="rtype in ruleTypes"
              :key="rtype"
              :value="rtype"
            >
              {{ rtype }}
            </option>
          </select>
        </div>

        <!-- Expression Value -->
        <div class="sm:col-span-2 space-y-1.5">
          <label for="rule-expression-input" class="block text-xs font-semibold text-base-content/80">
            {{ t('rules.expression') }}
          </label>
          <input
            v-if="!isTerminalRule"
            id="rule-expression-input"
            ref="expressionInput"
            v-model="form.rule_value"
            type="text"
            class="input input-sm border border-base-300 w-full font-mono text-xs rounded-lg"
            :placeholder="t('rules.expressionPlaceholder')"
            :aria-invalid="!!expressionError"
            :aria-describedby="expressionError ? 'rule-expression-error' : undefined"
            required
          />
          <div
            v-else
            id="rule-expression-input"
            class="input input-sm border border-base-300 w-full flex items-center bg-base-200/50 text-xs font-mono opacity-80 rounded-lg select-none"
          >
            {{ form.rule_type }} (Terminal Catch-all)
          </div>
          <p v-if="expressionError" id="rule-expression-error" role="alert" class="text-xs text-error" data-testid="rule-expression-error">{{ expressionError }}</p>
        </div>
      </div>

      <!-- No Resolve Checkbox -->
      <div v-if="!isTerminalRule || form.no_resolve" class="space-y-1">
        <div class="flex items-center gap-2">
          <input
            id="rule-no-resolve-field"
            v-model="form.no_resolve"
            type="checkbox"
            :disabled="!supportsNoResolve && !form.no_resolve"
            :aria-invalid="form.no_resolve && !supportsNoResolve"
            aria-describedby="rule-no-resolve-help"
            class="checkbox checkbox-xs checkbox-primary"
          />
          <label for="rule-no-resolve-field" class="text-xs cursor-pointer select-none">
            {{ t('rules.noResolve') }}
          </label>
        </div>
        <p
          v-if="!supportsNoResolve"
          id="rule-no-resolve-help"
          :data-testid="form.no_resolve ? 'rule-no-resolve-warning' : 'rule-no-resolve-help'"
          :role="form.no_resolve ? 'alert' : undefined"
          :class="['text-xs', form.no_resolve ? 'text-warning' : 'text-base-content/60']"
        >
          {{ uiText('no-resolve 用于跳过目标 IP 规则的 DNS 解析，当前类型不支持。若要按域名或进程匹配，请取消此选项；若要按 IP 匹配，请确认并选择合适的 IP 规则类型和值。', 'no-resolve skips DNS resolution for destination IP rules and is not supported by this type. For domain or process matching, clear the option. For IP matching, choose an appropriate IP rule type and value.') }}
        </p>
      </div>

      <!-- Target Selector (Segmented Radio) -->
      <div class="pt-2 border-t border-base-300/40 space-y-2">
        <span class="block text-xs font-semibold text-base-content/80">
          {{ t('rules.target') }}
        </span>

        <div class="flex items-center gap-4 mb-2">
          <label class="flex items-center gap-2 text-xs cursor-pointer select-none">
            <input
              v-model="form.target_kind"
              type="radio"
              value="builtin"
              class="radio radio-xs radio-primary"
            />
            <span>{{ t('rules.builtinTarget') }}</span>
          </label>

          <label class="flex items-center gap-2 text-xs cursor-pointer select-none">
            <input
              v-model="form.target_kind"
              type="radio"
              value="group"
              class="radio radio-xs radio-primary"
            />
            <span>{{ t('rules.policyGroup') }}</span>
          </label>
        </div>

        <!-- Builtin Target Select -->
        <div v-if="form.target_kind === 'builtin'">
          <label for="rule-builtin-target-select" class="sr-only">{{ t('rules.builtinTarget') }}</label>
          <select
            id="rule-builtin-target-select"
            v-model="form.builtin_target"
            class="select select-sm border border-base-300 w-full text-xs rounded-lg"
          >
            <option value="DIRECT">DIRECT</option>
            <option value="REJECT">REJECT</option>
            <option value="PASS">PASS</option>
          </select>
        </div>

        <!-- Policy Group Select -->
        <div v-else>
          <label for="rule-target-group-select" class="sr-only">{{ t('rules.policyGroup') }}</label>
          <select
            id="rule-target-group-select"
            v-model="form.target_group_id"
            class="select select-sm border border-base-300 w-full text-xs rounded-lg"
          >
            <option
              v-for="g in groups"
              :key="g.id"
              :value="g.id"
            >
              {{ displayName(g.name, '未命名策略组', g.id) }} ({{ g.group_type || 'group' }})
            </option>
          </select>
        </div>
      </div>
      </fieldset>
    </form>

    <template #footer>
      <div class="flex justify-end gap-2 w-full">
        <button
          type="button"
          class="btn btn-sm btn-ghost"
          @click="handleClose"
        >
          {{ t('common.cancel') }}
        </button>
        <button
          type="submit"
          form="rule-editor-form"
          class="btn btn-sm btn-primary"
          :disabled="saving"
        >
          <span v-if="saving" class="loading loading-spinner loading-xs mr-1"></span>
          {{ t('common.save') }}
        </button>
      </div>
    </template>
  </ModalDialog>
</template>
