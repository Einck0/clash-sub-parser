import { reactive, ref } from 'vue'
import { ApiError, type Api } from '../../shared/api/transport'
import { invalid, kinds, nodeDetail, object, type Kind } from '../nodes/inventoryModel'
export const terminal = (state: string) => ['succeeded', 'failed', 'cancelled', 'expired'].includes(state)
export interface Plan { target: 'selected' | 'all'; ids: string[]; kinds: Kind[]; manualSpeed?: boolean }
export interface RunReceipt { id: string; state: string; ids: string[]; target: 'selected' | 'all'; readback: 'waiting' | 'confirmed' | 'failed'; error?: string }
export interface Pool { tasks: { node_logical_id: string; run_id: string; state: 'queued' | 'running'; selected_kinds: Kind[] }[]; observed_at?: string; active_task_count?: number; queued_task_count?: number }
export function poolRecord(value: unknown): Pool { if (!object(value) || !Array.isArray(value.tasks) || !value.tasks.every(task => object(task) && typeof task.node_logical_id === 'string' && ['queued','running'].includes(String(task.state)))) return invalid(); return value as unknown as Pool }
export function scheduleKinds(value: unknown): Kind[] { if (!object(value) || !Array.isArray(value.kinds) || !value.kinds.length || !value.kinds.every(kind => kinds.includes(kind as Kind))) return invalid(); return [...new Set(value.kinds)] as Kind[] }
export function validatePlan(plan: Plan) {
  if (!plan.kinds.length || plan.kinds.some(kind => !kinds.includes(kind)) || (plan.target === 'selected' && !plan.ids.length)) throw new Error('selection')
  if (plan.manualSpeed && (plan.target !== 'selected' || plan.ids.length !== 1 || plan.kinds.length !== 1 || plan.kinds[0] !== 'speed')) throw new Error('speedSingle')
}
function runState(value: unknown): { id: string; state: string } { if (!object(value) || typeof (value.id ?? value.run_id) !== 'string' || !['queued','running','succeeded','failed','cancelled','expired'].includes(String(value.state))) return invalid(); return { id: String(value.id ?? value.run_id), state: String(value.state) } }
export function createProbeController(api: Api, refreshFacts: (plan: Pick<Plan, 'ids' | 'target'>) => Promise<void>) {
  const runs = reactive<RunReceipt[]>([]); const submitting = ref(false); const error = ref(''); const blockedIDs = ref<string[]>([])
  const uncertain = ref(false)
  let pending: { plan: Plan; key: string } | null = null
  let generation = 0; let syncing = false
  async function readback(run: RunReceipt) {
    const ticket = generation
    try { await refreshFacts(run); if (ticket === generation) run.readback = 'confirmed' } catch { if (ticket === generation) run.readback = 'failed' }
  }
  async function submit(planInput: Plan, replay = false) {
    if (submitting.value || (uncertain.value && !replay)) return
    const ticket = generation
    const plan = replay && pending ? pending.plan : { ...planInput, ids: planInput.target === 'all' ? [] : [...new Set(planInput.ids)], kinds: [...new Set(planInput.kinds)] }
    let posted = false
    submitting.value = true; error.value = ''; blockedIDs.value = []
    try {
      validatePlan(plan)
      if (!replay) {
        if (plan.target === 'selected') {
          // Bounded batches; no silent filtering, and failure means admission unknown.
          for (let index = 0; index < plan.ids.length; index += 5) {
            const batch = await Promise.all(plan.ids.slice(index, index + 5).map(async id => {
              const node = nodeDetail(await api.get(`/api/v1/nodes/${encodeURIComponent(id)}`), id)
              return node.probe_eligibility.eligible ? null : id
            }))
            if (ticket !== generation) return
            blockedIDs.value.push(...batch.filter((id): id is string => id !== null))
          }
          if (blockedIDs.value.length) throw new Error('ineligible')
        }
        pending = { plan, key: crypto.randomUUID() }
      }
      if (ticket !== generation || !pending) return
      posted = true
      const result = runState(await api.post('/api/v1/probes/runs', { target: plan.target, config_revision: '', node_logical_ids: plan.target === 'all' ? [] : plan.ids, kinds: plan.kinds, ...(plan.manualSpeed ? { manual_speed: true } : {}) }, { headers: { 'Idempotency-Key': pending.key } }))
      if (ticket !== generation) return
      uncertain.value = false; pending = null
      const run = reactive<RunReceipt>({ id: result.id, state: result.state, ids: plan.ids, target: plan.target, readback: 'waiting' })
      if (!runs.some(item => item.id === run.id)) runs.unshift(run)
      if (terminal(run.state)) await readback(run)
    } catch (cause) {
      if (ticket !== generation) return
      if (posted && (!(cause instanceof ApiError) || cause.status === 0 || cause.status >= 500 || cause.status === 200 || cause.status === 409)) { uncertain.value = true; error.value = 'uncertain' }
      else { pending = null; error.value = cause instanceof Error && ['selection','speedSingle','ineligible'].includes(cause.message) ? cause.message : 'failed' }
    } finally { if (ticket === generation) submitting.value = false }
  }
  async function sync() {
    if (syncing) return
    syncing = true; const ticket = generation
    try {
      await Promise.all(runs.filter(run => !terminal(run.state)).map(async run => {
        try {
          const result = runState(await api.get(`/api/v1/probes/runs/${encodeURIComponent(run.id)}`))
          if (ticket !== generation) return
          if (result.id !== run.id) return invalid()
          run.state = result.state; run.error = undefined
          if (terminal(run.state)) await readback(run)
        } catch { if (ticket === generation) run.error = 'readFailed' }
      }))
    } finally { syncing = false }
  }
  async function cancel(run: RunReceipt) { try { await api.post(`/api/v1/probes/runs/${encodeURIComponent(run.id)}/cancel`); await sync() } catch { run.error = 'cancelUnconfirmed' } }
  function reset() { generation++; runs.splice(0); submitting.value = false; error.value = ''; blockedIDs.value = []; uncertain.value = false; pending = null }
  return { runs, submitting, error, blockedIDs, uncertain, submit, sync, cancel, readback, reset, reconcile: () => pending ? submit(pending.plan, true) : Promise.resolve() }
}
