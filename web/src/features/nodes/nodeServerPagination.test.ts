// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, effectScope, h, nextTick, type EffectScope } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { api } from '../../api/client'
import { setLocale } from '../../locales'
import { toastStore } from '../../ui/toast'
import NodesView from './NodesView.vue'
import { useNodes } from './useNodes'
import type { NodeRecord } from './nodeView'

vi.mock('../../locales/redesign', () => ({ uiText: (zh: string) => zh }))

// The server orders duplicate display names by logical ID. Model its complete
// enabled-subscription scope, filtering before LIMIT/OFFSET, not the mounted DOM.
const inventory: NodeRecord[] = Array.from({ length: 237 }, (_, i) => ({
  logical_id: `node-${String(i).padStart(3, '0')}`,
  display_name: `Node ${String(Math.floor(i / 2)).padStart(3, '0')}`,
  protocol: 'ss', active: true,
  probe_eligibility: { eligible: true, reason: 'eligible' },
  health_status: 'unknown', capabilities: {}, connection_revision: 1,
}))
const facets = { all: 237, healthy: 0, unhealthy: 0, unknown: 237, probing: 0,
  scope: 'enabled_subscriptions', observed_at: '2026-12-03T00:00:00Z' }
const pool = { probing_node_ids: [], queued_node_ids: [] }
type Params = Record<string, string | number>
function response(params: Params, records = inventory) {
  const matching = params.search ? records.filter(record => record.logical_id.includes(String(params.search))) : records
  const page = Number(params.page), size = Number(params.page_size)
  return { page, page_size: size, total: matching.length,
    items: matching.slice((page - 1) * size, page * size),
    summary: params.search ? { ...facets, all: matching.length, unknown: matching.length } : facets }
}
function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(done => { resolve = done })
  return { promise, resolve }
}

let scope: EffectScope
let app: ReturnType<typeof createApp> | undefined
let host: HTMLDivElement
beforeEach(() => {
  vi.restoreAllMocks()
  scope = effectScope()
  host = document.createElement('div'); document.body.appendChild(host)
  setLocale('zh-CN'); toastStore.clear()
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as any
  HTMLDialogElement.prototype.showModal = function () { this.setAttribute('open', '') }
  HTMLDialogElement.prototype.close = function () { this.removeAttribute('open') }
})
afterEach(() => {
  app?.unmount(); app = undefined; scope.stop(); host.remove()
  toastStore.clear(); vi.restoreAllMocks()
})
function hook() { return scope.run(() => useNodes())! }
function fixture() {
  const requests: Params[] = []
  const post = vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'selected', state: 'queued' })
  vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
    if (path === '/api/v1/probes/pool') return pool
    if (path === '/api/v1/probes/schedule') return { enabled: false, kinds: ['baseline', 'ai'] }
    if (path === '/api/v1/nodes') {
      const params = { ...options?.params } as Params
      requests.push(params)
      expect(params).toMatchObject({ scope: 'enabled_subscriptions', sort_by: 'display_name', sort_order: 'asc', include_summary: 'true' })
      return response(params)
    }
    return { items: [], total: 0 }
  })
  return { requests, post }
}
async function mountRoute(url = '/nodes') {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/nodes', component: NodesView }] })
  await router.push(url); await router.isReady()
  app = createApp({ render: () => h(RouterView) }); app.use(router); app.mount(host)
  await vi.waitFor(() => expect(host.querySelector('[data-testid="node-page-status"]')?.textContent).toContain('页'))
  return router
}
function click(testId: string) { host.querySelector<HTMLButtonElement>(`[data-testid="${testId}"]`)!.click() }

describe('explicit server pages over the complete matching inventory', () => {
  it('retains read failure and last inventory during retry without weakening admission', async () => {
    fixture()
    const nodes = hook()
    await nodes.load()
    vi.mocked(api.get).mockImplementation(async path => {
      if (path === '/api/v1/probes/pool') return pool
      throw new Error('Synthetic inventory offline')
    })
    await nodes.load(false)
    expect(nodes.error.value).toBe('Synthetic inventory offline')
    const pending = deferred<ReturnType<typeof response>>()
    vi.mocked(api.get).mockImplementation(async path => path === '/api/v1/probes/pool' ? pool : pending.promise)
    const reading = nodes.load(false)
    await nextTick()
    expect(nodes.error.value).toBe('Synthetic inventory offline')
    expect(nodes.items.value).toHaveLength(50)
    expect(nodes.items.value.every(node => !node.probeEligibility.eligible)).toBe(true)
    pending.resolve(response({ page: 1, page_size: 50 }))
    await reading
    expect(nodes.error.value).toBe('')
    expect(nodes.items.value.every(node => node.probeEligibility.eligible)).toBe(true)
  })

  it('replaces five pages with stable IDs, a partial last page and unchanged whole-scope facets', async () => {
    const { requests, post } = fixture(), nodes = hook()
    await nodes.load()
    expect(nodes.pageSize.value).toBe(50)
    expect(nodes.pageCount.value).toBe(5)
    const seen = nodes.items.value.map(node => node.logicalId)
    for (let page = 2; page <= 5; page++) {
      await nodes.goToPage(page)
      const ids = nodes.items.value.map(node => node.logicalId)
      expect(ids).toEqual(inventory.slice((page - 1) * 50, page * 50).map(node => node.logical_id))
      expect(ids).toHaveLength(page === 5 ? 37 : 50)
      seen.push(...ids)
      expect(nodes.healthSummary.value).toEqual(facets)
      expect(nodes.total.value).toBe(237)
    }
    expect(seen).toEqual(inventory.map(node => node.logical_id))
    expect(new Set(seen).size).toBe(237)
    expect(requests.map(params => params.page)).toEqual([1, 2, 3, 4, 5])
    await nodes.syncNodes()
    expect(requests.map(params => params.page)).toEqual([1, 2, 3, 4, 5, 5])
    expect(nodes.items.value[0]?.logicalId).toBe('node-200')
    expect(post).not.toHaveBeenCalled()
  })

  it('resets filters and page size to page one and finds records beyond the original first 100', async () => {
    const { requests, post } = fixture(), nodes = hook()
    await nodes.load(); await nodes.goToPage(4)
    nodes.searchQuery.value = 'node-236'
    await nodes.load()
    expect(requests.at(-1)).toMatchObject({ page: 1, search: 'node-236', page_size: 50 })
    expect(nodes.items.value.map(node => node.logicalId)).toEqual(['node-236'])
    nodes.searchQuery.value = ''; await nodes.load(); await nodes.goToPage(4)
    await nodes.changePageSize(25)
    expect(requests.at(-1)).toMatchObject({ page: 1, page_size: 25 })
    expect(nodes.pageCount.value).toBe(10)
    expect(nodes.items.value).toHaveLength(25)
    expect(post).not.toHaveBeenCalled()
  })

  it('ignores late pages, late filter responses and their counts', async () => {
    const late = deferred<ReturnType<typeof response>>()
    const requests: Params[] = []
    vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (path === '/api/v1/probes/pool') return pool
      const params = { ...options?.params } as Params; requests.push(params)
      if (params.page === 2) return late.promise
      return response(params)
    })
    const nodes = hook(); await nodes.load()
    const reading = nodes.goToPage(2)
    await nodes.goToPage(3)
    expect(nodes.items.value[0]?.logicalId).toBe('node-100')
    nodes.searchQuery.value = 'node-236'; await nodes.load()
    late.resolve(response({ page: 2, page_size: 50 }))
    await reading
    expect(nodes.items.value.map(node => node.logicalId)).toEqual(['node-236'])
    expect(nodes.total.value).toBe(1)
    expect(nodes.page.value).toBe(1)
    expect(nodes.healthSummary.value?.all).toBe(1)
    expect(nodes.loading.value).toBe(false)
    expect(requests.map(params => params.page)).toEqual([1, 2, 3, 1])
  })

  it('clamps an out-of-range current page once after inventory shrinks', async () => {
    let records = inventory
    const pages: number[] = []
    vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (path === '/api/v1/probes/pool') return pool
      const params = options?.params as Params; pages.push(Number(params.page))
      return response(params, records)
    })
    const nodes = hook(); await nodes.load(); await nodes.goToPage(5)
    records = inventory.slice(0, 62)
    await nodes.syncNodes()
    expect(pages).toEqual([1, 5, 5, 2])
    expect(nodes.page.value).toBe(2)
    expect(nodes.items.value.map(node => node.logicalId)).toEqual(records.slice(50).map(node => node.logical_id))
    expect(nodes.total.value).toBe(62)
    expect(nodes.resolvedClamp.value).toEqual({ requested: 5, page: 2 })
  })

  it('bounds repeated shrinkage and distinguishes a failed read from a genuine empty result', async () => {
    let reads = 0
    vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (path === '/api/v1/probes/pool') return pool
      reads++
      const records = reads <= 2 ? inventory : reads === 3 ? inventory.slice(0, 62) : []
      return response(options?.params as Params, records)
    })
    const nodes = hook(); await nodes.load(); await nodes.goToPage(5)
    await nodes.syncNodes()
    expect(reads).toBe(4)
    expect(nodes.error.value).not.toBe('')
    expect(nodes.total.value).toBe(237)
    expect(nodes.initialLoaded.value).toBe(true)
    await nodes.syncNodes()
    expect(nodes.error.value).toBe('')
    expect(nodes.total.value).toBe(0)
    expect(nodes.page.value).toBe(1)
    expect(nodes.items.value).toEqual([])
  })
})

describe('page controls and URL restoration', () => {
  it('shows first/middle/last ranges, jumps directly and restores pages with Back', async () => {
    const { requests, post } = fixture(), router = await mountRoute()
    expect(host.querySelector('[data-testid="nodes-total-badge"]')?.textContent).toContain('第 1–50 项 / 共 237')
    expect(host.querySelector('[data-testid="node-page-status"]')?.textContent).toContain('第 1 / 5 页')
    const jump = host.querySelector<HTMLInputElement>('[data-testid="node-page-jump"]')!
    jump.value = '3'; jump.dispatchEvent(new Event('input', { bubbles: true })); await nextTick()
    click('node-page-go')
    await vi.waitFor(() => expect(host.querySelector('[data-testid="nodes-total-badge"]')?.textContent).toContain('第 101–150 项 / 共 237'))
    expect(router.currentRoute.value.query.page).toBe('3')
    jump.value = '5'; jump.dispatchEvent(new Event('input', { bubbles: true })); await nextTick(); click('node-page-go')
    await vi.waitFor(() => expect(host.querySelector('[data-testid="nodes-total-badge"]')?.textContent).toContain('第 201–237 项 / 共 237'))
    expect(host.querySelector<HTMLButtonElement>('[data-testid="node-page-next"]')?.disabled).toBe(true)
    router.back()
    await vi.waitFor(() => expect(host.querySelector('[data-testid="nodes-total-badge"]')?.textContent).toContain('第 101–150 项 / 共 237'))
    expect(requests.map(params => params.page)).toEqual([1, 3, 5, 3])
    expect(post).not.toHaveBeenCalled()
  })

  it('restores URL page size, resets on search and preserves IDs selected outside the page', async () => {
    const { requests, post } = fixture(), router = await mountRoute('/nodes?page=3&page_size=25')
    expect(requests[0]).toMatchObject({ page: 3, page_size: 25 })
    click('select-all-visible-checkbox'); await nextTick()
    // Whole page selection, not just the currently mounted virtual rows.
    expect(host.querySelector('[data-testid="selected-count-badge"]')?.textContent).toContain('25')
    const search = host.querySelector<HTMLInputElement>('[data-testid="node-search-input"]')!
    search.value = 'node-236'; search.dispatchEvent(new Event('input', { bubbles: true })); await nextTick()
    // Merely typing is not an applied filter, including during polling.
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.waitFor(() => expect(requests.length).toBeGreaterThan(1))
    expect(requests.at(-1)).toMatchObject({ page: 3, page_size: 25 })
    expect(requests.at(-1)).not.toHaveProperty('search')
    search.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
    await vi.waitFor(() => expect(host.querySelector('[data-testid="nodes-total-badge"]')?.textContent).toContain('共 1 个匹配节点'))
    expect(requests.at(-1)).toMatchObject({ page: 1, page_size: 25, search: 'node-236' })
    expect(router.currentRoute.value.query.page).toBeUndefined()
    expect(host.querySelector('[data-testid="selected-count-badge"]')?.textContent).toContain('本页之外: 25')
    await vi.waitFor(() => {
      expect(host.querySelector<HTMLButtonElement>('[data-testid="probe-selected-btn"]')?.disabled).toBe(false)
    })
    click('probe-selected-btn')
    await vi.waitFor(() => expect(host.querySelector<HTMLDialogElement>('[data-testid="confirm-probe-selected-modal"]')?.open).toBe(true))
    const confirmation = host.querySelector<HTMLDialogElement>('[data-testid="confirm-probe-selected-modal"]')!
    expect(confirmation.textContent).toContain('全部 25 个节点')
    expect(confirmation.textContent).toContain('AI')
    expect(post).not.toHaveBeenCalled()
    confirmation.querySelector<HTMLButtonElement>('[data-testid="confirm-modal-confirm"]')!.click()
    await vi.waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    expect(post).toHaveBeenCalledWith('/api/v1/probes/runs', expect.objectContaining({
      target: 'selected', node_logical_ids: inventory.slice(50, 75).map(node => node.logical_id), kinds: ['baseline', 'ai'],
    }), expect.anything())
  })

  it('resets the page on size change, restores it with Back and rejects an invalid jump', async () => {
    const { requests, post } = fixture(), router = await mountRoute('/nodes?page=4')
    const size = host.querySelector<HTMLSelectElement>('[data-testid="node-page-size"]')!
    size.value = '100'; size.dispatchEvent(new Event('change', { bubbles: true }))
    await vi.waitFor(() => expect(host.querySelector('[data-testid="nodes-total-badge"]')?.textContent).toContain('第 1–100 项 / 共 237'))
    expect(router.currentRoute.value.query).toMatchObject({ page_size: '100' })
    expect(router.currentRoute.value.query.page).toBeUndefined()
    router.back()
    await vi.waitFor(() => expect(host.querySelector('[data-testid="nodes-total-badge"]')?.textContent).toContain('第 151–200 项 / 共 237'))
    expect(size.value).toBe('50')
    const jump = host.querySelector<HTMLInputElement>('[data-testid="node-page-jump"]')!
    jump.value = '0'; jump.dispatchEvent(new Event('input', { bubbles: true })); await nextTick()
    // Exercise the same validation path as keyboard and button submission.
    jump.closest('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await nextTick()
    expect(toastStore.items.value.at(-1)?.message).toContain('1 到 5')
    expect(requests.map(params => [params.page, params.page_size])).toEqual([[4, 50], [1, 100], [4, 50]])
    expect(post).not.toHaveBeenCalled()
  })

  it('keeps full ordinary probes independent of page, search and page size', async () => {
    const { post } = fixture()
    await mountRoute('/nodes?page_size=25&q=node-236')
    click('probe-all-btn')
    await vi.waitFor(() => expect(host.querySelector<HTMLDialogElement>('[data-testid="confirm-probe-all-modal"]')?.open).toBe(true))
    const modal = host.querySelector<HTMLDialogElement>('[data-testid="confirm-probe-all-modal"]')!
    expect(modal.textContent).toContain('AI')
    expect(modal.textContent).toContain('不受当前筛选和分页限制')
    modal.querySelector<HTMLButtonElement>('[data-testid="confirm-modal-confirm"]')!.click()
    await vi.waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    expect(post).toHaveBeenCalledWith('/api/v1/probes/runs', expect.objectContaining({ target: 'all', node_logical_ids: [] }), expect.anything())
  })
})
