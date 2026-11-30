// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { api, ApiError } from '../../api/client'
import { setLocale } from '../../locales'
import type { ProbeItem, ProbeRun } from '../probes/probeTypes'
import NodeCompactRow from './NodeCompactRow.vue'
import { normalizeNode } from './nodeView'
import { nodeProbeReportSummary } from './nodeProbeOutcome'
import { useNodes } from './useNodes'

const stamp = '2026-12-01T00:00:00Z'
const run = (state: ProbeRun['state'], id = 'run-a'): ProbeRun => ({ id, state, idempotency_key: id, actor_scope: 'admin', config_revision: '', deadline_at: stamp, created_at: stamp, updated_at: stamp, progress_available: true })
const item = (nodeId: string, changes: Partial<ProbeItem> = {}): ProbeItem => ({ id: `run-a/${nodeId}/baseline`, run_id: 'run-a', node_logical_id: nodeId, kind: 'baseline', state: 'completed', reason: '', observation_reason: 'contract_matched', connection_revision: 1, verdict: 'available', observation_id: `obs-${nodeId}`, created_at: stamp, updated_at: stamp, finished_at: stamp, ...changes })
const record = (id: string) => ({ logical_id: id, display_name: id, protocol: 'ss', active: true, connection_revision: 1, health_status: 'healthy' as const })
const pool = { probing_node_ids: [], queued_node_ids: [] }
function deferred<T>() { let resolve!: (value: T) => void; const promise = new Promise<T>(done => { resolve = done }); return { promise, resolve } }

beforeEach(() => setLocale('en-US'))
afterEach(() => { vi.restoreAllMocks(); setLocale('zh-CN') })

describe('manual probe feedback uses this run and each node item', () => {
  it('keeps a completed node distinct from another node’s execution failure and opens the exact run', async () => {
    const nodes = useNodes()
    nodes.items.value = ['node-a', 'node-b'].map(id => normalizeNode(record(id)))
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'run-a', state: 'queued' })
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/runs/run-a') return run('failed')
      if (path.includes('/items?')) return { total: 2, items: [item('node-a'), item('node-b', { state: 'failed', verdict: null, observation_id: null, observation_reason: '', reason: 'observation_save_failed' })] }
      if (path === '/api/v1/probes/pool') return pool
      if (path.startsWith('/api/v1/nodes/')) return record(path.split('/').at(-1)!)
      throw new Error(`Unexpected ${path}`)
    })
    await nodes.probeNodesBatch(['node-a', 'node-b'])
    await nodes.syncPoolStatus()
    expect(nodeProbeReportSummary(nodes.probeReports.value['node-a']!)).toContain('1/1 observations saved')
    expect(nodeProbeReportSummary(nodes.probeReports.value['node-a']!)).not.toContain('execution errors')
    expect(nodeProbeReportSummary(nodes.probeReports.value['node-b']!)).toContain('1 execution errors')
    const inspect = vi.fn(), host = document.createElement('div')
    const app = createApp({ render: () => h(NodeCompactRow, { node: nodes.items.value[0]!, selected: false, probeState: 'idle', probeRunState: 'failed', probeReport: nodes.probeReports.value['node-a'], onInspectProbe: inspect }) })
    try {
      app.mount(host); await nextTick()
      expect(host.querySelector('[data-testid="node-health-badge"]')?.textContent).toContain('Healthy')
      expect(host.querySelector('[data-testid="node-probe-terminal-state-badge"]')).toBeNull()
      expect(host.textContent).toContain('Entire run: Execution error')
      expect(host.textContent).toContain('1/1 observations saved')
      const button = [...host.querySelectorAll('button')].find(button => button.textContent?.includes('Inspect this probe'))!
      button.click()
      expect(inspect).toHaveBeenCalledWith('run-a')
    } finally { app.unmount() }
  })

  it('reports unavailable connectivity as a saved measurement and explains dependent items that did not execute', async () => {
    const nodes = useNodes()
    nodes.items.value = [normalizeNode(record('node-a'))]
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'run-a', state: 'succeeded' })
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/runs/run-a') return run('succeeded')
      if (path.includes('/items?')) return { total: 2, items: [item('node-a', { verdict: 'error', observation_reason: 'node_connect_failed' }), item('node-a', { id: 'run-a/node-a/geo', kind: 'geo', state: 'skipped', verdict: null, observation_id: null, reason: 'dependency_skipped' })] }
      return record('node-a')
    })
    await nodes.probeNodesBatch(['node-a'])
    const report = nodes.probeReports.value['node-a']!
    expect(report.loaded).toBe(true)
    expect(nodeProbeReportSummary(report)).toContain('1/2 observations saved')
    expect(nodeProbeReportSummary(report)).toContain('1 not executed')
    expect(nodeProbeReportSummary(report)).toContain('Connection or response error')
    expect(nodeProbeReportSummary(report)).not.toContain('execution errors')
  })

  it('preserves named platform restrictions within an available aggregate and marks earlier connection evidence', async () => {
    const host = document.createElement('div')
    const report = { runId: 'run-a', runState: 'succeeded' as const, loaded: true, stale: false, readError: '', items: [item('node-a', { kind: 'ai', platforms: { openai: { verdict: 'available', reason: 'contract_matched' }, claude: { verdict: 'restricted', reason: 'access_restricted' } } })] }
    const app = createApp({ render: () => h(NodeCompactRow, { node: normalizeNode({ ...record('node-a'), connection_revision: 2 }), selected: false, probeState: 'idle', probeReport: report }) })
    try {
      app.mount(host); await nextTick()
      expect(nodeProbeReportSummary(report)).toContain('claude: Restricted')
      expect(host.textContent).toContain('openai: Available')
      expect(host.textContent).toContain('claude: Restricted')
      expect(host.textContent).toContain('Service access restricted')
      expect(host.textContent).toContain('earlier connection revision')
    } finally { app.unmount() }
  })

  it('keeps saved item snapshots explicit when the terminal item refresh fails', async () => {
    const nodes = useNodes()
    nodes.items.value = [normalizeNode(record('node-a'))]
    let terminal = false
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'run-a', state: 'queued' })
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/runs/run-a') return run(terminal ? 'succeeded' : 'running')
      if (path.includes('/items?')) { if (terminal) throw new Error('items offline'); return { total: 1, items: [item('node-a', { state: 'running', verdict: null, observation_id: null })] } }
      if (path === '/api/v1/probes/pool') return pool
      return record('node-a')
    })
    await nodes.probeNodesBatch(['node-a'])
    await nodes.syncPoolStatus()
    terminal = true
    await nodes.syncPoolStatus()
    const report = nodes.probeReports.value['node-a']!
    expect(report.stale).toBe(true)
    expect(report.items[0]?.state).toBe('running')
    expect(nodeProbeReportSummary(report)).toContain('previous item snapshot')
    expect(nodeProbeReportSummary(report)).not.toContain('observations saved')
  })

  it('never lets an old item read replace feedback for a later accepted request', async () => {
    const response = deferred<{ total: number; items: ProbeItem[] }>(), requested = deferred<void>()
    const nodes = useNodes()
    nodes.items.value = [normalizeNode(record('node-a'))]
    vi.spyOn(api, 'post').mockResolvedValueOnce({ run_id: 'run-a', state: 'queued' }).mockResolvedValueOnce({ run_id: 'newer', state: 'queued' })
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/runs/run-a') return run('succeeded')
      if (path.includes('/items?')) { requested.resolve(); return response.promise }
      if (path === '/api/v1/probes/pool') return pool
      return record('node-a')
    })
    await nodes.probeNodesBatch(['node-a'])
    const reading = nodes.syncPoolStatus()
    await requested.promise
    await nodes.probeNodesBatch(['node-a'])
    response.resolve({ total: 1, items: [item('node-a')] })
    await reading
    expect(nodes.probeReports.value['node-a']).toMatchObject({ runId: 'newer', loaded: false, items: [] })
  })

  it('keeps the original run on a foreign-instance conflict without resubmitting or failing the node', async () => {
    const post = vi.spyOn(api, 'post').mockRejectedValue(new ApiError(409, 'execution_owner_unconfirmed', 'Foreign plan', undefined, { run_id: 'accepted-before-restart', state: 'queued', deadline_at: stamp }))
    const nodes = useNodes()
    const result = await nodes.probeNodesBatch(['node-a'])
    expect(result).toMatchObject({ ok: false, runId: 'accepted-before-restart', state: 'queued' })
    const report = nodes.probeReports.value['node-a']!
    expect(report.runId).toBe('accepted-before-restart')
    expect(nodeProbeReportSummary(report)).toContain('another instance may still be executing')
    expect(report.items).toEqual([])
    expect(post).toHaveBeenCalledOnce()
  })

  it('retains an earlier accepted task when a later submission is rejected', async () => {
    const nodes = useNodes()
    nodes.items.value = [normalizeNode(record('node-a'))]
    vi.spyOn(api, 'post').mockResolvedValueOnce({ run_id: 'run-a', state: 'queued' }).mockRejectedValueOnce(new ApiError(422, 'invalid_probe_target', 'Target rejected'))
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/runs/run-a') return run('succeeded')
      if (path.includes('/items?')) return { total: 1, items: [item('node-a')] }
      if (path === '/api/v1/probes/pool') return pool
      return record('node-a')
    })
    await nodes.probeNodesBatch(['node-a'])
    expect((await nodes.probeNodesBatch(['node-a'])).ok).toBe(false)
    expect(nodes.probeReports.value['node-a']?.runId).toBe('run-a')
    await nodes.syncPoolStatus()
    expect(nodeProbeReportSummary(nodes.probeReports.value['node-a']!)).toContain('1/1 observations saved')
    expect(nodes.probeSubmissionErrors.value['node-a']).toContain('Target rejected')
  })

  it('resolves fleet membership for later pages without adopting nodes created after its snapshot', async () => {
    const nodes = useNodes(), groups: number[] = []
    const records = Array.from({ length: 101 }, (_, i) => record(`node-${i}`))
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'run-a', state: 'queued' })
    vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (path === '/api/v1/probes/runs/run-a') return run('succeeded')
      if (path.includes('/items?')) {
        const ids = new URL(path, 'http://fixture').searchParams.getAll('node_logical_id')
        groups.push(ids.length)
        const items = ids.filter(id => id !== 'added-later').map(id => item(id))
        return { items, total: items.length }
      }
      if (path === '/api/v1/probes/pool') return pool
      if (path === '/api/v1/nodes') {
        const index = Number(options?.params?.page)
        return { page: index, page_size: 100, total: 102, items: index === 1 ? records.slice(0, 100) : [records[100]!, record('added-later')] }
      }
      throw new Error(`Unexpected ${path}`)
    })
    await nodes.probeNodesBatch([], undefined, 'all')
    await nodes.load()
    expect(nodes.probeReports.value['node-0']?.runId).toBe('run-a')
    await nodes.loadMore()
    expect(nodes.probeReports.value['node-100']?.runId).toBe('run-a')
    expect(nodes.probeReports.value['added-later']).toBeUndefined()
    expect(groups).toEqual([100, 2])
  })

  it.each(['succeeded', 'failed'] as const)('keeps later-page fleet members synchronized from running to %s', async terminalState => {
    const nodes = useNodes()
    const planned = Array.from({ length: 101 }, (_, index) => record(`node-${index}`))
    const records = [...planned, record('added-later')]
    let state: ProbeRun['state'] = 'running'
    const pollItemsStarted = deferred<void>(), releasePollItems = deferred<void>()
    let blockedPoll = false
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'run-a', state: 'running' })
    vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (path === '/api/v1/probes/runs/run-a') return run(state)
      if (path.includes('/items?')) {
        const ids = new URL(`http://fixture${path}`).searchParams.getAll('node_logical_id')
        if (!blockedPoll && ids.includes('node-0')) {
          blockedPoll = true
          pollItemsStarted.resolve(undefined)
          await releasePollItems.promise
        }
        const items = planned.filter(node => ids.includes(node.logical_id)).map(node => item(node.logical_id,
          state === 'running' ? { state: 'running', verdict: null, observation_id: null, observation_reason: '', finished_at: null }
            : state === 'failed' ? { state: 'failed', verdict: null, observation_id: null, observation_reason: '', reason: 'observation_save_failed' } : {}))
        return { items, total: items.length }
      }
      if (path === '/api/v1/probes/pool') return pool
      if (path === '/api/v1/nodes') {
        const page = Number(options?.params?.page)
        return { page, page_size: 100, total: records.length, items: records.slice((page - 1) * 100, page * 100) }
      }
      if (path.startsWith('/api/v1/nodes/')) return record(path.split('/').at(-1)!)
      throw new Error(`Unexpected ${path}`)
    })
    await nodes.load()
    expect(nodes.items.value).toHaveLength(100)
    await nodes.probeNodesBatch([], ['baseline'], 'all')
    // Discover page 2 while an earlier poll still holds its original page-1
    // membership. Finishing that poll must not discard the new members.
    const polling = nodes.syncPoolStatus()
    await pollItemsStarted.promise
    await nodes.loadMore()
    expect(nodes.probeReports.value['node-100']?.runState).toBe('running')
    expect(nodes.probeReports.value['node-100']?.items[0]?.state).toBe('running')
    expect(nodes.probeStates.value['node-100']).toBe('running')
    expect(nodes.probeReports.value['added-later']).toBeUndefined()
    const host = document.createElement('div')
    const app = createApp({ render: () => h(NodeCompactRow, {
      node: nodes.items.value.find(node => node.logicalId === 'node-100')!, selected: false, probeState: 'idle',
      probeRunState: nodes.probeStates.value['node-100'], probeReport: nodes.probeReports.value['node-100'],
    }) })
    try {
      app.mount(host); await nextTick()
      const probeButton = () => host.querySelector<HTMLButtonElement>('[data-testid="node-card-probe-btn"]')!
      expect(probeButton().disabled).toBe(true)
      expect(host.querySelector('[data-testid="node-run-active"]')).not.toBeNull()
      releasePollItems.resolve(undefined)
      await polling
      state = terminalState
      await nodes.syncPoolStatus()
      await nextTick()
      expect(nodes.probeStates.value['node-0']).toBe(terminalState)
      expect(nodes.probeStates.value['node-100']).toBe(terminalState)
      const report = nodes.probeReports.value['node-100']!
      expect(report.runState).toBe(terminalState)
      expect(report.readRunState).toBe(terminalState)
      expect(report.items[0]?.state).toBe(terminalState === 'succeeded' ? 'completed' : 'failed')
      expect(report.items[0]?.reason).toBe(terminalState === 'failed' ? 'observation_save_failed' : '')
      expect(probeButton().disabled).toBe(false)
      expect(host.querySelector('[data-testid="node-run-active"]')).toBeNull()
      expect(nodes.trackedRunsActive.value).toBe(false)
      expect(nodes.probeReports.value['added-later']).toBeUndefined()
      expect(nodes.probeStates.value['added-later']).toBeUndefined()
    } finally { releasePollItems.resolve(undefined); await polling; app.unmount() }
  })

  it('identifies downstream result save errors without erasing saved observations', () => {
    const report = { runId: 'run-a', runState: 'failed' as const, loaded: true, stale: false, readError: '', items: [item('node-a', { kind: 'ip_risk', result_error: 'risk_result_save_failed' })] }
    expect(nodeProbeReportSummary(report)).toContain('1/1 observations saved')
    expect(nodeProbeReportSummary(report)).toContain('1 downstream result save errors')
  })

  it('rejects inconsistent pages rather than displaying a partial item set as complete', async () => {
    const nodes = useNodes()
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'run-a', state: 'succeeded' })
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/runs/run-a') return run('succeeded')
      if (path.includes('/items?')) return { total: 2, items: [item('node-a')] }
      return record('node-a')
    })
    await nodes.probeNodesBatch(['node-a'])
    expect(nodes.probeReports.value['node-a']?.loaded).toBe(false)
    expect(nodeProbeReportSummary(nodes.probeReports.value['node-a']!)).toContain('completion is unconfirmed')
  })
})
