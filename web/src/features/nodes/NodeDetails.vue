<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { t } from '@/locale'
import { api } from '@/api/client'
import { backToList } from '@/router'
import { PageHeader, Notice, Pager, LongText } from '@/ui'
import { date, kinds, label, type Observation } from '../probes/tasks'
import { useRead, type Page } from '../probes/reads'
import PlatformChecks from '../probes/PlatformChecks.vue'
import ObservationEntry from '../probes/ObservationEntry.vue'
import { type NodeRow, currentLatency, currentState, eligible, networkClass, speedValue, riskScore } from './evidence'
import { path } from './inventory'
import LaunchRun from './LaunchRun.vue'

const props = defineProps<{node:NodeRow;stale:boolean}>()
const emit = defineEmits<{refresh:[]}>()
interface Provenance {
  current_sources:{subscription_id:string;name:string;enabled:boolean}[]
  attribution_status:string
  history:{source_label:string;relation_state:string;cause:string;evidence_kind:string;first_observed_at?:string;last_observed_at?:string;connection_revision?:number;source_deleted:boolean;source_unmapped:boolean}[]
}
const url = `${path}/${encodeURIComponent(props.node.logical_id)}`
const action = ref<'probe'|'speed'>()
const page = ref(1)
const historyPage = ref(1)
const {data:sources,error:sourceError,refresh:reloadSources} = useRead(signal => api.get<Provenance>(`${url}/source-history`,{signal}))
const history = computed(() => sources.value?.history?.slice((historyPage.value-1)*10,historyPage.value*10))
const historyOpen = ref(false)
const {data:observations,error:obsError,busy,refresh:readHistory} = useRead(signal => historyOpen.value ? api.get<Page<Observation>>(`${url}/observations`,{params:{page:page.value,page_size:10},signal}) : Promise.resolve(undefined))
watch([page,historyOpen],() => { if (historyOpen.value) void readHistory() })
const measurements = computed(() => kinds.map(kind => ({kind,cap:props.node.capabilities?.[kind]})))
const policy = computed(() => props.node.ip_risk_summary)
const disabled = computed(() => !eligible(props.node) || props.stale)
const baseline = computed(() => props.node.capabilities?.baseline)
const health = computed(() => !baseline.value || baseline.value.stale ? 'unknown' : props.node.health_status)
const nextStep = computed(() => props.stale ? t('先刷新节点，确认最新状态后再操作。','Refresh the node to confirm its current state before acting.')
  : !eligible(props.node) ? t('当前不可发起探测，请先检查来源启用状态和下方资格原因。','This node cannot be probed. Check source status and the eligibility reason below.')
  : health.value === 'healthy' ? t('连通性已有当前证据；可直接测速，或检查需要的其他能力。','Current connectivity is confirmed. Test speed or inspect other capabilities as needed.')
  : t('先探测当前连接；旧记录不能证明现在可用。','Probe this connection first. Historical records do not certify current health.'))
</script>
<template>
  <div class="stack detail">
    <PageHeader :title="node.display_name" :description="`${node.protocol} · ${node.logical_id}`">
      <button @click="backToList()">{{ t('返回节点','Back to nodes') }}</button>
      <RouterLink :to="{name:'nodes-action',params:{id:node.logical_id,action:'edit'}}">{{ t('编辑连接','Edit connection') }}</RouterLink>
      <button :disabled="disabled" @click="action='speed'">{{ t('测速','Speed test') }}</button>
      <button class="primary" :disabled="disabled" @click="action='probe'">{{ t('探测','Probe') }}</button>
    </PageHeader>
    <section class="csp-panel stack">
    <div class="csp-head">
      <h2>{{ t('当前结论与下一步','Current decision and next step') }}</h2>
      <div class="row">
        <span>{{ t('连接版本','Revision') }} {{ node.connection_revision ?? '—' }}</span>
        <b>{{ label(node.probe_eligibility.reason) }}</b>
        <strong v-if="node.probe_state !== 'idle'">{{ label(node.probe_state) }}</strong>
      </div>
    </div>
    <div class="decision">
      <div><span>{{ t('当前健康','Current health') }}</span><strong>{{ label(health) }}</strong><small>{{ date(baseline?.observed_at) }}</small></div>
      <div><span>{{ t('当前延迟','Current latency') }}</span><strong>{{ currentLatency(node) ?? '—' }} <small>ms</small></strong></div>
      <div><span>{{ t('当前测速','Current speed') }}</span><strong>{{ speedValue(node.capabilities?.speed) ?? '—' }} <small>KiB/s</small></strong></div>
    </div>
    <p>{{ nextStep }}</p>
    <Notice v-if="stale" tone="warning" @retry="emit('refresh')">{{ t('当前显示上次读取，操作已暂停。','Showing the previous read; actions are paused.') }}</Notice>
    <p v-if="baseline?.stale_reason || baseline?.reason" class="muted">{{ baseline.stale_reason || baseline.reason }}</p>
    <div class="csp-head exit">
      <LongText :text="`${node.server ?? '—'}:${node.port ?? '—'}`" />
      <div class="row">
        <span>{{ t('出口网络类别','Exit network') }}</span><strong>{{ label(networkClass(node)) }}</strong>
        <span v-if="node.network_class_reason">{{ label(node.network_class_reason) }}</span>
      </div>
    </div>
    <details>
      <summary>{{ t('各项测量与平台证据','Measurements and platform evidence') }}</summary>
      <div v-for="{kind,cap} in measurements" :key="kind" class="measure">
        <strong>{{ label(kind) }}</strong>
        <div>
          <div class="row">
            <b :class="{positive:currentState(cap)==='available',negative:currentState(cap)==='error'}">{{ label(currentState(cap)) }}</b>
            <span v-if="cap?.executed === false">{{ t('未执行','Not executed') }}</span>
            <span v-if="cap?.latency_ms && !cap.stale">{{ cap.latency_ms }} ms</span>
            <span v-if="kind === 'geo' && cap?.verdict === 'available' && !cap.stale">{{ cap.region }}</span>
            <span v-if="kind === 'speed' && speedValue(cap) != null">{{ speedValue(cap) }} KiB/s</span>
            <span v-if="kind === 'ip_risk'">{{ t('风险分','Score') }} {{ riskScore(cap) ?? '—' }}</span>
            <span v-if="cap?.risk_source">{{ cap.risk_source.provider }} / {{ cap.risk_source.schema_version }}</span>
            <span v-if="!cap?.stale">{{ cap?.anonymizer_traits?.join(', ') }}</span>
          </div>
          <template v-if="cap">
            <p v-if="cap.stale_reason || cap.reason || cap.failure_stage">{{ cap.stale_reason }} {{ cap.failure_stage }} {{ cap.reason }}</p>
            <p v-if="cap.previous_speed" class="muted">{{ t('仅历史测速','Historical speed only') }} · {{ cap.previous_speed.throughput }} KiB/s · {{ date(cap.previous_speed.observed_at) }} · {{ t('版本','Revision') }} {{ cap.previous_speed.connection_revision ?? '—' }} {{ cap.previous_speed.stale_reason }}</p>
            <details v-if="cap.platforms || cap.summary">
              <summary>{{ cap.stale ? t('已失效的记录','Stale record') : t('检测依据','Check details') }}</summary>
              <p v-if="cap.summary">{{ cap.summary }}</p>
              <PlatformChecks v-if="cap.platforms" :platforms="cap.platforms" />
            </details>
          </template>
        </div>
        <span class="muted">{{ date(cap?.observed_at) }}</span>
      </div>
    </details>
    </section>
    <details v-if="policy" class="csp-panel">
      <summary>{{ t('独立风险策略评估','Separate risk policy assessment') }} · {{ label(policy.decision) }}</summary>
      <p>{{ policy.provider }} · {{ label(policy.status) }} · {{ label(policy.risk_band) }} · {{ label(policy.decision) }} · {{ policy.reason_code }}</p>
      <p>{{ date(policy.observed_at) }} — {{ date(policy.expires_at) }}</p>
    </details>
    <div class="grid context">
    <section class="stack csp-panel">
      <h2>{{ t('当前来源','Current sources') }}</h2>
      <Notice v-if="sourceError" tone="error" @retry="reloadSources">{{ sourceError }}</Notice>
      <template v-else-if="sources">
        <p v-if="!sources.current_sources?.length">{{ t('无当前来源','No current sources') }}</p>
        <div v-for="source in sources.current_sources" :key="source.subscription_id" class="row">
          <RouterLink :to="{name:'subscriptions-detail',params:{id:source.subscription_id}}">{{ source.name || source.subscription_id }}</RouterLink>
          <span>{{ source.enabled ? t('启用','Enabled') : t('停用','Disabled') }}</span>
        </div>
        <details>
          <summary>{{ t('来源历史','Source history') }} · {{ sources.history?.length ?? 0 }} · {{ sources.attribution_status }}</summary>
          <div v-for="(item,i) in history" :key="i" class="section">
            <strong>{{ item.source_label }}</strong> {{ item.source_deleted ? t('来源已删除','Deleted source') : item.source_unmapped ? t('未映射','Unmapped') : '' }} · {{ item.relation_state }} · {{ item.cause }} · {{ item.evidence_kind }}
            <p>{{ date(item.first_observed_at) }} — {{ date(item.last_observed_at) }} · {{ t('版本','Revision') }} {{ item.connection_revision ?? '—' }}</p>
          </div>
          <Pager v-if="sources.history?.length" :page="historyPage" :total="sources.history.length" :page-size="10" @update:page="historyPage=$event" />
        </details>
      </template>
      <p v-else>{{ t('读取来源中…','Loading sources…') }}</p>
    </section>
    <section class="stack csp-panel">
      <h2>{{ t('导出目标兼容性','Export compatibility') }}</h2>
      <div v-for="(target,key) in node.target_compatibility" :key="key">
        <strong>{{ key }}</strong> · {{ label(target.status) }}
        <p v-for="(issue,i) in target.diagnostics" :key="i">{{ issue.code }} · {{ issue.message }}</p>
      </div>
    </section>
    </div>
    <details class="csp-panel" @toggle="historyOpen=($event.target as HTMLDetailsElement).open">
      <summary>{{ t('测量历史','Measurement history') }}</summary>
      <div v-if="historyOpen" class="stack">
      <div class="csp-head"><h2>{{ t('历史观测','Past observations') }}</h2><button :disabled="busy" @click="readHistory()">{{ busy ? t('读取中…','Loading…') : t('刷新记录','Refresh history') }}</button></div>
      <p class="muted">{{ t('仅作为历史记录，不代表当前连接。','Historical observations do not certify the current connection.') }}</p>
      <Notice v-if="obsError" tone="error" @retry="readHistory">{{ obsError }} {{ observations?.page === page ? t('显示上次读取。','Showing previous read.') : '' }}</Notice>
      <template v-if="observations && observations.page === page">
        <p v-if="!observations.total">{{ t('没有历史观测','No observations') }}</p>
        <ObservationEntry v-for="entry in observations.items" :key="entry.id" :entry="entry" />
        <Pager :page="page" :page-size="10" :total="observations.total" :disabled="busy" @update:page="page=$event" />
      </template>
      </div>
    </details>
    <LaunchRun v-if="action" :target-name="node.display_name" :speed="action==='speed'" :ids="[node.logical_id]" @close="action=undefined" @changed="action=undefined;emit('refresh')" />
  </div>
</template>
<style scoped>
.detail { overflow-wrap:anywhere }
.decision { display:grid; grid-template-columns:repeat(3,minmax(0,1fr)); gap:16px }
.decision>div { display:grid; gap:4px; align-content:start }
.decision strong { font-size:22px; font-weight:650; font-variant-numeric:tabular-nums }
.decision small,.decision span { font-size:13px; color:var(--muted); font-weight:400 }
@media(max-width:480px){.decision { grid-template-columns:minmax(0,1fr) minmax(0,1fr); gap:12px }.decision>div:first-child { grid-column:1/-1 }}
.measure { display:grid; grid-template-columns:8rem minmax(0,1fr) auto; gap:16px; padding:12px 0; border-top:1px solid var(--line) }
.measure:last-child { padding-bottom:0 }
.exit { padding:12px; background:var(--bg); border-radius:9px }
.context { align-items:stretch }
.positive { color:var(--success) }
.negative { color:var(--danger) }
summary { cursor:pointer; padding:12px 0 }
@media(max-width:720px){.measure { grid-template-columns:1fr; gap:6px }}
</style>
