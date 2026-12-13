// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { api, ApiError } from '../../api/client'
import { setLocale } from '../../locales'
import NodeCompactRow from './NodeCompactRow.vue'
import NodesView from './NodesView.vue'
import { normalizeNode, nodeProbeEligibility, type NodeRecord } from './nodeView'
import { useNodes } from './useNodes'

const eligible = { eligible: true, reason: 'eligible' } as const
const removed = { eligible: false, reason: 'out_of_inventory' } as const
const record = (id = 'node-a', changes: Partial<NodeRecord> = {}): NodeRecord => ({
  logical_id: id, display_name: id, protocol: 'ss', active: true, probe_eligibility: eligible,
  connection_revision: 1, server: 'initial.example', port: 443,
  credentials: { password: 'synthetic-fixture', method: 'aes-128-gcm' },
  health_status: 'healthy', capabilities: { baseline: { verdict: 'available', latency_ms: 23, observed_at: '2026-12-01T12:00:00Z' } },
  ...changes,
})
const page = (items: NodeRecord[]) => ({ items, page: 1, page_size: 100, total: items.length })
const pool = { probing_node_ids: [], queued_node_ids: [] }
function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: Error) => void
  const promise = new Promise<T>((done, fail) => { resolve = done; reject = fail })
  return { promise, resolve, reject }
}
let app: App | undefined
let host: HTMLDivElement
beforeEach(() => {
  setLocale('en-US'); host = document.createElement('div'); document.body.appendChild(host)
  HTMLDialogElement.prototype.showModal = function () { this.setAttribute('open', '') }
  HTMLDialogElement.prototype.close = function () { this.removeAttribute('open') }
})
afterEach(() => { app?.unmount(); app = undefined; host.remove(); vi.restoreAllMocks(); vi.unstubAllGlobals(); setLocale('zh-CN') })
function mountRow(nodes: ReturnType<typeof useNodes>) {
  app = createApp({ render: () => h(NodeCompactRow, { node: nodes.items.value[0]!, selected: false, probeState: 'idle' }) })
  app.mount(host)
}
function expectDisabled() {
  for (const id of ['node-card-probe-btn', 'node-card-speed-btn', 'node-checkbox-node-a']) {
    expect(host.querySelector<HTMLButtonElement>(`[data-testid="${id}"]`)?.disabled, id).toBe(true)
  }
}

describe('canonical node admission, independent of connection cache and health', () => {
  it('keeps confirmed row content and actions stable through repeated pending ordinary polls and detail reads', async () => {
    const nodes = useNodes()
    nodes.items.value = [normalizeNode(record())]
    nodes.selectedNode.value = nodes.items.value[0]!
    let list = deferred<ReturnType<typeof page>>()
    let detail = deferred<NodeRecord>()
    vi.spyOn(api, 'get').mockImplementation(path => {
      if (path === '/api/v1/probes/pool') return Promise.resolve(pool)
      if (path === '/api/v1/nodes') return list.promise
      return detail.promise
    })
    mountRow(nodes)
    const stableText = host.textContent
    for (let poll = 0; poll < 4; poll++) {
      list = deferred<ReturnType<typeof page>>()
      const reading = nodes.syncNodes()
      await Promise.resolve(); await nextTick()
      expect(host.textContent).toBe(stableText)
      expect(host.querySelector('[data-testid="node-eligibility"]')).toBeNull()
      expect(host.querySelector<HTMLButtonElement>('[data-testid="node-card-probe-btn"]')?.disabled).toBe(false)
      expect(nodes.selectedNode.value?.probeEligibility).toEqual(eligible)
      list.resolve(page([record()]))
      await reading; await nextTick()
      expect(host.textContent).toBe(stableText)
      detail = deferred<NodeRecord>()
      const inspecting = nodes.fetchNodeDetail('node-a')
      await nextTick()
      expect(host.textContent).toBe(stableText)
      detail.resolve(record())
      await inspecting; await nextTick()
      expect(host.textContent).toBe(stableText)
    }
    list = deferred<ReturnType<typeof page>>()
    const failing = nodes.syncNodes()
    await Promise.resolve()
    list.reject(new Error('synthetic refresh offline'))
    await failing; await nextTick()
    expectDisabled()
    expect(nodes.error.value).toContain('synthetic refresh offline')
  })
  it.each([
    ['missing', undefined], ['null', null], ['array', []], ['string boolean', { eligible: 'true', reason: 'eligible' }],
    ['contradictory reason', { eligible: true, reason: 'out_of_inventory' }],
    ['contradictory eligibility', { eligible: false, reason: 'eligible' }], ['unknown reason', { eligible: false, reason: 'future' }],
  ])('fails closed at the API boundary for %s eligibility without fabricating a health failure', async (_name, value) => {
    // Deliberately malformed HTTP data, not a typed happy-path fixture.
    const raw: Record<string, unknown> = { ...record(), probe_eligibility: value }
    if (value === undefined) delete raw.probe_eligibility
    vi.spyOn(api, 'get').mockImplementation(async path => path === '/api/v1/probes/pool' ? pool : { items: [raw], total: 1, page: 1 })
    const post = vi.spyOn(api, 'post')
    const nodes = useNodes()
    await nodes.load()
    mountRow(nodes)
    expectDisabled()
    expect(host.textContent).toContain('unconfirmed')
    const reason = host.querySelector('[data-testid="node-eligibility"]')!
    expect(reason.getAttribute('aria-label')).toBe('Probe eligibility is unconfirmed. Reload to retry.')
    expect(reason.getAttribute('title')).toBe(reason.getAttribute('aria-label'))
    expect(host.querySelector('[data-testid="node-health-badge"]')?.textContent).toContain('Healthy')
    expect((await nodes.probeNodesBatch(['node-a'])).ok).toBe(false)
    expect((await nodes.measureNodeSpeed('node-a')).ok).toBe(false)
    expect(post).not.toHaveBeenCalled()
    expect(nodes.items.value[0]).toMatchObject({ healthStatus: 'healthy', latencyMs: 23, probeEligibility: { eligible: false, reason: 'unconfirmed' } })
  })

  it('disables while rereading, keeps a failed read unconfirmed, and recovers only on an explicit successful reread', async () => {
    const nodes = useNodes()
    nodes.items.value = [normalizeNode(record())]
    nodes.selectedNode.value = nodes.items.value[0]!
    mountRow(nodes)
    const pending = deferred<NodeRecord>()
    const get = vi.spyOn(api, 'get').mockReturnValueOnce(pending.promise).mockResolvedValue(record())
    const post = vi.spyOn(api, 'post')
    const reading = nodes.rereadProbeTargets(['node-a'])
    await nextTick()
    expectDisabled()
    pending.reject(new Error('synthetic detail offline'))
    await reading
    await nextTick()
    expectDisabled()
    expect(nodes.selectedNode.value?.probeEligibility.reason).toBe('unconfirmed')
    expect((await nodes.probeSingleNode('node-a')).ok).toBe(false)
    expect(post).not.toHaveBeenCalled()
    await nodes.rereadProbeTargets(['node-a'])
    await nextTick()
    expect(nodeProbeEligibility(nodes.selectedNode.value).eligible).toBe(true)
    expect(host.querySelector<HTMLButtonElement>('[data-testid="node-card-probe-btn"]')?.disabled).toBe(false)
    expect(get).toHaveBeenCalledTimes(2)
  })

  it.each(['list', 'detail'] as const)('retains the newer saved connection but adopts newer canonical removed qualification from a %s read', async channel => {
    const nodes = useNodes()
    nodes.items.value = [normalizeNode(record())]
    nodes.selectedNode.value = nodes.items.value[0]!
    vi.spyOn(api, 'patch').mockResolvedValue(record('node-a', { connection_revision: 3, server: 'saved.example' }))
    expect((await nodes.updateNodeConnection('node-a', { server: 'saved.example' })).ok).toBe(true)
    const staleConnection = record('node-a', { connection_revision: 1, probe_eligibility: removed })
    vi.spyOn(api, 'get').mockImplementation(async path => path === '/api/v1/probes/pool' ? pool : path === '/api/v1/nodes' ? page([staleConnection]) : staleConnection)
    if (channel === 'list') await nodes.load()
    else await nodes.fetchNodeDetail('node-a')
    mountRow(nodes)
    expectDisabled()
    for (const node of [nodes.items.value[0], nodes.selectedNode.value]) {
      expect(node).toMatchObject({ connectionRevision: 3, connection: { server: 'saved.example' }, probeEligibility: removed })
    }
    expect(host.textContent).toContain('Removed from current inventory')
    const post = vi.spyOn(api, 'post')
    expect((await nodes.probeNodesBatch(['node-a'])).ok).toBe(false)
    expect(post).not.toHaveBeenCalled()
  })

  it('does not let a late older detail response re-enable a newer removed qualification', async () => {
    const old = deferred<NodeRecord>()
    const requested = deferred<void>()
    let reads = 0
    vi.spyOn(api, 'get').mockImplementation(async () => {
      if (++reads === 1) { requested.resolve(); return old.promise }
      return record('node-a', { probe_eligibility: removed })
    })
    const nodes = useNodes()
    nodes.items.value = [normalizeNode(record())]
    const reading = nodes.fetchNodeDetail('node-a')
    await requested.promise
    await nodes.rereadProbeTargets(['node-a'])
    old.resolve(record())
    await reading
    mountRow(nodes)
    expectDisabled()
    expect(nodes.items.value[0]?.probeEligibility).toEqual(removed)
    expect(reads).toBe(2)
  })

  it('blocks the complete mixed selection before submission instead of silently submitting its eligible subset', async () => {
    const nodes = useNodes()
    nodes.items.value = [normalizeNode(record('node-a')), normalizeNode(record('node-b', { probe_eligibility: removed }))]
    const post = vi.spyOn(api, 'post')
    const result = await nodes.probeNodesBatch(['node-a', 'node-b'])
    expect(result).toMatchObject({ ok: false, error: expect.stringContaining('Removed from current inventory') })
    expect(post).not.toHaveBeenCalled()
    expect(nodes.probeStates.value).toEqual({})
    expect(nodes.trackedRunsActive.value).toBe(false)
    expect(nodes.items.value.map(node => node.healthStatus)).toEqual(['healthy', 'healthy'])
  })

  it.each(['list-first', 'detail-first'] as const)('racing flat 422 rereads the whole batch once, does not resubmit or let an older list re-enable it (%s)', async order => {
    const nodes = useNodes()
    nodes.items.value = ['node-a', 'node-b'].map(id => normalizeNode(record(id)))
    const list = deferred<ReturnType<typeof page>>()
    const detail = deferred<NodeRecord>()
    const listRequested = deferred<void>(), detailRequested = deferred<void>()
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/nodes') { listRequested.resolve(); return list.promise }
      if (path === '/api/v1/nodes/node-a') return record('node-a')
      if (path === '/api/v1/nodes/node-b') { detailRequested.resolve(); return detail.promise }
      throw new Error(`Unexpected reread: ${path}`)
    })
    const post = vi.spyOn(api, 'post').mockRejectedValue(new ApiError(422, 'invalid_probe_target', 'synthetic removed target'))
    const submission = nodes.probeNodesBatch(['node-a', 'node-b'], ['baseline'])
    await Promise.all([listRequested.promise, detailRequested.promise])
    expect(nodes.submittingProbes.value).toBe(true)
    expect((await nodes.probeNodesBatch(['node-a', 'node-b'])).ok).toBe(false)
    if (order === 'list-first') {
      list.resolve(page([record('node-a'), record('node-b')]))
      await nextTick()
      detail.resolve(record('node-b', { probe_eligibility: removed }))
    } else {
      detail.resolve(record('node-b', { probe_eligibility: removed }))
      await nextTick()
      list.resolve(page([record('node-a'), record('node-b')]))
    }
    expect(await submission).toMatchObject({ ok: false, error: expect.stringContaining('Not probed') })
    expect(nodes.items.value.find(node => node.logicalId === 'node-b')?.probeEligibility).toEqual(removed)
    expect(nodes.probeSubmissionErrors.value['node-b']).toContain('Not probed')
    expect(nodes.probeStates.value).toEqual({})
    expect(nodes.trackedRunsActive.value).toBe(false)
    expect(nodes.items.value.every(node => node.healthStatus === 'healthy' && node.latencyMs === 23)).toBe(true)
    expect(nodes.pendingProbeIds.value.size).toBe(0)
    expect((await nodes.probeNodesBatch(['node-a', 'node-b'])).ok).toBe(false)
    expect(nodes.probeSubmissionErrors.value['node-a']).toContain('Not probed')
    expect(nodes.probeSubmissionErrors.value['node-b']).toContain('Not probed')
    expect(post).toHaveBeenCalledTimes(1)
    expect(post).toHaveBeenCalledWith('/api/v1/probes/runs', expect.objectContaining({ node_logical_ids: ['node-a', 'node-b'], kinds: ['baseline'] }), expect.anything())
    expect(get.mock.calls.map(([path]) => path).sort()).toEqual(['/api/v1/nodes', '/api/v1/nodes/node-a', '/api/v1/nodes/node-b'])
  })

  it.each(['response', 'error'] as const)('updates an open drawer from idle inventory snapshots without replacing its draft/history after a late result %s', async lateOutcome => {
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
    const at = '2026-12-02T12:00:00Z'
    const original = record('node-a', { capabilities: {
      baseline: { verdict: 'available', latency_ms: 23, observed_at: at },
      ip_risk: { verdict: 'available', risk_score: '0', network_class: 'residential', observed_at: at },
    } })
    const changed = record('node-a', { connection_revision: 2, server: 'new.example', health_status: 'unknown', capabilities: {
      baseline: { verdict: 'available', latency_ms: 23, stale: true, observed_at: at },
      ip_risk: { verdict: 'available', risk_score: '0', network_class: 'residential', stale: true, observed_at: at },
    } })
    const checked = record('node-a', { connection_revision: 2, server: 'new.example', capabilities: {
      baseline: { verdict: 'available', latency_ms: 87, observed_at: '2026-12-02T12:30:00Z' },
      ip_risk: { verdict: 'available', risk_score: '90', network_class: 'datacenter', anonymizer_traits: ['vpn'], observed_at: '2026-12-02T12:30:00Z' },
    } })
    const late = deferred<NodeRecord>(), requested = deferred<void>()
    let current = original, detailReads = 0
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/nodes') return page([current])
      if (path === '/api/v1/probes/pool') return pool
      if (path === '/api/v1/nodes/node-a') {
        if (++detailReads === 1) return original
        requested.resolve(); return late.promise
      }
      if (path === '/api/v1/nodes/node-a/source-history') return {
        attribution_status: 'historical_verified', current_sources: [],
        history: [{ source_label: 'History stays attached', relation_state: 'verified', cause: 'legacy_import', evidence_kind: 'fixture', source_deleted: false }],
      }
      throw new Error(`Unexpected ${path}`)
    })
    const post = vi.spyOn(api, 'post'), patch = vi.spyOn(api, 'patch')
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/nodes', component: NodesView }] })
    await router.push('/nodes?node=node-a')
    app = createApp(NodesView); app.use(router); app.mount(host); await router.isReady()
    const drawer = () => document.body.querySelector<HTMLElement>('[data-testid="node-detail-drawer"]')!
    await vi.waitFor(() => expect(drawer()?.textContent).toContain('History stays attached'))
    expect(drawer().querySelector('[data-testid="node-drawer-risk-type"]')?.textContent).toContain('Residential')
    const draft = drawer().querySelector<HTMLInputElement>('[data-testid="node-server-input"]')!
    await vi.waitFor(() => expect(draft.value).toBe('initial.example'))
    draft.value = 'unsaved-draft.example'; draft.dispatchEvent(new Event('input', { bubbles: true })); await nextTick()
    host.querySelector<HTMLInputElement>('[data-testid="node-checkbox-node-a"]')!.click(); await nextTick()
    const selectionReview = host.querySelector('[data-testid="node-selection-review"]')!
    expect(selectionReview).not.toBeNull()
    expect(selectionReview.textContent).not.toContain('never silently omitted')
    host.querySelector<HTMLButtonElement>('[data-testid="node-reread-selection"]')!.click()
    await requested.promise
    current = changed
    host.querySelector<HTMLButtonElement>('button[aria-label="Refresh"]')!.click()
    await vi.waitFor(() => {
      expect(drawer().querySelector('[data-testid="node-current-connection-revision"]')).toBeNull()
      expect(drawer().textContent).not.toContain('Current connection revision')
      expect(drawer().querySelector('[data-testid="node-baseline-not-current"]')?.textContent).toBe('Probe again to confirm the current status')
      expect(drawer().querySelector('[data-testid="node-drawer-health-badge"]')?.textContent).toContain('Unknown')
      expect(drawer().querySelector('[data-testid="node-drawer-latency-badge"]')?.textContent).toContain('Latency: --')
      expect(drawer().querySelector('[data-testid="node-drawer-latency-badge"]')?.textContent).not.toContain('23 ms')
      expect(host.querySelector('[data-testid="node-latency-badge"]')?.textContent).toContain('—')
      expect(drawer().querySelector('[data-testid="node-drawer-risk-type"]')?.textContent).toContain('Unknown')
      expect(drawer().textContent).not.toContain('Low risk (0)')
      expect(host.querySelector('[data-testid="node-risk-badge"]')?.textContent).toContain('Unknown risk')
    })
    if (lateOutcome === 'error') late.reject(new Error('older result offline'))
    else late.resolve(original)
    await vi.waitFor(() => expect(host.querySelector<HTMLButtonElement>('[data-testid="node-reread-selection"]')?.disabled).toBe(false))
    expect(drawer().querySelector('[data-testid="node-drawer-risk-type"]')?.textContent).toContain('Unknown')
    expect(drawer().querySelector('[data-testid="node-current-connection-revision"]')).toBeNull()
    expect(drawer().querySelector('[data-testid="node-baseline-not-current"]')?.textContent).toBe('Probe again to confirm the current status')
    current = checked
    host.querySelector<HTMLButtonElement>('button[aria-label="Refresh"]')!.click()
    await vi.waitFor(() => {
      expect(drawer().textContent).toContain('High risk (90)')
      expect(drawer().querySelector('[data-testid="node-drawer-risk-type"]')?.textContent).toContain('Datacenter/server · VPN')
      expect(drawer().querySelector('[data-testid="node-drawer-latency-badge"]')?.textContent).toContain('87')
      expect(host.querySelector('[data-testid="node-risk-badge"]')?.textContent).toContain('High risk (90)')
      expect(drawer().querySelector('[data-testid="node-baseline-not-current"]')).toBeNull()
    })
    expect(drawer().querySelector<HTMLInputElement>('[data-testid="node-server-input"]')?.value).toBe('unsaved-draft.example')
    expect(drawer().querySelector('[data-testid="node-connection-dirty"]')).not.toBeNull()
    expect(drawer().textContent).toContain('History stays attached')
    expect(drawer().querySelector('[data-testid="node-detail-stale-banner"]')).toBeNull()
    expect(get.mock.calls.filter(([path]) => path.endsWith('/source-history'))).toHaveLength(1)
    expect(post).not.toHaveBeenCalled(); expect(patch).not.toHaveBeenCalled()
  })

  it('lets an ineligible selected row be removed individually while keeping other selections and blocking new selection/probes', async () => {
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} })
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/nodes') return page([record('node-a'), record('node-b')])
      if (path === '/api/v1/nodes/node-a') return record('node-a', { probe_eligibility: removed })
      if (path === '/api/v1/nodes/node-b') return record('node-b')
      if (path === '/api/v1/probes/schedule') return { enabled: false, kinds: ['baseline'] }
      if (path === '/api/v1/probes/pool') return pool
      throw new Error(`Unexpected ${path}`)
    })
    const post = vi.spyOn(api, 'post')
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/nodes', component: NodesView }] })
    await router.push('/nodes')
    app = createApp(NodesView); app.use(router); app.mount(host); await router.isReady()
    const checkbox = (id: string) => host.querySelector<HTMLInputElement>(`[data-testid="node-checkbox-${id}"]`)!
    await vi.waitFor(() => expect(checkbox('node-b')).not.toBeNull())
    checkbox('node-a').click(); checkbox('node-b').click(); await nextTick()
    host.querySelector<HTMLButtonElement>('[data-testid="node-reread-selection"]')!.click()
    const row = () => checkbox('node-a').closest('[data-testid="node-card"]')!
    await vi.waitFor(() => expect(row().querySelector('[data-testid="node-eligibility"]')?.textContent).toContain('Removed from current inventory'))
    expect(checkbox('node-a').checked).toBe(true)
    expect(checkbox('node-a').disabled).toBe(false)
    expect(row().querySelector<HTMLButtonElement>('[data-testid="node-card-probe-btn"]')?.disabled).toBe(true)
    expect(row().querySelector<HTMLButtonElement>('[data-testid="node-card-speed-btn"]')?.disabled).toBe(true)
    host.querySelector<HTMLButtonElement>('[data-testid="probe-selected-btn"]')!.click()
    await vi.waitFor(() => expect(document.querySelector('[data-testid="confirm-probe-selected-modal"]')?.hasAttribute('open')).toBe(true))
    document.querySelector<HTMLButtonElement>('[data-testid="confirm-probe-selected-modal"] [data-testid="confirm-modal-confirm"]')!.click()
    await nextTick()
    expect(post).not.toHaveBeenCalled()
    checkbox('node-a').click(); await nextTick()
    expect(checkbox('node-a').checked).toBe(false)
    expect(checkbox('node-a').disabled).toBe(true)
    expect(checkbox('node-b').checked).toBe(true)
    checkbox('node-a').click(); await nextTick()
    expect(checkbox('node-a').checked).toBe(false)
    expect(host.querySelector('[data-testid="selected-count-badge"]')?.textContent).toContain('1')
    expect(post).not.toHaveBeenCalled()
  })

  it('opens a removed active deep link as history, without inventing inventory membership or permitting probe/speed', async () => {
    const historical = record('node-a', { active: true, probe_eligibility: removed })
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/nodes') return page([])
      if (path === '/api/v1/nodes/node-a') return { node: historical, sources: [] }
      if (path === '/api/v1/probes/pool') return pool
      return { items: [], total: 0 }
    })
    const post = vi.spyOn(api, 'post')
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/nodes', component: NodesView }] })
    await router.push('/nodes?node=node-a')
    app = createApp(NodesView)
    app.use(router)
    app.mount(host)
    await router.isReady()
    await vi.waitFor(() => expect(document.body.querySelector('[data-testid="node-detail-drawer"]')?.textContent).toContain('Removed from current inventory'))
    expect(host.querySelectorAll('[data-testid="node-card"]')).toHaveLength(0)
    const probe = document.body.querySelector<HTMLButtonElement>('[data-testid="node-probe-btn"]')
    expect(probe?.disabled).toBe(true)
    expect(document.body.querySelector<HTMLButtonElement>('[data-testid="node-drawer-speed-btn"]')?.disabled).toBe(true)
    probe?.click()
    expect(post).not.toHaveBeenCalled()
  })
})
