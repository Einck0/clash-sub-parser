<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { api, ApiError, errorText } from '@/api/client'
import { session } from '@/features/auth/session'
import { t } from '@/locale'
import { useDraft, confirmDiscard } from '@/draft'
import { LongText, MultiSelect, Notice, Overlay, PageHeader, Pager, Toolbar } from '@/ui'
import { latest } from '../probes/reads'
import { useFilters, path, explain } from './sources'

interface Entry {
  subscription_id:string;entry_id:string;payload_id:string;name:string;entry_kind:string;effective_kind:string
  node_logical_id?:string;user_kind_override?:string;override_reason?:string;classification_reason?:string
}
type Correction = {user_kind_override:string|null;reason:string}
type Review = {body:Correction} & (
  | {kind:'pending'|'interrupted'|'changed'|'missing'}
  | {kind:'conflict';current:Entry}
)
const props=defineProps<{id:string}>()
const endpoint=`${path(props.id)}/entries`
const data=shallowRef<Entry[]>(), busy=ref(false), error=ref('')
const {search,find,searchError,many,reset,page,go}=useFilters()
const types=many('kind'), selected=ref<Entry>(), override=ref(''), reason=ref(''), fault=ref('')
const submission=shallowRef<{controller:AbortController;body:Correction}>()
const review=shallowRef<Review>(), parked=ref(false), confirmed=ref(false)
const locked=computed(()=>!!review.value && review.value.kind!=='interrupted')
const saving=computed(()=>!!submission.value || busy.value)
const entries=latest(async signal=>{
  const {items,total}=await api.get<{items:Entry[];total:number}>(endpoint,{signal})
  if (!Array.isArray(items) || items.length!==total) throw Error('incomplete_entries')
  return items
}, rows=>{
  busy.value=false
  if (rows.some(row=>row.subscription_id!==props.id)) {
    const message=t('订阅身份冲突，请重读核对。','Subscription mismatch. Reload and check.')
    if (review.value) fault.value=message
    else error.value=message
    return
  }
  if (review.value && selected.value) reconcile(rows,selected.value,review.value.body)
  data.value=rows;error.value=''
}, cause=>{
  busy.value=false
  if (review.value) fault.value=errorText(cause)
  else error.value=errorText(cause)
})
function refresh() {
  if (parked.value || busy.value) return
  confirmed.value=false;fault.value='';busy.value=true
  if (review.value) review.value={kind:'pending',body:review.value.body}
  return entries.run()
}
onMounted(refresh)
function cancel() {
  entries.stop()
  busy.value=false
  submission.value?.controller.abort()
  submission.value=undefined
}
// Stop before either the initial GET or a post-save readback can publish.
watch(()=>session.generation,()=>{
  if (review.value) review.value={kind:'changed',body:review.value.body}
  else if (submission.value && selected.value) review.value={kind:'interrupted',body:submission.value.body}
  else if (busy.value) error.value=t('会话已变更，请重新读取条目。','Session changed. Reload entries.')
  confirmed.value=false;fault.value=''
  cancel()
},{flush:'sync'})
onScopeDispose(cancel)
const names=computed<Record<string,string>>(()=>({proxy:t('节点','Proxy'),notice:t('通知','Notice'),unknown:t('未知','Unknown'),format_error:t('格式错误','Format error')}))
const matches=computed(()=>(data.value??[]).filter(row=>(!types.value.length||types.value.includes(row.effective_kind))&&row.name.toLowerCase().includes(search.value.toLowerCase())))
const activePage=computed(()=>Math.min(page.value,Math.max(1,Math.ceil(matches.value.length/25))))
const visible=computed(()=>matches.value.slice((activePage.value-1)*25,activePage.value*25))
const dirty=computed(()=>!!selected.value && (override.value!==(selected.value.user_kind_override??'')||reason.value!==(selected.value.override_reason??'')))
useDraft(()=>dirty.value || !!review.value)
function edit(row:Entry) {
  if (selected.value || saving.value) return
  confirmed.value=false
  selected.value=row;override.value=row.user_kind_override??'';reason.value=row.override_reason??'';fault.value=''
}
function close() {
  if (saving.value) return
  if (review.value) {parked.value=true;return}
  if (!dirty.value||confirmDiscard()) selected.value=undefined
}
function reconcile(rows:Entry[],target:Entry,body:Correction) {
  const candidates=rows.filter(row=>row.entry_id===target.entry_id)
  const current=candidates[0]
  if (candidates.length!==1 || !current || !target.entry_id || !target.payload_id ||
      current.subscription_id!==target.subscription_id || current.payload_id!==target.payload_id || current.entry_kind==='format_error') {
    review.value={kind:'missing',body}
    return
  }
  // Clearing an override also clears its reason, regardless of the previous input.
  const expectedReason=body.user_kind_override ? body.reason : ''
  if ((current.user_kind_override??null)!==body.user_kind_override || (current.override_reason??'').trim()!==expectedReason) {
    review.value={kind:'conflict',body,current}
    return
  }
  // A user can edit again after a session interrupted an in-flight POST. A
  // match against the previous submission must not dismiss those newer edits.
  const changed=(override.value||null)!==body.user_kind_override || reason.value.trim()!==body.reason
  selected.value=changed ? current : undefined
  review.value=undefined;confirmed.value=true
}
function continueEditing() {
  if (saving.value || review.value?.kind!=='conflict') return
  selected.value=review.value.current
  review.value=undefined
}
function discard() {
  if (saving.value || !confirmDiscard()) return
  selected.value=undefined;review.value=undefined
}
async function save() {
  const row=selected.value
  if (!row||saving.value||locked.value||!dirty.value||row.entry_kind==='format_error') return
  const generation=session.generation
  const body={user_kind_override:override.value||null,reason:reason.value.trim()}
  const request={controller:new AbortController(),body}
  const owns=()=>submission.value===request && generation===session.generation
  submission.value=request;fault.value='';review.value=undefined;confirmed.value=false
  try {
    await api.post(`${endpoint}/${encodeURIComponent(row.entry_id)}/override`,body,{signal:request.controller.signal})
    if (!owns()) return
    selected.value=undefined
    await refresh()
  } catch(e) {
    if (!owns()) return
    // A failed post-write lookup can surface as an HTTP error even after commit.
    if (e instanceof ApiError && (e.status===400 || e.status===422) && e.code!=='invalid_response') fault.value=explain(e)
    else review.value={kind:'pending',body}
  } finally {
    if (owns()) submission.value=undefined
  }
}
</script>
<template>
  <PageHeader :title="t('条目与诊断','Entries and diagnostics')" :description="t('格式错误来自最近尝试，只供诊断，不计为节点。','Format errors from the latest attempt are read-only diagnostics, not nodes.')">
    <RouterLink :to="{name:'subscriptions-detail',params:{id}}">{{ t('返回来源','Back to source') }}</RouterLink>
    <button :disabled="saving||!!review" @click="refresh">{{ t('重读','Reload') }}</button>
  </PageHeader>
  <Notice v-if="confirmed&&!selected" tone="success">{{ t('已核对，当前状态与提交内容一致。','Checked: the current state matches your submission.') }}</Notice>
  <Notice v-if="parked" tone="warning">
    {{ t('纠偏结果待确认。','The correction still needs verification.') }}
    <button @click="parked=false">{{ t('继续核对','Resume check') }}</button>
  </Notice>
  <Toolbar>
    <input type="search" :value="search" :aria-label="t('搜索条目','Find entries')" :placeholder="t('搜索条目','Find entries')" @input="find">
    <MultiSelect v-model="types" :label="t('有效类型','Effective type')" :options="Object.entries(names).map(([value,label])=>({value,label}))" />
    <button class="ghost" @click="reset">{{ t('重置','Reset') }}</button>
  </Toolbar>
  <Notice v-if="searchError" tone="warning">{{ t('仅输入条目名称。','Enter an entry name only.') }}</Notice>
  <Notice v-if="error" tone="error" @retry="refresh">{{ error }} {{ data ? t('仍显示上次读取的结果。','Showing the last saved read.') : '' }}</Notice>
  <p v-if="busy" role="status">{{ data ? t('正在重读…','Reloading…') : t('正在读取…','Loading…') }}</p>
  <p v-if="data&&!matches.length" class="csp-panel">{{ data.length?t('没有匹配的条目。','No matching entries.'):t('没有条目或诊断。','No entries or diagnostics.') }}</p>
  <div v-if="matches.length" class="csp-list" :aria-busy="busy">
    <div class="entry heading muted">
      <span>{{ t('条目与分类依据','Entry and classification') }}</span>
      <span>{{ t('有效类型','Effective type') }}</span>
      <span>{{ t('操作','Actions') }}</span>
    </div>
    <article v-for="row in visible" :key="row.entry_id" :data-anchor="row.entry_id" class="entry" :class="{ 'is-current': selected?.entry_id === row.entry_id }">
      <div>
        <LongText :text="row.name" />
        <p v-if="row.classification_reason" class="muted">{{ row.classification_reason }}</p>
      </div>
      <span :key="row.effective_kind" class="csp-changed">
        {{ names[row.effective_kind] }} {{ row.user_kind_override?t('（已纠偏）','(override)'):'' }}
      </span>
      <span v-if="row.entry_kind==='format_error'" class="muted">{{ t('最近尝试 · 只读','Latest attempt · read only') }}</span>
      <div v-else class="row">
        <RouterLink v-if="row.node_logical_id" :to="{name:'nodes-detail',params:{id:row.node_logical_id}}">{{ t('节点详情','Node details') }}</RouterLink>
        <button :disabled="saving||!!error||!!review" @click="edit(row)">{{ t('纠偏','Reclassify') }}</button>
      </div>
    </article>
  </div>
  <Pager v-if="matches.length" :page="activePage" :page-size="25" :total="matches.length" @update:page="go" />
  <Overlay :open="!!selected&&!parked" :title="t('纠偏条目','Reclassify entry')" :busy="saving" @close="close">
    <div v-if="selected" class="stack">
      <p>{{ selected.name }} · {{ names[selected.entry_kind] }}</p>
      <label class="field">{{ t('覆盖类型','Override type') }}<select v-model="override" :disabled="saving||locked"><option value="">{{ t('恢复自动分类','Restore automatic classification') }}</option><option v-for="kind in ['proxy','notice','unknown']" :key="kind" :value="kind">{{ names[kind] }}</option></select></label>
      <label class="field">{{ t('原因','Reason') }}<input v-model="reason" :disabled="saving||locked"></label>
      <Notice v-if="confirmed" tone="success">{{ t('当前状态与上次提交一致，新修改尚未保存。','The last submission matches. Your newer edits are unsaved.') }}</Notice>
      <Notice v-if="review" tone="warning">
        <template v-if="review.kind==='pending'">{{ t('纠偏结果待确认。请重读核对，不要重复提交。','Correction outcome unknown. Check the current state before submitting again.') }}</template>
        <template v-else-if="review.kind==='conflict'">
          {{ t('当前状态与提交内容冲突，无法断定上次写入是否生效。','The current state differs. The previous write may have taken effect.') }}
          <p>{{ t('当前覆盖类型','Current override') }}: {{ review.current.user_kind_override ? names[review.current.user_kind_override] : t('自动分类','Automatic') }}</p>
          <p>{{ t('当前原因','Current reason') }}: {{ review.current.override_reason || '—' }}</p>
        </template>
        <template v-else-if="review.kind==='missing'">{{ t('条目版本冲突，无法确认原条目。请重新核对，或放弃草稿后从最新列表选择。','Entry version conflict. Check again or discard this draft and select from the latest list.') }}</template>
        <template v-else>{{ t('会话变更引起核对冲突，上次操作结果未知。请重新核对。','Session changed. The previous outcome is unknown. Check again.') }}</template>
      </Notice>
      <Notice v-if="fault" tone="error">{{ fault }}</Notice>
    </div>
    <template #footer>
      <button v-if="review?.kind==='conflict'||review?.kind==='missing'" :disabled="saving" @click="discard">{{ t('放弃草稿','Discard draft') }}</button>
      <button v-if="review?.kind==='conflict'" :disabled="saving" @click="continueEditing">{{ t('继续编辑','Continue editing') }}</button>
      <button v-if="review" class="primary" :disabled="saving" @click="refresh">{{ busy?t('正在核对…','Checking…'):t('重读核对','Reload and check') }}</button>
      <button v-if="!locked" :class="{primary:!review}" :disabled="saving||!dirty" @click="save">{{ t('保存','Save') }}</button>
    </template>
  </Overlay>
</template>
<style scoped>
.entry {
  display: grid; align-items: center; gap: 12px; padding: 12px 16px;
  grid-template-columns: minmax(0, 2fr) minmax(0, 1fr) minmax(13rem, 1fr);
}
.entry > * { min-width: 0; }
.entry + .entry { border-top: 1px solid var(--line); }
.entry > :last-child { text-align: end; justify-content: flex-end; gap: 16px; }
.entry:not(.heading,.is-current):is(:hover,:focus-within) { background: var(--hover); }
.heading { font-weight: 550; }
@media (max-width: 767px) {
  .entry { grid-template-columns: minmax(0, 1fr); }
  .entry > :last-child { text-align: start; justify-content: start; }
  .heading { display: none; }
}
</style>
