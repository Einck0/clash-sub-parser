import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useDashboard } from './useDashboard'
import { api } from '../../api/client'
import { getLocale, setLocale, type Locale } from '../../locales'

describe('useDashboard composable', () => {
  let previousLocale: Locale

  beforeEach(() => {
    previousLocale = getLocale()
    setLocale('en-US')
    vi.restoreAllMocks()
  })

  afterEach(() => {
    setLocale(previousLocale)
    vi.restoreAllMocks()
  })

  it('initializes with idle metrics and checking health', () => {
    const { metrics, healthStatus, healthLatency } = useDashboard()

    expect(healthStatus.value).toBe('checking')
    expect(healthLatency.value).toBeNull()

    expect(metrics.value.subscriptions.value).toBeNull()
    expect(metrics.value.subscriptions.status).toBe('idle')
    expect(metrics.value.nodes.value).toBeNull()
    expect(metrics.value.activeNodes.value).toBeNull()
    expect(metrics.value.policies.value).toBeNull()
    expect(metrics.value.rules.value).toBeNull()
  })

  it('updates health telemetry with measured latency on checkHealth success', async () => {
    vi.spyOn(api, 'get').mockResolvedValueOnce({ status: 'ok' })

    const { healthStatus, healthLatency, checkHealth } = useDashboard()

    await checkHealth()

    expect(healthStatus.value).toBe('healthy')
    expect(typeof healthLatency.value).toBe('number')
    expect(healthLatency.value).toBeGreaterThanOrEqual(0)
  })

  it('sets health to unhealthy and latency to null on checkHealth failure', async () => {
    vi.spyOn(api, 'get').mockRejectedValueOnce(new Error('Connection refused'))

    const { healthStatus, healthLatency, checkHealth } = useDashboard()

    await checkHealth()

    expect(healthStatus.value).toBe('unhealthy')
    expect(healthLatency.value).toBeNull()
  })

  it('keeps the last service conclusion and submits only one concurrent health read', async () => {
    const get = vi.spyOn(api, 'get').mockResolvedValueOnce({ status: 'healthy' })
    const health = useDashboard()
    await health.checkHealth()
    let reject!: (error: Error) => void
    get.mockImplementationOnce(() => new Promise((_resolve, fail) => { reject = fail }))
    const pending = health.checkHealth()
    await health.checkHealth()
    expect(get).toHaveBeenCalledTimes(2)
    expect(health.healthStatus.value).toBe('healthy')
    expect(health.refreshingHealth.value).toBe(true)
    reject(new Error('synthetic connection failure'))
    await pending
    expect(health.refreshingHealth.value).toBe(false)
    expect(health.healthStatus.value).toBe('unhealthy')
    expect(health.healthLatency.value).toBeNull()
  })

  it('loads all stats successfully via Promise.allSettled', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
      if (path === '/api/v1/subscriptions') return { total: 5 }
      if (path === '/api/v1/nodes') {
        if (options?.params?.active_only === 'true') {
          return { total: 12 }
        }
        return { total: 20 }
      }
      if (path === '/api/v1/policies/groups') return { total: 4 }
      if (path === '/api/v1/policies/rules') return { total: 100 }
      return {}
    })

    const { metrics, loadStats } = useDashboard()

    await loadStats()

    expect(metrics.value.subscriptions).toEqual({
      value: 5,
      status: 'success',
      error: null,
      isStale: false,
      syncedAt: expect.any(String),
    })
    expect(metrics.value.nodes).toEqual({
      value: 20,
      status: 'success',
      error: null,
      isStale: false,
      syncedAt: expect.any(String),
    })
    expect(metrics.value.activeNodes).toEqual({
      value: 12,
      status: 'success',
      error: null,
      isStale: false,
      syncedAt: expect.any(String),
    })
    expect(metrics.value.policies).toEqual({
      value: 4,
      status: 'success',
      error: null,
      isStale: false,
      syncedAt: expect.any(String),
    })
    expect(metrics.value.rules).toEqual({
      value: 100,
      status: 'success',
      error: null,
      isStale: false,
      syncedAt: expect.any(String),
    })
  })

  it('never reads probe history for counts on initial load, stats refresh or full refresh', async () => {
    const get = vi.spyOn(api, 'get').mockResolvedValue({ total: 5 })
    const dashboard = useDashboard()
    const expectedStats = [
      '/api/v1/subscriptions', '/api/v1/nodes', '/api/v1/nodes',
      '/api/v1/policies/groups', '/api/v1/policies/rules',
    ]

    await dashboard.loadStats()
    expect(get.mock.calls.map(([path]) => path)).toEqual(expectedStats)
    expect(dashboard.metrics.value).not.toHaveProperty('probes')

    get.mockClear()
    await dashboard.loadStats(true)
    expect(get.mock.calls.map(([path]) => path)).toEqual(expectedStats)

    get.mockClear()
    await dashboard.refreshAll()
    expect(get.mock.calls.map(([path]) => path)).toEqual(['/healthz', ...expectedStats])
  })

  it('sets metric to error and value to null on initial partial failure without showing 0', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/subscriptions') return { total: 10 }
      if (path === '/api/v1/nodes') throw new Error('Nodes backend crashed')
      return { total: 0 }
    })

    const { metrics, loadStats } = useDashboard()

    await loadStats()

    expect(metrics.value.subscriptions.value).toBe(10)
    expect(metrics.value.subscriptions.status).toBe('success')

    // Nodes failed on initial load: must NOT be 0!
    expect(metrics.value.nodes.value).toBeNull()
    expect(metrics.value.nodes.status).toBe('error')
    expect(metrics.value.nodes.error).toContain('Nodes backend crashed')
    expect(metrics.value.nodes.isStale).toBe(false)
  })

  it('preserves cached value on refresh failure and marks isStale true', async () => {
    let failRules = false
    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/policies/rules') {
        if (failRules) throw new Error('Database locked')
        return { total: 75 }
      }
      return { total: 1 }
    })

    const { metrics, loadStats } = useDashboard()

    // 1. First load succeeds
    await loadStats()
    expect(metrics.value.rules.value).toBe(75)
    expect(metrics.value.rules.status).toBe('success')
    expect(metrics.value.rules.isStale).toBe(false)

    // 2. Refresh fails for rules
    failRules = true
    await loadStats(true) // isRefresh = true

    // Preserved cached value!
    expect(metrics.value.rules.value).toBe(75)
    expect(metrics.value.rules.status).toBe('error')
    expect(metrics.value.rules.error).toContain('Database locked')
    expect(metrics.value.rules.isStale).toBe(true)
  })

  it('discards stale out-of-order stats response', async () => {
    let resolveFirstCall: ((val: any) => void) | null = null

    let callCount = 0
    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/subscriptions') {
        callCount++
        if (callCount === 1) {
          // Slow first call
          return new Promise((resolve) => {
            resolveFirstCall = resolve
          })
        }
        // Fast second call
        return { total: 88 }
      }
      return { total: 1 }
    })

    const { metrics, loadStats } = useDashboard()

    // Dispatch request 1 (slow)
    const p1 = loadStats()

    // Dispatch request 2 (fast)
    const p2 = loadStats(true)
    await p2

    // Request 2 resolved
    expect(metrics.value.subscriptions.value).toBe(88)

    // Now request 1 resolves with outdated data (7)
    if (resolveFirstCall) {
      ;(resolveFirstCall as any)({ total: 7 })
    }
    await p1

    // Outdated request 1 was discarded, value remains 88
    expect(metrics.value.subscriptions.value).toBe(88)
  })

  it('publishes settled sections before a slower section finishes and keeps initial refresh pending', async () => {
    let finishRules!: (result: { total: number }) => void
    vi.spyOn(api, 'get').mockImplementation((path: string) => path === '/api/v1/policies/rules'
      ? new Promise(resolve => { finishRules = resolve })
      : Promise.resolve({ total: 7 }))
    const dashboard = useDashboard()
    const pending = dashboard.loadStats()
    expect(dashboard.isRefreshingStats.value).toBe(true)
    await Promise.resolve()
    expect(dashboard.metrics.value.subscriptions.value).toBe(7)
    expect(dashboard.metrics.value.rules.status).toBe('loading')
    expect(dashboard.isRefreshingStats.value).toBe(true)
    finishRules({ total: 35 })
    await pending
    expect(dashboard.metrics.value.rules.value).toBe(35)
    expect(dashboard.isRefreshingStats.value).toBe(false)
  })

  it.each([
    { total: -1 }, { total: NaN }, { total: Infinity }, { total: 1.2 },
    { total: '40' }, { items: [{}] }, { policy_rules: [{}] },
  ])('does not misrepresent an invalid or paginated response as a total: %j', async (payload) => {
    vi.spyOn(api, 'get').mockResolvedValue(payload)
    const dashboard = useDashboard()
    await dashboard.loadStats()
    expect(dashboard.metrics.value.nodes).toMatchObject({ value: null, status: 'error', isStale: false })
    expect(dashboard.metrics.value.nodes.error).toBe('Invalid response total')
  })

  it('keeps active-subset failures independent of the node total and preserves its stale count', async () => {
    let failSubset = false
    vi.spyOn(api, 'get').mockImplementation(async (_path: string, options?: any) => {
      if (options?.params?.active_only) {
        if (failSubset) throw new Error('Active subset unavailable')
        return { total: 12 }
      }
      return { total: 50 }
    })
    const dashboard = useDashboard()
    await dashboard.loadStats()
    failSubset = true
    await dashboard.loadStats(true)
    expect(dashboard.metrics.value.nodes).toMatchObject({ value: 50, status: 'success', isStale: false })
    expect(dashboard.metrics.value.activeNodes).toMatchObject({ value: 12, status: 'error', isStale: true, error: 'Active subset unavailable' })
  })
})
