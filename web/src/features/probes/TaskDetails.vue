<script setup lang="ts">
import { ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, errorText } from '@/api/client'
import { t } from '@/locale'
import { backToList } from '@/router'
import { PageHeader, Notice, Overlay } from '@/ui'
import { base, active, date, label, type Run, type Batch } from './tasks'
import { useRead } from './reads'
import RunProgress from './RunProgress.vue'
import TaskEvidence from './TaskEvidence.vue'

const props = defineProps<{id:string;batch:boolean}>()
const router = useRouter()
const route = useRoute()
const url = `${base}/${props.batch ? 'batches' : 'runs'}/${encodeURIComponent(props.id)}`
const confirm = ref(false)
const busy = ref(false)
const failure = ref('')
const running = ref(false)
const {data,error,refresh} = useRead(signal => api.get<Run|Batch>(url,{signal}),() => running.value && !confirm.value, () => 2000)
watch(data,current => { running.value = !!current && active(current.state) })
const tick = ref(0)
function reload() { void refresh(); tick.value++ }
async function cancel() {
  if (busy.value || !running.value) return
  busy.value = true
  try {
    await api.post(`${url}/cancel`)
    confirm.value = false
    reload()
  } catch (cause) { failure.value = errorText(cause) }
  finally { busy.value = false }
}
function openTask(id:string) { void router.push({name:'probes-detail',params:{id}}) }
</script>
<template>
  <div class="stack task">
    <PageHeader :title="batch ? t('周期批次','Periodic batch') : t('探测任务','Probe run')" :description="String(route.params.id)">
      <button @click="backToList()">{{ t('任务列表','Task list') }}</button>
      <button @click="reload">{{ t('刷新','Refresh') }}</button>
      <button v-if="running" class="danger" :disabled="!!error" @click="failure='';confirm=true">{{ batch ? t('取消批次','Cancel batch') : t('取消任务','Cancel run') }}</button>
    </PageHeader>
    <Notice v-if="error" tone="error" @retry="reload">{{ error }} {{ data ? t('正在显示上次读取的进度。','Showing last known progress.') : '' }}</Notice>
    <p v-if="!data && !error" role="status">{{ t('读取任务中…','Loading task…') }}</p>
    <div v-if="data" class="stack csp-panel overview">
      <div class="csp-head"><h2 :class="{failed:data.state==='failed'}">{{ label(data.state) }}</h2><span class="muted">{{ t('创建于','Created') }} {{ date(data.created_at) }}</span></div>
    <template v-if="'counts' in data">
      <div class="row">
        <span>{{ t('配置版本','Generation') }} {{ data.generation }}</span>
        <span>{{ t('窗口','Window') }} {{ date(data.window_at) }}</span>
        <span>{{ t('总节点','Nodes') }} {{ data.counts.total_nodes }}</span>
        <span>{{ t('跳过节点','Skipped nodes') }} {{ data.counts.skipped_nodes }}</span>
        <span>{{ t('已结束任务','Finished runs') }} {{ data.counts.completed_runs }}/{{ data.counts.dispatched_runs }}</span>
      </div>
      <Notice v-if="data.redacted_error" tone="error">{{ data.redacted_error }}</Notice>
      <h2>{{ t('关联任务','Related runs') }}</h2>
      <p v-if="!data.run_ids?.length">{{ t('没有关联任务','No associated runs') }}</p>
      <div v-for="runId in data.run_ids" :key="runId" class="csp-head related">
        <span class="mono">{{ runId }}</span><button @click="openTask(runId)">{{ t('查看任务','View run') }}</button>
      </div>
    </template>
    <template v-else>
      <div class="row">
        <span>{{ label(data.source) }}</span><span>{{ data.kinds?.map(label).join(' / ') || '—' }}</span>
        <span>{{ t('目标节点','Target nodes') }} {{ data.progress_available ? data.target_node_count : '—' }}</span>
        <span>{{ t('截止','Deadline') }} {{ date(data.deadline_at) }}</span>
      </div>
      <RunProgress :run="data" full />
      <Notice v-if="data.failure_reason" tone="error">{{ t('任务失败原因','Run failure') }}: {{ data.failure_reason }}</Notice>
      <Notice v-if="data.execution_note" tone="warning">{{ data.execution_note }}</Notice>
      <p class="muted">{{ t('执行完成不等于检测通过。请核对各节点的结果与保存状态。','Execution completion is not a passing verdict. Check individual results and save status.') }}</p>
    </template>
    </div>
    <TaskEvidence v-if="data && 'kinds' in data" :url="url" :run="data" :tick="tick" />
    <Overlay :open="confirm" :busy="busy" kind="dialog" :title="t('确认停止执行？','Stop execution?')" @close="confirm=false">
      <p>{{ batch ? t('该批次下所有尚未完成的任务都将取消，已完成的执行项不会撤销。','All unfinished runs in this batch will be cancelled. Completed checks are retained.') : t('已完成的执行项不会撤销。','Completed checks will not be undone.') }}</p>
      <Notice v-if="failure" tone="error">{{ failure }}</Notice>
      <template #footer>
        <button :disabled="busy" @click="confirm=false">{{ t('继续执行','Keep running') }}</button>
        <button class="danger" :disabled="busy" @click="cancel">{{ t('确认停止','Stop') }}</button>
      </template>
    </Overlay>
  </div>
</template>
<style scoped>
.task { overflow-wrap:anywhere; font-variant-numeric:tabular-nums }
.overview .row { gap:8px 24px }
.related { padding-top:8px; border-top:1px solid var(--line) }
.failed { color:var(--danger) }
</style>
