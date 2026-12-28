<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, shallowRef, watch } from 'vue'
import { api, errorText } from '@/api/client'
import { t } from '@/locale'
import { confirmDiscard, useDraft } from '@/draft'
import { Notice, Overlay, Pager } from '@/ui'
import NodeFilters from '../nodes/NodeFilters.vue'
import { activeFilters, path, readQuery, type NodePage } from '../nodes/inventory'
import { useRead } from '../probes/reads'
import { label } from '../probes/tasks'
import type { Source } from './model'

const props = defineProps<{replace: boolean}>()
const emit = defineEmits<{close: []; apply: [rows: Source[], names: Map<string,string>]} >()
const filters = reactive(readQuery({}))
const page = ref(1)
const selected = shallowRef(new Map<string,string>())
const selectedManually = ref(false)
const operation = ref<Source['operation']>('add')
const message = ref('')
const range = ref(false)
const collecting = ref(false)
let controller: AbortController | undefined
const params = computed(() => activeFilters(filters))
const {data, busy, error, refresh} = useRead(signal => api.get<NodePage>(path, {params:{...params.value, page:page.value, page_size:25},signal}))
const available = computed(() => filters.scope === 'enabled_subscriptions' && !busy.value && !error.value)
const allowed = computed(() => data.value?.items.filter(n => n.active) ?? [])
useDraft(() => selected.value.size > 0)
function stop() { controller?.abort(); collecting.value = false }
onBeforeUnmount(stop)
watch(params, () => {
  stop()
  if (range.value) {
    selected.value = new Map()
    selectedManually.value = false
    range.value = false
    message.value = t('条件已更改，已清空全量选择。草稿成员未变。','Filters changed. All-match selection cleared; draft members are unchanged.')
  }
  page.value = 1
})
watch([params,page], () => refresh())
function toggle(rows: NodePage['items'], add:boolean) {
  const next = props.replace ? new Map<string,string>() : new Map(selected.value)
  for (const row of rows) {
    if (add) next.set(row.logical_id, row.display_name)
    else next.delete(row.logical_id)
  }
  selected.value = next
  selectedManually.value = true
  message.value = ''
}
// Keep only identifiers and labels between pages, never connection payloads.
async function inventory(signal: AbortSignal, allEnabled:boolean) {
  const query = allEnabled ? {scope:'enabled_subscriptions',active_only:true} : params.value
  const active = new Map<string,string>()
  const seen = new Set<string>()
  let total = 0
  for (let n = 1; ; n++) {
    const batch = await api.get<NodePage>(path,{params:{...query,page:n,page_size:100},signal})
    if (n === 1) total = batch.total
    if (signal.aborted || batch.page !== n || batch.total !== total || batch.items.length !== Math.min(100,total-seen.size)) throw Error('collection_changed')
    for (const node of batch.items) {
      if (!node.logical_id || seen.has(node.logical_id)) throw Error('collection_changed')
      seen.add(node.logical_id)
      if (node.active && (!allEnabled || selected.value.has(node.logical_id))) active.set(node.logical_id,node.display_name)
    }
    if (seen.size === total || (allEnabled && active.size === selected.value.size)) return {active,total}
  }
}
async function collect() {
  if (!available.value || collecting.value) return
  controller = new AbortController()
  const signal = controller.signal
  collecting.value = true
  message.value = ''
  try {
    const {active,total} = await inventory(signal,false)
    if (signal.aborted) return
    if (total !== data.value?.total) throw Error('collection_changed')
    selected.value = active
    range.value = true
    selectedManually.value = false
    if (total !== active.size) message.value = t('已跳过未激活节点。','Inactive nodes skipped.')
  } catch (cause) { if (!signal.aborted) message.value = errorText(cause) }
  finally { if (!signal.aborted) collecting.value = false }
}
async function apply() {
  if (!available.value || collecting.value || !selected.value.size) return
  controller = new AbortController()
  const signal = controller.signal
  collecting.value = true
  try {
    const {active} = await inventory(signal,!range.value)
    if (signal.aborted) return
    const ids = [...selected.value.keys()]
    if (ids.some(id => !active.has(id)) || (!selectedManually.value && active.size !== ids.length)) {
      message.value = t('候选范围已变化，尚未追加。请刷新并重新选择。','Candidates changed. Nothing appended. Refresh and reselect.')
      await refresh()
      return
    }
    const rows:Source[] = ids.map(node_logical_id => ({kind:'manual_node',operation:operation.value,node_logical_id}))
    emit('apply', rows, selected.value)
  } catch (cause) { if (!signal.aborted) message.value = errorText(cause) }
  finally { if (!signal.aborted) collecting.value = false }
}
function close() { if (!selected.value.size || confirmDiscard()) emit('close') }
</script>
<template>
  <Overlay open :title="replace ? t('替换指定节点','Replace node') : t('选择候选节点','Choose candidates')" @close="close">
    <div class="stack">
      <NodeFilters :filters="filters" @reset="Object.assign(filters,readQuery({}))" />
      <Notice v-if="filters.scope !== 'enabled_subscriptions'" tone="warning">{{ t('资产台账仅供查看。切回启用的订阅再选择。','Asset inventory is read-only. Switch to enabled subscriptions to select.') }}</Notice>
      <p class="muted">{{ t('仅选择激活节点，不强制健康。最终成员以解析预览为准。','Only active nodes are selectable. Health is not required. Preview to see resolved members.') }}</p>
      <div v-if="!replace" class="row">
        <button :disabled="!available || !allowed.length || collecting" @click="toggle(allowed,true)">{{ t('选择本页','Select page') }}</button>
        <button :disabled="!available || !data?.total || collecting" @click="collect">{{ collecting ? t('读取中…','Collecting…') : t('全选匹配','Select all matches') }}<span v-if="data"> ({{ data.total }})</span></button>
        <button :disabled="!selected.size || collecting" @click="selected = new Map(); range = false">{{ t('清空选择','Clear selection') }}</button>
      </div>
      <Notice v-if="message" tone="warning">{{ message }}</Notice>
      <Notice v-if="error" tone="error" @retry="refresh">{{ error }}</Notice>
      <p v-else-if="busy" role="status">{{ t('正在读取节点…','Loading nodes…') }}</p>
      <p v-else-if="!data?.items.length">{{ t('无匹配，尝试清空筛选。','No matches. Try clearing filters.') }}</p>
      <div v-else class="csp-list">
        <label v-for="node in data.items" :key="node.logical_id" class="candidate" :class="{'is-current':selected.has(node.logical_id)}">
          <input :type="replace ? 'radio' : 'checkbox'" :name="replace ? 'replacement-node' : undefined" :disabled="!node.active || !available || collecting" :checked="selected.has(node.logical_id)" @change="toggle([node],($event.target as HTMLInputElement).checked)">
          <span>{{ node.display_name }}<small>{{ node.protocol }} · {{ label(node.health_status) }} · {{ label(node.network_class) }} {{ node.active ? '' : t('未激活','Inactive') }}</small></span>
        </label>
      </div>
      <Pager v-if="data" v-model:page="page" :total="data.total" :page-size="25" :disabled="collecting || busy" />
    </div>
    <template #footer>
      <span v-if="collecting" role="status">{{ t('核对节点中…','Checking candidates…') }}</span>
      <select v-if="!replace" v-model="operation" :disabled="collecting" :aria-label="t('操作','Operation')"><option value="add">{{ t('增加','Add') }}</option><option value="remove">{{ t('排除','Remove') }}</option></select>
      <button class="primary" :disabled="collecting || !selected.size || !available" @click="apply">{{ replace ? t('替换','Replace') : t('追加到草稿','Append to draft') }} · {{ selected.size }}</button>
    </template>
  </Overlay>
</template>
<style scoped>
.candidate { display:flex; gap:12px; align-items:center; padding:12px; overflow-wrap:anywhere; font-weight:550 }
.candidate+.candidate { border-block-start:1px solid var(--line) }
.candidate:not(.is-current):hover { background:var(--hover) }
small { display:block; color:var(--muted); margin-top:4px; font-size:.8125rem; font-weight:400 }
select { width:auto }
</style>
