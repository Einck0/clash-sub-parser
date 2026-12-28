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
  <section class="csp-list paths" :class="{'csp-changed':preview}">
    <div class="stack filters">
    <div class="csp-head" role="status">
      <h2>{{ preview?t('预览结果','Preview'):t('当前解析效果','Resolved paths') }}</h2>
      <span class="muted">{{ t('流量顺序：客户端 → 跳板（如有）→ 出口','Traffic: client → dialers (if any) → exit') }}</span>
    </div>
    <template v-if="effect">
      <dl>
        <div><dt>{{ t('覆盖','Targets') }}</dt><dd>{{ effect.target_count }}</dd></div>
        <div><dt>{{ t('胜出','Won') }}</dt><dd class="won">{{ effect.chain_count }}</dd></div>
        <div><dt>{{ t('重合跳过','Skipped overlap') }}</dt><dd>{{ effect.skip_count }}</dd></div>
        <div><dt>{{ t('被覆盖','Overridden') }}</dt><dd>{{ effect.overridden_count }}</dd></div>
      </dl>
      <LongText v-if="effect.skip_samples?.length" :label="t('重合样本','Overlap samples')" :text="effect.skip_samples.join(' · ')" />
    </template>
    <p v-else-if="focus" class="muted">{{ t('此绑定没有生效记录。','No active effect recorded for this binding.') }}</p>
    <div class="row">
      <input v-model="search" type="search" :aria-label="t('搜索出口或跳板','Find exit or dialer')" :placeholder="t('搜索出口或跳板','Find exit or dialer')">
      <MultiSelect v-model="scope" :label="t('出口范围','Exit scope')" :options="[...(focus?[{value:'selected',label:t('当前绑定','This binding')}]:[]),{value:'other',label:focus?t('其他绑定','Other bindings'):t('已绑定','Bound')},{value:'direct',label:t('无跳板','No dialer')}]" />
    </div>
    <p v-if="focus&&!scope.length" class="muted">{{ t('默认仅显示当前绑定胜出的出口。','Showing exits won by this binding by default.') }}</p>
    <p v-if="!filtered.length">{{ resolution.nodes.length ? t('没有匹配的出口。','No matching exits.') : t('本次没有可解析的出口。','No exits in this resolution.') }}</p>
    </div>
    <article v-for="row in filtered.slice(25*(page-1),25*page)" :key="row.logical_id" class="route">
      <ol><li>{{ t('客户端','Client') }}</li><li v-for="(hop,n) in path(row)" :key="n">{{ hop }}</li></ol>
      <RouterLink v-if="!preview && row.chain_binding_id" :to="{name:'chains-action',params:{id:row.chain_binding_id,action:'edit'}}">{{ t('编辑来源绑定','Edit winning binding') }}</RouterLink>
    </article>
    <div v-if="filtered.length" class="paging">
      <Pager :page="page" :page-size="25" :total="filtered.length" @update:page="page=$event" />
    </div>
  </section>
</template>
<style scoped>
.paths { font-variant-numeric:tabular-nums; overflow-wrap:anywhere }
.filters,.paging { padding:16px }
input[type=search] { flex:1 1 12rem }
dl { display:grid; grid-template-columns:repeat(auto-fit,minmax(min(100%,9rem),1fr)); gap:16px; margin:0; padding-block:12px; border-block:1px solid var(--line) }
dt { color:var(--muted) }
dd { margin:4px 0 0; font-size:1.5rem; font-weight:650 }
.won { color:var(--accent) }
.route { display:flex; align-items:center; justify-content:space-between; flex-wrap:wrap; gap:12px; border-top:1px solid var(--line); padding:12px 16px }
ol { display:flex; flex-wrap:wrap; gap:8px 36px; padding-inline-start:24px; margin:0; min-width:0 }
li::marker { color:var(--muted) }
li:last-child { font-weight:650 }
</style>
