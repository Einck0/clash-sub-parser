<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useListQuery } from '../nodes/listQuery'
import { api } from '@/api/client'
import { t } from '@/locale'
import { Notice, Toolbar, MultiSelect, Pager } from '@/ui'
import { values } from '../nodes/inventory'
import { complete, useRead, type Page } from './reads'
import { active, date, kinds, options, label, itemStates, verdicts, type Item, type Run, type Observation } from './tasks'
import PlatformChecks from './PlatformChecks.vue'
import ObservationEntry from './ObservationEntry.vue'

const props = defineProps<{url:string;run:Run;tick:number}>()
const types = ref<string[]>([])
const states = ref<string[]>([])
const results = ref<string[]>([])
const observations = ref(false)
const {page,size,clampTo} = useListQuery({
  read(query) {
    observations.value = !props.run.progress_available || query.view === 'observations'
    types.value = values(query.kind)
    states.value = observations.value ? [] : values(query.state)
    results.value = values(query.verdict)
  },
  filters: () => ({view:observations.value ? 'observations' : undefined,kind:types.value,state:states.value,verdict:results.value}),
})
const filtered = computed(() => !!(types.value.length || results.value.length || states.value.length))
const path = computed(() => `${props.url}/${observations.value ? 'observations' : 'items'}`)
// Filters on a complete plan are local. Only a partial server page depends on pagination.
const source = computed(() => filtered.value ? `${path.value}:all` : `${path.value}:${page.value}:${size.value}`)
const changed = ref(false)
const {data,error,busy,refresh,isPending} = useRead(async signal => {
  const url = path.value
  const key = source.value
  if (filtered.value) {
    const items = await complete<Item|Observation>(url,signal,row => row.id)
    return {url,key,items,total:items.length,whole:true}
  }
  const result = await api.get<Page<Item|Observation>>(url,{params:{page:page.value,page_size:size.value},signal})
  return {url,key,items:result.items,total:result.total,whole:result.page === 1 && result.total === result.items.length}
},() => !changed.value && !filtered.value && !observations.value && active(props.run.state))
const snapshot = computed(() => {
  const result = data.value
  if (!result || result.url !== path.value) return
  if (!result.whole) return result.key === source.value ? result : undefined
  const rows = result.items.filter(row => (!types.value.length || types.value.includes(row.kind)) &&
    (!states.value.length || ('state' in row && states.value.includes(row.state))) &&
    (!results.value.length || (row.verdict && results.value.includes(row.verdict))))
  return {items:rows.slice((page.value-1)*size.value,page.value*size.value),total:rows.length}
})
clampTo(() => snapshot.value?.total)
function reload() { changed.value = false; void refresh() }
function reset() { types.value = []; states.value = []; results.value = [] }
watch(source,() => {
  if (data.value?.whole && data.value.url === path.value && !isPending() && !error.value) return
  reload()
})
watch(() => props.tick,reload)
watch(() => props.run.state,(state,previous) => {
  if (active(previous) && !active(state)) {
    if (filtered.value || observations.value) changed.value = true
    else reload()
  }
})
</script>
<template>
  <section class="stack evidence">
    <div class="csp-head">
      <h2>{{ observations ? t('已保存的测量','Saved observations') : t('执行明细','Execution items') }} · {{ snapshot?.total ?? '—' }}</h2>
      <button :disabled="busy" @click="reload">{{ busy && snapshot ? t('刷新中…','Refreshing…') : t('刷新明细','Refresh items') }}</button>
    </div>
    <Toolbar :count="states.length + types.length + results.length">
      <select v-model="observations" @change="reset" :aria-label="t('查看内容','View')">
        <option :value="false" :disabled="!run.progress_available">{{ t('执行明细','Execution items') }}</option>
        <option :value="true">{{ t('已保存的测量','Saved observations') }}</option>
      </select>
      <button class="ghost" @click="reset">{{ t('重置','Reset') }}</button>
      <template #filters>
        <MultiSelect v-model="types" :label="t('检测项目','Checks')" :options="options(kinds)" />
        <MultiSelect v-if="!observations" v-model="states" :label="t('执行状态','Execution state')" :options="options(itemStates)" />
        <MultiSelect v-model="results" :label="t('检测结果','Verdict')" :options="options(verdicts)" />
      </template>
    </Toolbar>
    <p v-if="(filtered || observations) && active(run.state)" class="muted">{{ t('明细为读取时的快照。刷新查看最新记录。','Items are a snapshot. Refresh to see new results.') }}</p>
    <Notice v-if="changed" @retry="reload">{{ t('任务已结束，请刷新明细。','Run ended. Refresh these results.') }}</Notice>
    <Notice v-if="error" tone="error" @retry="reload">{{ error }}</Notice>
    <p v-if="busy && !snapshot" role="status">{{ t('读取明细中…','Loading items…') }}</p>
    <p v-if="snapshot && !snapshot.total">{{ filtered ? t('没有匹配结果','No matches') : t('暂无记录','No records yet') }}</p>
    <div v-if="snapshot?.items.length" class="csp-list">
    <div v-for="entry in snapshot.items" :key="entry.id" class="entry" :data-anchor="entry.id">
      <ObservationEntry v-if="'observed_at' in entry" :entry="entry" />
      <div v-else class="item">
        <div>
          <RouterLink :to="{name:'nodes-detail',params:{id:entry.node_logical_id}}">{{ entry.node_logical_id }}</RouterLink>
          <p class="muted">{{ t('连接版本','Revision') }} {{ entry.connection_revision ?? '—' }} · {{ label(entry.kind) }}</p>
        </div>
        <div>
          <strong>{{ label(entry.state) }}</strong>
          <p>{{ date(entry.finished_at || entry.started_at) }}</p>
        </div>
        <div>
          <strong>{{ entry.verdict ? label(entry.verdict) : t('无检测结论','No verdict') }}</strong>
          <p>{{ entry.reason }} {{ entry.observation_reason }}</p>
          <p v-if="entry.result_error" class="failure">{{ t('结果处理失败','Result processing failed') }} · {{ entry.result_error }}</p>
          <details v-if="entry.platforms"><summary>{{ t('平台结果','Platform results') }}</summary><PlatformChecks :platforms="entry.platforms" /></details>
        </div>
      </div>
    </div>
    </div>
    <Pager :page="page" :page-size="size" :total="snapshot?.total ?? 0" :disabled="busy" @update:page="page=$event" />
  </section>
</template>
<style scoped>
.evidence { margin-top:12px }
.entry { padding:12px 16px; overflow-wrap:anywhere }
.entry + .entry { border-top:1px solid var(--line) }
.item { display:grid; grid-template-columns:minmax(0,1.4fr) minmax(0,1fr) minmax(0,1.3fr); gap:16px }
.item p { margin:4px 0 }
.failure { color:var(--danger) }
summary { padding:12px 0; cursor:pointer }
@media(max-width:740px){.item { grid-template-columns:1fr; gap:8px }}
</style>
