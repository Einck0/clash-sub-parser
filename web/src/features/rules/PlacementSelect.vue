<script setup lang="ts">
import { computed, ref } from 'vue'
import { t } from '@/locale'
import { categoryOf, type Placement, type Rule } from './model'
import type { Workspace } from './workspace'
const props = defineProps<{book:Workspace; category:string; current?:string; modelValue?:Placement; disabled?:boolean; keep?:boolean}>()
const emit = defineEmits<{'update:modelValue':[value:Placement|undefined]}>()
const search = ref('')
const candidates = computed(() => props.book.items.filter(row => row.id !== props.current && categoryOf(row,props.book.cats) === props.category))
const reference = computed(() => props.modelValue && props.modelValue.kind !== 'end' ? props.modelValue.reference_id : '')
const visible = computed(() => candidates.value.filter(row => row.id === reference.value || `${row.name || ''} ${row.expression}`.toLowerCase().includes(search.value.trim().toLowerCase())))
function choose(kind:string) {
  if (kind === 'keep') emit('update:modelValue',undefined)
  else if (kind === 'end') emit('update:modelValue',{kind:'end'})
  else if (kind === 'before' || kind === 'after') emit('update:modelValue',{kind,reference_id:reference.value})
}
function selectReference(id:string) {
  if (props.modelValue && props.modelValue.kind !== 'end') emit('update:modelValue',{kind:props.modelValue.kind,reference_id:id})
}
const neighbors = computed(() => props.book.items.filter(row => row.id !== props.current))
const index = computed(() => {
  const selected = props.modelValue
  if (!selected) return props.book.items.findIndex(row => row.id === props.current)
  if (selected.kind !== 'end') {
    const i = neighbors.value.findIndex(row => row.id === selected.reference_id && categoryOf(row,props.book.cats) === props.category)
    return i < 0 ? -1 : i + Number(selected.kind === 'after')
  }
  let last = -1
  neighbors.value.forEach((row,i) => { if (categoryOf(row,props.book.cats) === props.category) last = i })
  if (last >= 0) return last + 1
  // Empty categories append to their weight bucket, exactly like server placement.
  const weight = (category:string) => props.book.cats.find(cat => cat.id === category)?.sort_order ?? 999999
  const at = neighbors.value.findIndex(row => weight(categoryOf(row,props.book.cats)) > weight(props.category))
  return at < 0 ? neighbors.value.length : at
})
const ordinals = computed(() => new Map(props.book.items.map((row,i) => [row.id,i+1])))
function title(row:Rule) { return `#${ordinals.value.get(row.id)} ${row.name ? row.name+' · ' : ''}${row.expression}` }
</script>
<template>
  <div class="stack placement">
    <label class="field">{{ t('分类内位置','Within category') }}
      <select :value="modelValue?.kind || 'keep'" :disabled="disabled" @change="choose(($event.target as HTMLSelectElement).value)">
        <option v-if="keep" value="keep">{{ t('保持当前位置','Keep current position') }}</option>
        <option value="end">{{ t('分类末尾','End of category') }}</option>
        <option value="before" :disabled="!candidates.length">{{ t('移到指定规则之前','Before a rule') }}</option>
        <option value="after" :disabled="!candidates.length">{{ t('移到指定规则之后','After a rule') }}</option>
      </select>
    </label>
    <template v-if="modelValue && modelValue.kind !== 'end'">
      <input v-model="search" :disabled="disabled" type="search" autocomplete="off" :aria-label="t('查找参照规则','Find reference rule')" :placeholder="t('按名称或匹配内容查找','Find by name or match')">
      <label class="field">{{ t('参照规则（含筛选隐藏项）','Reference rule (including filtered rows)') }}
        <select :value="reference" required :disabled="disabled" @change="selectReference(($event.target as HTMLSelectElement).value)">
          <option value="" disabled>{{ t('请选择参照规则','Choose a reference rule') }}</option>
          <option v-for="row in visible" :key="row.id" :value="row.id">{{ title(row) }}</option>
        </select>
      </label>
    </template>
    <p v-if="index < 0" class="muted">{{ t('请选择同分类的有效参照规则。','Select a valid reference in this category.') }}</p>
    <div v-else class="neighbors" aria-live="polite">
      <p>{{ t('上一条','Previous') }} · {{ neighbors[index-1] ? title(neighbors[index-1]) : t('全部规则开头','Start of rulebook') }}</p>
      <p>{{ t('下一条','Next') }} · {{ neighbors[index] ? title(neighbors[index]) : t('全部规则末尾','End of rulebook') }}</p>
    </div>
  </div>
</template>
<style scoped>
.placement { gap:10px }
.neighbors { color:var(--muted); overflow-wrap:anywhere; font-size:.875rem; border-inline-start:2px solid var(--line); padding-inline-start:12px }
</style>
