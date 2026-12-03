import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope } from 'vue'
import { api, ApiError } from '../../api/client'
import { setLocale } from '../../locales'
import { normalizeNode, type NodeRecord } from './nodeView'
import { useNodes } from './useNodes'

const node = (id: string, healthy = true): NodeRecord => ({
  logical_id: id, display_name: id, protocol: 'ss', active: true, connection_revision: 1,
  probe_eligibility: { eligible: true, reason: 'eligible' },
  health_status: healthy ? 'healthy' : 'unhealthy',
  capabilities: {
    baseline: { verdict: healthy ? 'available' : 'error', latency_ms: healthy ? 23 : 0, observed_at: '2026-12-03T12:00:00Z' },
    streaming: { verdict: healthy ? 'available' : 'skipped', observed_at: '2026-12-03T12:00:00Z' },
  },
})
const idle = () => ({ probing_node_ids: [] as string[], queued_node_ids: [] as string[], tasks: [], draining_run_ids: [] as string[] })
function page(items: NodeRecord[], current = 1, total = items.length) {
  return { items, page: current, page_size: 50, total }
}
function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (cause: Error) => void
  const promise = new Promise<T>((done, fail) => { resolve = done; reject = fail })
  return { promise, resolve, reject }
}
function seed(ids = ['node-a']) {
  const nodes = useNodes()
  nodes.items.value = ids.map(id => normalizeNode(node(id)))
  return nodes
}
function expectNoHistoryReads(paths: string[]) {
  expect(paths.some(path => /\/items\?|\/observations\//.test(path))).toBe(false)
  expect(paths).not.toContain('/api/v1/probes/runs')
}

beforeEach(() => setLocale('en-US'))
afterEach(() => { vi.restoreAllMocks(); vi.useRealTimers(); setLocale('zh-CN') })

describe('quiet node result refresh', () => {
  it('does no progress reads at acceptance and refreshes final node findings at terminal status, not run-level health', async () => {
    const nodes = seed(['node-a', 'node-b'])
    let terminal = false
    const post = vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'accepted', state: 'queued' })
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/runs/accepted') return { state: terminal ? 'failed' : 'running' }
      if (path === '/api/v1/probes/pool') return idle()
      if (path === '/api/v1/nodes/node-a') return node('node-a', true)
      if (path === '/api/v1/nodes/node-b') return node('node-b', false)
      throw new Error(`Unexpected ${path}`)
    })
    expect(await nodes.probeNodesBatch(['node-a', 'node-b'], ['baseline', 'streaming'])).toMatchObject({ ok: true, state: 'queued' })
    expect(get).not.toHaveBeenCalled()
    expect(nodes.trackedRunsActive.value).toBe(true)
    await nodes.syncPoolStatus()
    expect(nodes.probeStates.value['node-a']).toBe('running')
    expect(get.mock.calls.map(([path]) => path)).toEqual(['/api/v1/probes/runs/accepted', '/api/v1/probes/pool'])
    terminal = true
    await nodes.syncPoolStatus()
    expect(nodes.trackedRunsActive.value).toBe(false)
    expect(nodes.probeStates.value['node-a']).toBe('failed')
    expect(nodes.items.value[0]).toMatchObject({ healthStatus: 'healthy', latencyMs: 23 })
    expect(nodes.items.value[1]).toMatchObject({ healthStatus: 'unhealthy', latencyMs: null, capabilities: { streaming: 'skipped' } })
    await nodes.syncPoolStatus()
    expect(get.mock.calls.filter(([path]) => path === '/api/v1/probes/runs/accepted')).toHaveLength(2)
    expect(post).toHaveBeenCalledOnce()
    expectNoHistoryReads(get.mock.calls.map(([path]) => path))
    expect(nodes).not.toHaveProperty('probeReports')
    expect(nodes).not.toHaveProperty('currentWorkRuns')
    expect(nodes).not.toHaveProperty('poolSnapshot')
  })

  it('handles terminal submission responses using node endpoints without a run or item read', async () => {
    const nodes = seed()
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'instant', state: 'succeeded' })
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/nodes/node-a') return node('node-a', false)
      throw new Error(`Unexpected ${path}`)
    })
    expect(await nodes.probeNodesBatch(['node-a'], ['baseline'])).toMatchObject({ ok: true, refreshed: true })
    expect(nodes.items.value[0]).toMatchObject({ healthStatus: 'unhealthy', latencyMs: null })
    expect(nodes.trackedRunsActive.value).toBe(false)
    expect(get.mock.calls.map(([path]) => path)).toEqual(['/api/v1/nodes/node-a'])
  })

  it('keeps a newer accepted action owned when an older in-flight status finishes late', async () => {
    const nodes = seed()
    const old = deferred<{ state: 'failed' }>(), requested = deferred<void>()
    vi.spyOn(api, 'post').mockResolvedValueOnce({ run_id: 'older', state: 'queued' }).mockResolvedValueOnce({ run_id: 'newer', state: 'queued' })
    let newTerminal = false
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/runs/older') { requested.resolve(); return old.promise }
      if (path === '/api/v1/probes/runs/newer') return { state: newTerminal ? 'succeeded' : 'running' }
      if (path === '/api/v1/probes/pool') return idle()
      if (path === '/api/v1/nodes/node-a') return node('node-a', false)
      throw new Error(`Unexpected ${path}`)
    })
    await nodes.probeNodesBatch(['node-a'], ['baseline'])
    const syncing = nodes.syncPoolStatus()
    await requested.promise
    await nodes.probeNodesBatch(['node-a'], ['baseline'])
    old.resolve({ state: 'failed' })
    await syncing
    expect(nodes.probeStates.value['node-a']).toBe('queued')
    expect(nodes.trackedRunsActive.value).toBe(true)
    expect(get.mock.calls.some(([path]) => path === '/api/v1/nodes/node-a')).toBe(false)
    newTerminal = true
    await nodes.syncPoolStatus()
    expect(nodes.probeStates.value['node-a']).toBe('succeeded')
    expect(nodes.items.value[0]).toMatchObject({ healthStatus: 'unhealthy', latencyMs: null })
    expectNoHistoryReads(get.mock.calls.map(([path]) => path))
  })

  it.each(['response', 'error'] as const)('does not let a pre-completion detail read overwrite the terminal current result (%s)', async outcome => {
    const nodes = seed()
    const late = deferred<NodeRecord>(), requested = deferred<void>()
    let reads = 0
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/nodes/node-a') {
        if (++reads === 1) { requested.resolve(); return late.promise }
        return node('node-a', false)
      }
      if (path === '/api/v1/probes/runs/accepted') return { state: 'succeeded' }
      if (path === '/api/v1/probes/pool') return idle()
      throw new Error(`Unexpected ${path}`)
    })
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'accepted', state: 'queued' })
    await nodes.probeNodesBatch(['node-a'], ['baseline'])
    const lateDetail = nodes.fetchNodeDetail('node-a')
    await requested.promise
    await nodes.syncPoolStatus()
    if (outcome === 'response') late.resolve(node('node-a'))
    else late.reject(new Error('Late stale read failed'))
    await lateDetail
    expect(nodes.items.value[0]).toMatchObject({ healthStatus: 'unhealthy', latencyMs: null })
    expect(nodes.selectedNode.value).toMatchObject({ healthStatus: 'unhealthy', latencyMs: null })
    expect(nodes.pendingResultRefreshIds.value.size).toBe(0)
    expectNoHistoryReads(get.mock.calls.map(([path]) => path))
  })

  it('masks an old success when terminal result refresh fails, then recovers through the current-node endpoint', async () => {
    const nodes = seed()
    nodes.selectedNode.value = nodes.items.value[0]!
    let fail = true
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'accepted', state: 'queued' })
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/runs/accepted') return { state: 'succeeded' }
      if (path === '/api/v1/probes/pool') return idle()
      if (path === '/api/v1/nodes/node-a') {
        if (fail) throw new Error('Result unavailable')
        return node('node-a', false)
      }
      throw new Error(`Unexpected ${path}`)
    })
    await nodes.probeNodesBatch(['node-a'], ['baseline'])
    for (let attempt = 0; attempt < 4; attempt++) await nodes.syncPoolStatus()
    expect(nodes.items.value[0]).toMatchObject({ healthStatus: 'unknown', latencyMs: null })
    expect(nodes.selectedNode.value).toMatchObject({ healthStatus: 'unknown', latencyMs: null })
    expect(nodes.resultRefreshFailedIds.value.has('node-a')).toBe(true)
    expect(get.mock.calls.filter(([path]) => path === '/api/v1/nodes/node-a')).toHaveLength(3)
    fail = false
    await nodes.fetchNodeDetail('node-a')
    expect(nodes.resultRefreshFailedIds.value.size).toBe(0)
    expect(nodes.items.value[0]).toMatchObject({ healthStatus: 'unhealthy', latencyMs: null })
    expect(nodes.selectedNode.value).toMatchObject({ healthStatus: 'unhealthy', latencyMs: null })
    expectNoHistoryReads(get.mock.calls.map(([path]) => path))
  })

  it('keeps explicit cross-page accepted identities and refreshes off-page results from the inventory when revisited', async () => {
    let terminal = false
    const get = vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (path === '/api/v1/probes/pool') return idle()
      if (path === '/api/v1/nodes') {
        const current = Number(options?.params?.page ?? 1)
        return page([node(current === 1 ? 'node-a' : 'node-b', !terminal)], current, 51)
      }
      if (path === '/api/v1/probes/runs/cross-page') return { state: terminal ? 'succeeded' : 'running' }
      if (path === '/api/v1/nodes/node-b') return node('node-b', !terminal)
      throw new Error(`Unexpected ${path}`)
    })
    const post = vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'cross-page', state: 'queued' })
    const nodes = useNodes()
    await nodes.load()
    await nodes.goToPage(2)
    await nodes.probeNodesBatch(['node-a', 'node-b'], ['baseline'])
    expect(post.mock.calls[0]?.[1]).toMatchObject({ node_logical_ids: ['node-a', 'node-b'] })
    terminal = true
    await nodes.syncNodes()
    expect(nodes.items.value[0]).toMatchObject({ logicalId: 'node-b', healthStatus: 'unhealthy', latencyMs: null })
    await nodes.goToPage(1)
    expect(nodes.items.value[0]).toMatchObject({ logicalId: 'node-a', healthStatus: 'unhealthy', latencyMs: null })
    expect(nodes.probeStates.value).toMatchObject({ 'node-a': 'succeeded', 'node-b': 'succeeded' })
    expect(nodes.pendingResultRefreshIds.value.size).toBe(0)
    expect(get.mock.calls.some(([path]) => path === '/api/v1/nodes/node-a')).toBe(false)
    expectNoHistoryReads(get.mock.calls.map(([path]) => path))
  })

  it('refreshes fleet results across page changes without adopting newly visible or newly added nodes into the old run', async () => {
    let terminal = false
    const get = vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (path === '/api/v1/probes/pool') return idle()
      if (path === '/api/v1/nodes') {
        const current = Number(options?.params?.page ?? 1)
        return page((current === 1 ? ['node-a'] : ['node-b', 'added-later']).map(id => node(id, !terminal)), current, 52)
      }
      if (path === '/api/v1/probes/runs/fleet') return { state: terminal ? 'succeeded' : 'running' }
      if (path.startsWith('/api/v1/nodes/')) return node(path.split('/').at(-1)!, !terminal)
      throw new Error(`Unexpected ${path}`)
    })
    const post = vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'fleet', state: 'queued' })
    const nodes = useNodes()
    await nodes.load()
    await nodes.probeNodesBatch([], ['baseline'], 'all')
    expect(post.mock.calls[0]?.[1]).toMatchObject({ target: 'all', node_logical_ids: [] })
    await nodes.goToPage(2)
    expect(nodes.probeStates.value['node-b']).toBeUndefined()
    expect(nodes.probeStates.value['added-later']).toBeUndefined()
    expect(get.mock.calls.some(([path]) => path.includes('/probes/runs/'))).toBe(false)
    terminal = true
    await nodes.syncNodes()
    expect(nodes.items.value.every(node => node.healthStatus === 'unhealthy' && node.latencyMs === null)).toBe(true)
    expect(nodes.probeStates.value).toEqual({ 'node-a': 'succeeded' })
    expect(nodes.trackedRunsActive.value).toBe(false)
    expectNoHistoryReads(get.mock.calls.map(([path]) => path))
  })

  it.each(['idle', 'active', 'draining', 'unavailable', 'partial'] as const)('reconciles retained-history 404 only with a fresh run-aware idle pool (%s)', async mode => {
    const nodes = seed()
    let recovered = false
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'retired', state: 'queued' })
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/runs/retired') throw new ApiError(404, 'not_found', 'History retired')
      if (path === '/api/v1/probes/pool') {
        if (recovered || mode === 'idle') return idle()
        if (mode === 'unavailable') throw new Error('Pool unavailable')
        if (mode === 'partial') return { probing_node_ids: [], queued_node_ids: [] }
        if (mode === 'draining') return { ...idle(), draining_run_ids: ['retired'] }
        return { ...idle(), probing_node_ids: ['node-a'], tasks: [{ run_id: 'retired' }] }
      }
      if (path === '/api/v1/nodes/node-a') return node('node-a', false)
      throw new Error(`Unexpected ${path}`)
    })
    await nodes.probeNodesBatch(['node-a'], ['baseline'])
    await nodes.syncPoolStatus()
    if (mode !== 'idle') {
      expect(nodes.trackedRunsActive.value).toBe(true)
      expect(nodes.probeStates.value['node-a']).toBe('queued')
      expect(nodes.poolError.value).toContain('could not synchronize')
      expect(get.mock.calls.some(([path]) => path === '/api/v1/nodes/node-a')).toBe(false)
      recovered = true
      await nodes.syncPoolStatus()
    }
    expect(nodes.trackedRunsActive.value).toBe(false)
    expect(nodes.probeStates.value['node-a']).toBeUndefined()
    expect(nodes.items.value[0]).toMatchObject({ healthStatus: 'unhealthy', latencyMs: null })
    expect(nodes.poolError.value).toBe('')
    expectNoHistoryReads(get.mock.calls.map(([path]) => path))
  })

  it('never turns a run network failure into completion merely because the pool is idle', async () => {
    const nodes = seed()
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'accepted', state: 'queued' })
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/runs/accepted') throw new ApiError(503, 'unavailable', 'Unavailable')
      if (path === '/api/v1/probes/pool') return idle()
      throw new Error(`Unexpected ${path}`)
    })
    await nodes.probeNodesBatch(['node-a'], ['baseline'])
    await nodes.syncPoolStatus()
    expect(nodes.trackedRunsActive.value).toBe(true)
    expect(nodes.probeStates.value['node-a']).toBe('queued')
    expect(nodes.poolError.value).toContain('could not synchronize')
    expect(get.mock.calls.some(([path]) => path.startsWith('/api/v1/nodes/'))).toBe(false)
  })

  it('ignores in-flight completion reads after scope disposal', async () => {
    const scope = effectScope()
    const nodes = scope.run(() => seed())!
    const status = deferred<{ state: 'succeeded' }>(), requested = deferred<void>()
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'accepted', state: 'queued' })
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/runs/accepted') { requested.resolve(); return status.promise }
      throw new Error(`Unexpected ${path}`)
    })
    await nodes.probeNodesBatch(['node-a'], ['baseline'])
    const syncing = nodes.syncPoolStatus()
    await requested.promise
    scope.stop()
    status.resolve({ state: 'succeeded' })
    await syncing
    expect(nodes.probeStates.value['node-a']).toBe('queued')
    expect(get).toHaveBeenCalledTimes(1)
  })
})
