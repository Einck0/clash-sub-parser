// @vitest-environment jsdom
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { createApp, nextTick, type App as VueApp } from 'vue'
import App from './App.vue'
import { router } from './router'
import { i18n, setLocale } from './locales'
import { api } from './api/client'

// Browser geometry/contrast is verified against the same-SHA image; these cover interaction contracts.
describe('App navigation, theme and responsive lifecycle', () => {
  let app: VueApp | null = null
  let container: HTMLDivElement
  const hasNativeInert = 'inert' in HTMLElement.prototype
  beforeEach(() => {
    // Match native boolean reflection, as in Drawer.test.ts; jsdom25 omits inert.
    if (!hasNativeInert) {
      Object.defineProperty(HTMLElement.prototype, 'inert', {
        configurable: true,
        get(this: HTMLElement) { return this.hasAttribute('inert') },
        set(this: HTMLElement, value: boolean) { this.toggleAttribute('inert', Boolean(value)) },
      })
    }
    container = document.createElement('div')
    document.body.appendChild(container)
    setLocale('zh-CN')
    localStorage.setItem('csp_theme', 'dark')
    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/healthz') return { status: 'healthy' }
      if (path === '/api/v1/auth/status') return { mode: 'open', authenticated: true, subject: '' }
      return { items: [], total: 0 }
    })
  })
  afterEach(() => {
    app?.unmount()
    app = null
    container.remove()
    localStorage.removeItem('csp_theme')
    document.documentElement.removeAttribute('data-theme')
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
    if (!hasNativeInert) Reflect.deleteProperty(HTMLElement.prototype, 'inert')
    setLocale('zh-CN')
  })
  async function mount() {
    await router.push('/dashboard')
    await router.isReady()
    app = createApp(App)
    app.use(router)
    app.use(i18n)
    app.mount(container)
    await nextTick()
    await Promise.resolve()
    await nextTick()
    // JSDOM supplies no layout; the shared menu correctly closes offscreen triggers.
    vi.spyOn(themeButton().parentElement!, 'getBoundingClientRect').mockReturnValue({
      x: 346, y: 15.5, left: 346, top: 15.5, width: 32, height: 32, right: 378, bottom: 47.5, toJSON: () => ({}),
    })
  }
  const themeButton = () => container.querySelector<HTMLButtonElement>('[data-testid="theme-toggle"]')!
  const moreButton = () => container.querySelector<HTMLButtonElement>('[data-testid="dock-link-more"]')!

  function pressKey(key: string, shiftKey = false) {
    const event = new KeyboardEvent('keydown', { key, shiftKey, bubbles: true, cancelable: true })
    document.activeElement!.dispatchEvent(event)
    return event
  }

  function themeMenu() {
    const panel = document.getElementById(themeButton().getAttribute('aria-controls')!)!
    expect(panel).not.toBeNull()
    expect(panel.getAttribute('role')).toBe('menu')
    expect(panel.style.visibility).toBe('visible')
    return panel
  }

  async function openThemeByKey() {
    themeButton().focus()
    pressKey('ArrowDown')
    await nextTick()
    await nextTick()
    return themeMenu()
  }

  it('keeps three primary routes and six secondary routes accessible without rigid dock heights', async () => {
    await mount()
    const dock = container.querySelector<HTMLElement>('[data-testid="mobile-dock"]')!
    expect(dock).toBeTruthy()
    expect(dock.classList.contains('h-14')).toBe(false)
    expect(dock.classList.contains('min-h-[48px]')).toBe(false)
    expect(dock.classList.contains('csp-mobile-dock')).toBe(true)
    expect(dock.querySelector('.grid-cols-4')).toBeTruthy()
    for (const route of ['nodes', 'policy', 'subscriptions']) {
      expect(dock.querySelector(`a[data-testid="dock-link-${route}"]`)?.getAttribute('href')).toBe(`#/${route}`)
    }
    expect(moreButton().getAttribute('aria-expanded')).toBe('false')
    moreButton().focus()
    moreButton().click()
    await nextTick()
    await nextTick()
    expect(moreButton().getAttribute('aria-expanded')).toBe('true')
    const sheet = document.querySelector('[data-testid="mobile-more-sheet"]')!
    expect(sheet.closest('[role="dialog"]')).toBeTruthy()
    for (const route of ['dashboard', 'dns', 'chains', 'rules', 'publications', 'settings']) {
      expect(sheet.querySelector(`a[data-testid="dock-link-${route}"]`)).toBeTruthy()
    }
    expect(document.body.style.overflow).toBe('hidden')
    expect(dock.hasAttribute('inert')).toBe(true)
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }))
    await nextTick()
    await nextTick()
    expect(document.querySelector('[data-testid="mobile-more-sheet"]')).toBeNull()
    expect(document.activeElement).toBe(moreButton())
    expect(document.body.style.overflow).not.toBe('hidden')
    expect(dock.hasAttribute('inert')).toBe(false)
  })

  it('closes the mobile sheet on desktop resize and does not leave scrolling locked', async () => {
    await mount()
    moreButton().click()
    await nextTick()
    vi.stubGlobal('innerWidth', 1280)
    window.dispatchEvent(new Event('resize'))
    await nextTick()
    expect(moreButton().getAttribute('aria-expanded')).toBe('false')
    expect(document.body.style.overflow).not.toBe('hidden')
  })

  it('provides every desktop route as a native link, with one active tab and matching labels', async () => {
    await mount()
    const rail = container.querySelector('header nav')!
    expect(rail.querySelectorAll('a')).toHaveLength(9)
    for (const route of ['dashboard', 'nodes', 'subscriptions', 'policy', 'rules', 'dns', 'chains', 'publications', 'settings']) {
      const link = rail.querySelector(`a[href="#/${route}"]`)!
      expect(link).toBeTruthy()
      expect(link.getAttribute('aria-label')).toBeTruthy()
      expect(link.getAttribute('aria-label')).toBe(link.textContent?.trim())
    }
    expect(rail.querySelectorAll('[aria-current="page"]')).toHaveLength(1)
    expect(rail.querySelector('[aria-current="page"]')?.getAttribute('href')).toBe('#/dashboard')
  })

  it('opens a bounded, layered theme menu at 390×180 and preserves keyboard selection', async () => {
    await mount()
    vi.stubGlobal('innerWidth', 390)
    vi.stubGlobal('innerHeight', 180)
    const toggle = themeButton()
    const dock = container.querySelector('[data-testid="mobile-dock"]')!
    expect(toggle.getAttribute('aria-expanded')).toBe('false')
    toggle.click()
    await nextTick()
    await nextTick()
    const panel = themeMenu()
    expect(toggle.getAttribute('aria-expanded')).toBe('true')
    expect(panel.parentElement).toBe(document.body)
    expect(panel.style.position).toBe('fixed')
    expect(Number(panel.style.zIndex)).toBeGreaterThan(20) // the mobile dock's layer
    expect(parseFloat(panel.style.maxHeight)).toBeGreaterThan(0)
    expect(parseFloat(panel.style.top) + parseFloat(panel.style.maxHeight)).toBeLessThanOrEqual(180)
    expect(panel.classList.contains('overflow-y-auto')).toBe(true)
    expect(panel.querySelector('ul')?.classList.contains('grid-cols-1')).toBe(true)
    expect(dock.hasAttribute('inert')).toBe(false)

    const options = Array.from(panel.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]'))
    expect(options).toHaveLength(7)
    expect(options[1].getAttribute('aria-checked')).toBe('true')
    expect(document.activeElement).toBe(options[1])
    pressKey('Home')
    expect(document.activeElement).toBe(options[0])
    pressKey('End')
    expect(document.activeElement).toBe(options.at(-1))
    pressKey('ArrowUp')
    expect(document.activeElement).toBe(options.at(-2))
    options.at(-2)!.click()
    await nextTick()
    expect(document.documentElement.getAttribute('data-theme')).toBe('dracula')
    expect(localStorage.getItem('csp_theme')).toBe('dracula')
    expect(router.currentRoute.value.path).toBe('/dashboard')
    expect(toggle.getAttribute('aria-expanded')).toBe('false')
    expect(panel.isConnected).toBe(false)
    expect(document.activeElement).toBe(toggle)
  })

  it('respects OS light mode on first visit without persisting a preference', async () => {
    localStorage.removeItem('csp_theme')
    vi.stubGlobal('matchMedia', (query: string) => ({
      matches: query === '(prefers-color-scheme: light)',
      addEventListener: vi.fn(), removeEventListener: vi.fn(),
    }))
    await mount()
    expect(document.documentElement.dataset.theme).toBe('light')
    expect(localStorage.getItem('csp_theme')).toBeNull()
    const panel = await openThemeByKey()
    const dark = panel.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]')[1]
    dark.click()
    await nextTick()
    expect(document.documentElement.dataset.theme).toBe('dark')
    expect(localStorage.getItem('csp_theme')).toBe('dark')
  })

  it('closes theme on Escape, Tab in either direction, or an outside click', async () => {
    await mount()
    let panel = await openThemeByKey()
    expect(pressKey('Escape').defaultPrevented).toBe(true)
    await nextTick()
    expect(panel.isConnected).toBe(false)
    expect(document.activeElement).toBe(themeButton())

    for (const shiftKey of [false, true]) {
      panel = await openThemeByKey()
      expect(pressKey('Tab', shiftKey).defaultPrevented).toBe(false)
      await nextTick()
      expect(panel.isConnected).toBe(false)
      // JSDOM does not execute native tab traversal. The trigger anchors its starting point.
      expect(document.activeElement).toBe(themeButton())
    }

    panel = await openThemeByKey()
    const language = container.querySelector<HTMLButtonElement>('[data-testid="language-toggle"]')!
    language.focus()
    language.dispatchEvent(new MouseEvent('pointerdown', { bubbles: true }))
    language.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 1 }))
    await nextTick()
    expect(panel.isConnected).toBe(false)
    expect(themeButton().getAttribute('aria-expanded')).toBe('false')
    expect(document.activeElement).toBe(language)
    expect(document.body.style.overflow).not.toBe('hidden')
  })

  it('dismisses the theme menu on route changes and when the More drawer takes focus', async () => {
    await mount()
    let panel = await openThemeByKey()
    await router.push('/dashboard?source=theme-test')
    await nextTick()
    expect(panel.isConnected).toBe(false)
    expect(document.activeElement).not.toBe(themeButton())

    panel = await openThemeByKey()
    moreButton().focus()
    moreButton().click()
    await nextTick()
    await nextTick()
    expect(panel.isConnected).toBe(false)
    expect(themeButton().getAttribute('aria-expanded')).toBe('false')
    expect(moreButton().getAttribute('aria-expanded')).toBe('true')
    expect(document.activeElement).toBe(document.querySelector('[data-testid="drawer-close"]'))
  })

  it('keeps the header controls unclipped and updates accessible labels with locale', async () => {
    await mount()
    const header = container.querySelector('header')!
    expect(header.classList.contains('overflow-visible')).toBe(true)
    expect(header.querySelector('.min-w-0')).toBeTruthy()
    expect(header.querySelector('[data-testid="console-tools"]')?.classList.contains('shrink-0')).toBe(true)
    expect(themeButton().closest('header')).toBe(header)
    expect(themeButton().getAttribute('aria-label')).toBe('切换主题')
    setLocale('en-US')
    await nextTick()
    expect(themeButton().getAttribute('aria-label')).toBe('Choose theme')
    expect(document.documentElement.lang).toBe('en-US')
    expect(header.textContent).toContain('Service online')
  })
})
