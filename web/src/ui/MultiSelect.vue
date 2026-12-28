<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { t } from '@/locale'
import type { Option } from './index'
import Overlay from './Overlay.vue'

const props = defineProps<{
  label: string
  options: readonly Option[]
  modelValue: readonly string[]
  disabled?: boolean
}>()
const emit = defineEmits<{ 'update:modelValue': [values: string[]] }>()
const trigger = ref<HTMLButtonElement | null>(null)
const open = ref(false)
const search = ref('')
const list = ref<HTMLElement | null>(null)
function focusOption(last: boolean) {
  const items = list.value?.querySelectorAll<HTMLInputElement>('input:not(:disabled)')
  if (items?.length) items[last ? items.length - 1 : 0].focus()
}
const selected = computed(() => new Set(props.modelValue))
const choices = computed(() => {
  const items = new Map(props.options.map(item => [item.value, item]))
  for (const value of selected.value) {
    if (!items.has(value)) items.set(value, { value, label: t(`不可用：${value}`, `Unavailable: ${value}`) })
  }
  return items
})
const summary = computed(() => {
  if (!selected.value.size) return t('全部','All')
  if (selected.value.size === 1) return choices.value.get(props.modelValue[0])?.label
  return t(`已选 ${selected.value.size} 项`, `${selected.value.size} selected`)
})
const visible = computed(() => {
  const query = search.value.trim().toLowerCase()
  return [...choices.value.values()].filter(item => item.label.toLowerCase().includes(query))
})
function toggle(value: string) {
  const next = new Set(selected.value)
  if (!next.delete(value)) next.add(value)
  emit('update:modelValue', [...next])
}
function close() {
  open.value = false
  search.value = ''
}
function move(event: KeyboardEvent) {
  if (!['ArrowDown','ArrowUp','Home','End'].includes(event.key)) return
  const target = event.currentTarget as HTMLElement
  const items = Array.from(target.querySelectorAll<HTMLInputElement>('input:not(:disabled)'))
  const index = items.findIndex(item => item === document.activeElement)
  if (index < 0) return
  event.preventDefault()
  const next = event.key === 'Home' ? 0 : event.key === 'End' ? items.length - 1 : index + (event.key === 'ArrowDown' ? 1 : -1)
  items[(next + items.length) % items.length]?.focus()
}
watch(() => props.disabled, value => { if (value) close() })
</script>

<template>
  <div class="multi">
    <button ref="trigger" type="button" class="multi-trigger" :class="{ 'has-selection': selected.size }" :disabled="disabled" aria-haspopup="dialog"
      :aria-expanded="open" @click="open = true" @keydown.down.prevent="open = true">
      <span>{{ label }}: {{ summary }}</span>
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="m5 9 7 7 7-7"/></svg>
    </button>
    <Overlay :open="open" :title="label" :anchor="trigger" kind="dialog" @close="close">
      <input v-model="search" type="search" class="option-search" data-initial :placeholder="t('搜索选项','Search options')" :aria-label="t('搜索选项','Search options')"
        @keydown.down.prevent="focusOption(false)" @keydown.up.prevent="focusOption(true)">
      <div ref="list" class="multi-options" role="group" :aria-label="label" @keydown="move">
        <label v-for="item in visible" :key="item.value">
          <input type="checkbox" :disabled="item.disabled && !selected.has(item.value)" :checked="selected.has(item.value)" @change="toggle(item.value)">
          <span>{{ item.label }}</span>
        </label>
        <p v-if="!visible.length" role="status" class="muted">{{ search ? t('没有匹配的选项','No matching options') : t('暂无选项','No options available') }}</p>
      </div>
      <template #footer>
        <span class="muted" aria-live="polite">{{ t(`已选 ${selected.size} 项`, `${selected.size} selected`) }}</span>
        <button type="button" :disabled="!selected.size" @click="emit('update:modelValue', [])">{{ t('清空','Clear') }}</button>
        <button type="button" class="primary" @click="close">{{ t('完成','Done') }}</button>
      </template>
    </Overlay>
  </div>
</template>

<style scoped>
.multi-trigger.has-selection { color: var(--accent); background: var(--active); border-color: var(--accent); }
.multi-trigger svg { transition: transform var(--motion-fast) var(--ease-out); }
.multi-trigger[aria-expanded=true] svg { transform: rotate(180deg); }
.option-search { position: sticky; top: 0; z-index: 1; box-shadow: 0 0 0 4px var(--surface); }
.multi-options { padding-top: 8px; }
.multi-options label { scroll-margin-top: calc(var(--control) + 8px); }
.multi-options label:focus-within { outline: 2px solid var(--focus); outline-offset: -2px; }
</style>
