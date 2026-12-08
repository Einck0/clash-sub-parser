<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { ArrowUpIcon, ArrowDownIcon, XMarkIcon } from '@heroicons/vue/24/outline'
import yaml from 'js-yaml'
import { uiText } from '../../locales/redesign'
import {
  type DnsFieldDef,
  getBoolDisplayState,
} from './dnsFields'

const props = withDefaults(
  defineProps<{
    field: DnsFieldDef
    draft: Record<string, unknown>
    fieldError?: string
    invalidMappingInput?: string
    pendingListInput?: string
    disabled?: boolean
  }>(),
  {
    fieldError: '',
    invalidMappingInput: undefined,
    disabled: false,
  }
)

const emit = defineEmits<{
  (e: 'update-list', key: string, text: string): void
  (e: 'add-list-item', key: string, item: string): void
  (e: 'remove-list-item', key: string, index: number): void
  (e: 'move-list-item', key: string, index: number, direction: -1 | 1): void
  (e: 'paste-list-items', key: string, text: string): void
  (e: 'pending-list-input', key: string, text: string): void
  (e: 'update-scalar', key: string, val: string): void
  (e: 'update-bool', key: string, val: boolean): void
  (e: 'update-yaml', key: string, text: string): void
  (e: 'remove-key', key: string): void
}>()

const fieldElement = ref<HTMLElement | null>(null)
const isKeyConfigured = computed(() => Object.hasOwn(props.draft, props.field.key))
const isExplicitEmpty = computed(() => {
  const value = props.draft[props.field.key]
  return isKeyConfigured.value && (value === '' || (Array.isArray(value) && value.length === 0) || (typeof value === 'object' && value !== null && Object.keys(value).length === 0))
})

const boolDisplayState = computed(() => {
  return getBoolDisplayState(props.draft, props.field.key)
})

const listItems = computed<string[]>(() => {
  const val = props.draft[props.field.key]
  if (Array.isArray(val)) {
    return val.map(String)
  }
  return []
})

const newItemInput = computed({
  get: () => props.pendingListInput || '',
  set: (value: string) => emit('pending-list-input', props.field.key, value),
})

function onAddItem() {
  const trimmed = newItemInput.value.trim()
  if (!trimmed) return
  emit('add-list-item', props.field.key, trimmed)
  newItemInput.value = ''
}

async function onRemoveItem(index: number) {
  emit('remove-list-item', props.field.key, index)
  await nextTick()
  const remaining = fieldElement.value?.querySelectorAll<HTMLButtonElement>('[data-list-remove]')
  const target = remaining?.[Math.min(index, remaining.length - 1)] || fieldElement.value?.querySelector<HTMLInputElement>('[data-pending-field]')
  target?.focus({ preventScroll: true })
}

async function onMoveItem(index: number, direction: -1 | 1) {
  emit('move-list-item', props.field.key, index, direction)
  await nextTick()
  // Focus the moved row, not the entry that just replaced it.
  fieldElement.value?.querySelector<HTMLElement>(`[data-list-row="${index + direction}"]`)?.focus({ preventScroll: true })
}

function onNewInputPaste(e: ClipboardEvent) {
  const pasted = e.clipboardData?.getData('text')
  if (pasted && pasted.includes('\n')) {
    e.preventDefault()
    // Batch paste is separate from editing the pending entry. Keep that entry
    // intact (including when the clipboard contains only whitespace); it must
    // still be explicitly added or cleared by the user.
    emit('paste-list-items', props.field.key, pasted)
  }
}

function getListText(key: string): string {
  const val = props.draft[key]
  if (Array.isArray(val)) {
    return val.join('\n')
  }
  return ''
}

function onListInput(e: Event) {
  const target = e.target as HTMLTextAreaElement
  emit('update-list', props.field.key, target.value)
}

function getString(key: string): string {
  const val = props.draft[key]
  if (val === undefined || val === null) return ''
  return String(val)
}

const hasCustomSelectOption = computed(() => {
  if (props.field.type !== 'scalar-select') return false
  const currentVal = getString(props.field.key)
  if (!currentVal) return false
  return !props.field.options?.some((opt) => opt.value === currentVal)
})

function onScalarInput(e: Event) {
  const target = e.target as HTMLInputElement
  const val = target.value
  if (val.trim() === '') {
    emit('remove-key', props.field.key)
  } else {
    emit('update-scalar', props.field.key, val)
  }
}

function onSelectChange(e: Event) {
  const target = e.target as HTMLSelectElement
  const val = target.value
  if (val === '') {
    emit('remove-key', props.field.key)
  } else {
    emit('update-scalar', props.field.key, val)
  }
}

function getBoolSelectValue(key: string): string {
  const state = boolDisplayState.value
  if (state === 'true') return 'true'
  if (state === 'false') return 'false'
  if (state === 'custom') return String(props.draft[key])
  return ''
}

function onBoolSelectChange(e: Event) {
  const target = e.target as HTMLSelectElement
  const val = target.value
  if (val === '') {
    emit('remove-key', props.field.key)
  } else if (val === 'true') {
    emit('update-bool', props.field.key, true)
  } else if (val === 'false') {
    emit('update-bool', props.field.key, false)
  }
}

function getYamlText(key: string): string {
  if (props.invalidMappingInput !== undefined) {
    return props.invalidMappingInput
  }
  const val = props.draft[key]
  if (val === undefined || val === null) return ''
  try {
    return yaml.dump(val, { indent: 2, lineWidth: -1, noRefs: true, sortKeys: false }).trimEnd()
  } catch {
    return ''
  }
}

function onYamlInput(e: Event) {
  const target = e.target as HTMLTextAreaElement
  const val = target.value
  if (val.trim() === '') {
    emit('remove-key', props.field.key)
  } else {
    emit('update-yaml', props.field.key, val)
  }
}
</script>

<template>
  <div
    ref="fieldElement"
    class="flex min-w-0 flex-col gap-2 p-3 sm:px-3.5 sm:py-3 rounded-lg bg-[var(--csp-surface)] border border-[var(--csp-border)] transition-colors"
    :class="{ 'border-error/50 bg-error/5': fieldError }"
  >
    <!-- Label & Header Row -->
    <div class="flex flex-wrap items-start justify-between gap-2">
      <div class="min-w-0 flex-1">
        <label
          :for="`field-${field.key}`"
          class="flex flex-wrap items-center gap-1.5 cursor-pointer select-none"
        >
          <span class="text-xs sm:text-sm font-semibold text-base-content/90">
            {{ uiText(field.labelZh, field.labelEn) }}
          </span>
          <code class="font-mono text-[10px] sm:text-[11px] opacity-70 bg-base-300/50 px-1 py-0.5 rounded break-all">
            {{ field.key }}
          </code>
        </label>
        <p class="text-[11px] text-base-content/60 leading-tight mt-0.5">
          {{ uiText(field.descZh, field.descEn) }}
        </p>
        <p v-if="field.unsetZh && !isKeyConfigured" class="text-xs text-base-content/70 mt-2" :data-testid="`dns-unset-hint-${field.key}`">{{ uiText(field.unsetZh, field.unsetEn || '') }}</p>
        <p v-if="isExplicitEmpty" class="text-xs text-warning mt-2" :data-testid="`dns-empty-${field.key}`">{{ uiText('显式空值会保留到导出；这不等于未配置。点击“重置”才会删除键。', 'Explicit empty value is retained in exports; it is not unset. Reset removes the key.') }}</p>
      </div>

      <!-- State Badges & Reset Button -->
      <div class="flex items-center gap-1.5 shrink-0">
        <!-- Bool badge -->
        <template v-if="field.type === 'bool'">
          <span
            v-if="boolDisplayState === 'unspecified'"
            class="badge badge-sm badge-ghost opacity-60 text-[10px]"
          >
            {{ uiText('未配置', 'Unspecified') }}
          </span>
          <span
            v-else-if="boolDisplayState === 'true'"
            class="badge badge-sm badge-success text-[10px]"
          >
            {{ uiText('已开启', 'Enabled') }}
          </span>
          <span
            v-else-if="boolDisplayState === 'false'"
            class="badge badge-sm badge-neutral text-[10px]"
          >
            {{ uiText('已停用', 'Disabled') }}
          </span>
          <span
            v-else
            class="badge badge-sm badge-warning text-[10px]"
          >
            {{ uiText('自定义', 'Custom') }}
          </span>
        </template>

        <!-- List count -->
        <span
          v-else-if="field.type === 'list' && Array.isArray(draft[field.key])"
          class="text-[10px] sm:text-[11px] opacity-60 font-mono"
        >
          {{ (draft[field.key] as unknown[]).length }} {{ uiText('条', 'entries') }}
        </span>
        <span v-else-if="!isKeyConfigured" class="text-xs text-base-content/60">{{ uiText('未配置', 'Unset') }}</span>
        <span v-else class="text-xs text-base-content/60">{{ isExplicitEmpty ? uiText('显式空', 'Explicit empty') : uiText('已配置', 'Configured') }}</span>

        <!-- Reset / Unset Key Button -->
        <button
          v-if="isKeyConfigured"
          type="button"
          class="btn btn-ghost btn-xs text-[10px] sm:text-[11px] text-error/80 hover:text-error px-1.5"
          :disabled="disabled"
          :data-testid="`dns-reset-${field.key}`"
          :title="uiText('重置为未指定 (删除此字段键)', 'Reset to unspecified (remove this key)')"
          @click="emit('remove-key', field.key)"
        >
          {{ uiText('重置', 'Reset') }}
        </button>
      </div>
    </div>

    <!-- Control Area -->
    <div class="space-y-1.5">
      <!-- 1. List: Individual Items Chips + Add/Paste Input + Multiline Batch Textarea -->
      <template v-if="field.type === 'list'">
        <!-- Ordered values remain readable, including long resolver parameters. -->
        <ol v-if="listItems.length > 0" class="csp-dns-list space-y-2 py-1">
          <li
            v-for="(item, idx) in listItems"
            :key="idx"
            class="csp-dns-entry items-start p-2 bg-base-200/60 rounded-lg min-w-0 focus-visible:outline-2 focus-visible:outline-primary"
            :data-testid="`dns-list-item-${field.key}-${idx}`"
            :data-list-row="idx"
            tabindex="-1"
          >
            <span class="text-xs text-base-content/50 pt-1" aria-hidden="true">{{ idx + 1 }}.</span>
            <span class="font-mono text-xs whitespace-pre-wrap break-words [overflow-wrap:anywhere] flex-1 min-w-0 pt-1">{{ item }}</span>
            <div class="csp-dns-entry-actions flex items-center gap-1">
              <button type="button" class="btn btn-ghost btn-sm btn-square" :disabled="disabled || idx === 0" :data-testid="`dns-list-up-${field.key}-${idx}`" :aria-label="uiText('上移 ' + field.key + ' 第 ' + (idx + 1) + ' 项', 'Move up ' + field.key + ' entry ' + (idx + 1))" @click="onMoveItem(idx, -1)"><ArrowUpIcon class="w-4 h-4" aria-hidden="true" /></button>
              <button type="button" class="btn btn-ghost btn-sm btn-square" :disabled="disabled || idx === listItems.length - 1" :data-testid="`dns-list-down-${field.key}-${idx}`" :aria-label="uiText('下移 ' + field.key + ' 第 ' + (idx + 1) + ' 项', 'Move down ' + field.key + ' entry ' + (idx + 1))" @click="onMoveItem(idx, 1)"><ArrowDownIcon class="w-4 h-4" aria-hidden="true" /></button>
              <button
                type="button"
                class="btn btn-ghost btn-square btn-sm text-error"
                :data-testid="`dns-list-remove-${field.key}-${idx}`"
                data-list-remove
                :disabled="disabled"
                :title="uiText('删除此项', 'Remove this entry')"
                :aria-label="uiText('删除 ' + field.key + ' 第 ' + (idx + 1) + ' 项', 'Remove ' + field.key + ' entry ' + (idx + 1))"
                @click="onRemoveItem(idx)"
              ><XMarkIcon class="w-4 h-4" aria-hidden="true" /></button>
            </div>
          </li>
        </ol>
        <p v-if="field.unsetZh && listItems.length > 1" class="text-xs text-base-content/60">{{ uiText('顺序会原样保留；上游调度与优先级由客户端内核决定，不代表按序故障转移。', 'Order is preserved. Upstream scheduling is determined by the client core, not necessarily sequential failover.') }}</p>

        <!-- Add item or Paste multiline input -->
        <div class="flex items-center gap-1.5">
          <input
            v-model="newItemInput"
            type="text"
            class="input input-sm font-mono text-xs min-w-0 flex-1 bg-base-100 border border-base-300 rounded-lg focus:border-primary"
            :data-testid="`dns-list-new-${field.key}`"
            :data-pending-field="field.key"
            :aria-label="uiText('添加 ' + field.key + ' 条目', 'Add ' + field.key + ' entry')"
            :placeholder="uiText('输入单项或直接在此粘贴多行条目…', 'Enter entry or paste multiline entries here…')"
            :disabled="disabled"
            @keydown.enter.prevent="onAddItem"
            @paste="onNewInputPaste"
          />
          <button
            type="button"
            class="btn btn-sm btn-ghost border border-base-300 text-xs shrink-0"
            :data-testid="`dns-list-add-${field.key}`"
            :disabled="disabled || !newItemInput.trim()"
            @click="onAddItem"
          >
            {{ uiText('添加', 'Add') }}
          </button>
        </div>

        <p v-if="newItemInput.trim()" class="text-[11px] text-warning" :data-testid="`dns-list-pending-${field.key}`">
          {{ uiText('尚未添加到草稿。按 Enter 或点击“添加”后才会保存；多行粘贴会保留此输入，仅批量添加剪贴板条目。', 'Not yet in the draft. Press Enter or Add to include it in a save. Multiline paste keeps this input and adds only clipboard entries.') }}
        </p>

        <!-- Direct Multiline Textarea (Supports full multiline edit & direct paste) -->
        <div class="pt-1">
          <div class="flex items-center justify-between text-[11px] text-base-content/60 mb-0.5">
            <span>{{ uiText('多行编辑 / 粘贴区 (每行一条)：', 'Multiline edit / paste area (one per line):') }}</span>
          </div>
          <textarea
            :id="`field-${field.key}`"
            class="textarea textarea-sm min-h-20 font-mono text-xs w-full bg-base-100 border border-base-300 rounded-lg focus:border-primary"
            :aria-label="field.key"
            :data-testid="`dns-list-${field.key}`"
            :placeholder="field.placeholder || uiText('每行一个条目', 'One entry per line')"
            :value="getListText(field.key)"
            spellcheck="false"
            :disabled="disabled"
            @input="onListInput"
            @change="onListInput"
          />
        </div>
      </template>

      <!-- 2. Scalar Text -->
      <template v-else-if="field.type === 'scalar-text'">
        <input
          :id="`field-${field.key}`"
          type="text"
          class="input input-sm font-mono text-xs w-full bg-base-100 border border-base-300 rounded-lg focus:border-primary"
          :aria-label="field.key"
          :data-testid="`dns-input-${field.key}`"
          :placeholder="field.placeholder"
          :value="getString(field.key)"
          :disabled="disabled"
          @input="onScalarInput"
        />
      </template>

      <!-- 3. Scalar Select -->
      <template v-else-if="field.type === 'scalar-select'">
        <select
          :id="`field-${field.key}`"
          class="select select-sm font-mono text-xs w-full bg-base-100 border border-base-300 rounded-lg focus:border-primary"
          :aria-label="field.key"
          :data-testid="`dns-select-${field.key}`"
          :value="getString(field.key)"
          :disabled="disabled"
          @change="onSelectChange"
        >
          <option
            v-for="opt in field.options"
            :key="opt.value"
            :value="opt.value"
          >
            {{ uiText(opt.labelZh, opt.labelEn) }}
          </option>
          <option
            v-if="hasCustomSelectOption"
            :value="getString(field.key)"
            data-testid="dns-select-custom-option"
          >
            {{ uiText('自定义值：', 'Custom value: ') }}{{ getString(field.key) }}
          </option>
        </select>
      </template>

      <!-- 4. Bool Select (Tri-state) -->
      <template v-else-if="field.type === 'bool'">
        <select
          :id="`field-${field.key}`"
          class="select select-sm font-mono text-xs w-full bg-base-100 border border-base-300 rounded-lg focus:border-primary"
          :aria-label="field.key"
          :data-testid="`dns-bool-${field.key}`"
          :value="getBoolSelectValue(field.key)"
          :disabled="disabled"
          @change="onBoolSelectChange"
        >
          <option value="">
            {{ uiText('未配置 (内核缺省)', 'Unspecified (core default)') }}
          </option>
          <option value="true">
            {{ uiText('启用 (true)', 'Enabled (true)') }}
          </option>
          <option value="false">
            {{ uiText('停用 (false)', 'Disabled (false)') }}
          </option>
          <option
            v-if="boolDisplayState === 'custom'"
            :value="String(draft[field.key])"
          >
            {{ uiText('自定义值：', 'Custom value: ') }}{{ draft[field.key] }}
          </option>
        </select>

        <!-- Advisory for respect-rules -->
        <div
          v-if="field.key === 'respect-rules' && boolDisplayState === 'true'"
          class="text-[10px] text-warning mt-1"
          data-testid="respect-rules-advisory"
        >
          {{ uiText('提示：启用 respect-rules 必须配置 proxy-server-nameserver，且官方强烈不建议与 prefer-h3 同时开启。', 'Advisory: respect-rules requires proxy-server-nameserver, and is strongly not recommended with prefer-h3.') }}
        </div>

        <!-- Advisory for prefer-h3 conflict -->
        <div
          v-if="field.key === 'prefer-h3' && boolDisplayState === 'true' && getBoolDisplayState(draft, 'respect-rules') === 'true'"
          class="text-[10px] text-warning mt-1"
          data-testid="prefer-h3-advisory"
        >
          {{ uiText('提示：prefer-h3 与已启用的 respect-rules 存在冲突，官方强烈不建议同时启用。', 'Advisory: prefer-h3 conflicts with enabled respect-rules; enabling both is strongly not recommended.') }}
        </div>
      </template>

      <!-- 5. Natural YAML Mapping -->
      <template v-else-if="field.type === 'yaml-mapping'">
        <div v-if="field.example" class="text-[10px] text-base-content/60">
          <span class="font-medium">{{ uiText('格式示例 (自然 YAML 键值映射)：', 'Example format (natural YAML mapping):') }}</span>
          <pre class="bg-base-200/80 border border-base-300/60 p-1.5 rounded mt-0.5 font-mono overflow-x-auto text-[10px]">{{ field.example }}</pre>
        </div>
        <textarea
          :id="`field-${field.key}`"
          class="textarea textarea-sm min-h-24 font-mono text-xs w-full bg-base-100 border border-base-300 rounded-lg focus:border-primary"
          :class="{ 'textarea-error border-error': fieldError }"
          :aria-invalid="Boolean(fieldError)"
          :aria-describedby="fieldError ? `field-error-${field.key}` : undefined"
          :aria-label="field.key"
          :data-testid="`dns-yaml-${field.key}`"
          :value="getYamlText(field.key)"
          :placeholder="field.example || 'key: value'"
          :disabled="disabled"
          spellcheck="false"
          @input="onYamlInput"
          @change="onYamlInput"
        />
        <div v-if="fieldError" :id="`field-error-${field.key}`" role="alert" class="text-error text-xs font-medium mt-1 min-w-0 break-words [overflow-wrap:anywhere]" data-testid="field-error">
          <span>⚠ {{ fieldError }}</span>
        </div>
      </template>
    </div>
  </div>
</template>
