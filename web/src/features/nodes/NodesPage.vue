<script setup lang="ts">
import { computed, onScopeDispose, reactive, ref, watch } from 'vue'
import { useQuery } from '@tanstack/vue-query'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useServices } from '../../shared/services'
import { useLeaveGuard } from '../../shared/forms/useLeaveGuard'
import WorkspacePage from '../../shared/ui/WorkspacePage.vue'
import QueryState from '../../shared/ui/QueryState.vue'
import UiButton from '../../shared/ui/UiButton.vue'
import UiDialog from '../../shared/ui/UiDialog.vue'
import ProbeDesk from '../probes/ProbeDesk.vue'
import type { Plan } from '../probes/controller'
import InventoryFacts from './InventoryFacts.vue'
import InventoryDetail from './InventoryDetail.vue'
import { filterParams, filtersFromRoute, inventoryPage, nodeDetail, toggleSelection, type Filters } from './inventoryModel'
const { t } = useI18n(); const { api, session, queryClient } = useServices(); const route = useRoute(); const router = useRouter()
const filters = computed(() => filtersFromRoute(route.query)); const inputs = reactive({ ...filters.value })
watch(filters, value => Object.assign(inputs,value))
const key = computed(() => ['nodes','list',filters.value,session.epoch.value])
const query = useQuery({ queryKey: key, enabled: session.canRead, queryFn: async ({ signal }) => inventoryPage(await api.get('/api/v1/nodes',{ signal, params: filterParams(filters.value) })) })
const pages = computed(() => Math.max(1,Math.ceil((query.data.value?.total ?? 0) / filters.value.page_size)))
const detailID = computed(() => typeof route.query.node === 'string' ? route.query.node : '')
const dirty = ref(false); useLeaveGuard(dirty)
watch(detailID, () => { dirty.value = false })
const selection = ref(new Set<string>()); const probeDesk = ref<InstanceType<typeof ProbeDesk> | null>(null)
const activity = ref<Record<string,'queued'|'running'>>({}); const activityConfirmed = ref(false)
function setActivity(tasks: { node_logical_id: string; state: 'queued'|'running' }[], confirmed: boolean) { const next: Record<string,'queued'|'running'> = {}; for (const task of tasks) if (next[task.node_logical_id] !== 'running') next[task.node_logical_id] = task.state; activity.value = next; activityConfirmed.value = confirmed }
function routeFilters(next: Filters) { const result: Record<string,string> = {}; for (const [key,value] of Object.entries(next)) if (value !== '' && !(key === 'page' && value === 1) && !(key === 'page_size' && value === 50)) result[key] = String(value); if (detailID.value) result.node = detailID.value; return result }
function apply() { void router.replace({ query: routeFilters({ ...inputs,page: 1 }) }) }
function paginate(page: number) { void router.replace({ query: routeFilters({ ...filters.value,page }) }) }
function pageSize(event: Event) { void router.replace({ query: routeFilters({ ...filters.value,page: 1,page_size: Number((event.target as HTMLSelectElement).value) }) }) }
function clearFilters() { void router.replace({ query: detailID.value ? { node: detailID.value } : {} }) }
function detail(id?: string) { const next = { ...route.query }; if (id) next.node = id; else delete next.node; void router.replace({ query: next }) }
watch(() => query.data.value?.total, () => { if (query.data.value && filters.value.page > pages.value) paginate(pages.value) })
const allPageSelected = computed(() => !!query.data.value?.items.length && query.data.value.items.every(node => selection.value.has(node.logical_id)))
function selectPage(event: Event) { selection.value = toggleSelection(selection.value,query.data.value?.items.map(node => node.logical_id) ?? [],(event.target as HTMLInputElement).checked) }
async function refreshFacts(plan: Pick<Plan,'ids'|'target'>) {
  const epoch = session.epoch.value
  await queryClient.cancelQueries({ queryKey: ['nodes'] })
  const ids = [...new Set([...plan.ids,...(detailID.value ? [detailID.value] : [])])]
  for (let offset = 0; offset < ids.length; offset += 5) await Promise.all(ids.slice(offset,offset + 5).map(async id => {
    await queryClient.fetchQuery({ queryKey: ['nodes','detail',id,epoch], staleTime: 0, queryFn: async ({ signal }) => nodeDetail(await api.get(`/api/v1/nodes/${encodeURIComponent(id)}`,{ signal }),id) })
    if (epoch !== session.epoch.value) throw new Error('session')
  }))
  await queryClient.invalidateQueries({ queryKey: ['nodes','list'],refetchType: 'none' })
  const result = await query.refetch(); if (result.error) throw result.error
}
function clear() { selection.value = new Set(); dirty.value = false; activity.value = {}; activityConfirmed.value = false }
const unregister = session.registerCleanup(clear); onScopeDispose(() => { unregister(); clear() })
</script>
<template>
  <WorkspacePage :description="t('nodeDesk.intro')">
    <form class="node-filters" @submit.prevent="apply"><label class="search-field">{{ t('nodeDesk.search') }}<input v-model="inputs.q" type="search" /></label><label>{{ t('nodeDesk.protocol') }}<select v-model="inputs.protocol"><option value="">{{ t('nodeDesk.all') }}</option><option v-for="protocol in ['ss','vmess','vless','trojan','hysteria2','tuic','wireguard','http','socks5','anytls']" :key="protocol" :value="protocol">{{ protocol }}</option></select></label><label>{{ t('nodeDesk.health') }}<select v-model="inputs.health"><option value="">{{ t('nodeDesk.all') }}</option><option v-for="health in ['healthy','unhealthy','unknown']" :key="health" :value="health">{{ t(`nodeDesk.${health}`) }}</option></select></label>
      <details class="advanced-filters"><summary>{{ t('nodeDesk.risk') }} / {{ t('nodeDesk.speed') }}</summary><div><label>{{ t('nodeDesk.risk') }}<select v-model="inputs.ip_risk_band"><option value="">{{ t('nodeDesk.all') }}</option><option v-for="band in ['low','medium','high','unknown']" :key="band" :value="band">{{ t(`nodeDesk.${band}`) }}</option></select></label><label>{{ t('nodeDesk.riskMax') }}<input v-model="inputs.ip_risk_score_max" type="number" min="0" max="100" step="1" /></label><label>{{ t('nodeDesk.speedMin') }}<input v-model="inputs.speed_min_kib_s" type="number" min="0" step="any" /></label><label>{{ t('nodeDesk.sourceFilter') }}<input v-model="inputs.subscription_id" /></label></div></details><div class="filter-actions"><UiButton type="submit" variant="primary">{{ t('nodeDesk.apply') }}</UiButton><UiButton @click="clearFilters">{{ t('nodeDesk.clearFilters') }}</UiButton><UiButton :busy="query.isFetching.value" @click="query.refetch()">{{ t('nodeDesk.reload') }}</UiButton></div>
    </form>
    <div class="inventory-summary" :aria-label="t('nodeDesk.summary')"><span>{{ t('nodeDesk.total', { count: query.data.value?.total ?? '—' }) }}</span><span v-for="health in (['healthy','unhealthy','unknown'] as const)" :key="health">{{ t(`nodeDesk.${health}`) }} <strong>{{ query.data.value?.summary?.[health] ?? '—' }}</strong></span></div>
    <ProbeDesk ref="probeDesk" :selection="selection" :refresh-facts="refreshFacts" @activity="setActivity" />
    <div class="selection-bar"><label><input type="checkbox" :checked="allPageSelected" :disabled="!query.data.value?.items.length" @change="selectPage" />{{ t('nodeDesk.selectPage') }}</label><span>{{ t('nodeDesk.selected', { count: selection.size }) }}</span><UiButton :disabled="!selection.size" @click="selection = new Set()">{{ t('nodeDesk.clearSelection') }}</UiButton></div>
    <QueryState :pending="query.isPending.value" :fetching="query.isFetching.value" :error="query.error.value" :has-data="!!query.data.value" :empty="query.data.value?.total === 0" @retry="query.refetch()"><div class="inventory-list"><div class="inventory-heading" aria-hidden="true"><span></span><span>{{ t('nodeDesk.name') }} / {{ t('nodeDesk.endpoint') }}</span><span>{{ t('nodeDesk.health') }}</span><span>{{ t('nodeDesk.facts') }}</span><span>{{ t('nodeDesk.activity') }}</span></div>
      <article v-for="node in query.data.value?.items" :key="node.logical_id" class="inventory-row" :data-node-id="node.logical_id"><input type="checkbox" :aria-label="t('nodeDesk.selectNode', { name: node.display_name })" :checked="selection.has(node.logical_id)" @change="selection = toggleSelection(selection,[node.logical_id],($event.target as HTMLInputElement).checked)" /><div class="node-name"><button class="node-open" @click="detail(node.logical_id)">{{ node.display_name }}</button><small>{{ node.protocol }} · {{ node.server || '—' }}:{{ node.port || '—' }}</small></div><div class="node-health" :data-health="node.health_status">{{ t(`nodeDesk.${node.health_status}`) }}<small>{{ node.latency_ms ?? '—' }} ms</small></div><InventoryFacts :node="node" compact /><div class="node-activity"><span v-if="activityConfirmed && activity[node.logical_id]">{{ t(activity[node.logical_id] === 'running' ? 'probeDesk.worker' : 'probeDesk.queuedWorker') }}</span><span v-else-if="!activityConfirmed" class="muted">{{ t('probeDesk.unknownPool') }}</span><span v-else class="muted">—</span><small v-if="!node.probe_eligibility.eligible">{{ t(`nodeDesk.${node.probe_eligibility.reason}`) }}</small></div></article>
    </div></QueryState>
    <nav class="inventory-pagination" :aria-label="t('nodeDesk.pageSize')"><label>{{ t('nodeDesk.pageSize') }}<select :value="filters.page_size" @change="pageSize"><option :value="20">20</option><option :value="50">50</option><option :value="100">100</option></select></label><UiButton :disabled="filters.page <= 1" @click="paginate(filters.page - 1)">{{ t('nodeDesk.previous') }}</UiButton><span>{{ t('nodeDesk.page', { page: filters.page,pages }) }}</span><UiButton :disabled="!query.data.value || filters.page >= pages" @click="paginate(filters.page + 1)">{{ t('nodeDesk.next') }}</UiButton></nav>
    <UiDialog :open="!!detailID" :title="t('nodeDesk.details')" :description="t('nodeDesk.supportHint')" @update:open="value => { if (!value) detail() }"><InventoryDetail v-if="detailID" :key="detailID" :node-i-d="detailID" @dirty="dirty = $event" @saved="query.refetch()" @probe="kind => probeDesk?.single(detailID,kind)" /></UiDialog>
  </WorkspacePage>
</template>
<style scoped>
.node-filters { display: grid; grid-template-columns: minmax(180px,2fr) 1fr 1fr; gap: 12px; align-items: end; }
.node-filters label { display: grid; gap: 6px; min-width: 0; }
.advanced-filters { grid-column: 1 / -1; }
summary { cursor: pointer; color: var(--ink-muted); }
.advanced-filters > div { display: grid; grid-template-columns: repeat(4,minmax(0,1fr)); gap: 12px; margin-top: 12px; }
.filter-actions { display: flex; flex-wrap: wrap; gap: 10px; grid-column: 1 / -1; }
.inventory-summary, .selection-bar { display: flex; align-items: center; flex-wrap: wrap; gap: 20px; font-variant-numeric: tabular-nums; }
.inventory-summary { color: var(--ink-muted); }
.inventory-summary strong { color: var(--ink); margin-left: 5px; }
.selection-bar { gap: 12px; font-size: 13px; }
.selection-bar label { display: flex; align-items: center; gap: 8px; }
.selection-bar input, .inventory-row > input { width: 18px; min-height: 18px; }
.inventory-list { border: 1px solid var(--line); border-radius: var(--radius-surface); background: var(--surface); overflow: clip; }
.inventory-row, .inventory-heading { display: grid; grid-template-columns: 24px minmax(140px,2fr) minmax(70px,.7fr) minmax(150px,1.6fr) minmax(100px,1fr); gap: 16px; align-items: center; padding: 14px 18px; }
.inventory-heading { background: var(--surface-muted); font-size: 12px; color: var(--ink-muted); }
.inventory-row { border-top: 1px solid var(--line); min-height: 88px; }
.node-open { display: inline; text-align: left; padding: 0; font: inherit; font-weight: 600; color: var(--ink); background: transparent; cursor: pointer; overflow-wrap: anywhere; }
.node-open:hover { color: var(--accent); text-decoration: underline; }
.node-name { min-width: 0; }
small { display: block; font-size: 12px; color: var(--ink-muted); overflow-wrap: anywhere; }
.node-health { font-size: 13px; }
.node-health[data-health='healthy'] { color: var(--positive); }
.node-health[data-health='unhealthy'] { color: var(--danger); }
.node-activity { font-size: 12px; overflow-wrap: anywhere; }
.inventory-pagination { display: flex; flex-wrap: wrap; gap: 12px; align-items: center; justify-content: flex-end; }
.inventory-pagination label { display: flex; align-items: center; gap: 8px; }
.inventory-pagination select { width: 80px; }
@media(max-width: 900px) { .inventory-row, .inventory-heading { grid-template-columns: 22px minmax(140px,2fr) 80px minmax(150px,1.5fr); gap: 12px; } .inventory-heading > :last-child { display: none; } .node-activity { grid-column: 2 / -1; } .advanced-filters > div { grid-template-columns: 1fr 1fr; } }
@media(max-width: 600px) { .node-filters { grid-template-columns: 1fr 1fr; } .search-field { grid-column: 1 / -1; } .inventory-heading { display: none; } .inventory-row { grid-template-columns: 22px 1fr 80px; padding: 14px; } .inventory-row > :nth-child(4) { grid-column: 2 / -1; } .node-activity { grid-column: 2 / -1; } .inventory-row:first-child { border-top: 0; } .inventory-pagination { justify-content: center; } }
</style>
