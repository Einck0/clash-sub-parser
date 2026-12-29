<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { api } from '@/api/client'
import { useDraft } from '@/draft'
import { t } from '@/locale'
import { Notice } from '@/ui'
import { base, builtins } from '../policy/model'
import { categoryOf, targetOf, type Placement, type Rule } from './model'
import { allowsNoResolve, isFallback, parseRule, ruleTypes, serializeRule } from './expression'
import type { Workspace, Write } from './workspace'
import TargetSelect from './TargetSelect.vue'
import PlacementSelect from './PlacementSelect.vue'

const props = defineProps<{book:Workspace; source?:Rule; preselect:string; write:Write; locked:boolean}>()
const emit = defineEmits<{saved:[id:string]}>()
// The initial baseline belongs to the draft, not the latest conflict read.
const original = props.source
const revision = props.book.revision
const initialCategory = original ? categoryOf(original,props.book.cats) : props.preselect
const category = ref(initialCategory)
const placement = ref<Placement|undefined>(original ? undefined : {kind:'end'})
const target = ref(original ? targetOf(original) : '')
const name = ref(original?.name || '')
const enabled = ref(original?.enabled ?? true)
const raw = ref(original?.expression ?? '')
const parsed = parseRule(raw.value)
const rawMode = ref(!!original && !parsed)
const fields = reactive(parsed ?? {kind:'DOMAIN-SUFFIX',value:'',noResolve:false})
const expression = computed(() => rawMode.value ? raw.value : serializeRule(fields))
const snapshot = computed(() => JSON.stringify([category.value,placement.value,target.value,name.value,enabled.value,expression.value]))
const baseline = ref(snapshot.value)
const dirty = computed(() => baseline.value !== snapshot.value)
useDraft(() => dirty.value)
const targetName = computed(() => builtins.includes(target.value) ? target.value : props.book.targets.find(group => group.id === target.value)?.name)
const invalidPosition = computed(() => {
  const selected = placement.value
  if (category.value && !props.book.cats.some(cat => cat.id === category.value)) return true
  if (!selected || selected.kind === 'end') return false
  return !props.book.items.some(row => row.id === selected.reference_id && row.id !== original?.id && categoryOf(row,props.book.cats) === category.value)
})
const similar = computed(() => props.book.items.filter(row => row.expression === expression.value))
const stale = computed(() => revision !== props.book.revision || (!!original && !props.source))
const valid = computed(() => !stale.value && !invalidPosition.value && !!targetName.value && (rawMode.value ? !!raw.value.trim() : isFallback(fields.kind) || (!!fields.value.trim() && !fields.value.includes(',') && (fields.kind === 'PROCESS-NAME' || !/\s/.test(fields.value)))))
const examples:Record<string,string> = {'DOMAIN-SUFFIX':'example.org',DOMAIN:'www.example.org','DOMAIN-KEYWORD':'video','IP-CIDR':'192.0.2.0/24','IP-CIDR6':'2001:db8::/32','SRC-IP-CIDR':'10.0.0.0/8',GEOIP:'CN',GEOSITE:'cn','PROCESS-NAME':'browser.exe','DST-PORT':'443','SRC-PORT':'8000-8080',PORT:'80/443'}
const labels = computed<Record<string,string>>(() => ({'DOMAIN-SUFFIX':t('域名后缀','Domain suffix'),DOMAIN:t('精确域名','Exact domain'),'DOMAIN-KEYWORD':t('域名关键词','Domain keyword'),'IP-CIDR':t('IPv4 网段','IPv4 network'),'IP-CIDR6':t('IPv6 网段','IPv6 network'),'SRC-IP-CIDR':t('来源网段','Source network'),GEOIP:t('IP 地区','IP region'),GEOSITE:t('站点分类','Site category'),'PROCESS-NAME':t('进程名称','Process name'),'DST-PORT':t('目标端口','Destination port'),'SRC-PORT':t('来源端口','Source port'),PORT:t('目标端口','Destination port'),MATCH:t('兜底','Fallback'),FINAL:t('兜底','Fallback')}))
function changeMode(toRaw:boolean) {
  if (rawMode.value === toRaw) return
  if (toRaw) raw.value = serializeRule(fields)
  else {
    const structured = parseRule(raw.value)
    if (!structured && raw.value && raw.value !== serializeRule(fields)) return
    if (structured) Object.assign(fields,structured)
    else if (!raw.value) Object.assign(fields,{kind:'DOMAIN-SUFFIX',value:'',noResolve:false})
  }
  rawMode.value = toRaw
}
function chooseType(kind:string) {
  if (kind === 'raw') {
    raw.value = fields.value || isFallback(fields.kind) ? expression.value : 'RULE-SET,'
    rawMode.value = true
  } else {
    fields.kind = kind
    fields.noResolve = false
  }
}
function changeCategory(value:string) {
  category.value = value
  placement.value = original && value === initialCategory ? undefined : {kind:'end'}
}
function save() {
  if (props.locked || !dirty.value || !valid.value) return
  const body = {
    ...(!original || expression.value !== original.expression ? {expression:expression.value} : {}),
    ...(!original || category.value !== initialCategory ? (category.value ? {category_id:category.value} : {category_id:'',category:''}) : {}),
    ...(!original || target.value !== targetOf(original) ? (builtins.includes(target.value) ? {builtin_target:target.value} : {target_group_id:target.value}) : {}),
    ...(!original || name.value !== (original.name || '') ? {name:name.value} : {}),
    ...(!original || enabled.value !== original.enabled ? {enabled:enabled.value} : {}),
    ...(placement.value ? {placement:placement.value} : {}),
  }
  void props.write(options => original ? api.patch(`${base}/rules/${encodeURIComponent(original.id)}`,body,options) : api.post(`${base}/rules`,{...body,kind:'policy',revision_id:revision},options), result => {
    baseline.value = snapshot.value
    emit('saved',original?.id || (result as Rule)?.id)
  })
}
</script>
<template>
  <form class="stack editor csp-panel" autocomplete="off" @submit.prevent="save">
    <Notice v-if="stale" tone="warning">{{ t('修订已切换或规则已删除，请复制草稿后返回列表。','The revision changed or this rule was deleted. Copy your draft before returning.') }}</Notice>
    <Notice v-else-if="original && source && original !== source" tone="warning">
      {{ t('当前已保存','Now saved') }} · {{ source.name }} · {{ source.expression }} → {{ source.builtin_target || book.targets.find(group => group.id === source?.target_group_id)?.name || t('目标失效','Missing target') }} · {{ source.enabled ? t('启用','Enabled') : t('禁用','Disabled') }} · {{ book.cats.find(cat => cat.id === categoryOf(source!,book.cats))?.name || t('未分类','Uncategorized') }}
    </Notice>
    <fieldset class="stack" :disabled="locked">
      <div class="row csp-head"><h2>{{ t('匹配条件','Match') }}</h2>
        <div class="row csp-segment">
          <button type="button" :aria-pressed="!rawMode" :disabled="rawMode && !!raw && !parseRule(raw) && raw !== serializeRule(fields)" @click="changeMode(false)">{{ t('表单','Form') }}</button>
          <button type="button" :aria-pressed="rawMode" @click="changeMode(true)">{{ t('原文','Raw') }}</button>
        </div>
      </div>
      <template v-if="rawMode">
        <label class="field">{{ t('表达式（不含去向）','Expression without destination') }}<textarea v-model="raw" required rows="3" spellcheck="false" :placeholder="'RULE-SET,https://example.org/rules.yaml,no-resolve'" /></label>
        <p class="muted">{{ t('复杂表达式保留原文，只有可无损转换时才可切回表单。RULE-SET 支持末尾 no-resolve。','Complex expressions stay raw. Form mode is available only for lossless conversions. RULE-SET accepts a trailing no-resolve.') }}</p>
      </template>
      <template v-else>
        <div class="inputs">
          <label class="field">{{ t('匹配类型','Match type') }}<select :value="fields.kind" @change="chooseType(($event.target as HTMLSelectElement).value)"><option v-for="kind in ruleTypes" :key="kind" :value="kind">{{ labels[kind] }} · {{ kind }}</option><option value="raw">{{ t('规则集 / 高级原文 · RULE-SET','Rule set / advanced raw · RULE-SET') }}</option></select></label>
          <label v-if="!isFallback(fields.kind)" class="field">{{ t('匹配值','Match value') }}<input v-model="fields.value" required :placeholder="examples[fields.kind]" spellcheck="false"></label>
        </div>
        <p v-if="fields.kind === 'DOMAIN-SUFFIX'" class="muted">{{ t('包含该域名及其所有子域名，不需要通配符。','Includes this domain and its subdomains. No wildcard needed.') }}</p>
        <p v-if="isFallback(fields.kind)" class="muted">{{ t('匹配所有剩余流量，位置由你决定，不自动移到最后。','Matches all remaining traffic. Placement is yours; this rule will not move to the end automatically.') }}</p>
        <label v-if="allowsNoResolve(fields.kind)"><input v-model="fields.noResolve" type="checkbox">{{ t('不触发域名解析','Skip DNS resolution') }} · no-resolve</label>
      </template>
      <h2>{{ t('流量去向','Route to') }}</h2>
      <TargetSelect v-model="target" :groups="book.targets" />
      <h2>{{ t('匹配位置','Placement') }}</h2>
      <label class="field">{{ t('分类','Category') }}<select :value="category" @change="changeCategory(($event.target as HTMLSelectElement).value)"><option value="">{{ t('未分类','Uncategorized') }}</option><option v-for="cat in book.cats" :key="cat.id" :value="cat.id">{{ cat.name }}</option></select></label>
      <PlacementSelect v-model="placement" :book="book" :category="category" :current="original?.id" :keep="!!original && category === initialCategory" />
      <Notice v-if="invalidPosition" tone="warning">{{ t('请检查分类和参照规则。','Check the category and reference rule.') }}</Notice>
      <details><summary>{{ t('名称与状态','Name and status') }} · {{ enabled ? t('启用','Enabled') : t('禁用','Disabled') }}</summary>
        <label class="field">{{ t('名称（可选）','Name (optional)') }}<input v-model="name"></label>
        <label><input v-model="enabled" type="checkbox">{{ t('启用规则','Enable rule') }}</label>
      </details>
    </fieldset>
    <div class="row csp-head">
      <div class="preview"><p class="muted">{{ t('草稿预览','Draft preview') }}</p><code>{{ expression }}</code> → <strong>{{ targetName || t('请选择去向','Choose a destination') }}</strong></div>
      <button class="primary" :disabled="locked || !valid || !dirty">{{ original ? t('保存更改','Save changes') : t('创建规则','Create rule') }}</button>
    </div>
    <details v-if="!original && similar.length" class="similar"><summary>{{ t('已保存的相同表达式','Saved rules with this expression') }} · {{ similar.length }}</summary><p v-for="row in similar" :key="row.id">{{ row.name }} · {{ row.expression }} → {{ row.builtin_target || book.targets.find(group => group.id === row.target_group_id)?.name || t('去向已失效','Missing destination') }}</p></details>
    <slot />
  </form>
</template>
<style scoped>
.editor { max-width:58rem; overflow-wrap:anywhere }
fieldset { border:0; padding:0; margin:0; min-width:0 }
.inputs { display:grid; grid-template-columns:repeat(auto-fit,minmax(min(100%,17rem),1fr)); gap:12px }
fieldset>h2,.preview { padding-top:12px; border-top:1px solid var(--line) }
.preview { flex:1 1 18rem }
summary { padding-block:10px }
.muted { font-size:.875rem }
</style>
