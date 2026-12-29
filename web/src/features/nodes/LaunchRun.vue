<script lang="ts">
// In-memory only: reopening a dismissed dialog must not create a new request
// for a plan whose submission outcome is still unknown.
const submissions = new Map<string,{key:string;state:'sending'|'unknown'|'complete';runId?:string}>()
</script>
<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ApiError, api, errorText } from '@/api/client'
import { t } from '@/locale'
import { Notice, Overlay } from '@/ui'
import { useRead } from '../probes/reads'
import { base, buildRun, kinds, label, planSize } from '../probes/tasks'
import { collectRange, path, type Filters } from './inventory'
import { type Detail, eligible } from './evidence'

const props = defineProps<{ids:string[]; range?:Filters; total?:number; speed?:boolean; targetName?:string}>()
const emit = defineEmits<{close:[];changed:[]}>()
const router = useRouter()
const chosen = ref<string[]>([])
const {data:defaults,busy:loading,error:readError,refresh:retryRead} = useRead(async signal => {
  const saved = props.speed ? ['speed'] : (await api.get<{kinds:string[]}>(`${base}/schedule`,{signal})).kinds
  if (!Array.isArray(saved) || !saved.length || new Set(saved).size !== saved.length || saved.some(kind => !kinds.includes(kind))) throw Error('invalid_probe_schedule_kinds')
  if (!signal.aborted) chosen.value = [...saved]
  return saved
})
const count = computed(() => planSize(props.ids.length,chosen.value))
const stage = ref<'ready'|'checking'|'sending'|'changed'|'unknown'|'complete'>('ready')
const runId = ref('')
const trafficConfirmed = ref(false)
const busy = computed(() => stage.value === 'checking' || stage.value === 'sending')
const error = ref('')
const request = new AbortController()
function cancel() { request.abort() }
defineExpose({cancel})
onBeforeUnmount(cancel)
// A key identifies one exact plan, never a different selection or check set.
let retry: {key:string; signature:string} | undefined
async function verify() {
  const signal = request.signal
  if (props.range) {
    const now = await collectRange(props.range, signal)
    const ids = new Set(now.ids)
    return now.total === props.total && ids.size === props.ids.length && props.ids.every(id => ids.has(id))
  }
  // Admission will also recheck the entire selection atomically on the server.
  for (let i=0; i<props.ids.length; i+=5) {
    if (signal.aborted) return false
    const batch = props.ids.slice(i,i+5)
    const results = await Promise.all(batch.map(id => api.get<Detail>(`${path}/${encodeURIComponent(id)}`,{signal})))
    if (results.some(({node},index) => node.logical_id !== batch[index] || !eligible(node))) return false
  }
  return true
}
async function submit() {
  if (!defaults.value || busy.value || stage.value !== 'ready' || !chosen.value.length || count.value > 10000 || (chosen.value.includes('speed') && !trafficConfirmed.value)) return
  error.value = ''
  stage.value = 'checking'
  try {
    const body = buildRun([...props.ids].sort(),[...chosen.value].sort(),!!props.speed)
    const signature = JSON.stringify(body)
    const prior = submissions.get(signature)
    if (prior?.state === 'complete' && prior.runId) { submissions.delete(signature); runId.value = prior.runId; stage.value = 'complete'; return }
    if (prior) { stage.value = 'unknown'; return }
    if (!await verify()) { stage.value = 'changed'; return }
    if (request.signal.aborted) return
    // Another confirmation may have passed its read before this one finished.
    if (submissions.has(signature)) { stage.value = 'unknown'; return }
    stage.value = 'sending'
    if (retry?.signature !== signature) retry = {signature,key:crypto.getRandomValues(new Uint32Array(4)).join('-')}
    submissions.set(signature,{key:retry.key,state:'sending'})
    let result:{run_id:string}
    try {
      result = await api.post<{run_id:string}>(`${base}/runs`,body,{headers:{'Idempotency-Key':retry.key}})
      if (!result?.run_id) throw Error('missing_run_id')
    } catch (cause) {
      const ambiguous = !(cause instanceof ApiError) || cause.status === 0 || cause.status >= 500 || cause.code === 'invalid_response'
      if (ambiguous) { submissions.set(signature,{key:retry.key,state:'unknown'}); stage.value = 'unknown' }
      else { submissions.delete(signature); stage.value = 'ready'; error.value = errorText(cause) }
      return
    }
    if (request.signal.aborted) submissions.set(signature,{key:retry.key,state:'complete',runId:result.run_id})
    else submissions.delete(signature)
    stage.value = 'complete'
    runId.value = result.run_id
    if (!request.signal.aborted) await router.push({name:'probes-detail',params:{id:result.run_id}})
  } catch (cause) {
    error.value = errorText(cause)
    if (stage.value === 'checking') stage.value = 'ready'
  }
}
</script>
<template>
  <Overlay open kind="dialog" :busy="stage === 'sending'" :title="speed ? t('单节点测速','Speed test') : t('开始探测','Start a probe')" @close="emit('close')">
    <div class="stack">
      <div class="target">
        <b v-if="targetName">{{ targetName }}</b>
        <span>{{ range ? t('全部匹配','All matching') : t('明确选中','Explicit selection') }} · {{ ids.length }} {{ t('个可探测节点','eligible nodes') }}</span>
        <span v-if="total!==undefined">{{ t('匹配','Matches') }} {{ total }} · {{ t('排除','Excluded') }} {{ total-ids.length }}</span>
      </div>
      <Notice v-if="readError" tone="error" @retry="retryRead">{{ t('无法读取已保存的检测项目。','Unable to read saved checks.') }} {{ readError }}</Notice>
      <p v-else-if="loading" role="status">{{ t('读取检测项目中…','Reading checks…') }}</p>
      <fieldset v-if="!speed && defaults" :disabled="busy || stage !== 'ready'">
        <legend>{{ t('检测项目','Checks') }}</legend>
        <label v-for="kind in kinds" :key="kind"><input v-model="chosen" type="checkbox" :value="kind">{{ label(kind) }}</label>
      </fieldset>
      <p v-if="defaults && chosen.length">{{ t('包含必需的连通性检测，预计执行项','Includes required connectivity checks. Planned items') }}: {{ count }}</p>
      <label v-if="chosen.includes('speed')" class="traffic"><input v-model="trafficConfirmed" type="checkbox" :disabled="busy || stage !== 'ready'">{{ t('我确认测速将消耗所选节点的流量。','I confirm speed tests will consume traffic on the selected nodes.') }}</label>
      <Notice v-if="stage==='unknown'" tone="warning">{{ t('提交结果未知，未重发。请先核对任务列表；关闭或重新打开此计划也不会重发。','Submission outcome unknown. Nothing was resent. Check the task list first; reopening this plan will not resend it.') }} <RouterLink :to="{name:'probes'}">{{ t('查看任务列表','Open task list') }}</RouterLink></Notice>
      <Notice v-if="stage==='complete'">{{ t('任务已创建。','Task created.') }} <RouterLink :to="{name:'probes-detail',params:{id:runId}}">{{ t('查看任务','View task') }}</RouterLink></Notice>
      <Notice v-if="count > 10000" tone="error">{{ t('超出单次 10,000 项上限，请减少节点或检测项目。','Over 10,000 items. Select fewer nodes or checks.') }}</Notice>
      <Notice v-if="stage === 'changed'" tone="warning">{{ t('范围或资格已变化，未提交。请重新选择。','Scope or eligibility changed. Nothing submitted. Select again.') }}</Notice>
      <Notice v-if="error" tone="error">{{ error }} {{ t('请核对任务列表后再试。','Check the task list before retrying.') }}</Notice>
    </div>
    <template #footer>
      <button :disabled="stage === 'sending'" @click="emit('close')">{{ t('取消','Cancel') }}</button>
      <button v-if="stage === 'changed'" class="primary" @click="emit('changed')">{{ t('刷新范围','Refresh scope') }}</button>
      <button v-else-if="stage==='ready' || busy" class="primary" :disabled="!defaults || busy || !chosen.length || !ids.length || count > 10000 || (chosen.includes('speed') && !trafficConfirmed)" @click="submit">{{ stage === 'checking' ? t('复核资格中','Checking eligibility') : stage === 'sending' ? t('提交中','Submitting') : t('确认提交','Submit') }}</button>
    </template>
  </Overlay>
</template>
<style scoped>
.target { display:grid; gap:4px; overflow-wrap:anywhere }
fieldset { min-width:0; margin:0; padding:0; border:0; display:grid; gap:8px; grid-template-columns:repeat(auto-fit,minmax(min(100%,9rem),1fr)) }
legend { padding-bottom:8px; font-weight:650 }
label { display:flex; align-items:center; gap:8px; min-height:44px; padding:8px 12px; border:1px solid var(--line); border-radius:9px }
label:has(:checked) { background:var(--active); border-color:var(--accent); color:var(--accent) }
</style>
