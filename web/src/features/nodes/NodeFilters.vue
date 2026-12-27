<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { t, locale } from '@/locale'
import { MultiSelect, Notice, Toolbar } from '@/ui'
import { complete, useRead } from '../probes/reads'
import { options } from '../probes/tasks'
import { classes } from './evidence'
import { activeFilters, sources, type Filters } from './inventory'

const props = defineProps<{filters:Filters}>()
const emit = defineEmits<{reset:[]}>()
const { data, error, refresh } = useRead(sources)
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
watch(() => props.filters.search, v => search.value = v)
const count = computed(() => Object.keys(activeFilters(props.filters)).filter(key => !['scope','search','health_status'].includes(key)).length)
const names = computed(() => {
  const display = new Intl.DisplayNames([locale.value], {type:'region'})
  return 'AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS BT BV BW BY BZ CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ DE DJ DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HM HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP KE KG KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG UM US UY UZ VA VC VE VG VI VN VU WF WS XK YE YT ZA ZM ZW'.split(' ').map(value => ({value,label:`${value} · ${display.of(value)}`}))
})
const bands = ['low','medium','high','unknown']
const protocols = ['ss','vmess','vless','trojan','hysteria2','wireguard','tuic','http','socks5','anytls']
function reset() { search.value = ''; emit('reset') }
function threshold(key:'ip_risk_score_max'|'latency_max_ms'|'speed_min_kib_s',event:Event) {
  const input = event.target as HTMLInputElement
  if (input.reportValidity()) props.filters[key] = input.value ? String(input.valueAsNumber) : ''
}
</script>
<template>
  <Toolbar :count="count">
    <form class="row" @submit.prevent="filters.search = search.trim()">
      <input v-model="search" type="search" :aria-label="t('节点搜索','Search nodes')" :placeholder="t('搜索节点','Find a node')" @search="filters.search = search.trim()">
      <button>{{ t('搜索','Search') }}</button>
    </form>
    <select v-model="filters.scope" :aria-label="t('范围','Scope')">
      <option value="enabled_subscriptions">{{ t('启用的订阅','Enabled subscriptions') }}</option>
      <option value="all_assets">{{ t('全部资产','All assets') }}</option>
    </select>
    <MultiSelect v-model="filters.health_status" :label="t('健康','Health')" :options="options(['healthy','unhealthy','unknown'])" />
    <button class="ghost" @click="reset">{{ t('重置','Reset') }}</button>
    <template #filters>
      <div class="stack">
        <MultiSelect v-model="filters.subscription_id" :label="t('订阅','Subscriptions')" :options="data ?? []" />
        <Notice v-if="error" tone="error" @retry="refresh">{{ error }}</Notice>
        <MultiSelect v-model="filters.protocol" :label="t('协议','Protocol')" :options="options(protocols)" />
        <MultiSelect v-model="filters.network_class" :label="t('出口网络类别','Exit network')" :options="options(classes)" />
        <MultiSelect v-model="filters.exit_region" :label="t('出口地区','Exit region')" :options="names" />
        <MultiSelect v-model="filters.ip_risk_band" :label="t('当前 IP 风险等级','Current IP risk')" :options="options(bands)" />
        <label class="field">{{ t('最高风险分','Maximum risk score') }}<input :value="filters.ip_risk_score_max" type="number" min="0" max="100" @change="threshold('ip_risk_score_max',$event)"></label>
        <label class="field">{{ t('最大延迟 (ms)','Maximum latency (ms)') }}<input :value="filters.latency_max_ms" type="number" min="0" @change="threshold('latency_max_ms',$event)"></label>
        <label class="field">{{ t('当前测速','Current speed test') }}
          <select v-model="filters.speed_status"><option value="">{{ t('全部','Any') }}</option><option value="measured">{{ t('已测得','Measured') }}</option><option value="unmeasured">{{ t('无有效测量','Unmeasured') }}</option></select>
        </label>
        <label class="field">{{ t('最低速度 (KiB/s)','Minimum speed (KiB/s)') }}<input :value="filters.speed_min_kib_s" type="number" min="0" step="any" @change="threshold('speed_min_kib_s',$event)"></label>
        <label class="row"><input v-model="filters.active_only" type="checkbox" true-value="true" false-value="">{{ t('仅激活节点','Active only') }}</label>
        <label class="row"><input v-model="filters.probe_state" type="checkbox" true-value="active" false-value="">{{ t('仅排队或检测中','Queued or probing only') }}</label>
        <h2>{{ t('风险策略评估','Risk policy assessment') }}</h2>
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
        <button @click="reset">{{ t('清空全部条件','Clear all filters') }}</button>
      </div>
    </template>
  </Toolbar>
</template>
<style scoped>
form { flex:1 1 14rem; flex-wrap:nowrap }
form input { min-width:0; flex:1 }
</style>
