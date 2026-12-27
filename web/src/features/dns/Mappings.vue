<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import { t } from '@/locale'
import type { Document, Value } from './document'
import Entries from './Entries.vue'
import OrderActions from './OrderActions.vue'

const props = defineProps<{ id: string; label: string; data: Document }>()
const emit = defineEmits<{ update: [map: Document]; yaml: [] }>()
const rows = computed(() => Array.from(props.data))
const duplicate = ref<number>()
function strings(value: Value): value is string[] {
  return Array.isArray(value) && value.every(item => typeof item === 'string' && !/[\r\n]/.test(item))
}
function change(i: number, value: Value) {
  emit('update', new Map(props.data).set(rows.value[i][0], value))
}
function focus(i: number) {
  nextTick(() => document.getElementById(`${props.id}-key-${i}`)?.focus())
}
function rename(i: number, el: HTMLInputElement) {
  duplicate.value = undefined
  const key = el.value
  const pairs = rows.value.slice()
  if (key === pairs[i][0]) return
  if (props.data.has(key)) {
    duplicate.value = i
    el.value = pairs[i][0]
    return
  }
  pairs[i] = [key, pairs[i][1]]
  emit('update', new Map(pairs))
}
function reorder(i: number, to?: number) {
  duplicate.value = undefined
  const pairs = rows.value.slice()
  const row = pairs.splice(i, 1)[0]
  if (to !== undefined) pairs.splice(to, 0, row)
  emit('update', new Map(pairs))
  focus(to ?? Math.min(i, pairs.length - 1))
}
function add() {
  if (!props.data.has('')) emit('update', new Map(props.data).set('', ''))
  focus(props.data.has('') ? rows.value.findIndex(([key]) => !key) : rows.value.length)
}
</script>

<template>
  <section v-for="([key, value], i) in rows" :key="i" class="mapping" :aria-label="`${label} ${i + 1}`">
    <div class="line">
      <label class="field">
        {{ t('域名或规则', 'Domain or rule') }} {{ i + 1 }}
        <input :id="`${id}-key-${i}`" :value="key" :title="key" :aria-invalid="!key.trim()" autocomplete="off" autocapitalize="off" spellcheck="false"
          @input="!($event as InputEvent).isComposing && rename(i, $event.target as HTMLInputElement)" @compositionend="rename(i, $event.target as HTMLInputElement)" />
      </label>
      <OrderActions :index="i" :count="rows.length" :label="`${label} ${i + 1}`" @move="reorder(i, $event)" @remove="reorder(i)" />
    </div>
    <span v-if="duplicate === i" role="alert">{{ t('键已存在，未替换原键。', 'Key already exists. The original key is unchanged.') }}</span>
    <span v-if="!key.trim()" role="alert">{{ t('请填写域名或规则。', 'Enter a domain or rule.') }}</span>
    <template v-if="typeof value === 'string' && !/[\r\n]/.test(value)">
      <div class="line">
        <label class="field">
          {{ t('单值', 'Single value') }} {{ i + 1 }}
          <input :value="value" :title="value" :aria-invalid="!value.trim()" autocomplete="off" autocapitalize="off" spellcheck="false" @input="change(i, ($event.target as HTMLInputElement).value)" />
        </label>
        <button @click="change(i, [value])">{{ t('转为列表', 'Use list') }}</button>
      </div>
    </template>
    <template v-else-if="strings(value)">
      <div class="row">
        {{ t('值列表', 'Value list') }} {{ i + 1 }}
        <button v-if="value.length === 1" class="ghost" @click="change(i, value[0])">{{ t('转为单值', 'Use single value') }}</button>
      </div>
      <Entries :items="value" :id="`${id}-${i}`" :label="`${label} ${i + 1}`" @update="change(i, $event)" />
    </template>
    <button v-else class="ghost" @click="emit('yaml')">{{ t('保留复杂值，前往 YAML 编辑', 'Edit this complex value in YAML') }}</button>
  </section>
  <div class="row">
    <button :aria-label="`${t('添加映射','Add mapping')} ${label}`" @click="add">{{ t('添加映射', 'Add mapping') }}</button>
    <span v-if="!data.size" class="muted">{{ t('暂无映射', 'No mappings') }}</span>
  </div>
</template>

<style scoped>
.mapping { display:grid; min-width:0; gap:12px; border-top:1px solid var(--line); padding-block:12px }
.line { display:flex; gap:8px; flex-wrap:wrap; align-items:flex-end }
.field { flex:1 1 14rem; min-width:0 }
[role='alert'] { color:var(--danger) }
</style>
