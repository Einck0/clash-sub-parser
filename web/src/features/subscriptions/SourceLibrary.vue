<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api, ApiError } from '@/api/client'
import { t } from '@/locale'
import { backToList } from '@/router'
import { session } from '@/features/auth/session'
import { LongText, MultiSelect, Notice, Overlay, PageHeader, Pager, Toolbar } from '@/ui'
import { useRead } from '../probes/reads'
import { allSources, checkReferences, readSource, path, when, diagnostic, outcome, sourceType, useFilters, explain, useLifetime, intentKey, type Source, type Attempt } from './sources'

const props=defineProps<{id:string}>()
const router=useRouter(), life=useLifetime()
const pending=ref(''), fault=ref(''), receipt=ref<Attempt>(), deleting=ref(false), uncertain=ref('')
const running=(s:Source)=>s.refresh_activity?.state==='running'
const read=async (signal:AbortSignal)=>props.id?[await readSource(props.id,signal)]:allSources(signal)
const {data,error,busy,refresh}=useRead<Source[]>(read,shouldPoll,()=>3500)
function shouldPoll():boolean {return !pending.value && !!data.value?.some(running)}
const current=computed(()=>props.id?data.value?.[0]:undefined)
const {many,one,search,find,searchError,page,go,reset}=useFilters()
const kinds=many('source_kind'),results=many('attempt_outcome'),enabled=one('enabled')
const filtered=computed(()=>(data.value??[]).filter(s=>s.name.toLowerCase().includes(search.value.toLowerCase()) &&
  (!enabled.value || String(s.enabled)===enabled.value) && (!kinds.value.length || kinds.value.includes(s.source_kind)) &&
  (!results.value.length || results.value.includes(s.last_attempt?.outcome??'none'))))
const activePage=computed(()=>Math.min(page.value,Math.max(1,Math.ceil(filtered.value.length/25))))
const visible=computed(()=>filtered.value.slice(25*(activePage.value-1),25*activePage.value))
const observations=computed(()=>[
  {id:'adopted',label:t('已采用快照','Adopted snapshot'),item:current.value?.applied_snapshot},
  {id:'attempt',label:t('最近尝试','Latest attempt'),item:current.value?.last_attempt},
  ...(receipt.value?[{id:'receipt',label:t('本次抓取回执','Fetch receipt'),item:receipt.value}]:[]),
])
function detail(id:string,action?:string) {return action?{name:'subscriptions-action',params:{id,action}}:{name:'subscriptions-detail',params:{id}}}
function chains(id:string) {return {name:'chains',query:{target_type:'subscription',target_id:id}}}
async function command(s:Source,action:'toggle'|'fetch'|'delete'|'primary'|'download') {
  if (pending.value||busy.value||error.value) return
  const generation=session.generation
  pending.value=s.id;fault.value='';uncertain.value=''
  try {
    if (action==='delete'||(action==='toggle'&&s.enabled)) {
      await checkReferences(s.id,life.signal)
      if (!life.current(generation)) return
    }
    if (action==='fetch') {
      receipt.value=undefined
      const result=await api.post<Attempt>(`${path(s.id)}/refresh`,undefined,{headers:{'Idempotency-Key':intentKey()},signal:life.signal})
      if (life.current(generation)) {
        const {fetch_id,outcome,parsed_count,valid_count,error_count,filtered_count,notices_count,conflicts_count,refreshed_at}=result
        receipt.value={fetch_id,outcome,parsed_count,valid_count,error_count,filtered_count,notices_count,conflicts_count,refreshed_at}
      }
    } else if (action==='download') {
      const blob=await api.request<Blob>(`${path(s.id)}/original-config`,{responseType:'blob',signal:life.signal})
      if (!life.current(generation)) return
      const link=document.createElement('a')
      link.href=URL.createObjectURL(blob);link.download='subscription-original.conf'
      try {link.click()} finally {URL.revokeObjectURL(link.href)}
    } else if (action==='delete') {
      await api.delete(path(s.id),{signal:life.signal})
      if (life.current(generation)) await backToList()
    } else {
      await api.patch(path(s.id),action==='primary'?{is_primary:!s.is_primary}:{enabled:!s.enabled},{headers:{'If-Match':s.revision},signal:life.signal})
    }
  } catch (e) {
    if (!life.current(generation)) return
    fault.value=`${s.name} · ${explain(e)}`
    if (action==='fetch' && (!(e instanceof ApiError)||!e.status||e.status>=500||e.code==='invalid_response'||e.code==='refresh_outcome_unconfirmed')) {
      uncertain.value=t('未确认请求结果。已请求重读；请核对最近尝试，不会自动重新抓取。','Outcome unconfirmed. Check the reloaded attempt. No automatic retry.')
    }
  } finally {
    deleting.value=false
    if (life.current(generation) && action!=='download') await refresh()
    pending.value=''
  }
}
</script>
<template>
  <PageHeader :title="current?.name??t('订阅','Subscriptions')" :description="current?sourceType(current.source_kind):t('重读只更新本页数据；抓取更新会请求远程来源。','Reload reads saved data only. Fetch update contacts the remote source.')">
    <button :disabled="busy||!!pending" @click="refresh">{{ busy && data ? t('重读中…','Reloading…') : t('重读','Reload') }}</button>
    <template v-if="!id">
      <RouterLink to="/subscriptions/fetch-settings">{{ t('抓取设置','Fetch settings') }}</RouterLink>
      <button @click="router.push(detail('new','manual'))">{{ t('手动 HTTP','Manual HTTP') }}</button>
      <button class="primary" @click="router.push(detail('new'))">{{ t('新增订阅','New subscription') }}</button>
    </template>
    <template v-else-if="current">
      <button @click="router.push(detail(id,'edit'))">{{ t('编辑','Edit') }}</button>
      <button v-if="current.source_kind==='remote'" class="primary" :disabled="!!pending||busy||!!error||running(current)" @click="command(current,'fetch')">{{ t('抓取更新','Fetch update') }}</button>
    </template>
  </PageHeader>
  <Notice v-if="error" tone="error" @retry="refresh">{{ error }} {{ data?t('仍显示上次读取的结果。','Showing the last saved read.'):'' }}</Notice>
  <Notice v-if="fault" tone="error">{{ fault }} {{ uncertain }}</Notice>
  <p v-if="!data && busy" role="status">{{ t('读取来源中…','Loading sources…') }}</p>
  <div v-if="current" class="stack">
    <div class="csp-panel summary">
      <div class="row">
        <strong :class="{ success: current.enabled }">{{ current.enabled?t('已启用','Enabled'):t('已停用','Disabled') }}</strong>
        <span v-if="current.is_primary">{{ t('主订阅','Primary') }}</span>
      </div>
      <div class="footprint">
        <span>{{ t('当前来源节点','Source nodes') }} <b :key="current.source_node_count" class="csp-metric csp-changed">{{ current.source_node_count ?? '—' }}</b></span>
        <span>{{ t('启用范围贡献','Enabled contribution') }} <b :key="current.node_count" class="csp-metric csp-changed">{{ current.node_count ?? '—' }}</b></span>
      </div>
      <div class="row related">
        <RouterLink :to="{name:'nodes',query:{subscription_id:id,scope:current.enabled?'enabled_subscriptions':'all_assets'}}">{{ current.enabled?t('查看节点','View nodes'):t('查看全部资产','View all assets') }}</RouterLink>
        <RouterLink :to="detail(id,'entries')">{{ t('条目与诊断','Entries and diagnostics') }}</RouterLink>
      </div>
      <div v-if="current.usage && Object.keys(current.usage).length" class="row muted usage">
      <span v-if="current.usage.upload!=null">{{ t('上传','Uploaded') }} {{ current.usage.upload.toLocaleString() }} B</span>
      <span v-if="current.usage.download!=null">{{ t('下载','Downloaded') }} {{ current.usage.download.toLocaleString() }} B</span>
      <span v-if="current.usage.total!=null">{{ t('总量','Allowance') }} {{ current.usage.total.toLocaleString() }} B</span>
      <span v-if="current.usage.expire">{{ t('到期','Expires') }} {{ when(new Date(current.usage.expire*1000).toISOString()) }}</span>
      </div>
    </div>
    <Notice v-if="running(current)||pending===id" role="status">{{ running(current)?t('抓取进行中','Fetching'):t('正在处理…','Working…') }} {{ current.refresh_activity?.origin }} {{ when(current.refresh_activity?.started_at) }}</Notice>
    <Notice v-if="!current.enabled && current.source_kind==='remote'">{{ t('定时抓取已停用，仍可手动抓取。','Scheduled fetching is disabled. Manual fetching remains available.') }}</Notice>
    <Notice v-if="current.applied_snapshot && current.last_attempt && current.applied_snapshot.fetch_id!==current.last_attempt.fetch_id" tone="warning">{{ t('最近尝试未替换已采用内容。','The latest attempt did not replace the adopted inventory.') }}</Notice>
    <div class="grid evidence">
      <section v-for="{id:kind,label,item} in observations" :key="kind" class="csp-panel stack">
        <h2>{{ label }}</h2>
        <template v-if="item">
          <p :key="item.fetch_id" class="csp-changed" :class="item.outcome"><strong>{{ outcome(item.outcome) }}</strong> · {{ when(item.finished_at||item.refreshed_at||item.started_at) }}</p>
          <p v-if="diagnostic(item)">{{ diagnostic(item) }}</p>
          <dl><div v-for="(value,key) in {[t('已解析','Parsed')]:item.parsed_count,[t('有效','Valid')]:item.valid_count,[t('错误','Errors')]:item.error_count,[t('过滤','Filtered')]:item.filtered_count,[t('通知','Notices')]:item.notices_count,[t('冲突','Conflicts')]:item.conflicts_count}" :key="key"><dt>{{ key }}</dt><dd class="mono">{{ value??'—' }}</dd></div></dl>
          <LongText :text="item.fetch_id" :label="t('抓取编号','Fetch ID')" />
          <p v-if="item.source_revision && item.source_revision!==current.revision" class="muted">{{ t('配置版本已变化。','Configuration revision has changed.') }}</p>
        </template><p v-else>{{ t('暂无记录','No record') }}</p>
      </section>
    </div>
    <section class="csp-panel stack">
      <h2>{{ t('来源管理','Manage source') }}</h2>
      <div class="row"><RouterLink :to="chains(id)">{{ t('检查代理链引用','Check chain references') }}</RouterLink><RouterLink v-if="current.source_kind==='remote'" to="/subscriptions/fetch-settings">{{ t('系统抓取设置','System fetch settings') }}</RouterLink></div>
      <div class="row">
        <button :disabled="!!pending||busy||!!error" @click="command(current,'toggle')">{{ current.enabled?t('停用','Disable'):t('启用','Enable') }}</button>
        <template v-if="current.source_kind==='remote'">
          <button :disabled="!!pending||busy||!!error" @click="command(current,'primary')">{{ current.is_primary?t('取消主订阅','Unset primary'):t('设为唯一主订阅','Make sole primary') }}</button>
          <button :disabled="!!pending||busy||!!error" @click="command(current,'download')">{{ t('下载原文（含敏感信息）','Download original (sensitive)') }}</button>
        </template>
        <button class="danger" :disabled="!!pending||busy||!!error" @click="deleting=true">{{ t('删除订阅','Delete subscription') }}</button>
      </div>
    </section>
    <Overlay kind="dialog" :open="deleting" :busy="!!pending" :title="t('删除订阅？','Delete this subscription?')" @close="deleting=false">
      <p>{{ current.name }} · {{ t('将移除来源关联并停用失去唯一来源的节点。无法撤销。','Removes source associations and deactivates orphan nodes. This cannot be undone.') }}</p>
      <template #footer><button :disabled="!!pending" @click="deleting=false">{{ t('取消','Cancel') }}</button><button class="danger" :disabled="!!pending" @click="command(current,'delete')">{{ t('确认删除','Confirm deletion') }}</button></template>
    </Overlay>
  </div>
  <template v-else-if="!id">
    <Toolbar :count="kinds.length+results.length">
      <input type="search" :value="search" :placeholder="t('搜索订阅名称','Search subscription names')" :aria-label="t('搜索订阅名称','Search subscription names')" @input="find">
      <select v-model="enabled" :aria-label="t('启用状态','Enabled state')"><option value="">{{ t('全部状态','Any status') }}</option><option value="true">{{ t('已启用','Enabled') }}</option><option value="false">{{ t('已停用','Disabled') }}</option></select>
      <button class="ghost" @click="reset">{{ t('重置','Reset') }}</button>
      <template #filters>
        <MultiSelect v-model="kinds" :label="t('来源类型','Source type')" :options="['manual','remote'].map(value=>({value,label:sourceType(value)}))" />
        <MultiSelect v-model="results" :label="t('最近结果','Latest outcome')" :options="['success','partial','failed','none'].map(value=>({value,label:outcome(value)}))" />
      </template>
    </Toolbar>
    <Notice v-if="searchError" tone="warning">{{ t('仅搜索名称，请勿输入地址或凭据。','Search by name only. Do not enter URLs or credentials.') }}</Notice>
    <div v-if="data" :aria-busy="busy">
      <div v-if="!filtered.length" class="csp-panel csp-head">
        <p>{{ data.length?t('没有匹配的订阅。','No matching subscriptions.'):t('尚无订阅。','No subscriptions yet.') }}</p>
        <button v-if="data.length" @click="reset">{{ t('清除筛选','Clear filters') }}</button>
      </div>
      <div v-else class="csp-list">
        <div class="record heading muted"><span>{{ t('订阅来源','Source') }}</span><span>{{ t('已采用 · 来源节点','Adopted · source nodes') }}</span><span>{{ t('最近尝试','Latest attempt') }}</span><span>{{ t('操作','Actions') }}</span></div>
        <article v-for="row in visible" :key="row.id" class="record" :data-anchor="row.id">
          <div>
            <RouterLink class="source-name" :to="detail(row.id)">{{ row.name }}</RouterLink>
            <p class="muted">{{ sourceType(row.source_kind) }} · {{ row.enabled?t('已启用','Enabled'):t('已停用','Disabled') }} {{ row.is_primary?t('主订阅','Primary'):'' }}</p>
          </div>
          <div>
            <p class="narrow muted">{{ t('已采用 · 来源节点','Adopted · source nodes') }}</p>
            <span :key="row.applied_snapshot?.fetch_id" class="csp-changed">{{ row.applied_snapshot?outcome(row.applied_snapshot.outcome):t('未采用','Not adopted') }} · <b>{{ row.source_node_count ?? '—' }}</b></span>
          </div>
          <div>
            <p class="narrow muted">{{ t('最近尝试','Latest attempt') }}</p>
            <span :key="row.last_attempt?.fetch_id" class="csp-changed" :class="row.last_attempt?.outcome">{{ outcome(row.last_attempt?.outcome) }}</span>
            <span v-if="running(row)" role="status"> · {{ t('抓取中','Fetching') }}</span>
            <p class="muted">{{ when(row.last_attempt?.finished_at || row.last_attempt?.started_at) }}</p>
          </div>
          <div class="row actions">
            <button class="ghost" @click="router.push(detail(row.id,'edit'))">{{ t('编辑','Edit') }}</button>
            <button :disabled="busy||!!error||!!pending" @click="command(row,'toggle')">{{ pending===row.id ? t('处理中…','Working…') : row.enabled?t('停用','Disable'):t('启用','Enable') }}</button>
          </div>
        </article>
      </div>
      <Pager :total="filtered.length" :page="activePage" :page-size="25" @update:page="go" />
    </div>
  </template>
</template>
<style scoped>
.summary { display: grid; align-items: center; gap: 16px; grid-template-columns: minmax(0,1fr) minmax(0,auto); }
.summary > :first-child, .usage { grid-column: 1 / -1; }
.usage { padding-top: 16px; border-top: 1px solid var(--line); gap: 8px 20px; font-size: .875rem; }
.related { gap: 8px 16px; }
.related a { padding-block: 10px; }
.footprint { display: flex; flex-wrap: wrap; gap: 16px 32px; color: var(--muted); }
.footprint b { display: block; margin-top: 4px; color: var(--text); }
.evidence { align-items: stretch; }
dl > div { display: flex; justify-content: space-between; border-bottom: 1px solid var(--line); padding: 8px 0; }
.record {
  display: grid; align-items: center; gap: 16px; padding: 12px 16px;
  grid-template-columns: minmax(0,1.5fr) minmax(0,1fr) minmax(0,1fr) 10rem;
}
.record > div { min-width: 0; }
.record + .record { border-top: 1px solid var(--line); }
.record:is(:hover,:focus-within) { background: var(--hover); }
.record:last-child { border-radius: 0 0 10px 10px; }
.heading { font-weight: 550; padding-block: 12px; }
.heading > :last-child { text-align: end; }
.actions { justify-content: end; }
.source-name { font-size: .9375rem; font-weight: 600; text-decoration: none; }
.source-name:hover { text-decoration: underline; }
.narrow { display: none; }
.failed { color: var(--danger); }
.partial { color: var(--warning); }
.success { color: var(--success); }
@media (max-width: 799px) {
  .summary { grid-template-columns: minmax(0,1fr); }
  .record { grid-template-columns: repeat(2,minmax(0,1fr)); gap: 12px; }
  .record > :first-child, .record > :last-child { grid-column: 1 / -1; }
  .source-name { display: inline-flex; min-height: 44px; align-items: center; }
  .heading { display: none; }
  .narrow { display: block; margin-bottom: 4px; }
}
</style>
