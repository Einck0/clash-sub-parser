// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, nextTick, type App as VueApp } from 'vue'
import App from './App.vue'
import { router } from './router'
import { i18n, setLocale } from './locales'
import { api } from './api/client'

describe('App.vue Navigation Integration with Proxy Chains', () => {
  let app: VueApp | null = null
  let container: HTMLDivElement | null = null

  beforeEach(() => {
    container = document.createElement('div')
    document.body.appendChild(container)
    setLocale('zh-CN')

    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/healthz') return { status: 'healthy' }
      if (path === '/api/v1/auth/status') return { mode: 'open', authenticated: true, subject: 'admin' }
      if (path === '/api/v1/proxy-chains') return { bindings: [], version: 'empty-v1' }
      if (path === '/api/v1/proxy-chains/options') return { nodes: [], groups: [], subscriptions: [] }
      if (path === '/api/v1/proxy-chains/effects') return { version: 'empty-v1', effects: [], nodes: [] }
      return { items: [], total: 0 }
    })
  })

  afterEach(() => {
    if (app) {
      app.unmount()
      app = null
    }
    if (container && container.parentNode) {
      container.parentNode.removeChild(container)
      container = null
    }
    vi.restoreAllMocks()
    setLocale('zh-CN')
  })

  async function mountApp(initialPath = '/chains') {
    await router.push(initialPath)
    await router.isReady()

    app = createApp(App)
    app.use(router)
    app.use(i18n)
    app.mount(container!)
    await nextTick()
    await Promise.resolve()
    await nextTick()
  }

  it('retains the last health conclusion during a manual refresh and settles the new failure', async () => {
    await mountApp('/chains')
    const indicator = container!.querySelector('.header-health-indicator')!
    const label = () => indicator.querySelector('#service-status')?.textContent
    expect(label()).toBe('服务在线')
    let reject!: (reason: Error) => void
    vi.mocked(api.get).mockImplementationOnce(() => new Promise((_done, fail) => { reject = fail }))
    const refresh = indicator.querySelector<HTMLButtonElement>('button')!
    refresh.click()
    await nextTick()
    expect(label()).toBe('服务在线')
    expect(refresh.disabled).toBe(true)
    expect(refresh.getAttribute('aria-busy')).toBe('true')
    reject(new Error('Synthetic offline'))
    await Promise.resolve()
    await nextTick()
    expect(label()).not.toBe('服务在线')
    expect(refresh.disabled).toBe(false)
  })

  it('keeps same-page filters, supports native modified clicks and names each link', async () => {
    await mountApp('/chains?q=retained')
    const link = container!.querySelector<HTMLAnchorElement>('[data-testid="desktop-navigation"] a[href="#/chains"]')!
    link.click()
    await nextTick()
    expect(router.currentRoute.value.query.q).toBe('retained')
    const modified = new MouseEvent('click', { ctrlKey: true, bubbles: true, cancelable: true })
    link.dispatchEvent(modified)
    expect(modified.defaultPrevented).toBe(false)
    expect(link.getAttribute('aria-label')).toBe('链式代理')
    container!.querySelector<HTMLAnchorElement>('.csp-skip-link')!.click()
    expect(document.activeElement).toBe(container!.querySelector('main'))
  })

  it('renders chains navigation in the desktop rail', async () => {
    await mountApp('/chains')

    const chainsBtn = container!.querySelector('header nav a[href="#/chains"]')
    expect(chainsBtn).toBeTruthy()
    expect(chainsBtn?.textContent).toContain('链式代理')
    expect(chainsBtn?.getAttribute('aria-current')).toBe('page')
  })

  it('renders chains entry inside mobile More navigation sheet', async () => {
    await mountApp('/dashboard')

    const moreBtn = container!.querySelector('[data-testid="dock-link-more"]') as HTMLButtonElement
    expect(moreBtn).toBeTruthy()

    moreBtn.click()
    await nextTick()

    const moreSheet = document.body.querySelector('[data-testid="mobile-more-sheet"]')
    expect(moreSheet).toBeTruthy()

    const chainsLink = moreSheet!.querySelector('[data-testid="dock-link-chains"]')
    expect(chainsLink).toBeTruthy()
    expect(chainsLink?.textContent).toContain('链式代理')
  })

  it('updates navigation label when switching locale to en-US', async () => {
    setLocale('en-US')
    await mountApp('/chains')

    const chainsBtn = container!.querySelector('header nav a[href="#/chains"]')
    expect(chainsBtn?.textContent).toContain('Proxy Chains')
  })

  it.each([
    ['zh-CN', [['dns', 'DNS 配置'], ['chains', '链式代理'], ['settings', '系统设置']]],
    ['en-US', [['dns', 'DNS'], ['chains', 'Proxy Chains'], ['settings', 'Settings']]],
  ] as const)('uses the same configuration names in desktop and More navigation in %s', async (locale, entries) => {
    setLocale(locale)
    await mountApp('/dashboard')
    container!.querySelector<HTMLButtonElement>('[data-testid="dock-link-more"]')!.click()
    await nextTick()
    const sheet = document.body.querySelector('[data-testid="mobile-more-sheet"]')!
    expect(sheet).toBeTruthy()
    for (const [route, label] of entries) {
      const desktop = container!.querySelector<HTMLAnchorElement>(`header nav a[href="#/${route}"]`)!
      const mobile = sheet.querySelector<HTMLAnchorElement>(`[data-testid="dock-link-${route}"]`)!
      expect(desktop.textContent?.trim()).toBe(label)
      expect(desktop.getAttribute('aria-label')).toBe(label)
      expect(mobile.textContent?.trim()).toBe(label)
      expect(mobile.getAttribute('href')).toBe(desktop.getAttribute('href'))
    }
  })

  it('updates aria-current when navigating between routes', async () => {
    await mountApp('/dashboard')

    const chainsBtn = container!.querySelector('header nav a[href="#/chains"]')
    expect(chainsBtn?.getAttribute('aria-current')).toBeNull()

    const dashboardBtn = container!.querySelector('header nav a[href="#/dashboard"]')
    expect(dashboardBtn?.getAttribute('aria-current')).toBe('page')
    await router.push('/chains')
    expect(chainsBtn?.getAttribute('aria-current')).toBe('page')
    expect(dashboardBtn?.hasAttribute('aria-current')).toBe(false)
  })

  it('locks both navigation surfaces and makes no business reads while signed out', async () => {
    vi.mocked(api.get).mockImplementation(async path => path === '/api/v1/auth/status'
      ? { mode: 'protected', authenticated: false, subject: '' } : {})
    await mountApp('/dashboard')
    expect(container!.querySelector('[data-testid="auth-gate"]')).toBeTruthy()
    expect(container!.querySelectorAll('nav')).toHaveLength(0)
    expect(container!.querySelector('[data-testid="dashboard-view"]')).toBeNull()
    expect(vi.mocked(api.get).mock.calls.map(([path]) => path).sort()).toEqual(['/api/v1/auth/status', '/healthz'])
  })

  it('shares a single service read between overview and global status', async () => {
    await mountApp('/dashboard')
    const reads = () => vi.mocked(api.get).mock.calls.filter(([path]) => path === '/healthz')
    expect(reads()).toHaveLength(1)
    vi.mocked(api.get).mockRejectedValueOnce(new Error('offline'))
    container!.querySelector<HTMLButtonElement>('[data-testid="refresh-health-btn"]')!.click()
    await vi.waitFor(() => expect(container!.querySelector('#service-status')?.textContent).toBe('连接异常'))
    expect(container!.querySelector('[data-testid="health-status-desc"]')?.textContent).toBe('连接失败')
    expect(reads()).toHaveLength(2)
  })
})
