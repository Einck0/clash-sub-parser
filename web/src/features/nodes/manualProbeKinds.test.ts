// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, effectScope, h, nextTick, type EffectScope } from 'vue'
import { api, ApiError } from '../../api/client'
import { setLocale } from '../../locales'
import { toastStore } from '../../ui/toast'
import { useNodes } from './useNodes'
import { normalizeNode, type NodeRecord } from './nodeView'
import NodesView from './NodesView.vue'
import NodeDetailDrawer from './NodeDetailDrawer.vue'
import type { ProbeKind } from '../probes/probeTypes'

const record = (id = 'node-a'): NodeRecord => ({ logical_id: id, display_name: id, protocol: 'ss', active: true,
  connection_revision: 1, probe_eligibility: { eligible: true, reason: 'eligible' } })
const allKinds: ProbeKind[] = ['baseline', 'geo', 'ai', 'streaming', 'ip_risk', 'speed']
function deferred<T>() { let resolve!: (value: T) => void; const promise = new Promise<T>(done => { resolve = done }); return { promise, resolve } }
let scope: EffectScope
let app: ReturnType<typeof createApp> | undefined
let host: HTMLDivElement
beforeEach(() => {
  scope = effectScope(); setLocale('en-US'); toastStore.clear()
  host = document.createElement('div'); document.body.append(host)
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as any
  HTMLDialogElement.prototype.showModal = function () { this.setAttribute('open', '') }
  HTMLDialogElement.prototype.close = function () { this.removeAttribute('open'); this.dispatchEvent(new Event('close')) }
})
afterEach(() => { app?.unmount(); app = undefined; scope.stop(); host.remove(); vi.restoreAllMocks(); setLocale('zh-CN'); toastStore.clear() })
function hook() {
  const nodes = scope.run(() => useNodes())!
  nodes.items.value = [normalizeNode(record()), normalizeNode(record('node-b'))]
  return nodes
}
function click(id: string) { document.querySelector<HTMLButtonElement>(`[data-testid="${id}"]`)!.click() }
async function openConfirmation(id: string) {
  await vi.waitFor(() => expect(host.querySelector<HTMLDialogElement>(`[data-testid="${id}"]`)?.open).toBe(true))
  return host.querySelector<HTMLDialogElement>(`[data-testid="${id}"]`)!
}
async function confirm(id: string) {
  const dialog = await openConfirmation(id)
  dialog.querySelector<HTMLButtonElement>('[data-testid="confirm-modal-confirm"]')!.click()
}

describe('manual kind contract before admission', () => {
  it('rereads saved kinds for every default submission, including speed while automatic scheduling is disabled', async () => {
    const nodes = hook()
    let kinds: ProbeKind[] = ['baseline', 'geo', 'streaming', 'ai', 'ip_risk']
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      expect(path).toBe('/api/v1/probes/schedule')
      return { enabled: false, kinds }
    })
    const post = vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'fixture', state: 'queued' })
    expect((await nodes.probeNodesBatch(['node-a'])).ok).toBe(true)
    expect(post.mock.calls[0]?.[1]).toMatchObject({ kinds, node_logical_ids: ['node-a'], target: 'selected' })
    kinds = ['ai', 'speed']
    expect((await nodes.probeNodesBatch([], undefined, 'all')).ok).toBe(true)
    expect(post.mock.calls[1]?.[1]).toEqual({ target: 'all', config_revision: '', node_logical_ids: [], kinds: ['ai', 'speed'] })
    expect(get).toHaveBeenCalledTimes(2)
    expect(new Headers(post.mock.calls[0]?.[2]?.headers).get('Idempotency-Key')).not.toBe(new Headers(post.mock.calls[1]?.[2]?.headers).get('Idempotency-Key'))
  })

  it.each([null, {}, { kinds: [] }, { kinds: 'ai' }, { kinds: ['ai', 'future'] }, { kinds: ['ai', null] }, { kinds: ['ai', 'ai'] }, new Error('offline')])('rejects incomplete settings without fallback, and a later read unblocks (%j)', async invalid => {
    const nodes = hook()
    const get = vi.spyOn(api, 'get')
    if (invalid instanceof Error) get.mockRejectedValueOnce(invalid)
    else get.mockResolvedValueOnce(invalid)
    get.mockResolvedValue({ enabled: false, kinds: ['ip_risk'] })
    const post = vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'retry', state: 'queued' })
    expect(await nodes.probeNodesBatch(['node-a'])).toMatchObject({ ok: false, error: expect.stringContaining('No probe submitted') })
    expect(nodes.probeSubmissionErrors.value['node-a']).toContain('No probe submitted')
    expect(post).not.toHaveBeenCalled()
    expect(nodes.globalProbeKinds.value).toEqual([])
    expect(nodes.submittingProbes.value).toBe(false)
    expect((await nodes.probeNodesBatch(['node-a'])).ok).toBe(true)
    expect(post.mock.calls[0]?.[1]).toMatchObject({ kinds: ['ip_risk'] })
  })

  it('freezes the explicit IDs, rejects duplicate clicks, and rechecks the entire selection after reading', async () => {
    const nodes = hook(), settings = deferred<{ kinds: ProbeKind[] }>()
    vi.spyOn(api, 'get').mockReturnValue(settings.promise)
    const post = vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'fixture', state: 'queued' })
    const ids = ['node-a']
    const first = nodes.probeNodesBatch(ids)
    ids.push('node-b')
    expect(nodes.submittingProbes.value).toBe(true)
    expect((await nodes.probeNodesBatch(['node-b'])).ok).toBe(false)
    settings.resolve({ kinds: ['ai'] })
    expect((await first).ok).toBe(true)
    expect(post.mock.calls[0]?.[1]).toMatchObject({ node_logical_ids: ['node-a'], kinds: ['ai'] })
    const later = deferred<{ kinds: ProbeKind[] }>()
    vi.mocked(api.get).mockReturnValue(later.promise)
    const second = nodes.probeNodesBatch(['node-a', 'node-b'])
    nodes.items.value[1]!.probeEligibility = { eligible: false, reason: 'out_of_inventory' }
    later.resolve({ kinds: ['speed'] })
    expect((await second).ok).toBe(false)
    expect(post).toHaveBeenCalledTimes(1)
  })

  it('does not submit after disposal, or adopt a superseded settings response', async () => {
    const nodes = hook(), old = deferred<{ kinds: ProbeKind[] }>()
    const get = vi.spyOn(api, 'get').mockReturnValueOnce(old.promise).mockResolvedValue({ kinds: ['ai'] })
    const first = nodes.fetchGlobalScheduleKinds().catch(error => error)
    expect(await nodes.fetchGlobalScheduleKinds()).toEqual(['ai'])
    old.resolve({ kinds: ['speed'] })
    expect(await first).toBeInstanceOf(Error)
    expect(nodes.globalProbeKinds.value).toEqual(['ai'])
    const pending = deferred<{ kinds: ProbeKind[] }>()
    get.mockReturnValue(pending.promise)
    const post = vi.spyOn(api, 'post')
    const request = nodes.probeNodesBatch(['node-a'])
    scope.stop(); pending.resolve({ kinds: ['baseline'] })
    expect((await request).ok).toBe(false)
    expect(post).not.toHaveBeenCalled()
  })

  it.each(allKinds)('submits detail %s only, without reading defaults or adding unrelated kinds', async kind => {
    const nodes = hook()
    const get = vi.spyOn(api, 'get')
    const post = vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'single', state: 'queued' })
    expect((await nodes.probeNodeKind('node-a', kind)).ok).toBe(true)
    expect(post.mock.calls[0]?.[1]).toEqual(kind === 'speed'
      ? { manual_speed: true, node_logical_ids: ['node-a'], kinds: ['speed'] }
      : { target: 'selected', config_revision: '', node_logical_ids: ['node-a'], kinds: [kind] })
    expect(get).not.toHaveBeenCalled()
  })
})

function pageFixture() {
  let kinds: ProbeKind[] = ['baseline']
  let schedule: (() => Promise<unknown>) | undefined
  const post = vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'page-run', state: 'queued' })
  const get = vi.spyOn(api, 'get').mockImplementation(async path => {
    if (path === '/api/v1/probes/schedule') return schedule ? schedule() : { enabled: false, kinds }
    if (path === '/api/v1/nodes') return { items: [record()], total: 1, page: 1, page_size: 50 }
    if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [] }
    if (path === '/api/v1/nodes/node-a') return { node: record() }
    if (path.endsWith('/source-history')) return { attribution_status: 'unknown', current_sources: [], history: [] }
    if (path === '/api/v1/probes/runs/page-run') return { id: 'page-run', state: 'queued' }
    return { items: [], total: 0 }
  })
  return { post, get, kinds(value: ProbeKind[]) { kinds = value }, schedule(value: () => Promise<unknown>) { schedule = value } }
}
async function mountPage() {
  app = createApp({ render: () => h(NodesView) }); app.mount(host)
  await vi.waitFor(() => expect(host.querySelector('[data-testid="node-checkbox-node-a"]')).not.toBeNull())
}

describe('real manual actions and confirmation snapshots', () => {
  it.each([
    ['selected', 'probe-selected-btn', 'confirm-probe-selected-modal'],
    ['single', 'node-card-probe-btn', 'confirm-probe-single-modal'],
    ['all', 'probe-all-btn', 'confirm-probe-all-modal'],
  ] as const)('opens %s confirmation only after settings resolve and consumes its frozen intent once', async (action, entryId, modalId) => {
    const fixture = pageFixture(), settings = deferred<unknown>(), requested = deferred<void>()
    const accepted = deferred<{ run_id: string; state: 'queued' }>()
    fixture.schedule(() => { requested.resolve(); return settings.promise })
    fixture.post.mockReturnValue(accepted.promise)
    await mountPage()
    if (action === 'selected') { click('node-checkbox-node-a'); await nextTick() }
    click(entryId)
    await requested.promise
    await vi.waitFor(() => expect(host.querySelector('[data-testid="manual-kinds-loading"]')).not.toBeNull())
    const modal = host.querySelector<HTMLDialogElement>(`[data-testid="${modalId}"]`)!
    expect(modal.open).toBe(false)
    expect(host.querySelector<HTMLButtonElement>(`[data-testid="${entryId}"]`)?.disabled).toBe(true)
    expect(fixture.post).not.toHaveBeenCalled()
    const kinds: ProbeKind[] = ['ai', 'speed']
    settings.resolve({ enabled: false, kinds })
    await openConfirmation(modalId)
    expect(modal.textContent).toContain('AI')
    expect(modal.textContent).toContain('5 MiB')
    // Neither external array edits nor the next operation's settings can alter consent.
    kinds.splice(0, kinds.length, 'ip_risk')
    fixture.schedule(async () => ({ kinds: ['geo'] }))
    if (action === 'selected') { click('node-checkbox-node-a'); await nextTick() }
    const button = modal.querySelector<HTMLButtonElement>('[data-testid="confirm-modal-confirm"]')!
    button.click(); button.click()
    expect(fixture.post).toHaveBeenCalledTimes(1)
    expect(fixture.post.mock.calls[0]?.[1]).toMatchObject({ target: action === 'all' ? 'all' : 'selected', node_logical_ids: action === 'all' ? [] : ['node-a'], kinds: ['ai', 'speed'] })
    await vi.waitFor(() => expect(modal.open).toBe(false))
    expect(fixture.get.mock.calls.filter(([path]) => path === '/api/v1/probes/schedule')).toHaveLength(1)
    accepted.resolve({ run_id: 'page-run', state: 'queued' })
    await vi.waitFor(() => expect(host.querySelector<HTMLButtonElement>('[data-testid="probe-all-btn"]')?.disabled).toBe(false))
    expect(fixture.post).toHaveBeenCalledTimes(1)
  })

  it('keeps a newer confirmation intact when a cancelled settings read completes late', async () => {
    const fixture = pageFixture(), old = deferred<unknown>(), requested = deferred<void>()
    fixture.schedule(() => { requested.resolve(); return old.promise }); await mountPage()
    click('probe-all-btn'); await requested.promise
    await vi.waitFor(() => expect(host.querySelector('[data-testid="manual-kinds-cancel"]')).not.toBeNull())
    click('manual-kinds-cancel')
    await vi.waitFor(() => expect(host.querySelector<HTMLButtonElement>('[data-testid="probe-all-btn"]')?.disabled).toBe(false))
    fixture.schedule(async () => ({ kinds: ['geo'] }))
    click('probe-all-btn')
    const modal = await openConfirmation('confirm-probe-all-modal')
    const confirmedText = modal.textContent
    old.resolve({ kinds: ['speed'] })
    await nextTick(); await Promise.resolve(); await nextTick()
    expect(modal.open).toBe(true)
    expect(modal.textContent).toBe(confirmedText)
    expect(modal.textContent).not.toContain('5 MiB')
    expect(fixture.post).not.toHaveBeenCalled()
    await confirm('confirm-probe-all-modal')
    await vi.waitFor(() => expect(fixture.post).toHaveBeenCalledTimes(1))
    expect(fixture.post.mock.calls[0]?.[1]).toMatchObject({ target: 'all', node_logical_ids: [], kinds: ['geo'] })
    expect(fixture.get.mock.calls.filter(([path]) => path === '/api/v1/probes/schedule')).toHaveLength(2)
  })

  it('freezes the confirmed kinds/selection, includes speed, and rereads the next fleet action', async () => {
    const fixture = pageFixture(); fixture.kinds(['ai', 'speed']); await mountPage()
    click('node-checkbox-node-a'); await nextTick(); click('probe-selected-btn')
    const modal = await openConfirmation('confirm-probe-selected-modal')
    expect(modal.textContent).toContain('5 MiB')
    expect(modal.textContent).toContain('AI')
    expect(fixture.post).not.toHaveBeenCalled()
    // A settings edit and selection change behind the modal cannot alter the shown snapshot.
    fixture.kinds(['ip_risk']); click('node-checkbox-node-a'); await nextTick()
    await confirm('confirm-probe-selected-modal')
    await vi.waitFor(() => expect(fixture.post).toHaveBeenCalledTimes(1))
    expect(fixture.post.mock.calls[0]?.[1]).toMatchObject({ target: 'selected', node_logical_ids: ['node-a'], kinds: ['ai', 'speed'] })
    await vi.waitFor(() => expect(modal.open).toBe(false))
    await vi.waitFor(() => expect(host.querySelector<HTMLButtonElement>('[data-testid="probe-all-btn"]')?.disabled).toBe(false))
    click('probe-all-btn'); await confirm('confirm-probe-all-modal')
    await vi.waitFor(() => expect(fixture.post).toHaveBeenCalledTimes(2))
    expect(fixture.post.mock.calls[1]?.[1]).toMatchObject({ target: 'all', node_logical_ids: [], kinds: ['ip_risk'] })
    expect(fixture.get.mock.calls.filter(([path]) => path === '/api/v1/probes/schedule')).toHaveLength(2)
  })

  it('supports cancelling a slow preparation and retrying a read failure without a stale modal or POST', async () => {
    const fixture = pageFixture(), slow = deferred<unknown>(), requested = deferred<void>()
    fixture.schedule(() => { requested.resolve(); return slow.promise }); await mountPage()
    click('probe-all-btn'); await requested.promise
    await vi.waitFor(() => expect(host.querySelector('[data-testid="manual-kinds-cancel"]')).not.toBeNull())
    expect(host.querySelector<HTMLButtonElement>('[data-testid="probe-all-btn"]')?.disabled).toBe(true)
    click('manual-kinds-cancel')
    await vi.waitFor(() => expect(host.querySelector<HTMLButtonElement>('[data-testid="probe-all-btn"]')?.disabled).toBe(false))
    fixture.schedule(async () => { throw new Error('offline') })
    click('probe-all-btn')
    await vi.waitFor(() => expect(document.querySelector('[data-testid="manual-kinds-error"]')?.textContent).toContain('No probe submitted'))
    slow.resolve({ kinds: ['speed'] })
    await nextTick(); await Promise.resolve(); await nextTick()
    expect(host.querySelector('[data-testid="manual-kinds-error"]')?.textContent).toContain('offline')
    expect(fixture.get.mock.calls.filter(([path]) => path === '/api/v1/probes/schedule')).toHaveLength(2)
    expect(fixture.post).not.toHaveBeenCalled()
    expect(document.querySelector('[data-testid="confirm-probe-all-modal"]')?.hasAttribute('open')).toBe(false)
    fixture.schedule(async () => ({ kinds: ['geo'] }))
    click('manual-kinds-retry'); await confirm('confirm-probe-all-modal')
    await vi.waitFor(() => expect(fixture.post).toHaveBeenCalledTimes(1))
    expect(fixture.post.mock.calls[0]?.[1]).toMatchObject({ kinds: ['geo'] })
  })

  it('prepares a card default from settings and never POSTs a cancelled confirmation', async () => {
    const fixture = pageFixture(); fixture.kinds(['ai', 'ip_risk']); await mountPage()
    click('node-card-probe-btn')
    const modal = await openConfirmation('confirm-probe-single-modal')
    expect(modal.textContent).toContain('IP risk')
    modal.querySelector<HTMLButtonElement>('[data-testid="confirm-modal-close"]')!.click()
    await vi.waitFor(() => {
      expect(modal.open).toBe(false)
      expect(host.querySelector<HTMLButtonElement>('[data-testid="node-card-probe-btn"]')?.disabled).toBe(false)
    })
    expect(fixture.post).not.toHaveBeenCalled()
    fixture.kinds(['speed']); click('node-card-probe-btn')
    const speedModal = await openConfirmation('confirm-probe-single-modal')
    expect(speedModal.textContent).toContain('Bandwidth test')
    expect(speedModal.textContent).toContain('5 MiB')
    expect(fixture.get.mock.calls.filter(([path]) => path === '/api/v1/probes/schedule')).toHaveLength(2)
    await confirm('confirm-probe-single-modal')
    await vi.waitFor(() => expect(fixture.post).toHaveBeenCalledTimes(1))
    expect(fixture.post.mock.calls[0]?.[1]).toMatchObject({ kinds: ['speed'], node_logical_ids: ['node-a'] })
    expect(fixture.post.mock.calls[0]?.[1]).not.toHaveProperty('manual_speed')
  })

  it.each(allKinds)('wires the actual detail %s button to exact API intent and preserves speed confirmation', async kind => {
    const fixture = pageFixture(); await mountPage(); click('node-inspect-btn')
    if (kind === 'speed') fixture.post.mockResolvedValueOnce({ run_id: 'page-run', state: 'succeeded' })
    await vi.waitFor(() => expect(document.querySelector<HTMLButtonElement>('[data-testid="node-check-ai"]')?.disabled).toBe(false))
    click(kind === 'speed' ? 'node-drawer-speed-btn' : `node-check-${kind}`)
    if (kind === 'speed') {
      expect(fixture.post).not.toHaveBeenCalled()
      await confirm('confirm-node-speed-modal')
    }
    await vi.waitFor(() => expect(fixture.post).toHaveBeenCalledTimes(1))
    expect(fixture.post.mock.calls[0]?.[1]).toMatchObject({ kinds: [kind], node_logical_ids: ['node-a'] })
    expect(fixture.get.mock.calls.some(([path]) => path === '/api/v1/probes/schedule')).toBe(false)
  })

  it('prepares a default action from the drawer and ignores a late settings response after unmount', async () => {
    const fixture = pageFixture(), pending = deferred<unknown>()
    fixture.schedule(() => pending.promise); await mountPage(); click('node-inspect-btn')
    await vi.waitFor(() => expect(document.querySelector<HTMLButtonElement>('[data-testid="node-probe-btn"]')?.disabled).toBe(false))
    click('node-probe-btn')
    await nextTick()
    expect(document.querySelector('[data-testid="manual-kinds-loading"]')).not.toBeNull()
    app!.unmount(); app = undefined
    pending.resolve({ kinds: ['speed'] }); await nextTick(); await Promise.resolve()
    expect(fixture.post).not.toHaveBeenCalled()
    expect(document.querySelector('[data-testid="confirm-probe-single-modal"]')).toBeNull()
  })

  it.each(['ordinary saved-global speed', 'quiet current-result refresh'] as const)(
    'retires an earlier confirmed speed failure after %s without changing its action feedback', async refreshSource => {
      const fixture = pageFixture()
      let current: NodeRecord = { ...record(), capabilities: { speed: { verdict: 'available', throughput: 2048,
        observed_at: '2026-12-03T10:00:00Z', stale: false } } }
      const newer = (): NodeRecord => ({ ...record(), capabilities: { speed: { verdict: 'available', throughput: 4096,
        observed_at: '2026-12-03T11:00:00Z', stale: false } } })
      fixture.get.mockImplementation(async path => {
        if (path === '/api/v1/probes/schedule') return { enabled: false, kinds: ['speed'] }
        if (path === '/api/v1/nodes') return { items: [current], total: 1, page: 1, page_size: 50 }
        if (path === '/api/v1/nodes/node-a') return { node: current }
        if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [], tasks: [], draining_run_ids: [] }
        if (path.includes('/items?')) return { items: [{ id: 'failed-speed-item', run_id: 'manual-failed',
          node_logical_id: 'node-a', kind: 'speed', state: 'failed', verdict: 'error', connection_revision: 1 }], total: 1 }
        if (path.endsWith('/source-history')) return { attribution_status: 'unknown', current_sources: [], history: [] }
        return { items: [], total: 0 }
      })
      fixture.post.mockImplementation(async (_path, body: any) => {
        if (body.manual_speed) return { run_id: 'manual-failed', state: 'failed' }
        current = newer()
        return { run_id: 'ordinary-speed', state: 'succeeded' }
      })
      await mountPage()
      expect(host.querySelector('[data-testid="node-card"]')?.textContent).toContain('2.0 MB/s')
      click('node-card-speed-btn')
      await confirm('confirm-node-speed-modal')
      await vi.waitFor(() => expect(host.querySelector('[data-testid="node-speed-feedback"]')?.textContent).toContain('No usable evidence'))
      const failureFeedback = host.querySelector('[data-testid="node-speed-feedback"]')!.textContent
      const rowSpeed = () => host.querySelector('[data-testid="node-card"] [data-testid="node-speed-result"]')?.textContent
      const detailSpeed = () => document.querySelector('[data-testid="node-detail-drawer"] [data-testid="node-speed-result"]')?.textContent
      expect(rowSpeed()).toContain('No usable result from this attempt')
      expect(rowSpeed()).toContain('2.0 MB/s')
      expect(rowSpeed()).toContain('previous sample retained')

      // Re-reading the same old observation must not retire the failed attempt.
      click('node-inspect-btn')
      await vi.waitFor(() => expect(document.querySelector<HTMLButtonElement>('[data-testid="node-probe-btn"]')?.disabled).toBe(false))
      expect(detailSpeed()).toContain('No usable result from this attempt')
      expect(detailSpeed()).toContain('2.0 MB/s')
      expect(detailSpeed()).toContain('previous sample retained')
      if (refreshSource === 'ordinary saved-global speed') {
        click('node-probe-btn')
        await confirm('confirm-probe-single-modal')
        await vi.waitFor(() => expect(fixture.post).toHaveBeenCalledTimes(2))
        expect(fixture.post.mock.calls[1]?.[1]).toMatchObject({ target: 'selected', kinds: ['speed'], node_logical_ids: ['node-a'] })
        expect(fixture.post.mock.calls[1]?.[1]).not.toHaveProperty('manual_speed')
      } else {
        current = newer()
        const visibility = Object.getOwnPropertyDescriptor(document, 'visibilityState')
        try {
          Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
          document.dispatchEvent(new Event('visibilitychange'))
          await vi.waitFor(() => expect(rowSpeed()).toContain('4.0 MB/s'))
        } finally {
          if (visibility) Object.defineProperty(document, 'visibilityState', visibility)
          else delete (document as any).visibilityState
        }
        expect(fixture.post).toHaveBeenCalledTimes(1)
      }
      await vi.waitFor(() => {
        expect(rowSpeed()).toContain('4.0 MB/s')
        expect(detailSpeed()).toContain('4.0 MB/s')
      })
      expect(rowSpeed()).not.toContain('No usable result from this attempt')
      expect(detailSpeed()).not.toContain('No usable result from this attempt')
      expect(host.querySelector('[data-testid="node-speed-feedback"]')?.textContent).toBe(failureFeedback)
      expect(host.querySelector('[data-testid="node-speed-feedback"]')?.textContent).not.toContain('was saved and refreshed')
      expect(fixture.get.mock.calls.filter(([path]) => path.includes('/items?'))).toHaveLength(1)
    },
  )

  it('keeps refreshed speed visible when the exact action receipt has been pruned', async () => {
    const fixture = pageFixture()
    const current = { ...record(), capabilities: { speed: { verdict: 'available' as const, throughput: 2048,
      observed_at: '2026-12-03T11:00:00Z', stale: false } } }
    fixture.get.mockImplementation(async path => {
      if (path === '/api/v1/nodes') return { items: [current], total: 1, page: 1, page_size: 50 }
      if (path === '/api/v1/nodes/node-a') return { node: current }
      if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [], tasks: [], draining_run_ids: [] }
      if (path.includes('/items?')) throw new ApiError(404, 'not_found', 'Receipt was pruned')
      if (path.endsWith('/source-history')) return { attribution_status: 'unknown', current_sources: [], history: [] }
      return { items: [], total: 0 }
    })
    fixture.post.mockResolvedValue({ run_id: 'page-run', state: 'succeeded' })
    await mountPage()
    click('node-card-speed-btn')
    await confirm('confirm-node-speed-modal')
    await vi.waitFor(() => expect(host.querySelector('[data-testid="node-speed-feedback"]')?.textContent).toContain('could not be confirmed'))
    expect(host.querySelector('[data-testid="node-card"]')?.textContent).toContain('2.0 MB/s')
    expect(host.querySelector('[data-testid="node-card"]')?.textContent).not.toContain('No usable result')
    expect(fixture.post).toHaveBeenCalledTimes(1)
    expect(host.querySelector('[data-testid="node-probe-outcome"]')).toBeNull()
  })

  it('keeps current per-kind findings without run progress or a history link', async () => {
    const nodes = hook()
    nodes.items.value[0] = normalizeNode({ ...record('node-a'), capabilities: { ai: { verdict: 'available' } } })
    app = createApp({ render: () => h(NodeDetailDrawer, { modelValue: true, node: nodes.items.value[0]!, sourceHistory: null,
      loadingSourceHistory: false, sourceHistoryError: '', probeState: 'idle', probeFeedback: '', savingConnection: false,
    }) }); app.mount(host); await nextTick()
    expect(document.querySelector('[data-testid="node-check-result-ai"]')?.textContent).toContain('Available')
    expect(document.querySelector('[data-testid="node-check-result-ai"]')?.textContent).not.toContain('Execution error')
    expect(document.querySelector('[data-testid="node-check-result-ip_risk"]')).toBeNull()
    expect(document.querySelector('[data-testid="node-check-inspect-ai"]')).toBeNull()
    expect(document.querySelector('[data-testid="node-probe-outcome"]')).toBeNull()
    expect(document.body.textContent).not.toContain('Inspect this probe')
  })
})
