<script setup lang="ts">
import { computed, onMounted, onScopeDispose, ref } from 'vue'
import { useQuery } from '@tanstack/vue-query'
import { useI18n } from 'vue-i18n'
import { useServices } from '../../shared/services'
import UiButton from '../../shared/ui/UiButton.vue'
import QueryState from '../../shared/ui/QueryState.vue'
import { kinds, type Kind } from '../nodes/inventoryModel'
import { createProbeController, poolRecord, scheduleKinds, terminal, type Plan } from './controller'
const props = defineProps<{ selection: ReadonlySet<string>; refreshFacts: (plan: Pick<Plan,'ids'|'target'>) => Promise<void> }>()
const emit = defineEmits<{ activity: [tasks: { node_logical_id: string; state: 'queued'|'running' }[], confirmed: boolean] }>()
const { t } = useI18n(); const { api, session } = useServices()
const controller = createProbeController(api,plan => props.refreshFacts(plan)); const { runs, submitting, error, blockedIDs, uncertain } = controller
const mode = ref<'schedule'|'custom'>('schedule'); const chosen = ref<Kind[]>([]); const target = ref<'selected'|'all'>('selected')
const schedule = useQuery({ queryKey: ['probes','schedule',session.epoch], enabled: session.canRead, queryFn: async ({ signal }) => scheduleKinds(await api.get('/api/v1/probes/schedule',{ signal })) })
const pool = useQuery({ queryKey: ['probes','pool',session.epoch], enabled: session.canRead, queryFn: async ({ signal }) => poolRecord(await api.get('/api/v1/probes/pool',{ signal, params: { view: 'activity' } })) })
const effective = computed(() => mode.value === 'custom' ? chosen.value : schedule.error.value ? [] : schedule.data.value ?? [])
const canSubmit = computed(() => effective.value.length > 0 && !submitting.value && !uncertain.value && (target.value === 'all' || props.selection.size > 0))
async function submit() { await controller.submit({ target: target.value, ids: [...props.selection], kinds: [...effective.value] }); await readPool() }
async function single(id: string, kind: Kind) { await controller.submit({ target: 'selected', ids: [id], kinds: [kind], manualSpeed: kind === 'speed' }); await readPool() }
async function readPool() { const result = await pool.refetch(); emit('activity',result.data?.tasks ?? [],!result.error) }
let timer: ReturnType<typeof setInterval> | undefined
let polling = false
let pollCount = 0
async function poll() { if (polling || !session.canRead.value || document.visibilityState === 'hidden') return; polling = true; try { await Promise.all([readPool(),controller.sync()]); pollCount++; if (pollCount % 3 === 0) await props.refreshFacts({ target: 'all',ids: [] }).catch(() => {}) } finally { polling = false } }
onMounted(() => { timer = setInterval(() => { void poll() },4000); void readPool() })
const unregister = session.registerCleanup(() => { controller.reset(); emit('activity',[],false) })
onScopeDispose(() => { unregister(); if (timer) clearInterval(timer); controller.reset() })
defineExpose({ single })
</script>
<template>
  <section class="probe-desk"><details><summary>{{ t('probeDesk.title') }} <span class="muted">{{ t('probeDesk.selectedCount', { count: selection.size }) }}</span></summary>
    <div class="probe-controls"><label>{{ t('probeDesk.scope') }}<select v-model="target"><option value="selected">{{ t('probeDesk.selected', { count: selection.size }) }}</option><option value="all">{{ t('probeDesk.all') }}</option></select></label><label>{{ t('probeDesk.choose') }}<select v-model="mode"><option value="schedule">{{ t('probeDesk.schedule') }}</option><option value="custom">{{ t('probeDesk.choose') }}</option></select></label><UiButton variant="primary" :busy="submitting" :disabled="!canSubmit" @click="submit">{{ t('probeDesk.submit') }}</UiButton></div>
    <p v-if="target === 'all'" class="scope-note">{{ t('probeDesk.allHint') }}</p>
    <p v-if="mode === 'schedule' && schedule.error.value" role="alert">{{ t('probeDesk.scheduleFailed') }} <UiButton @click="schedule.refetch()">{{ t('probeDesk.reload') }}</UiButton></p>
    <fieldset v-if="mode === 'custom'" class="kind-options"><legend>{{ t('probeDesk.choose') }}</legend><label v-for="kind in kinds" :key="kind"><input v-model="chosen" type="checkbox" :value="kind" />{{ t(`probeDesk.kinds.${kind}`) }}</label></fieldset><p v-else class="saved-kinds">{{ effective.map(kind => t(`probeDesk.kinds.${kind}`)).join(' · ') || '—' }}</p>
    <p v-if="error" role="alert">{{ t(`probeDesk.${error}`) }}</p><p v-if="blockedIDs.length" class="blocked-ids">{{ blockedIDs.join(', ') }}</p><UiButton v-if="uncertain" :busy="submitting" @click="controller.reconcile()">{{ t('probeDesk.reconcile') }}</UiButton>
  </details>
    <section v-if="runs.length" class="runs" :aria-label="t('probeDesk.title')"><article v-for="run in runs" :key="run.id"><div><strong>{{ t(`probeDesk.${run.state === 'failed' ? 'failedRun' : run.state}`) }}</strong><span> · {{ run.target === 'all' ? t('probeDesk.all') : t('probeDesk.selectedCount', { count: run.ids.length }) }}</span><small>{{ run.id }}</small><p v-if="terminal(run.state)">{{ t(`probeDesk.${run.readback === 'failed' ? 'readbackFailed' : run.readback}`) }}</p><p v-if="run.error" role="status">{{ t(`probeDesk.${run.error}`) }}</p></div><UiButton v-if="!terminal(run.state)" @click="controller.cancel(run)">{{ t('probeDesk.cancel') }}</UiButton><UiButton v-if="run.readback === 'failed'" @click="controller.readback(run)">{{ t('probeDesk.retryFacts') }}</UiButton></article></section>
    <details class="pool-details"><summary>{{ t('probeDesk.pool') }} · {{ pool.error.value ? '—' : pool.data.value?.tasks.length ?? '—' }}</summary><QueryState :pending="pool.isPending.value" :fetching="pool.isFetching.value" :error="pool.error.value" :has-data="!!pool.data.value" @retry="readPool"><p v-if="pool.data.value?.tasks.length === 0" class="muted">{{ t('probeDesk.noWorkers') }}</p><ul><li v-for="task in pool.data.value?.tasks" :key="`${task.run_id}:${task.node_logical_id}`">{{ task.node_logical_id }} · {{ t(task.state === 'running' ? 'probeDesk.worker' : 'probeDesk.queuedWorker') }}</li></ul><time>{{ pool.data.value?.observed_at }}</time></QueryState><UiButton @click="poll">{{ t('probeDesk.reload') }}</UiButton></details>
  </section>
</template>
<style scoped>
.probe-desk { border: 1px solid var(--line); border-radius: var(--radius-surface); background: var(--surface); padding: 16px 20px; }
summary { cursor: pointer; font-weight: 600; min-height: 28px; }
summary span { font-weight: 400; margin-left: 12px; }
.probe-controls { display: flex; align-items: end; gap: 12px; flex-wrap: wrap; margin-top: 16px; }
.probe-controls label { display: grid; gap: 6px; flex: 1 1 180px; }
.scope-note, .saved-kinds { margin-top: 12px; color: var(--ink-muted); }
.kind-options { border: 0; padding: 0; display: flex; flex-wrap: wrap; gap: 16px; margin: 16px 0; }
.kind-options legend { margin-bottom: 8px; }
.kind-options label { display: flex; align-items: center; gap: 6px; }
.kind-options input { width: 18px; min-height: 18px; }
.blocked-ids { overflow-wrap: anywhere; font-family: var(--font-code); font-size: 12px; }
.runs article { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 12px; padding-top: 16px; margin-top: 12px; border-top: 1px solid var(--line); }
small { display: block; color: var(--ink-muted); overflow-wrap: anywhere; }
.pool-details { border-top: 1px solid var(--line); margin-top: 12px; padding-top: 12px; }
.pool-details ul { max-height: 180px; overflow-y: auto; padding-left: 24px; overflow-wrap: anywhere; }
time { font-size: 12px; color: var(--ink-muted); }
</style>
