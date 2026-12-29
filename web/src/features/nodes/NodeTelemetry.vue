<script setup lang="ts">
import { computed, onBeforeUnmount, ref, shallowRef, watch } from 'vue'
import { api, errorText } from '@/api/client'
import { t } from '@/locale'
import { Notice, LongText } from '@/ui'
import { latest, type Page } from '../probes/reads'
import { date, label, type Observation } from '../probes/tasks'
import { currentLatency, currentState, knownRevision, latencyPoints, speedValue, type NodeRow } from './evidence'
import { path } from './inventory'

const props = defineProps<{node:NodeRow; refresh:number; draw:boolean; changed:boolean}>()
const baseline = computed(() => props.node.capabilities?.baseline)
const latency = computed(() => currentLatency(props.node))
const speed = computed(() => speedValue(props.node.capabilities?.speed))
const points = shallowRef<ReturnType<typeof latencyPoints>>([])
const busy = ref(false)
const error = ref('')
const animate = ref(false)
const request = latest(async signal => {
  const node = props.node
  const page = await api.get<Page<Observation>>(`${path}/${encodeURIComponent(node.logical_id)}/observations`, {
    signal, params:{page:1,page_size:24},
  })
  return latencyPoints(node,page.items)
}, result => {
  points.value = result
  busy.value = false
}, cause => {
  error.value = errorText(cause)
  busy.value = false
})
function load(draw=false) {
  animate.value = draw
  error.value = ''
  busy.value = true
  void request.run()
}
watch([() => props.node.logical_id, () => props.node.connection_revision, () => baseline.value?.observed_at, () => props.refresh],
  ([id,revision],[oldId,oldRevision]) => {
    const different = id !== oldId || revision !== oldRevision
    if (different) {
      request.stop()
      points.value = []
      error.value = ''
      busy.value = false
    }
    if (knownRevision(props.node)) load(props.draw && id !== oldId)
  }, {immediate:true})
onBeforeUnmount(request.stop)

const chart = computed(() => {
  const samples = points.value
  if (!samples.length) return
  const first = samples[0]
  const last = samples[samples.length-1]
  const min = Math.min(...samples.map(p => p.ms))
  const max = Math.max(...samples.map(p => p.ms))
  const span = last.time - first.time
  const coords = samples.map(p => ({
    x:span ? 8 + 484 * (p.time-first.time)/span : 250,
    y:min === max ? 54 : 94 - 80 * (p.ms-min)/(max-min),
  }))
  const line = 'M' + coords.map(p => `${p.x},${p.y}`).join(' L')
  return {line, end:coords[coords.length-1], first, last, min, max, count:samples.length, span}
})
function stamp(time:number) { return date(new Date(time).toISOString()) }
</script>
<template>
  <section class="csp-panel telemetry" :aria-label="t('节点延迟趋势','Node latency trend')">
    <div class="focus">
      <h2><LongText :text="node.display_name" :label="t('当前查看的节点','Viewed node')" /></h2>
      <div class="current-latency" :class="{'csp-changed':changed}">
        <strong class="csp-metric">{{ latency ?? '—' }}</strong> <span>ms</span>
      </div>
      <span>{{ t('当前延迟','Current latency') }} · {{ label(currentState(baseline)) }}</span>
      <small>{{ date(baseline?.observed_at) }}</small>
      <span>{{ t('测速','Speed') }} · {{ speed != null ? `${speed.toLocaleString()} KiB/s` : label(currentState(node.capabilities?.speed) === 'available' ? 'unknown' : currentState(node.capabilities?.speed)) }}</span>
    </div>
    <div class="history" aria-live="polite" :aria-busy="busy">
      <div class="csp-head">
        <b>{{ t('历史延迟','Latency history') }}</b>
        <small v-if="busy && chart">{{ t('刷新中…','Refreshing…') }}</small>
        <small v-else-if="knownRevision(node)">{{ t('连接版本','Revision') }} {{ node.connection_revision }}</small>
      </div>
      <p v-if="!knownRevision(node)" class="muted">{{ t('连接版本未知，无法对比历史。','Unknown revision. History is not comparable.') }}</p>
      <Notice v-else-if="error" tone="error" @retry="load()">{{ error }} {{ chart ? t('显示上次读取。','Showing previous read.') : '' }}</Notice>
      <p v-else-if="busy && !chart" class="muted">{{ t('读取历史中…','Loading history…') }}</p>
      <p v-else-if="!chart" class="muted">{{ t('最近的观测中没有可比的延迟记录。','No comparable latency in recent observations.') }}</p>
      <template v-if="chart">
        <svg viewBox="0 0 500 112" preserveAspectRatio="none" aria-hidden="true">
          <defs><linearGradient id="latency-fill" x2="0" y2="1"><stop stop-color="var(--chart)" stop-opacity=".2"/><stop offset="1" stop-color="var(--chart)" stop-opacity=".015"/></linearGradient></defs>
          <line v-for="y in [14,54,94]" :key="y" x1="0" x2="500" :y1="y" :y2="y" stroke="var(--line)" />
          <template v-if="chart.count > 1">
            <path v-if="chart.span" :d="`${chart.line} V112 H8 Z`" fill="url(#latency-fill)" />
            <path :d="chart.line" class="trace" :class="{draw:animate}" pathLength="1" vector-effect="non-scaling-stroke" />
          </template>
          <circle :cx="chart.end.x" :cy="chart.end.y" r="5" fill="var(--chart)" stroke="var(--surface)" stroke-width="2" />
        </svg>
        <div class="csp-head times"><small v-if="chart.count > 1">{{ stamp(chart.first.time) }}</small><small>{{ stamp(chart.last.time) }}</small></div>
        <span>{{ t(`${chart.count} 个有效点`,`${chart.count} valid samples`) }} · {{ t('末次','Latest') }} {{ chart.last.ms }} ms<span v-if="chart.count > 1"> · {{ chart.min }}–{{ chart.max }} ms</span></span>
      </template>
    </div>
  </section>
</template>
<style scoped>
.telemetry { display:grid; grid-template-columns:minmax(0,1fr) minmax(0,2.1fr); align-items:center; gap:clamp(16px,3vw,32px); padding:16px; font-variant-numeric:tabular-nums; overflow-wrap:anywhere }
.focus,.history { min-width:0; display:grid; grid-template-columns:minmax(0,1fr); gap:4px }
.focus h2 { white-space:nowrap; text-overflow:ellipsis; overflow:hidden }
.current-latency { display:flex; align-items:baseline; gap:8px; color:var(--muted); font-size:18px }
.current-latency strong { color:var(--text); letter-spacing:-.035em; font-size:clamp(34px,4vw,42px); line-height:1.2; min-width:0 }
.current-latency span { flex-shrink:0 }
small { color:var(--muted); font-size:13px }
.history { min-height:8.5rem; grid-template-rows:auto 1fr; align-items:center }
.history p { margin:auto; text-align:center; color:var(--muted) }
.times { gap:0 8px }
svg { display:block; width:100%; height:5rem }
.trace { stroke:var(--chart); stroke-width:2.5; stroke-linecap:round; stroke-linejoin:round; fill:none }
@media(prefers-reduced-motion:no-preference){
  .draw { stroke-dasharray:1; animation:trace 560ms var(--ease-out) }
  @keyframes trace { from { stroke-dashoffset:1 } to { stroke-dashoffset:0 } }
}
@media(max-width:740px){
  .telemetry { grid-template-columns:minmax(0,1fr) minmax(0,1.35fr); gap:12px; font-size:14px }
  .history .csp-head { gap:2px 8px }
  svg { height:5rem }
}
@media(max-width:420px){
  .telemetry { grid-template-columns:minmax(0,1fr) }
  .focus { grid-template-columns:minmax(0,1fr) minmax(0,auto); align-items:center }
  .focus h2,.focus small,.focus>span { grid-column:1/-1 }
  .current-latency { grid-column:2; grid-row:2/4 }
  .focus>span:first-of-type,.focus small { grid-column:1 }
  .history { border-top:1px solid var(--line); padding-top:12px; min-height:8rem }
  svg { height:4rem }
}
</style>
