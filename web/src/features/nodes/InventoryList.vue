<script lang="ts">
// Keep large selections out of the URL; a stale history token never restores
// another selection or silently promotes a page selection to the full query.
let saved: { token:string; ids:string[]; signature:string; rangeTotal?:number } | undefined
</script>
<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, shallowRef, watch } from 'vue'
import { useListQuery } from './listQuery'
import { api, errorText } from '@/api/client'
import { t } from '@/locale'
import { PageHeader, Notice, Pager } from '@/ui'
import { useRead } from '../probes/reads'
import { label } from '../probes/tasks'
import { currentState, eligible, networkClass, riskScore, speedValue, type NodeRow } from './evidence'
import { activeFilters, collectRange, nodeParams, path, readQuery, type NodePage } from './inventory'
import LaunchRun from './LaunchRun.vue'
import NodeFilters from './NodeFilters.vue'

const filters = reactive(readQuery({}))
const signature = computed(() => JSON.stringify(activeFilters(filters)))
const token = ref<string>()
const selected = shallowRef(new Set<string>())
const rangeTotal = ref<number>()
const launching = ref(false)
const launch = ref<InstanceType<typeof LaunchRun>>()
const selecting = ref(false)
const message = ref('')
const rangeError = ref('')
const changed = ref(false)
let pending:AbortController | undefined
const {page,size} = useListQuery({
  read(query) {
    const hadRange = selecting.value || rangeTotal.value !== undefined
    cancelPending()
    Object.assign(filters,readQuery(query))
    const restore = saved && query.selection === saved.token && saved.signature === signature.value ? saved : undefined
    token.value = restore?.token
    selected.value = new Set(restore?.ids)
    rangeTotal.value = restore?.rangeTotal
    message.value = hadRange && rangeTotal.value === undefined ? rangeCleared() : ''
  },
  filters: () => activeFilters(filters),
  extra: () => ({selection:token.value}),
  onFilterEdit() {
    const hadRange = selecting.value || rangeTotal.value !== undefined
    clearRange()
    if (hadRange) message.value = rangeCleared()
    // An explicit choice follows local filter edits; history still needs both keys.
    if (selected.value.size && saved && token.value === saved.token) {
      saved.signature = signature.value
      message.value = t('已保留明确选中的节点，可能包含当前范围外的节点。','Explicit selections may include nodes outside these filters.')
    }
  },
})
const key = computed(() => `${signature.value}:${size.value}:${page.value}`)
const { data, busy, error, refresh } = useRead(async signal => {
  const requested = key.value
  const result = await api.get<NodePage>(path,{params:nodeParams(filters,page.value,size.value),signal})
  return {requested,result}
}, () => !launching.value && !selecting.value && !changed.value,
  response => response?.result.summary?.probing || response?.result.items.some(row => row.probe_state !== 'idle') ? 2000 : 10000)
const snapshot = shallowRef<NodePage>()
let interactive = true
function reload() { interactive = true; changed.value = false; return refresh() }
watch(data, response => {
  if (!response || response.requested !== key.value) return
  const next = response.result
  const old = snapshot.value
  if (old && !interactive && (old.total !== next.total || old.items.some((row,i) => {
    const newer = next.items[i]
    return !newer || row.logical_id !== newer.logical_id || eligible(row) !== eligible(newer)
  }))) {
    changed.value = true
    return
  }
  interactive = false
  const last = Math.max(1,Math.ceil(next.total / size.value))
  if (page.value > last) { page.value = last; return }
  snapshot.value = next
})
const rows = computed(() => snapshot.value?.items ?? [])
const summary = computed(() => snapshot.value?.summary)
const available = computed(() => rows.value.filter(eligible).map(node => node.logical_id))
const onPage = computed(() => available.value.filter(id => selected.value.has(id)).length)
const blocked = computed(() => busy.value || !!error.value || changed.value || selecting.value)
const sort = computed({
  get:() => filters.sort_by === 'display_name' ? filters.sort_order || 'asc' : '',
  set:(value:string) => { filters.sort_by = value ? 'display_name' : ''; filters.sort_order = value },
})
function select(ids:string[], total?:number) {
  selected.value = new Set(ids)
  rangeTotal.value = total
  token.value = ids.length ? crypto.getRandomValues(new Uint32Array(2)).join('-') : undefined
  saved = token.value ? {token:token.value,ids:[...selected.value],rangeTotal:total,signature:signature.value} : undefined
  rangeError.value = message.value = ''
}
function toggle(ids:string[],checked:boolean) {
  const result = new Set(selected.value)
  for (const id of ids) checked ? result.add(id) : result.delete(id)
  select([...result])
}
function mark(node:NodeRow) { toggle([node.logical_id],!selected.value.has(node.logical_id)) }
function rangeCleared() {
  return t('范围已更改，已清除全量选择。','Range selection cleared because the scope changed.')
}
function cancelPending() {
  launch.value?.cancel()
  launching.value = false
  pending?.abort()
  pending = undefined
  selecting.value = false
  rangeError.value = ''
}
function clearRange() {
  cancelPending()
  if (rangeTotal.value !== undefined) select([])
}
async function selectRange() {
  pending?.abort()
  const request = new AbortController()
  pending = request
  selecting.value = true
  rangeError.value = ''
  try {
    const result = await collectRange(filters,request.signal)
    if (request.signal.aborted) return
    if (snapshot.value?.total !== result.total) { changed.value = true; return }
    select(result.ids,result.total)
  } catch (cause) {
    if (!request.signal.aborted) rangeError.value = errorText(cause)
  } finally {
    if (pending === request) {
      pending = undefined
      selecting.value = false
    }
  }
}
onBeforeUnmount(cancelPending)
watch(key,() => { snapshot.value = undefined; void reload() })
function reset() { Object.assign(filters,readQuery({})) }
function move(to:number) { page.value = to; window.scrollTo({top:0}) }
function health(node:NodeRow) {
  const baseline = node.capabilities?.baseline
  if (!baseline || baseline.stale) return currentState(baseline)
  return node.health_status
}
function speed(node:NodeRow) {
  const cap = node.capabilities?.speed
  const value = speedValue(cap)
  return value !== undefined ? `${value.toLocaleString()} KiB/s` : label(cap?.verdict === 'available' && !cap.stale ? 'unknown' : currentState(cap))
}
</script>
<template>
  <div class="stack">
    <PageHeader :title="t('节点','Nodes')" :description="filters.scope === 'all_assets' ? t('全部资产','All assets') : t('启用的订阅','Enabled subscriptions')">
      <button :disabled="busy" @click="reload">{{ t('刷新','Refresh') }}</button>
      <button class="primary" :disabled="!selected.size || blocked" @click="launching=true">{{ t('探测所选','Probe selected') }} ({{ selected.size }})</button>
    </PageHeader>
    <NodeFilters :filters="filters" @reset="reset" />
    <div class="row muted facets">
      <span>{{ t('匹配','Matching') }} {{ snapshot?.total ?? '—' }}</span>
      <span>{{ t('不含健康与探测活动条件','Before health and activity filters') }}</span>
      <span>{{ t('健康','Healthy') }} {{ summary?.healthy ?? '—' }}</span>
      <span>{{ t('不可用','Unhealthy') }} {{ summary?.unhealthy ?? '—' }}</span>
      <span>{{ t('未知','Unknown') }} {{ summary?.unknown ?? '—' }}</span>
      <span>{{ t('排队或检测中','Queued or probing') }} {{ summary?.probing ?? '—' }}</span>
    </div>
    <div class="row scope">
      <label class="row"><input type="checkbox" :checked="available.length > 0 && onPage === available.length" :indeterminate="onPage > 0 && onPage < available.length" :disabled="blocked || !available.length" @change="toggle(available,onPage !== available.length)">{{ t('本页可探测','Eligible on page') }} {{ onPage }}/{{ available.length }}</label>
      <button :disabled="blocked || !snapshot?.total" @click="selectRange">{{ selecting ? t('核对中','Reading') : t('选中全部匹配中的可探测节点','Select eligible across results') }} ({{ snapshot?.total ?? '—' }})</button>
      <span>{{ rangeTotal === undefined ? t('明确选中','Explicit') : t('全量范围','All results') }}: {{ selected.size }}</span>
      <button class="ghost" :disabled="!selected.size && !selecting && rangeTotal === undefined" @click="clearRange();select([])">{{ t('清除','Clear') }}</button>
      <select v-model="sort" :aria-label="t('排序','Sort')"><option value="">{{ t('最近新增','Newest first') }}</option><option value="asc">{{ t('名称升序','Name ascending') }}</option><option value="desc">{{ t('名称降序','Name descending') }}</option></select>
    </div>
    <Notice v-if="message">{{ message }}</Notice>
    <Notice v-if="rangeTotal !== undefined && rangeTotal !== selected.size">{{ t(`匹配 ${rangeTotal} 个，排除 ${rangeTotal-selected.size} 个不可探测节点。`,`${rangeTotal} matches, ${rangeTotal-selected.size} ineligible nodes excluded.`) }}</Notice>
    <Notice v-if="changed" tone="warning" @retry="reload">{{ t('匹配节点有变，刷新后再操作。','Results changed. Refresh before proceeding.') }}</Notice>
    <Notice v-if="rangeError" tone="error" @retry="selectRange">{{ rangeError }}</Notice>
    <Notice v-if="error" tone="error" @retry="reload">{{ error }} {{ snapshot ? t('仍显示上次读取。','Showing last read.') : '' }}</Notice>
    <p v-if="busy && !snapshot" role="status">{{ t('读取节点中…','Loading nodes…') }}</p>
    <div v-else-if="snapshot && !rows.length" class="row">{{ t('范围内没有匹配节点。','No matching nodes in this scope.') }} <button @click="reset">{{ t('重置筛选','Reset filters') }}</button></div>
    <div v-else-if="rows.length" class="ledger">
      <div class="ledger-row heading"><span>{{ t('节点 / 协议','Node / protocol') }}</span><span>{{ t('连通性','Connectivity') }}</span><span>{{ t('出口网络','Exit network') }}</span><span>{{ t('风险分','Risk score') }}</span><span>{{ t('测速','Speed') }}</span></div>
      <div v-for="node in rows" :key="node.logical_id" class="ledger-row" :data-anchor="node.logical_id" :class="{selected:selected.has(node.logical_id)}">
        <div class="identity">
          <label><input type="checkbox" :checked="selected.has(node.logical_id)" :aria-label="node.display_name" :disabled="blocked || (!eligible(node) && !selected.has(node.logical_id))" @change="mark(node)"></label>
          <div>
            <RouterLink :title="node.display_name" :to="{name:'nodes-detail',params:{id:node.logical_id}}">{{ node.display_name }}</RouterLink>
            <small>{{ node.protocol }} · {{ !eligible(node) ? label(node.probe_eligibility.reason) : node.probe_state !== 'idle' ? label(node.probe_state) : label('eligible') }}</small>
          </div>
        </div>
        <span><b>{{ label(health(node)) }}</b> {{ node.latency_ms != null ? `${node.latency_ms} ms` : '' }}</span>
        <span>{{ label(networkClass(node)) }}<small v-if="node.capabilities?.geo?.verdict === 'available' && !node.capabilities.geo.stale">{{ node.capabilities.geo.region }}</small></span>
        <span><i>{{ t('风险分','Risk') }} </i>{{ riskScore(node.capabilities?.ip_risk) ?? label(currentState(node.capabilities?.ip_risk) === 'available' ? 'unknown' : currentState(node.capabilities?.ip_risk)) }}</span>
        <span><i>{{ t('测速','Speed') }} </i>{{ speed(node) }}</span>
      </div>
    </div>
    <div class="row">
      <select v-model.number="size" :aria-label="t('每页条数','Page size')"><option v-for="n in [25,50,100]" :key="n" :value="n">{{ n }} / {{ t('页','page') }}</option></select>
      <Pager :page="page" :page-size="size" :total="snapshot?.total ?? 0" :disabled="busy" @update:page="move" />
    </div>
    <LaunchRun v-if="launching" ref="launch" :ids="[...selected]" :range="rangeTotal === undefined ? undefined : filters" :total="rangeTotal" @close="launching=false" @changed="launching=false;select([]);reload()" />
  </div>
</template>
<style scoped>
.scope,.facets,.ledger { font-variant-numeric:tabular-nums }
.scope select { margin-inline-start:auto }
.scope label,.identity label { min-height:44px; display:flex; align-items:center }
.ledger-row { display:grid; grid-template-columns:minmax(0,2fr) 1.2fr 1.25fr 1fr 1.1fr; gap:12px; align-items:center; padding:10px 12px; border-bottom:1px solid var(--line); overflow-wrap:anywhere }
.heading,.selected { background:var(--surface) }
.ledger-row:hover { background:var(--hover) }
.identity { display:flex; align-items:center; min-width:0 }
.identity label { min-width:36px }
.identity div { min-width:0 }
a,small { display:block; white-space:nowrap; overflow:hidden; text-overflow:ellipsis }
small { color:var(--muted); font-size:14px }
i { display:none; font-style:normal; color:var(--muted) }
@media(max-width:850px){
  .ledger-row { grid-template-columns:repeat(2,minmax(0,1fr)); gap:6px 12px; padding-block:14px }
  .identity { grid-column:1/-1 }
  .heading { display:none }
  i { display:inline }
}
</style>
