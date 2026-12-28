<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { t } from '@/locale'
import { LongText, MultiSelect, Notice, Pager } from '@/ui'
import { type Diagnostic, type Manifest } from './delivery'
const validId = (id: string) => /^(node_)?[0-9a-fA-F]{16,64}$/.test(id)

const props = defineProps<{ manifest?: Manifest; diagnostics?: Diagnostic[] }>()
const query = ref('')
const codes = ref<string[]>([])
const page = ref(1)
const excluded = computed(() => (props.manifest?.excluded ?? []).map(row => ({
  name: row.display_name || (validId(row.node_id) ? row.node_id : t('名称不可用', 'Name unavailable')),
  code: row.code, reason: row.reason,
})))
const reasons = computed(() => [...new Set(excluded.value.map(x => x.code))].map(value => ({value, label: value})))
const filtered = computed(() => excluded.value.filter(x => (!codes.value.length || codes.value.includes(x.code)) &&
  `${x.name} ${x.code} ${x.reason}`.toLowerCase().includes(query.value.trim().toLowerCase())))
watch([query, codes], () => { page.value = 1 })
watch(() => props.manifest, () => { query.value = ''; codes.value = []; page.value = 1 })
function guidance(d: Diagnostic) {
  if (d.node_id && validId(d.node_id)) return { path: `/nodes/${d.node_id}`, text: t('检查节点', 'Inspect node') }
  if (/dns/.test(d.code)) return { path: '/dns', text: t('检查 DNS 配置', 'Check DNS configuration') }
  if (/risk|probe/.test(d.code)) return { path: '/probes', text: t('复核风险与检测结果', 'Review risk and probe results') }
  if (/chain|dialer/.test(d.code)) return { path: '/chains', text: t('检查代理链，只有 Mihomo 支持', 'Check chains (Mihomo only)') }
  if (/rule|provider/.test(d.code)) return { path: '/rules', text: t('检查规则与目标', 'Check rules and destinations') }
  if (/protocol|compatible|format|capability|node_excluded/.test(d.code)) return { path: '/nodes', text: t('检查目标协议和节点参数', 'Check target protocols and node fields') }
  return { path: '/policy', text: t('检查策略组、来源和筛选条件', 'Check groups, sources and filters') }
}
</script>

<template>
  <div v-if="diagnostics?.length" class="stack diagnostics">
    <h3>{{ t('生成诊断', 'Generation findings') }}</h3>
    <Notice v-for="(item,i) in diagnostics" :key="i" :tone="item.severity === 'warning' ? 'warning' : 'error'">
      <span class="mono">{{ /^[a-zA-Z0-9_.-]{1,96}$/.test(item.code) ? item.code : t('未识别问题', 'Unknown issue') }}</span>
      <RouterLink :to="guidance(item).path">{{ guidance(item).text }}</RouterLink>
    </Notice>
  </div>
  <section v-if="manifest" class="section stack">
    <div class="csp-head">
      <h3>{{ t('本次预览清单', 'Preview manifest') }}</h3>
      <div class="row">
        <span>{{ t('纳入节点', 'Included') }} <strong>{{ manifest.node_count ?? '—' }}</strong></span>
        <span>{{ t('排除节点', 'Excluded') }} <strong>{{ manifest.excluded_count ?? '—' }}</strong></span>
      </div>
    </div>
    <div v-if="manifest.configuration_revision" class="field">{{ t('配置版本', 'Configuration revision') }}<LongText :text="manifest.configuration_revision" /></div>
    <div v-if="manifest.rules_digest" class="field">{{ t('规则摘要', 'Rules digest') }}<LongText :text="manifest.rules_digest" /></div>
    <template v-if="excluded.length">
      <div class="row">
        <label class="field">{{ t('查找排除项', 'Search exclusions') }}<input v-model="query" type="search" /></label>
        <MultiSelect v-model="codes" :label="t('排除原因','Exclusion reason')" :options="reasons" />
      </div>
      <p v-if="!filtered.length">{{ t('无匹配项', 'No matches') }}</p>
      <div v-else class="exclusions">
        <div v-for="(row,i) in filtered.slice((page-1)*20,page*20)" :key="i" class="entry">
          <LongText :text="row.name" /><span>{{ row.reason || row.code }}</span>
        </div>
      </div>
      <Pager v-if="filtered.length" v-model:page="page" :page-size="20" :total="filtered.length" />
    </template>
  </section>
</template>

<style scoped>
.section { padding-bottom:0 }
strong { margin-inline-start:4px; color:var(--accent) }
.exclusions { font-size:.875rem }
.entry { display:grid; grid-template-columns:minmax(0,1fr) minmax(0,2fr); gap:16px; align-items:center; padding:8px 0; border-top:1px solid var(--line); overflow-wrap:anywhere }
a { display: block; padding-block: 8px }
@media (max-width: 671px) { .entry { grid-template-columns: minmax(0,1fr); gap: 4px } }
</style>
