<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api, errorText } from '@/api/client'
import { t } from '@/locale'
import { backToList } from '@/router'
import { useDraft, confirmDiscard } from '@/draft'
import { Notice, PageHeader } from '@/ui'
import { useRead } from './reads'
import { base, date, kinds, label } from './tasks'

interface Schedule {
  generation:number; updated_at:string; next_due_at?:string; enabled:boolean; kinds:string[]; kind_intervals_seconds:Record<string,number>
}
const path = `${base}/schedule`
const {data, busy, error, refresh} = useRead(signal => api.get<Schedule>(path,{signal}))
const draft = ref<Schedule>()
const writing = ref(false)
const failure = ref('')
const success = ref(false)
const dirty = computed(() => !!draft.value && JSON.stringify(data.value) !== JSON.stringify(draft.value))
watch(data, current => {
  if (current) draft.value = {...current,kinds:[...current.kinds],kind_intervals_seconds:{...current.kind_intervals_seconds}}
})
useDraft(() => dirty.value)
function reload() {
  if (dirty.value && !confirmDiscard()) return
  success.value = false
  failure.value = ''
  void refresh()
}
async function save() {
  if (writing.value || !dirty.value || !draft.value?.kinds.length || busy.value) return
  writing.value = true
  success.value = false
  failure.value = ''
  try {
    const latest = await api.get<Schedule>(path)
    if (latest.generation !== data.value?.generation) {
      failure.value = t('配置已被修改。草稿保留，请核对后重新读取。','Configuration changed. Your draft is intact. Review and reload.')
      return
    }
    const {enabled,kinds,kind_intervals_seconds} = draft.value
    data.value = await api.put<Schedule>(path,{enabled,kinds,kind_intervals_seconds})
    success.value = true
  } catch (cause) { failure.value = errorText(cause) }
  finally { writing.value = false }
}
</script>
<template>
  <form class="stack" @submit.prevent="save">
    <PageHeader :title="t('周期探测配置','Probe schedule')" :description="t('独立设置每项检查的周期。启用或更改后，服务会核对到期任务。','Set each interval independently. Enabling or editing prompts a scan for due work.')">
      <button type="button" :disabled="writing" @click="backToList()">{{ t('返回探测','Back to probes') }}</button>
      <button type="button" :disabled="busy || writing" @click="reload">{{ t('重新读取','Reload') }}</button>
      <button class="primary" :disabled="!dirty || !draft?.kinds.length || busy || writing">{{ writing ? t('保存中','Saving') : t('保存配置','Save schedule') }}</button>
    </PageHeader>
    <Notice v-if="error || failure" tone="error">{{ error || failure }}</Notice>
    <Notice v-if="success && !dirty" tone="success">{{ t('已保存。','Saved.') }}</Notice>
    <template v-if="draft">
      <div class="csp-head muted"><span>{{ t('已保存版本','Saved revision') }} {{ data?.generation }} · {{ data?.enabled ? t('已启用','Enabled') : t('已停用','Disabled') }}</span><span>{{ t('下次调度','Next due') }} {{ date(data?.next_due_at) }}</span></div>
      <fieldset class="csp-panel" :disabled="busy || writing">
        <legend>{{ t('周期与项目','Intervals and checks') }}</legend>
        <div class="csp-head">
          <label class="row"><input v-model="draft.enabled" type="checkbox"><b>{{ t('启用周期探测','Enable periodic probing') }}</b></label>
          <span class="muted">{{ t('间隔范围为 60 至 604800 秒','Intervals: 60–604800 seconds') }}</span>
        </div>
        <div v-for="kind in kinds" :key="kind" class="setting">
          <label class="row"><input v-model="draft.kinds" type="checkbox" :value="kind">{{ label(kind) }}</label>
          <label class="row"><input v-model.number="draft.kind_intervals_seconds[kind]" :aria-label="`${label(kind)} ${t('间隔秒数','interval in seconds')}`" type="number" min="60" max="604800" step="1" required>{{ t('秒','sec') }}</label>
        </div>
      </fieldset>
      <Notice v-if="!draft.kinds.length" tone="warning">{{ t('至少选择一个项目。','Select at least one check.') }}</Notice>
      <Notice v-if="draft.kinds.includes('speed')" tone="warning">{{ t('周期测速会使用节点流量。','Periodic speed checks consume node traffic.') }}</Notice>
    </template>
    <p v-else-if="busy" role="status">{{ t('读取配置中…','Loading schedule…') }}</p>
  </form>
</template>
<style scoped>
form { max-width:60rem; overflow-wrap:anywhere }
fieldset { margin:0; min-width:0; border-radius:16px }
legend { font-size:1.0625rem; font-weight:650; padding:0 8px }
.setting { display:flex; justify-content:space-between; gap:8px; flex-wrap:wrap; padding:12px 0; border-top:1px solid var(--line) }
.setting:last-child { padding-bottom:0 }
.csp-head { margin-bottom:8px }
label { min-height:44px }
input[type=number] { width:9rem }
</style>
