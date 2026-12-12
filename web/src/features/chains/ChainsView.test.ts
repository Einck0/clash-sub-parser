// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createRouter, createWebHashHistory } from 'vue-router'
import { api, ApiError } from '../../api/client'
import ChainsView from './ChainsView.vue'
import type { ProxyChainConfig, OptionsResult, EffectsResult } from './types'

describe('ChainsView component', () => {
  let container: HTMLDivElement
  let app: ReturnType<typeof createApp> | null = null

  const router = createRouter({
    history: createWebHashHistory(),
    routes: [
      { path: '/settings', component: { render: () => h('div', 'Settings') } },
      { path: '/dns', component: { render: () => h('div', 'DNS') } },
      { path: '/chains', component: ChainsView },
    ],
  })

  const mockConfig: ProxyChainConfig = {
    bindings: [
      {
        id: 'chain-binding-1',
        target_type: 'subscription',
        target_id: 'sub-main',
        dialer_type: 'node_group',
        dialer_id: 'group-upstream',
        enabled: true,
        sort_order: 10,
        note: 'Main Sub to Upstream Group',
        revision: 1,
      },
      {
        id: 'chain-binding-2',
        target_type: 'node',
        target_id: 'node-isolated-99', // missing reference on purpose
        dialer_type: 'node',
        dialer_id: 'node-hk-1',
        enabled: false,
        sort_order: 5,
        note: 'Disabled invalid binding',
        revision: 2,
      },
    ],
    version: 'config-ver-sha256-111',
  }

  const mockOptions: OptionsResult = {
    subscriptions: [{ id: 'sub-main', name: 'Main Egress Subscription' }],
    groups: [{ id: 'group-upstream', name: 'Global Upstream Group' }],
    nodes: [{ id: 'node-hk-1', name: 'Hong Kong Node 1' }],
  }

  const mockEffects: EffectsResult = {
    version: 'config-ver-sha256-111',
    effects: [
      {
        binding_id: 'chain-binding-1',
        target_count: 3,
        chain_count: 2,
        skip_count: 1,
        overridden_count: 0,
        chain_samples: ['Node JP 1', 'Node JP 2'],
        skip_samples: ['Node HK 1 (overlap)'],
      },
    ],
    nodes: [
      {
        logical_id: 'node-jp-1',
        display_name: 'Node JP 1',
        dialer_proxy: 'group-upstream',
        chain_binding_id: 'chain-binding-1',
        chain_source: 'subscription',
      },
      {
        logical_id: 'node-direct-1',
        display_name: 'Direct Fallback Node',
      },
    ],
  }

  beforeEach(() => {
    if (typeof HTMLDialogElement !== 'undefined') {
      HTMLDialogElement.prototype.showModal = function (this: HTMLDialogElement) {
        this.setAttribute('open', '')
        Object.defineProperty(this, 'open', { value: true, writable: true, configurable: true })
      }
      HTMLDialogElement.prototype.close = function (this: HTMLDialogElement) {
        this.removeAttribute('open')
        Object.defineProperty(this, 'open', { value: false, writable: true, configurable: true })
        this.dispatchEvent(new Event('close'))
      }
    }

    container = document.createElement('div')
    document.body.appendChild(container)

    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/proxy-chains') return { ...mockConfig }
      if (path === '/api/v1/proxy-chains/options') return { ...mockOptions }
      if (path === '/api/v1/proxy-chains/effects') return { ...mockEffects }
      return {}
    })

    vi.spyOn(api, 'post').mockImplementation(async (path: string) => {
      if (path === '/api/v1/proxy-chains/preview') return { ...mockEffects }
      if (path === '/api/v1/proxy-chains') return { binding: mockConfig.bindings[0], version: 'config-ver-sha256-111' }
      return {}
    })
  })

  afterEach(() => {
    if (app) {
      app.unmount()
      app = null
    }
    container.remove()
    vi.restoreAllMocks()
  })

  async function mountView() {
    router.push('/chains')
    await router.isReady()

    app = createApp(ChainsView)
    app.use(router)
    app.mount(container)

    await nextTick()
    await Promise.resolve()
    await nextTick()
  }

  it('retains filtered binding rows and focus during refresh and failed readback', async () => {
    await mountView()
    const search = container.querySelector<HTMLInputElement>('[data-testid="chain-binding-search"]')!
    search.value = 'Main Egress'
    search.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()
    const row = container.querySelector('[data-testid="chain-row-chain-binding-1"]')
    expect(row).not.toBeNull()
    let reject!: (reason: Error) => void
    vi.mocked(api.get).mockImplementation(path => {
      if (path === '/api/v1/proxy-chains') return new Promise((_done, fail) => { reject = fail })
      return Promise.resolve(path.endsWith('/options') ? mockOptions : mockEffects)
    })
    container.querySelector<HTMLButtonElement>('[data-testid="refresh-chains-btn"]')!.click()
    search.focus()
    await nextTick()
    expect(container.querySelector('[data-testid="chain-row-chain-binding-1"]')).toBe(row)
    expect(container.querySelector('[data-testid="section-loading"]')).toBeNull()
    expect(document.activeElement).toBe(search)
    reject(new Error('Synthetic refresh offline'))
    await Promise.resolve()
    await nextTick()
    expect(container.querySelector('[data-testid="chain-row-chain-binding-1"]')).toBe(row)
    expect(container.querySelector('[data-testid="section-error"]')?.textContent).toContain('Synthetic refresh offline')
    expect(search.value).toBe('Main Egress')
  })

  it('keeps pointer refresh focus through pending, failure and retry without duplicate reads or stealing a new focus target', async () => {
    await mountView()
    const refresh = container.querySelector<HTMLButtonElement>('[data-testid="refresh-chains-btn"]')!
    const search = container.querySelector<HTMLInputElement>('[data-testid="chain-binding-search"]')!
    const row = container.querySelector('[data-testid="chain-row-chain-binding-1"]')
    const reads: string[] = []
    let resolve!: (value: ProxyChainConfig) => void
    let reject!: (reason: Error) => void
    let pending = new Promise<ProxyChainConfig>((accept, fail) => { resolve = accept; reject = fail })
    vi.mocked(api.get).mockImplementation(async (path: string) => {
      reads.push(path)
      if (path === '/api/v1/proxy-chains') return pending
      if (path.endsWith('/options')) return { ...mockOptions }
      return { ...mockEffects }
    })
    const clickRefresh = () => {
      refresh.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
      refresh.focus() // native pointer activation transfers focus before click
      refresh.click()
    }
    clickRefresh()
    refresh.click() // even within the same Vue patch, the guard prevents a second read
    await nextTick()
    expect(refresh.disabled).toBe(false) // a native disabled button drops browser focus
    expect(refresh.getAttribute('aria-disabled')).toBe('true')
    expect(refresh.getAttribute('aria-busy')).toBe('true')
    expect(document.activeElement).toBe(refresh)
    refresh.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
    refresh.click()
    expect(reads.filter(path => path === '/api/v1/proxy-chains')).toHaveLength(1)
    reject(new Error('Synthetic refresh offline'))
    await vi.waitFor(() => expect(refresh.getAttribute('aria-busy')).toBe('false'))
    expect(document.activeElement).toBe(refresh)
    expect(container.querySelector('[data-testid="chain-row-chain-binding-1"]')).toBe(row)
    expect(container.querySelector('[data-testid="section-error"]')?.textContent).toContain('Synthetic refresh offline')

    pending = new Promise<ProxyChainConfig>(accept => { resolve = accept })
    clickRefresh()
    await nextTick()
    expect(document.activeElement).toBe(refresh)
    resolve({ ...mockConfig })
    await vi.waitFor(() => expect(refresh.getAttribute('aria-busy')).toBe('false'))
    expect(document.activeElement).toBe(refresh)
    expect(container.querySelector('[data-testid="section-error"]')).toBeNull()

    pending = new Promise<ProxyChainConfig>(accept => { resolve = accept })
    clickRefresh()
    await nextTick()
    search.focus()
    search.value = 'Main Egress'
    search.dispatchEvent(new Event('input', { bubbles: true }))
    resolve({ ...mockConfig })
    await vi.waitFor(() => expect(refresh.getAttribute('aria-busy')).toBe('false'))
    expect(document.activeElement).toBe(search)
    expect(search.value).toBe('Main Egress')
    expect(reads.filter(path => path === '/api/v1/proxy-chains')).toHaveLength(3)
  })

  it('keeps chain binding work separate from global settings navigation', async () => {
    await mountView()

    expect(container.querySelector('[data-testid="settings-sections-nav"]')).toBeNull()
    expect(container.querySelector('[data-testid="chains-toolbar"]')).not.toBeNull()
    expect(container.querySelector('[data-testid="chains-table"]')).not.toBeNull()
    expect(container.querySelector('[data-testid="chain-row-chain-binding-1"]')?.textContent).toContain('Main Egress Subscription')
    expect(container.querySelector('[data-testid="chain-sync-receipts"]')).toBeNull()
    expect(container.textContent).not.toMatch(/视图已同步|尚未同步|当前解析策略快照/)
  })

  it('renders PageToolbar and bindings table with proper priority indicators and missing reference tags', async () => {
    await mountView()

    const toolbar = container.querySelector('[data-testid="chains-toolbar"]')
    expect(toolbar).toBeTruthy()

    const table = container.querySelector('[data-testid="chains-table"]')
    expect(table).toBeTruthy()

    // 2 bindings rendered
    const row1 = container.querySelector('[data-testid="chain-row-chain-binding-1"]')
    expect(row1).toBeTruthy()
    expect(row1?.textContent).toContain('Main Egress Subscription')
    expect(row1?.textContent).toContain('Global Upstream Group')
    expect(row1?.textContent).toContain('P3') // subscription priority
    expect(row1?.tagName).toBe('ARTICLE')
    expect(row1?.querySelector('input[type="checkbox"]')).not.toBeNull()
    expect(row1?.querySelector('[data-testid="chain-edit-btn-chain-binding-1"]')).not.toBeNull()
    expect(row1?.querySelector('[data-testid="chain-delete-btn-chain-binding-1"]')).not.toBeNull()
    expect(table?.textContent).not.toMatch(/r1|r2|Rev|版本/)

    const row2 = container.querySelector('[data-testid="chain-row-chain-binding-2"]')
    expect(row2).toBeTruthy()
    expect(row2?.textContent).not.toContain('node-isolated-99')
    expect(row2?.textContent).toContain('目标已失效')
    // Missing reference indicator must be shown for node-isolated-99
    expect(row2?.textContent).toContain('引用失效')
    expect(row2?.textContent).toContain('P1') // node priority
  })

  it('renders lower half ChainEffectLedger with per-node dialer assignment and filters', async () => {
    await mountView()

    const ledger = container.querySelector('[data-testid="chain-effect-ledger"]')
    expect(ledger).toBeTruthy()

    expect(ledger?.textContent).toContain('节点连接路径')
    // Total count: 2, Chained count: 1
    const totalCount = container.querySelector('[data-testid="ledger-total-count"]')
    expect(totalCount?.textContent).toContain('2')
    const chainedCount = container.querySelector('[data-testid="ledger-chained-count"]')
    expect(chainedCount?.textContent).toContain('1')

    // Node JP 1 is chained
    const nodeRow = container.querySelector('[data-testid="ledger-node-row-node-jp-1"]')
    expect(nodeRow).toBeTruthy()
    expect(nodeRow?.textContent).toContain('Global Upstream Group')
    expect(nodeRow?.textContent).not.toContain('group-upstream')
    expect(nodeRow?.textContent).not.toContain('chain-binding-1')
    expect(nodeRow?.textContent).not.toContain('node-jp-1')
    expect(nodeRow?.textContent).toContain('订阅绑定')
    container.querySelector<HTMLButtonElement>('[data-testid="chain-effects-tab"]')!.click()
    await nextTick()
    nodeRow!.querySelector<HTMLButtonElement>('[data-testid="ledger-edit-node-jp-1"]')!.click()
    await nextTick()
    expect(document.querySelector<HTMLSelectElement>('[data-testid="chain-target-id"]')!.value).toBe('sub-main')
  })

  it('presents a failed bindings read once and restores the list through its retry action', async () => {
    let failBindings = true
    vi.mocked(api.get).mockImplementation(async (path: string) => {
      if (path === '/api/v1/proxy-chains') {
        if (failBindings) throw new Error('Bindings unavailable')
        return { ...mockConfig }
      }
      if (path.endsWith('/options')) return { ...mockOptions }
      return { ...mockEffects }
    })
    await mountView()
    await vi.waitFor(() => expect(container.querySelectorAll('[role="alert"]')).toHaveLength(1))
    const error = container.querySelector('[data-testid="section-error"]')!
    expect(error.textContent).toContain('Bindings unavailable')
    expect(container.querySelector('[data-testid="read-receipt"]')).toBeNull()
    failBindings = false
    error.querySelector<HTMLButtonElement>('button')!.click()
    await vi.waitFor(() => expect(container.querySelector('[data-testid="chains-table"]')).toBeTruthy())
    expect(container.querySelector('[role="alert"]')).toBeNull()
  })

  it('shows only the edited binding’s impact, not totals from unrelated bindings', async () => {
    vi.mocked(api.post).mockResolvedValue({ version: mockConfig.version, effects: [
      { binding_id: 'unrelated', target_count: 999, chain_count: 999 },
      { ...mockEffects.effects[0], target_count: 3, chain_count: 2 },
    ], nodes: [] })
    await mountView()
    container.querySelector<HTMLButtonElement>('[data-testid="chain-edit-btn-chain-binding-1"]')!.click()
    await nextTick()
    await Promise.resolve()
    await nextTick()
    const preview = document.querySelector('[data-testid="chain-preview-card"]')!
    expect(preview.textContent).toContain('3')
    expect(preview.textContent).not.toContain('999')
  })

  it('opens drawer on "新建绑定" button click', async () => {
    await mountView()

    const newBtn = container.querySelector('[data-testid="new-chain-btn"]') as HTMLButtonElement
    expect(newBtn).toBeTruthy()

    newBtn.click()
    await nextTick()

    const drawer = document.body.querySelector('[data-testid="chain-drawer"]')
    expect(drawer).toBeTruthy()
  })

  it('opens drawer on edit button click and populates draft', async () => {
    await mountView()

    const editBtn = container.querySelector('[data-testid="chain-edit-btn-chain-binding-1"]') as HTMLButtonElement
    expect(editBtn).toBeTruthy()

    editBtn.click()
    await nextTick()

    const drawer = document.body.querySelector('[data-testid="chain-drawer"]')
    expect(drawer).toBeTruthy()
  })

  it('keeps dropdown values stable while hiding identifiers, including missing options', async () => {
    await mountView()
    container.querySelector<HTMLButtonElement>('[data-testid="chain-edit-btn-chain-binding-2"]')!.click()
    await nextTick()
    const drawer = document.body.querySelector('[data-testid="chain-drawer"]')!
    const target = drawer.querySelector<HTMLSelectElement>('[data-testid="chain-target-id"]')!
    const dialer = drawer.querySelector<HTMLSelectElement>('[data-testid="chain-dialer-id"]')!
    expect(target.value).toBe('node-isolated-99')
    expect(dialer.value).toBe('node-hk-1')
    expect(drawer.textContent).toContain('Hong Kong Node 1')
    expect(drawer.textContent).toContain('目标已失效')
    expect(drawer.textContent).not.toContain('node-isolated-99')
    expect(drawer.textContent).not.toContain('node-hk-1')
  })

  it('opens delete confirmation modal on delete action and handles 422 errors safely', async () => {
    vi.spyOn(api, 'delete').mockRejectedValue(
      new ApiError(422, 'chain_cycle', 'Cannot delete: exposes cyclic proxy dependency')
    )

    await mountView()

    const delBtn = container.querySelector('[data-testid="chain-delete-btn-chain-binding-1"]') as HTMLButtonElement
    expect(delBtn).toBeTruthy()

    delBtn.click()
    await nextTick()

    const modal = document.body.querySelector('[data-testid="chain-delete-modal"]')
    expect(modal).toBeTruthy()

    // Click confirm in modal
    const confirmBtn = modal?.querySelector('[data-testid="confirm-modal-confirm"]') as HTMLButtonElement
    expect(confirmBtn).toBeTruthy()

    confirmBtn.click()
    await nextTick()
    await Promise.resolve()
    await nextTick()

    // 422 error must be visible in the modal
    const errAlert = modal?.querySelector('[data-testid="chain-delete-error"]')
    expect(errAlert).toBeTruthy()
    expect(errAlert?.textContent).toContain('exposes cyclic proxy dependency')
  })
})
