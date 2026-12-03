import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError } from '../../api/client'
import { setLocale } from '../../locales'
import { useNodes, type NodeHealthSummary } from './useNodes'
import { normalizeNode, type NodeRecord } from './nodeView'

const summary = (values: Partial<NodeHealthSummary> = {}): NodeHealthSummary => ({
  all: 3, healthy: 1, unhealthy: 1, unknown: 1, probing: 0,
  scope: 'enabled_subscriptions', observed_at: '2026-11-30T12:00:00Z', ...values,
})
const node = (id: string, health: 'healthy' | 'unhealthy' | 'unknown' = 'unknown'): NodeRecord => ({
  probe_eligibility: { eligible: true, reason: 'eligible' },
  logical_id: id, display_name: id, protocol: 'ss', active: true, health_status: health,
})
const page = (items: NodeRecord[], total = items.length, index = 1, counts: unknown = summary()) => ({
  items, total, page: index, page_size: 100, summary: counts,
})
const pool = (probing: string[] = [], queued: string[] = []) => ({ probing_node_ids: probing, queued_node_ids: queued, tasks: [] })
function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (cause: Error) => void
  const promise = new Promise<T>((done, fail) => { resolve = done; reject = fail })
  return { promise, resolve, reject }
}

beforeEach(() => setLocale('en-US'))
afterEach(() => { vi.restoreAllMocks(); setLocale('zh-CN') })

describe('probe inventory facets and refresh ownership', () => {
  describe('one current projection across inventory, detail and result reads', () => {
    const observedAt = '2026-12-02T12:00:00Z'
    const original = (): NodeRecord => ({
      ...node('node-a', 'healthy'), connection_revision: 1, server: 'original.example', port: 443,
      capabilities: {
        baseline: { verdict: 'available', latency_ms: 23, observed_at: observedAt },
        ip_risk: { verdict: 'available', risk_score: '0', network_class: 'residential', observed_at: observedAt },
      },
    })
    const updated = (revision: number): NodeRecord => ({
      ...original(), connection_revision: revision, server: 'current.example',
      health_status: revision === 1 ? 'healthy' : 'unknown',
      capabilities: {
        baseline: { verdict: 'available', latency_ms: 87, stale: revision !== 1, observed_at: '2026-12-02T12:30:00Z' },
        ip_risk: { verdict: 'available', risk_score: '90', network_class: 'datacenter', anonymizer_traits: ['vpn'], stale: revision !== 1, observed_at: '2026-12-02T12:30:00Z' },
      },
    })
    function expectCurrent(nodes: ReturnType<typeof useNodes>, revision: number) {
      for (const projection of [nodes.items.value[0], nodes.selectedNode.value]) {
        expect(projection).toMatchObject({
          connectionRevision: revision, connection: { server: 'current.example' },
          healthStatus: revision === 1 ? 'healthy' : 'unknown', latencyMs: revision === 1 ? 87 : null,
          capabilityDetails: {
            baseline: { stale: revision !== 1, observed_at: '2026-12-02T12:30:00Z' },
            ip_risk: { risk_score: '90', network_class: 'datacenter', anonymizer_traits: ['vpn'], stale: revision !== 1, observed_at: '2026-12-02T12:30:00Z' },
          },
        })
      }
    }

    it.each([
      ['detail', 1], ['detail', 2], ['result', 1], ['result', 2], ['failed detail', 1],
    ] as const)('adopts an idle inventory refresh before a late %s read at revision %s', async (channel, revision) => {
      const late = deferred<NodeRecord>(), requested = deferred<void>()
      let listRecord = original(), detailReads = 0
      const get = vi.spyOn(api, 'get').mockImplementation(async path => {
        if (path === '/api/v1/probes/pool') return pool()
        if (path === '/api/v1/nodes') return page([listRecord], 1, 1, summary({ all: 1, healthy: 1, unhealthy: 0, unknown: 0 }))
        if (path === '/api/v1/nodes/node-a') {
          if (++detailReads === 1) return original()
          requested.resolve(); return late.promise
        }
        throw new Error(`Unexpected ${path}`)
      })
      const post = vi.spyOn(api, 'post')
      const nodes = useNodes()
      await nodes.load()
      await nodes.fetchNodeDetail('node-a')
      const reading = channel === 'result' ? nodes.rereadProbeTargets(['node-a']) : nodes.fetchNodeDetail('node-a')
      await requested.promise
      listRecord = updated(revision)
      await nodes.syncNodes()
      expectCurrent(nodes, revision)
      if (channel === 'failed detail') late.reject(new Error('superseded detail offline'))
      else late.resolve(original())
      await reading
      expectCurrent(nodes, revision)
      expect(nodes.nodeDetailError.value).toBeNull()
      expect(nodes.loadingDetail.value).toBe(false)
      expect(post).not.toHaveBeenCalled()
      expect(get.mock.calls.filter(([path]) => path === '/api/v1/probes/pool')).toHaveLength(2)
    })

    it.each([1, 2])('keeps a newer detail projection when an older inventory response arrives last (revision %s)', async revision => {
      const oldList = deferred<ReturnType<typeof page>>(), requested = deferred<void>()
      let listReads = 0, detailReads = 0
      vi.spyOn(api, 'get').mockImplementation(async path => {
        if (path === '/api/v1/probes/pool') return pool()
        if (path === '/api/v1/nodes') {
          if (++listReads === 1) return page([original()])
          requested.resolve(); return oldList.promise
        }
        if (path === '/api/v1/nodes/node-a') return ++detailReads === 1 ? original() : updated(revision)
        throw new Error(`Unexpected ${path}`)
      })
      const nodes = useNodes()
      await nodes.load()
      await nodes.fetchNodeDetail('node-a')
      const reading = nodes.load()
      await requested.promise
      await nodes.fetchNodeDetail('node-a')
      expectCurrent(nodes, revision)
      oldList.resolve(page([original()]))
      await reading
      expectCurrent(nodes, revision)
    })
  })

  it('reads backend facets independently of health filters, pagination and activity-only pool fields', async () => {
    const records = Array.from({ length: 101 }, (_, i) => node(`node-${i}`, 'unhealthy'))
    const counts = summary({ all: 303, healthy: 101, unhealthy: 101, unknown: 101, probing: 2 })
    const get = vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (path === '/api/v1/probes/pool') return pool(['node-0'], ['node-1'])
      if (path === '/api/v1/nodes') {
        expect(options?.params).toMatchObject({ scope: 'enabled_subscriptions', health_status: 'unhealthy', include_summary: 'true' })
        const index = Number(options?.params?.page)
        return page(records.slice((index - 1) * 100, index * 100), 101, index, counts)
      }
      throw new Error(`Unexpected request: ${path}`)
    })
    const nodes = useNodes()
    nodes.pageSize.value = 100
    nodes.healthFilter.value = 'unhealthy'
    await nodes.load()
    expect(nodes.items.value).toHaveLength(100)
    expect(nodes.total.value).toBe(101)
    expect(nodes.healthSummary.value).toEqual(counts)
    await nodes.goToPage(2)
    expect(nodes.items.value.map(item => item.logicalId)).toEqual(['node-100'])
    expect(nodes.healthSummary.value).toEqual(counts)
    expect(nodes.pageCount.value).toBe(2)
    expect(get.mock.calls.filter(([path]) => path === '/api/v1/nodes').map(([, options]) => options?.params?.page)).toEqual([1, 2])
    // Page changes do not recursively poll activity or invalidate themselves.
    expect(get.mock.calls.filter(([path]) => path === '/api/v1/probes/pool')).toHaveLength(1)
  })

  it.each([
    ['missing', undefined], ['null', null],
    ['partial health counts', { ...summary(), unknown: undefined }],
    ['inconsistent health partition', summary({ all: 4 })],
    ['negative count', summary({ healthy: -1, unhealthy: 3 })],
    ['fractional count', summary({ healthy: 0.5, unhealthy: 1.5 })],
    ['string count', { ...summary(), healthy: '1' }],
    ['invalid activity count', { ...summary(), probing: '0' }],
    ['activity outside inventory', summary({ probing: 4 })],
    ['wrong inventory scope', summary({ scope: 'all' })],
    ['missing sampling time', summary({ observed_at: '' })],
  ])('does not turn %s summary into locally derived zero counts', async (_label, counts) => {
    vi.spyOn(api, 'get').mockImplementation(async path => path === '/api/v1/probes/pool'
      ? pool() : { ...page([node('node-a', 'healthy')]), summary: counts })
    const nodes = useNodes()
    await nodes.load()
    expect(nodes.items.value[0]?.healthStatus).toBe('healthy')
    expect(nodes.total.value).toBe(1)
    expect(nodes.healthSummary.value).toBeNull()
    expect(nodes.error.value).toBe('')
  })

  it('preserves genuine empty-range zeros and treats absent activity as unknown rather than zero', async () => {
    let counts: unknown = summary({ all: 0, healthy: 0, unhealthy: 0, unknown: 0 })
    vi.spyOn(api, 'get').mockImplementation(async path => path === '/api/v1/probes/pool' ? pool() : page([], 0, 1, counts))
    const nodes = useNodes()
    await nodes.load()
    expect(nodes.initialLoaded.value).toBe(true)
    expect(nodes.healthSummary.value).toMatchObject({ all: 0, healthy: 0, unhealthy: 0, unknown: 0, probing: 0 })
    counts = { ...summary(), probing: undefined }
    await nodes.load()
    expect(nodes.healthSummary.value).toMatchObject({ all: 3, probing: null })
  })

  it('keeps the first inventory load when pool activity changes during its preparatory sync', async () => {
    let active = false
    vi.spyOn(api, 'get').mockImplementation(async path => path === '/api/v1/probes/pool'
      ? pool(active ? ['node-a'] : []) : page([node('node-a', 'healthy')]))
    const nodes = useNodes()
    await nodes.syncPoolStatus()
    active = true
    await nodes.load()
    expect(nodes.items.value).toHaveLength(1)
    expect(nodes.items.value[0]?.probeState).toBe('probing')
    expect(nodes.healthSummary.value?.all).toBe(3)
    expect(nodes.loading.value).toBe(false)
  })

  it('retries a failed same-query refresh without caching the failure or clearing saved rows', async () => {
    let fail = false
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/pool') return pool()
      if (fail) throw new Error('inventory offline')
      return page([node('node-a')])
    })
    const nodes = useNodes()
    await nodes.load()
    const synced = nodes.lastSyncedAt.value
    fail = true
    await nodes.syncNodes()
    expect(nodes.items.value).toHaveLength(1)
    expect(nodes.lastSyncedAt.value).toBe(synced)
    expect(nodes.healthSummary.value).toBeNull()
    expect(nodes.failureMode.value).toBe('refresh')
    expect(nodes.loading.value).toBe(false)
    fail = false
    await nodes.syncNodes()
    expect(nodes.error.value).toBe('')
    expect(nodes.healthSummary.value).toEqual(summary())
    expect(get.mock.calls.filter(([path]) => path === '/api/v1/nodes')).toHaveLength(3)
  })

  it('restarts an in-flight list after accepted submission, even without a second refresh caller', async () => {
    const old = deferred<ReturnType<typeof page>>()
    const requested = deferred<void>()
    let reads = 0
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/pool') return pool()
      if (path === '/api/v1/probes/runs/accepted') return { id: 'accepted', state: 'running' }
      if (path.includes('/items?')) return { items: [], total: 0 }
      if (path !== '/api/v1/nodes') throw new Error(`Unexpected request: ${path}`)
      if (++reads === 1) { requested.resolve(); return old.promise }
      return page([node('fresh')], 1, 1, summary({ all: 1, healthy: 0, unhealthy: 0, unknown: 1 }))
    })
    const post = vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'accepted', state: 'queued' })
    const nodes = useNodes()
    nodes.selectedNode.value = normalizeNode(node('fresh'))
    const loading = nodes.load()
    await requested.promise
    expect((await nodes.probeNodesBatch(['fresh'], ['baseline'])).ok).toBe(true)
    expect(post).toHaveBeenCalledWith('/api/v1/probes/runs', expect.objectContaining({ node_logical_ids: ['fresh'], kinds: ['baseline'] }), expect.anything())
    old.resolve(page([node('stale')], 900))
    await loading
    expect(reads).toBe(2)
    expect(nodes.items.value.map(item => item.logicalId)).toEqual(['fresh'])
    expect(nodes.total.value).toBe(1)
    expect(nodes.loading.value).toBe(false)
  })

  it.each(['resolve', 'reject'] as const)('ignores an old %s while a post-write read owns rows, facets and loading flags', async outcome => {
    const old = deferred<ReturnType<typeof page>>()
    const fresh = deferred<ReturnType<typeof page>>()
    const firstRequested = deferred<void>(), freshRequested = deferred<void>()
    let reads = 0
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/pool') return pool()
      if (path === '/api/v1/probes/runs/accepted') return { id: 'accepted', state: 'running' }
      if (path.includes('/items?')) return { items: [], total: 0 }
      if (path !== '/api/v1/nodes') throw new Error(`Unexpected request: ${path}`)
      if (++reads === 1) { firstRequested.resolve(); return old.promise }
      if (reads === 2) { freshRequested.resolve(); return fresh.promise }
      return page([node('fresh')])
    })
    const post = vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'accepted', state: 'queued' })
    const nodes = useNodes()
    nodes.selectedNode.value = normalizeNode(node('fresh'))
    const first = nodes.load()
    await firstRequested.promise
    expect((await nodes.probeNodesBatch(['fresh'], ['baseline'])).ok).toBe(true)
    expect(post).toHaveBeenCalledTimes(1)
    expect(get.mock.calls.some(([path]) => path === '/api/v1/probes/schedule')).toBe(false)
    const second = nodes.syncNodes()
    await freshRequested.promise
    if (outcome === 'resolve') old.resolve(page([node('stale')], 900))
    else old.reject(new Error('old request offline'))
    await first
    expect(nodes.items.value).toEqual([])
    expect(nodes.error.value).toBe('')
    expect(nodes.loading.value).toBe(true)
    fresh.resolve(page([node('fresh')]))
    await second
    expect(nodes.items.value.map(item => item.logicalId)).toEqual(['fresh'])
    expect(nodes.healthSummary.value).toEqual(summary())
    expect(nodes.loading.value).toBe(false)
    await nodes.syncNodes()
    expect(get.mock.calls.filter(([path]) => path === '/api/v1/nodes')).toHaveLength(3)
  })

  it('requeries filtered membership and summary after completion even with no pool activity transition', async () => {
    let finished = false
    const post = vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'accepted', state: 'queued' })
    vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (path === '/api/v1/probes/pool') return pool()
      if (path === '/api/v1/probes/runs/accepted') return { id: 'accepted', state: 'succeeded' }
      if (path.includes('/items?')) return { items: [], total: 0 }
      if (path === '/api/v1/nodes/node-a') return node('node-a', 'healthy')
      expect(options?.params?.health_status).toBe('unhealthy')
      return finished ? page([], 0, 1, summary({ all: 1, healthy: 1, unhealthy: 0, unknown: 0 }))
        : page([node('node-a', 'unhealthy')], 1, 1, summary({ all: 1, healthy: 0, unhealthy: 1, unknown: 0 }))
    })
    const nodes = useNodes()
    nodes.healthFilter.value = 'unhealthy'
    await nodes.load()
    nodes.selectedNode.value = nodes.items.value[0]!
    expect((await nodes.probeNodesBatch(['node-a'], ['baseline'])).ok).toBe(true)
    expect(post).toHaveBeenCalledTimes(1)
    finished = true
    await nodes.syncNodes()
    expect(nodes.items.value).toEqual([])
    expect(nodes.total.value).toBe(0)
    expect(nodes.healthSummary.value).toMatchObject({ healthy: 1, unhealthy: 0 })
    expect(nodes.selectedNode.value?.healthStatus).toBe('healthy')
    expect(nodes.probeStates.value['node-a']).toBe('succeeded')
    expect(nodes.pendingResultRefreshIds.value.size).toBe(0)
  })

  it('discovers results completed between idle pool snapshots without a locally tracked run', async () => {
    let finished = false
    vi.spyOn(api, 'get').mockImplementation(async path => path === '/api/v1/probes/pool' ? pool()
      : page(finished ? [] : [node('node-a', 'unhealthy')], finished ? 0 : 1, 1,
        finished ? summary({ all: 1, healthy: 1, unhealthy: 0, unknown: 0 }) : summary()))
    const nodes = useNodes()
    nodes.healthFilter.value = 'unhealthy'
    await nodes.load()
    finished = true
    await nodes.syncNodes()
    expect(nodes.items.value).toEqual([])
    expect(nodes.healthSummary.value?.healthy).toBe(1)
  })

  it('refreshes only the current page through poll failure and retry, sharing only in-flight reads', async () => {
    const original = Array.from({ length: 101 }, (_, i) => node(`old-${i}`))
    const replacement = Array.from({ length: 101 }, (_, i) => node(`new-${i}`, 'healthy'))
    let records = original
    let failSecond = false
    let holdSecond: ReturnType<typeof deferred<ReturnType<typeof page>>> | undefined
    let secondRequested: ReturnType<typeof deferred<void>> | undefined
    const calls: number[] = []
    const summaryPages: number[] = []
    const updatedCounts = summary({ all: 101, healthy: 101, unhealthy: 0, unknown: 0 })
    vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (path === '/api/v1/probes/pool') return pool()
      const index = Number(options?.params?.page)
      calls.push(index)
      if (options?.params?.include_summary === 'true') summaryPages.push(index)
      if (index === 2 && failSecond) throw new Error('second page offline')
      if (index === 2 && holdSecond) { secondRequested?.resolve(); return holdSecond.promise }
      const counts = records === replacement ? updatedCounts : summary({ all: 101, healthy: 0, unhealthy: 0, unknown: 101 })
      return page(records.slice((index - 1) * 100, index * 100), 101, index,
        options?.params?.include_summary === 'true' ? counts : null)
    })
    const nodes = useNodes()
    nodes.pageSize.value = 100
    await nodes.load()
    await nodes.goToPage(2)
    records = replacement
    failSecond = true
    await nodes.syncNodes()
    expect(nodes.items.value.map(item => item.logicalId)).toEqual(['old-100'])
    expect(nodes.page.value).toBe(2)
    expect(nodes.error.value).toContain('second page offline')
    expect(nodes.loading.value).toBe(false)
    failSecond = false
    holdSecond = deferred<ReturnType<typeof page>>()
    secondRequested = deferred<void>()
    const first = nodes.syncNodes()
    await secondRequested.promise
    const overlapping = nodes.load(false)
    const lastPage = page(replacement.slice(100), 101, 2, updatedCounts)
    holdSecond.resolve(lastPage)
    await Promise.all([first, overlapping])
    expect(nodes.items.value.map(item => item.logicalId)).toEqual(['new-100'])
    expect(nodes.page.value).toBe(2)
    expect(nodes.error.value).toBe('')
    expect(nodes.loading.value).toBe(false)
    expect(calls).toEqual([1, 2, 2, 2])
    expect(summaryPages).toEqual(calls)
    expect(nodes.healthSummary.value).toEqual(updatedCounts)
  })
})

describe('explicit probe submission scope and feedback', () => {
  it('rejects empty selected targets but sends an explicitly confirmed all request even with no loaded rows', async () => {
    const post = vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'all', state: 'queued' })
    const nodes = useNodes()
    expect((await nodes.probeNodesBatch([])).ok).toBe(false)
    expect(post).not.toHaveBeenCalled()
    expect((await nodes.probeNodesBatch([], ['baseline'], 'all')).ok).toBe(true)
    expect(post).toHaveBeenCalledWith('/api/v1/probes/runs', expect.objectContaining({ target: 'all', node_logical_ids: [] }), expect.anything())
  })

  it('blocks simultaneous submissions, reports API rejection, and allows an intentional retry with a fresh key', async () => {
    const response = deferred<{ run_id: string; state: 'queued' }>()
    const post = vi.spyOn(api, 'post').mockReturnValueOnce(response.promise)
      .mockRejectedValueOnce(new ApiError(422, 'invalid_probe_targets', 'Select valid nodes'))
      .mockResolvedValue({ run_id: 'retry', state: 'queued' })
    const nodes = useNodes()
    nodes.items.value = ['node-a', 'node-b'].map(id => normalizeNode(node(id)))
    const pending = nodes.probeNodesBatch(['node-a'], ['baseline'])
    expect(nodes.submittingProbes.value).toBe(true)
    expect((await nodes.probeNodesBatch(['node-b'], ['baseline'])).ok).toBe(false)
    expect(post).toHaveBeenCalledTimes(1)
    response.resolve({ run_id: 'first', state: 'queued' })
    expect((await pending).ok).toBe(true)
    expect(nodes.submittingProbes.value).toBe(false)
    expect(nodes.probePendingIds.value.size).toBe(0)
    expect((await nodes.probeNodesBatch(['node-b'], ['baseline'])).error).toContain('Select valid nodes')
    expect((await nodes.probeNodesBatch(['node-b'], ['baseline'])).ok).toBe(true)
    const keys = post.mock.calls.map(([, , options]) => new Headers(options?.headers).get('Idempotency-Key'))
    expect(new Set(keys).size).toBe(3)
    expect(keys.every(Boolean)).toBe(true)
  })

  it('does not let an older overlapping run claim the newer node probe has completed', async () => {
    const oldStatus = deferred<{ id: string; state: string }>()
    const requested = deferred<void>()
    vi.spyOn(api, 'post').mockResolvedValueOnce({ run_id: 'older', state: 'queued' })
      .mockResolvedValueOnce({ run_id: 'newer', state: 'queued' })
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/runs/older') { requested.resolve(); return oldStatus.promise }
      if (path === '/api/v1/probes/runs/newer') return { id: 'newer', state: 'running' }
      if (path === '/api/v1/probes/pool') return pool()
      return node('node-a', 'healthy')
    })
    const nodes = useNodes()
    nodes.items.value = [normalizeNode(node('node-a'))]
    await nodes.probeNodesBatch(['node-a'], ['baseline'])
    const reading = nodes.syncPoolStatus()
    await requested.promise
    await nodes.probeNodesBatch(['node-a'], ['baseline'])
    oldStatus.resolve({ id: 'older', state: 'succeeded' })
    await reading
    expect(nodes.probeStates.value['node-a']).toBe('queued')
    expect(nodes.trackedRunsActive.value).toBe(true)
    await nodes.syncPoolStatus()
    expect(nodes.probeStates.value['node-a']).toBe('running')
  })

  it('explains an unconfirmed submission and never automatically resubmits it', async () => {
    const post = vi.spyOn(api, 'post').mockRejectedValue(new Error('offline'))
    const nodes = useNodes()
    nodes.items.value = [normalizeNode(node('node-a'))]
    const result = await nodes.probeNodesBatch(['node-a'], ['baseline'])
    expect(result.ok).toBe(false)
    expect(result.error).toContain('Request unconfirmed')
    expect(result.error).toContain('check probe history before submitting again')
    expect(post).toHaveBeenCalledOnce()
    expect(nodes.submittingProbes.value).toBe(false)
    expect(nodes.probePendingIds.value.size).toBe(0)
  })

  it.each(['failed', 'cancelled', 'expired'] as const)('does not report a terminal %s submission as success', async state => {
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'ended', state })
    vi.spyOn(api, 'get').mockResolvedValue(node('node-a'))
    const nodes = useNodes()
    nodes.items.value = [normalizeNode(node('node-a'))]
    const result = await nodes.probeNodesBatch(['node-a'], ['baseline'])
    expect(result).toMatchObject({ ok: false, state })
    expect(result.error).toBeTruthy()
    expect(nodes.probeStates.value['node-a']).toBe(state)
    expect(nodes.submittingProbes.value).toBe(false)
  })
})
