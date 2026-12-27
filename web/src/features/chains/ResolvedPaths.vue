<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { t } from '@/locale'
import { LongText, MultiSelect, Pager } from '@/ui'
import { paths, type Binding, type Resolution } from './bindings'
const props=defineProps<{resolution:Resolution;bindings:Binding[];focus?:string;preview?:boolean}>()
const page=ref(1), search=ref(''), scope=ref<string[]>([])
const path=computed(()=>paths(props.resolution.nodes,props.bindings))
const effect=computed(()=>props.resolution.effects.find(item=>item.binding_id===props.focus))
const filtered=computed(()=>props.resolution.nodes.filter(row=>{
  const status=!row.chain_binding_id?'direct':row.chain_binding_id===props.focus?'selected':'other'
  if (!scope.value.length && props.focus && status!=='selected') return false
  if (scope.value.length && !scope.value.includes(status)) return false
  const query=search.value.trim().toLowerCase()
  return [row.display_name,row.logical_id,row.dialer_proxy].some(s=>s?.toLowerCase().includes(query))
}))
watch([search,scope,()=>props.resolution],()=>page.value=1)
</script>
<template>
  <section class="section stack">
    <h2>{{ preview?t('预览结果','Preview'):t('当前解析效果','Resolved paths') }}</h2>
    <template v-if="effect">
      <p>{{ t('覆盖','Targets') }} {{ effect.target_count }} · {{ t('胜出','Won') }} {{ effect.chain_count }} · {{ t('重合跳过','Skipped overlap') }} {{ effect.skip_count }} · {{ t('被覆盖','Overridden') }} {{ effect.overridden_count }}</p>
      <LongText v-if="effect.skip_samples?.length" :label="t('重合样本','Overlap samples')" :text="effect.skip_samples.join(' · ')" />
    </template>
    <p v-else-if="focus" class="muted">{{ t('此绑定没有生效记录。','No active effect recorded for this binding.') }}</p>
    <div class="row">
      <input v-model="search" type="search" :aria-label="t('搜索出口或跳板','Find exit or dialer')" :placeholder="t('搜索出口或跳板','Find exit or dialer')">
      <MultiSelect v-model="scope" :label="t('出口范围','Exit scope')" :options="[...(focus?[{value:'selected',label:t('当前绑定','This binding')}]:[]),{value:'other',label:focus?t('其他绑定','Other bindings'):t('已绑定','Bound')},{value:'direct',label:t('无跳板','No dialer')}]" />
    </div>
    <p v-if="focus&&!scope.length" class="muted">{{ t('默认仅显示当前绑定胜出的出口。','Showing exits won by this binding by default.') }}</p>
    <p v-if="!filtered.length">{{ t('没有匹配的出口。','No matching exits.') }}</p>
    <article v-for="row in filtered.slice(25*(page-1),25*page)" :key="row.logical_id" class="route">
      <ol><li>{{ t('客户端','Client') }}</li><li v-for="(hop,n) in path(row)" :key="n">{{ hop }}</li></ol>
      <RouterLink v-if="!preview && row.chain_binding_id" :to="{name:'chains-action',params:{id:row.chain_binding_id,action:'edit'}}">{{ t('编辑来源绑定','Edit winning binding') }}</RouterLink>
    </article>
    <Pager v-if="filtered.length" :page="page" :page-size="25" :total="filtered.length" @update:page="page=$event" />
  </section>
</template>
<style scoped>
.route{border-bottom:1px solid var(--line);padding-bottom:12px;overflow-wrap:anywhere}ol{display:flex;flex-wrap:wrap;gap:12px 32px;padding-left:20px;margin:0}li::marker{font-family:var(--mono);color:var(--muted)}
</style>
