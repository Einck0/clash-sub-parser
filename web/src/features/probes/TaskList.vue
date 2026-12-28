<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api, errorText } from '@/api/client'
import { t } from '@/locale'
import { PageHeader, Notice, Toolbar, MultiSelect, Pager, Overlay } from '@/ui'
import { values } from '../nodes/inventory'
import { useListQuery } from '../nodes/listQuery'
import { complete, useRead } from './reads'
import { date, base, kinds, options, label, runStates, type Run, type Batch, type Pool } from './tasks'
import RunProgress from './RunProgress.vue'

const router = useRouter()
const types = ref<string[]>([])
const sources = ref<string[]>([])
const states = ref<string[]>([])
const batches = ref(false)
const search = ref('')
const {page,size,clampTo} = useListQuery({
  read(query) {
    batches.value = query.list === 'batches'
    types.value = batches.value ? [] : values(query.kind)
    sources.value = batches.value ? [] : values(query.source)
    states.value = values(query.state)
    search.value = values(query.search)[0] || ''
  },
  filters: () => ({state:states.value,kind:types.value,source:sources.value,search:search.value || undefined,list:batches.value?'batches':undefined}),
})
const removed = ref(false)
const modal = ref(false)
const triggering = ref(false)
const feedback = ref('')
const failure = ref('')
const {data:pool,error:poolError,busy:poolBusy,refresh:reloadPool} = useRead(signal => api.get<Pool>(`${base}/pool`,{signal}),() => true)
const poolStats = computed(() => [
  {title:t('资产','Inventory'),count:pool.value?.inventory_total},
  {title:t('候选','Candidates'),count:pool.value?.candidate_total},
  {title:t('排队','Queued'),count:pool.value?.queued_waiting_count},
  {title:t('检测中','Running'),count:pool.value?.probing_count},
])
const {data,busy,error,refresh} = useRead(async signal => {
  const batch = batches.value
  const rows = batch ? await complete<Batch>(`${base}/batches`,signal,row => row.id)
    : await complete<Run>(`${base}/runs`,signal,row => row.id)
  return {batch,rows}
},() => !removed.value && !modal.value)
const frozen = shallowRef<(Run|Batch)[]>()
const matches = (row:Run|Batch) => (!states.value.length || states.value.includes(row.state)) && row.id.toLowerCase().includes(search.value.trim().toLowerCase()) &&
  (!('kinds' in row) || ((!types.value.length || row.kinds?.some(kind => types.value.includes(kind))) && (!sources.value.length || sources.value.includes(row.source))))
const hits = computed(() => frozen.value?.filter(matches) ?? [])
const visible = computed(() => hits.value.slice((page.value-1)*size.value,page.value*size.value))
let requested = true
function reload() { requested = true; removed.value = false; void refresh() }
watch(batches,() => { frozen.value = undefined; reload() })
watch(data,response => {
  if (!response || response.batch !== batches.value) return
  const next = response.rows
  const filtered = next.filter(matches)
  if (!requested && (hits.value.length !== filtered.length || hits.value.some((old,index) => old.id !== filtered[index].id))) {
    removed.value = true
    return
  }
  requested = false
  frozen.value = next
})
clampTo(() => frozen.value && hits.value.length)
function reset() { types.value = []; sources.value = []; states.value = []; search.value = '' }
async function trigger() {
  if (triggering.value) return
  triggering.value = true
  feedback.value = failure.value = ''
  try {
    const result = await api.post<{scheduled_nodes:number;scheduled_tasks:number;skipped_nodes:number;no_due_tasks:boolean}>(`${base}/schedule/trigger`)
    feedback.value = result.no_due_tasks ? t('没有到期项目。','Nothing is due.') : t(`已调度 ${result.scheduled_nodes} 个节点、${result.scheduled_tasks} 项，跳过 ${result.skipped_nodes} 个节点。`, `Scheduled ${result.scheduled_tasks} checks across ${result.scheduled_nodes} nodes; skipped ${result.skipped_nodes} nodes.`)
    modal.value = false
    reload()
    void reloadPool()
  } catch (cause) { failure.value = errorText(cause) }
  finally { triggering.value = false }
}
</script>
<template>
  <div class="stack">
    <PageHeader :title="t('探测','Probes')" :description="t('任务进度按执行项统计，不代表节点可用性。','Progress counts execution items, not healthy nodes.')">
      <RouterLink :to="{name:'probes-detail',params:{id:'schedule'}}">{{ t('周期配置','Schedule') }}</RouterLink>
      <button @click="failure='';modal=true">{{ t('检查到期项目','Check due items') }}</button>
      <button class="primary" @click="router.push({name:'nodes'})">{{ t('选择节点探测','Choose nodes') }}</button>
    </PageHeader>
    <Notice v-if="feedback">{{ feedback }}</Notice>
    <Notice v-if="poolError" tone="error" @retry="reloadPool">{{ poolError }} {{ pool ? t('显示上次读取的探测池。','Showing previous pool data.') : '' }}</Notice>
    <section class="pool csp-panel stack" :aria-busy="poolBusy">
      <h2>{{ t('当前探测池','Live pool') }}</h2>
      <div class="stats">
        <div v-for="(stat,i) in poolStats" :key="i">
          <span class="muted">{{ stat.title }}</span>
          <strong class="csp-metric">{{ stat.count ?? '—' }}</strong>
        </div>
      </div>
      <div class="row muted"><span>{{ t('健康','Healthy') }} {{ pool?.healthy_count ?? '—' }}</span><span>{{ t('降级','Degraded') }} {{ pool?.degraded_count ?? '—' }}</span><span>{{ t('不可用','Unavailable') }} {{ pool?.unavailable_count ?? '—' }}</span><span>{{ t('未知','Unknown') }} {{ pool?.undetermined_count ?? '—' }}</span><span>{{ t('未测','Untested') }} {{ pool?.untested_count ?? '—' }}</span></div>
    </section>
    <div class="csp-head">
      <h2>{{ batches ? t('周期批次','Batches') : t('探测任务','Probe runs') }} · {{ frozen ? hits.length : '—' }}</h2>
      <button :disabled="busy || poolBusy" @click="reload();reloadPool()">{{ busy && frozen ? t('刷新中…','Refreshing…') : t('刷新','Refresh') }}</button>
    </div>
    <Toolbar :count="types.length + sources.length">
      <select v-model="batches" @change="reset" :aria-label="t('任务列表','Task list')"><option :value="false">{{ t('探测任务','Probe runs') }}</option><option :value="true">{{ t('周期批次','Batches') }}</option></select>
      <input v-model="search" type="search" :aria-label="t('查找编号','Find ID')" :placeholder="t('查找编号','Find ID')">
      <MultiSelect v-model="states" :label="t('状态','State')" :options="options(batches ? ['pending', ...runStates.slice(1)] : runStates)" />
      <button class="ghost" @click="reset">{{ t('重置','Reset') }}</button>
      <template v-if="!batches" #filters>
        <MultiSelect v-model="types" :label="t('检测项目','Check types')" :options="options(kinds)" />
        <MultiSelect v-model="sources" :label="t('来源','Source')" :options="options(['periodic','manual','maintenance','unknown'])" />
      </template>
    </Toolbar>
    <Notice v-if="removed" @retry="reload">{{ t('任务列表已变化，刷新查看。','Tasks changed. Refresh to update.') }}</Notice>
    <Notice v-if="error" tone="error" @retry="reload">{{ error }} {{ frozen ? t('显示上次读取的列表。','Showing previous list.') : '' }}</Notice>
    <p v-if="busy && !frozen" role="status">{{ t('读取任务中…','Loading tasks…') }}</p>
    <p v-else-if="frozen && !hits.length">{{ frozen.length ? t('没有匹配的任务','No matching tasks') : t('暂无任务','No tasks yet') }}</p>
    <div v-else-if="visible.length" class="csp-list tasks">
      <div class="task heading muted">
        <span>{{ t('创建时间 / 编号','Created / ID') }}</span><span>{{ t('执行状态','State') }}</span>
        <span>{{ batches ? t('规模','Scope') : t('来源 / 检测项目','Source / checks') }}</span><span>{{ t('进度','Progress') }}</span>
      </div>
      <TransitionGroup name="task">
      <div v-for="row in visible" :key="row.id" class="task" :data-anchor="row.id">
        <div class="identity">
          <RouterLink :to="'counts' in row ? {name:'probes-action',params:{id:row.id,action:'batch'}} : {name:'probes-detail',params:{id:row.id}}">{{ date(row.created_at) }} · {{ t('详情','Details') }}</RouterLink>
          <span class="mono muted" :title="row.id">{{ row.id }}</span>
        </div>
        <strong :class="{failure:row.state==='failed',active:row.state==='running'}">{{ label(row.state) }}</strong>
        <template v-if="'counts' in row">
          <span>{{ row.counts.total_nodes }} {{ t('节点','nodes') }}</span>
          <span>{{ t('已完成任务','Runs finished') }} {{ row.counts.completed_runs }} / {{ row.counts.dispatched_runs }}</span>
        </template>
        <template v-else>
          <div>{{ label(row.source) }} · {{ row.kinds?.map(label).join(' / ') || '—' }}</div>
          <RunProgress :run="row" />
        </template>
      </div>
      </TransitionGroup>
    </div>
    <Pager :page="page" :page-size="size" :total="hits.length" @update:page="page=$event" />
    <Overlay kind="dialog" :open="modal" :busy="triggering" :title="t('检查到期项目','Check due items')" @close="modal=false">
      <p>{{ t('按当前周期配置调度到期项目。任务列表的筛选不限制调度范围。','Schedule due items using the current configuration. Task filters do not limit this operation.') }}</p>
      <Notice v-if="failure" tone="error">{{ failure }}</Notice>
      <template #footer><button :disabled="triggering" @click="modal=false">{{ t('取消','Cancel') }}</button><button class="primary" :disabled="triggering" @click="trigger">{{ t('确认调度','Schedule now') }}</button></template>
    </Overlay>
  </div>
</template>
<style scoped>
.pool { font-variant-numeric:tabular-nums; overflow-wrap:anywhere }
.pool .row { gap:8px 24px; border-top:1px solid var(--line); padding-top:12px }
.stats { display:grid; grid-template-columns:repeat(4,minmax(0,1fr)); gap:16px }
.stats strong { display:block; font-size:clamp(24px,3vw,36px); margin-top:4px }
.tasks { container-type:inline-size }
.task { display:grid; grid-template-columns:minmax(0,1.2fr) 6rem minmax(0,1fr) minmax(0,1fr); gap:16px; align-items:center; padding:12px 16px; overflow-wrap:anywhere }
.task + .task { border-top:1px solid var(--line) }
.heading { font-size:13px }
.identity a { font-weight:600 }
.identity span { display:block; white-space:nowrap; text-overflow:ellipsis; overflow:hidden; margin-top:4px }
.failure { color:var(--danger) }
.active { color:var(--accent) }
@media(prefers-reduced-motion:no-preference){.task-move { transition:transform var(--motion-enter) var(--ease-out) }}
@media(max-width:580px){.stats { grid-template-columns:repeat(2,minmax(0,1fr)) }}
@container(max-width:46rem){.task { grid-template-columns:minmax(0,1fr) auto; gap:8px }.task > :nth-child(n+3){grid-column:1/-1}.heading { display:none }}
</style>
