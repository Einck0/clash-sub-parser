<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { t } from '@/locale'
import { api } from '@/api/client'
import { LongText, Notice, Pager, type Option } from '@/ui'
import { builtins, cleanConditions, kinds, sourceName, type Group, type Source } from './model'
import Candidates from './Candidates.vue'
import Conditions from './Conditions.vue'

const sources = defineModel<Source[]>({required:true})
const props = defineProps<{groups: Group[]; groupId:string; subscriptions:Option[]; busy:boolean}>()
const names = ref(new Map<string,string>())
const kind = ref<Source['kind']>('manual_node')
const current = ref<number>()
const candidate = ref<number>()
const page = ref(1)
const size = 20
const start = computed(() => (page.value-1)*size)
const targets = computed(() => new Map(props.groups.filter(g => g.id !== props.groupId).map(g => [g.id,g.name])))
const visible = computed(() => sources.value.slice(start.value,start.value+size))
const explicit = computed(() => visible.value.map(row => row.node_logical_id).filter((id):id is string => !!id))
watch(explicit, async (ids,_,cleanup) => {
  const request = new AbortController()
  cleanup(() => request.abort())
  for (const id of new Set(ids)) {
    if (names.value.has(id)) continue
    try {
      const {node} = await api.get<{node:{display_name:string}}>(`/api/v1/nodes/${encodeURIComponent(id)}`,{signal:request.signal})
      if (request.signal.aborted) return
      names.value.set(id,node.display_name)
    } catch { if (request.signal.aborted) return }
  }
},{immediate:true})
const draftKeys = new WeakMap<Source, symbol>()
function sourceKey(row:Source) {
  if (row.id) return row.id
  let key = draftKeys.get(row)
  if (!key) {
    key = Symbol()
    draftKeys.set(row,key)
  }
  return key
}
function focus(index:number) {
  page.value = Math.floor(Math.max(index,0)/size)+1
  current.value = index
}
function add() {
  if (kind.value === 'manual_node') { candidate.value = -1; return }
  const row:Source = {kind:kind.value,operation:'add'}
  if (row.kind === 'typed_builtin') row.builtin_name = 'DIRECT'
  if (row.kind === 'filter') row.filter_spec = {conditions:[]}
  sources.value.push(row)
  focus(sources.value.length-1)
}
function apply(rows:Source[], labels:Map<string,string>) {
  for (const [id,name] of labels) names.value.set(id,name)
  const index = candidate.value
  if (index === -1) {
    const first = sources.value.length
    sources.value = sources.value.concat(rows)
    focus(first)
  } else if (index !== undefined) sources.value[index].node_logical_id = rows[0].node_logical_id
  candidate.value = undefined
}
function move(index:number, to:number) {
  if (!Number.isInteger(to) || to < 0 || to >= sources.value.length) return
  const [item] = sources.value.splice(index,1)
  sources.value.splice(to,0,item)
  focus(to)
}
function remove(index:number) {
  sources.value.splice(index,1)
  current.value = undefined
  if (page.value > 1 && start.value >= sources.value.length) page.value--
}
function summary(row:Source) {
  if (row.node_logical_id) return names.value.get(row.node_logical_id) || t('节点名称不可用','Node name unavailable')
  if (row.target_group_id) return targets.value.get(row.target_group_id) || t('目标不存在','Missing target')
  if (row.kind === 'filter') return (row.filter_spec?.conditions ?? []).map(c => c.field).join(' · ') || t('全部候选','All candidates')
  return row.pattern || row.builtin_name || t('未设置','Not set')
}
function supportsConditions(row:Source) {
  return row.kind === 'filter' || (row.operation === 'add' && ['manual_node','group_nodes','group_ref'].includes(row.kind))
}
</script>
<template>
  <section class="csp-list sources">
    <div class="stack intro">
      <div class="csp-head">
        <h2>{{ t('成员来源','Member sources') }} · {{ sources.length }}</h2>
        <div class="row">
          <select v-model="kind" :aria-label="t('来源类型','Source type')"><option v-for="value in kinds" :key="value" :value="value">{{ sourceName(value) }}</option></select>
          <button type="button" @click="add">{{ kind === 'manual_node' ? t('选择节点','Choose nodes') : t('追加来源','Append source') }}</button>
        </div>
      </div>
      <p class="muted">{{ t('按顺序增加或排除，后续可重新加入。组条件是一条独立来源，不会改写其他来源。','Sources add or remove members in order. Later sources can add them back. A group condition acts as its own source.') }}</p>
    </div>
    <TransitionGroup v-if="sources.length" :css="false" move-class="source-move">
      <article v-for="(row,i) in visible" :key="sourceKey(row)" class="entry" :class="{'is-current': current === start+i}">
        <div class="head">
          <button type="button" class="ghost" :aria-expanded="current === start+i" @click="current = current === start+i ? undefined : start+i">
            <span class="mono">{{ start+i+1 }}</span> {{ row.operation === 'add' ? t('增加','Add') : t('排除','Remove') }} · {{ sourceName(row.kind) }}
          </button>
          <LongText :text="summary(row)" />
          <button type="button" @click="current = current === start+i ? undefined : start+i">{{ current === start+i ? t('收起','Close') : t('编辑','Edit') }}</button>
        </div>
        <div v-if="current === start+i" class="stack edit csp-changed">
          <div class="row">
            <label class="field">{{ t('操作','Operation') }}<select v-model="row.operation"><option value="add">{{ t('增加','Add') }}</option><option value="remove">{{ t('排除','Remove') }}</option></select></label>
            <label v-if="row.kind === 'group_ref' || row.kind === 'group_nodes'" class="field">{{ t('目标组','Target group') }}
              <select v-model="row.target_group_id" required>
                <option v-if="!row.target_group_id || !targets.has(row.target_group_id)" :value="row.target_group_id" disabled>{{ row.target_group_id ? t('目标已失效','Target unavailable') : t('选择策略组','Choose a group') }}</option>
                <option v-for="[id,name] in targets" :key="id" :value="id">{{ name }}</option>
              </select>
            </label>
            <label v-if="row.kind === 'typed_builtin'" class="field">{{ t('内置动作','Built-in') }}<select v-model="row.builtin_name"><option v-for="name in builtins" :key="name">{{ name }}</option></select></label>
            <button v-if="row.kind === 'manual_node'" type="button" @click="candidate = start+i">{{ t('替换节点','Replace node') }}</button>
          </div>
          <LongText v-if="row.node_logical_id" :text="row.node_logical_id" :label="t('逻辑 ID','Logical ID')" />
          <p v-if="row.kind === 'group_ref'" class="muted">{{ t('保留组本身。来源条件仅影响展开的节点证据，不修改子组。','Keeps the group reference. Conditions constrain expanded nodes, not the child group.') }}</p>
          <p v-if="row.kind === 'group_nodes' && row.operation === 'remove'" class="muted">{{ t('仅排除当前直属成员中的重合节点，不移除组引用。','Only overlapping direct nodes are removed. Group references are kept.') }}</p>
          <label v-if="row.kind === 'regex' || (row.kind === 'group_nodes' && row.operation === 'add')" class="field">{{ row.kind === 'regex' ? t('名称正则','Name regex') : t('展开后名称正则（可选）','Name regex after expansion (optional)') }}<input v-model="row.pattern" :required="row.kind === 'regex'"></label>
          <template v-if="supportsConditions(row)">
            <h3>{{ row.kind === 'filter' ? t('组条件','Group condition') : t('此来源的条件','Source conditions') }}</h3>
            <Conditions v-if="row.filter_spec" v-model="row.filter_spec.conditions" :subscriptions="subscriptions" />
            <button v-else type="button" @click="row.filter_spec = {conditions:[]}">{{ t('限制此来源','Limit this source') }}</button>
            <Notice v-if="row.kind === 'filter' && !cleanConditions(row.filter_spec?.conditions ?? []).length" tone="warning">{{ t('无条件将匹配全部候选节点。','No conditions matches every candidate.') }}</Notice>
          </template>
          <Notice v-else-if="row.filter_spec?.conditions?.length || (row.kind === 'group_nodes' && row.pattern)" tone="warning">{{ t('当前操作不应用附加条件，将保留原值。','Extra conditions are retained but inactive for this operation.') }}</Notice>
          <div class="row">
            <button type="button" :disabled="start+i === 0" @click="move(start+i,start+i-1)">{{ t('上移','Move up') }}</button>
            <button type="button" :disabled="start+i === sources.length-1" @click="move(start+i,start+i+1)">{{ t('下移','Move down') }}</button>
            <label class="row">{{ t('移至','Move to') }}<input class="position" type="number" min="1" :max="sources.length" :value="start+i+1" @change="move(start+i,($event.target as HTMLInputElement).valueAsNumber-1)"></label>
            <button type="button" class="danger" @click="remove(start+i)">{{ t('删除此来源','Delete source') }}</button>
          </div>
        </div>
      </article>
    </TransitionGroup>
    <Notice v-else>{{ t('尚无来源。可保留空组，导出前请检查兜底行为。','No sources yet. Check fallback behavior before exporting an empty group.') }}</Notice>
    <Pager v-if="sources.length > size" v-model:page="page" :total="sources.length" :page-size="size" :disabled="busy" />
    <Candidates v-if="candidate !== undefined" :replace="candidate >= 0" @close="candidate = undefined" @apply="apply" />
  </section>
</template>
<style scoped>
.intro { padding:16px; gap:8px }
.sources { container-type:inline-size }
.entry { border-top:1px solid var(--line); padding-inline:16px; overflow-wrap:anywhere }
.head { display:grid; grid-template-columns:auto minmax(0,1fr) auto; align-items:center; gap:8px; padding:8px 0 }
.edit { padding-block:8px 16px }
@media (prefers-reduced-motion:no-preference) {
  .source-move { transition:transform var(--motion-enter) var(--ease-out) }
}
.position { width:6rem }
select { width:auto; max-width:100% }
@container (max-width:36rem) {
  .entry { padding-inline:12px }
  .head { grid-template-columns:minmax(0,1fr) auto }
  .head>:nth-child(2) { grid-row:2; grid-column:1/-1 }
}
</style>
