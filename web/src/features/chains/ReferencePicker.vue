<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { t } from '@/locale'
import { Overlay, Pager } from '@/ui'
import { candidates, kind, type Candidates, type Target } from './bindings'
import NodeChoices from './NodeChoices.vue'

const props=defineProps<{options:Candidates;type:Target;label:string;modelValue:string;disabled:boolean}>()
const emit=defineEmits<{'update:modelValue':[string]}>()
const open=ref(false), search=ref(''),page=ref(1)
const items=computed(()=>candidates(props.options,props.type))
const selected=computed(()=>items.value.find(item=>item.id===props.modelValue))
const matches=computed(()=>items.value.filter(item=>[item.name,item.id].some(s=>s.toLowerCase().includes(search.value.toLowerCase()))))
function choose(id:string) {emit('update:modelValue',id);open.value=false}
watch([search,open],()=>page.value=1)
watch(()=>props.type,()=>search.value='')
</script>
<template>
  <div class="field">
    <span>{{ label }}</span>
    <button type="button" :disabled="disabled" aria-haspopup="dialog" :aria-expanded="open" :aria-label="label" @click="open=true"><span>{{ selected?`${selected.name} · ${selected.id.slice(-8)}`:modelValue||t('选择','Choose') }}</span></button>
    <Overlay :open="open" :title="`${label} · ${kind(type)}`" @close="open=false">
      <div class="stack" v-if="open">
        <NodeChoices v-if="type==='node'" :items="items" :selected="modelValue" @choose="choose" />
        <template v-else>
          <input v-model="search" type="search" :aria-label="t('查找候选','Find candidates')" :placeholder="t('按名称或编号查找','Name or ID')">
          <p v-if="!matches.length">{{ t('没有匹配候选。','No matching candidates.') }}</p>
          <button v-for="row in matches.slice((page-1)*25,page*25)" :key="row.id" type="button" :disabled="row.enabled===false" :aria-pressed="row.id===modelValue" @click="choose(row.id)">{{ row.name }} · {{ row.id.slice(-8) }}</button>
          <Pager v-if="matches.length" :page="page" :page-size="25" :total="matches.length" @update:page="page=$event" />
        </template>
      </div>
    </Overlay>
  </div>
</template>
<style scoped>
button span{overflow:hidden;white-space:nowrap;text-overflow:ellipsis}button[aria-pressed=true]{outline:2px solid var(--accent);outline-offset:-2px}
</style>
