// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { api, ApiError } from '../../api/client'
import { setLocale } from '../../locales'
import { useNodes } from './useNodes'
import { normalizeNode, getNodeSpeedBadge, type NodeRecord } from './nodeView'
import NodeSpeedResult from './NodeSpeedResult.vue'
import NodeCompactRow from './NodeCompactRow.vue'

const record = (speed: Record<string, unknown> = {}): NodeRecord => ({
  probe_eligibility: { eligible: true, reason: 'eligible' },
  logical_id: 'node_private', display_name: '香港专线', protocol: 'ss', active: true,
  capabilities: { speed: { verdict: 'available', throughput: 2048, observed_at: '2026-11-15T12:00:00Z', ...speed } },
})
function speedRead(path: string, saved = record(), state = 'succeeded') {
  if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [], tasks: [], draining_run_ids: [] }
  const speed = saved.capabilities?.speed as { verdict: string; throughput?: number; observed_at?: string }
  if (path.endsWith('/observations/speed-observation')) return {
    id: 'speed-observation', probe_run_id: 'run_private', node_logical_id: saved.logical_id,
    kind: 'speed', verdict: speed.verdict, throughput: speed.throughput, observed_at: speed.observed_at,
  }
  if (path.includes('/items?')) return { total: 1, items: [{ id: 'speed-item', run_id: 'run_private', node_logical_id: saved.logical_id,
    kind: 'speed', state: state === 'succeeded' ? 'completed' : state, verdict: speed.verdict,
    observation_id: state === 'succeeded' ? 'speed-observation' : undefined }] }
  if (path.includes('/probes/runs/')) return { id: 'run_private', state }
  return saved
}
beforeEach(() => { setLocale('zh-CN'); vi.spyOn(Date, 'now').mockReturnValue(Date.parse('2026-11-15T12:00:00Z')) })
afterEach(() => { vi.restoreAllMocks(); vi.useRealTimers(); setLocale('zh-CN') })

describe('explicit single-node manual speed', () => {
  it('uses speed-only explicit intent and a fresh key, refreshes persisted node state without changing an unrelated drawer', async () => {
    const hook = useNodes()
    hook.items.value = [normalizeNode(record({ observed_at: '2026-11-14T12:00:00Z' }))]
    hook.selectedNode.value = normalizeNode({ ...record(), logical_id: 'node_other', display_name: '另一节点' })
    const post = vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'run_private', state: 'succeeded' })
    vi.spyOn(api, 'get').mockImplementation(async path => speedRead(path))
    expect(await hook.measureNodeSpeed('node_private')).toEqual({ ok: true })
    expect(post).toHaveBeenCalledWith('/api/v1/probes/runs', {
      manual_speed: true, node_logical_ids: ['node_private'], kinds: ['speed'],
    }, { headers: { 'Idempotency-Key': expect.any(String) } })
    expect(hook.items.value[0]!.capabilityDetails.speed?.throughput).toBe(2048)
    expect(hook.selectedNode.value?.logicalId).toBe('node_other')
    expect(hook.speedingNodeId.value).toBeNull()
    await hook.measureNodeSpeed('node_private')
    expect(post.mock.calls[0]![2]).not.toEqual(post.mock.calls[1]![2])
  })

  it.each([
    ['failed', record()],
    ['cancelled', record()],
    ['expired', record()],
    ['succeeded', record({ verdict: 'error' })],
    ['succeeded', record({ stale: true })],
    ['succeeded', record({ observed_at: '2026-11-14T12:00:00Z' })],
  ])('does not call an old/stale/failed observation successful (%s)', async (state, result) => {
    const hook = useNodes()
    hook.items.value = [normalizeNode(record({ observed_at: '2026-11-14T12:00:00Z' }))]
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'run_private', state })
    vi.spyOn(api, 'get').mockImplementation(async path => speedRead(path, result, state))
    expect((await hook.measureNodeSpeed('node_private')).ok).toBe(false)
    expect(hook.speedingNodeId.value).toBeNull()
  })

  it('polls a queued run and blocks duplicate clicks while a request is active', async () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-11-15T12:00:00Z'))
    const hook = useNodes()
    hook.items.value = [normalizeNode(record({ observed_at: '2026-11-14T12:00:00Z' }))]
    const post = vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'run_private', state: 'queued' })
    const get = vi.spyOn(api, 'get').mockImplementation(async path => speedRead(path))
    const pending = hook.measureNodeSpeed('node_private')
    expect(hook.speedingNodeId.value).toBe('node_private')
    expect((await hook.measureNodeSpeed('node_private')).ok).toBe(false)
    expect(post).toHaveBeenCalledTimes(1)
    // The single speed run is tracked like other probes. Let its POST be
    // accepted before asserting that no polling request has started.
    await Promise.resolve(); await Promise.resolve()
    expect(get).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(1000)
    expect((await pending).ok).toBe(true)
    expect(post).toHaveBeenCalledTimes(1)
    expect(get).toHaveBeenCalledWith('/api/v1/probes/runs/run_private')
    expect(get).toHaveBeenCalledWith('/api/v1/nodes/node_private')
    expect(hook.items.value[0]?.capabilityDetails.speed?.observed_at).toBe('2026-11-15T12:00:00Z')
  })

  it('does not reject a first server observation solely because the browser clock is ahead', async () => {
    const hook = useNodes()
    hook.items.value = [normalizeNode({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'node_private', display_name: 'Fixture', protocol: 'ss', active: true })]
    vi.spyOn(Date, 'now').mockReturnValue(Date.parse('2026-11-15T12:05:00Z'))
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'run_private', state: 'succeeded' })
    vi.spyOn(api, 'get').mockImplementation(async path => speedRead(path))
    expect((await hook.measureNodeSpeed('node_private')).ok).toBe(true)
  })

  it.each(['foreign observation', 'missing item', 'newer unrelated sample'])('rejects %s instead of claiming this speed run succeeded', async boundary => {
    const hook = useNodes()
    hook.items.value = [normalizeNode(record({ observed_at: '2026-11-14T12:00:00Z' }))]
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'run_private', state: 'succeeded' })
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (boundary === 'missing item' && path.includes('/items?')) return { total: 0, items: [] }
      if (path.endsWith('/observations/speed-observation')) {
        const exact = speedRead(path) as Record<string, unknown>
        return boundary === 'foreign observation' ? { ...exact, probe_run_id: 'another-run' }
          : boundary === 'newer unrelated sample' ? { ...exact, observed_at: '2026-11-15T11:00:00Z' } : exact
      }
      return speedRead(path)
    })
    expect((await hook.measureNodeSpeed('node_private')).ok).toBe(false)
  })

  it('uses its own completed speed item even when an unrelated run item failed', async () => {
    const hook = useNodes()
    hook.items.value = [normalizeNode(record({ observed_at: '2026-11-14T12:00:00Z' }))]
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'run_private', state: 'failed' })
    const get = vi.spyOn(api, 'get').mockImplementation(async path => path === '/api/v1/probes/runs/run_private'
      ? { id: 'run_private', state: 'failed' } : speedRead(path))
    expect((await hook.measureNodeSpeed('node_private')).ok).toBe(true)
    expect(get).toHaveBeenCalledWith('/api/v1/probes/runs/run_private/observations/speed-observation')
    expect(hook.items.value[0]?.capabilityDetails.speed?.throughput).toBe(2048)
    await hook.syncPoolStatus()
    expect(get.mock.calls.filter(([path]) => path.includes('/items?'))).toHaveLength(1)
    expect(hook).not.toHaveProperty('probeReports')
  })

  it.each(['succeeded', 'queued'] as const)('refreshes current speed but leaves exact action success unconfirmed after retained-history 404 (%s)', async state => {
    setLocale('en-US')
    vi.useFakeTimers()
    const hook = useNodes()
    hook.items.value = [normalizeNode(record({ observed_at: '2026-11-14T12:00:00Z' }))]
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'run_private', state })
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path.includes('/probes/runs/')) throw new ApiError(404, 'not_found', 'History retired')
      return speedRead(path)
    })
    const pending = hook.measureNodeSpeed('node_private')
    if (state === 'queued') await vi.advanceTimersByTimeAsync(1000)
    const result = await pending
    expect(result).toMatchObject({ ok: false, unconfirmed: true })
    expect(result.error).toContain('could not be confirmed')
    expect(hook.trackedRunsActive.value).toBe(false)
    expect(hook.items.value[0]?.capabilityDetails.speed?.throughput).toBe(2048)
    expect(hook.items.value[0]?.capabilityDetails.speed?.observed_at).toBe('2026-11-15T12:00:00Z')
    expect(hook.speedingNodeId.value).toBeNull()
    expect(get.mock.calls.some(([path]) => path.includes('/observations/'))).toBe(false)
    expect(get).toHaveBeenCalledWith('/api/v1/nodes/node_private')
  })

  it('does not fetch speed items while queued/running, even during background synchronization', async () => {
    vi.useFakeTimers()
    const hook = useNodes()
    hook.items.value = [normalizeNode(record({ observed_at: '2026-11-14T12:00:00Z' }))]
    vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'run_private', state: 'queued' })
    let terminal = false
    const get = vi.spyOn(api, 'get').mockImplementation(async path => speedRead(path, record(), terminal ? 'succeeded' : 'running'))
    const pending = hook.measureNodeSpeed('node_private')
    await vi.advanceTimersByTimeAsync(1000)
    await hook.syncPoolStatus()
    expect(get.mock.calls.some(([path]) => path.includes('/items?') || path.includes('/observations/'))).toBe(false)
    terminal = true
    await vi.advanceTimersByTimeAsync(1000)
    expect((await pending).ok).toBe(true)
    expect(get.mock.calls.filter(([path]) => path.includes('/items?'))).toHaveLength(1)
    expect(get.mock.calls.filter(([path]) => path.includes('/observations/'))).toHaveLength(1)
  })

  it('rejects blank targets and reports request failures without changing old observations into success', async () => {
    const hook = useNodes()
    hook.items.value = [normalizeNode(record())]
    const post = vi.spyOn(api, 'post').mockRejectedValue(new Error('request failed'))
    expect((await hook.measureNodeSpeed('')).ok).toBe(false)
    expect(post).not.toHaveBeenCalled()
    expect((await hook.measureNodeSpeed('node_private')).ok).toBe(false)
    expect(hook.speedingNodeId.value).toBeNull()
  })
})

describe('persisted speed presentation', () => {
  it.each(['failed', 'cancelled', 'expired'] as const)('retains saved speed without a %s run history/progress card and permits retry', async probeRunState => {
    const host = document.createElement('div')
    const probe = vi.fn()
    const app = createApp({ render: () => h(NodeCompactRow, {
      node: normalizeNode(record()), selected: false, probeState: 'idle', probeRunState, onProbeNode: probe,
    }) })
    try {
      app.mount(host)
      await nextTick()
      expect(host.textContent).toContain('2.0 MB/s')
      expect(host.querySelector('[data-testid="node-probe-outcome"]')).toBeNull()
      expect(host.querySelector('[data-testid="node-probe-terminal-state-badge"]')).toBeNull()
      const button = host.querySelector<HTMLButtonElement>('[data-testid="node-card-probe-btn"]')!
      expect(button.disabled).toBe(false)
      button.click()
      expect(probe).toHaveBeenCalledOnce()
    } finally {
      app.unmount()
    }
  })

  it('keeps saved speed and timestamp visible with a separate reason during stale, busy and latest-failed states', async () => {
    for (const [speed, props, expected] of [
      [{}, {}, '2.0 MB/s'],
      [{ stale: true, stale_reason: 'connection_revision_mismatch' }, {}, '连接已变化'],
      [{ stale: true, stale_reason: 'connection_revision_unknown' }, {}, '采样连接版本未确认'],
      [{ stale: true, stale_reason: 'observation_time_invalid' }, {}, '采样时间异常'],
      [{}, { busy: true }, '正在测速'],
      [{}, { failed: true }, '本次测速未取得'],
    ] as const) {
      const host = document.createElement('div')
      const app = createApp({ render: () => h(NodeSpeedResult, { node: normalizeNode(record(speed)), ...props }) })
      app.mount(host); await nextTick()
      expect(host.textContent).toContain(expected)
      expect(host.textContent).toContain('2.0 MB/s')
      expect(host.textContent).not.toContain('已失效')
      expect(host.querySelector('time')?.getAttribute('datetime')).toBe('2026-11-15T12:00:00Z')
      app.unmount()
    }
    expect(getNodeSpeedBadge(record({ stale: true }))).toBeNull()
    expect(getNodeSpeedBadge(record({ verdict: 'error' }))).toBeNull()
  })

  it('shows an explicitly stale positive sample as historical, without treating it as current', async () => {
    const host = document.createElement('div')
    const stale = record({ verdict: 'stale', stale: true, stale_reason: 'probe_marked_stale' })
    const node = normalizeNode(stale)
    const app = createApp({ render: () => h(NodeSpeedResult, { node }) })
    app.mount(host); await nextTick()
    expect(host.textContent).toContain('2.0 MB/s')
    expect(host.textContent).toContain('检测标记为非当前记录')
    expect(host.querySelector('time')?.getAttribute('datetime')).toBe('2026-11-15T12:00:00Z')
    expect(getNodeSpeedBadge(stale)).toBeNull()
    app.unmount()
  })

  it.each([
    ['synthetic_safe_reason', '检测失败 · 未记录具体原因'],
    ['timeout', '检测失败 · 探测连接或响应超时'],
  ])('shows the previous usable sample separately from a later failed attempt (%s)', async (reason, failure) => {
    const host = document.createElement('div')
    const node = normalizeNode(record({ verdict: 'error', reason, summary: 'synthetic_private_summary', throughput: undefined, observed_at: '2026-12-01T12:00:00Z', previous_speed: {
      throughput: 2048, observed_at: '2026-11-15T12:00:00Z', stale_reason: 'latest_attempt_not_usable',
    } }))
    const app = createApp({ render: () => h(NodeSpeedResult, { node }) })
    app.mount(host); await nextTick()
    expect(host.textContent).toContain('2.0 MB/s')
    expect(host.textContent).toContain('显示此前可用采样')
    expect(host.querySelector('[data-testid="node-speed-qualification"]')?.textContent).toBe(`· 显示此前可用采样；${failure}`)
    expect(host.textContent).not.toContain('synthetic_safe_reason')
    expect(host.textContent).not.toContain('synthetic_private_summary')
    expect(host.querySelector('time')?.getAttribute('datetime')).toBe('2026-11-15T12:00:00Z')
    expect(getNodeSpeedBadge(node)).toBeNull()
    app.unmount()
  })

  it.each([undefined, 0, -1, NaN, Infinity, '2048'])('does not display invalid throughput %s as saved speed', async throughput => {
    const host = document.createElement('div')
    const app = createApp({ render: () => h(NodeSpeedResult, { node: normalizeNode(record({ throughput })) }) })
    app.mount(host); await nextTick()
    expect(host.textContent).not.toContain('MB/s')
    expect(host.textContent).toContain('不可用')
    app.unmount()
  })

  it('keeps platform expansion distinct, keyboard accessible, and manual speed a separate emitted action', async () => {
    const host = document.createElement('div')
    const speed = vi.fn(), inspect = vi.fn()
    const app = createApp({ render: () => h(NodeCompactRow, {
      node: normalizeNode(record()), selected: false, probeState: 'idle',
      onSpeedNode: speed, onOpenDetail: inspect,
    }) })
    app.mount(host); await nextTick()
    expect(host.textContent).not.toContain('node_private')
    const toggle = host.querySelector<HTMLButtonElement>('[data-testid="node-platform-details-toggle"]')!
    expect(toggle.getAttribute('aria-expanded')).toBe('false')
    toggle.click(); await nextTick()
    expect(toggle.getAttribute('aria-expanded')).toBe('true')
    expect(host.querySelector('[data-testid="node-platform-details-expanded"]')?.textContent).toContain('平台能力详情')
    host.querySelector<HTMLButtonElement>('[data-testid="node-card-speed-btn"]')!.click()
    expect(speed).toHaveBeenCalledOnce()
    expect(inspect).not.toHaveBeenCalled()
    toggle.click(); await nextTick()
    expect(host.querySelector('[data-testid="node-platform-details-expanded"]')).toBeNull()
    app.unmount()
  })
})
