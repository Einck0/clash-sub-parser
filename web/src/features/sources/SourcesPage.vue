<script setup lang="ts">
import { computed, onMounted, onScopeDispose, reactive, ref, watch } from 'vue'
import { useQuery } from '@tanstack/vue-query'
import { useLeaveGuard } from '../../shared/forms/useLeaveGuard'
import { useI18n } from 'vue-i18n'
import { useServices } from '../../shared/services'
import WorkspacePage from '../../shared/ui/WorkspacePage.vue'
import QueryState from '../../shared/ui/QueryState.vue'
import UiButton from '../../shared/ui/UiButton.vue'
import UiDialog from '../../shared/ui/UiDialog.vue'
import SourceEditor from './SourceEditor.vue'
import SourceEntries from './SourceEntries.vue'
import { bytes, feedback, sourcePage, sourceRecord, userQuota, type Source } from './model'
const { t } = useI18n(); const { api, session, queryClient } = useServices()
const input = ref(''); const search = ref(''); const page = ref(1)
const key = computed(() => ['sources', 'list', { search: search.value, page: page.value }, session.epoch.value])
const query = useQuery({ queryKey: key, enabled: session.canRead, queryFn: async ({ signal }) => sourcePage(await api.get('/api/v1/subscriptions', { signal, params: { page: page.value, page_size: 20, search_text: search.value } })) })
const pages = computed(() => Math.max(1, Math.ceil((query.data.value?.total ?? 0) / 20)))
watch(pages, count => { if (query.data.value) page.value = Math.min(page.value, count) })
const editorOpen = ref(false); const editing = ref<Source | null>(null); const editorKey = ref(0); const dirty = ref(false)
const deleting = ref<Source | null>(null); const entries = ref<Source | null>(null); const entryDirty = ref(false)
const status = reactive<Record<string, string>>({}); const busy = reactive(new Set<string>()); let generation = 0
const refreshKeys = new Map<string, string>()
useLeaveGuard(computed(() => dirty.value || entryDirty.value))
let openSequence = 0
let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => { timer = setInterval(() => { if (session.canRead.value && document.visibilityState !== 'hidden' && !query.isFetching.value && (busy.size || query.data.value?.items.some(source => source.refresh_activity?.state === 'running'))) void query.refetch() }, 4000) })
async function invalidate() { await queryClient.invalidateQueries({ queryKey: ['sources'] }); await queryClient.invalidateQueries({ queryKey: ['nodes'] }) }
async function open(source?: Source) {
  const sequence = ++openSequence
  if (!source) { editing.value = null; dirty.value = false; editorKey.value++; editorOpen.value = true; return }
  if (busy.has(source.id)) return
  busy.add(source.id); const ticket = generation
  try { const saved = sourceRecord(await api.get(`/api/v1/subscriptions/${encodeURIComponent(source.id)}`)); if (ticket !== generation || sequence !== openSequence) return; editing.value = saved; dirty.value = false; editorKey.value++; editorOpen.value = true }
  catch { if (ticket === generation) status[source.id] = 'readOnly' } finally { busy.delete(source.id) }
}
function closeEntries(value: boolean) { if (!value && entryDirty.value && !window.confirm(t('sourceEditor.discard'))) return; if (!value) { entryDirty.value = false; entries.value = null } }
function closeEditor(value: boolean) { if (!value && dirty.value && !window.confirm(t('sourceEditor.discard'))) return; if (!value) dirty.value = false; editorOpen.value = value }
async function saved(source: Source) { dirty.value = false; editorOpen.value = false; status[source.id] = 'confirmed'; await invalidate() }
async function change(source: Source, patch: Record<string, unknown>) {
  if (busy.has(source.id) || ['accepted','uncertain'].includes(status[source.id] ?? '')) return
  busy.add(source.id); const ticket = generation; status[source.id] = 'submitting'
  try {
    await api.patch(`/api/v1/subscriptions/${encodeURIComponent(source.id)}`, patch, { headers: { 'If-Match': source.revision } })
    if (ticket !== generation) return
    status[source.id] = 'accepted'
    sourceRecord(await api.get(`/api/v1/subscriptions/${encodeURIComponent(source.id)}`))
    if (ticket === generation) { status[source.id] = 'confirmed'; await invalidate() }
  } catch (error) { if (ticket === generation && status[source.id] !== 'accepted') status[source.id] = feedback(error) === 'conflict' ? 'conflict' : 'uncertain' }
  finally { busy.delete(source.id) }
}
async function remove() {
  const source = deleting.value; if (!source || busy.has(source.id)) return
  busy.add(source.id); const ticket = generation
  try { await api.delete(`/api/v1/subscriptions/${encodeURIComponent(source.id)}`); if (ticket !== generation) return; deleting.value = null; status[source.id] = 'accepted'; await invalidate() }
  catch { if (ticket === generation) status[source.id] = 'uncertain' } finally { busy.delete(source.id) }
}
async function refresh(source: Source) {
  if (busy.has(source.id) || source.refresh_activity?.state === 'running' || status[source.id] === 'uncertain') return
  busy.add(source.id); status[source.id] = 'submitting'; const ticket = generation
  const idempotency = refreshKeys.get(source.id) ?? crypto.randomUUID(); refreshKeys.set(source.id, idempotency)
  try {
    await api.post(`/api/v1/subscriptions/${encodeURIComponent(source.id)}/refresh`, undefined, { headers: { 'Idempotency-Key': idempotency } })
    if (ticket !== generation) return
    status[source.id] = 'accepted'
    sourceRecord(await api.get(`/api/v1/subscriptions/${encodeURIComponent(source.id)}`))
    if (ticket === generation) { refreshKeys.delete(source.id); status[source.id] = 'confirmed'; await invalidate() }
  } catch { if (ticket === generation && status[source.id] !== 'accepted') status[source.id] = 'uncertain' }
  finally { busy.delete(source.id) }
}
async function reload() {
  const read = await query.refetch()
  if (!read.error) for (const source of read.data?.items ?? []) if (!busy.has(source.id)) { delete status[source.id]; refreshKeys.delete(source.id) }
}
function clear() { generation++; editorOpen.value = false; editing.value = null; entries.value = null; deleting.value = null; dirty.value = false; entryDirty.value = false; busy.clear(); refreshKeys.clear(); for (const id of Object.keys(status)) delete status[id] }
const unregister = session.registerCleanup(clear); onScopeDispose(() => { unregister(); if (timer) clearInterval(timer); clear() })
</script>
<template>
  <WorkspacePage :description="t('sourceEditor.intro')">
    <form class="source-toolbar" @submit.prevent="search = input.trim(); page = 1"><label>{{ t('sourceEditor.search') }}<input v-model="input" type="search" /></label><UiButton type="submit">{{ t('sourceEditor.search') }}</UiButton><UiButton :busy="query.isFetching.value" @click="reload">{{ t('sourceEditor.reload') }}</UiButton><UiButton variant="primary" @click="open()">{{ t('sourceEditor.add') }}</UiButton></form>
    <p class="muted">{{ t('sourceEditor.primaryHint') }}</p>
    <QueryState :pending="query.isPending.value" :fetching="query.isFetching.value" :error="query.error.value" :has-data="!!query.data.value" :empty="query.data.value?.total === 0" @retry="reload">
      <div class="source-list"><article v-for="source in query.data.value?.items" :key="source.id" class="source-row">
        <header><div><h2>{{ source.name }}</h2><p class="muted">{{ source.enabled ? t('sourceEditor.enabled') : t('sourceEditor.disabled') }}<span v-if="source.is_primary"> · {{ t('sourceEditor.primary') }}</span></p></div><span class="count">{{ source.node_count ?? '—' }} / {{ source.source_node_count ?? '—' }} <small>{{ t('sourceEditor.nodes') }}</small></span></header>
        <div class="source-facts"><section v-for="fact in (['applied_snapshot', 'last_attempt'] as const)" :key="fact"><h3>{{ t(fact === 'applied_snapshot' ? 'sourceEditor.applied' : 'sourceEditor.attempt') }}</h3><template v-if="source[fact]"><p>{{ t(`sourceEditor.${source[fact]!.outcome}`) }} · <time>{{ source[fact]!.finished_at || source[fact]!.started_at }}</time></p><p class="muted">{{ t('sourceEditor.parsed') }} {{ source[fact]!.parsed_count }} · {{ t('sourceEditor.valid') }} {{ source[fact]!.valid_count }} · {{ t('sourceEditor.errors') }} {{ source[fact]!.error_count ?? '—' }} · {{ t('sourceEditor.filtered') }} {{ source[fact]!.filtered_count ?? '—' }}</p></template><p v-else class="muted">{{ t('sourceEditor.noAttempt') }}</p></section></div>
        <p class="muted quota">{{ t('sourceEditor.activity') }}: {{ t(`sourceEditor.${source.refresh_activity?.state || 'idle'}`) }} · {{ t('sourceEditor.used') }} {{ bytes(userQuota(source.userinfo).used) }} · {{ t('sourceEditor.remaining') }} {{ bytes(userQuota(source.userinfo).remaining) }} · {{ t('sourceEditor.expires') }} {{ userQuota(source.userinfo).expires || '—' }}</p>
        <footer><UiButton :disabled="busy.has(source.id)" @click="open(source)">{{ t('sourceEditor.edit') }}</UiButton><UiButton :disabled="busy.has(source.id) || source.refresh_activity?.state === 'running' || ['accepted','uncertain'].includes(status[source.id] || '')" @click="refresh(source)">{{ t('sourceEditor.refresh') }}</UiButton><UiButton @click="entries = source">{{ t('sourceEditor.entries') }}</UiButton><UiButton :disabled="busy.has(source.id) || ['accepted','uncertain'].includes(status[source.id] || '')" @click="change(source, { enabled: !source.enabled })">{{ t(source.enabled ? 'sourceEditor.disabled' : 'sourceEditor.enabled') }}</UiButton><UiButton v-if="!source.is_primary" :disabled="!source.enabled || busy.has(source.id) || ['accepted','uncertain'].includes(status[source.id] || '')" @click="change(source, { is_primary: true })">{{ t('sourceEditor.makePrimary') }}</UiButton><UiButton :disabled="busy.has(source.id) || ['accepted','uncertain'].includes(status[source.id] || '')" @click="deleting = source">{{ t('sourceEditor.remove') }}</UiButton></footer>
        <p class="source-status" role="status">{{ status[source.id] ? t(`sourceEditor.${status[source.id]}`) : '\u00a0' }}</p>
      </article></div>
    </QueryState>
    <nav class="source-pagination" :aria-label="t('sourceEditor.search')"><span>{{ t('sourceEditor.count', { count: query.data.value?.total ?? '—' }) }}</span><UiButton :disabled="page <= 1" @click="page--">{{ t('sourceEditor.previous') }}</UiButton><span>{{ t('sourceEditor.page', { page, pages }) }}</span><UiButton :disabled="page >= pages || !query.data.value" @click="page++">{{ t('sourceEditor.next') }}</UiButton></nav>
    <UiDialog :open="editorOpen" :title="t(editing ? 'sourceEditor.edit' : 'sourceEditor.add')" :description="t('sourceEditor.urlHint')" @update:open="closeEditor"><SourceEditor v-if="editorOpen" :key="editorKey" :source="editing" @saved="saved" @dirty="dirty = $event" /></UiDialog>
    <UiDialog :open="!!entries" :title="entries?.name || t('sourceEditor.entries')" :description="t('sourceEditor.entryHint')" @update:open="closeEntries"><SourceEntries v-if="entries" :key="entries.id" :source-i-d="entries.id" @dirty="entryDirty = $event" /></UiDialog>
    <UiDialog :open="!!deleting" :title="t('sourceEditor.deleteTitle')" :description="t('sourceEditor.deleteHint')" @update:open="value => { if (!value) deleting = null }"><p class="delete-name">{{ deleting?.name }}</p><UiButton variant="primary" :busy="!!deleting && busy.has(deleting.id)" :disabled="!!deleting && status[deleting.id] === 'uncertain'" @click="remove">{{ t('sourceEditor.confirmDelete') }}</UiButton></UiDialog>
  </WorkspacePage>
</template>
<style scoped>
.source-toolbar, .source-pagination { display: flex; gap: 12px; flex-wrap: wrap; align-items: end; }
.source-toolbar label { display: grid; gap: 6px; flex: 1 1 240px; }
.source-list { border: 1px solid var(--line); border-radius: var(--radius-surface); background: var(--surface); overflow: clip; }
.source-row { padding: 20px; border-bottom: 1px solid var(--line); }
.source-row:last-child { border-bottom: 0; }
.source-row header, .source-row footer { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.source-row header { justify-content: space-between; margin-bottom: 16px; }
.source-row h2 { overflow-wrap: anywhere; }
.count { font-variant-numeric: tabular-nums; }
.count small { display: block; color: var(--ink-muted); }
.source-facts { display: grid; grid-template-columns: 1fr 1fr; gap: 20px; }
h3 { font-size: 13px; margin: 0 0 5px; }
time { font-size: 12px; }
.quota { margin-block: 14px; }
.source-status { min-height: 22px; margin-top: 10px; font-size: 13px; color: var(--ink-muted); }
.source-pagination { align-items: center; justify-content: flex-end; font-variant-numeric: tabular-nums; }
.delete-name { margin-block: 16px; }
@media(max-width: 600px) { .source-facts { grid-template-columns: 1fr; gap: 14px; } .source-row { padding: 16px; } }
</style>
