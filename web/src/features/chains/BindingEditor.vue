<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, ApiError } from '@/api/client'
import { useDraft, confirmDiscard } from '@/draft'
import { session } from '@/features/auth/session'
import { t } from '@/locale'
import { Notice, PageHeader } from '@/ui'
import { backToList } from '@/router'
import { useLifetime } from '../subscriptions/sources'
import { chains, chainError, references, kind, targets, dialers, type Binding, type Config, type Resolution, type Candidates, type Saved } from './bindings'
import ReferencePicker from './ReferencePicker.vue'
import ResolvedPaths from './ResolvedPaths.vue'

const props=defineProps<{id:string;config:Config;options?:Candidates;unverified:boolean}>()
const emit=defineEmits<{reload:[]}>()
const route=useRoute(), router=useRouter(), life=useLifetime()
const creating=props.id==='new'
const server=computed(()=>props.config.bindings.find(row=>row.id===props.id))
function initial():Binding {
  if(server.value) return {...server.value}
  const type=route.query.target_type==='node_group'?'node_group':'node'
  return {target_type:type,target_id:String(route.query.target_id??''),dialer_type:'node',dialer_id:'',enabled:true,sort_order:0,note:''}
}
const before=ref(initial()), draft=ref(initial()), version=ref(props.config.version)
const conflict=ref(false), fault=ref(''), busy=ref(false), saved=ref(false)
const preview=shallowRef<Resolution>(), previewError=ref(''), reading=ref(false), retry=ref(0)
const dirty=computed(()=>!saved.value&&JSON.stringify(before.value)!==JSON.stringify(draft.value))
useDraft(()=>dirty.value)
const ready=computed(()=>!!props.options&&!props.unverified)
const missing=computed(()=>ready.value&&references(props.options).missing(draft.value))
const valid=computed(()=>{
  const b=draft.value
  return !!b.target_id && !!b.dialer_id && Number.isSafeInteger(b.sort_order) && !!version.value && !conflict.value && (!b.enabled || (ready.value&&!missing.value))
})
const snapshot=computed(()=>[...props.config.bindings.filter(row=>row.id!==props.id),draft.value])
function applyLatest(keep:boolean) {
  if (!creating&&!server.value) return
  if (!keep&&dirty.value&&!confirmDiscard()) return
  const latest=initial()
  before.value=latest
  draft.value=keep?{...draft.value,id:latest.id,revision:latest.revision}:initial()
  version.value=props.config.version;fault.value='';conflict.value=false
}
function fail(e:unknown) {
  if (e instanceof ApiError&&e.status===409) { conflict.value=true;fault.value=chainError(e);emit('reload') }
  return chainError(e)
}
watch([draft,valid,retry,version,()=>session.generation],(_,__,invalidate)=>{
  preview.value=undefined;previewError.value='';reading.value=false
  if (!valid.value) return
  const control=new AbortController()
  const body={binding:{...draft.value},config_version:version.value}
  reading.value=true
  const timer=window.setTimeout(async()=>{
    try {
      const result=await api.post<Resolution>(`${chains}/preview`,body,{signal:control.signal})
      if (control.signal.aborted) return
      if (result.version!==body.config_version) throw new ApiError(409,'version_mismatch','')
      preview.value=result
    } catch(e) {if (!control.signal.aborted) previewError.value=fail(e)}
    finally {if(!control.signal.aborted) reading.value=false}
  },250)
  invalidate(()=>{window.clearTimeout(timer);control.abort()})
},{immediate:true,deep:true,flush:'sync'})
async function save() {
  if (!valid.value||!preview.value||busy.value||saved.value) return
  busy.value=true;fault.value=''
  const generation=session.generation
  const body={binding:{...draft.value},config_version:version.value}
  try {
    const result=creating?await api.post<{binding:Saved}>(chains,body,{signal:life.signal}):
      await api.put<{binding:Saved}>(`${chains}/${encodeURIComponent(props.id)}`,{...body,expected_revision:before.value.revision},{signal:life.signal})
    if (!life.current(generation)) return
    saved.value=true
    await router.replace({name:'chains-detail',params:{id:result.binding.id}})
  }catch(e){if(life.current(generation)) fault.value=fail(e)}finally{busy.value=false}
}
</script>
<template>
  <PageHeader :title="creating?t('添加一跳','Add a hop'):t('编辑绑定','Edit binding')" :description="t('为出口指定前置跳板。流量先到跳板，再到出口。预览不保存配置。','Assign a dialer to an exit. Traffic reaches the dialer first. Preview does not save changes.')">
    <button @click="backToList">{{ t('返回列表','Back to list') }}</button>
  </PageHeader>
  <form @submit.prevent="save">
    <fieldset class="stack" :disabled="busy||saved">
      <section class="csp-panel stack">
        <div class="csp-head">
          <h2>{{ t('绑定关系','Binding') }}</h2>
          <label class="row"><input type="checkbox" v-model="draft.enabled">{{ t('启用绑定','Enable binding') }}</label>
        </div>
        <div class="grid">
          <div class="stack">
            <label class="field">{{ t('出口类型','Target type') }}<select v-model="draft.target_type" @change="draft.target_id='' "><option v-for="type in targets" :key="type" :value="type">{{ kind(type) }}</option></select></label>
            <ReferencePicker v-if="options" :options="options" v-model="draft.target_id" :type="draft.target_type" :disabled="!ready" :label="t('出口目标','Target')" />
          </div>
          <div class="stack">
            <label class="field">{{ t('前置跳板类型','Dialer type') }}<select v-model="draft.dialer_type" @change="draft.dialer_id='' "><option v-for="type in dialers" :key="type" :value="type">{{ kind(type) }}</option></select></label>
            <ReferencePicker v-if="options" :options="options" v-model="draft.dialer_id" :type="draft.dialer_type" :disabled="!ready" :label="t('前置跳板','Dialer')" />
          </div>
        </div>
        <div class="grid priority">
          <label class="field">{{ t('同层顺序（小值优先）','Priority within tier (lower first)') }}<input v-model.number="draft.sort_order" type="number" required></label>
          <label class="field">{{ t('备注','Note') }}<input v-model="draft.note"></label>
        </div>
        <p class="muted">{{ t('节点优先于策略组，策略组优先于订阅。同层顺序相同时按 ID 升序。','Nodes take precedence over groups, then subscriptions. Priority ties use ascending ID.') }}</p>
      </section>
      <Notice v-if="missing && draft.target_id && draft.dialer_id" tone="warning">{{ t('引用已失效。请重新选择，或停用绑定。','A reference is unavailable. Choose another or disable this binding.') }}</Notice>
      <Notice v-if="fault" tone="error">{{ fault }}</Notice>
      <div v-if="conflict" class="stack csp-panel">
        <template v-if="server||creating">
          <p>{{ t('最新配置','Latest version') }} · {{ config.version }}</p>
          <p v-if="server">{{ server.target_id }} → {{ server.dialer_id }} · {{ server.sort_order }} · {{ server.note }} · {{ server.enabled?t('启用','Enabled'):t('停用','Disabled') }}</p>
          <div class="row"><button type="button" :disabled="unverified" @click="applyLatest(true)">{{ t('保留草稿并重新预览','Keep draft and preview again') }}</button><button type="button" :disabled="unverified" @click="applyLatest(false)">{{ t('重载新版','Use latest') }}</button></div>
        </template>
        <Notice v-else tone="warning">{{ t('原绑定已经删除，草稿不会被转为新建。','This binding was deleted. Your draft will not be recreated.') }}</Notice>
      </div>
      <p v-else-if="reading" role="status">{{ t('正在预览…','Previewing…') }}</p>
      <Notice v-else-if="previewError" tone="error" @retry="retry++">{{ previewError }}</Notice>
      <ResolvedPaths v-else-if="preview" :resolution="preview" :bindings="snapshot" :focus="draft.id??'preview-temp-binding'" preview />
      <div><button class="primary" :disabled="!preview||!valid||busy||saved">{{ busy ? t('保存中…','Saving…') : t('保存','Save') }}</button></div>
    </fieldset>
  </form>
</template>
<style scoped>
fieldset { margin:0; padding:0; border:0; min-width:0; overflow-wrap:anywhere }
.priority { padding-top:16px; border-top:1px solid var(--line) }
</style>
