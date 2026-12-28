<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '@/api/client'
import { t } from '@/locale'
import { useDraft } from '@/draft'
import { backToList } from '@/router'
import { LongText, MultiSelect, Notice, Overlay, PageHeader, Pager, Toolbar } from '@/ui'
import { values } from '../nodes/inventory'
import { useListQuery } from '../nodes/listQuery'
import { useRead } from '../probes/reads'
import { base, builtins, groups, problem } from '../policy/model'
import ValidationPanel from '../policy/ValidationPanel.vue'
import { categories, categoryOf, filterRules, ledger, reordered, targetOf, typeOf, type Filters, type Rule } from './model'
import Categories from './Categories.vue'

const route = useRoute()
const router = useRouter()
const id = String(route.params.id || '')
const create = id === 'new'
const managing = id === 'categories'
const filters = reactive<Filters>({category:[],type:[],target:[],enabled:'',search:''})
const failure = ref('')
const notice = ref('')
const saving = ref(false)
const checking = ref(false)
const action = ref<'reset'|'delete'>()
const removing = ref<Rule>()
const {data,busy,error,refresh} = useRead(async signal => {
  const [book,cats,targets] = await Promise.all([ledger(signal),categories(signal),groups(signal)])
  return {...book,cats,targets}
})
const rules = computed(() => data.value?.items ?? [])
const ordinals = computed(() => new Map(rules.value.map((rule, i) => [rule.id, i + 1])))
const cats = computed(() => data.value?.cats ?? [])
const names = computed(() => new Map(data.value?.targets.map(group => [group.id,group.name])))
const titles = computed(() => new Map(cats.value.map(c => [c.id,c.name])))
function categoryTitle(rule:Rule) {
  const key = categoryOf(rule,cats.value)
  return titles.value.get(key) || (key ? t('分类已失效','Missing category') : rule.category || t('未分类','Uncategorized'))
}
function targetTitle(rule:Rule) {
  return rule.target_group_id ? names.value.get(rule.target_group_id) || t('目标组不存在','Missing group') : rule.builtin_target || t('目标未设置','No target')
}
const typeOptions = computed(() => [...new Set(rules.value.map(typeOf))].sort().map(value => ({value,label:value})))
const targetOptions = computed(() => [...new Map(rules.value.map(rule => [targetOf(rule) || 'none',targetTitle(rule)])).entries()].map(([value,label]) => ({value,label})))
const categoryOptions = computed(() => {
  const result = new Map(titles.value)
  for (const rule of rules.value) {
    const key = categoryOf(rule,cats.value) || 'none'
    if (!result.has(key)) result.set(key,key === 'none' ? t('未分类','Uncategorized') : t('分类已失效','Missing category'))
  }
  return [...result.entries()].map(([value,label]) => ({value,label}))
})
const filtered = computed(() => filterRules(rules.value,cats.value,filters))
const constrained = computed(() => !!(filters.category.length || filters.type.length || filters.target.length || filters.enabled || filters.search.trim()))
const list = !id ? useListQuery({
  read(query) {
    filters.category = values(query.category)
    filters.type = values(query.type)
    filters.target = values(query.target)
    filters.enabled = values(query.enabled)[0] || ''
    filters.search = values(query.search)[0] || ''
    if (!saving.value) action.value = undefined
  },
  filters: () => ({...filters,search:filters.search || undefined,enabled:filters.enabled || undefined}),
}) : undefined
const page = list?.page ?? ref(1)
const size = list?.size ?? ref(25)
const start = computed(() => (page.value-1)*size.value)
const rows = computed(() => filtered.value.slice(start.value,start.value+size.value))
list?.clampTo(() => data.value && filtered.value.length)
const original = computed(() => rules.value.find(row => row.id === id))
const draft = ref<Rule>()
const target = ref('')
const category = ref('')
const baseline = ref('')
const snapshot = computed(() => JSON.stringify([draft.value,target.value,category.value]))
const dirty = computed(() => !!baseline.value && baseline.value !== snapshot.value)
useDraft(() => dirty.value || saving.value)
watch(data, result => {
  if (!result || !id || managing) return
  const source = original.value
  if (!create && !source) return
  draft.value = source ? {...source} : {
    id:'',revision_id:result.revision,expression:'',position:result.items.reduce((n,r) => Math.max(n,r.position+1),0),enabled:true,
  }
  target.value = source ? targetOf(source) : ''
  category.value = source ? categoryOf(source,cats.value) : ''
  baseline.value = snapshot.value
})
const locked = computed(() => saving.value || busy.value || !!error.value || !data.value)
const unmounted = new AbortController()
onBeforeUnmount(() => unmounted.abort())
function open(ruleId:string) { void router.push({name:'rules-detail',params:{id:ruleId}}) }
function canMove(rule:Rule,index:number,delta:number) {
  const next = rules.value[index+delta]
  return !locked.value && !constrained.value && next && categoryOf(rule,cats.value) === categoryOf(next,cats.value)
}
async function write(task:()=>Promise<void>) {
  if (locked.value) return
  saving.value = true
  failure.value = notice.value = ''
  try {
    // Rule writes lack compare-and-swap. Reject known stale edits and orders before submitting.
    const [fresh, latestCategories] = await Promise.all([ledger(unmounted.signal),categories(unmounted.signal)])
    if (unmounted.signal.aborted) return
    if (fresh.revision !== data.value?.revision || JSON.stringify(fresh.items) !== JSON.stringify(rules.value) || JSON.stringify(latestCategories) !== JSON.stringify(cats.value)) {
      failure.value = t('活动修订或规则已变更，未提交。请核对后重新载入。','Revision or rules changed. Nothing submitted. Review and reload.')
      return
    }
    await task()
    if (unmounted.signal.aborted) return
    action.value = undefined
    if (id) {
      baseline.value = snapshot.value
      saving.value = false
      await backToList()
    } else await refresh()
  } catch (cause) { failure.value = problem(cause) }
  finally { saving.value = false }
}
function saveRule() {
  const row = draft.value
  if (!row || !target.value || !row.expression.trim()) return
  const originalRow = original.value
  const body = {
    ...(create || originalRow?.expression !== row.expression ? {expression:row.expression.trim()} : {}),
    ...(create || category.value !== categoryOf(originalRow!,cats.value) ? {category_id:category.value,category:titles.value.get(category.value) || ''} : {}),
    ...(builtins.includes(target.value) ? {builtin_target:target.value} : {target_group_id:target.value}),
    name:row.name || '',enabled:row.enabled,position:row.position,
  }
  void write(async () => {
    if (create) await api.post(`${base}/rules`,{...body,kind:'policy',revision_id:row.revision_id})
    else await api.put(`${base}/rules/${encodeURIComponent(id)}`,body)
  })
}
function toggle(rule:Rule) {
  // Quarantining malformed historical expressions must not re-submit them.
  void write(async () => { await api.put(`${base}/rules/${encodeURIComponent(rule.id)}`,{enabled:!rule.enabled}) })
}
function move(rule:Rule,index:number,delta:number) {
  if (!canMove(rule,index,delta)) return
  const order = reordered(rules.value,rule.id,delta)
  void write(async () => { await api.put(`${base}/rules/reorder`,{revision_id:data.value!.revision,order}) })
}
function confirmAction() {
  if (action.value === 'delete' && removing.value) {
    const key = removing.value.id
    void write(async () => { await api.delete(`${base}/rules/${encodeURIComponent(key)}`,{params:{kind:'policy'}}) })
  } else if (action.value === 'reset') void write(async () => {
    const result = await api.post<{count:number}>(`${base}/rules/backfill`,undefined,{params:{revision_id:data.value!.revision}})
    notice.value = t(`已写入 ${result.count} 条默认规则。`,`${result.count} default rules written.`)
  })
}
</script>
<template>
  <PageHeader :title="managing ? t('规则分类','Rule categories') : create ? t('新建规则','New rule') : id ? t('编辑规则','Edit rule') : t('规则','Rules')" :description="!id ? t('按分类和组内顺序匹配。筛选只改变视图，不调整优先级。','Matched in category and rule order. Filters do not change precedence.') : undefined">
    <button v-if="id" :disabled="saving" @click="backToList()">{{ t('返回规则','Back to rules') }}</button>
    <template v-else>
      <button :disabled="!data || busy" @click="checking = true">{{ t('检查规则','Validate') }}</button>
      <button class="primary" @click="open('new')">{{ t('新建规则','New rule') }}</button>
    </template>
  </PageHeader>
  <Notice v-if="error" tone="error" @retry="refresh">{{ error }}</Notice>
  <Notice v-if="failure && !action" tone="error">{{ failure }}</Notice>
  <Notice v-if="notice" tone="success">{{ notice }}</Notice>
  <p v-if="busy" role="status">{{ data ? t('刷新规则中…','Refreshing rules…') : t('读取规则中…','Loading rules…') }}</p>
  <template v-if="data">
    <Categories v-if="managing" :categories="cats" :rules="rules" :locked="locked" @reload="refresh" />
    <template v-else-if="id">
      <form v-if="draft" class="csp-panel stack" @submit.prevent="saveRule">
        <fieldset class="stack" :disabled="locked">
          <div class="csp-head">
            <h2>{{ t('匹配条件','Match condition') }}</h2>
            <label class="row"><input v-model="draft.enabled" type="checkbox">{{ t('启用规则','Enable rule') }}</label>
          </div>
          <label class="field">{{ t('规则表达式（不包含目标）','Expression without target') }}
            <textarea v-model="draft.expression" rows="3" required spellcheck="false" placeholder="DOMAIN-SUFFIX,example.com"></textarea>
          </label>
          <p class="muted">{{ t('例如 IP-CIDR,10.0.0.0/8,no-resolve。MATCH 或 FINAL 为兜底，通常放在最后。','Example: IP-CIDR,10.0.0.0/8,no-resolve. MATCH or FINAL is normally last.') }}</p>
          <h2 class="destination">{{ t('路由与优先级','Routing and priority') }}</h2>
          <div class="grid">
            <label class="field">{{ t('名称（可选）','Name (optional)') }}<input v-model="draft.name"></label>
            <label class="field">{{ t('分类','Category') }}<select v-model="category"><option value="">{{ t('未分类','Uncategorized') }}</option><option v-if="category && !titles.has(category)" :value="category" disabled>{{ t('分类已失效','Missing category') }}</option><option v-for="cat in cats" :key="cat.id" :value="cat.id">{{ cat.name }}</option></select></label>
            <label class="field">{{ t('目标','Target') }}<select v-model="target" required>
              <option value="" disabled>{{ t('选择目标','Choose target') }}</option>
              <option v-if="target && !builtins.includes(target) && !names.has(target)" :value="target" disabled>{{ t('目标组不存在','Missing group') }}</option>
              <optgroup :label="t('内置动作','Built-ins')"><option v-for="key in builtins" :key="key">{{ key }}</option></optgroup>
              <optgroup :label="t('策略组','Groups')"><option v-for="group in data.targets" :key="group.id" :value="group.id">{{ group.name }}</option></optgroup>
            </select></label>
            <label class="field">{{ t('顺序值（从 0 开始）','Position (zero-based)') }}<input v-model.number="draft.position" type="number" min="0" required></label>
          </div>
          <div class="row"><button class="primary" :disabled="!dirty || !target || !draft.expression.trim()">{{ saving ? t('保存中…','Saving…') : t('保存规则','Save rule') }}</button></div>
        </fieldset>
      </form>
      <Notice v-else tone="error">{{ t('当前修订没有此规则。','Rule not present in this revision.') }}</Notice>
    </template>
    <template v-else>
      <Toolbar :count="Number(!!filters.type.length) + Number(!!filters.target.length) + Number(!!filters.enabled)">
        <input v-model="filters.search" type="search" :aria-label="t('搜索规则','Search rules')" :placeholder="t('名称或表达式','Name or expression')">
        <MultiSelect v-model="filters.category" :label="t('分类','Category')" :options="categoryOptions" />
        <button @click="open('categories')">{{ t('管理分类','Manage categories') }}</button>
        <button :disabled="locked" @click="failure = ''; refresh()">{{ t('刷新','Refresh') }}</button>
        <template #filters><div class="stack">
          <MultiSelect v-model="filters.type" :label="t('规则类型','Rule type')" :options="typeOptions" />
          <MultiSelect v-model="filters.target" :label="t('目标','Target')" :options="targetOptions" />
          <label class="field">{{ t('状态','State') }}<select v-model="filters.enabled"><option value="">{{ t('全部','All') }}</option><option value="true">{{ t('启用','Enabled') }}</option><option value="false">{{ t('禁用','Disabled') }}</option></select></label>
        </div></template>
      </Toolbar>
      <section class="csp-list ledger">
      <div class="csp-head summary">
        <h2>{{ t('匹配顺序','Match order') }} <span class="muted">{{ filtered.length }} / {{ rules.length }}</span></h2>
        <button v-if="constrained" class="ghost" @click="Object.assign(filters,{category:[],type:[],target:[],enabled:'',search:''})">{{ t('清空筛选以排序','Clear filters to reorder') }}</button>
        <button class="ghost" :disabled="locked" @click="action = 'reset'; failure = ''">{{ t('重置为默认规则','Reset to defaults') }}</button>
      </div>
      <Notice v-if="!rows.length">{{ rules.length ? t('没有匹配规则。','No matches.') : t('当前没有规则。','No rules yet.') }}</Notice>
      <TransitionGroup :css="false" move-class="order-move">
      <article v-for="(rule,i) in rows" :key="rule.id" :data-anchor="rule.id">
        <strong class="ordinal">#{{ ordinals.get(rule.id) }}</strong>
        <div class="match">
          <div class="row">
            <router-link :to="{name:'rules-action',params:{id:rule.id,action:'edit'}}">{{ rule.name || typeOf(rule) }}</router-link>
            <span class="muted">{{ categoryTitle(rule) }}</span>
          </div>
          <LongText :text="rule.expression" :label="t('表达式','Expression')" />
        </div>
        <div class="route">
          <strong :class="{missing: !targetOf(rule) || (rule.target_group_id && !names.has(rule.target_group_id))}">{{ targetTitle(rule) }}</strong>
          <div class="muted">
            <span :class="{enabled: rule.enabled}">{{ rule.enabled ? t('启用','Enabled') : t('禁用','Disabled') }}</span>
            · {{ t('顺序值','Position') }} {{ rule.position }}
          </div>
        </div>
        <div class="row actions">
          <button :disabled="locked" @click="toggle(rule)">{{ rule.enabled ? t('禁用','Disable') : t('启用','Enable') }}</button>
          <button :disabled="!canMove(rule,start+i,-1)" @click="move(rule,start+i,-1)">{{ t('上移','Up') }}</button>
          <button :disabled="!canMove(rule,start+i,1)" @click="move(rule,start+i,1)">{{ t('下移','Down') }}</button>
          <button @click="open(rule.id)">{{ t('编辑','Edit') }}</button>
          <button class="ghost" :disabled="locked" @click="removing = rule; action = 'delete'; failure = ''">{{ t('删除','Delete') }}</button>
        </div>
      </article>
      </TransitionGroup>
      </section>
      <Pager v-model:page="page" :page-size="size" :total="filtered.length" />
      <ValidationPanel v-if="checking" @close="checking = false" />
      <Overlay :open="!!action" kind="dialog" :busy="saving" :title="action === 'delete' ? t('删除规则？','Delete rule?') : t('替换全部规则？','Replace all rules?')" @close="action = undefined; failure = ''">
        <p v-if="action === 'delete'">{{ removing?.expression }}</p>
        <Notice v-else tone="warning">{{ t(`将删除当前修订全部 ${rules.length} 条规则（含被筛选隐藏的规则），再写入默认规则。缺少对应策略组的默认规则可能转为 DIRECT。不可撤销。`,`Deletes all ${rules.length} rules in this revision, including hidden rules, then writes defaults. Missing group targets can fall back to DIRECT. This cannot be undone.`) }}</Notice>
        <Notice v-if="failure" tone="error">{{ failure }}</Notice>
        <template #footer><button :disabled="saving" @click="action = undefined; failure = ''">{{ t('取消','Cancel') }}</button><button class="danger" :disabled="locked" @click="confirmAction">{{ action === 'delete' ? t('删除规则','Delete rule') : t('替换全部规则','Replace all rules') }}</button></template>
      </Overlay>
    </template>
  </template>
</template>
<style scoped>
fieldset { border:0; padding:0; margin:0; min-width:0 }
.destination { padding-top:16px; border-top:1px solid var(--line) }
.ledger { container-type:inline-size; font-variant-numeric:tabular-nums }
.summary { padding:12px 16px }
h2 span { margin-inline-start:8px; font-size:.875rem; font-weight:500 }
article { display:grid; grid-template-columns:4ch minmax(0,2fr) minmax(0,1fr) auto; gap:16px; align-items:center; border-top:1px solid var(--line); padding:12px 16px; overflow-wrap:anywhere }
article:hover { background:var(--hover) }
article>div { min-width:0 }
.ordinal { color:var(--accent); text-align:end }
.match,.route { display:grid; gap:4px }
.match a { font-weight:650 }
.enabled { color:var(--success) }
.missing { color:var(--danger) }
@media (prefers-reduced-motion:no-preference) {
  .order-move { transition:transform var(--motion-enter) var(--ease-out) }
}
@container (max-width:58rem) {
  article { grid-template-columns:4ch minmax(0,2fr) minmax(0,1fr); gap:8px }
  .actions { grid-column:2/-1 }
}
@container (max-width:32rem) {
  article { grid-template-columns:4ch minmax(0,1fr); padding:12px; align-items:start }
  .route { grid-column:2 }
  .actions { grid-column:1/-1 }
}
</style>
