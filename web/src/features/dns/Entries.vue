<script setup lang="ts">
import { nextTick, ref } from 'vue'
import { t } from '@/locale'
import OrderActions from './OrderActions.vue'

const props = defineProps<{ label: string; id: string; items: string[] }>()
const emit = defineEmits<{ update: [values: string[]] }>()
function replace(index: number, ...lines: string[]) {
  const next = props.items.slice()
  next.splice(index, 1, ...lines)
  emit('update', next)
}
const position = ref(1)
function focus(index: number) {
  position.value = index + 1
  nextTick(() => document.getElementById(`${props.id}-${index}`)?.focus())
}
function move(index: number, to: number) {
  const next = props.items.slice()
  next.splice(to, 0, ...next.splice(index, 1))
  emit('update', next)
  focus(to)
}
function paste(event: ClipboardEvent, index: number) {
  const text = event.clipboardData?.getData('text/plain')
  if (!text || !/[\n\r]/.test(text)) return
  event.preventDefault()
  const lines = text.split(/[\r\n]+/).map(v => v.trim()).filter(Boolean)
  if (!lines.length) return
  if (props.items[index]) lines.unshift(props.items[index])
  replace(index, ...lines)
  focus(index + lines.length - 1)
}
</script>

<template>
  <div class="entries">
    <div v-if="items.length > 3" class="row location">
      <label class="row">{{ t('条目编号', 'Entry number') }}
        <input v-model.number="position" type="number" min="1" :max="items.length" step="1" :aria-label="`${label} ${t('编号','number')}`" />
        / {{ items.length }}
      </label>
      <button :disabled="!Number.isInteger(position) || position < 1 || position > items.length" @click="focus(position - 1)">{{ t('定位', 'Locate') }}</button>
    </div>
    <div v-for="(item, i) in items" :key="i" class="entry">
      <label>
        <span class="mono muted">{{ i + 1 }}</span>
        <input :id="`${id}-${i}`" :value="item" :aria-label="`${label} ${i + 1}`" :aria-invalid="!item.trim()" :title="item"
          autocomplete="off" autocapitalize="off" spellcheck="false" @paste="paste($event, i)"
          @input="replace(i, ($event.target as HTMLInputElement).value)" />
      </label>
      <OrderActions :index="i" :label="`${label} ${i + 1}`" :count="items.length" @move="move(i, $event)" @remove="replace(i)" />
      <span v-if="!item.trim()" class="problem">{{ t('填写此项或将它删除。', 'Fill in this item or remove it.') }}</span>
    </div>
    <div class="row">
      <button type="button" :aria-label="`${t('添加','Add')} ${label}`" @click="replace(items.length, ''); focus(items.length)">{{ t('添加一项', 'Add entry') }}</button>
      <span v-if="!items.length" class="muted">{{ t('暂无条目', 'No entries') }}</span>
    </div>
  </div>
</template>

<style scoped>
.entries { display:grid; gap:8px; min-width:0 }
.entry { display:flex; align-items:center; flex-wrap:wrap; gap:4px 8px; justify-content:end }
label { flex:1 1 14rem; display:flex; align-items:center; min-width:0; gap:8px }
input { min-width:0; width:100%; scroll-margin-block:6rem }
.location input { width:6rem }
.location label { flex:initial; flex-wrap:wrap }
.problem { flex-basis:100%; color:var(--danger) }
</style>
