<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { ArrowUpIcon, ArrowDownIcon, XMarkIcon, PlusIcon } from '@heroicons/vue/24/outline'
import yaml from 'js-yaml'
import { uiText } from '../../locales/redesign'
import { type DnsFieldDef, getBoolDisplayState } from './dnsFields'

const props = defineProps<{
  field: DnsFieldDef
  draft: Record<string, unknown>
  changed: boolean
  fieldError?: string
  invalidMappingInput?: string
  pendingListInput?: string
  disabled: boolean
}>()
const emit = defineEmits<{
  'update-list': [key: string, text: string]
  'add-list-item': [key: string, item: string]
  'remove-list-item': [key: string, index: number]
  'move-list-item': [key: string, index: number, direction: -1 | 1]
  'paste-list-items': [key: string, text: string]
  'pending-list-input': [key: string, text: string]
  'update-scalar': [key: string, val: string]
  'update-bool': [key: string, val: boolean]
  'update-yaml': [key: string, text: string]
  'remove-key': [key: string]
}>()
const root = ref<HTMLElement>()
const key = computed(() => props.field.key)
const value = computed(() => props.draft[key.value])
const configured = computed(() => Object.hasOwn(props.draft, key.value))
const empty = computed(() => configured.value && (value.value === '' ||
  (typeof value.value === 'object' && value.value !== null && !Object.keys(value.value).length)))
const entries = computed(() => Array.isArray(value.value) ? value.value.map(String) : [])
const scalar = computed(() => String(value.value ?? ''))
const custom = computed(() => props.field.type === 'bool'
  ? getBoolDisplayState(props.draft, key.value) === 'custom'
  : scalar.value && !props.field.options?.some(opt => opt.value === scalar.value))
const pending = computed({
  get: () => props.pendingListInput || '',
  set: text => emit('pending-list-input', key.value, text),
})
// Preserve newlines and indentation while the cursor is in the editor. The parsed
// draft and errors still update immediately, including before save and preview.
const typing = ref<string>()
watch(() => props.disabled, disabled => { if (disabled) typing.value = undefined })
const text = computed(() => {
  if (typing.value !== undefined) return typing.value
  if (props.field.type === 'list') return entries.value.join('\n')
  if (props.invalidMappingInput !== undefined) return props.invalidMappingInput
  return value.value == null ? '' : yaml.dump(value.value, { lineWidth: -1, noRefs: true }).trimEnd()
})
function updateText(event: Event) {
  const input = event.target as HTMLTextAreaElement
  typing.value = document.activeElement === input ? input.value : undefined
  if (props.field.type === 'list') emit('update-list', key.value, input.value)
  else emit('update-yaml', key.value, input.value)
}
function updateScalar(event: Event) {
  const input = (event.target as HTMLInputElement | HTMLSelectElement).value
  if (!input.trim()) emit('remove-key', key.value)
  else if (props.field.type !== 'bool') emit('update-scalar', key.value, input)
  else if (input === 'true' || input === 'false') emit('update-bool', key.value, input === 'true')
}
function add(event: KeyboardEvent | MouseEvent) {
  if ('isComposing' in event) {
    if (event.isComposing || event.shiftKey) return
    event.preventDefault()
  }
  if (!pending.value.trim()) return
  emit('add-list-item', key.value, pending.value.trim())
  pending.value = ''
  root.value?.querySelector<HTMLTextAreaElement>('[data-pending-field]')?.focus()
}
function paste(event: ClipboardEvent) {
  const pasted = event.clipboardData?.getData('text')
  if (!pasted || !pasted.includes('\n')) return
  event.preventDefault()
  emit('paste-list-items', key.value, pasted)
}
async function changeRow(index: number, direction?: -1 | 1) {
  if (direction) emit('move-list-item', key.value, index, direction)
  else emit('remove-list-item', key.value, index)
  await nextTick()
  const row = direction ? index + direction : Math.min(index, entries.value.length - 1)
  const target = row < 0 ? '[data-pending-field]' : `[data-list-row="${row}"]${direction ? '' : ' [data-list-remove]'}`
  root.value?.querySelector<HTMLElement>(target)?.focus()
}
</script>

<template>
  <div ref="root" class="dns-field grid gap-3 md:gap-6 p-4 min-w-0 text-sm" :class="{ 'bg-error/5': fieldError }">
    <div class="space-y-1.5 min-w-0">
      <div class="flex items-center flex-wrap gap-x-2">
        <label class="font-medium" :for="field.type === 'list' ? `new-${key}` : `field-${key}`">{{ uiText(field.labelZh, field.labelEn) }}</label>
        <span v-if="changed" class="text-xs text-warning" :data-testid="`dns-changed-${key}`">{{ uiText('已修改', 'Modified') }}</span>
      </div>
      <code class="block text-xs text-[var(--csp-text-muted)]">{{ key }}</code>
      <p class="text-xs leading-relaxed text-[var(--csp-text-muted)]">{{ uiText(field.descZh, field.descEn) }}</p>
      <p v-if="field.unsetZh && !configured" class="text-xs" :data-testid="`dns-unset-hint-${key}`">{{ uiText(field.unsetZh, field.unsetEn || '') }}</p>
      <p v-if="empty" class="text-xs text-warning" :data-testid="`dns-empty-${key}`">{{ uiText('显式空值会保留到导出，并非未配置。', 'Explicit empty value is retained in exports; it is not unset.') }}</p>
      <button v-if="configured || fieldError" type="button" class="btn btn-ghost btn-sm text-xs px-1 text-[var(--csp-text-muted)]" :disabled="disabled" :data-testid="`dns-reset-${key}`" :aria-label="uiText(`重置 ${key}`, `Reset ${key}`)" @click="emit('remove-key', key)">{{ uiText('重置', 'Reset') }}</button>
    </div>
    <div class="min-w-0 space-y-2">
      <template v-if="field.type === 'list'">
        <ol v-if="entries.length" class="divide-y divide-[var(--csp-border)] max-h-64 overflow-y-auto">
          <li v-for="(entry, idx) in entries" :key="idx" tabindex="-1" class="flex items-center gap-2 min-w-0 py-1 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-primary" :data-testid="`dns-list-item-${key}-${idx}`" :data-list-row="idx">
            <span class="text-xs tabular-nums text-[var(--csp-text-muted)]">{{ idx + 1 }}</span>
            <code class="flex-1 min-w-0 text-xs whitespace-pre-wrap [overflow-wrap:anywhere]">{{ entry }}</code>
            <div class="flex items-center shrink-0">
              <button v-for="dir in ([-1, 1] as const)" :key="dir" type="button" class="btn btn-ghost btn-sm btn-square" :disabled="disabled || idx + dir < 0 || idx + dir >= entries.length" :data-testid="`dns-list-${dir < 0 ? 'up' : 'down'}-${key}-${idx}`" :title="dir < 0 ? uiText('上移', 'Move up') : uiText('下移', 'Move down')" :aria-label="`${dir < 0 ? uiText('上移', 'Move up') : uiText('下移', 'Move down')} ${key} ${idx + 1}`" @click="changeRow(idx, dir)">
                <ArrowUpIcon v-if="dir < 0" class="size-4" /><ArrowDownIcon v-else class="size-4" />
              </button>
              <button type="button" class="btn btn-ghost btn-sm btn-square text-error" :data-testid="`dns-list-remove-${key}-${idx}`" data-list-remove :disabled="disabled" :title="uiText('删除此项', 'Remove entry')" :aria-label="uiText(`删除 ${key} 第 ${idx + 1} 项`, `Remove ${key} entry ${idx + 1}`)" @click="changeRow(idx)"><XMarkIcon class="size-4" /></button>
            </div>
          </li>
        </ol>
        <div class="flex gap-2 items-center">
          <textarea :id="`new-${key}`" v-model="pending" :rows="Math.min(4, pending.split('\n').length)" class="textarea textarea-sm min-h-9 min-w-0 flex-1"
            :data-testid="`dns-list-new-${key}`" :data-pending-field="key" :aria-label="uiText(`添加 ${key} 条目`, `Add ${key} entry`)" :placeholder="uiText('新条目或多行地址', 'Entry or list of addresses')" :disabled="disabled" spellcheck="false" @keydown.enter="add" @paste="paste" />
          <button type="button" class="btn btn-sm csp-btn-subtle" :data-testid="`dns-list-add-${key}`" :disabled="disabled || !pending.trim()" @click="add"><PlusIcon class="size-4" />{{ uiText('添加', 'Add') }}</button>
        </div>
        <p v-if="pending.trim()" class="text-xs text-warning" :data-testid="`dns-list-pending-${key}`">{{ uiText('尚未添加到草稿', 'Not yet in the draft') }}</p>
        <details>
          <summary class="cursor-pointer text-xs py-2 text-[var(--csp-text-muted)]" :data-testid="`dns-bulk-${key}`">{{ uiText(`批量编辑 · ${entries.length} 条`, `Bulk edit · ${entries.length} entries`) }}</summary>
          <textarea :id="`field-${key}`" class="textarea w-full font-mono text-xs" :aria-label="key" :data-testid="`dns-list-${key}`" :placeholder="field.placeholder" :value="text" rows="4" spellcheck="false" :disabled="disabled" @input="updateText" @blur="typing = undefined" />
        </details>
      </template>
      <input v-else-if="field.type === 'scalar-text'" :id="`field-${key}`" class="input input-sm w-full" :aria-label="key" :data-testid="`dns-input-${key}`" :value="scalar" :placeholder="field.placeholder" :disabled="disabled" @input="updateScalar" />
      <template v-else-if="field.type === 'yaml-mapping'">
        <textarea :id="`field-${key}`" class="textarea w-full font-mono text-xs" rows="5" :aria-invalid="!!fieldError" :aria-describedby="fieldError ? `field-error-${key}` : undefined" :aria-label="key" :data-testid="`dns-yaml-${key}`" :value="text" :placeholder="field.example || 'key: value'" :disabled="disabled" spellcheck="false" @input="updateText" @blur="typing = undefined" />
        <p v-if="fieldError" :id="`field-error-${key}`" role="alert" class="text-error text-xs" data-testid="field-error">{{ fieldError }}</p>
      </template>
      <template v-else>
        <select :id="`field-${key}`" class="select select-sm w-full" :aria-label="key" :data-testid="`dns-${field.type === 'bool' ? 'bool' : 'select'}-${key}`" :value="scalar" :disabled="disabled" @change="updateScalar">
          <template v-if="field.type === 'bool'">
            <option value="">{{ uiText('未配置（内核缺省）', 'Unspecified (core default)') }}</option>
            <option value="true">{{ uiText('启用', 'Enabled') }}</option>
            <option value="false">{{ uiText('停用', 'Disabled') }}</option>
          </template>
          <option v-for="opt in field.options" :key="opt.value" :value="opt.value">{{ uiText(opt.labelZh, opt.labelEn) }}</option>
          <option v-if="custom" :value="scalar" data-testid="dns-select-custom-option">{{ uiText('自定义值：', 'Custom value: ') }}{{ scalar }}</option>
        </select>
        <p v-if="key === 'respect-rules' && value === true" class="text-xs text-warning" data-testid="respect-rules-advisory">{{ uiText('需要 proxy-server-nameserver，与 prefer-h3 冲突。', 'Requires proxy-server-nameserver and conflicts with prefer-h3.') }}</p>
        <p v-if="key === 'prefer-h3' && value === true && draft['respect-rules'] === true" class="text-xs text-warning" data-testid="prefer-h3-advisory">{{ uiText('与 respect-rules 冲突', 'Conflicts with respect-rules') }}</p>
      </template>
    </div>
  </div>
</template>

<style scoped>
.dns-field + .dns-field { border-top: 1px solid var(--csp-border); }
@media (min-width: 48rem) {
  .dns-field { grid-template-columns: minmax(0, 2fr) minmax(0, 3fr); }
}
</style>
