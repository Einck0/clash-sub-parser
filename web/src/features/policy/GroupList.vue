<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '@/api/client'
import { t } from '@/locale'
import { MultiSelect, Notice, Overlay, PageHeader, Pager, Toolbar } from '@/ui'
import { useRead } from '../probes/reads'
import { values } from '../nodes/inventory'
import { useListQuery } from '../nodes/listQuery'
import { base, groups, groupTypes, problem, sourceName, typeName, type Group } from './model'
import ValidationPanel from './ValidationPanel.vue'

const router = useRouter()
const {data,busy,error,refresh} = useRead(groups)
const search = ref('')
const types = ref<string[]>([])
const inherit = ref('')
const checking = ref(false)
const topology = ref<Group>()
const removing = ref<Group>()
const saving = ref(false)
const failure = ref('')
const names = computed(() => new Map(data.value?.map(row => [row.id,row.name])))
const incoming = computed(() => data.value?.filter(group => group.sources.some(s => s.target_group_id === topology.value?.id)))
const outgoing = computed(() => topology.value?.sources.filter(s => s.target_group_id))
const filtered = computed(() => data.value?.filter(group =>
  (!types.value.length || types.value.includes(group.group_type)) &&
  (!inherit.value || String(group.inherit_global_filter) === inherit.value) &&
  `${group.name} ${group.group_type}`.toLowerCase().includes(search.value.trim().toLowerCase())) ?? [])
const {page,size,clampTo} = useListQuery({
  read(query) {
    search.value = values(query.search)[0] || ''
    types.value = values(query.type)
    inherit.value = values(query.inherit)[0] || ''
    if (!saving.value) removing.value = undefined
  },
  filters: () => ({search:search.value || undefined,type:types.value,inherit:inherit.value || undefined}),
})
const rows = computed(() => filtered.value.slice((page.value-1)*size.value,page.value*size.value))
clampTo(() => data.value && filtered.value.length)
function open(id:string) { void router.push({name:'policy-detail',params:{id}}) }
async function remove() {
  if (!removing.value || saving.value) return
  saving.value = true
  failure.value = ''
  try {
    await api.delete(`${base}/groups/${encodeURIComponent(removing.value.id)}`)
    removing.value = undefined
    await refresh()
  } catch (cause) { failure.value = problem(cause) }
  finally { saving.value = false }
}
</script>
<template>
  <PageHeader :title="t('策略组','Policies')" :description="t('检查节点如何进入组，再核对组间引用。','Trace membership and inspect group references.')">
    <button @click="open('global')">{{ t('全局条件','Global conditions') }}</button>
    <button class="primary" @click="open('new')">{{ t('新建组','New group') }}</button>
  </PageHeader>
  <Toolbar :count="Number(!!inherit)">
    <input v-model="search" type="search" :placeholder="t('搜索策略组','Search groups')" :aria-label="t('搜索策略组','Search groups')">
    <MultiSelect v-model="types" :label="t('类型','Type')" :options="groupTypes.map(value => ({value,label:typeName(value)}))" />
    <button @click="checking = true">{{ t('检查拓扑与规则','Check graph and rules') }}</button>
    <button :disabled="busy || saving" @click="refresh">{{ t('刷新','Refresh') }}</button>
    <template #filters><label class="field">{{ t('继承全局条件','Inherit global conditions') }}<select v-model="inherit"><option value="">{{ t('全部','All') }}</option><option value="true">{{ t('是','Yes') }}</option><option value="false">{{ t('否','No') }}</option></select></label></template>
  </Toolbar>
  <Notice v-if="error" tone="error" @retry="refresh">{{ error }}</Notice>
  <p v-if="busy" role="status">{{ data ? t('刷新中…','Refreshing…') : t('读取中…','Loading…') }}</p>
  <section v-if="data" class="csp-list groups">
    <div class="csp-head">
      <h2>{{ t('匹配组','Matching groups') }} <span class="muted">{{ filtered.length }} / {{ data.length }}</span></h2>
      <button v-if="search || types.length || inherit" class="ghost" @click="search = ''; types = []; inherit = ''">{{ t('清除筛选','Clear filters') }}</button>
    </div>
    <article v-for="group in rows" :key="group.id" :data-anchor="group.id" :class="{'is-current': topology?.id === group.id}">
      <div>
        <router-link :to="{name:'policy-action',params:{id:group.id,action:'edit'}}">{{ group.name }}</router-link>
        <p class="muted">{{ typeName(group.group_type) }} · {{ group.inherit_global_filter ? t('继承全局','Inherits global') : t('独立条件','Independent') }}</p>
      </div>
      <div class="stats">
        <div><strong>{{ group.sources.length }}</strong> {{ t('条来源','sources') }}</div>
        <div><strong>{{ group.sources.filter(s => s.target_group_id).length }}</strong> {{ t('组间连接','group links') }}</div>
      </div>
      <div class="row">
        <button :aria-expanded="topology?.id === group.id" @click="topology = group">{{ t('拓扑','Topology') }}</button>
        <button @click="open(group.id)">{{ t('编辑与预览','Edit & preview') }}</button>
        <button class="ghost" :disabled="busy || saving || !!error" @click="removing = group; failure = ''">{{ t('删除','Delete') }}</button>
      </div>
    </article>
    <Notice v-if="!filtered.length">{{ data.length ? t('没有匹配的策略组。','No groups match.') : t('尚无策略组。','No groups yet.') }}</Notice>
  </section>
  <Pager v-if="data" v-model:page="page" :page-size="size" :total="filtered.length" />
  <ValidationPanel v-if="checking" @close="checking = false" />
  <Overlay :open="!!topology" :title="topology?.name || t('拓扑','Topology')" @close="topology = undefined">
    <div class="stack">
      <h2>{{ t('引用此组','Referenced by') }} · {{ incoming?.length }}</h2>
      <button v-for="parent in incoming" :key="parent.id" @click="open(parent.id)">{{ parent.name }}</button>
      <h2>{{ t('按来源顺序连接','Connections in source order') }} · {{ outgoing?.length }}</h2>
      <button v-for="(source,i) in outgoing" :key="i" :disabled="!names.has(source.target_group_id!)" @click="open(source.target_group_id!)">{{ source.operation === 'add' ? t('增加','Add') : t('排除','Remove') }} · {{ sourceName(source.kind) }} · {{ names.get(source.target_group_id!) || t('目标不存在','Missing target') }}</button>
    </div>
  </Overlay>
  <Overlay kind="dialog" :open="!!removing" :busy="saving" :title="t('删除策略组？','Delete group?')" @close="removing = undefined">
    <p>{{ removing?.name }}</p><p>{{ t('其他组或规则仍引用它时，需先解除引用。','Remove references from groups and rules first.') }}</p>
    <Notice v-if="failure" tone="error">{{ failure }}</Notice>
    <template #footer><button :disabled="saving" @click="removing = undefined">{{ t('取消','Cancel') }}</button><button class="danger" :disabled="saving" @click="remove">{{ t('删除组','Delete group') }}</button></template>
  </Overlay>
</template>
<style scoped>
.groups { container-type:inline-size; font-variant-numeric:tabular-nums }
.csp-head { padding:12px 16px }
h2 span { margin-inline-start:8px; font-size:.875rem; font-weight:500 }
article { display:grid; grid-template-columns:minmax(0, 2fr) minmax(0,1fr) auto; align-items:center; gap:16px; padding:12px 16px; border-top:1px solid var(--line); overflow-wrap:anywhere }
article:hover { background:var(--hover) }
article a { font-size:1rem; font-weight:650 }
.stats { color:var(--muted); display:flex; flex-wrap:wrap; gap:4px 16px }
.stats strong { color:var(--text) }
article p { margin:4px 0 0 }
@container (max-width:48rem) { article { grid-template-columns:minmax(0, 2fr) minmax(0,1fr); gap:8px } article .row { grid-column:1/-1 } }
@container (max-width:28rem) { article { grid-template-columns:minmax(0,1fr); padding:12px } }
</style>
