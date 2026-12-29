<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { t, locale } from '@/locale'
import { MultiSelect, Notice, Toolbar } from '@/ui'
import { complete, useRead } from '../probes/reads'
import { options } from '../probes/tasks'
import { classes } from './evidence'
import { activeFilters, type Filters } from './inventory'

const props = defineProps<{filters:Filters;sourceOptions?:{value:string;label:string}[];sourceError?:string}>()
const emit = defineEmits<{reset:[];retrySources:[]}>()
interface Revision { revision_id:string; provider_selection:{providers:{provider:string}[]} }
const {data:policies,error:policyError,refresh:retryPolicies} = useRead(signal => complete<Revision>('/api/v1/ip-risk/policies', signal, row => row.revision_id))
const providers = computed(() => {
  const ids = new Set(['scamalytics'])
  for (const revision of policies.value ?? []) {
    for (const source of revision.provider_selection.providers) ids.add(source.provider)
  }
  return Array.from(ids, value => ({value, label:value}))
})
const search = ref(props.filters.search)
let debounce:ReturnType<typeof setTimeout> | undefined
function applySearch() {
  clearTimeout(debounce)
  props.filters.search = search.value.trim()
}
watch(search, () => { clearTimeout(debounce); debounce = setTimeout(applySearch,250) })
watch(() => props.filters.search, v => { if (v !== search.value.trim()) search.value = v })
onBeforeUnmount(() => clearTimeout(debounce))
const speedStatus = computed({
  get:() => props.filters.speed_status,
  set:(value:string) => { if (value === 'unmeasured') props.filters.speed_min_kib_s = ''; props.filters.speed_status = value },
})
const count = computed(() => Object.keys(activeFilters(props.filters)).filter(key => !['scope','search','health_status','subscription_id','sort_by','sort_order'].includes(key)).length)
const filterNames = computed<Record<string,string>>(() => ({
  search:t('搜索','Search'),subscription_id:t('来源','Source'),health_status:t('健康','Health'),protocol:t('协议','Protocol'),
  network_class:t('出口网络','Exit network'),exit_region:t('地区','Region'),latency_max_ms:t('最大延迟 ms','Max latency ms'),
  speed_status:t('测速状态','Speed state'),speed_min_kib_s:t('最低速度 KiB/s','Min speed KiB/s'),ip_risk_band:t('IP 风险','IP risk'),
  ip_risk_score_max:t('最高风险分','Max risk score'),active_only:t('仅激活','Active only'),probe_state:t('探测活动','Probe activity'),
  risk_status:t('策略状态','Policy status'),risk_provider:t('策略来源','Policy provider'),risk_band:t('策略等级','Policy band'),
  risk_decision:t('策略决策','Policy decision'),policy_revision:t('策略版本','Policy revision'),
}))
const chips = computed(() => Object.entries(activeFilters(props.filters))
  .filter(([key]) => !['scope','sort_by','sort_order'].includes(key))
  .flatMap(([key,values]) => (Array.isArray(values) ? values : [values]).map(value => ({key,value,
    text:`${filterNames.value[key] ?? key}: ${key === 'subscription_id' ? props.sourceOptions?.find(option => option.value === value)?.label ?? value : value}`,
  }))))
function remove(key:string,value:string) {
  const field = key as keyof Filters
  const before = props.filters[field]
  Object.assign(props.filters,{[field]:Array.isArray(before) ? before.filter(item => item !== value) : ''})
}
const names = computed(() => {
  const display = new Intl.DisplayNames([locale.value], {type:'region'})
  return 'AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS BT BV BW BY BZ CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ DE DJ DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HM HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP KE KG KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG UM US UY UZ VA VC VE VG VI VN VU WF WS XK YE YT ZA ZM ZW'.split(' ').map(value => ({value,label:`${value} · ${display.of(value)}`}))
})
const bands = ['low','medium','high','unknown']
const protocols = ['ss','vmess','vless','trojan','hysteria2','wireguard','tuic','http','socks5','anytls']
function reset() { clearTimeout(debounce); search.value = ''; emit('reset') }
function threshold(key:'ip_risk_score_max'|'latency_max_ms'|'speed_min_kib_s',event:Event) {
  const input = event.target as HTMLInputElement
  if (input.reportValidity()) {
    if (key === 'speed_min_kib_s' && input.value) props.filters.speed_status = 'measured'
    props.filters[key] = input.value ? String(input.valueAsNumber) : ''
  }
}
</script>
<template>
  <Toolbar :count="count">
    <form class="row" @submit.prevent="applySearch">
      <input v-model="search" type="search" :aria-label="t('节点搜索','Search nodes')" :placeholder="t('搜索名称或地址','Search name or address')" @search="applySearch">
      <button>{{ t('搜索','Search') }}</button>
      <button v-if="search" type="button" class="ghost" :aria-label="t('清空搜索','Clear search')" @click="search='';applySearch()">×</button>
    </form>
    <MultiSelect v-model="filters.subscription_id" :label="t('来源','Source')" :options="sourceOptions ?? []" />
    <select v-model="filters.scope" :aria-label="t('范围','Scope')">
      <option value="enabled_subscriptions">{{ t('启用的订阅','Enabled subscriptions') }}</option>
      <option value="all_assets">{{ t('全部资产','All assets') }}</option>
    </select>
    <MultiSelect v-model="filters.health_status" :label="t('健康','Health')" :options="options(['healthy','unhealthy','unknown'])" />
    <button class="ghost" @click="reset">{{ t('重置','Reset') }}</button>
    <template #filters>
      <div class="stack">
        <fieldset class="stack"><legend>{{ t('连接与地区','Connection and region') }}</legend>
        <MultiSelect v-model="filters.protocol" :label="t('协议','Protocol')" :options="options(protocols)" />
        <MultiSelect v-model="filters.network_class" :label="t('出口网络类别','Exit network')" :options="options(classes)" />
        <MultiSelect v-model="filters.exit_region" :label="t('出口地区','Exit region')" :options="names" />
        </fieldset>
        <fieldset class="stack"><legend>{{ t('速度与延迟','Speed and latency') }}</legend>
        <label class="field">{{ t('最大延迟 (ms)','Maximum latency (ms)') }}<input :value="filters.latency_max_ms" type="number" min="0" @change="threshold('latency_max_ms',$event)"></label>
        <label class="field">{{ t('当前测速','Current speed test') }}
          <select v-model="speedStatus"><option value="">{{ t('全部','Any') }}</option><option value="measured">{{ t('已测得','Measured') }}</option><option value="unmeasured">{{ t('无有效测量','Unmeasured') }}</option></select>
        </label>
        <label class="field">{{ t('最低速度 (KiB/s)','Minimum speed (KiB/s)') }}<input :value="filters.speed_min_kib_s" type="number" min="0" step="any" @change="threshold('speed_min_kib_s',$event)"></label>
        <label class="row"><input v-model="filters.active_only" type="checkbox" true-value="true" false-value="">{{ t('仅激活节点','Active only') }}</label>
        <label class="row"><input v-model="filters.probe_state" type="checkbox" true-value="active" false-value="">{{ t('仅排队或检测中','Queued or probing only') }}</label>
        </fieldset>
        <fieldset class="stack"><legend>{{ t('当前风险证据','Current risk evidence') }}</legend>
        <MultiSelect v-model="filters.ip_risk_band" :label="t('当前 IP 风险等级','Current IP risk')" :options="options(bands)" />
        <label class="field">{{ t('最高风险分','Maximum risk score') }}<input :value="filters.ip_risk_score_max" type="number" min="0" max="100" @change="threshold('ip_risk_score_max',$event)"></label>
        </fieldset>
        <fieldset class="stack"><legend>{{ t('独立风险策略评估','Separate risk policy assessment') }}</legend>
        <MultiSelect v-model="filters.risk_status" :label="t('评估状态','Assessment status')" :options="options(['available','unknown','error','stale'])" />
        <MultiSelect v-model="filters.risk_provider" :label="t('风险来源','Risk provider')" :options="providers" />
        <Notice v-if="policyError" tone="error" @retry="retryPolicies">{{ t('风险策略选项读取失败。','Could not load risk policy options.') }} {{ policyError }}</Notice>
        <MultiSelect v-model="filters.risk_band" :label="t('策略风险等级','Policy risk band')" :options="options([...bands,'critical'])" />
        <MultiSelect v-model="filters.risk_decision" :label="t('策略决策','Policy decision')" :options="options(['allow','review','block','unknown'])" />
        <label class="field">{{ t('策略版本','Policy revision') }}
          <select v-model="filters.policy_revision">
            <option value="">{{ t('全部','Any') }}</option>
            <option v-if="filters.policy_revision && !policies?.some(item => item.revision_id === filters.policy_revision)" :value="filters.policy_revision">{{ filters.policy_revision }}</option>
            <option v-for="policy in policies" :key="policy.revision_id" :value="policy.revision_id">{{ policy.revision_id }}</option>
          </select>
        </label>
        </fieldset>
        <button @click="reset">{{ t('清空全部条件','Clear all filters') }}</button>
      </div>
    </template>
  </Toolbar>
  <Notice v-if="sourceError" tone="error" @retry="emit('retrySources')">{{ t('来源名称暂不可用，筛选仍按 ID 保留。','Source names unavailable; filters retain their IDs.') }} {{ sourceError }}</Notice>
  <div v-if="chips.length" class="row chips" :aria-label="t('生效条件','Active filters')">
    <button v-for="chip in chips" :key="`${chip.key}:${chip.value}`" class="ghost" :aria-label="`${t('移除','Remove')} ${chip.text}`" @click="remove(chip.key,chip.value)">{{ chip.text }} ×</button>
  </div>
</template>
<style scoped>
form { flex:1 1 14rem; flex-wrap:nowrap }
form input { min-width:0; flex:1 }
fieldset { border:0; border-top:1px solid var(--line); min-width:0; padding:12px 0 0; margin:0 }
legend { font-weight:650; padding-inline-end:12px }
.chips { gap:4px }
.chips button { max-width:100%; white-space:normal; overflow-wrap:anywhere; text-align:start }
</style>
