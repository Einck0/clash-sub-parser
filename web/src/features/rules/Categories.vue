<script setup lang="ts">
import { computed, ref } from 'vue'
import { api } from '@/api/client'
import { confirmDiscard, useDraft } from '@/draft'
import { t } from '@/locale'
import { Notice, Overlay } from '@/ui'
import { base } from '../policy/model'
import { categoryOf, reordered, type Category } from './model'
import type { Workspace, Write } from './workspace'

const props = defineProps<{book:Workspace; locked:boolean; saving:boolean; write:Write}>()
const name = ref('')
const editing = ref<Category>()
const deleting = ref<Category>()
const notice = ref('')
const dirty = computed(() => name.value !== (editing.value?.name ?? ''))
const counts = computed(() => {
  const totals = new Map<string,number>()
  for (const rule of props.book.items) {
    const key = categoryOf(rule,props.book.cats)
    totals.set(key,(totals.get(key) ?? 0)+1)
  }
  return totals
})
useDraft(() => dirty.value)
const path = `${base}/categories`
function edit(cat?:Category) {
  if (dirty.value && !confirmDiscard()) return
  name.value = cat?.name || ''
  editing.value = cat
}
function submit(action:'save'|'move'|'remove', order?:string[]) {
  if (props.locked) return
  const cat = editing.value
  const removed = deleting.value
  void props.write(options => {
    if (action === 'move') return api.put(`${path}/reorder`,{order},options)
    if (action === 'remove' && removed) return api.delete(`${path}/${encodeURIComponent(removed.id)}`,options)
    const body = {name:name.value.trim(),...(!cat ? {sort_order:props.book.cats.reduce((max,row) => Math.max(max,row.sort_order+1),0)} : {})}
    return cat ? api.put(`${path}/${encodeURIComponent(cat.id)}`,body,options) : api.post(path,body,options)
  }, () => {
    deleting.value = editing.value = undefined
    name.value = ''
    notice.value = t('分类已保存并核对。','Category saved and verified.')
  })
}
</script>
<template>
  <div class="stack">
    <slot v-if="!deleting" />
    <Notice v-if="notice" tone="success">{{ notice }}</Notice>
    <form class="row csp-panel" @submit.prevent="submit('save')">
      <label class="field">{{ editing ? t('修改名称','Rename category') : t('新分类','New category') }}<input v-model="name" required :disabled="locked"></label>
      <button class="primary" :disabled="!dirty || !name.trim() || locked">{{ t('保存分类','Save category') }}</button>
      <button v-if="editing || dirty" type="button" :disabled="locked" @click="edit()">{{ t('取消','Cancel') }}</button>
    </form>
    <section class="csp-list">
      <div class="csp-head"><h2>{{ t('分类顺序','Category order') }}</h2><span class="muted">{{ t('上方分类先匹配；调整会同时移动分类内所有规则。','Earlier categories match first. Moving a category moves all its rules.') }}</span></div>
      <Notice v-if="!book.cats.length">{{ t('暂无分类。','No categories yet.') }}</Notice>
      <article v-for="(cat,i) in book.cats" :key="cat.id" class="row" :class="{'is-current':editing?.id === cat.id}">
        <span class="index">#{{ i+1 }}</span><strong>{{ cat.name }}</strong><span class="muted">{{ t('规则','Rules') }} {{ counts.get(cat.id) ?? 0 }}</span>
        <div class="row">
          <button :disabled="!i || locked || dirty" @click="submit('move',reordered(book.cats,cat.id,-1))">{{ t('上移','Up') }}</button>
          <button :disabled="i === book.cats.length-1 || locked || dirty" @click="submit('move',reordered(book.cats,cat.id,1))">{{ t('下移','Down') }}</button>
          <button :disabled="locked" @click="edit(cat)">{{ t('重命名','Rename') }}</button>
          <button class="ghost" :disabled="locked || dirty" @click="deleting = cat">{{ t('删除','Delete') }}</button>
        </div>
      </article>
    </section>
    <Overlay :open="!!deleting" :title="t('删除分类？','Delete category?')" kind="dialog" :busy="saving" @close="deleting = undefined">
      <p v-if="deleting">{{ deleting.name }} · {{ t('关联规则','Associated rules') }} {{ counts.get(deleting.id) ?? 0 }}</p>
      <Notice tone="warning">{{ t('规则不会删除，将变为未分类，匹配顺序可能改变。新建同名分类不会把这些规则自动归回。','Rules are kept as uncategorized and their precedence may change. Recreating this category name will not reassociate them.') }}</Notice>
      <slot />
      <template #footer><button :disabled="saving" @click="deleting = undefined">{{ t('取消','Cancel') }}</button><button class="danger" :disabled="locked" @click="submit('remove')">{{ t('删除分类','Delete category') }}</button></template>
    </Overlay>
  </div>
</template>
<style scoped>
article,.csp-head { padding:12px 16px; font-variant-numeric:tabular-nums }
article { border-top:1px solid var(--line) }
.index { color:var(--accent); font-weight:650 }
form label { flex:1 1 16rem }
strong { flex:1 1 12rem; overflow-wrap:anywhere }
form { align-items:flex-end }
</style>
