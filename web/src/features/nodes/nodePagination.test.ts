// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter, RouterView, type Router } from 'vue-router'
import { api, ApiError } from '../../api/client'
import { setLocale } from '../../locales'
import { toastStore } from '../../ui/toast'
import NodesView from './NodesView.vue'
import { parseSpeedMinimum, useNodes } from './useNodes'
import type { NodeRecord } from './nodeView'

vi.mock('../../locales/redesign', () => ({
  uiText: (zh: string, _en: string) => zh,
}))

vi.mock('../../ui/PageToolbar.vue', () => ({
  default: {
    name: 'PageToolbar',
    props: ['title', 'description'],
    template: `
      <div data-testid="page-toolbar">
        <slot name="default" />
        <slot name="actions" />
      </div>
    `,
  },
}))

const pageOneNodes: NodeRecord[] = Array.from({ length: 100 }, (_, index) => ({
  probe_eligibility: { eligible: true, reason: 'eligible' },
  logical_id: `fixture-node-${index + 1}`,
  display_name: `Fixture Node ${String(index + 1).padStart(3, '0')}`,
  protocol: 'ss',
  active: true,
}))

const pageTwoNodes: NodeRecord[] = [
  {
    probe_eligibility: { eligible: true, reason: 'eligible' },
    logical_id: 'fixture-node-101',
    display_name: 'Fixture Node 101',
    protocol: 'ss',
    active: true,
  },
  {
    probe_eligibility: { eligible: true, reason: 'eligible' },
    logical_id: 'fixture-node-102',
    display_name: 'Fixture Node 102',
    protocol: 'ss',
    active: true,
  },
]

function nodesPage(items: NodeRecord[], page: number, total: number) {
  return { items, page, page_size: 100, total }
}

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((resolvePromise) => {
    resolve = resolvePromise
  })
  return { promise, resolve }
}

async function settleView() {
  await nextTick()
  await new Promise((resolve) => setTimeout(resolve, 0))
  await nextTick()
}

describe('speed minimum parsing', () => {
  it.each([
    ['1e-400', ''], ['1e-324', ''], [`0.${'0'.repeat(324)}1`, ''],
    ['0.00E-400', '0'], ['5e-324', '5e-324'], ['1.3e1', '13'],
  ])('parses %s without silently rounding a positive minimum to zero', (input, expected) => {
    expect(parseSpeedMinimum(input)).toBe(expected)
  })
})

describe('NodesView manual pagination', () => {
  let container: HTMLDivElement
  let app: ReturnType<typeof createApp> | null = null
  let router: Router

  beforeEach(async () => {
    vi.restoreAllMocks()
    HTMLDialogElement.prototype.showModal = function () { this.setAttribute('open', '') }
    HTMLDialogElement.prototype.close = function () { this.removeAttribute('open') }
    if (typeof globalThis.ResizeObserver === 'undefined') {
      globalThis.ResizeObserver = class {
        observe() {}
        unobserve() {}
        disconnect() {}
      } as any
    }
    container = document.createElement('div')
    document.body.appendChild(container)
    localStorage.clear()
    sessionStorage.clear()
    toastStore.clear()
    setLocale('zh-CN')
    router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/nodes', component: NodesView }],
    })
    await router.push('/nodes')
    await router.isReady()
  })

  afterEach(() => {
    if (app) {
      app.unmount()
      app = null
    }
    container.remove()
    localStorage.clear()
    sessionStorage.clear()
    toastStore.clear()
    setLocale('zh-CN')
    vi.restoreAllMocks()
  })

  function mountView() {
    app = createApp({ render: () => h(RouterView) })
    app.use(router)
    app.mount(container)
  }

  it('restores and combines node ledger filters through the API and URL, then clears them independently', async () => {
    const nodeRequests: Record<string, unknown>[] = []
    const sourceCalls: Record<string, unknown>[] = []
    vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [] }
      if (path === '/api/v1/subscriptions') {
        sourceCalls.push(options?.params || {})
        return Number(options?.params?.page) === 1
          ? { items: [{ id: 'sub-a', name: 'Primary source' }, ...Array.from({ length: 99 }, (_, i) => ({ id: `sub-${i}`, name: `Source ${i}` }))], total: 101 }
          : { items: [{ id: 'sub-b', name: 'Last page source' }], total: 101 }
      }
      if (path === '/api/v1/nodes') {
        nodeRequests.push(options?.params || {})
        return nodesPage(pageOneNodes.slice(0, 1), Number(options?.params?.page || 1), 1)
      }
      return {}
    })
    await router.push({ path: '/nodes', query: { subscription_id: 'sub-a', active_only: 'true', latency_max_ms: '250', speed_status: 'measured' } })
    mountView()
    await vi.waitFor(() => expect(nodeRequests.length).toBeGreaterThan(0))
    expect(nodeRequests[0]).toMatchObject({
      scope: 'enabled_subscriptions', subscription_id: 'sub-a', active_only: 'true',
      latency_max_ms: '250', speed_status: 'measured', page: 1,
    })
    expect(sourceCalls.map(params => params.page)).toEqual([1, 2])
    expect(sourceCalls[0]).toMatchObject({ page: 1 })
    await vi.waitFor(() => expect(container.querySelector<HTMLSelectElement>('[data-testid="node-subscription-filter"]')?.querySelector('option[value="sub-a"]')?.textContent).toBe('Primary source'))
    expect(container.querySelector<HTMLSelectElement>('[data-testid="node-subscription-filter"]')?.querySelector('option[value="sub-b"]')?.textContent).toBe('Last page source')
    expect(container.querySelector('[data-testid="node-active-filter-chips"]')?.textContent).toContain('Primary source')
    const latencyChip = Array.from(container.querySelectorAll<HTMLButtonElement>('[data-testid="node-active-filter-chips"] button')).find(button => button.textContent?.includes('250 ms'))
    expect(latencyChip).toBeTruthy()
    latencyChip!.click()
    await settleView()
    expect(nodeRequests.at(-1)).not.toHaveProperty('latency_max_ms')
    expect(router.currentRoute.value.query.latency_max_ms).toBeUndefined()
    expect(router.currentRoute.value.query.subscription_id).toBe('sub-a')
    const speedStatus = container.querySelector<HTMLSelectElement>('[data-testid="node-speed-status-filter"]')!
    expect(speedStatus.querySelector('option[value="measured"]')?.textContent).toContain('有当前有效测速')
    expect(speedStatus.querySelector('option[value="unmeasured"]')?.textContent).toContain('无当前有效测速')
    speedStatus.value = 'unmeasured'
    speedStatus.dispatchEvent(new Event('change', { bubbles: true }))
    await settleView()
    expect(container.querySelector('[data-testid="node-active-filter-chips"]')?.textContent).toContain('无当前有效测速')
    container.querySelector<HTMLButtonElement>('[data-testid="node-reset-filters"]')!.click()
    await settleView()
    expect(router.currentRoute.value.query.subscription_id).toBeUndefined()
    expect(router.currentRoute.value.query.active_only).toBeUndefined()
    expect(router.currentRoute.value.query.speed_status).toBeUndefined()
  })

  it('shows progress while a latency filter replaces the current page', async () => {
    const filtered = deferred<ReturnType<typeof nodesPage>>()
    let latency: unknown
    vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [] }
      if (path === '/api/v1/nodes') {
        latency = options?.params?.latency_max_ms
        return latency ? filtered.promise : nodesPage(pageTwoNodes, 1, 2)
      }
      return { items: [], total: 0 }
    })
    mountView()
    await settleView()
    container.querySelector<HTMLButtonElement>('[data-testid="node-advanced-filters-toggle"]')!.click()
    await nextTick()
    const input = container.querySelector<HTMLInputElement>('[data-testid="node-latency-max-filter"]')!
    const reload = container.querySelector<HTMLButtonElement>('[data-testid="node-list-reload"]')!
    input.value = '250'
    input.dispatchEvent(new Event('change', { bubbles: true }))
    await settleView()
    expect(latency).toBe('250')
    expect(reload.disabled).toBe(true)
    expect(container.querySelector('[data-testid="node-pagination"]')?.getAttribute('aria-busy')).toBe('true')
    filtered.resolve(nodesPage([], 1, 0))
    await settleView()
    expect(reload.disabled).toBe(false)
    expect(router.currentRoute.value.query.latency_max_ms).toBe('250')
  })

  it('keeps a visibility poll quiet until a manual reload joins the same request', async () => {
    const pending = deferred<ReturnType<typeof nodesPage>>()
    const page = nodesPage(pageOneNodes.slice(0, 2), 1, 102)
    let reads = 0
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [] }
      if (path === '/api/v1/nodes') return ++reads === 1 ? page : pending.promise
      return { items: [], total: 0 }
    })
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    mountView()
    await settleView()
    const reload = container.querySelector<HTMLButtonElement>('[data-testid="node-list-reload"]')!
    const ledger = container.querySelector('.node-ledger')!
    const next = container.querySelector<HTMLButtonElement>('[data-testid="node-page-next"]')!
    const bottomNext = container.querySelector<HTMLButtonElement>('[data-testid="node-page-next-bottom"]')!
    const selectPage = container.querySelector<HTMLInputElement>('[data-testid="select-all-visible-checkbox"]')!
    next.focus()
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.waitFor(() => expect(reads).toBe(2))
    await nextTick()
    expect(reload.disabled).toBe(false)
    expect(reload.querySelector('.animate-spin')).toBeNull()
    expect(ledger.getAttribute('aria-busy')).toBe('false')
    expect(next.disabled).toBe(false)
    expect(bottomNext.disabled).toBe(false)
    expect(document.activeElement).toBe(next)
    selectPage.click()
    await nextTick()
    expect(selectPage.checked).toBe(true)
    expect(container.querySelector('[data-testid="selected-count-badge"]')?.textContent).toContain('2')

    reload.click()
    await nextTick()
    expect(reload.disabled).toBe(true)
    expect(reload.querySelector('.animate-spin')).not.toBeNull()
    expect(ledger.getAttribute('aria-busy')).toBe('true')
    expect(next.disabled).toBe(true)
    expect(bottomNext.disabled).toBe(true)
    expect(selectPage.disabled).toBe(true)
    pending.resolve(page)
    await settleView()
    expect(reads).toBe(2)
    expect(reload.disabled).toBe(false)
    expect(next.disabled).toBe(false)
    expect(bottomNext.disabled).toBe(false)
    expect(selectPage.checked).toBe(true)
    expect(ledger.getAttribute('aria-busy')).toBe('false')
  })

  it('reloads the current node page without resetting pagination or replacing existing rows', async () => {
    const requests: number[] = []
    const pending = deferred<ReturnType<typeof nodesPage>>()
    let hold = false
    vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [] }
      if (path === '/api/v1/nodes') {
        const page = Number(options?.params?.page ?? 1)
        requests.push(page)
        if (hold) return pending.promise
        return nodesPage(page === 1 ? pageOneNodes.slice(0, 2) : pageTwoNodes, page, 102)
      }
      return {}
    })
    mountView()
    await vi.waitFor(() => expect(container.querySelectorAll('[data-testid="node-card"]')).toHaveLength(2))
    const nextPage = container.querySelector<HTMLButtonElement>('[data-testid="node-page-next"]')!
    const pager = container.querySelector<HTMLElement>('[data-testid="node-pagination"]')!
    const scrollIntoView = vi.fn()
    pager.scrollIntoView = scrollIntoView
    const beforeFocus = document.activeElement
    nextPage.click() // DOM click intentionally does not focus the button
    await vi.waitFor(() => expect(container.textContent).toContain('Fixture Node 101'))
    await settleView()
    expect(document.activeElement).toBe(beforeFocus)
    expect(scrollIntoView).not.toHaveBeenCalled()
    const row = container.querySelector('[data-testid="node-card"]')
    hold = true
    const reload = container.querySelector<HTMLButtonElement>('[data-testid="node-list-reload"]')!
    reload.click()
    await vi.waitFor(() => expect(requests).toEqual([1, 2, 2]))
    expect(reload.getAttribute('aria-busy')).toBe('true')
    expect(reload.disabled).toBe(true)
    expect(nextPage.disabled).toBe(true)
    expect(container.querySelector('[data-testid="node-card"]')).toBe(row)
    expect(router.currentRoute.value.query.page).toBe('2')
    pending.resolve(nodesPage(pageTwoNodes, 2, 102))
    await settleView()
    expect(container.querySelector('[data-testid="node-card"]')).toBe(row)
    expect(container.textContent).toContain('Fixture Node 101')
    hold = false
    nextPage.focus()
    nextPage.click()
    await vi.waitFor(() => expect(requests.at(-1)).toBe(3))
    await settleView()
    // The forward button is disabled on the last page; the result summary is
    // a deliberate focus target instead of letting the browser drop to BODY.
    expect(document.activeElement).toBe(container.querySelector('[data-testid="node-page-status"]'))
    const bottomPrevious = container.querySelector<HTMLButtonElement>('[data-testid="node-page-previous-bottom"]')!
    bottomPrevious.click() // origin must still be bottom even without button focus
    await vi.waitFor(() => expect(requests.at(-1)).toBe(2))
    await settleView()
    expect(document.activeElement).toBe(container.querySelector('[data-testid="node-page-status"]'))
    expect(scrollIntoView).toHaveBeenCalledTimes(1)
    expect(scrollIntoView).toHaveBeenCalledWith({ block: 'start' })
    expect(router.currentRoute.value.query.page).toBe('2')
    const later = deferred<ReturnType<typeof nodesPage>>()
    vi.mocked(api.get).mockReturnValueOnce(later.promise)
    bottomPrevious.click()
    const search = container.querySelector<HTMLInputElement>('[data-testid="node-search-input"]')!
    search.focus() // deliberate move while a bottom-origin operation is pending
    later.resolve(nodesPage(pageOneNodes.slice(0, 2), 1, 102))
    await settleView()
    expect(document.activeElement).toBe(search)
    expect(scrollIntoView).toHaveBeenCalledTimes(1)
    nextPage.click() // non-focusing top pointer action while search owns focus
    await vi.waitFor(() => expect(requests.at(-1)).toBe(2))
    await settleView()
    expect(document.activeElement).toBe(search)
    expect(scrollIntoView).toHaveBeenCalledTimes(1)
    expect(router.currentRoute.value.query.page).toBe('2')
  })

  it('puts node objects after compact controls without progress or history entrances', async () => {
    const post = vi.spyOn(api, 'post')
    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/nodes') return {
        ...nodesPage(pageTwoNodes.slice(0, 1), 1, 1),
        summary: { all: 1, healthy: 0, unhealthy: 0, unknown: 1, probing: 0, scope: 'enabled_subscriptions', observed_at: '2026-12-02T00:00:00Z' },
      }
      if (path === '/api/v1/probes/pool') return {
        observed_at: '2026-12-02T00:00:00Z', probing_node_ids: [], queued_node_ids: [],
        active_task_count: 0, queued_task_count: 0, callback_count: 0, tasks: [], draining_run_ids: [],
      }
      if (path === '/api/v1/probes/schedule') return { kinds: [] }
      return {}
    })
    mountView()
    await vi.waitFor(() => expect(container.querySelectorAll('[data-testid="node-card"]')).toHaveLength(1))
    await settleView()
    const node = container.querySelector('[data-testid="node-card"]')!
    const filters = container.querySelector<HTMLElement>('[data-testid="node-filter-details"]')!
    expect(container.querySelector('[data-testid="probe-work-details"]')).toBeNull()
    expect(container.querySelector('[data-testid="probe-idle-details-toggle"]')).toBeNull()
    expect(container.querySelector('[data-testid="node-probe-history-btn"]')).toBeNull()
    expect(container.textContent).not.toContain('重读不启动检测')
    expect(container.textContent).not.toContain('所选节点会整体提交')
    const filterToggle = container.querySelector<HTMLButtonElement>('[data-testid="node-advanced-filters-toggle"]')!
    // jsdom proves ordering/disclosure only; pixel fit requires the same-SHA browser check.
    expect(filters.style.display).toBe('none')
    expect(filterToggle.getAttribute('aria-expanded')).toBe('false')
    for (const id of ['node-search-input', 'node-health-filter', 'node-selection-toolbar']) {
      const control = container.querySelector(`[data-testid="${id}"]`)!
      expect(control.compareDocumentPosition(node) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(0)
      expect(filters.contains(control)).toBe(false)
    }
    filterToggle.click(); await nextTick()
    expect(filters.style.display).not.toBe('none')
    expect(filterToggle.getAttribute('aria-expanded')).toBe('true')
    expect(filters.querySelector('[data-testid="node-protocol-filter"]')).not.toBeNull()
    expect(filters.querySelector('[data-testid="node-risk-filters"]')).not.toBeNull()
    expect(filters.querySelector('[data-testid="node-health-pills"]')).not.toBeNull()
    expect(filters.textContent).toContain('不受状态选择或分页影响')
    const risk = filters.querySelector<HTMLSelectElement>('[data-testid="node-risk-band-filter"]')!
    risk.focus()
    risk.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await nextTick()
    expect(document.activeElement).toBe(filterToggle)
    expect(filters.style.display).toBe('none')
    expect(container.querySelectorAll('[data-testid="node-card"]')).toHaveLength(1)
    expect(container.querySelector('[data-testid="node-card"]')?.textContent).toContain('Fixture Node 101')
    expect(post).not.toHaveBeenCalled()
  })

  it('keeps current unknown aligned across list, totals, server filters and recorded detail evidence', async () => {
    const changed: NodeRecord = {
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'changed-error', display_name: 'Changed endpoint error', protocol: 'ss', active: true,
      connection_revision: 2, health_status: 'unknown', probe_state: 'idle', probe_stale: true,
      capabilities: { baseline: { verdict: 'error', stale: true, observed_at: '2026-11-30T01:24:29Z', reason: 'transport_error', summary: 'reason=transport_error' } },
    }
    const inventory: NodeRecord[] = [
      changed,
      { ...changed, logical_id: 'changed-success', display_name: 'Changed endpoint success', capabilities: { baseline: { verdict: 'available', stale: true, latency_ms: 45 } } },
      { ...changed, logical_id: 'current-success', display_name: 'Current endpoint success', health_status: 'healthy', probe_stale: false, capabilities: { baseline: { verdict: 'available', stale: false, latency_ms: 42 } } },
      { ...changed, logical_id: 'current-error', display_name: 'Current endpoint error', health_status: 'unhealthy', probe_stale: false, capabilities: { baseline: { verdict: 'error', stale: false, reason: 'transport_error', summary: 'reason=transport_error' } } },
    ]
    const requests: string[] = []
    const post = vi.spyOn(api, 'post')
    vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
      if (path === '/api/v1/nodes') {
        const health = options?.params?.health_status
        requests.push(health ?? 'all')
        // The real API filters by its canonical health, not by the historical verdict.
        const filtered = health ? inventory.filter((node) => node.health_status === health) : inventory
        expect(options?.params?.include_summary).toBe('true')
        return { ...nodesPage(filtered, 1, filtered.length), summary: {
          all: 4, healthy: 1, unhealthy: 1, unknown: 2, probing: 0,
          scope: 'enabled_subscriptions', observed_at: '2026-11-30T12:00:00Z',
        } }
      }
      if (path === `/api/v1/nodes/${changed.logical_id}`) return { node: changed, sources: [] }
      if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [] }
      if (path === '/api/v1/probes/schedule') return { kinds: [] }
      return {}
    })
    mountView()
    const text = (id: string) => container.querySelector(`[data-testid="${id}"]`)?.textContent
    await vi.waitFor(() => {
      expect(container.querySelectorAll('[data-testid="node-card"]')).toHaveLength(4)
      expect(text('node-health-pill-healthy')).toContain('正常 · 1')
      expect(text('node-health-pill-unhealthy')).toContain('异常 · 1')
      expect(text('node-health-pill-unknown')).toContain('未知 · 2')
    })
    const cards = Array.from(container.querySelectorAll('[data-testid="node-card"]'))
    const changedCards = cards.filter((card) => card.textContent?.includes('Changed endpoint'))
    expect(changedCards).toHaveLength(2)
    for (const card of changedCards) {
      expect(card.querySelector('[data-testid="node-health-badge"]')?.textContent).toContain('未知')
      expect(card.querySelector('[data-testid="node-card-diagnostic-badge"]')?.textContent).toContain('请重新检测以确认当前状态')
      expect(card.textContent).not.toContain('传输异常')
      expect(card.querySelector('[data-testid="node-latency-badge"]')?.textContent).toContain('—')
    }
    const select = container.querySelector<HTMLSelectElement>('[data-testid="node-health-filter"]')!
    select.value = 'unhealthy'
    select.dispatchEvent(new Event('change', { bubbles: true }))
    await vi.waitFor(() => {
      expect(router.currentRoute.value.query.health).toBe('unhealthy')
      const rows = container.querySelectorAll('[data-testid="node-card"]')
      expect(rows).toHaveLength(1)
      expect(rows[0]!.textContent).toContain('Current endpoint error')
      expect(rows[0]!.querySelector('[data-testid="node-card-diagnostic-badge"]')?.textContent).toBe('传输异常')
      expect(text('nodes-total-badge')).toContain('第 1–1 项 / 共 1')
      expect(text('node-health-pill-all')).toContain('全部 · 4')
      expect(text('node-health-pill-healthy')).toContain('正常 · 1')
      expect(text('node-health-pill-unknown')).toContain('未知 · 2')
    })
    select.value = 'unknown'
    select.dispatchEvent(new Event('change', { bubbles: true }))
    await vi.waitFor(() => {
      expect(router.currentRoute.value.query.health).toBe('unknown')
      expect(container.querySelectorAll('[data-testid="node-card"]')).toHaveLength(2)
      expect(text('node-health-pill-unknown')).toContain('未知 · 2')
      expect(text('node-health-pill-unhealthy')).toContain('异常 · 1')
    })
    const row = Array.from(container.querySelectorAll('[data-testid="node-card"]')).find((card) => card.textContent?.includes(changed.display_name))!
    row.querySelector<HTMLButtonElement>('[data-testid="node-inspect-btn"]')!.click()
    await vi.waitFor(() => {
      const drawer = document.body.querySelector('[data-testid="node-detail-drawer"]')!
      expect(drawer.querySelector('[data-testid="node-drawer-health-badge"]')?.textContent).toContain('未知')
      expect(drawer.querySelector('[data-testid="node-drawer-diagnostic-notice"]')?.textContent).not.toContain('传输异常')
      const evidence = drawer.querySelector<HTMLDetailsElement>('[data-testid="node-baseline-evidence"]')!
      expect(evidence).not.toBeNull()
      evidence.open = true
      expect(drawer.querySelector('[data-testid="node-current-connection-revision"]')).toBeNull()
      expect(drawer.textContent).not.toContain('当前连接版本')
      expect(evidence.textContent).not.toContain('检测历史')
      expect(evidence.textContent).toContain('请重新检测以确认当前状态')
      expect(evidence.textContent).not.toContain('连接已修改')
      expect(evidence.textContent).toContain('检测失败')
      expect(evidence.textContent).not.toContain('(error)')
      expect(evidence.textContent).toContain('2026-11-30T01:24:29Z')
      expect(evidence.textContent).toContain('网络连接或握手异常')
      expect(evidence.textContent).not.toContain('reason=transport_error')
    })
    expect(requests).toEqual(['all', 'unhealthy', 'unknown'])
    expect(post).not.toHaveBeenCalled()
    expect(changed.capabilities!.baseline).toMatchObject({ verdict: 'error', stale: true, summary: 'reason=transport_error' })
  })

  it('renders missing summary as unavailable, not the health of its loaded row', async () => {
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [] }
      if (path === '/api/v1/nodes') return nodesPage([{ ...pageOneNodes[0]!, health_status: 'healthy' }], 1, 1)
      return {}
    })
    mountView()
    await vi.waitFor(() => expect(container.querySelectorAll('[data-testid="node-card"]')).toHaveLength(1))
    for (const state of ['all', 'healthy', 'unhealthy', 'unknown']) {
      expect(container.querySelector(`[data-testid="node-health-pill-${state}"]`)?.textContent).toContain('—')
    }
    expect(container.querySelector('[data-testid="nodes-total-badge"]')?.textContent).toContain('第 1–1 项 / 共 1')
  })

  it('keeps backend counts when only one unhealthy page is loaded and separates activity from health', async () => {
    const counts = { all: 9, healthy: 3, unhealthy: 4, unknown: 2, probing: 2,
      scope: 'enabled_subscriptions', observed_at: '2026-11-30T12:00:00Z' }
    vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (path === '/api/v1/probes/pool') return { probing_node_ids: ['unhealthy-node'], queued_node_ids: ['hidden-node'] }
      if (path === '/api/v1/nodes') {
        expect(options?.params?.include_summary).toBe('true')
        return { ...nodesPage([{ ...pageOneNodes[0]!, logical_id: 'unhealthy-node', health_status: 'unhealthy' }], 1, 4), summary: counts }
      }
      return {}
    })
    await router.push('/nodes?health=unhealthy')
    mountView()
    await vi.waitFor(() => {
      expect(container.querySelector('[data-testid="node-health-pill-all"]')?.textContent).toContain('全部 · 9')
      expect(container.querySelector('[data-testid="node-health-pill-healthy"]')?.textContent).toContain('正常 · 3')
      expect(container.querySelector('[data-testid="node-health-pill-unhealthy"]')?.textContent).toContain('异常 · 4')
      expect(container.querySelector('[data-testid="node-health-pill-unknown"]')?.textContent).toContain('未知 · 2')
      expect(container.querySelector('[data-testid="node-health-pill-probing"]')).toBeNull()
    })
    expect(container.querySelector('[data-testid="nodes-total-badge"]')?.textContent).toContain('第 1–1 项 / 共 4')
    const row = container.querySelector('[data-testid="node-card"]')!
    expect(row.querySelector('[data-testid="node-health-badge"]')?.textContent).toContain('检测失败')
    expect(row.querySelector('[data-testid="node-probe-state-badge"]')).toBeNull()
    expect(row.querySelector<HTMLButtonElement>('[data-testid="node-card-probe-btn"]')?.disabled).toBe(true)
    expect(container.querySelector('[data-testid="select-all-visible-checkbox"]')?.getAttribute('aria-label')).toBeTruthy()
  })

  it.each([['untested', 'unknown'], ['undetermined', 'unknown'], ['degraded', 'healthy']] as const)(
    'reads the legacy %s deep link as %s without exposing an extra status', async (legacy, canonical) => {
      const requested = deferred<void>()
      vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
        if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [] }
        if (path === '/api/v1/nodes') {
          expect(options?.params?.health_status).toBe(canonical)
          requested.resolve()
          return nodesPage([], 1, 0)
        }
        return {}
      })
      await router.push(`/nodes?health=${legacy}`)
      mountView()
      await requested.promise
      await nextTick()
      expect(container.querySelector<HTMLSelectElement>('[data-testid="node-health-filter"]')?.value).toBe(canonical)
      expect(container.querySelector(`[data-testid="node-health-pill-${canonical}"]`)?.getAttribute('aria-pressed')).toBe('true')
    },
  )

  it('disables duplicate submissions until accepted and shows a rejected retry as an error', async () => {
    const submission = deferred<{ run_id: string; state: string }>()
    const post = vi.spyOn(api, 'post').mockReturnValueOnce(submission.promise)
      .mockRejectedValueOnce(new ApiError(422, 'invalid_probe_targets', 'The selected node no longer exists'))
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [] }
      if (path === '/api/v1/nodes') return nodesPage(pageOneNodes.slice(0, 1), 1, 1)
      if (path === '/api/v1/probes/schedule') return { enabled: false, kinds: ['baseline'] }
      return {}
    })
    mountView()
    await vi.waitFor(() => expect(container.querySelector('[data-testid="node-checkbox-fixture-node-1"]')).not.toBeNull())
    container.querySelector<HTMLInputElement>('[data-testid="node-checkbox-fixture-node-1"]')!.click()
    await nextTick()
    const selected = container.querySelector<HTMLButtonElement>('[data-testid="probe-selected-btn"]')!
    const all = container.querySelector<HTMLButtonElement>('[data-testid="probe-all-btn"]')!
    selected.click()
    await vi.waitFor(() => expect(document.querySelector('[data-testid="confirm-probe-selected-modal"]')?.hasAttribute('open')).toBe(true))
    document.querySelector<HTMLButtonElement>('[data-testid="confirm-probe-selected-modal"] [data-testid="confirm-modal-confirm"]')!.click()
    await nextTick()
    expect(selected.disabled).toBe(true)
    expect(all.disabled).toBe(true)
    selected.click(); all.click()
    expect(post).toHaveBeenCalledTimes(1)
    submission.resolve({ run_id: 'accepted', state: 'queued' })
    await vi.waitFor(() => expect(toastStore.items.value.at(-1)?.tone).toBe('success'))
    expect(toastStore.items.value.at(-1)?.message).toContain('提交')
    expect(selected.disabled).toBe(false)
    selected.click()
    await vi.waitFor(() => expect(document.querySelector('[data-testid="confirm-probe-selected-modal"]')?.hasAttribute('open')).toBe(true))
    document.querySelector<HTMLButtonElement>('[data-testid="confirm-probe-selected-modal"] [data-testid="confirm-modal-confirm"]')!.click()
    await vi.waitFor(() => expect(toastStore.items.value.at(-1)?.tone).toBe('error'))
    expect(toastStore.items.value.at(-1)?.message).toContain('The selected node no longer exists')
    expect(post).toHaveBeenCalledTimes(2)
    expect(selected.disabled).toBe(false)
  })

  it('shows explicit next-page navigation and coalesces concurrent requests for that page', async () => {
    await router.push('/nodes?page_size=100')
    const pageTwo = deferred<ReturnType<typeof nodesPage>>()
    const pageCalls: Array<{ page: number; scope: unknown }> = []
    vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
      if (path === '/api/v1/nodes') {
        const params = options?.params ?? {}
        const page = Number(params.page)
        pageCalls.push({ page, scope: params.scope })
        if (page === 1) return nodesPage(pageOneNodes, 1, 102)
        if (page === 2) return pageTwo.promise
        throw new Error(`Unexpected fixture page ${page}`)
      }
      if (path === '/api/v1/probes/pool') {
        return { probing_node_ids: [], queued_node_ids: [] }
      }
      if (path === '/api/v1/probes/schedule') return { kinds: [] }
      return {}
    })

    mountView()
    await settleView()

    const badge = container.querySelector('[data-testid="nodes-total-badge"]')
    expect(badge?.textContent).toContain('第 1–100 项 / 共 102')
    const button = container.querySelector<HTMLButtonElement>('[data-testid="node-page-next"]')
    expect(button).not.toBeNull()
    expect(pageCalls).toEqual([{ page: 1, scope: 'enabled_subscriptions' }])

    // Dispatch twice before Vue disables the control; only one page read starts.
    button!.click()
    button!.click()
    await nextTick()
    expect(pageCalls.filter(({ page }) => page === 2)).toHaveLength(1)
    expect(container.querySelector('[data-testid="node-pagination"]')?.getAttribute('aria-busy')).toBe('true')
    expect(container.querySelector<HTMLSelectElement>('[data-testid="node-page-size"]')?.disabled).toBe(true)

    pageTwo.resolve(nodesPage(pageTwoNodes, 2, 102))
    await settleView()

    expect(pageCalls.filter(({ page }) => page === 2)).toHaveLength(1)
    expect(container.querySelector('[data-testid="nodes-total-badge"]')?.textContent).toContain('第 101–102 项 / 共 102')
    expect(container.querySelector<HTMLButtonElement>('[data-testid="node-page-next"]')?.disabled).toBe(true)
  })

  it('does not label old rows as a failed new page, and retries that page without resetting to page one', async () => {
    await router.push('/nodes?page_size=100')
    let pageTwoAttempts = 0
    const pageCalls: number[] = []
    vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
      if (path === '/api/v1/nodes') {
        const page = Number(options?.params?.page)
        pageCalls.push(page)
        if (page === 1) return nodesPage(pageOneNodes, 1, 102)
        if (page === 2 && pageTwoAttempts++ === 0) throw new Error('Fixture page two failed')
        if (page === 2) return nodesPage(pageTwoNodes, 2, 102)
        throw new Error(`Unexpected fixture page ${page}`)
      }
      if (path === '/api/v1/probes/pool') {
        return { probing_node_ids: [], queued_node_ids: [] }
      }
      if (path === '/api/v1/probes/schedule') return { kinds: [] }
      return {}
    })

    mountView()
    await settleView()

    container.querySelector<HTMLButtonElement>('[data-testid="node-page-next"]')!.click()
    await settleView()

    expect(container.querySelector('[data-testid="error-state-card"]')?.textContent).toContain('Fixture page two failed')
    expect(container.querySelectorAll('[data-testid="error-state-card"]')).toHaveLength(1)
    expect(container.textContent).not.toContain('重读不启动检测')
    expect(container.querySelectorAll('[data-testid="node-card"]')).toHaveLength(0)
    expect(container.querySelector('[data-testid="nodes-total-badge"]')?.textContent).toContain('列表读取失败')
    expect(pageCalls).toEqual([1, 2])
    window.dispatchEvent(new Event('scroll'))
    await settleView()
    expect(pageCalls).toEqual([1, 2])

    container.querySelector<HTMLButtonElement>('[data-testid="error-state-card"] button')!.click()
    await settleView()

    expect(pageCalls).toEqual([1, 2, 2])
    expect(container.querySelector('[data-testid="error-state-card"]')).toBeNull()
    expect(container.querySelector('[data-testid="nodes-total-badge"]')?.textContent).toContain('第 101–102 项 / 共 102')
    expect(container.querySelector<HTMLButtonElement>('[data-testid="node-page-next"]')?.disabled).toBe(true)
  })

  async function mountEmptyLedger(query: Record<string, string> = {}) {
    const requests: Record<string, unknown>[] = []
    vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (path === '/api/v1/nodes') {
        requests.push({ ...options?.params })
        return nodesPage([], 1, 0)
      }
      if (path === '/api/v1/subscriptions') {
        return { items: [{ id: 'sub-a', name: 'Primary source' }, { id: 'sub-b', name: 'sub-b' }], total: 2 }
      }
      if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [] }
      if (path === '/api/v1/probes/schedule') return { kinds: [] }
      return {}
    })
    if (Object.keys(query).length) await router.push({ path: '/nodes', query })
    mountView()
    await settleView()
    return requests
  }

  it('keeps the last speed control applied and never requests a minimum for unmeasured nodes', async () => {
    const requests = await mountEmptyLedger()
    container.querySelector<HTMLButtonElement>('[data-testid="node-advanced-filters-toggle"]')!.click()
    await nextTick()
    const minimum = container.querySelector<HTMLInputElement>('[data-testid="node-speed-min"]')!
    const status = container.querySelector<HTMLSelectElement>('[data-testid="node-speed-status-filter"]')!
    async function change(input: HTMLInputElement | HTMLSelectElement, value: string) {
      input.value = value
      input.dispatchEvent(new Event('change', { bubbles: true }))
      await settleView()
    }

    await change(minimum, '12.5')
    expect(requests.at(-1)).toMatchObject({ speed_min_kib_s: '12.5' })
    await change(status, 'unmeasured')
    expect(minimum.value).toBe('')
    expect(requests.at(-1)).toMatchObject({ speed_status: 'unmeasured', page: 1 })
    expect(requests.at(-1)).not.toHaveProperty('speed_min_kib_s')
    expect(router.currentRoute.value.query).toEqual({ speed_status: 'unmeasured' })
    await change(minimum, '0')
    expect(status.value).toBe('all')
    expect(requests.at(-1)).toMatchObject({ speed_min_kib_s: '0', page: 1 })
    expect(requests.at(-1)).not.toHaveProperty('speed_status')
    expect(router.currentRoute.value.query).toEqual({ speed_min_kib_s: '0' })
    await change(status, 'measured')
    expect(requests.at(-1)).toMatchObject({ speed_min_kib_s: '0', speed_status: 'measured' })
    expect(router.currentRoute.value.query).toEqual({ speed_min_kib_s: '0', speed_status: 'measured' })
  })

  it('removes conflicting URL minimums on initial load and navigation, even when the effective filters stay the same', async () => {
    const expected = { speed_status: 'unmeasured', active_only: 'true' }
    const requests = await mountEmptyLedger({ ...expected, speed_min_kib_s: '0' })
    expect(requests[0]).toMatchObject(expected)
    expect(router.currentRoute.value.query).toEqual(expected)
    const summary = container.querySelector('[data-testid="node-empty-filter-summary"]')?.textContent
    expect(summary).toContain('仅活跃节点')
    expect(summary).toContain('无当前有效测速')
    expect(summary).not.toContain('KiB/s')
    await router.push({ query: { ...expected, speed_min_kib_s: '50' } })
    await settleView()
    expect(router.currentRoute.value.query).toEqual(expected)
    expect(requests).toHaveLength(1)
    await router.push({ query: { speed_min_kib_s: '5', speed_status: 'measured' } })
    await settleView()
    expect(requests.at(-1)).toMatchObject({ speed_min_kib_s: '5', speed_status: 'measured' })
    await router.push({ query: { ...expected, speed_min_kib_s: '10' } })
    await settleView()
    expect(router.currentRoute.value.query).toEqual(expected)
    expect(requests.at(-1)).toMatchObject(expected)
    for (const request of requests.filter(params => params.speed_status === 'unmeasured')) {
      expect(request).not.toHaveProperty('speed_min_kib_s')
    }
    expect(container.querySelector<HTMLInputElement>('[data-testid="node-speed-min"]')!.value).toBe('')
    expect(container.querySelector<HTMLSelectElement>('[data-testid="node-speed-status-filter"]')!.value).toBe('unmeasured')
  })

  it.each([
    ['subscription_id', 'sub-a', 'Primary source'],
    ['subscription_id', 'sub-b', '未命名订阅 2'],
    ['subscription_id', 'sub-missing', '未知订阅'],
    ['active_only', 'true', '仅活跃节点'],
    ['latency_max_ms', '0', '0 ms'],
    ['speed_status', 'measured', '有当前有效测速'],
    ['speed_status', 'unmeasured', '无当前有效测速'],
  ])('explains and resets zero matches for %s=%s alone', async (key, value, label) => {
    const requests = await mountEmptyLedger({ [key]: value })
    expect(requests.at(-1)).toMatchObject({ [key]: value })
    const empty = container.querySelector('[data-testid="empty-state"]')!
    expect(empty.textContent).toContain('没有匹配当前条件的节点')
    expect(empty.querySelector('[data-testid="node-empty-filter-summary"]')?.textContent).toContain(label)
    expect(container.querySelector('[data-testid="node-active-filter-chips"]')?.textContent).toContain(label)
    if (key === 'subscription_id') expect(container.textContent).not.toContain(value)
    const reset = empty.querySelector<HTMLButtonElement>('button')!
    expect(reset.textContent).toContain('重置筛选')
    reset.click()
    await settleView()
    expect(router.currentRoute.value.query).toEqual({})
    expect(requests.at(-1)).not.toHaveProperty(key)
    expect(container.querySelector('[data-testid="node-empty-filter-summary"]')).toBeNull()
    expect(container.querySelector('[data-testid="empty-state"] button')).toBeNull()
  })

  it('distinguishes empty inventory from zero matches and resets all filters in place', async () => {
    const requests = await mountEmptyLedger()
    const emptyState = () => container.querySelector('[data-testid="empty-state"]')!
    expect(emptyState().textContent).not.toContain('没有匹配当前条件的节点')
    expect(emptyState().querySelector('button')).toBeNull()

    const search = container.querySelector<HTMLInputElement>('[data-testid="node-search-input"]')!
    expect(search.closest('label')?.textContent).toContain('搜索节点')
    search.value = 'fixture missing'
    search.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()
    expect(emptyState().textContent).not.toContain('没有匹配当前条件的节点')
    expect(requests).toHaveLength(1)
    search.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
    await settleView()

    container.querySelector<HTMLButtonElement>('[data-testid="node-advanced-filters-toggle"]')!.click()
    await nextTick()
    expect(container.querySelector<HTMLElement>('[data-testid="node-filter-details"]')!.style.display).not.toBe('none')
    const protocolButton = Array.from(container.querySelectorAll<HTMLButtonElement>('[data-testid="node-protocol-filter"] button'))
      .find((button) => button.textContent?.trim().toUpperCase() === 'SS')!
    protocolButton.click()
    await settleView()
    expect(protocolButton.getAttribute('aria-pressed')).toBe('true')

    const healthButton = container.querySelector<HTMLButtonElement>('[data-testid="node-health-pill-healthy"]')!
    healthButton.click()
    await settleView()
    expect(healthButton.getAttribute('aria-pressed')).toBe('true')

    const risk = container.querySelector<HTMLSelectElement>('[data-testid="node-risk-band-filter"]')!
    risk.value = 'low'
    risk.dispatchEvent(new Event('change', { bubbles: true }))
    await settleView()
    const score = container.querySelector<HTMLInputElement>('[data-testid="node-risk-score-max"]')!
    score.value = '20'
    score.dispatchEvent(new Event('change', { bubbles: true }))
    await settleView()
    const speed = container.querySelector<HTMLInputElement>('[data-testid="node-speed-min"]')!
    speed.value = '12.5'
    speed.dispatchEvent(new Event('change', { bubbles: true }))
    await settleView()
    expect(requests.at(-1)).toMatchObject({ speed_min_kib_s: '12.5', page: 1 })
    const appliedRequests = requests.length
    speed.value = '1e-400'
    speed.dispatchEvent(new Event('change', { bubbles: true }))
    await settleView()
    expect(speed.value).toBe('12.5')
    expect(requests).toHaveLength(appliedRequests)

    expect(emptyState().textContent).toContain('没有匹配当前条件的节点')
    const summary = container.querySelector('[data-testid="node-empty-filter-summary"]')?.textContent
    expect(summary).toContain('fixture missing')
    expect(summary).toContain('SS')
    expect(summary).toContain('正常')
    expect(summary).toContain('20')
    expect(summary).toContain('12.5 KiB/s')
    expect(requests.at(-1)).toMatchObject({ protocol: 'ss', health_status: 'healthy', ip_risk_band: 'low', ip_risk_score_max: '20', search: 'fixture missing' })

    emptyState().querySelector<HTMLButtonElement>('button')!.click()
    await settleView()
    expect(search.value).toBe('')
    expect(risk.value).toBe('all')
    expect(score.value).toBe('')
    expect(speed.value).toBe('')
    expect(emptyState().textContent).not.toContain('没有匹配当前条件的节点')
    expect(requests.at(-1)).toMatchObject({ page: 1, scope: 'enabled_subscriptions' })
    for (const key of ['protocol', 'health_status', 'ip_risk_band', 'ip_risk_score_max', 'speed_min_kib_s', 'search']) {
      expect(requests.at(-1)).not.toHaveProperty(key)
    }
  })

  it('removes each applied filter chip independently, including zero thresholds, without starting a probe', async () => {
    const requests: Record<string, unknown>[] = []
    const post = vi.spyOn(api, 'post').mockRejectedValue(new Error('Unexpected probe request in a filter-only fixture'))
    vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
      if (path === '/api/v1/nodes') {
        requests.push({ ...options?.params })
        return nodesPage([], 1, 0)
      }
      if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [] }
      return {}
    })
    mountView()
    await settleView()
    const toggle = container.querySelector<HTMLButtonElement>('[data-testid="node-advanced-filters-toggle"]')!
    expect(toggle.getAttribute('aria-expanded')).toBe('false')
    toggle.click()
    await nextTick()
    expect(toggle.getAttribute('aria-expanded')).toBe('true')
    const protocol = Array.from(container.querySelectorAll<HTMLButtonElement>('[data-testid="node-protocol-filter"] button')).find((button) => button.textContent?.trim().toUpperCase() === 'SS')!
    protocol.click()
    container.querySelector<HTMLButtonElement>('[data-testid="node-health-pill-healthy"]')!.click()
    for (const [id, value] of [['node-risk-band-filter', 'low'], ['node-risk-score-max', '0'], ['node-speed-min', '0']]) {
      const input = container.querySelector<HTMLInputElement | HTMLSelectElement>(`[data-testid="${id}"]`)!
      input.value = value!
      input.dispatchEvent(new Event('change', { bubbles: true }))
      await settleView()
    }
    const search = container.querySelector<HTMLInputElement>('[data-testid="node-search-input"]')!
    search.value = 'fixture missing'
    search.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()
    search.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
    await settleView()
    const expected: Record<string, unknown> = { protocol: 'ss', health_status: 'healthy', ip_risk_band: 'low', ip_risk_score_max: '0', speed_min_kib_s: '0', search: 'fixture missing' }
    expect(requests.at(-1)).toMatchObject(expected)
    const chipButtons = () => Array.from(container.querySelectorAll<HTMLButtonElement>('[data-testid="node-active-filter-chips"] button[aria-label]'))
    expect(chipButtons()).toHaveLength(6)
    // Applied advanced filters remain visible as chips when the advanced controls are collapsed.
    toggle.click()
    await nextTick()
    for (const [label, key] of [['风险分数', 'ip_risk_score_max'], ['≥ 0 KiB/s', 'speed_min_kib_s'], ['搜索', 'search'], ['IP 风险', 'ip_risk_band'], ['状态', 'health_status'], ['协议', 'protocol']]) {
      const chip = chipButtons().find((button) => button.textContent?.includes(label!))!
      chip.click()
      await settleView()
      delete expected[key!]
      expect(requests.at(-1)).toMatchObject({ ...expected, page: 1, scope: 'enabled_subscriptions' })
      expect(requests.at(-1)).not.toHaveProperty(key!)
      expect(chipButtons().some((button) => button.textContent?.includes(label!))).toBe(false)
    }
    expect(chipButtons()).toHaveLength(0)
    expect(search.value).toBe('')
    expect(post).not.toHaveBeenCalled()
  })

  it('retries inconsistent subscription pages without changing the active node filter or reading nodes again', async () => {
    await router.push('/nodes?subscription_id=sub-a')
    let failed = true
    const get = vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path === '/api/v1/subscriptions') return { items: [{ id: 'sub-a', name: 'Selected source' }], total: failed ? 2 : 1 }
      if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [] }
      if (path === '/api/v1/nodes') return nodesPage(pageOneNodes.slice(0, 1), 1, 1)
      return {}
    })
    mountView()
    const retry = () => container.querySelector<HTMLButtonElement>('[data-testid="node-subscription-error"] button')
    await vi.waitFor(() => expect(retry()).not.toBeNull())
    const select = container.querySelector<HTMLSelectElement>('[data-testid="node-subscription-filter"]')!
    expect(select.textContent).not.toContain('Selected source')
    expect(select.value).toBe('sub-a')
    const reads = () => get.mock.calls.filter(([path]) => path === '/api/v1/nodes').length
    const initialReads = reads()
    failed = false
    retry()!.click()
    await vi.waitFor(() => expect(retry()).toBeNull())
    expect(select.selectedOptions[0]?.textContent).toBe('Selected source')
    expect(router.currentRoute.value.query.subscription_id).toBe('sub-a')
    expect(reads()).toBe(initialReads)
  })

  it('does not let a slow source-options request delay polling or a deep link and stops paging after unmount', async () => {
    await router.push('/nodes?node=deep-linked-node')
    const slowSources = deferred<{ items: { id: string; name: string }[]; total: number }>()
    const sourceCalls: number[] = []
    let poolCalls = 0
    let deepLinkRead = false
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (path === '/api/v1/subscriptions') {
        sourceCalls.push(Number(options?.params?.page))
        return slowSources.promise
      }
      if (path === '/api/v1/probes/pool') {
        poolCalls++
        return { probing_node_ids: [], queued_node_ids: [] }
      }
      if (path === '/api/v1/nodes') return nodesPage(pageOneNodes.slice(0, 1), 1, 1)
      if (path === '/api/v1/nodes/deep-linked-node') {
        deepLinkRead = true
        return { node: { ...pageOneNodes[0]!, logical_id: 'deep-linked-node' } }
      }
      return {}
    })
    mountView()
    await vi.waitFor(() => expect(deepLinkRead).toBe(true))
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.waitFor(() => expect(poolCalls).toBeGreaterThan(1))
    expect(sourceCalls).toEqual([1])
    app!.unmount()
    app = null
    slowSources.resolve({ items: [{ id: 'source-a', name: 'Source A' }], total: 101 })
    await settleView()
    expect(sourceCalls).toEqual([1])
  })

  it('does not start polling or open a deep link after unmount during its first list read', async () => {
    await router.push('/nodes?node=fixture-node-1')
    vi.useFakeTimers()
    try {
      // Geometry frames have their own lifecycle tests; they are not polling.
      const frame = vi.spyOn(window, 'requestAnimationFrame').mockReturnValue(73)
      const cancelFrame = vi.spyOn(window, 'cancelAnimationFrame').mockImplementation(() => {})
      vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
      const page = deferred<ReturnType<typeof nodesPage>>()
      const requested = deferred<void>()
      const get = vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
        if (path === '/api/v1/subscriptions') return { items: [], total: 0 }
        if (path === '/api/v1/nodes') { requested.resolve(); return page.promise }
        if (path === '/api/v1/probes/pool') return { probing_node_ids: ['fixture-node-1'], queued_node_ids: [] }
        throw new Error(`Unexpected late read: ${path}`)
      })
      const listeners = vi.spyOn(document, 'addEventListener')
      const visibilityListeners = () => listeners.mock.calls.filter(([event]) => event === 'visibilitychange')
      const initialListenerCount = visibilityListeners().length
      mountView()
      await requested.promise
      await nextTick()
      expect(frame).toHaveBeenCalled()
      const initialReads = get.mock.calls.map(([path]) => path)
      // Source options load independently; only the inventory reads are ordered.
      expect(initialReads).toHaveLength(3)
      expect(get).toHaveBeenCalledWith('/api/v1/subscriptions', { params: { page: 1, page_size: 100 }, signal: expect.any(AbortSignal) })
      expect(initialReads.filter(path => path !== '/api/v1/subscriptions')).toEqual(['/api/v1/probes/pool', '/api/v1/nodes'])
      // Exceed both active (2s) and idle (10s) intervals while first read is held.
      await vi.advanceTimersByTimeAsync(21000)
      document.dispatchEvent(new Event('visibilitychange'))
      await vi.advanceTimersByTimeAsync(0)
      expect(visibilityListeners()).toHaveLength(initialListenerCount)
      expect(get.mock.calls.map(([path]) => path)).toEqual(initialReads)
      app!.unmount()
      app = null
      expect(cancelFrame).toHaveBeenCalledWith(73)
      page.resolve(nodesPage(pageOneNodes.slice(0, 1), 1, 1))
      await vi.advanceTimersByTimeAsync(21000)
      document.dispatchEvent(new Event('visibilitychange'))
      await vi.advanceTimersByTimeAsync(0)
      expect(visibilityListeners()).toHaveLength(initialListenerCount)
      expect(get.mock.calls.map(([path]) => path)).toEqual(initialReads)
      expect(document.querySelector('[data-testid="node-detail-drawer"]')).toBeNull()
    } finally {
      app?.unmount()
      app = null
      vi.useRealTimers()
    }
  })

  it('keeps a cleared filter on page one when an older speed-filtered page two arrives', async () => {
    const oldPage = deferred<ReturnType<typeof nodesPage>>()
    const calls: Array<Record<string, unknown>> = []
    vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
      if (path === '/api/v1/nodes') {
        const params = options?.params ?? {}
        calls.push(params)
        if (params.page === 2) return oldPage.promise
        return params.speed_min_kib_s === '10' ? nodesPage(pageOneNodes, 1, 102) : nodesPage(pageTwoNodes, 1, 2)
      }
      if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [] }
      return {}
    })
    const state = useNodes()
    state.speedMinKiBS.value = '10'
    await state.load()
    state.pageSize.value = 100
    const loadingOldPage = state.goToPage(2)
    expect(state.interactiveLoading.value).toBe(true)
    expect(calls.at(-1)).toMatchObject({ speed_min_kib_s: '10', page: 2 })
    state.speedMinKiBS.value = ''
    const clearingFilter = state.load()
    expect(state.interactiveLoading.value).toBe(true)
    await clearingFilter
    expect(state.interactiveLoading.value).toBe(false)
    expect(calls.at(-1)).toMatchObject({ page: 1 })
    expect(calls.at(-1)).not.toHaveProperty('speed_min_kib_s')
    oldPage.resolve(nodesPage(pageTwoNodes, 2, 102))
    await loadingOldPage
    expect(state.pageCount.value).toBe(1)
    expect(state.total.value).toBe(2)
    expect(state.items.value.map((node) => node.logicalId)).toEqual(['fixture-node-101', 'fixture-node-102'])
  })

  it('does not report empty inventory when the initial request fails', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/nodes') throw new Error('Fixture list unavailable')
      if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [] }
      if (path === '/api/v1/probes/schedule') return { kinds: [] }
      return {}
    })
    mountView()
    await settleView()
    expect(container.querySelector('[data-testid="error-state-card"]')?.textContent).toContain('Fixture list unavailable')
    expect(container.querySelector('[data-testid="empty-state"]')).toBeNull()
  })

  it('disables forward navigation when the total fits in the first page', async () => {
    await router.push('/nodes?page_size=100')
    vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
      if (path === '/api/v1/nodes') {
        expect(Number(options?.params?.page)).toBe(1)
        return nodesPage(pageOneNodes, 1, 100)
      }
      if (path === '/api/v1/probes/pool') {
        return { probing_node_ids: [], queued_node_ids: [] }
      }
      if (path === '/api/v1/probes/schedule') return { kinds: [] }
      return {}
    })

    mountView()
    await settleView()

    expect(container.querySelector('[data-testid="nodes-total-badge"]')?.textContent).toContain('100')
    expect(container.querySelector<HTMLButtonElement>('[data-testid="node-page-next"]')?.disabled).toBe(true)
  })
})
