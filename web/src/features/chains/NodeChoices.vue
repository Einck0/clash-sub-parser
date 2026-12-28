<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { api } from '@/api/client'
import { t, locale } from '@/locale'
import { MultiSelect, Notice, Pager } from '@/ui'
import { classes } from '../nodes/evidence'
import { sources } from '../nodes/inventory'
import { complete, useRead } from '../probes/reads'
import { options } from '../probes/tasks'
import type { Candidate } from './bindings'

const props=defineProps<{items:Candidate[];selected:string}>()
const emit=defineEmits<{choose:[id:string]}>()
const names=computed(()=>new Map(props.items.map(item=>[item.id,item.name])))
const subscriptions=useRead(sources)
interface Revision {revision_id:string;provider_selection:{providers:{provider:string}[]}}
const policies=useRead(signal=>complete<Revision>('/api/v1/ip-risk/policies',signal,item=>item.revision_id))
const providers=computed(()=>{
  const ids=new Set(['scamalytics'])
  for (const row of policies.data.value??[]) for(const item of row.provider_selection.providers) ids.add(item.provider)
  return [...ids].map(value=>({value,label:value}))
})
const regions=computed(()=>{
  const display=new Intl.DisplayNames([locale.value],{type:'region'})
  const result=[]
  for (const x of 'ABCDEFGHIJKLMNOPQRSTUVWXYZ') for(const y of 'ABCDEFGHIJKLMNOPQRSTUVWXYZ') {
    const value=x+y, name=display.of(value)
    if (name&&name!==value&&value!=='ZZ') result.push({value,label:`${value} · ${name}`})
  }
  return result
})
const choices=computed(()=>[
  {key:'subscription_id',label:t('来源','Sources'),options:subscriptions.data.value??[]},
  {key:'protocol',label:t('协议','Protocols'),options:options(['ss','vmess','vless','trojan','hysteria2','wireguard','tuic','http','socks5','anytls'])},
  {key:'health_status',label:t('健康','Health'),options:options(['healthy','unhealthy','unknown'])},
  {key:'network_class',label:t('出口网络','Exit network'),options:options(classes)},
  {key:'exit_region',label:t('出口地区','Exit region'),options:regions.value},
  {key:'ip_risk_band',label:t('IP 风险','IP risk'),options:options(['low','medium','high','unknown'])},
  {key:'risk_band',label:t('策略风险','Policy risk'),options:options(['low','medium','high','critical','unknown'])},
  {key:'risk_decision',label:t('风险决策','Risk decision'),options:options(['allow','review','block','unknown'])},
  {key:'risk_status',label:t('评估状态','Assessment status'),options:options(['available','unknown','error','stale'])},
  {key:'risk_provider',label:t('评估来源','Risk provider'),options:providers.value},
])
const filters=ref<Record<string,string[]>>({}), search=ref(''), text=ref(''), page=ref(1)
const count=computed(()=>Object.values(filters.value).filter(values=>values.length).length)
const query=computed(()=>({search:search.value||undefined,...filters.value}))
const {data,busy,error,refresh}=useRead(async signal=>{
  const result=await api.get<{items:{logical_id:string}[];page:number;total:number}>('/api/v1/nodes',{
    params:{...query.value,scope:'enabled_subscriptions',active_only:true,page:page.value,page_size:25},signal,
  })
  return {ids:result.items.map(n=>n.logical_id),total:result.total}
})
watch(query,()=>{if(page.value!==1) page.value=1;else void refresh()})
watch(page,()=>void refresh())
function reset(){filters.value={};text.value=search.value=''}
</script>
<template>
  <form class="row" @submit.prevent.stop="search=text.trim()">
    <input v-model="text" type="search" :aria-label="t('查找节点','Find nodes')" :placeholder="t('查找节点','Find nodes')">
    <button>{{ t('搜索','Search') }}</button><button type="button" class="ghost" @click="reset">{{ t('重置','Reset') }}</button>
  </form>
  <details>
    <summary>{{ t('筛选条件','Filters') }} · {{ count }}</summary>
    <div class="grid">
      <MultiSelect v-for="choice in choices" :key="choice.key" :label="choice.label" :options="choice.options" :model-value="filters[choice.key]??[]" @update:model-value="filters[choice.key]=$event" />
    </div>
  </details>
  <Notice v-if="subscriptions.error.value" tone="error" @retry="subscriptions.refresh">{{ subscriptions.error.value }}</Notice>
  <Notice v-if="policies.error.value" tone="error" @retry="policies.refresh">{{ policies.error.value }}</Notice>
  <Notice v-if="error" tone="error" @retry="refresh">{{ error }}</Notice>
  <p v-else-if="busy" role="status">{{ t('正在查找…','Searching…') }}</p>
  <template v-else-if="data">
    <p v-if="!data.total">{{ t('没有匹配节点。','No matching nodes.') }}</p>
    <Notice v-if="data.ids.some(id=>!names.has(id))" tone="warning">{{ t('部分节点不在跳点候选内。来源变化后请重读。','Some nodes are not eligible hops. Reload after source changes.') }}</Notice>
    <div v-if="data.ids.some(id=>names.has(id))" class="csp-list choices">
      <template v-for="id in data.ids" :key="id">
        <button v-if="names.has(id)" type="button" :aria-pressed="selected===id" :class="{'is-current':selected===id}" @click="emit('choose',id)">
          <span>{{ names.get(id) }} · {{ id.slice(-8) }}</span>
          <span v-if="selected===id">{{ t('已选择','Selected') }}</span>
        </button>
      </template>
    </div>
    <Pager v-if="data.total" :page="page" :page-size="25" :total="data.total" @update:page="page=$event" />
  </template>
</template>
<style scoped>
summary { cursor:pointer; padding-block:12px }
form input { flex:1 1 10rem }
.choices button { width:100%; border:0; justify-content:space-between; padding:12px }
.choices button+button { border-top:1px solid var(--line) }
.choices span { min-width:0; overflow-wrap:anywhere; white-space:normal; text-align:start }
</style>
