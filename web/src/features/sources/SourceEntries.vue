<script setup lang="ts">
import { computed, onScopeDispose, reactive, ref, watch } from 'vue'
import { useQuery } from '@tanstack/vue-query'
import { useI18n } from 'vue-i18n'
import { useServices } from '../../shared/services'
import UiButton from '../../shared/ui/UiButton.vue'
import QueryState from '../../shared/ui/QueryState.vue'
import { entryKinds, feedback, sourceEntries, type EntryKind, type SourceEntry } from './model'
const props = defineProps<{ sourceID: string }>(); const emit = defineEmits<{ dirty: [value: boolean] }>(); const { t } = useI18n(); const { api, session } = useServices()
const search = ref(''); const page = ref(1); const pageSize = 20
const drafts = reactive<Record<string, { kind: EntryKind | ''; reason: string }>>({})
const status = reactive<Record<string, string>>({})
const baselines = reactive<Record<string,string>>({})
const submittedDrafts = new Map<string,string>()
const dirty = computed(() => Object.entries(drafts).some(([id, value]) => JSON.stringify(value) !== baselines[id]))
watch(dirty, value => emit('dirty',value))
let generation = 0
const query = useQuery({ queryKey: computed(() => ['sources', 'entries', props.sourceID, session.epoch.value]), enabled: session.canRead, queryFn: async ({ signal }) => sourceEntries(await api.get(`/api/v1/subscriptions/${encodeURIComponent(props.sourceID)}/entries`, { signal }), props.sourceID) })
const filtered = computed(() => (query.data.value ?? []).filter(item => item.name.toLocaleLowerCase().includes(search.value.toLocaleLowerCase())))
const pages = computed(() => Math.max(1, Math.ceil(filtered.value.length / pageSize)))
const visible = computed(() => filtered.value.slice((page.value - 1) * pageSize, page.value * pageSize))
watch(search, () => { page.value = 1 })
watch(pages, count => { page.value = Math.min(page.value, count) })
function draft(entry: SourceEntry) { if (!drafts[entry.entry_id]) { const value: { kind: EntryKind | ''; reason: string } = { kind: entry.user_kind_override ?? '', reason: entry.override_reason ?? '' }; baselines[entry.entry_id] = JSON.stringify(value); drafts[entry.entry_id] = value } return drafts[entry.entry_id]! }
function confirmEntries(items: SourceEntry[], ids: ReadonlySet<string>) {
  for (const entry of items) {
    const id = entry.entry_id; if (!ids.has(id) || !['accepted','uncertain','entryConflict'].includes(status[id] ?? '')) continue
    const accepted = status[id] === 'accepted'; const current = drafts[id]; const currentValue = current && JSON.stringify(current)
    const canonical = JSON.stringify({ kind: entry.user_kind_override ?? '',reason: entry.override_reason ?? '' })
    // A recovery read confirms saved facts, not whether an ambiguous write succeeded.
    if (!current || currentValue === canonical || (accepted && currentValue === submittedDrafts.get(id))) { delete drafts[id]; delete baselines[id] }
    else baselines[id] = canonical
    if (accepted) status[id] = drafts[id] ? 'newerDraft' : 'confirmed'
    else delete status[id]
    submittedDrafts.delete(id)
  }
}
async function apply(entry: SourceEntry, revert = false) {
  const id = entry.entry_id; if (['submitting', 'accepted', 'uncertain', 'entryConflict'].includes(status[id] ?? '') || query.error.value) return
  const ticket = generation; const sourceID = props.sourceID
  const submitted = { ...draft(entry) }; submittedDrafts.set(id,JSON.stringify(submitted))
  status[id] = 'submitting'
  try {
    await api.post(`/api/v1/subscriptions/${encodeURIComponent(sourceID)}/entries/${encodeURIComponent(id)}/override`, { user_kind_override: revert ? null : submitted.kind || null, reason: submitted.reason })
    if (ticket !== generation) return
    status[id] = 'accepted'
    const read = await query.refetch()
    if (ticket !== generation) return
    if (!read.error && read.data) confirmEntries(read.data,new Set([id]))
  } catch (error) { if (ticket === generation) status[id] = feedback(error) === 'conflict' ? 'entryConflict' : 'uncertain' }
}
async function reload() { const ticket = generation; const recovering = new Set(Object.keys(status).filter(id => ['accepted','uncertain','entryConflict'].includes(status[id] ?? ''))); const result = await query.refetch(); if (ticket !== generation || result.error) return; if (result.data) confirmEntries(result.data,recovering) }
function clear() { generation++; submittedDrafts.clear(); for (const object of [drafts, status, baselines]) for (const key of Object.keys(object)) delete object[key] }
watch(() => props.sourceID, () => { clear(); page.value = 1; search.value = '' })
const unregister = session.registerCleanup(clear); onScopeDispose(() => { unregister(); clear() })
</script>
<template>
  <section class="entries-desk"><label>{{ t('sourceEditor.entrySearch') }}<input v-model="search" type="search" /></label>
    <QueryState :pending="query.isPending.value" :fetching="query.isFetching.value" :error="query.error.value" :has-data="!!query.data.value" :empty="filtered.length === 0" @retry="reload">
      <article v-for="entry in visible" :key="entry.entry_id" class="entry-row"><header><strong>{{ entry.name }}</strong><span>{{ t(`sourceEditor.classification.${entry.effective_kind}`) }}</span></header><p class="muted">{{ t('sourceEditor.classified') }}: {{ t(`sourceEditor.classification.${entry.entry_kind}`) }} · {{ entry.classification_reason || '—' }}</p><p v-if="entry.conflict" class="text-caution">{{ entry.conflict }}</p>
        <div class="entry-form"><label>{{ t('sourceEditor.effective') }}<select v-model="draft(entry).kind"><option value="">{{ t('sourceEditor.auto') }}</option><option v-for="kind in entryKinds" :key="kind" :value="kind">{{ t(`sourceEditor.classification.${kind}`) }}</option></select></label><label>{{ t('sourceEditor.reason') }}<input v-model="draft(entry).reason" /></label></div>
        <div class="entry-actions"><UiButton :disabled="!!query.error.value || ['submitting','accepted','uncertain','entryConflict'].includes(status[entry.entry_id] || '')" @click="apply(entry)">{{ t('sourceEditor.override') }}</UiButton><UiButton v-if="entry.user_kind_override" :disabled="!!query.error.value || ['submitting','accepted','uncertain','entryConflict'].includes(status[entry.entry_id] || '')" @click="apply(entry, true)">{{ t('sourceEditor.revert') }}</UiButton><span v-if="status[entry.entry_id]" role="status">{{ t(`sourceEditor.${status[entry.entry_id]}`) }}</span></div>
      </article>
    </QueryState><footer><UiButton :disabled="page <= 1" @click="page--">{{ t('sourceEditor.previous') }}</UiButton><span>{{ t('sourceEditor.page', { page, pages }) }}</span><UiButton :disabled="page >= pages" @click="page++">{{ t('sourceEditor.next') }}</UiButton><UiButton :busy="query.isFetching.value" @click="reload">{{ t('sourceEditor.reload') }}</UiButton></footer>
  </section>
</template>
<style scoped>
.entries-desk { display: grid; gap: 16px; margin-top: 20px; }
label { display: grid; gap: 6px; }
.entry-row { padding-block: 16px; border-bottom: 1px solid var(--line); }
.entry-row header, .entry-actions, footer { display: flex; gap: 10px; flex-wrap: wrap; align-items: center; }
.entry-row header { justify-content: space-between; overflow-wrap: anywhere; }
.entry-form { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; margin-block: 12px; }
:global(.dialog-panel:has(.entries-desk)) { width: min(820px, calc(100% - 32px)); }
@media(max-width: 600px) { .entry-form { grid-template-columns: 1fr; } }
</style>
