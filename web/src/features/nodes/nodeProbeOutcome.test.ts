// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { api, ApiError } from '../../api/client'
import { setLocale } from '../../locales'
import type { ProbeItem, ProbeRun } from '../probes/probeTypes'
import NodeCompactRow from './NodeCompactRow.vue'
import NodeProbeOutcome from './NodeProbeOutcome.vue'
import { normalizeNode } from './nodeView'
import { nodeProbeReportSummary, type NodeProbeReport } from './nodeProbeOutcome'
import { useNodes } from './useNodes'

const stamp = '2026-12-01T00:00:00Z'
const run = (state: ProbeRun['state'], id = 'run-a'): ProbeRun => ({ id, state, idempotency_key: id, actor_scope: 'admin', config_revision: '', deadline_at: stamp, created_at: stamp, updated_at: stamp, progress_available: true })
const item = (nodeId: string, changes: Partial<ProbeItem> = {}): ProbeItem => ({ id: `run-a/${nodeId}/baseline`, run_id: 'run-a', node_logical_id: nodeId, kind: 'baseline', state: 'completed', reason: '', observation_reason: 'contract_matched', connection_revision: 1, verdict: 'available', observation_id: `obs-${nodeId}`, created_at: stamp, updated_at: stamp, finished_at: stamp, ...changes })
const record = (id: string) => ({ probe_eligibility: { eligible: true, reason: 'eligible' as const }, logical_id: id, display_name: id, protocol: 'ss', active: true, connection_revision: 1, health_status: 'healthy' as const })
const pool = { probing_node_ids: [], queued_node_ids: [] }
function deferred<T>() { let resolve!: (value: T) => void; const promise = new Promise<T>(done => { resolve = done }); return { promise, resolve } }

beforeEach(() => setLocale('en-US'))
afterEach(() => { vi.restoreAllMocks(); setLocale('zh-CN') })

describe('manual probe feedback uses this run and each node item', () => {
  describe.each([
    ['zh-CN', '本次检测没有此节点的结果；当前显示的健康与能力不代表本次检测结果。请查看本次检测详情。', '健康', '查看本次检测'],
    ['en-US', 'This check has no results for this node. Displayed health and capabilities are not results of this check; view its details.', 'Healthy', 'Inspect this probe'],
  ] as const)('missing-node-result recovery in %s', (locale, message, healthLabel, inspectLabel) => {
    it.each(['succeeded', 'failed'] as const)('keeps valid baseline results separate from a %s check and opens that exact check', async runState => {
      setLocale(locale)
      const node = normalizeNode({
        ...record('node-a'), latency_ms: 42,
        capabilities: { baseline: { verdict: 'available', latency_ms: 42, observed_at: stamp } },
      })
      const report: NodeProbeReport = { runId: 'run-without-node', runState, items: [], loaded: true, stale: false, readError: '' }
      expect(nodeProbeReportSummary(report)).toBe(message)
      expect(message).not.toMatch(/可查询执行项|历史观测|queryable items|earlier observations|revision|generation/i)
      const inspect = vi.fn(), host = document.createElement('div')
      const app = createApp({ render: () => h(NodeCompactRow, {
        node, selected: false, probeState: 'idle', probeRunState: runState, probeReport: report, onInspectProbe: inspect,
      }) })
      try {
        app.mount(host); await nextTick()
        expect(host.querySelector('[data-testid="node-probe-outcome"] [role="status"]')?.textContent).toBe(message)
        expect(host.querySelector('[data-testid="node-health-badge"]')?.textContent).toContain(healthLabel)
        expect(host.querySelector('[data-testid="node-latency-badge"]')?.textContent).toContain('42')
        const button = [...host.querySelectorAll('button')].find(button => button.textContent?.includes(inspectLabel))!
        expect(button).toBeDefined()
        button.click()
        expect(inspect).toHaveBeenCalledTimes(1)
        expect(inspect).toHaveBeenCalledWith('run-without-node')
        expect(node.healthStatus).toBe('healthy')
        expect(node.latencyMs).toBe(42)
        expect(node.capabilities.baseline).toBe('available')
        expect(report.items).toEqual([])
      } finally { app.unmount() }
    })
  })

  it('restores row and detail results on an explicit retry after terminal result reads fail', async () => {
    const nodes = useNodes()
    const saved = { ...record('node-a'), latency_ms: 42, capabilities: { baseline: { verdict: 'available' as const, latency_ms: 42, observed_at: stamp } } }
    nodes.items.value = [normalizeNode(saved)]
    nodes.selectedNode.value = nodes.items.value[0]!
    let detailAvailable = false
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'run-a', state: 'queued' })
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/runs/run-a') return run('succeeded')
      if (path.includes('/items?')) return { total: 1, items: [item('node-a')] }
      if (path === '/api/v1/probes/pool') return pool
      if (path === '/api/v1/nodes/node-a') {
        if (!detailAvailable) throw new Error('detail offline')
        return saved
      }
      throw new Error(`Unexpected ${path}`)
    })
    await nodes.probeNodesBatch(['node-a'], ['baseline'])
    for (let attempt = 0; attempt < 3; attempt++) await nodes.syncPoolStatus()
    expect(nodes.resultRefreshFailedIds.value.has('node-a')).toBe(true)
    expect(nodes.pendingResultRefreshIds.value.has('node-a')).toBe(false)
    for (const node of [nodes.items.value[0], nodes.selectedNode.value]) {
      expect(node?.healthStatus).toBe('unknown')
      expect(node?.latencyMs).toBeNull()
    }
    expect(nodes.nodeDetailError.value?.isStale).toBe(true)
    const resultReads = () => get.mock.calls.filter(([path]) => path === '/api/v1/nodes/node-a')
    expect(resultReads()).toHaveLength(3)
    // Further idle polls cannot silently restart exhausted result retries.
    await nodes.syncPoolStatus()
    await nodes.syncPoolStatus()
    expect(resultReads()).toHaveLength(3)

    detailAvailable = true
    const retried = await nodes.fetchNodeDetail('node-a')
    expect(resultReads()).toHaveLength(4)
    expect(retried?.healthStatus).toBe('healthy')
    for (const node of [nodes.items.value[0], nodes.selectedNode.value]) {
      expect(node?.healthStatus).toBe('healthy')
      expect(node?.latencyMs).toBe(42)
      expect(node?.capabilities.baseline).toBe('available')
      expect(node?.probeState).toBe('idle')
    }
    expect(nodes.pendingResultRefreshIds.value.size).toBe(0)
    expect(nodes.resultRefreshFailedIds.value.size).toBe(0)
    expect(nodes.nodeDetailError.value).toBeNull()
  })

  it.each([
    { name: 'AI-only current projection', projection: { health_status: 'unknown', capabilities: { ai: { verdict: 'available', observed_at: stamp } } }, health: 'Unknown' },
    { name: 'non-current baseline projection', projection: { connection_revision: 2, health_status: 'unknown', capabilities: { baseline: { verdict: 'available', latency_ms: 42, stale: true, observed_at: stamp }, ai: { verdict: 'available', observed_at: stamp } } }, health: 'Unknown' },
    { name: 'current baseline projection', projection: { health_status: 'healthy', capabilities: { baseline: { verdict: 'available', latency_ms: 42, stale: false, observed_at: stamp } } }, health: 'Healthy' },
  ])('keeps a completed node distinct from another node’s execution failure and opens the exact run ($name)', async ({ projection, health }) => {
    const nodes = useNodes()
    nodes.items.value = ['node-a', 'node-b'].map(id => normalizeNode(record(id)))
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'run-a', state: 'queued' })
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/runs/run-a') return { ...run('failed'), failure_reason: 'observation_save_failed' }
      if (path.includes('/items?')) return { total: 2, items: [item('node-a'), item('node-b', { state: 'failed', verdict: null, observation_id: null, observation_reason: '', reason: 'observation_save_failed' })] }
      if (path === '/api/v1/probes/pool') return pool
      if (path.startsWith('/api/v1/nodes/')) return { ...record(path.split('/').at(-1)!), ...projection }
      throw new Error(`Unexpected ${path}`)
    })
    await nodes.probeNodesBatch(['node-a', 'node-b'], ['baseline'])
    await nodes.syncPoolStatus()
    expect(nodeProbeReportSummary(nodes.probeReports.value['node-a']!)).toContain('1/1 observations saved')
    expect(nodeProbeReportSummary(nodes.probeReports.value['node-a']!)).not.toContain('execution errors')
    expect(nodeProbeReportSummary(nodes.probeReports.value['node-b']!)).toContain('1 execution errors')
    const inspect = vi.fn(), host = document.createElement('div')
    const app = createApp({ render: () => h(NodeCompactRow, { node: nodes.items.value[0]!, selected: false, probeState: 'idle', probeRunState: 'failed', probeReport: nodes.probeReports.value['node-a'], onInspectProbe: inspect }) })
    try {
      app.mount(host); await nextTick()
      expect(host.querySelector('[data-testid="node-health-badge"]')?.textContent).toContain(health)
      expect(host.querySelector('[data-testid="node-latency-badge"]')?.textContent).toContain(health === 'Healthy' ? '42 ms' : '—')
      expect(host.querySelector('[data-testid="node-probe-terminal-state-badge"]')).toBeNull()
      expect(host.textContent).not.toContain('Entire run:')
      const progress = host.querySelector('[data-testid="node-probe-run-status"]')!
      expect(progress.textContent).toBe('Probe progress: Some checks did not complete')
      expect(progress.textContent).not.toMatch(/Available|Execution error|this item has no saved result/)
      expect(host.querySelector('[data-testid="node-probe-outcome"] [role="status"]')?.textContent).toContain('1/1 observations saved')
      const labels = host.querySelectorAll('[data-testid="node-probe-outcome"] ol > li > p:first-child')
      expect(labels).toHaveLength(1)
      expect(labels[0]?.textContent).toContain('Observation saved · Available')
      expect(host.textContent).not.toContain('An observation in this run could not be saved')
      expect(host.textContent).not.toContain('this item has no saved result')
      const button = [...host.querySelectorAll('button')].find(button => button.textContent?.includes('Inspect this probe'))!
      button.click()
      expect(inspect).toHaveBeenCalledTimes(1)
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
    await nodes.probeNodesBatch(['node-a'], ['baseline'])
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
      expect(host.textContent).toContain('Connection details changed or could not be confirmed')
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
    await nodes.probeNodesBatch(['node-a'], ['baseline'])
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
    await nodes.probeNodesBatch(['node-a'], ['baseline'])
    const reading = nodes.syncPoolStatus()
    await requested.promise
    await nodes.probeNodesBatch(['node-a'], ['baseline'])
    response.resolve({ total: 1, items: [item('node-a')] })
    await reading
    expect(nodes.probeReports.value['node-a']).toMatchObject({ runId: 'newer', loaded: false, items: [] })
  })

  it('keeps the original run on a foreign-instance conflict without resubmitting or failing the node', async () => {
    const post = vi.spyOn(api, 'post').mockRejectedValue(new ApiError(409, 'execution_owner_unconfirmed', 'Foreign plan', undefined, { run_id: 'accepted-before-restart', state: 'queued', deadline_at: stamp }))
    const nodes = useNodes()
    nodes.items.value = [normalizeNode(record('node-a'))]
    const result = await nodes.probeNodesBatch(['node-a'], ['baseline'])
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
    await nodes.probeNodesBatch(['node-a'], ['baseline'])
    expect((await nodes.probeNodesBatch(['node-a'], ['baseline'])).ok).toBe(false)
    expect(nodes.probeReports.value['node-a']?.runId).toBe('run-a')
    await nodes.syncPoolStatus()
    expect(nodeProbeReportSummary(nodes.probeReports.value['node-a']!)).toContain('1/1 observations saved')
    expect(nodes.probeSubmissionErrors.value['node-a']).toContain('Not probed')
  })

  it('resolves fleet membership for later pages without adopting nodes created after its snapshot', async () => {
    const nodes = useNodes(), groups: number[] = []
    nodes.pageSize.value = 100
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
    await nodes.probeNodesBatch([], ['baseline'], 'all')
    await nodes.load()
    expect(nodes.probeReports.value['node-0']?.runId).toBe('run-a')
    await nodes.goToPage(2)
    expect(nodes.probeReports.value['node-100']?.runId).toBe('run-a')
    expect(nodes.probeReports.value['added-later']).toBeUndefined()
    expect(groups).toEqual([100, 2])
  })

  it.each(['succeeded', 'failed'] as const)('keeps later-page fleet members synchronized from running to %s', async terminalState => {
    const nodes = useNodes()
    nodes.pageSize.value = 100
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
    await nodes.goToPage(2)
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

  it.each([
    ['zh-CN', 'observation_save_failed', '本项结果未保存'],
    ['en-US', 'observation_save_failed', 'this item has no saved result'],
    ['zh-CN', 'risk_result_save_failed', '观测已保存，但风险汇总保存失败'],
    ['en-US', 'risk_result_save_failed', 'Observation saved, but the risk summary could not be saved'],
  ] as const)('separates the %s run progress from saved and affected item feedback for %s', async (locale, failureReason, itemFact) => {
    setLocale(locale)
    const riskSaveError = failureReason === 'risk_result_save_failed'
    const affected = riskSaveError
      ? item('node-a', { id: 'run-a/node-a/ip_risk', kind: 'ip_risk', observation_id: 'obs-risk', result_error: failureReason })
      : item('node-a', { id: 'run-a/node-a/geo', kind: 'geo', state: 'failed', verdict: null, observation_id: null, observation_reason: '', reason: failureReason })
    const report: NodeProbeReport = {
      runId: 'run-a', runState: 'failed', failureReason, loaded: true, stale: false, readError: '',
      items: [item('node-a'), affected],
    }
    const host = document.createElement('div'), inspect = vi.fn()
    const app = createApp({ render: () => h(NodeProbeOutcome, { report, currentRevision: 1, onInspect: inspect }) })
    try {
      app.mount(host); await nextTick()
      const progress = host.querySelector('[data-testid="node-probe-run-status"]')!
      expect(progress.textContent).toBe(locale === 'zh-CN' ? '检测进度: 部分检查未完成' : 'Probe progress: Some checks did not complete')
      expect(progress.textContent).not.toContain(itemFact)
      expect(progress.textContent).not.toMatch(/本项结果未保存|this item has no saved result|未执行出站|no outbound/i)
      expect(host.textContent).not.toMatch(/检测未完成:|Probe incomplete:/)
      const labels = [...host.querySelectorAll('ol > li > p:first-child')]
      expect(labels).toHaveLength(2)
      expect(labels[0]?.textContent).toContain(locale === 'zh-CN' ? '观测已保存 · 可用' : 'Observation saved · Available')
      expect(labels[0]?.textContent).not.toContain(itemFact)
      expect(labels[1]?.textContent).toContain(itemFact)
      expect(labels[1]?.textContent).toContain(riskSaveError
        ? locale === 'zh-CN' ? '观测已保存 · 可用' : 'Observation saved · Available'
        : locale === 'zh-CN' ? '执行出错' : 'Execution error')
      const summary = host.querySelector('[role="status"]')?.textContent || ''
      expect(summary).toContain(locale === 'zh-CN'
        ? `${riskSaveError ? 2 : 1}/2 项观测已保存` : `${riskSaveError ? 2 : 1}/2 observations saved`)
      expect(summary).toContain(riskSaveError
        ? locale === 'zh-CN' ? '1 项后续结果保存失败' : '1 downstream result save errors'
        : locale === 'zh-CN' ? '1 项执行出错' : '1 execution errors')
      expect(summary).not.toContain(itemFact)
      const inspectLabel = locale === 'zh-CN' ? '查看本次检测' : 'Inspect this probe'
      const button = [...host.querySelectorAll('button')].find(button => button.textContent?.includes(inspectLabel))!
      expect(button).toBeDefined()
      button.click()
      expect(inspect).toHaveBeenCalledTimes(1)
      expect(inspect).toHaveBeenCalledWith('run-a')
    } finally { app.unmount() }
  })

  it.each([
    ['zh-CN', false], ['en-US', false], ['zh-CN', true], ['en-US', true],
  ] as const)('keeps ownership uncertainty in a %s run note (items loaded=%s)', (locale, loaded) => {
    setLocale(locale)
    const report: NodeProbeReport = {
      runId: 'run-a', runState: 'running', executionNote: 'execution_owner_unconfirmed',
      loaded, stale: false, readError: '', items: loaded ? [item('node-a')] : [],
    }
    const summary = nodeProbeReportSummary(report)
    expect(summary).toContain(locale === 'zh-CN' ? '其他实例可能仍在执行' : 'another instance may still be executing')
    expect(summary).not.toMatch(/本项结果未保存|this item has no saved result/i)
    if (loaded) expect(summary).toContain(locale === 'zh-CN' ? '1/1 项观测已保存' : '1/1 observations saved')
  })

  it('identifies downstream result save errors without erasing saved observations', () => {
    const report = { runId: 'run-a', runState: 'failed' as const, loaded: true, stale: false, readError: '', items: [item('node-a', { kind: 'ip_risk', result_error: 'risk_result_save_failed' })] }
    expect(nodeProbeReportSummary(report)).toContain('1/1 observations saved')
    expect(nodeProbeReportSummary(report)).toContain('1 downstream result save errors')
  })

  it('rejects inconsistent pages rather than displaying a partial item set as complete', async () => {
    const nodes = useNodes()
    nodes.items.value = [normalizeNode(record('node-a'))]
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'run-a', state: 'succeeded' })
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/runs/run-a') return run('succeeded')
      if (path.includes('/items?')) return { total: 2, items: [item('node-a')] }
      if (path === '/api/v1/probes/pool') return pool
      if (path === '/api/v1/nodes/node-a') return record('node-a')
      throw new Error(`Unexpected ${path}`)
    })
    await nodes.probeNodesBatch(['node-a'], ['baseline'])
    expect(api.post).toHaveBeenCalledTimes(1)
    expect(api.get).toHaveBeenCalledWith('/api/v1/probes/runs/run-a/items?node_logical_id=node-a', { params: { page: 1, page_size: 100 } })
    expect(api.get).toHaveBeenCalledWith('/api/v1/probes/runs/run-a/items?node_logical_id=node-a', { params: { page: 2, page_size: 100 } })
    const report = nodes.probeReports.value['node-a']!
    expect(report.runId).toBe('run-a')
    expect(report.loaded).toBe(false)
    expect(report.items).toEqual([])
    expect(report.readError).toBe('Could not read this run’s items')
    expect(nodeProbeReportSummary(report)).toContain('completion is unconfirmed')
    expect(nodeProbeReportSummary(report)).not.toMatch(/1\/1 observations saved|2\/2 observations saved/)

    const itemReads = () => vi.mocked(api.get).mock.calls.filter(([path]) => path.includes('/items?')).length
    const readsBeforeRetry = itemReads()
    await nodes.syncPoolStatus()
    expect(itemReads()).toBeGreaterThan(readsBeforeRetry)
    const retried = nodes.probeReports.value['node-a']!
    expect(retried.runId).toBe('run-a')
    expect(retried.loaded).toBe(false)
    expect(retried.items).toEqual([])
    expect(retried.readError).toBe('Could not read this run’s items')
    expect(nodeProbeReportSummary(retried)).toContain('completion is unconfirmed')
    expect(api.post).toHaveBeenCalledTimes(1)
  })
})
