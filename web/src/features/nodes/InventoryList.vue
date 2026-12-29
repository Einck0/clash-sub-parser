<script lang="ts">
// Keep large selections out of the URL; a stale history token never restores
// another selection or silently promotes a page selection to the full query.
let returnTrend:string | undefined
let saved: { token:string; ids:string[]; signature:string; rangeTotal?:number } | undefined
</script>
<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, reactive, ref, shallowRef, watch } from 'vue'
import { onBeforeRouteLeave } from 'vue-router'
import { useListQuery } from './listQuery'
import { ApiError, api, errorText } from '@/api/client'
import { t } from '@/locale'
import { PageHeader, Notice, Pager } from '@/ui'
import { useRead } from '../probes/reads'
import { label } from '../probes/tasks'
import { currentLatency, currentState, eligible, networkClass, riskScore, speedValue, type NodeRow } from './evidence'
import NodeTelemetry from './NodeTelemetry.vue'
import { activeFilters, collectRange, nodeParams, path, readQuery, sources, type NodePage } from './inventory'
import LaunchRun from './LaunchRun.vue'
import NodeFilters from './NodeFilters.vue'

const {data:sourceOptions,error:sourceError,refresh:retrySources} = useRead(sources)
const sourceNames = computed(() => new Map(sourceOptions.value?.map(source => [source.value,source.label])))
function sourceLabel(node:NodeRow) {
  if (!node.sources?.length) return t('来源未提供','Source not supplied')
  return node.sources.map(source => sourceNames.value.get(source.subscription_id) ?? source.subscription_id).join(' · ')
}
const showSelection = ref(false)
const filters = reactive(readQuery({}))
const signature = computed(() => JSON.stringify(activeFilters(filters)))
const token = ref<string>()
const selected = shallowRef(new Set<string>())
const selectionPage = ref(1)
const visibleSelection = computed(() => [...selected.value].slice((selectionPage.value-1)*50,selectionPage.value*50))
watch(selected, ids => { selectionPage.value = Math.min(selectionPage.value,Math.max(1,Math.ceil(ids.size/50))) })
const rangeTotal = ref<number>()
const launching = ref(false)
const speedTarget = shallowRef<{id:string;name:string}>()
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
  try {
    const result = await api.get<NodePage>(path,{params:nodeParams(filters,page.value,size.value),signal})
    // The ledger does not use connection credentials. Do not retain them in its snapshots.
    return {requested,result:{...result,items:result.items.map(({credentials:_,...row}) => row)}}
  } catch (cause) {
    if (cause instanceof ApiError && cause.code === 'node_sort_evidence_changed') {
      if (!signal.aborted && requested === key.value) changed.value = true
    } else throw cause
  }
}, () => !launching.value && !speedTarget.value && !selecting.value && !changed.value,
  response => response?.result.summary?.probing || response?.result.items.some(row => row.probe_state !== 'idle') ? 2000 : 10000)
const snapshot = shallowRef<NodePage>()
const focusId = ref(returnTrend)
const draw = ref(!returnTrend)
returnTrend = undefined
onBeforeRouteLeave(() => { returnTrend = focusId.value })
const trend = ref<HTMLElement>()
const historyRefresh = ref(0)
const updates = shallowRef(new Map<string,Set<string>>())
const filtered = computed(() => Object.keys(activeFilters(filters)).some(k => !['scope','sort_by','sort_order'].includes(k)))
function viewTrend(id:string) {
  draw.value = true
  focusId.value = id
  void nextTick(() => {
    const panel = trend.value
    if (panel && panel.getBoundingClientRect().top < 0) {
      panel.focus({preventScroll:true})
      panel.scrollIntoView({block:'start'})
    }
  })
}
let interactive = true
function reload() { interactive = true; changed.value = false; return refresh() }
watch(data, response => {
  if (!response || response.requested !== key.value) return
  const next = response.result
  const old = snapshot.value
  if (old && !interactive && (old.total !== next.total || old.items.length !== next.items.length || old.items.some((row,i) => {
    const newer = next.items[i]
    return !newer || row.logical_id !== newer.logical_id || eligible(row) !== eligible(newer)
  }))) {
    changed.value = true
    return
  }
  const manual = interactive && !!old
  interactive = false
  const last = Math.max(1,Math.ceil(next.total / size.value))
  if (page.value > last) { page.value = last; return }
  const previous = new Map(old?.items.map(item => [item.logical_id,item] as const))
  const revised = new Map<string,Set<string>>()
  for (const item of next.items) {
    const before = previous.get(item.logical_id)
    if (!before || before.connection_revision !== item.connection_revision) continue
    const newer = ['baseline','speed','geo','ip_risk'].filter(kind => {
      const time = item.capabilities?.[kind]?.observed_at
      const prior = before.capabilities?.[kind]?.observed_at
      return time && Date.parse(time) > (prior ? Date.parse(prior) : 0)
    })
    if (newer.length) revised.set(item.logical_id,new Set(newer))
  }
  updates.value = revised
  if (!next.items.some(item => item.logical_id === focusId.value)) {
    if (old) draw.value = false
    focusId.value = next.items[0]?.logical_id
  }
  if (manual) historyRefresh.value++
  snapshot.value = next
})
const rows = computed(() => snapshot.value?.items ?? [])
const focused = computed(() => rows.value.find(item => item.logical_id === focusId.value))
const summary = computed(() => snapshot.value?.summary)
const available = computed(() => rows.value.filter(eligible).map(node => node.logical_id))
const onPage = computed(() => available.value.filter(id => selected.value.has(id)).length)
const blocked = computed(() => busy.value || !!error.value || changed.value || selecting.value)
const sort = computed({
  get:() => filters.sort_by ? `${filters.sort_by}:${filters.sort_order || 'asc'}` : '',
  set:(value:string) => { const [by='',order=''] = value.split(':'); filters.sort_by = by; filters.sort_order = order },
})
function sortColumn(by:'latency_ms'|'speed_kib_s') {
  filters.sort_order = filters.sort_by === by && filters.sort_order === 'asc' ? 'desc' : 'asc'
  filters.sort_by = by
}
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
function mark(node:NodeRow) { if (!blocked.value) toggle([node.logical_id],!selected.value.has(node.logical_id)) }
function startBatch(event:MouseEvent) {
  if (blocked.value || !selected.value.size) return
  ;(event.currentTarget as HTMLElement).focus({preventScroll:true})
  launching.value = true
}
function rangeCleared() {
  return t('范围已更改，已清除全量选择。','Range selection cleared because the scope changed.')
}
function cancelPending() {
  launch.value?.cancel()
  launching.value = false
  speedTarget.value = undefined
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
watch(key,() => { draw.value = false; snapshot.value = undefined; void reload() })
function reset() { Object.assign(filters,readQuery({})) }
function move(to:number) { page.value = to; window.scrollTo({top:0}) }
function startSpeed(node:NodeRow,event:MouseEvent) {
  if (!eligible(node) || blocked.value) return
  ;(event.currentTarget as HTMLElement).focus({preventScroll:true})
  speedTarget.value = {id:node.logical_id,name:node.display_name}
}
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
  <div class="stack inventory">
    <PageHeader :title="t('节点','Nodes')" :description="filters.scope === 'all_assets' ? t('全部资产','All assets') : t('启用的订阅','Enabled subscriptions')">
      <button :disabled="busy" @click="reload">{{ busy && snapshot ? t('刷新中…','Refreshing…') : t('刷新','Refresh') }}</button>
    </PageHeader>
    <Notice v-if="changed" tone="warning" @retry="reload">{{ t('排序、匹配结果或探测资格需要刷新。刷新前保留上次列表，暂不发起探测。','Refresh to check ordering, results or probe eligibility. The previous list stays in place, and new probes are paused.') }}</Notice>
    <Notice v-if="error" tone="error" @retry="reload">{{ error }} {{ snapshot ? t('仍显示上次读取。','Showing last read.') : '' }}</Notice>
    <div v-if="focused" ref="trend" class="trend" tabindex="-1">
      <NodeTelemetry :node="focused" :draw="draw" :changed="!!updates.get(focused.logical_id)?.has('baseline')" :refresh="historyRefresh" />
    </div>
    <div class="csp-head list-heading">
      <h2>{{ filtered ? t('匹配节点','Matching nodes') : t('全部节点','All nodes') }} · {{ snapshot?.total ?? '—' }}</h2>
      <select v-model="sort" :aria-label="t('排序','Sort')">
        <option value="">{{ t('最近新增','Newest first') }}</option>
        <option v-for="option in [{value:'display_name:asc',zh:'名称升序',en:'Name ascending'},{value:'display_name:desc',zh:'名称降序',en:'Name descending'},{value:'latency_ms:asc',zh:'延迟从低到高',en:'Latency low to high'},{value:'latency_ms:desc',zh:'延迟从高到低',en:'Latency high to low'},{value:'speed_kib_s:desc',zh:'速度从快到慢',en:'Speed high to low'},{value:'speed_kib_s:asc',zh:'速度从慢到快',en:'Speed low to high'}]" :key="option.value" :value="option.value">{{ t(option.zh,option.en) }}</option>
      </select>
    </div>
    <NodeFilters :filters="filters" :source-options="sourceOptions" :source-error="sourceError" @retry-sources="retrySources" @reset="reset" />
    <div class="row muted facets">
      <span>{{ t('不含健康与探测活动条件','Before health and activity filters') }}</span>
      <button v-for="status in ['healthy','unhealthy','unknown'] as const" :key="status" class="ghost" :aria-pressed="filters.health_status.length===1 && filters.health_status[0]===status" @click="filters.health_status=filters.health_status.length===1 && filters.health_status[0]===status ? [] : [status]">{{ label(status) }} {{ summary?.[status] ?? '—' }}</button>
      <button class="ghost" :aria-pressed="filters.probe_state==='active'" @click="filters.probe_state=filters.probe_state ? '' : 'active'">{{ t('排队或检测中','Queued or probing') }} {{ summary?.probing ?? '—' }}</button>
      <details class="health-help"><summary>{{ t('健康如何判断？','What counts as healthy?') }}</summary><p>{{ t('健康来自当前连接的连通性证据；失败为不可用，缺少或失效的证据为未知。历史延迟和测速不替代当前健康结论。','Health uses connectivity evidence for the current connection: failures are unhealthy, missing or stale evidence is unknown. Historical latency and speed do not certify current health.') }}</p></details>
    </div>
    <div v-if="selected.size" class="row selection-bar" data-anchor="nodes-selection" role="region" :aria-label="t('已选节点操作','Selected node actions')">
      <strong>{{ rangeTotal === undefined ? t('明确选中','Explicit selection') : t('全部匹配中的可探测节点','Eligible across all matches') }} · {{ selected.size }}</strong>
      <button class="primary" :aria-disabled="blocked || undefined" @click="startBatch">{{ t('探测所选','Probe selected') }} ({{ selected.size }})</button>
      <button :aria-expanded="showSelection" @click="showSelection=!showSelection">{{ t('查看已选 ID','View selected IDs') }}</button>
      <button class="ghost" @click="clearRange();select([])">{{ t('清除','Clear') }}</button>
      <div v-if="showSelection" class="selected-ids"><span v-for="id in visibleSelection" :key="id">{{ id }} <button class="ghost" :aria-label="`${t('移除','Remove')} ${id}`" @click="toggle([id],false)">×</button></span><Pager v-if="selected.size>50" :page="selectionPage" :total="selected.size" :page-size="50" @update:page="selectionPage=$event" /></div>
    </div>
    <div class="csp-list ledger">
    <div class="row scope">
      <label class="row"><input type="checkbox" :checked="available.length > 0 && onPage === available.length" :indeterminate="onPage > 0 && onPage < available.length" :disabled="blocked || !available.length" @change="toggle(available,onPage !== available.length)">{{ t('本页可探测','Eligible on page') }} {{ onPage }}/{{ available.length }}</label>
      <button :disabled="blocked || !snapshot?.total" @click="selectRange">{{ selecting ? t('核对中','Reading') : t('选中全部匹配中的可探测节点','Select eligible across results') }} ({{ snapshot?.total ?? '—' }})</button>
      <span>{{ t('本页','This page') }} · {{ t('匹配','Matches') }} {{ rows.length }} · {{ t('可探测','Eligible') }} {{ available.length }} · {{ t('排除','Excluded') }} {{ rows.length-available.length }}</span>
    </div>
    <Notice v-if="message">{{ message }}</Notice>
    <Notice v-if="rangeError" tone="error" @retry="selectRange">{{ rangeError }}</Notice>
    <Notice v-if="rangeTotal !== undefined && rangeTotal !== selected.size">{{ t(`匹配 ${rangeTotal} 个，排除 ${rangeTotal-selected.size} 个不可探测节点。`,`${rangeTotal} matches, ${rangeTotal-selected.size} ineligible nodes excluded.`) }}</Notice>
    <p v-if="busy && !snapshot" class="empty" role="status">{{ t('读取节点中…','Loading nodes…') }}</p>
    <div v-else-if="snapshot && !rows.length" class="row empty">
      <template v-if="filtered">{{ t('范围内没有匹配节点。','No matching nodes in this scope.') }} <button @click="reset">{{ t('重置筛选','Reset filters') }}</button></template>
      <template v-else>{{ filters.scope === 'all_assets' ? t('暂无节点。','No nodes yet.') : t('启用的订阅中暂无节点。','No nodes in enabled subscriptions.') }}</template>
    </div>
    <template v-else-if="rows.length">
      <div class="ledger-row heading muted"><span>{{ t('节点 / 协议 / 来源','Node / protocol / source') }}</span><span>{{ t('出口网络','Exit network') }}</span><span>{{ t('风险分','Risk score') }}</span><button class="ghost" @click="sortColumn('speed_kib_s')">{{ t('测速','Speed') }} {{ filters.sort_by==='speed_kib_s' ? filters.sort_order==='asc' ? '↑' : '↓' : '↕' }}</button><button class="ghost" @click="sortColumn('latency_ms')">{{ t('延迟','Latency') }} {{ filters.sort_by==='latency_ms' ? filters.sort_order==='asc' ? '↑' : '↓' : '↕' }}</button><span>{{ t('操作','Actions') }}</span></div>
      <TransitionGroup name="node">
      <div v-for="node in rows" :key="node.logical_id" class="ledger-row" :data-anchor="node.logical_id" :class="{selected:selected.has(node.logical_id),'is-current':node.logical_id===focusId}">
        <div class="identity">
          <label><input type="checkbox" :checked="selected.has(node.logical_id)" :aria-label="node.display_name" :aria-disabled="blocked || undefined" :disabled="!eligible(node) && !selected.has(node.logical_id)" @click="blocked && $event.preventDefault()" @change="mark(node)"></label>
          <div>
            <RouterLink :title="node.display_name" :to="{name:'nodes-detail',params:{id:node.logical_id}}">{{ node.display_name }}</RouterLink>
            <small>{{ node.protocol }} · {{ !eligible(node) ? label(node.probe_eligibility.reason) : node.probe_state !== 'idle' ? label(node.probe_state) : label('eligible') }}</small>
            <small class="source" :title="sourceLabel(node)">{{ sourceLabel(node) }}</small>
          </div>
        </div>
        <span class="network" :class="{'csp-changed':updates.get(node.logical_id)?.has('geo')}">{{ label(networkClass(node)) }}<small v-if="node.capabilities?.geo?.verdict === 'available' && !node.capabilities.geo.stale">{{ node.capabilities.geo.region }}</small></span>
        <span :class="{'csp-changed':updates.get(node.logical_id)?.has('ip_risk')}"><i>{{ t('风险分','Risk') }} </i>{{ riskScore(node.capabilities?.ip_risk) ?? label(currentState(node.capabilities?.ip_risk) === 'available' ? 'unknown' : currentState(node.capabilities?.ip_risk)) }}</span>
        <span class="speed" :class="{'csp-changed':updates.get(node.logical_id)?.has('speed')}"><i>{{ t('测速','Speed') }} </i>{{ speed(node) }}</span>
        <span class="latency" :class="{'csp-changed':updates.get(node.logical_id)?.has('baseline')}">
          <b v-if="currentLatency(node) != null">{{ currentLatency(node) }} ms</b>
          <small :class="{healthy:health(node)==='healthy',unhealthy:health(node)==='unhealthy'}">{{ label(health(node)) }}</small>
        </span>
        <div class="actions">
        <button class="ghost view" :aria-pressed="focusId===node.logical_id" :aria-label="`${t('查看趋势','View trend')} · ${node.display_name}`" @click="viewTrend(node.logical_id)">
          {{ focusId===node.logical_id ? t('查看中','Viewing') : t('查看趋势','View trend') }}
        </button>
        <button class="ghost" :aria-label="`${t('测速','Speed test')} · ${node.display_name}`" :aria-disabled="blocked || undefined" :disabled="!eligible(node)" @click="startSpeed(node,$event)">{{ t('测速','Speed test') }}</button>
        </div>
      </div>
      </TransitionGroup>
    </template>
    </div>
    <div class="row">
      <select v-model.number="size" :aria-label="t('每页条数','Page size')"><option v-for="n in [25,50,100]" :key="n" :value="n">{{ n }} / {{ t('页','page') }}</option></select>
      <Pager :page="page" :page-size="size" :total="snapshot?.total ?? 0" :disabled="busy" @update:page="move" />
    </div>
    <LaunchRun v-if="speedTarget" ref="launch" speed :ids="[speedTarget.id]" :target-name="speedTarget.name" @close="speedTarget=undefined" @changed="speedTarget=undefined;reload()" />
    <LaunchRun v-else-if="launching" ref="launch" :ids="[...selected]" :range="rangeTotal === undefined ? undefined : filters" :total="rangeTotal" @close="launching=false" @changed="launching=false;select([]);reload()" />
  </div>
</template>
<style scoped>
.inventory { container-type:inline-size; font-variant-numeric:tabular-nums; overflow-wrap:anywhere; gap:12px }
.inventory :deep(.page-heading) { padding-bottom:8px }
.list-heading select { width:auto; max-width:100%; flex:0 1 20rem }
.trend { scroll-margin-top:calc(var(--bar) + 12px) }
.selection-bar { padding:8px 12px; border:1px solid var(--accent); border-radius:10px; background:var(--surface) }
.selected-ids { flex-basis:100%; display:flex; gap:8px; flex-wrap:wrap; max-height:12rem; overflow:auto; font-family:var(--mono); font-size:13px }
.selected-ids :deep(.pager) { flex-basis:100%; padding-block:0 }
.selected-ids>span { display:flex; align-items:center; gap:4px; overflow-wrap:anywhere }
.health-help { font-size:13px }
.health-help summary { cursor:pointer; min-height:44px; display:flex; align-items:center }
.health-help p { max-width:48rem }
.source { white-space:nowrap; overflow:hidden; text-overflow:ellipsis }
.actions { display:flex; flex-direction:column; align-items:stretch }
.actions button { min-height:44px }
.scope,.empty { padding:8px 16px }
.scope { background:var(--bg); border-radius:inherit; border-end-start-radius:0; border-end-end-radius:0 }
.scope label,.identity label { min-height:44px; display:flex; align-items:center }
.ledger-row { display:grid; grid-template-columns:minmax(0,2.3fr) 1.3fr .8fr 1.2fr 1fr 6.5rem; gap:12px; align-items:center; padding:8px 16px; border-top:1px solid var(--line) }
.ledger-row:last-child { border-end-start-radius:inherit; border-end-end-radius:inherit }
.heading { padding-block:12px; font-size:13px }
.ledger-row[data-anchor]:not(.is-current):hover,.selected:not(.is-current) { background:var(--hover) }
.identity { display:flex; align-items:center; min-width:0 }
.identity label { min-width:40px }
.identity div { min-width:0 }
a { display:block; white-space:nowrap; overflow:hidden; text-overflow:ellipsis; color:var(--text); font-weight:650 }
a:hover,.is-current a,.view { color:var(--accent) }
.view { min-height:44px; padding-inline:4px }
.view[aria-pressed=true] { font-weight:650 }
small { display:block; color:var(--muted); font-size:13px }
.healthy { color:var(--success) }
.unhealthy { color:var(--danger) }
.speed,.latency { text-align:end }
.heading span:nth-child(4),.heading span:nth-child(5) { text-align:end }
.heading span:last-child { text-align:center }
i { display:none; font-style:normal; color:var(--muted) }
@media(prefers-reduced-motion:no-preference){.node-move { transition:transform var(--motion-enter) var(--ease-out) }}
@container(max-width:50rem){
  .ledger-row { grid-template-columns:minmax(0,1fr) minmax(0,1fr) 6rem; gap:4px 12px; padding:12px }
  .identity { grid-column:1/3 }
  .actions { grid-area:1/3 }
  .latency { grid-area:2/3/4 }
  .speed { grid-column:1/3; text-align:start }
  .heading { display:none }
  i { display:inline }
}
@container(max-width:26rem){
  .scope { align-items:stretch; padding:8px 12px }
  .scope button { flex-grow:1 }
  .ledger-row { grid-template-columns:minmax(0,1fr) 5.5rem; gap:6px 8px }
  .identity,.speed,.network { grid-column:1 }
  .actions { grid-area:1/2 }
  .latency { grid-area:3/2 }
  .identity label { min-width:32px }
}
</style>
