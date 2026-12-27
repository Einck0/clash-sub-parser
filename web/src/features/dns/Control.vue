<script setup lang="ts">
import { computed } from 'vue'
import { t } from '@/locale'
import type { Value } from './document'
import type { Field } from './fields'
import Entries from './Entries.vue'
import Mappings from './Mappings.vue'

const props = defineProps<{ field: Field; value?: Value }>()
const emit = defineEmits<{ change: [value?: Value]; yaml: [] }>()
const entries = computed(() => {
  if (props.value === undefined) return []
  if (Array.isArray(props.value) && props.value.every(item => typeof item === 'string' && !/[\r\n]/.test(item))) return props.value as string[]
})
const choices = computed(() => {
  if (props.field.type === 'boolean') return [
    { value: 'true', label: t('是', 'Yes') },
    { value: 'false', label: t('否', 'No') },
  ]
  const items = [...props.field.choices ?? []]
  if (typeof props.value === 'string' && !items.includes(props.value)) items.unshift(props.value)
  return items.map(value => ({ value, label: value || t('空字符串', 'Empty string') }))
})
const simple = computed(() => {
  if (props.value === undefined) return true
  if (props.field.type === 'boolean' || props.field.type === 'number') return typeof props.value === props.field.type
  return typeof props.value === 'string' && !/[\r\n]/.test(props.value)
})
function select(index: number) {
  const v = choices.value[index - 1]?.value
  emit('change', v === undefined ? undefined : props.field.type === 'boolean' ? v === 'true' : v)
}
</script>

<template>
  <div class="field dns-field" :class="{ wide: field.type === 'list' || field.type === 'map' }" :id="`dns-${field.key}`" tabindex="-1">
    <div class="legend">
      <div>
        <strong>{{ field.label }}</strong>
        <div class="mono muted">{{ field.key }}</div>
      </div>
      <button class="ghost" v-if="value !== undefined && !['choice','boolean'].includes(field.type)" :aria-label="`${t('移除字段','Unset field')} ${field.label}`" @click="emit('change')">{{ t('移除字段', 'Unset') }}</button>
    </div>
    <p v-if="field.type === 'list' && field.hint" class="muted">{{ field.hint }}</p>
    <Entries v-if="field.type === 'list' && entries" :label="field.label" :id="field.key" :items="entries" @update="emit('change', $event)" />
    <Mappings v-else-if="field.type === 'map' && (value === undefined || value instanceof Map)" :data="value ?? new Map()" :label="field.label" :id="field.key" @update="emit('change', $event)" @yaml="emit('yaml')" />
    <select v-else-if="simple && ['choice','boolean'].includes(field.type)" :aria-label="field.label" :value="value === undefined ? 0 : choices.findIndex(o => o.value === String(value)) + 1" @change="select(($event.target as HTMLSelectElement).selectedIndex)">
      <option :value="0">{{ t('未指定', 'Unspecified') }}</option>
      <option v-for="(item, index) in choices" :key="item.value" :value="index + 1">{{ item.label }}</option>
    </select>
    <input v-else-if="simple && field.type === 'number'" type="number" min="1" step="1" :value="value" :aria-label="field.label" :placeholder="t('未指定', 'Unspecified')" @input="emit('change', ($event.target as HTMLInputElement).value ? Number(($event.target as HTMLInputElement).value) : undefined)" />
    <input v-else-if="simple && field.type === 'text'" type="text" :value="value" :aria-label="field.label" :placeholder="field.hint ?? t('未指定', 'Unspecified')" autocomplete="off" spellcheck="false" @input="emit('change', ($event.target as HTMLInputElement).value)" />
    <button v-else @click="emit('yaml')">{{ t('特殊类型，前往 YAML 编辑', 'Edit this type in YAML') }}</button>
  </div>
</template>

<style scoped>
.dns-field { gap:8px; min-width:0; scroll-margin-top:6rem }
.legend { display:flex; flex-wrap:wrap; align-items:center; justify-content:space-between; min-height:44px; gap:4px; overflow-wrap:anywhere }
.wide { grid-column:1 / -1; border-top:1px solid var(--line); padding-block:12px; gap:12px }
.wide strong { font-size:1.125rem; font-weight:500 }
p { margin:0 }
</style>
