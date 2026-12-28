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
import { api, errorText } from '@/api/client'
import { t } from '@/locale'
import { PageHeader, Notice, Pager } from '@/ui'
import { useRead } from '../probes/reads'
import { label } from '../probes/tasks'
import { currentLatency, currentState, eligible, networkClass, riskScore, speedValue, type NodeRow } from './evidence'
import NodeTelemetry from './NodeTelemetry.vue'
import { activeFilters, collectRange, nodeParams, path, readQuery, type NodePage } from './inventory'
import LaunchRun from './LaunchRun.vue'
import NodeFilters from './NodeFilters.vue'

const filters = reactive(readQuery({}))
const signature = computed(() => JSON.stringify(activeFilters(filters)))
const token = ref<string>()
const selected = shallowRef(new Set<string>())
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
  const result = await api.get<NodePage>(path,{params:nodeParams(filters,page.value,size.value),signal})
  return {requested,result}
}, () => !launching.value && !speedTarget.value && !selecting.value && !changed.value,
  response => response?.result.summary?.probing || response?.result.items.some(row => row.probe_state !== 'idle') ? 2000 : 10000)
const snapshot = shallowRef<NodePage>()
const focusId = ref(returnTrend)
const draw = ref(!returnTrend)
returnTrend = undefined
onBeforeRouteLeave(to => { if (to.name === 'nodes-detail') returnTrend = focusId.value })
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
  if (old && !interactive && (old.total !== next.total || old.items.some((row,i) => {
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
function startSpeed() {
  const node = focused.value
  if (node && eligible(node) && !blocked.value) speedTarget.value = {id:node.logical_id,name:node.display_name}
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
      <button :class="{primary:selected.size>0}" :disabled="!selected.size || blocked" @click="launching=true">{{ t('探测所选','Probe selected') }} ({{ selected.size }})</button>
      <button :class="{primary:!selected.size}" :disabled="!focused || !eligible(focused) || blocked" @click="startSpeed">{{ t('测速当前节点','Test viewed node speed') }}</button>
    </PageHeader>
    <Notice v-if="changed" tone="warning" @retry="reload">{{ t('匹配节点有变，刷新后再操作。','Results changed. Refresh before proceeding.') }}</Notice>
    <Notice v-if="error" tone="error" @retry="reload">{{ error }} {{ snapshot ? t('仍显示上次读取。','Showing last read.') : '' }}</Notice>
    <div v-if="focused" ref="trend" class="trend" tabindex="-1">
      <NodeTelemetry :node="focused" :draw="draw" :changed="!!updates.get(focused.logical_id)?.has('baseline')" :refresh="historyRefresh" />
    </div>
    <div class="csp-head">
      <h2>{{ filtered ? t('匹配节点','Matching nodes') : t('全部节点','All nodes') }} · {{ snapshot?.total ?? '—' }}</h2>
      <select v-model="sort" :aria-label="t('排序','Sort')"><option value="">{{ t('最近新增','Newest first') }}</option><option value="asc">{{ t('名称升序','Name ascending') }}</option><option value="desc">{{ t('名称降序','Name descending') }}</option></select>
    </div>
    <NodeFilters :filters="filters" @reset="reset" />
    <div class="row muted facets">
      <span>{{ t('不含健康与探测活动条件','Before health and activity filters') }}</span>
      <span>{{ t('健康','Healthy') }} {{ summary?.healthy ?? '—' }}</span>
      <span>{{ t('不可用','Unhealthy') }} {{ summary?.unhealthy ?? '—' }}</span>
      <span>{{ t('未知','Unknown') }} {{ summary?.unknown ?? '—' }}</span>
      <span>{{ t('排队或检测中','Queued or probing') }} {{ summary?.probing ?? '—' }}</span>
    </div>
    <div class="csp-list ledger">
    <div class="row scope">
      <label class="row"><input type="checkbox" :checked="available.length > 0 && onPage === available.length" :indeterminate="onPage > 0 && onPage < available.length" :disabled="blocked || !available.length" @change="toggle(available,onPage !== available.length)">{{ t('本页可探测','Eligible on page') }} {{ onPage }}/{{ available.length }}</label>
      <button :disabled="blocked || !snapshot?.total" @click="selectRange">{{ selecting ? t('核对中','Reading') : t('选中全部匹配中的可探测节点','Select eligible across results') }} ({{ snapshot?.total ?? '—' }})</button>
      <span>{{ rangeTotal === undefined ? t('明确选中','Explicit') : t('全量范围','All results') }}: {{ selected.size }}</span>
      <button class="ghost" :disabled="!selected.size && !selecting && rangeTotal === undefined" @click="clearRange();select([])">{{ t('清除','Clear') }}</button>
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
      <div class="ledger-row heading muted"><span>{{ t('节点 / 协议','Node / protocol') }}</span><span>{{ t('出口网络','Exit network') }}</span><span>{{ t('风险分','Risk score') }}</span><span>{{ t('测速','Speed') }}</span><span>{{ t('延迟','Latency') }}</span><span>{{ t('趋势','Trend') }}</span></div>
      <TransitionGroup name="node">
      <div v-for="node in rows" :key="node.logical_id" class="ledger-row" :data-anchor="node.logical_id" :class="{selected:selected.has(node.logical_id),'is-current':node.logical_id===focusId}">
        <div class="identity">
          <label><input type="checkbox" :checked="selected.has(node.logical_id)" :aria-label="node.display_name" :disabled="blocked || (!eligible(node) && !selected.has(node.logical_id))" @change="mark(node)"></label>
          <div>
            <RouterLink :title="node.display_name" :to="{name:'nodes-detail',params:{id:node.logical_id}}">{{ node.display_name }}</RouterLink>
            <small>{{ node.protocol }} · {{ !eligible(node) ? label(node.probe_eligibility.reason) : node.probe_state !== 'idle' ? label(node.probe_state) : label('eligible') }}</small>
          </div>
        </div>
        <span class="network" :class="{'csp-changed':updates.get(node.logical_id)?.has('geo')}">{{ label(networkClass(node)) }}<small v-if="node.capabilities?.geo?.verdict === 'available' && !node.capabilities.geo.stale">{{ node.capabilities.geo.region }}</small></span>
        <span :class="{'csp-changed':updates.get(node.logical_id)?.has('ip_risk')}"><i>{{ t('风险分','Risk') }} </i>{{ riskScore(node.capabilities?.ip_risk) ?? label(currentState(node.capabilities?.ip_risk) === 'available' ? 'unknown' : currentState(node.capabilities?.ip_risk)) }}</span>
        <span class="speed" :class="{'csp-changed':updates.get(node.logical_id)?.has('speed')}"><i>{{ t('测速','Speed') }} </i>{{ speed(node) }}</span>
        <span class="latency" :class="{'csp-changed':updates.get(node.logical_id)?.has('baseline')}">
          <b v-if="currentLatency(node) != null">{{ currentLatency(node) }} ms</b>
          <small :class="{healthy:health(node)==='healthy',unhealthy:health(node)==='unhealthy'}">{{ label(health(node)) }}</small>
        </span>
        <button class="ghost view" :aria-pressed="focusId===node.logical_id" :aria-label="`${t('查看趋势','View trend')} · ${node.display_name}`" @click="viewTrend(node.logical_id)">
          {{ focusId===node.logical_id ? t('查看中','Viewing') : t('查看趋势','View trend') }}
        </button>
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
.inventory { container-type:inline-size; font-variant-numeric:tabular-nums; overflow-wrap:anywhere }
.trend { scroll-margin-top:calc(var(--bar) + 12px) }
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
  .view { grid-area:1/3 }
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
  .view { grid-area:1/2 }
  .latency { grid-area:3/2 }
  .identity label { min-width:32px }
}
</style>
