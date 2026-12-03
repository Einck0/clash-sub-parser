// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { api, ApiError } from '../../api/client'
import { setLocale } from '../../locales'
import { useProbeHistory } from './useProbeHistory'
import { useNodes } from '../nodes/useNodes'
import { normalizeNode } from '../nodes/nodeView'
import ProbeWorkPanel from './ProbeWorkPanel.vue'
import ProbeRunCard from './ProbeRunCard.vue'
import ProbeProgressBar from './ProbeProgressBar.vue'
import NodeProbeHistoryDrawer from '../nodes/NodeProbeHistoryDrawer.vue'
import type { ProbeItem, ProbeObservation, ProbePoolStatus, ProbeRun } from './probeTypes'

const run: ProbeRun = { id: 'run-a', state: 'running', source: 'manual', progress_available: true, target_node_count: 2, kinds: ['baseline'], progress: { total: 2, pending: 0, queued: 1, running: 1, completed: 0, skipped: 0, failed: 0, cancelled: 0, expired: 0 }, idempotency_key: '', actor_scope: '', config_revision: '', created_at: '2026-11-29T00:00:00Z', updated_at: '', deadline_at: '' }
const item: ProbeItem = { id: 'item-a', run_id: run.id, node_logical_id: 'node-a', kind: 'baseline', connection_revision: 1, state: 'completed', reason: '', observation_id: 'exact', created_at: '', updated_at: '' }
const observation: ProbeObservation = { id: 'exact', probe_run_id: run.id, node_logical_id: 'node-a', kind: 'baseline', verdict: 'available', evidence_digest: '', redacted_summary: '', observed_at: '', latency_ms: 10 }
const pool = { probing_node_ids: ['node-a'], queued_node_ids: ['node-b'], active_task_count: 1, queued_task_count: 1, worker_limit: 1, per_run_limit: 1, queue_limit: 10, callback_count: 1, draining_run_ids: ['run-a'], unit: 'node_lifecycle', tasks: [{ item_id: 'run-a/node-a', run_id: 'run-a', node_logical_id: 'node-a', selected_kinds: ['baseline'], state: 'running' }] } as ProbePoolStatus
function deferred<T>() { let resolve!: (value: T) => void; const promise = new Promise<T>(done => { resolve = done }); return { resolve, promise } }
let app: ReturnType<typeof createApp> | undefined
let host: HTMLDivElement | undefined
beforeEach(() => setLocale('en-US'))
afterEach(() => { app?.unmount(); host?.remove(); app = undefined; host = undefined; vi.restoreAllMocks(); setLocale('zh-CN') })

it('does not expand a running plan into running targets and does not clear draining resources on a terminal run', async () => {
  const nodes = useNodes()
  nodes.items.value = ['node-a', 'node-b', 'node-c'].map(logical_id => normalizeNode({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id, display_name: logical_id, protocol: 'ss', active: true, health_status: 'healthy' }))
  vi.spyOn(api, 'post').mockResolvedValue({ run_id: run.id, state: 'running' })
  let terminal = false
  vi.spyOn(api, 'get').mockImplementation(async path => path === '/api/v1/probes/pool' ? pool : path.includes('/probes/runs/') ? { ...run, state: terminal ? 'cancelled' : 'running' } : { probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: path.split('/').at(-1), protocol: 'ss', active: true, health_status: 'healthy' })
  await nodes.probeNodesBatch(['node-a', 'node-b', 'node-c'], ['baseline'])
  expect(nodes.probingNodeIds.value.size).toBe(0)
  await nodes.syncPoolStatus()
  expect([...nodes.probingNodeIds.value]).toEqual(['node-a'])
  expect([...nodes.queuedNodeIds.value]).toEqual(['node-b'])
  expect(nodes.items.value[2]?.probeState).toBe('idle')
  expect(nodes.items.value[0]?.healthStatus).toBe('healthy')
  terminal = true
  await nodes.syncPoolStatus()
  expect(nodes.probeStates.value['node-a']).toBe('cancelled')
  expect(nodes.probingNodeIds.value.has('node-a')).toBe(true)
  expect(nodes.poolSnapshot.value?.draining_run_ids).toEqual(['run-a'])
})

it('retains a failed same-query node snapshot but never labels old rows as a new query', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async path => path === '/api/v1/probes/pool'
    ? { probing_node_ids: [], queued_node_ids: [] }
    : { items: [{ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'node-a', protocol: 'ss', active: true }], page: 1, total: 1 })
  const nodes = useNodes()
  await nodes.load()
  const synced = nodes.lastSyncedAt.value
  get.mockRejectedValue(new Error('offline'))
  await nodes.load()
  expect(nodes.items.value).toHaveLength(1)
  expect(nodes.lastSyncedAt.value).toBe(synced)
  nodes.searchQuery.value = 'new query'
  await nodes.load()
  expect(nodes.items.value).toEqual([])
  expect(nodes.lastSyncedAt.value).toBe('')
  expect(nodes.failureMode.value).toBe('initial')
})

it('opens a batch run by ID, loads its items, and resolves the exact observation tuple in one read', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async (path) => {
    if (path.endsWith('/items')) return { items: [item], total: 1 }
    if (path.endsWith('/observations/exact')) return observation
    return run
  })
  const history = useProbeHistory()
  await history.openRun(run.id)
  expect(history.items.items[0]?.id).toBe(item.id)
  expect(history.observations.items).toEqual([])
  await history.inspectItem(item)
  expect(history.exactObservation.value?.id).toBe('exact')
  expect(get).toHaveBeenCalledWith('/api/v1/probes/runs/run-a/observations/exact')
  expect(get.mock.calls.filter(([path]) => path.includes('/observations/'))).toHaveLength(1)
})

it('never substitutes latest evidence when the linked observation was retained out', async () => {
  vi.spyOn(api, 'get').mockRejectedValue(new ApiError(404, 'not_found', 'gone'))
  const history = useProbeHistory()
  await history.inspectItem(item)
  expect(history.exactObservation.value).toBeNull()
  expect(history.exactError.value).toContain('No latest result was substituted')
})

it('rejects a mismatched exact tuple and discards evidence that arrives after closing', async () => {
  const get = vi.spyOn(api, 'get').mockResolvedValue({ ...observation, id: 'other' })
  const history = useProbeHistory()
  await history.inspectItem(item)
  expect(history.exactObservation.value).toBeNull()
  expect(history.exactError.value).toContain('does not match')
  const slow = deferred<any>()
  get.mockReturnValueOnce(slow.promise)
  const reading = history.inspectItem(item)
  history.closeObservation()
  slow.resolve(observation)
  await reading
  expect(history.exactObservation.value).toBeNull()
})

it('coalesces the same history page but keeps A-B-A ownership and discards closed inspection responses', async () => {
  const a = deferred<any>(), b = deferred<any>(), newA = deferred<any>()
  const get = vi.spyOn(api, 'get').mockReturnValueOnce(a.promise).mockReturnValueOnce(b.promise).mockReturnValueOnce(newA.promise)
  const history = useProbeHistory()
  const first = history.loadRuns(1)
  expect(history.loadRuns(1)).toBe(first)
  const second = history.loadRuns(2)
  const latest = history.loadRuns(1)
  expect(get).toHaveBeenCalledTimes(3)
  newA.resolve({ items: [{ ...run, id: 'new' }], total: 50 }); await latest
  a.resolve({ items: [{ ...run, id: 'old' }], total: 50 }); b.resolve({ items: [], total: 50 })
  await Promise.all([first, second])
  expect(history.runs.items[0]?.id).toBe('new')
  const slow = deferred<any>()
  get.mockReturnValueOnce(slow.promise)
  const opening = history.openRun(run.id)
  history.stop()
  slow.resolve(run); await opening
  expect(history.evidenceOpen.value).toBe(false)
})

it.each(['runs', 'batches'] as const)('polling preserves deferred %s page-two navigation and coalesces its read', async kind => {
  const secondPage = deferred<any>()
  const endpoint = `/api/v1/probes/${kind}`
  const get = vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
    if (path === endpoint && options?.params?.page === 2) return secondPage.promise
    return { items: [], total: 50 }
  })
  const history = useProbeHistory()
  const load = kind === 'runs' ? history.loadRuns : history.loadBatches
  const state = kind === 'runs' ? history.runs : history.batches
  await load(1)
  const navigation = load(2)
  expect(state.page).toBe(1)
  expect(state.requestedPage).toBe(2)
  const poll = history.refreshHistory()
  expect(get.mock.calls.filter(([path]) => path === endpoint).map(([, options]) => options?.params?.page)).toEqual([1, 2])
  secondPage.resolve({ items: [], total: 50 })
  await Promise.all([navigation, poll])
  expect(state.page).toBe(2)
  expect(state.requestedPage).toBe(2)
  expect(state.loading).toBe(false)
})

it('records item-page intent before metadata and prevents a poll from restoring the committed page', async () => {
  const metadata = deferred<any>()
  const secondPage = deferred<any>()
  const get = vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
    if (path.endsWith('/items')) return options?.params?.page === 2
      ? secondPage.promise : { items: [item], total: 50 }
    return metadata.promise
  })
  const history = useProbeHistory()
  await history.inspectRun(run)
  const navigation = history.refreshInspection(2)
  expect(history.items.page).toBe(1)
  expect(history.items.requestedPage).toBe(2)
  expect(history.items.items[0]?.id).toBe(item.id)
  const poll = history.refreshInspection()
  expect(get.mock.calls.filter(([path]) => path === '/api/v1/probes/runs/run-a')).toHaveLength(1)
  metadata.resolve(run)
  await flush()
  expect(get.mock.calls.filter(([path]) => path.endsWith('/items')).map(([, options]) => options?.params?.page)).toEqual([1, 2])
  secondPage.resolve({ items: [{ ...item, id: 'page-two' }], total: 50 })
  await Promise.all([navigation, poll])
  expect(history.items.page).toBe(2)
  expect(history.items.requestedPage).toBe(2)
  expect(history.items.items[0]?.id).toBe('page-two')
})

it('retains the successful page after navigation failure and polls the failed intent for recovery', async () => {
  const get = vi.spyOn(api, 'get').mockResolvedValue({ items: [run], total: 50 })
  const history = useProbeHistory()
  await history.loadRuns(1)
  get.mockRejectedValueOnce(new Error('page two unavailable'))
  await history.loadRuns(2)
  expect(history.runs.page).toBe(1)
  expect(history.runs.requestedPage).toBe(2)
  expect(history.runs.items[0]?.id).toBe(run.id)
  expect(history.runs.stale).toBe(true)
  get.mockResolvedValue({ items: [], total: 50 })
  await history.refreshHistory()
  expect(get).toHaveBeenCalledWith('/api/v1/probes/runs', { params: { page: 2, page_size: 25 } })
  expect(history.runs.page).toBe(2)
  expect(history.runs.error).toBe('')
})

it('keeps cancellation authoritative when an older run inspection finishes later', async () => {
  const slow = deferred<any>()
  const get = vi.spyOn(api, 'get').mockResolvedValueOnce({ items: [item], total: 1 })
  const history = useProbeHistory()
  await history.inspectRun(run)
  get.mockReturnValueOnce(slow.promise)
  const reading = history.refreshInspection()
  vi.spyOn(api, 'post').mockResolvedValue({ run_id: run.id, state: 'cancelled' })
  await history.cancelRun(run.id)
  slow.resolve(run)
  await reading
  expect(history.inspectingRun.value?.state).toBe('cancelled')
})

it('keeps technical work and scheduling folded while exposing node progress and accepted cancellation', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({ no_due_tasks: true })
  const refreshed = vi.fn()
  const history = vi.fn()
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeWorkPanel, { pool, runs: [run], onRefresh: refreshed, onHistory: history }) }); app.mount(host); await nextTick()
  expect(host.textContent).toContain('Nodes being probed')
  expect(host.textContent).toContain('Nodes waiting')
  expect(host.textContent).toContain('Stopping probes')
  expect(host.textContent).toContain('Stop accepted; remaining operations are finishing')
  const diagnostics = host.querySelector<HTMLDetailsElement>('[data-testid="probe-work-diagnostics"]')!
  const items = host.querySelector<HTMLDetailsElement>('[data-testid="probe-work-items-diagnostics"]')!
  expect(diagnostics.open).toBe(false)
  expect(items.open).toBe(false)
  const trigger = [...host.querySelectorAll('button')].find(button => button.textContent?.includes('Check due work'))!
  expect(trigger.closest('details')).toBe(diagnostics)
  expect(diagnostics.textContent).toContain('Running nodes / node slots')
  expect(diagnostics.textContent).toContain('Queued node plans / capacity')
  const inspect = [...host.querySelectorAll('button')].find(button => button.textContent?.includes('Results or stop'))!
  inspect.click()
  expect(history).toHaveBeenCalledWith(run.id)
  diagnostics.open = true
  trigger.click(); await flush()
  expect(post).toHaveBeenCalledOnce()
  expect(post).toHaveBeenCalledWith('/api/v1/probes/schedule/trigger')
  expect(host.textContent).toContain('No tasks are due; no full-inventory probe was performed')
  expect(refreshed).toHaveBeenCalledOnce()
})

const idlePool: ProbePoolStatus = {
  ...pool, observed_at: '2026-12-02T00:00:00Z', probing_node_ids: [], queued_node_ids: [],
  active_task_count: 0, queued_task_count: 0, callback_count: 0, tasks: [], draining_run_ids: [],
}
type WorkProps = { pool: ProbePoolStatus | null; runs?: ProbeRun[]; busy?: boolean; pending?: boolean; error?: string; syncedAt?: string }

it.each(['en-US', 'zh-CN'] as const)('compacts confirmed idle work in %s but keeps details, refresh and history reachable', async locale => {
  setLocale(locale)
  const refreshed = vi.fn(), history = vi.fn(), post = vi.spyOn(api, 'post')
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeWorkPanel, { pool: idlePool, onRefresh: refreshed, onHistory: history }) })
  app.mount(host); await nextTick()
  const details = host.querySelector<HTMLElement>('[data-testid="probe-work-details"]')!
  const toggle = host.querySelector<HTMLButtonElement>('[data-testid="probe-idle-details-toggle"]')!
  expect(details.style.display).toBe('none')
  expect(toggle.getAttribute('aria-expanded')).toBe('false')
  expect(host.querySelector('h2')?.textContent).toContain(locale === 'en-US' ? 'Probes idle' : '检测空闲')
  toggle.click(); await nextTick()
  expect(details.style.display).not.toBe('none')
  expect(toggle.getAttribute('aria-expanded')).toBe('true')
  expect(details.textContent).toContain(locale === 'en-US' ? 'Nodes being probed' : '正在检测的节点')
  toggle.click(); await nextTick()
  const buttons = [...host.querySelectorAll('button')]
  buttons.find(button => button.textContent?.includes(locale === 'en-US' ? 'Refresh progress' : '刷新进度'))!.click()
  buttons.find(button => button.textContent?.includes(locale === 'en-US' ? 'History or stop' : '记录或停止'))!.click()
  expect(refreshed).toHaveBeenCalledOnce()
  expect(history).toHaveBeenCalledOnce()
  expect(post).not.toHaveBeenCalled()
})

const visibleWorkCases: Array<{ name: string; props: WorkProps; text: string }> = [
  { name: 'missing pool', props: { pool: null }, text: 'Probe progress is unavailable' },
  { name: 'unconfirmed snapshot', props: { pool: { ...idlePool, observed_at: undefined } }, text: 'Not synchronized yet' },
  { name: 'unknown task count', props: { pool: { ...idlePool, callback_count: undefined } }, text: 'Current probe work' },
  { name: 'refresh in flight', props: { pool: idlePool, busy: true }, text: 'Reading again' },
  { name: 'failed refresh with retained snapshot', props: { pool: idlePool, error: 'offline' }, text: 'offline' },
  { name: 'submitted work not yet in pool', props: { pool: idlePool, pending: true }, text: 'being submitted, prepared or its results confirmed' },
  { name: 'queued preparation with zero pool nodes', props: { pool: idlePool, runs: [{ ...run, state: 'queued', progress_available: false, progress: null }] }, text: 'Preparing checks' },
  { name: 'running ledger with zero pool nodes', props: { pool: idlePool, runs: [run] }, text: '0 / 2 checks processed' },
  { name: 'known run with unavailable pool', props: { pool: null, runs: [run] }, text: '0 / 2 checks processed' },
  { name: 'completed manual result', props: { pool: idlePool, runs: [{ ...run, state: 'succeeded' }] }, text: 'Results or stop' },
  { name: 'stopping with zero pool nodes', props: { pool: { ...idlePool, draining_run_ids: [run.id] } }, text: 'Stop accepted' },
  { name: 'accepted callbacks with zero pool nodes', props: { pool: { ...idlePool, callback_count: 1 } }, text: 'Accepted checks remain' },
  { name: 'running tasks with zero pool nodes', props: { pool: { ...idlePool, active_task_count: 1 } }, text: 'Accepted checks remain' },
  { name: 'queued tasks with zero pool nodes', props: { pool: { ...idlePool, queued_task_count: 1 } }, text: 'Accepted checks remain' },
  { name: 'task list with zero counters', props: { pool: { ...idlePool, tasks: pool.tasks } }, text: 'Accepted checks remain' },
  { name: 'pending batch', props: { pool: { ...idlePool, batch_state: 'pending' } }, text: 'Current probe work' },
  { name: 'closed pool', props: { pool: { ...idlePool, closed: true } }, text: 'not accepting requests' },
  { name: 'active node', props: { pool: { ...idlePool, probing_node_ids: ['node-a'] } }, text: 'Nodes being probed' },
  { name: 'waiting node', props: { pool: { ...idlePool, queued_node_ids: ['node-a'] } }, text: 'Nodes waiting' },
]
it.each(visibleWorkCases)('does not hide $name behind idle details', async ({ props, text }) => {
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeWorkPanel, props) }); app.mount(host); await nextTick()
  const details = host.querySelector<HTMLElement>('[data-testid="probe-work-details"]')!
  expect(details.style.display).not.toBe('none')
  expect(host.textContent).toContain(text)
  expect(host.querySelector('[data-testid="probe-idle-details-toggle"]')).toBeNull()
  const history = [...host.querySelectorAll('button')].find(button => button.textContent?.includes('History or stop'))!
  expect(history.disabled).toBe(false)
  if (props.runs?.length) {
    const summaries = host.querySelector('[data-testid="current-run-summaries"]')!
    expect(summaries.textContent).toContain('Manual probe')
    expect([...summaries.querySelectorAll('button')].some(button => button.textContent?.includes('Results or stop'))).toBe(true)
  }
  const nodeCounts = [...details.querySelectorAll('dl:first-of-type > div > dd')].slice(0, 2).map(value => value.textContent?.trim())
  if (props.pool?.probing_node_ids.length) expect(nodeCounts).toEqual(['1', '0'])
  if (props.pool?.queued_node_ids.length) expect(nodeCounts).toEqual(['0', '1'])
})

it('reveals work arriving after an idle snapshot without needing to expand details', async () => {
  const state = ref<WorkProps>({ pool: idlePool })
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeWorkPanel, state.value) }); app.mount(host); await nextTick()
  const details = host.querySelector<HTMLElement>('[data-testid="probe-work-details"]')!
  expect(details.style.display).toBe('none')
  state.value = { pool: idlePool, runs: [{ ...run, state: 'queued', progress_available: false }] }
  await nextTick()
  expect(details.style.display).not.toBe('none')
  expect(details.textContent).toContain('Preparing checks')
})

it.each([false, true])('keeps explicit due-check feedback visible after returning to an idle pool (failure=%s)', async failed => {
  const post = vi.spyOn(api, 'post')
  if (failed) post.mockRejectedValue(new Error('offline'))
  else post.mockResolvedValue({ no_due_tasks: true })
  const state = ref<WorkProps>({ pool: idlePool })
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeWorkPanel, state.value) }); app.mount(host); await nextTick()
  host.querySelector<HTMLButtonElement>('[data-testid="probe-idle-details-toggle"]')!.click(); await nextTick()
  host.querySelector<HTMLDetailsElement>('[data-testid="probe-work-diagnostics"]')!.open = true
  const trigger = [...host.querySelectorAll('button')].find(button => button.textContent?.includes('Check due work'))!
  trigger.click(); await flush()
  state.value = { pool: { ...idlePool, observed_at: '2026-12-02T00:01:00Z' } }; await nextTick()
  const details = host.querySelector<HTMLElement>('[data-testid="probe-work-details"]')!
  expect(details.style.display).not.toBe('none')
  expect(details.textContent).toContain(failed ? 'Request unconfirmed; it will not be automatically repeated' : 'No tasks are due; no full-inventory probe was performed')
  expect(host.querySelector('[data-testid="probe-idle-details-toggle"]')).toBeNull()
  expect(post).toHaveBeenCalledOnce()
})

it('does not present missing progress as an idle or zero-work pool', async () => {
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeWorkPanel, { pool: null }) }); app.mount(host); await nextTick()
  expect(host.textContent).toContain('Probe progress is unavailable')
  expect(host.textContent).not.toContain('No nodes are probing or waiting')
  expect(host.querySelector('dl')).toBeNull()
})

it('reports an unconfirmed due-check request without automatically repeating it', async () => {
  const post = vi.spyOn(api, 'post').mockRejectedValue(new Error('offline'))
  const refreshed = vi.fn()
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeWorkPanel, { pool, onRefresh: refreshed }) }); app.mount(host); await nextTick()
  host.querySelector<HTMLDetailsElement>('[data-testid="probe-work-diagnostics"]')!.open = true
  const trigger = [...host.querySelectorAll('button')].find(button => button.textContent?.includes('Check due work'))!
  trigger.click(); await flush()
  expect(host.textContent).toContain('Request unconfirmed; it will not be automatically repeated')
  expect(post).toHaveBeenCalledOnce()
  expect(refreshed).not.toHaveBeenCalled()
  expect(trigger.disabled).toBe(false)
})

async function flush() { for (let i = 0; i < 8; i++) { await Promise.resolve(); await nextTick() } }

it.each([
  ['en-US', 'Batches', 'Inspect exact observation', 'observation_save_failed'],
  ['zh-CN', '巡检批次', '查看该项精确观测', 'observation_save_failed'],
  ['en-US', 'Batches', 'Inspect exact observation', 'risk_result_save_failed'],
  ['zh-CN', '巡检批次', '查看该项精确观测', 'risk_result_save_failed'],
] as const)('wires batch → run → item → exact evidence in the actual %s drawer for %s', async (locale, tabText, evidenceText, failureReason) => {
  setLocale(locale)
  const riskSaveError = failureReason === 'risk_result_save_failed'
  const affected: ProbeItem = riskSaveError
    ? { ...item, id: 'item-risk', kind: 'ip_risk', observation_id: 'risk-exact', verdict: 'available', result_error: failureReason }
    : { ...item, id: 'item-geo', kind: 'geo', state: 'failed', observation_id: null, verdict: null, reason: failureReason }
  const failedRun: ProbeRun = {
    ...run, state: 'failed', failure_reason: failureReason, target_node_count: 1, kinds: ['baseline', affected.kind],
    progress: { total: 2, pending: 0, queued: 0, running: 0, completed: riskSaveError ? 2 : 1, failed: riskSaveError ? 0 : 1, skipped: 0, cancelled: 0, expired: 0 },
  }
  const available: ProbeObservation = { ...observation, observed_at: '2026-11-30T18:00:00Z', redacted_summary: 'profile=baseline version=v1 verdict=available reason=contract_matched status=204 latency_ms=10' }
  const get = vi.spyOn(api, 'get').mockImplementation(async path => {
    if (path === '/api/v1/probes/runs') return { items: [failedRun], total: 1 }
    if (path.endsWith('/batches')) return { items: [{ id: 'batch-a', state: 'running', window_at: run.created_at, run_ids: [run.id], counts: { total_nodes: 2, dispatched_runs: 1, completed_runs: 0, skipped_nodes: 0 } }], total: 1 }
    if (path.endsWith('/items')) return { items: [item, affected], total: 2 }
    if (path.endsWith('/observations/exact')) return available
    return failedRun
  })
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(NodeProbeHistoryDrawer, { modelValue: true }) }); app.mount(host); await flush()
  const tab = document.querySelector<HTMLButtonElement>('[data-testid="history-tab-batches"]')!
  expect(tab.textContent).toContain(tabText)
  tab.click(); await flush()
  const batch = document.querySelector('[data-testid="probe-batch-item"]')!
  ;[...batch.querySelectorAll('button')].find(button => button.textContent?.trim() === (locale === 'en-US' ? 'Run 1' : '运行 1'))!.click()
  await flush()
  const rows = document.querySelectorAll('[data-testid="probe-item-row"]')
  expect(rows).toHaveLength(2)
  const row = rows[0]!
  expect(row.textContent).toContain(locale === 'en-US' ? 'Observation saved' : '观测已保存')
  expect(rows[1]?.textContent).toContain(riskSaveError
    ? locale === 'en-US' ? 'Observation saved, but the risk summary could not be saved' : '观测已保存，但风险汇总保存失败'
    : locale === 'en-US' ? 'this item has no saved result' : '本项结果未保存')
  ;[...row.querySelectorAll('button')].find(button => button.textContent?.includes(evidenceText))!.click()
  await flush()
  const exact = document.querySelector('[data-testid="observation-card"]')!
  expect(exact).not.toBeNull()
  expect(exact.textContent).toContain(locale === 'en-US' ? 'Available' : '可用')
  expect(exact.textContent).toContain('HTTP 204')
  expect(exact.textContent).toContain(new Date(available.observed_at).toLocaleString())
  expect(document.querySelector('[data-testid="evidence-run-state-badge"]')?.textContent).toContain(locale === 'en-US' ? 'Entire run: Failed' : '整次任务: 已失败')
  const runReason = document.querySelector('[data-testid="evidence-run-failure-reason"]')?.textContent
  expect(runReason).toContain(riskSaveError
    ? locale === 'en-US' ? 'A risk summary in this run could not be saved' : '本次任务中有风险汇总保存失败'
    : locale === 'en-US' ? 'An observation in this run could not be saved' : '本次任务中有检测观测保存失败')
  if (riskSaveError) expect(runReason).toContain(locale === 'en-US' ? 'its source observation remains saved' : '其来源观测已保存')
  expect(runReason).not.toMatch(/本项结果未保存|this item has no saved result/i)
  expect(get).toHaveBeenCalledWith('/api/v1/probes/runs/run-a/observations/exact')
  expect(document.body.textContent).not.toContain('node-a')
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }))
  await flush()
  expect(document.querySelector('[data-testid="observation-card"]')).toBeNull()
  expect(document.querySelector('[data-testid="probe-item-row"]')).not.toBeNull()
})

it.each([false, true])('keeps the run inspect action focusable by default (progress available: %s)', async progressAvailable => {
  const inspect = vi.fn()
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeRunCard, { run: { ...run, progress_available: progressAvailable }, onInspect: inspect }) }); app.mount(host); await nextTick()
  if (progressAvailable) expect(host.querySelector('[data-testid="run-progress"]')).not.toBeNull()
  else expect(host.textContent).toContain('total not yet available')
  const button = host.querySelector<HTMLButtonElement>('[data-testid="inspect-run-btn"]')!
  expect(button).not.toBeNull()
  expect(button.tagName).toBe('BUTTON')
  expect(button.disabled).toBe(false)
  button.focus(); button.click()
  expect(document.activeElement).toBe(button)
  expect(inspect).toHaveBeenCalledOnce()
  expect(inspect).toHaveBeenCalledWith(expect.objectContaining({ id: run.id }))
})

it('suppresses recursive inspection only when explicitly disabled inside an inspection', async () => {
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeRunCard, { run, inspectable: false }) }); app.mount(host); await nextTick()
  expect(host.querySelector('[data-testid="inspect-run-btn"]')).toBeNull()
  expect(host.querySelector('[data-testid="cancel-run-btn"]')).not.toBeNull()
})

it.each([
  ['zh-CN', 'observation_save_failed', '本次任务中有检测观测保存失败'],
  ['en-US', 'observation_save_failed', 'An observation in this run could not be saved'],
  ['zh-CN', 'risk_result_save_failed', '本次任务中有风险汇总保存失败，其来源观测已保存'],
  ['en-US', 'risk_result_save_failed', 'A risk summary in this run could not be saved; its source observation remains saved'],
  ['zh-CN', 'credentials_unavailable', '本次任务遇到探针凭据或必要连接参数缺失'],
  ['en-US', 'credentials_unavailable', 'This run encountered missing probe credentials or connection parameters'],
] as const)('keeps %s run-card diagnostics aggregate for %s', async (locale, failureReason, expected) => {
  setLocale(locale)
  const riskSaveError = failureReason === 'risk_result_save_failed'
  const failedRun: ProbeRun = {
    ...run, state: 'failed', failure_reason: failureReason,
    progress: { total: 2, pending: 0, queued: 0, running: 0, completed: riskSaveError ? 2 : 1, failed: riskSaveError ? 0 : 1, skipped: 0, cancelled: 0, expired: 0 },
  }
  const inspect = vi.fn()
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeRunCard, { run: failedRun, onInspect: inspect }) }); app.mount(host); await nextTick()
  expect(host.textContent).toContain(locale === 'zh-CN' ? '任务执行异常' : 'Run execution error')
  expect(host.textContent).toContain(expected)
  expect(host.textContent).toContain(locale === 'zh-CN' ? `已检测 ${riskSaveError ? 2 : 1}` : `Checked ${riskSaveError ? 2 : 1}`)
  expect(host.textContent).not.toMatch(/本项结果未保存|this item has no saved result|未执行出站|no outbound|没有新观测|no new observation/i)
  host.querySelector<HTMLButtonElement>('[data-testid="inspect-run-btn"]')!.click()
  expect(inspect).toHaveBeenCalledWith(failedRun)
})

it.each(['zh-CN', 'en-US'] as const)('leaves a legacy run failure unassigned to individual nodes in %s', async locale => {
  setLocale(locale)
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeRunCard, { run: { ...run, state: 'failed', failure_reason: undefined, progress_available: false } }) })
  app.mount(host); await nextTick()
  expect(host.textContent).toContain(locale === 'zh-CN' ? '旧记录未提供具体原因' : 'This record has no specific reason')
  expect(host.textContent).toContain(locale === 'zh-CN' ? '不能据此判定每个节点失败' : 'the run state cannot determine every node’s result')
})

it.each(['zh-CN', 'en-US'] as const)('shows an active run ownership note and preserves the inspect action in %s', async locale => {
  setLocale(locale)
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeRunCard, { run: { ...run, execution_note: 'execution_owner_unconfirmed' } }) })
  app.mount(host); await nextTick()
  expect(host.textContent).toContain(locale === 'zh-CN' ? '其他实例可能仍在执行' : 'another instance may still be executing')
  expect(host.textContent).toContain(locale === 'zh-CN' ? '截止时间' : 'Deadline')
  expect(host.querySelector('[data-testid="inspect-run-btn"]')).not.toBeNull()
})

it('updates real terminal-item progress per run, preserves outcomes when stale, and opens the matching result', async () => {
  const mixed: ProbeRun = {
    ...run, kinds: ['baseline', 'geo', 'ai', 'streaming'], target_node_count: 2,
    progress: { total: 8, pending: 1, queued: 1, running: 1, completed: 1, skipped: 1, failed: 1, cancelled: 1, expired: 1 },
  }
  const state = ref<WorkProps>({ pool, runs: [mixed, { ...run, id: 'run-b', progress_available: false }], syncedAt: '2026-12-02T00:00:00Z' })
  const history = vi.fn()
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeWorkPanel, { ...state.value, onHistory: history }) })
  app.mount(host); await nextTick()
  const rows = () => host!.querySelectorAll('[data-testid="current-run-summaries"] > li')
  const bar = () => rows()[0]!.querySelector<HTMLProgressElement>('progress')!
  expect(bar().value).toBe(5)
  expect(bar().max).toBe(8)
  expect(bar().getAttribute('aria-valuetext')).toBe('5 / 8 checks processed')
  expect(rows()[0]!.textContent).toContain('Connectivity')
  for (const label of ['Checked 1', 'Skipped 1', 'Failed 1', 'Cancelled 1', 'Expired 1']) expect(rows()[0]!.textContent).toContain(label)
  expect(rows()[1]!.getAttribute('data-run-id')).toBe('run-b')
  expect(rows()[1]!.querySelector('progress')?.hasAttribute('value')).toBe(false)
  rows()[1]!.querySelector<HTMLButtonElement>('button')!.click()
  expect(history).toHaveBeenLastCalledWith('run-b')
  state.value = { ...state.value, error: 'offline' }; await nextTick()
  expect(bar().value).toBe(5)
  expect(bar().getAttribute('aria-valuetext')).toContain('Last reading:')
  expect(rows()[0]!.querySelector('[data-testid="probe-progress-stale"]')).not.toBeNull()
  state.value = { pool: idlePool, runs: [{ ...mixed, state: 'cancelled', progress: { ...mixed.progress!, pending: 0, queued: 0, running: 0, cancelled: 4 } }] }
  await nextTick()
  expect(bar().value).toBe(8)
  expect(rows()[0]!.textContent).toContain('8 / 8 checks processed')
  expect(rows()[0]!.textContent).toContain('Cancelled 4')
  expect(rows()[0]!.querySelector('[data-testid="probe-progress-stale"]')).toBeNull()
})

it.each([
  { name: 'unprepared', progress: null, available: false, text: 'Preparing checks; total not yet available', indeterminate: true },
  { name: 'empty plan', progress: { total: 0, pending: 0, queued: 0, running: 0, completed: 0, skipped: 0, failed: 0, cancelled: 0, expired: 0 }, available: true, text: 'No checks planned', indeterminate: false },
  { name: 'inconsistent counts', progress: { total: 1, pending: 0, queued: 0, running: 0, completed: 2, skipped: 0, failed: 0, cancelled: 0, expired: 0 }, available: true, text: 'Preparing checks; total not yet available', indeterminate: true },
])('does not fabricate a percentage for $name', async ({ progress, available, text, indeterminate }) => {
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeProgressBar, { run: { ...run, progress_available: available, progress } }) })
  app.mount(host); await nextTick()
  expect(host.textContent).toContain(text)
  expect(host.textContent).not.toContain('%')
  if (indeterminate) expect(host.querySelector('progress')?.hasAttribute('value')).toBe(false)
  else expect(host.querySelector('progress')).toBeNull()
})

it.each([false, true])('labels retained history progress when the run read is stale (%s)', async stale => {
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeRunCard, { run, stale }) }); app.mount(host); await nextTick()
  expect(host.querySelector('[data-testid="probe-progress-stale"]') !== null).toBe(stale)
  expect(host.querySelector<HTMLProgressElement>('progress')?.value).toBe(0)
  expect(host.querySelector<HTMLProgressElement>('progress')?.max).toBe(2)
})

it('keeps an externally discovered run through pool completion and rereads active work on reopen', async () => {
  const finished: ProbeRun = { ...run, state: 'failed', progress: { total: 2, pending: 0, queued: 0, running: 0, completed: 1, skipped: 0, failed: 1, cancelled: 0, expired: 0 } }
  let terminal = false
  const get = vi.spyOn(api, 'get').mockImplementation(async path => {
    if (path === '/api/v1/probes/pool') return terminal ? idlePool : pool
    if (path === '/api/v1/probes/runs/run-a') return terminal ? finished : run
    throw new Error(`Unexpected ${path}`)
  })
  const nodes = useNodes()
  await nodes.syncPoolStatus()
  expect(nodes.currentWorkRuns.value[0]?.progress?.running).toBe(1)
  terminal = true
  await nodes.syncPoolStatus()
  expect(nodes.currentWorkRuns.value[0]).toEqual(finished)
  await nodes.syncPoolStatus()
  expect(nodes.currentWorkRuns.value[0]?.progress?.failed).toBe(1)
  const reads = get.mock.calls.filter(([path]) => path === '/api/v1/probes/runs/run-a')
  expect(reads).toHaveLength(2)
  terminal = false
  const reopened = useNodes()
  await reopened.syncPoolStatus()
  expect(reopened.currentWorkRuns.value[0]?.state).toBe('running')
  expect(get.mock.calls.filter(([path]) => path === '/api/v1/probes/runs/run-a')).toHaveLength(3)
})
