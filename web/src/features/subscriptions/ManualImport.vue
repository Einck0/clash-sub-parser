<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { t } from '@/locale'
import { api, ApiError } from '@/api/client'
import { session } from '@/features/auth/session'
import { useDraft } from '@/draft'
import { backToList } from '@/router'
import { Notice, PageHeader } from '@/ui'
import { root, intentKey, useLifetime, explain } from './sources'

const router=useRouter(), life=useLifetime()
let serial=0
function blank() { return {key:++serial,name:'',server:'',port:'',username:'',password:''} }
const rows=ref([blank()]), name=ref(''), enabled=ref(true), saving=ref(false), fault=ref(''), uncertain=ref(false)
const imported=ref<{id:string;imported_count:number}>()
const form = ref<HTMLFormElement | null>(null)
async function addNode() {
  rows.value.push(blank())
  await nextTick()
  form.value?.querySelectorAll<HTMLInputElement>('.node-name').item(rows.value.length - 1)?.focus()
}
const dirty=computed(()=>!imported.value && (!!name.value || !enabled.value || rows.value.length>1 || rows.value.some(({key,...row})=>Object.values(row).some(Boolean))))
useDraft(()=>dirty.value)
let key=''
watch([rows,name,enabled],()=>{key='';fault.value='';uncertain.value=false},{deep:true,flush:'sync'})
watch(()=>session.generation,()=>{
  saving.value=false
  for (const row of rows.value) { row.username='';row.password='' }
  key=''
})
async function submit() {
  if (saving.value||imported.value) return
  const generation=session.generation
  const nodes=rows.value.map(({key,...data})=>({...data,port:Number(data.port)}))
  const invalid=nodes.findIndex(row=>!!row.username!==!!row.password)
  if (invalid>=0) {fault.value=t(`第 ${invalid+1} 行需要同时填写用户名和密码。`,`Row ${invalid+1} requires both username and password.`);return}
  key ||= intentKey()
  saving.value=true;fault.value=''
  try {
    const result=await api.post<{id:string;imported_count:number}>(`${root}/manual`,{name:name.value,enabled:enabled.value,nodes},{headers:{'Idempotency-Key':key},signal:life.signal})
    if (!life.current(generation)) return
    imported.value=result;rows.value=[];name.value=''
    await router.replace({name:'subscriptions-detail',params:{id:result.id}})
  } catch (error) {
    if (!life.current(generation)) return
    const field=error instanceof ApiError ? (error.details as {field?:string})?.field : ''
    const line=/^nodes\.(\d+)\.(name|port|server|username|password|object)$/.exec(field??'')
    uncertain.value=!(error instanceof ApiError)||!error.status||error.status>=500||error.code==='invalid_response'
    fault.value=line?t(`第 ${line[1]} 行 · ${line[2]} 无效，请核对格式和重复连接。`,`Row ${line[1]} · invalid ${line[2]}. Check format and duplicates.`):explain(error)
  } finally { if (life.current(generation)) saving.value=false }
}
</script>
<template>
  <PageHeader :title="t('手动导入 HTTP 节点','Import HTTP nodes')" :description="t('一次导入整批节点，不抓取、不立即探测。用户名和密码需成对填写。','Import the batch as one source. No fetch or immediate probe. Enter both credentials or neither.')">
    <button @click="backToList">{{ t('返回列表','Back to list') }}</button>
  </PageHeader>
  <Notice v-if="imported" tone="success">{{ t('已导入','Imported') }} {{ imported.imported_count }}</Notice>
  <form v-else ref="form" class="csp-panel import" autocomplete="off" :aria-busy="saving" @submit.prevent="submit">
    <fieldset :disabled="saving" class="stack">
      <div class="csp-head">
        <h2>{{ t('来源信息','Source information') }}</h2>
        <label><input v-model="enabled" type="checkbox">{{ t('启用来源','Enable source') }}</label>
      </div>
      <label class="field">{{ t('订阅名称','Subscription name') }}<input v-model="name" required></label>
      <section v-for="(row,i) in rows" :key="row.key" class="section stack csp-changed">
        <div class="csp-head"><h2>{{ t('节点','Node') }} {{ i+1 }}</h2><button type="button" class="ghost" :disabled="rows.length===1" @click="rows.splice(i,1)">{{ t('移除此行','Remove row') }}</button></div>
        <div class="node-fields">
          <label class="field">{{ t('节点名称','Node name') }}<input v-model="row.name" class="node-name" required></label>
          <label class="field">{{ t('服务器','Server') }}<input v-model="row.server" required :placeholder="t('域名或 IP，不含协议','Host or IP, no scheme')"></label>
          <label class="field">{{ t('端口','Port') }}<input v-model="row.port" type="number" min="1" max="65535" required></label>
          <label class="field">{{ t('用户名','Username') }}<input v-model="row.username" type="password" autocomplete="new-password"></label>
          <label class="field">{{ t('密码','Password') }}<input v-model="row.password" type="password" autocomplete="new-password"></label>
        </div>
      </section>
      <Notice v-if="fault" tone="error">{{ fault }}</Notice>
      <Notice v-if="uncertain" tone="warning">{{ t('导入结果未确认。请先核对列表；不修改内容重试会沿用原请求编号。','Import unconfirmed. Check the list first. Retrying unchanged input reuses the original request key.') }}</Notice>
      <div class="csp-head controls">
        <button type="button" @click="addNode">{{ t('添加节点','Add node') }}</button>
        <span class="muted">{{ t('节点数','Nodes') }} · {{ rows.length }}</span>
        <button class="primary">{{ saving ? t('导入中…','Importing…') : uncertain?t('重试导入','Retry import'):t('导入','Import') }}</button>
      </div>
    </fieldset>
  </form>
</template>
<style scoped>
.import { border-radius: 16px; }
fieldset { border: 0; padding: 0; }
.section { padding: 16px 0; }
.node-fields { display: grid; gap: 16px; grid-template-columns: minmax(0,1fr) minmax(0,1fr) 8rem; }
.controls { padding-top: 16px; border-top: 1px solid var(--line); }
.controls span { margin-inline-end: auto; }
@media (max-width: 671px) {
  .node-fields { grid-template-columns: minmax(0,1fr); }
}
</style>
