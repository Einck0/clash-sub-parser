<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue'
import { useQuery } from '@tanstack/vue-query'
import { useI18n } from 'vue-i18n'
import { useServices } from '../../shared/services'
import UiButton from '../../shared/ui/UiButton.vue'
import QueryState from '../../shared/ui/QueryState.vue'
import InventoryFacts from './InventoryFacts.vue'
import InventoryHistory from './InventoryHistory.vue'
import ConnectionEditor from './ConnectionEditor.vue'
import { kinds, nodeDetail, type InventoryNode, type Kind } from './inventoryModel'
import { savedFragment } from './fragments'
const props = defineProps<{ nodeID: string; busy?: boolean }>()
const emit = defineEmits<{ dirty: [value: boolean]; saved: []; probe: [kind: Kind] }>()
const { t } = useI18n(); const { api, session, queryClient } = useServices()
const key = computed(() => ['nodes','detail',props.nodeID,session.epoch.value])
const query = useQuery({ queryKey: key, enabled: session.canRead, queryFn: async ({ signal }) => nodeDetail(await api.get(`/api/v1/nodes/${encodeURIComponent(props.nodeID)}`, { signal }),props.nodeID) })
const tab = ref<'facts'|'connection'|'sources'|'supported'>('facts'); const editing = ref(false); const dirty = ref(false)
const revealed = ref(false); const target = ref<'mihomo'|'singbox'>('mihomo'); const copyState = ref('')
const fragmentSupported = computed(() => !!query.data.value && savedFragment(query.data.value,target.value) !== null)
const fragment = computed(() => query.data.value && revealed.value ? savedFragment(query.data.value,target.value) : null)
watch(dirty, value => emit('dirty',value))
function selectTab(next: typeof tab.value) { if (dirty.value && !window.confirm(t('nodeDesk.discard'))) return; dirty.value = false; editing.value = false; revealed.value = false; tab.value = next }
async function saved(node: InventoryNode) { await queryClient.cancelQueries({ queryKey: key.value, exact: true }); queryClient.setQueryData(key.value,node); dirty.value = false; editing.value = false; emit('saved') }
async function copy() { try { if (fragment.value) { await navigator.clipboard.writeText(fragment.value); copyState.value = 'copied' } } catch { copyState.value = 'copyFailed' } }
function clear() { editing.value = false; dirty.value = false; revealed.value = false; copyState.value = '' }
const unregister = session.registerCleanup(clear); onScopeDispose(() => { unregister(); clear() })
</script>
<template>
  <section class="node-editor"><div class="detail-toolbar"><div class="detail-tabs" role="tablist" :aria-label="t('nodeDesk.details')"><button v-for="item in (['facts','connection','sources','supported'] as const)" :id="`node-tab-${item}`" :key="item" role="tab" :aria-selected="tab === item" :aria-controls="`node-panel-${item}`" :class="{ active: tab === item }" @click="selectTab(item)">{{ t(`nodeDesk.${item}`) }}</button></div><UiButton :busy="query.isFetching.value" :disabled="dirty" @click="query.refetch()">{{ t('nodeDesk.reload') }}</UiButton></div>
    <p v-if="query.error.value" class="text-caution" role="alert">{{ t('nodeDesk.readFailed') }}</p>
    <QueryState :pending="query.isPending.value" :fetching="query.isFetching.value" :error="query.error.value" :has-data="!!query.data.value" @retry="query.refetch()">
      <div v-if="query.data.value" :id="`node-panel-${tab}`" role="tabpanel" :aria-labelledby="`node-tab-${tab}`" class="detail-panel">
        <template v-if="tab === 'facts'"><div class="detail-identity"><h3>{{ query.data.value.display_name }}</h3><p>{{ query.data.value.protocol }} · {{ t(`nodeDesk.${query.data.value.health_status}`) }}</p><p>{{ t('nodeDesk.eligibility') }}: {{ t(`nodeDesk.${query.data.value.probe_eligibility.reason}`) }}</p></div><div class="probe-actions"><UiButton v-for="kind in kinds" :key="kind" :disabled="busy || !!query.error.value || !query.data.value.probe_eligibility.eligible" @click="emit('probe',kind)">{{ t(`probeDesk.kinds.${kind}`) }}</UiButton></div><InventoryFacts :node="query.data.value" /></template>
        <template v-else-if="tab === 'connection'"><ConnectionEditor v-if="editing" :node="query.data.value" :confirmed="!query.error.value" @dirty="dirty = $event" @saved="saved" @cancel="editing = false" /><template v-else><dl class="connection-summary"><dt>{{ t('nodeDesk.name') }}</dt><dd>{{ query.data.value.display_name }}</dd><dt>{{ t('nodeDesk.server') }}</dt><dd>{{ query.data.value.server }}</dd><dt>{{ t('nodeDesk.port') }}</dt><dd>{{ query.data.value.port }}</dd><dt>{{ t('nodeDesk.protocol') }}</dt><dd>{{ query.data.value.protocol }}</dd></dl><UiButton :disabled="!!query.error.value" @click="editing = true">{{ t('nodeDesk.edit') }}</UiButton></template></template>
        <InventoryHistory v-else-if="tab === 'sources'" :node-i-d="nodeID" />
        <template v-else><p class="muted">{{ t('nodeDesk.supportHint') }}</p><ul class="target-list"><li v-for="(capability, name) in query.data.value.target_compatibility" :key="name"><strong>{{ name }}</strong><span>{{ t(`nodeDesk.${capability.status}`) }}</span><p v-for="diagnostic in capability.diagnostics" :key="diagnostic.code" class="muted">{{ diagnostic.code }}</p></li></ul><h3>{{ t('nodeDesk.fragment') }}</h3><p class="text-caution">{{ t('nodeDesk.fragmentHint') }}</p><div class="fragment-actions"><label>{{ t('nodeDesk.supported') }}<select v-model="target"><option value="mihomo">Mihomo</option><option value="singbox">sing-box</option></select></label><UiButton :disabled="!fragmentSupported || !!query.error.value" @click="revealed = !revealed">{{ t(revealed ? 'nodeDesk.hide' : 'nodeDesk.reveal') }}</UiButton><UiButton v-if="fragment" @click="copy">{{ t('nodeDesk.copy') }}</UiButton></div><p v-if="!fragmentSupported" class="text-caution">{{ t('nodeDesk.fragmentUnsupported') }}</p><pre v-if="fragment" tabindex="0">{{ fragment }}</pre><p v-if="copyState" role="status">{{ t(`nodeDesk.${copyState}`) }}</p></template>
      </div>
    </QueryState>
  </section>
</template>
<style scoped>
.node-editor { margin-top: 20px; min-height: 380px; }
.detail-toolbar, .detail-tabs, .probe-actions, .fragment-actions { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; }
.detail-toolbar { justify-content: space-between; border-bottom: 1px solid var(--line); padding-bottom: 12px; }
.detail-tabs button { background: var(--surface); min-height: 40px; padding: 8px 12px; border-radius: var(--radius-control); color: var(--ink-muted); }
.detail-tabs button.active { background: var(--surface-muted); color: var(--accent); }
.detail-panel { padding-top: 20px; }
.detail-identity { margin-bottom: 16px; }
h3 { margin: 0 0 8px; font-size: 17px; }
.probe-actions { margin-bottom: 24px; }
.connection-summary { display: grid; grid-template-columns: 120px 1fr; gap: 12px; margin-bottom: 20px; overflow-wrap: anywhere; }
.target-list { list-style: none; padding: 0; margin-block: 20px; }
.target-list li { padding-block: 12px; border-bottom: 1px solid var(--line); }
.target-list strong { display: inline-block; min-width: 110px; }
.fragment-actions { margin-block: 16px; align-items: end; }
.fragment-actions label { display: grid; gap: 5px; }
pre { font: 12px/1.6 var(--font-code); padding: 16px; overflow-x: auto; max-height: 400px; background: var(--surface-muted); }
:global(.dialog-panel:has(.node-editor)) { width: min(1000px,calc(100% - 48px)); }
@media(max-width:600px) { :global(.dialog-panel:has(.node-editor)) { inset: 0; transform: none; width: 100%; height: 100dvh; max-height: 100dvh; border-radius: 0; } .detail-tabs { width: 100%; } }
</style>
