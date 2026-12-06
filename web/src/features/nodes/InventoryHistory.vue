<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useQuery } from '@tanstack/vue-query'
import { useI18n } from 'vue-i18n'
import { useServices } from '../../shared/services'
import UiButton from '../../shared/ui/UiButton.vue'
import QueryState from '../../shared/ui/QueryState.vue'
import { sourceHistory } from './inventoryModel'
const props = defineProps<{ nodeID: string }>(); const { t, te } = useI18n(); const { api, session } = useServices()
const query = useQuery({ queryKey: computed(() => ['nodes','history',props.nodeID,session.epoch.value]), enabled: session.canRead, queryFn: async ({ signal }) => sourceHistory(await api.get(`/api/v1/nodes/${encodeURIComponent(props.nodeID)}/source-history`, { signal })) })
const page = ref(1); const pages = computed(() => Math.max(1,Math.ceil((query.data.value?.history.length ?? 0) / 10)))
const items = computed(() => query.data.value?.history.slice((page.value - 1) * 10,page.value * 10) ?? [])
watch(() => props.nodeID, () => { page.value = 1 }); watch(pages, count => { page.value = Math.min(page.value,count) })
function label(value: string) { return te(`nodeDesk.${value}`) ? t(`nodeDesk.${value}`) : value }
</script>
<template>
  <QueryState :pending="query.isPending.value" :fetching="query.isFetching.value" :error="query.error.value" :has-data="!!query.data.value" @retry="query.refetch()">
    <div v-if="query.data.value" class="history-desk"><h3>{{ t('nodeDesk.currentSources') }}</h3><p class="muted">{{ t('nodeDesk.sourceHint') }}</p>
      <ul><li v-for="source in query.data.value.current_sources" :key="source.subscription_id"><RouterLink :to="{ path: '/nodes', query: { subscription_id: source.subscription_id } }">{{ source.name }}</RouterLink> · {{ t(source.enabled ? 'nodeDesk.enabled' : 'nodeDesk.disabled') }}</li></ul>
      <h3>{{ t('nodeDesk.history') }}</h3><p>{{ t('nodeDesk.attribution') }}: {{ label(query.data.value.attribution_status === 'current' ? 'currentAttribution' : query.data.value.attribution_status) }}</p>
      <p v-if="!items.length" class="muted">{{ t('nodeDesk.noHistory') }}</p>
      <article v-for="(item,index) in items" :key="`${item.subscription_id || item.source_label}:${item.connection_revision}:${index}`"><header><strong>{{ item.source_label }}</strong><span>{{ t(`nodeDesk.${item.relation_state === 'conflict' ? 'conflictEvidence' : item.relation_state === 'unknown' ? 'unknownEvidence' : 'verified'}`) }}</span></header><p>{{ label(item.cause) }} · {{ item.evidence_kind }}</p><p v-if="item.source_deleted">{{ t('nodeDesk.sourceDeleted') }}</p><p v-if="item.source_unmapped">{{ t('nodeDesk.sourceUnmapped') }}</p><p class="muted"><time>{{ item.first_observed_at || '—' }}</time> — <time>{{ item.last_observed_at || '—' }}</time></p></article>
      <footer><UiButton :disabled="page <= 1" @click="page--">{{ t('nodeDesk.previous') }}</UiButton><span>{{ t('nodeDesk.page', { page, pages }) }}</span><UiButton :disabled="page >= pages" @click="page++">{{ t('nodeDesk.next') }}</UiButton><UiButton :busy="query.isFetching.value" @click="query.refetch()">{{ t('nodeDesk.reload') }}</UiButton></footer>
    </div>
  </QueryState>
</template>
<style scoped>
.history-desk { display: grid; gap: 12px; }
h3 { margin: 0; font-size: 15px; }
ul { margin: 0 0 12px; padding-left: 24px; }
article { padding-block: 14px; border-bottom: 1px solid var(--line); overflow-wrap: anywhere; }
header, footer { display: flex; gap: 12px; align-items: center; flex-wrap: wrap; }
header { justify-content: space-between; }
time { font-size: 12px; }
</style>
