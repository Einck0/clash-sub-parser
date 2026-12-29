<script setup lang="ts">
import { computed, nextTick, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '@/api/client'
import { useDraft, confirmDiscard } from '@/draft'
import { t } from '@/locale'
import { backToList } from '@/router'
import { MultiSelect, Notice, Overlay, PageHeader, Pager, Toolbar } from '@/ui'
import { values } from '../nodes/inventory'
import { useListQuery } from '../nodes/listQuery'
import { base, builtins } from '../policy/model'
import ValidationPanel from '../policy/ValidationPanel.vue'
import { categoryOf, filterRules, targetOf, typeOf, type Filters, type Placement, type Rule } from './model'
import { useWorkspace } from './workspace'
import { ruleNavigation as context } from './navigation'
import WriteStatus from './WriteStatus.vue'
import Categories from './Categories.vue'
import RuleEditor from './RuleEditor.vue'
import TargetSelect from './TargetSelect.vue'
import PlacementSelect from './PlacementSelect.vue'

const route = useRoute()
const router = useRouter()
const id = String(route.params.id || '')
const create = id === 'new'
const managing = id === 'categories'
const {data,busy,error,saving,locked,review,message,write,reread,acknowledge,clear} = useWorkspace()
const checks = ref(false)
const filters = reactive<Filters>({category:[],type:[],target:[],enabled:'',search:context.search})
const collapsed = ref(new Set(context.collapsed))
const notice = ref(!id ? context.feedback : '')
const changed = ref(!id ? context.changed : '')
if (!id) context.feedback = context.changed = ''
const more = ref(false)
const rules = computed(() => data.value?.items ?? [])
const cats = computed(() => data.value?.cats ?? [])
const names = computed(() => new Map(data.value?.targets.map(group => [group.id,group.name])))
const titles = computed(() => new Map(cats.value.map(cat => [cat.id,cat.name])))
const ordinals = computed(() => new Map(rules.value.map((rule,i) => [rule.id,i+1])))
const source = computed(() => rules.value.find(rule => rule.id === id))
const loadedSource = ref(false)
watch(source, rule => { if (rule) loadedSource.value = true })
const keyOf = (row:Rule) => categoryOf(row,cats.value) || 'none'
function categoryTitle(key:string) { return titles.value.get(key) || (key === 'none' ? t('未分类','Uncategorized') : t('分类失效','Missing category')) }
function targetTitle(rule:Rule) {
  return rule.target_group_id ? names.value.get(rule.target_group_id) || t('目标组失效','Missing group') : rule.builtin_target || t('未设置去向','No destination')
}
const typeOptions = computed(() => [...new Set(rules.value.map(typeOf))].sort().map(value => ({value,label:value})))
const targetOptions = computed(() => [...new Map(rules.value.map(rule => [targetOf(rule) || 'none',targetTitle(rule)]))].map(([value,label]) => ({value,label})))
const categoryOptions = computed(() => [...new Set([...titles.value.keys(),...rules.value.map(keyOf)])].map(value => ({value,label:categoryTitle(value)})))
const filtered = computed(() => filterRules(rules.value,cats.value,filters,names.value))
const active = computed(() => !!(filters.category.length || filters.type.length || filters.target.length || filters.enabled || filters.search))
const list = !id ? useListQuery({
  read(query) {
    filters.category = values(query.category)
    filters.type = values(query.type)
    filters.target = values(query.target)
    filters.enabled = values(query.enabled)[0] || ''
    if (filters.type.length || filters.enabled) more.value = true
  },
  filters:() => ({category:filters.category,type:filters.type,target:filters.target,enabled:filters.enabled || undefined}),
}) : undefined
const page = list?.page ?? ref(1)
const size = list?.size ?? ref(25)
if (!id && route.query.search !== undefined) {
  const {search:_,...query} = route.query
  void router.replace({path:route.path,query})
}
watch(() => filters.search, text => { context.search = text; page.value = 1 })
watch(collapsed, value => { context.collapsed = [...value] },{deep:true})
list?.clampTo(() => data.value && filtered.value.length)
const start = computed(() => (page.value-1)*size.value)
const segments = computed(() => {
  const result:{key:string;rows:Rule[]}[] = []
  for (const row of filtered.value.slice(start.value,start.value+size.value)) {
    const key = keyOf(row)
    const previous = result.at(-1)
    if (previous && previous.key === key) previous.rows.push(row)
    else result.push({key,rows:[row]})
  }
  return result
})
const counts = computed(() => {
  const map = new Map<string,{total:number;matches:number}>()
  for (const row of rules.value) {
    const key = keyOf(row)
    const count = map.get(key) || {total:0,matches:0}
    count.total++
    map.set(key,count)
  }
  for (const row of filtered.value) map.get(keyOf(row))!.matches++
  return map
})
const excluded = computed(() => changed.value && !filtered.value.some(row => row.id === changed.value))
const exists = computed(() => rules.value.some(row => row.id === changed.value))
function resetFilters() { Object.assign(filters,{category:[],type:[],target:[],enabled:'',search:''}); page.value = 1 }
function open(key:string) {
  context.category = filters.category.length === 1 && titles.value.has(filters.category[0]) ? filters.category[0] : ''
  void router.push({name:'rules-detail',params:{id:key}})
}
function saved(key:string) {
  context.changed = key
  context.feedback = t('规则已保存。','Rule saved.')
  void backToList()
}
const summary = ref<HTMLElement>()
const desk = ref<HTMLElement>()
async function locate(key:string) {
  const index = filtered.value.findIndex(row => row.id === key)
  if (index < 0) { await nextTick(); summary.value?.focus(); return }
  page.value = Math.floor(index/size.value)+1
  collapsed.value.delete(keyOf(filtered.value[index]))
  await nextTick()
  const row = [...desk.value?.querySelectorAll<HTMLElement>('article') ?? []].find(el => el.dataset.anchor === key)
  row?.focus()
}
function jump(select:HTMLSelectElement) {
  const first = filtered.value.find(rule => keyOf(rule) === select.value)
  if (first) void locate(first.id)
  select.value = ''
}
watch(data, (_,previous) => { if (!previous && changed.value) void locate(changed.value) })
function showChanged() { resetFilters(); void nextTick(() => locate(changed.value)) }
async function turn(n:number) { page.value = n; await nextTick(); summary.value?.focus() }

type Action = 'actions'|'target'|'move'|'delete'|'reset'
const action = ref<Action>()
const selected = ref<Rule>()
const target = ref('')
const placement = ref<Placement>()
const current = computed(() => rules.value.find(row => row.id === selected.value?.id))
const title = computed(() => ({actions:t('规则操作','Rule actions'),target:t('更改去向','Change destination'),move:t('移动规则','Move rule'),delete:t('删除规则？','Delete rule?'),reset:t('替换全部规则？','Replace all rules?')})[action.value || 'actions'])
const draft = computed(() => (action.value === 'target' && selected.value && target.value !== targetOf(selected.value)) || (action.value === 'move' && !!placement.value))
useDraft(() => !!draft.value)
function begin(kind:Action,rule?:Rule) {
  clear()
  selected.value = rule
  action.value = kind
  target.value = rule ? targetOf(rule) : ''
  placement.value = undefined
}
function close() {
  if (draft.value && !confirmDiscard()) return
  action.value = undefined
  clear()
}
function mark(key:string,feedback:string) {
  action.value = undefined
  notice.value = feedback
  changed.value = key
  void locate(key)
}
function patch(row:Rule,body:unknown) {
  void write(options => api.patch(`${base}/rules/${encodeURIComponent(row.id)}`,body,options), () => mark(row.id,t('规则已保存。','Rule saved.')))
}
const canApply = computed(() => {
  if (locked.value) return false
  if (action.value === 'reset') return true
  const row = current.value
  if (!row) return false
  if (action.value === 'delete') return true
  if (action.value === 'target') return target.value !== targetOf(row) && (builtins.includes(target.value) || names.value.has(target.value))
  const move = placement.value
  return !!move && (move.kind === 'end' || rules.value.some(other => other.id !== row.id && other.id === move.reference_id && keyOf(other) === keyOf(row)))
})
function apply() {
  if (!canApply.value) return
  const row = current.value
  if (action.value === 'reset') {
    void write(options => api.post(`${base}/rules/backfill`,undefined,{...options,params:{revision_id:data.value!.revision}}), result => {
      const count = (result as {count:number}).count
      mark('',t(`已写入 ${count} 条默认规则。`,`${count} default rules written.`))
    })
  } else if (row && action.value === 'target') patch(row,builtins.includes(target.value) ? {builtin_target:target.value} : {target_group_id:target.value})
  else if (row && action.value === 'move') patch(row,{placement:placement.value})
  else if (row && action.value === 'delete') void write(options => api.delete(`${base}/rules/${encodeURIComponent(row.id)}`,{...options,params:{kind:'policy'}}), () => mark('',t('规则已删除。','Rule deleted.')))
}
</script>
<template>
  <PageHeader :title="managing ? t('规则分类','Rule categories') : create ? t('新建规则','New rule') : id ? t('编辑规则','Edit rule') : t('规则','Rules')" :description="!id ? t('按序匹配启用规则。筛选不改变优先级。','Enabled rules match in order. Filters never change priority.') : undefined">
    <button v-if="id" :disabled="saving" @click="backToList()">{{ t('返回规则','Back to rules') }}</button>
    <template v-else>
      <button :disabled="locked" @click="open('categories')">{{ t('管理分类','Categories') }}</button>
      <button :disabled="locked" @click="checks = true">{{ t('检查规则','Validate') }}</button>
      <button :disabled="saving || busy" @click="reread">{{ t('刷新','Refresh') }}</button>
      <button class="primary" :disabled="locked" @click="open('new')">{{ t('新建规则','New rule') }}</button>
    </template>
  </PageHeader>
  <p v-if="busy || saving" role="status">{{ saving ? t('提交中…','Saving…') : data ? t('刷新规则中…','Refreshing rules…') : t('读取规则中…','Loading rules…') }}</p>
  <Notice v-if="error && !data" tone="error" @retry="reread">{{ error }}</Notice>
  <template v-if="data">
    <WriteStatus v-if="!action && !id" :message="message" :error="error" :review="review" :busy="busy" @reread="reread" @acknowledge="acknowledge" />
    <Categories v-if="managing" :book="data" :locked="locked" :saving="saving || busy" :write="write">
      <WriteStatus :message="message" :error="error" :review="review" :busy="busy" @reread="reread" @acknowledge="acknowledge" />
    </Categories>
    <RuleEditor v-else-if="create || (id && (source || loadedSource))" :book="data" :source="source" :preselect="context.category" :locked="locked" :write="write" @saved="saved">
      <WriteStatus :message="message" :error="error" :review="review" :busy="busy" @reread="reread" @acknowledge="acknowledge" />
    </RuleEditor>
    <Notice v-else-if="id" tone="warning">{{ t('此规则已不存在。','This rule no longer exists.') }}</Notice>
    <template v-else>
      <Toolbar>
        <input v-model="filters.search" type="search" autocomplete="off" :aria-label="t('搜索规则','Search rules')" :placeholder="t('搜索匹配内容、名称、分类或去向','Match, name, category or destination')">
        <MultiSelect v-model="filters.category" :options="categoryOptions" :label="t('分类','Category')" />
        <MultiSelect v-model="filters.target" :options="targetOptions" :label="t('去向','Destination')" />
        <button :aria-expanded="more" @click="more = !more">{{ t('更多筛选','More filters') }}{{ filters.type.length || filters.enabled ? ` (${filters.type.length + Number(!!filters.enabled)})` : '' }}</button>
        <button v-if="active" class="ghost" @click="resetFilters">{{ t('清空筛选','Clear filters') }}</button>
      </Toolbar>
      <Toolbar v-if="more">
        <MultiSelect v-model="filters.type" :options="typeOptions" :label="t('匹配类型','Match type')" />
        <select v-model="filters.enabled" :aria-label="t('状态','Status')"><option value="">{{ t('全部状态','All statuses') }}</option><option value="true">{{ t('启用','Enabled') }}</option><option value="false">{{ t('禁用','Disabled') }}</option></select>
      </Toolbar>
      <Notice v-if="notice" tone="success">{{ notice }}
        <template v-if="excluded && exists">{{ t('该规则不符合当前筛选。','This rule is outside the current filters.') }} <button @click="showChanged">{{ t('清除筛选并查看','Clear filters and view') }}</button></template>
        <span v-else-if="excluded">{{ t('当前列表中找不到这条规则。','This rule is not in the current list.') }}</span>
      </Notice>
      <section ref="desk" class="csp-list desk">
        <div ref="summary" class="summary csp-head" tabindex="-1">
          <h2 aria-live="polite">{{ t('匹配','Matches') }} {{ filtered.length }} / {{ rules.length }}</h2>
          <select v-if="filtered.length" class="jump" :aria-label="t('跳到分类','Jump to category')" @change="jump($event.target as HTMLSelectElement)">
            <option value="">{{ t('跳到分类','Jump to category') }}</option>
            <option v-for="option in categoryOptions" :key="option.value" :value="option.value" :disabled="!counts.get(option.value)?.matches">{{ option.label }} · {{ counts.get(option.value)?.matches || 0 }} / {{ counts.get(option.value)?.total || 0 }}</option>
          </select>
          <select v-model.number="size" class="size" :aria-label="t('每页条数','Page size')"><option v-for="n in [25,50,100]" :key="n" :value="n">{{ t(`每页 ${n} 条`,`${n} per page`) }}</option></select>
        </div>
        <Notice v-if="!rules.length">{{ t('还没有规则。新建一条开始分流。','No rules yet. Create a rule to start routing.') }}</Notice>
        <Notice v-else-if="!filtered.length">{{ t('没有符合筛选的规则。','No rules match these filters.') }} <button @click="resetFilters">{{ t('清空筛选','Clear filters') }}</button></Notice>
        <section v-for="segment in segments" :key="segment.rows[0].id">
          <button class="category" :aria-expanded="!collapsed.has(segment.key)" @click="collapsed.has(segment.key) ? collapsed.delete(segment.key) : collapsed.add(segment.key)">
            <svg viewBox="0 0 24 24" aria-hidden="true" :class="{folded:collapsed.has(segment.key)}"><path d="m6 9 6 6 6-6" /></svg> {{ categoryTitle(segment.key) }}
            <span class="muted">{{ counts.get(segment.key)?.matches }} / {{ counts.get(segment.key)?.total }}</span>
          </button>
          <template v-if="!collapsed.has(segment.key)">
            <article v-for="rule in segment.rows" :key="rule.id" tabindex="-1" :data-anchor="rule.id" :aria-label="t('规则','Rule') + ' #' + ordinals.get(rule.id)" :class="{'is-current':changed === rule.id}">
              <span class="ordinal">#{{ ordinals.get(rule.id) }}</span>
              <div class="match">
                <button class="condition" @click="open(rule.id)">{{ rule.expression }}</button>
                <span v-if="rule.name" class="muted">{{ rule.name }}</span>
              </div>
              <button class="target" :class="{missing:!targetOf(rule) || (rule.target_group_id && !names.has(rule.target_group_id))}" :disabled="locked" aria-haspopup="dialog" @click="begin('target',rule)"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 12h16m-6-6 6 6-6 6" /></svg> {{ targetTitle(rule) }}</button>
              <button role="switch" :aria-checked="rule.enabled" :aria-label="t('启停规则','Toggle rule') + ': ' + (rule.name || rule.expression)" :disabled="locked" @click="patch(rule,{enabled:!rule.enabled})">{{ rule.enabled ? t('已启用','Enabled') : t('已禁用','Disabled') }}</button>
              <button class="square" :disabled="locked" aria-haspopup="dialog" :aria-label="t('规则操作','Rule actions')" @click="begin('actions',rule)"><svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="5" cy="12" r="1" /><circle cx="12" cy="12" r="1" /><circle cx="19" cy="12" r="1" /></svg></button>
            </article>
          </template>
        </section>
      </section>
      <Pager :page="page" :page-size="size" :total="filtered.length" @update:page="turn" />
      <details class="danger-zone"><summary>{{ t('危险操作','Danger zone') }}</summary><button :disabled="locked" @click="begin('reset')">{{ t('恢复全部默认规则','Restore default rules') }}</button></details>
      <ValidationPanel v-if="checks" @close="checks = false" />
      <Overlay :open="!!action" :title="title" :busy="saving || busy" kind="dialog" @close="close">
        <div class="stack">
          <p v-if="selected" class="selected">{{ selected.expression }} → {{ targetTitle(selected) }}</p>
          <Notice v-if="selected && current !== selected" tone="warning">{{ current ? t('当前已保存：','Currently saved: ') + current.expression + ' → ' + targetTitle(current) : t('规则已删除。','Rule was removed.') }}</Notice>
          <template v-if="action === 'actions' && selected">
            <button @click="open(selected.id)">{{ t('编辑','Edit') }}</button>
            <button @click="action = 'move'">{{ t('移动到…','Move to…') }}</button>
            <button class="ghost" @click="action = 'delete'">{{ t('删除','Delete') }}</button>
          </template>
          <TargetSelect v-else-if="action === 'target'" v-model="target" :groups="data.targets" :disabled="locked" />
          <PlacementSelect v-else-if="action === 'move' && current" v-model="placement" :book="data" :current="current.id" :category="categoryOf(current,cats)" :disabled="locked" keep />
          <Notice v-else-if="action === 'reset'" tone="warning">{{ t(`将删除当前修订全部 ${rules.length} 条规则（含被筛选隐藏的规则），再写入默认规则。缺少对应策略组的默认规则可能转为 DIRECT。不可撤销。`,`Deletes all ${rules.length} rules in this revision, including hidden rules, then writes defaults. Missing group targets can fall back to DIRECT. This cannot be undone.`) }}</Notice>
          <WriteStatus :message="message" :error="error" :review="review" :busy="busy" @reread="reread" @acknowledge="acknowledge" />
        </div>
        <template #footer>
          <button :disabled="saving || busy" @click="close">{{ t('取消','Cancel') }}</button>
          <button v-if="action !== 'actions'" :class="action === 'delete' || action === 'reset' ? 'danger' : 'primary'" :disabled="!canApply" @click="apply">{{ action === 'delete' ? t('删除规则','Delete rule') : action === 'reset' ? t('替换全部规则','Replace all rules') : t('保存','Save') }}</button>
        </template>
      </Overlay>
    </template>
  </template>
</template>
<style scoped>
.desk { container-type:inline-size; font-variant-numeric:tabular-nums }
.summary { padding:12px 16px; scroll-margin-top:5rem }
.summary h2 { flex:1 1 auto }
.jump { width:min(100%,15rem) }
.size { width:auto }
.category { border:0; border-block-start:1px solid var(--line); border-radius:0; width:100%; justify-content:flex-start; text-align:start; font-weight:650; background:var(--hover); overflow-wrap:anywhere; padding-inline:16px }
.category .muted { margin-inline-start:auto; font-weight:500; white-space:nowrap }
svg { width:18px; height:18px; vertical-align:middle; fill:none; stroke:currentColor; stroke-width:1.8; flex:none }
.folded { transform:rotate(-90deg) }
article { display:grid; grid-template-columns:5ch minmax(0,2fr) minmax(0,1fr) auto auto; gap:12px; align-items:center; border-top:1px solid var(--line); padding:8px 16px; scroll-margin-block:5rem; overflow-wrap:anywhere }
article:hover { background:var(--hover) }
article>* { min-width:0 }
.ordinal { color:var(--muted); text-align:end }
.match { display:grid; gap:2px }
.condition,.target { display:block; border-color:transparent; background:none; text-align:start; padding:6px 0; white-space:normal; overflow-wrap:anywhere; box-shadow:none }
.condition { font-weight:650; min-height:var(--control); display:-webkit-box; -webkit-line-clamp:2; -webkit-box-orient:vertical; overflow:hidden }
.target { color:var(--accent) }
.target.missing,.danger-zone button { color:var(--danger) }
[role=switch][aria-checked=true] { color:var(--success) }
[role=switch]::before { content:''; display:inline-block; width:8px; height:8px; border-radius:50%; background:currentColor }
.selected { overflow-wrap:anywhere }
.danger-zone summary { padding:10px 0; color:var(--muted) }
@container (max-width:40rem) {
  article { grid-template-columns:minmax(0,1fr) auto auto; gap:6px; padding:10px 12px }
  .ordinal { grid-column:1; grid-row:1; text-align:start }
  .match { grid-column:1/-1; grid-row:2 }
  .target { grid-column:1/-1; grid-row:3 }
  [role=switch] { grid-column:2; grid-row:1 }
  article .square { grid-column:3; grid-row:1 }
}
</style>
