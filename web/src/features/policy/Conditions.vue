<script setup lang="ts">
import { computed, ref } from 'vue'
import { locale, t } from '@/locale'
import { MultiSelect, type Option } from '@/ui'
import { options } from '../probes/tasks'
import type { Condition } from './model'

const rows = defineModel<Condition[]>({required: true})
const props = defineProps<{subscriptions: Option[]; readonly?:boolean}>()
const field = ref('protocol')
const fields = computed<Record<string, string>>(() => ({
  protocol: t('协议','Protocol'), source_subscription_ids: t('订阅来源','Subscription'),
  display_name: t('显示名称','Display name'), health_status: t('健康','Health'),
  network_class: t('出口网络类别','Exit network'), exit_region: t('出口地区','Exit region'),
  ip_risk_band: t('IP 风险等级','IP risk'), ip_risk_score: t('IP 风险分','IP risk score'),
  probe_latency_ms: t('基线延迟 (ms)','Baseline latency (ms)'),
  probe_verdict: t('探针结果','Probe verdict'), platform_verdict: t('平台结果','Platform verdict'),
}))
const verdicts = ['available','restricted','unknown','error','abnormal','skipped']
const regions = computed(() => {
  const display = new Intl.DisplayNames([locale.value], {type:'region'})
  return 'AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS BT BV BW BY BZ CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ DE DJ DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HM HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP KE KG KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG UM US UY UZ VA VC VE VG VI VN VU WF WS XK YE YT ZA ZM ZW'.split(' ').map(value => ({value, label:`${value} · ${display.of(value)}`}))
})
const sets = computed<Record<string,Option[]>>(() => ({
  protocol: options(['ss','vmess','vless','trojan','hysteria2','wireguard','tuic','http','socks5','anytls']),
  source_subscription_ids: props.subscriptions, health_status: options(['healthy','unhealthy','unknown']),
  network_class: options(['residential','datacenter','mobile','business','unknown']), exit_region: regions.value,
  ip_risk_band: options(['low','medium','high','unknown']), probe_verdict: options([...verdicts,'stale']),
  platform_verdict: options(verdicts),
}))
const platforms = (kind?: string) => kind === 'ai' ? ['openai','claude','gemini','antigravity'] : ['netflix','disney','youtube']
function add() {
  const name = field.value
  const row: Condition = sets.value[name] ? {field:name, op:'in', values:[]} : {field:name, op:name === 'display_name' ? 'contains' : 'lte', value:''}
  if (name === 'probe_verdict') row.probe_kind = 'baseline'
  if (name === 'platform_verdict') { row.probe_kind = 'ai'; row.platform = 'openai' }
  rows.value.push(row)
}
const excluded = (row: Condition) => ['not_in','not_equals','not_contains'].includes(row.op)
function select(index:number, values:string[], exclude:boolean) {
  const {field, probe_kind, platform} = rows.value[index]
  rows.value[index] = {field, op:exclude ? 'not_in' : 'in', values,
    ...(probe_kind ? {probe_kind} : {}), ...(platform ? {platform} : {})}
}
const chosen = (row:Condition) => row.values ?? (row.value ? [row.value] : [])
function describe(row:Condition) {
  const choices = sets.value[row.field]
  const op = choices ? (excluded(row) ? t('排除','None of') : t('任一','Any of')) : row.op
  const values = chosen(row).map(value => choices?.find(option => option.value === value)?.label || value)
  return [fields.value[row.field],row.probe_kind,row.platform,op,values.join(', ')].filter(Boolean).join(' · ')
}
</script>
<template>
  <ul v-if="readonly"><li v-for="(row,i) in rows" :key="i">{{ describe(row) }}</li></ul>
  <div v-else class="stack">
    <p class="muted">{{ t('逐条同时满足；每条可选任一或排除全部。空选不生效。地区或探针缺少证据时，排除也不通过。','All rows must match. Choose any or exclude all selected values. Empty choices are ignored. Missing region or probe evidence also fails exclusions.') }}</p>
    <div v-for="(row,i) in rows" :key="i" class="condition">
      <div class="csp-head">
        <strong>{{ fields[row.field] }}</strong>
        <button class="ghost" type="button" @click="rows.splice(i,1)">{{ t('移除条件','Remove condition') }}</button>
      </div>
      <div class="row">
        <template v-if="sets[row.field]">
          <select v-if="row.field === 'probe_verdict' || row.field === 'platform_verdict'" v-model="row.probe_kind" :aria-label="t('探针','Probe')" @change="row.field === 'platform_verdict' && (row.platform = platforms(row.probe_kind)[0]); select(i, [], excluded(row))">
            <option v-for="o in options(row.field === 'platform_verdict' ? ['ai','streaming'] : ['baseline','geo','streaming','ai','speed','ip_risk'])" :key="o.value" :value="o.value">{{ o.label }}</option>
          </select>
          <select v-if="row.field === 'platform_verdict'" v-model="row.platform" :aria-label="t('平台','Platform')" @change="select(i, [], excluded(row))">
            <option v-for="platform in platforms(row.probe_kind)" :key="platform">{{ platform }}</option>
          </select>
          <select :value="excluded(row) ? 'not_in' : 'in'" :aria-label="t('比较方式','Operator')" @change="select(i, chosen(row), ($event.target as HTMLSelectElement).value === 'not_in')">
            <option value="in">{{ t('任一匹配','Any of') }}</option><option value="not_in">{{ t('全部排除','None of') }}</option>
          </select>
          <MultiSelect :label="fields[row.field]" :options="sets[row.field]" :model-value="chosen(row)" @update:model-value="select(i,$event,excluded(row))" />
        </template>
        <template v-else-if="row.field === 'display_name'">
          <select v-model="row.op" :aria-label="t('名称比较','Name operator')"><option value="contains">{{ t('包含','Contains') }}</option><option value="not_contains">{{ t('不包含','Does not contain') }}</option><option value="regex">{{ t('正则匹配','Regex') }}</option><option value="not_regex">{{ t('正则排除','Exclude by regex') }}</option></select>
          <input v-model="row.value" :aria-label="fields[row.field]" required>
        </template>
        <label v-else class="field">{{ t('不高于','At most') }}
          <input :value="row.value" type="number" min="0" :max="row.field === 'ip_risk_score' ? 100 : 60000" required @input="row.value = ($event.target as HTMLInputElement).value">
        </label>
      </div>
    </div>
    <div class="row">
      <select v-model="field" :aria-label="t('新增条件字段','Condition field')"><option v-for="(name,key) in fields" :key="key" :value="key">{{ name }}</option></select>
      <button type="button" :disabled="rows.length >= 32" @click="add">{{ t('添加条件','Add condition') }} · {{ rows.length }}/32</button>
    </div>
  </div>
</template>
<style scoped>
li { overflow-wrap:anywhere; padding-block:4px }
.condition { display:grid; grid-template-columns:minmax(0,1fr); gap:8px; border-block-start:1px solid var(--line); padding-block-start:12px }
.condition strong { flex:1; overflow-wrap:anywhere }
.condition input:not([type=number]) { flex:1 1 14rem }
.condition .row { align-items:end }
select, input { max-width:100%; min-width:0; width:auto }
</style>
