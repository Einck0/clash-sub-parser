<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, ApiError } from '@/api/client'
import { t } from '@/locale'
import { session } from '@/features/auth/session'
import { backToList } from '@/router'
import { MultiSelect, Notice, Overlay, PageHeader, Pager, Toolbar } from '@/ui'
import { complete, useRead } from '../probes/reads'
import { useFilters, useLifetime } from '../subscriptions/sources'
import { chains, chainError, references, targets, dialers, kind, type Saved, type Config, type Candidates, type Resolution } from './bindings'
import BindingEditor from './BindingEditor.vue'
import ResolvedPaths from './ResolvedPaths.vue'

const route=useRoute(),router=useRouter(),life=useLifetime()
const id=computed(()=>String(route.params.id??'')),editing=computed(()=>id.value==='new'||route.params.action==='edit')
const configRead=useRead(signal=>api.get<Config>(chains,{signal}))
const optionsRead=useRead(async signal=>{
  const candidates=await api.get<Candidates>(`${chains}/options`,{signal})
  if (!candidates.subscriptions.length) return candidates
  // Chain options retain disabled sources for display, but omit their enabled flag.
  const active=await complete<{id:string}>('/api/v1/subscriptions',signal,row=>row.id,{enabled_only:true})
  const enabledIds=new Set(active.map(row=>row.id))
  return {...candidates,subscriptions:candidates.subscriptions.map(row=>({...row,enabled:enabledIds.has(row.id)}))}
})
const effectError=ref('')
const effectsRead=useRead(async signal=>{
  if(editing.value) return undefined
  try {
    const result=await api.get<Resolution>(`${chains}/effects`,{signal})
    if (!signal.aborted) effectError.value=''
    return result
  } catch(e) {if (!signal.aborted) effectError.value=chainError(e);throw e}
})
const {data:config,busy:loading,error:configError}=configRead
const {data:options,busy:optionsBusy,error:optionsError}=optionsRead
const effects=computed(()=>effectsRead.data.value)
const validEffects=computed(()=>!loading.value&&!configError.value&&!effectsRead.busy.value&&!effectError.value&&!!effects.value&&effects.value.version===config.value?.version)
const effectMap=computed(()=>new Map((validEffects.value?effects.value?.effects:[])?.map(e=>[e.binding_id,e])))
const unverified=computed(()=>loading.value||!!configError.value||optionsBusy.value||!!optionsError.value||!options.value)
const refs=computed(()=>references(unverified.value?undefined:options.value))
const rows=computed(()=>[...(config.value?.bindings??[])].sort((a,b)=>targets.indexOf(a.target_type)-targets.indexOf(b.target_type)||a.sort_order-b.sort_order||a.id.localeCompare(b.id)))
const selected=computed(()=>rows.value.find(b=>b.id===id.value))
const editFound=ref(false)
function loaded() {editFound.value=true}
const {many,one,search,find,searchError,page,go,reset}=useFilters()
const enabled=one('enabled'),targetTypes=many('target_type'),targetIds=many('target_id'),dialerTypes=many('dialer_type'),statuses=many('effect')
const names=computed<Record<string,string>>(()=>({winning:t('已生效','Winning'),skipped:t('重合跳过','Skipped overlap'),overridden:t('被覆盖','Overridden'),empty:t('无目标','No targets'),missing:t('引用失效','Missing reference'),unknown:t('待核实','Unverified'),disabled:t('已停用','Disabled')}))
function status(row:Saved) {
  if(!row.enabled) return ['disabled']
  if(refs.value.missing(row)) return ['missing']
  const effect=effectMap.value.get(row.id)
  if(!effect) return ['unknown']
  const facts=[]
  if(effect.chain_count>0) facts.push('winning')
  if(effect.skip_count>0) facts.push('skipped')
  if(effect.overridden_count>0) facts.push('overridden')
  if(effect.target_count===0) facts.push('empty')
  return facts.length?facts:['unknown']
}
function describe(row:Saved) {return status(row).map(value=>names.value[value]).join(' · ')}
const availableTargets=computed(()=>[...new Map(rows.value.map(row=>[row.target_id,{value:row.target_id,label:refs.value.name(row.target_type,row.target_id)}])).values()])
const matches=computed(()=>rows.value.filter(b=>{
  if(enabled.value && String(b.enabled)!==enabled.value) return false
  if(targetTypes.value.length&&!targetTypes.value.includes(b.target_type)) return false
  if(targetIds.value.length&&!targetIds.value.includes(b.target_id)) return false
  if(dialerTypes.value.length&&!dialerTypes.value.includes(b.dialer_type)) return false
  if(statuses.value.length&&!status(b).some(value=>statuses.value.includes(value))) return false
  return [refs.value.name(b.target_type,b.target_id),refs.value.name(b.dialer_type,b.dialer_id),b.note,b.id].some(text=>text.toLowerCase().includes(search.value.toLowerCase()))
}))
const activePage=computed(()=>Math.min(page.value,Math.max(1,Math.ceil(matches.value.length/25))))
const showLedger=one('view')
const busy=ref(false), fault=ref(''),deleting=ref(false)
const blocked=computed(()=>loading.value||!!configError.value||!config.value?.version||busy.value)
function reload() {
  fault.value=''
  return Promise.all([configRead.refresh(),optionsRead.refresh(),effectsRead.refresh()])
}
function view(row:Saved) {return {name:'chains-detail',params:{id:row.id}}}
function edit(row:Saved) {return {name:'chains-action',params:{id:row.id,action:'edit'}}}
async function change(row:Saved,remove=false) {
  if(blocked.value||!config.value) return
  const generation=session.generation
  busy.value=true;fault.value=''
  const path=`${chains}/${encodeURIComponent(row.id)}`
  const version={config_version:config.value.version,expected_revision:row.revision}
  try {
    if(remove) await api.delete(path,{body:version,signal:life.signal})
    else await api.put(path,{...version,binding:{...row,enabled:!row.enabled}},{signal:life.signal})
    if(!life.current(generation)) return
    if(remove) await backToList()
    else await reload()
  } catch(e) {
    if(!life.current(generation)) return
    if(e instanceof ApiError&&e.status===409) await reload()
    fault.value=chainError(e)
  } finally {busy.value=false;deleting.value=false}
}
</script>
<template>
  <PageHeader v-if="!editing||!config||(!editFound&&id!=='new'&&!selected)" :title="id?t('代理链详情','Chain details'):t('代理链','Proxy chains')" :description="t('仅 Mihomo 支持启用的代理链。单节点优先于策略组，策略组优先于订阅。','Enabled chains require Mihomo. Nodes take precedence over groups, then subscriptions.')">
    <button :disabled="loading||busy||optionsBusy" @click="reload">{{ t('重读','Reload') }}</button>
    <button v-if="!id" class="primary" :disabled="blocked||unverified" @click="router.push('/chains/new')">{{ t('添加一跳','Add a hop') }}</button>
    <button v-else-if="selected" class="primary" :disabled="blocked" @click="router.push(edit(selected))">{{ t('编辑','Edit') }}</button>
  </PageHeader>
  <Notice v-if="configError" tone="error" @retry="configRead.refresh">{{ configError }} {{ config?t('显示上次读取的绑定。','Showing previously loaded bindings.'):'' }}</Notice>
  <Notice v-if="optionsError" tone="error" @retry="optionsRead.refresh">{{ t('候选尚未核实。','Candidates are unverified.') }} {{ optionsError }}</Notice>
  <Notice v-if="effectError" tone="error" @retry="effectsRead.refresh">{{ effectError }} <RouterLink to="/policy">{{ t('查看策略','Check policies') }}</RouterLink></Notice>
  <Notice v-else-if="effects && config && !loading && !effectsRead.busy.value && effects.version!==config.version" tone="warning" @retry="reload">{{ t('效果与配置版本不一致，请重读。','Effects do not match the configuration. Reload both.') }}</Notice>
  <Notice v-if="fault" tone="error">{{ fault }}</Notice>
  <p v-if="loading||optionsBusy||effectsRead.busy.value" role="status">{{ config ? t('正在核对绑定与候选…','Checking bindings and candidates…') : t('正在读取…','Loading…') }}</p>
  <BindingEditor v-if="config && editing && (id==='new'||selected||editFound)" :id="id" :config="config" :options="options" :unverified="unverified" @reload="reload" @vue:mounted="loaded" />
  <template v-else-if="selected">
    <section class="stack csp-panel detail">
      <div class="csp-head">
        <h2>{{ describe(selected) }}</h2>
        <span class="muted">{{ t('同层顺序','Priority') }} {{ selected.sort_order }} · {{ t('版本','Revision') }} {{ selected.revision }}</span>
      </div>
      <div class="linkage">
        <div><p class="muted">{{ t('出口目标','Target') }} · {{ kind(selected.target_type) }}</p><strong>{{ refs.name(selected.target_type,selected.target_id) }}</strong></div>
        <svg width="24" height="24" viewBox="0 0 24 24" aria-hidden="true"><path d="M3 12h17m-7-7 7 7-7 7" /></svg>
        <div><p class="muted">{{ t('前置跳板','Dialer') }} · {{ kind(selected.dialer_type) }}</p><strong>{{ refs.name(selected.dialer_type,selected.dialer_id) }}</strong></div>
      </div>
      <p v-if="selected.note">{{ selected.note }}</p>
      <div class="row">
        <RouterLink :to="{name:'chains-detail',params:{id:'new'},query:{target_type:selected.dialer_type,target_id:selected.dialer_id}}">{{ t('继续向上游接一跳','Add another upstream hop') }}</RouterLink>
        <button :disabled="blocked||(!selected.enabled&&(unverified||refs.missing(selected)))" @click="change(selected)">{{ selected.enabled?t('停用','Disable'):t('启用','Enable') }}</button>
        <button class="danger" :disabled="blocked" @click="deleting=true">{{ t('删除','Delete') }}</button>
      </div>
    </section>
    <Overlay :open="deleting" :busy="busy" kind="dialog" :title="t('删除绑定？','Delete binding?')" @close="deleting=false">
      <p>{{ refs.name(selected.target_type,selected.target_id) }} · {{ t('删除后可能改由低优先级绑定生效。','A lower-priority binding may take effect.') }}</p>
      <template #footer><button :disabled="busy" @click="deleting=false">{{ t('取消','Cancel') }}</button><button class="danger" :disabled="blocked" @click="change(selected,true)">{{ t('确认删除','Confirm deletion') }}</button></template>
    </Overlay>
  </template>
  <Notice v-else-if="id&&config&&!loading" tone="warning">{{ t('此绑定不存在。','This binding does not exist.') }}</Notice>
  <template v-else-if="!id">
    <div class="csp-head">
      <div class="csp-segment views" :class="{paths:showLedger==='paths'}" role="group" :aria-label="t('代理链视图','Chain view')">
        <button :aria-pressed="showLedger!=='paths'" @click="showLedger=''">{{ t('绑定','Bindings') }}</button>
        <button :aria-pressed="showLedger==='paths'" @click="showLedger='paths'">{{ t('生效出口台账','Resolved exits') }}</button>
      </div>
      <span v-if="showLedger!=='paths'" class="muted">{{ t('同层顺序值较小者优先，相同时按 ID 升序。','Within each tier, lower priority values win. Ties use ascending ID.') }}</span>
    </div>
    <template v-if="showLedger!=='paths'">
      <Toolbar :count="targetTypes.length+targetIds.length+dialerTypes.length+statuses.length">
        <input type="search" :value="search" :aria-label="t('搜索绑定','Search bindings')" :placeholder="t('出口、跳板或备注','Target, dialer or note')" @input="find">
        <select v-model="enabled" :aria-label="t('启用状态','Enabled state')"><option value="">{{ t('全部状态','Any status') }}</option><option value="true">{{ t('启用','Enabled') }}</option><option value="false">{{ t('停用','Disabled') }}</option></select>
        <button class="ghost" @click="reset">{{ t('重置','Reset') }}</button>
        <template #filters>
          <MultiSelect v-model="targetTypes" :label="t('目标类型','Target types')" :options="targets.map(value=>({value,label:kind(value)}))" />
          <MultiSelect v-model="targetIds" :label="t('出口目标','Targets')" :options="availableTargets" />
          <MultiSelect v-model="dialerTypes" :label="t('跳板类型','Dialer types')" :options="dialers.map(value=>({value,label:kind(value)}))" />
          <MultiSelect v-model="statuses" :label="t('效果','Effects')" :options="Object.entries(names).map(([value,label])=>({value,label}))" />
        </template>
      </Toolbar>
      <Notice v-if="searchError" tone="warning">{{ t('搜索请勿输入地址或凭据。','Do not search for addresses or credentials.') }}</Notice>
      <section v-if="config" class="csp-list bindings">
      <div class="csp-head">
        <h2>{{ t('出口与前置跳板','Exits and dialers') }}</h2>
        <span class="muted">{{ matches.length }} / {{ rows.length }}</span>
      </div>
      <Notice v-if="!matches.length">{{ rows.length?t('无匹配绑定。','No matches.'):t('尚无绑定。','No bindings yet.') }}</Notice>
      <article v-for="row in matches.slice(25*(activePage-1),25*activePage)" :key="row.id" class="binding" :data-anchor="row.id">
        <div class="linkage">
          <div>
            <p class="muted">{{ t('出口','Exit') }} · {{ kind(row.target_type) }} · {{ t('顺序','Priority') }} {{ row.sort_order }}</p>
            <RouterLink :to="view(row)">{{ refs.name(row.target_type,row.target_id) }}</RouterLink>
          </div>
          <svg width="24" height="24" viewBox="0 0 24 24" aria-hidden="true"><path d="M3 12h17m-7-7 7 7-7 7" /></svg>
          <div><p class="muted">{{ t('前置','Dialer') }} · {{ kind(row.dialer_type) }}</p><strong>{{ refs.name(row.dialer_type,row.dialer_id) }}</strong></div>
        </div>
        <div>
          <strong :class="{missing:row.enabled&&refs.missing(row)}">{{ describe(row) }}</strong>
          <p v-if="effectMap.has(row.id)" class="muted">{{ t('胜出 / 目标','Won / targets') }} {{ effectMap.get(row.id)?.chain_count }} / {{ effectMap.get(row.id)?.target_count }}</p>
        </div>
        <div class="row"><RouterLink :to="edit(row)">{{ t('编辑','Edit') }}</RouterLink><button :disabled="blocked||(!row.enabled&&(unverified||refs.missing(row)))" @click="change(row)">{{ row.enabled?t('停用','Disable'):t('启用','Enable') }}</button></div>
      </article>
      </section>
      <Pager v-if="matches.length" :page="activePage" :page-size="25" :total="matches.length" @update:page="go" />
    </template>
  </template>
  <ResolvedPaths v-if="!editing&&validEffects&&effects&&(selected||showLedger==='paths')" :resolution="effects" :bindings="rows" :focus="selected?.id" />
</template>
<style scoped>
.views { position:relative; display:inline-grid; grid-template-columns:repeat(2,minmax(0,1fr)); isolation:isolate }
.views::before { content:""; position:absolute; inset:4px auto 4px 4px; width:calc(50% - 6px); background:var(--surface); box-shadow:var(--shadow); border:1px solid var(--line); border-radius:9px; z-index:-1 }
.views.paths::before { transform:translateX(calc(100% + 4px)) }
.views>button[aria-pressed=true] { background:transparent; border-color:transparent; box-shadow:none }
@media (prefers-reduced-motion:no-preference) {
  .views::before { transition:transform var(--motion-enter) var(--ease-out) }
}
.detail,.bindings { container-type:inline-size; overflow-wrap:anywhere; font-variant-numeric:tabular-nums }
.bindings>.csp-head,.binding { padding:16px }
.binding { display:grid; grid-template-columns:minmax(0,3fr) minmax(0,1fr) auto; align-items:center; gap:16px; border-top:1px solid var(--line) }
.binding:hover { background:var(--hover) }
.linkage { display:grid; align-items:center; grid-template-columns:minmax(0,1fr) auto minmax(0,1fr); gap:12px }
.linkage a { font-weight:650 }
.linkage p { margin:0 0 4px }
.linkage svg { fill:none; stroke:var(--accent); stroke-linecap:round; stroke-linejoin:round; stroke-width:1.75 }
.missing { color:var(--danger) }
@container (max-width:48rem) {
  .binding { grid-template-columns:minmax(0,1fr) auto; gap:12px }
  .linkage { grid-column:1/-1 }
}
@container (max-width:30rem) {
  .binding { padding:12px; grid-template-columns:minmax(0,1fr) }
  .linkage { grid-template-columns:minmax(0,1fr); gap:4px }
  .linkage svg { transform:rotate(90deg) }
}
</style>
