<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { api } from '@/api/client'
import { confirmDiscard, useDraft } from '@/draft'
import { t } from '@/locale'
import { Notice, Overlay } from '@/ui'
import { base, problem } from '../policy/model'
import { categories as readCategories, categoryOf, reordered, type Category, type Rule } from './model'

const props = defineProps<{categories:Category[]; rules:Rule[]; locked:boolean}>()
const emit = defineEmits<{reload:[]}>()
const name = ref('')
const editing = ref<Category>()
const deleting = ref<Category>()
const busy = ref(false)
const error = ref('')
const dirty = computed(() => name.value !== (editing.value?.name ?? ''))
const counts = computed(() => {
  const totals = new Map<string,number>()
  for (const rule of props.rules) {
    const key = categoryOf(rule,props.categories)
    totals.set(key,(totals.get(key) ?? 0)+1)
  }
  return totals
})
useDraft(() => dirty.value || busy.value)
const controller = new AbortController()
onBeforeUnmount(() => controller.abort())
const path = `${base}/categories`
function edit(cat?:Category) {
  if (dirty.value && !confirmDiscard()) return
  name.value = cat?.name || ''
  editing.value = cat
  error.value = ''
}
async function submit(action:'save'|'move'|'remove', order?:string[]) {
  if (busy.value || props.locked) return
  busy.value = true
  error.value = ''
  try {
    const current = await readCategories(controller.signal)
    if (controller.signal.aborted) return
    if (JSON.stringify(current) !== JSON.stringify(props.categories)) {
      error.value = t('分类已变化，未提交。请核对后重新载入。','Categories changed. Review and reload before submitting.')
      return
    }
    const cat = editing.value
    if (action === 'move') await api.put(`${path}/reorder`,{order})
    else if (action === 'remove' && deleting.value) await api.delete(`${path}/${encodeURIComponent(deleting.value.id)}`)
    else if (action === 'save') {
      const body = {name:name.value.trim(),sort_order:cat?.sort_order ?? current.reduce((max,row) => Math.max(max,row.sort_order+1),0)}
      if (cat) await api.put(`${path}/${encodeURIComponent(cat.id)}`,body)
      else await api.post(path,body)
    }
    deleting.value = editing.value = undefined
    name.value = ''
    emit('reload')
  } catch (cause) { error.value = problem(cause) }
  finally { busy.value = false }
}
</script>
<template>
  <div class="stack">
    <Notice v-if="error && !deleting" tone="error">{{ error }}</Notice>
    <form class="row csp-panel" @submit.prevent="submit('save')">
      <label class="field">{{ editing ? t('修改名称','Rename category') : t('新分类','New category') }}<input v-model="name" required :disabled="busy || locked"></label>
      <button class="primary" :disabled="!dirty || !name.trim() || busy || locked">{{ t('保存分类','Save category') }}</button>
      <button v-if="editing || dirty" type="button" :disabled="busy" @click="edit()">{{ t('取消','Cancel') }}</button>
    </form>
    <section class="csp-list">
    <div class="csp-head">
      <h2>{{ t('分类顺序','Category order') }}</h2>
      <span class="muted">{{ t('分类顺序优先于分类内的规则顺序。','Category order takes precedence over rule position.') }}</span>
    </div>
    <Notice v-if="!categories.length">{{ t('暂无分类。','No categories yet.') }}</Notice>
    <TransitionGroup :css="false" move-class="category-move">
    <article v-for="(cat,i) in categories" :key="cat.id" class="row" :class="{'is-current':editing?.id === cat.id}">
      <span class="index">#{{ i+1 }}</span>
      <strong>{{ cat.name }} <span v-if="editing?.id===cat.id">· {{ t('编辑中','Editing') }}</span></strong>
      <span class="muted">{{ t('关联规则','Rules') }} {{ counts.get(cat.id) ?? 0 }}</span>
      <div class="row">
      <button :disabled="!i || locked || busy || dirty" @click="submit('move',reordered(categories,cat.id,-1))">{{ t('上移','Up') }}</button>
      <button :disabled="i === categories.length-1 || locked || busy || dirty" @click="submit('move',reordered(categories,cat.id,1))">{{ t('下移','Down') }}</button>
      <button :disabled="locked || busy" @click="edit(cat)">{{ t('重命名','Rename') }}</button>
      <button class="ghost" :disabled="locked || busy || dirty" @click="deleting = cat; error = ''">{{ t('删除','Delete') }}</button>
      </div>
    </article>
    </TransitionGroup>
    </section>
    <Overlay :open="!!deleting" :title="t('删除分类？','Delete category?')" kind="dialog" :busy="busy" @close="deleting = undefined; error = ''">
      <p v-if="deleting">{{ deleting.name }} · {{ t('关联规则','Associated rules') }} {{ counts.get(deleting.id) ?? 0 }}</p>
      <Notice tone="warning">{{ t('删除分类可能影响关联规则的匹配顺序。','Deleting a category can change rule precedence.') }}</Notice>
      <Notice v-if="error" tone="error">{{ error }}</Notice>
      <template #footer><button :disabled="busy" @click="deleting = undefined; error = ''">{{ t('取消','Cancel') }}</button><button class="danger" :disabled="busy || locked" @click="submit('remove')">{{ t('删除分类','Delete category') }}</button></template>
    </Overlay>
  </div>
</template>
<style scoped>
article,.csp-head { padding:12px 16px; font-variant-numeric:tabular-nums }
article { border-top:1px solid var(--line) }
.index { color:var(--accent); font-weight:650 }
@media (prefers-reduced-motion:no-preference) {
  .category-move { transition:transform var(--motion-enter) var(--ease-out) }
}
form label { flex:1 1 16rem }
strong { flex:1 1 12rem; overflow-wrap:anywhere }
form { align-items:flex-end }
</style>
