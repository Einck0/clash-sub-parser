<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api, errorText } from '@/api/client'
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
const stage = ref<'ready'|'checking'|'sending'|'changed'>('ready')
const busy = computed(() => stage.value === 'checking' || stage.value === 'sending')
const error = ref('')
const request = new AbortController()
function cancel() { request.abort() }
defineExpose({cancel})
onBeforeUnmount(cancel)
// Keep the same key for an ambiguous transport failure, not for a different plan.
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
  if (!defaults.value || busy.value || stage.value === 'changed' || !chosen.value.length || count.value > 10000) return
  error.value = ''
  stage.value = 'checking'
  try {
    const body = buildRun(props.ids,chosen.value,!!props.speed)
    if (!await verify()) { stage.value = 'changed'; return }
    if (request.signal.aborted) return
    stage.value = 'sending'
    const signature = JSON.stringify(body)
    if (retry?.signature !== signature) retry = {signature,key:crypto.getRandomValues(new Uint32Array(4)).join('-')}
    const result = await api.post<{run_id:string}>(`${base}/runs`,body,{headers:{'Idempotency-Key':retry.key}})
    if (!request.signal.aborted) await router.push({name:'probes-detail',params:{id:result.run_id}})
  } catch (cause) {
    error.value = errorText(cause)
    stage.value = 'ready'
  }
}
</script>
<template>
  <Overlay open kind="dialog" :busy="stage === 'sending'" :title="speed ? t('单节点测速','Speed test') : t('开始探测','Start a probe')" @close="emit('close')">
    <div class="stack">
      <div class="target">
        <b v-if="targetName">{{ targetName }}</b>
        <span>{{ range ? t('全部匹配','All matching') : t('明确选中','Explicit selection') }} · {{ ids.length }} {{ t('个可探测节点','eligible nodes') }}</span>
      </div>
      <Notice v-if="readError" tone="error" @retry="retryRead">{{ t('无法读取已保存的检测项目。','Unable to read saved checks.') }} {{ readError }}</Notice>
      <p v-else-if="loading" role="status">{{ t('读取检测项目中…','Reading checks…') }}</p>
      <fieldset v-if="!speed && defaults" :disabled="busy || stage === 'changed'">
        <legend>{{ t('检测项目','Checks') }}</legend>
        <label v-for="kind in kinds" :key="kind"><input v-model="chosen" type="checkbox" :value="kind">{{ label(kind) }}</label>
      </fieldset>
      <p v-if="defaults && chosen.length">{{ t('包含必需的连通性检测，预计执行项','Includes required connectivity checks. Planned items') }}: {{ count }}</p>
      <Notice v-if="chosen.includes('speed')" tone="warning">{{ t('测速会消耗节点流量。','Speed tests consume node traffic.') }}</Notice>
      <Notice v-if="count > 10000" tone="error">{{ t('超出单次 10,000 项上限，请减少节点或检测项目。','Over 10,000 items. Select fewer nodes or checks.') }}</Notice>
      <Notice v-if="stage === 'changed'" tone="warning">{{ t('范围或资格已变化，未提交。请重新选择。','Scope or eligibility changed. Nothing submitted. Select again.') }}</Notice>
      <Notice v-if="error" tone="error">{{ error }} {{ t('请核对任务列表后再试。','Check the task list before retrying.') }}</Notice>
    </div>
    <template #footer>
      <button :disabled="stage === 'sending'" @click="emit('close')">{{ t('取消','Cancel') }}</button>
      <button v-if="stage === 'changed'" class="primary" @click="emit('changed')">{{ t('刷新范围','Refresh scope') }}</button>
      <button v-else class="primary" :disabled="!defaults || busy || !chosen.length || !ids.length || count > 10000" @click="submit">{{ stage === 'checking' ? t('复核资格中','Checking eligibility') : stage === 'sending' ? t('提交中','Submitting') : t('确认提交','Submit') }}</button>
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
