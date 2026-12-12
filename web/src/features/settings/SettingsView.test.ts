// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import SettingsView from './SettingsView.vue'
import App from '../../App.vue'
import { api, ApiClient } from '../../api/client'
import { toastStore } from '../../ui/toast'
import { setLocale } from '../../locales'
import { router } from '../../router'
import { i18n } from '../../locales'

describe('SettingsView Component', () => {
  let container: HTMLDivElement
  let app: ReturnType<typeof createApp> | null = null

  async function navigate(action: () => void) {
    const completed = new Promise<void>(resolve => {
      const remove = router.afterEach(() => { remove(); resolve() })
    })
    action()
    await completed
    await nextTick()
  }

  beforeEach(async () => {
    container = document.createElement('div')
    document.body.appendChild(container)
    localStorage.clear()
    toastStore.clear()
    setLocale('zh-CN')
    vi.restoreAllMocks()
    const client = new ApiClient({ getAuthToken: () => window.localStorage.getItem('csp_token') })
    vi.spyOn(api, 'getAuthToken').mockImplementation(() => client.getAuthToken())
    vi.spyOn(api, 'setAuthToken').mockImplementation(token => client.setAuthToken(token))
    vi.spyOn(api, 'setCsrfToken').mockImplementation(token => client.setCsrfToken(token))
    await router.replace('/settings')
  })

  afterEach(() => {
    if (app) {
      app.unmount()
      app = null
    }
    container.remove()
    localStorage.clear()
    toastStore.clear()
    setLocale('zh-CN')
    vi.restoreAllMocks()
  })

  const settings = (admin = true, exportAuth = true, configured = true) => ({
    admin_auth_enabled: admin,
    export_auth_enabled: exportAuth,
    token_configured: configured,
    admin_mode: admin && configured ? 'protected' : 'open',
    export_mode: exportAuth ? 'protected' : 'open',
  })

  function mountSettings() {
    app = createApp({
      render() {
        return h(SettingsView)
      },
    })
    app.use(router)
    app.mount(container)

    return {
      getAuthModeBadge: () => container.querySelector('[data-testid="auth-mode-badge"]'),
      getStoredTokenDisplay: () => container.querySelector('[data-testid="stored-token-display"]'),
      getToggleVisibilityBtn: () => container.querySelector('[data-testid="toggle-token-visibility-btn"]') as HTMLButtonElement,
      getTokenInput: () => container.querySelector('input[data-testid="settings-token-input"]') as HTMLInputElement,
      getSaveTokenBtn: () => container.querySelector('button[data-testid="save-token-btn"]') as HTMLButtonElement,
      getTestConnectionBtn: () => container.querySelector('button[data-testid="test-connection-btn"]') as HTMLButtonElement,
      getClearTokenBtn: () => container.querySelector('button[data-testid="clear-token-btn"]') as HTMLButtonElement,
      getRuntimeInfo: () => container.querySelector('[data-testid="runtime-info"]'),
      getConnectionResult: () => container.querySelector('[data-testid="connection-result"]'),
      getSettingsSectionsNav: () => container.querySelector('[data-testid="settings-sections-nav"]'),
    }
  }

  it('keeps global settings separate from DNS and proxy chain routes', async () => {
    vi.spyOn(api, 'get').mockResolvedValue(settings())

    const { getSettingsSectionsNav } = mountSettings()
    await nextTick()

    const nav = getSettingsSectionsNav()
    expect(nav).toBeNull()
    expect(container.querySelector('[data-testid="settings-section-dns"]')).toBeNull()
    expect(container.querySelector('[data-testid="settings-section-chains"]')).toBeNull()
    expect(router.resolve('/dns').matched.length).toBeGreaterThan(0)
    expect(router.resolve('/chains').matched.length).toBeGreaterThan(0)
  })

  it('probes auth mode on mount and renders Open Mode with gentle warning style', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (path) =>
      path === '/api/v1/settings/auth' ? settings(false, true, false) : { mode: 'open', authenticated: true, subject: 'admin' }
    )

    const { getAuthModeBadge } = mountSettings()
    await nextTick()
    await new Promise((r) => setTimeout(r, 10))

    const badge = getAuthModeBadge()
    expect(badge).toBeTruthy()
    expect(badge?.textContent).toContain('开放模式')
  })

  it('probes auth mode on mount and renders Protected with green/success style', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (path) =>
      path === '/api/v1/settings/auth' ? settings() : { mode: 'protected', authenticated: true, subject: 'admin' }
    )

    const { getAuthModeBadge } = mountSettings()
    await nextTick()
    await new Promise((r) => setTimeout(r, 10))

    const badge = getAuthModeBadge()
    expect(badge).toBeTruthy()
    expect(badge?.textContent).toContain('受保护')
  })

  it('displays stored token masked by default and toggles visibility on click', async () => {
    localStorage.setItem('csp_token', 'my-super-secret-admin-token-12345')
    vi.spyOn(api, 'get').mockImplementation(async (path) =>
      path === '/api/v1/settings/auth' ? settings() : { mode: 'protected', authenticated: true, subject: 'admin' }
    )

    const { getStoredTokenDisplay, getToggleVisibilityBtn } = mountSettings()
    await nextTick()
    await new Promise((r) => setTimeout(r, 10))

    const display = getStoredTokenDisplay()
    const toggleBtn = getToggleVisibilityBtn()

    expect(display).toBeTruthy()
    // Default: masked, should not reveal full secret plaintext
    expect(display?.textContent).not.toBe('my-super-secret-admin-token-12345')
    expect(display?.textContent).toContain('••••')

    // Click toggle to show
    toggleBtn.click()
    await nextTick()
    expect(display?.textContent).toBe('my-super-secret-admin-token-12345')

    // Click toggle to mask again
    toggleBtn.click()
    await nextTick()
    expect(display?.textContent).toContain('••••')
  })

  it('displays empty/unconfigured state when no token is stored in localStorage', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (path) =>
      path === '/api/v1/settings/auth' ? settings(false, true, false) : { mode: 'open', authenticated: true, subject: 'admin' }
    )

    const { getStoredTokenDisplay } = mountSettings()
    await nextTick()
    await new Promise((r) => setTimeout(r, 10))

    const display = getStoredTokenDisplay()
    expect(display?.textContent?.toLowerCase()).toMatch(/none|未配置|no token/)
  })

  it('saves new token to localStorage, updates API client and pushes success toast', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (path) =>
      path === '/api/v1/settings/auth' ? settings() : { mode: 'protected', authenticated: true, subject: 'admin' }
    )
    vi.spyOn(api, 'put').mockResolvedValue(settings())
    const setAuthTokenSpy = vi.mocked(api.setAuthToken)

    const { getTokenInput, getSaveTokenBtn, getStoredTokenDisplay } = mountSettings()
    await nextTick()

    const input = getTokenInput()
    const saveBtn = getSaveTokenBtn()

    input.value = 'newly-created-token-888'
    input.dispatchEvent(new Event('input'))
    await nextTick()

    saveBtn.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 10))
    await nextTick()

    expect(localStorage.getItem('csp_token')).toBe('newly-created-token-888')
    expect(setAuthTokenSpy).toHaveBeenCalledWith('newly-created-token-888')
    expect(api.put).toHaveBeenCalledWith('/api/v1/settings/auth', expect.objectContaining({
      token: 'newly-created-token-888',
      admin_auth_enabled: true,
      export_auth_enabled: true,
    }))
    expect(toastStore.items.value.some((t) => t.tone === 'success')).toBe(true)
    expect(getStoredTokenDisplay()?.textContent).toContain('••••')
  })

  it('tests connectivity to backend and shows success state when reachable', async () => {
    const getSpy = vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/auth/status') {
        return { mode: 'protected', authenticated: true, subject: 'admin' }
      }
      return settings()
    })

    const { getTestConnectionBtn, getConnectionResult } = mountSettings()
    await nextTick()
    await new Promise((r) => setTimeout(r, 10))

    const testBtn = getTestConnectionBtn()
    testBtn.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 10))

    expect(getSpy).toHaveBeenCalledWith('/api/v1/auth/status')
    expect(toastStore.items.value.some((t) => t.tone === 'success')).toBe(true)
    expect(getConnectionResult()?.textContent?.toLowerCase()).toMatch(/connected|reachable|已连接|可达|正常|success/)
  })

  it('tests connectivity to backend and shows error state when request fails', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/auth/status') {
        throw new Error('Connection refused')
      }
      return settings()
    })

    const { getTestConnectionBtn, getConnectionResult } = mountSettings()
    await nextTick()
    await new Promise((r) => setTimeout(r, 10))

    const testBtn = getTestConnectionBtn()
    testBtn.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 10))

    expect(toastStore.items.value.some((t) => t.tone === 'error')).toBe(true)
    expect(getConnectionResult()?.textContent?.toLowerCase()).toMatch(/error|failed|refused|失败/)
  })

  it('clears stored token from localStorage, updates API client and pushes success toast', async () => {
    localStorage.setItem('csp_token', 'token-to-clear')
    vi.spyOn(api, 'get').mockImplementation(async (path) =>
      path === '/api/v1/settings/auth' ? settings() : { mode: 'open', authenticated: true, subject: 'admin' }
    )
    vi.spyOn(api, 'put').mockResolvedValue(settings(true, true, false))
    const setAuthTokenSpy = vi.mocked(api.setAuthToken)

    const { getClearTokenBtn, getStoredTokenDisplay } = mountSettings()
    await nextTick()
    await new Promise((r) => setTimeout(r, 10))

    const clearBtn = getClearTokenBtn()
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    clearBtn.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 10))
    await nextTick()

    expect(localStorage.getItem('csp_token')).toBeNull()
    expect(setAuthTokenSpy).toHaveBeenCalledWith(null)
    expect(getStoredTokenDisplay()?.textContent?.toLowerCase()).toMatch(/none|未配置|no token/)
    expect(toastStore.items.value.some((t) => t.tone === 'info' || t.tone === 'success')).toBe(true)
  })

  it.each([[false, false], [false, true], [true, false], [true, true]])(
    'reads and saves independent auth switches admin=%s export=%s',
    async (admin, exportAuth) => {
      vi.spyOn(api, 'get').mockImplementation(async (path) =>
        path === '/api/v1/settings/auth' ? settings(admin, exportAuth) : { mode: 'open', authenticated: true, subject: 'admin' }
      )
      const put = vi.spyOn(api, 'put').mockResolvedValue(settings(admin, exportAuth))
      mountSettings()
      await nextTick()
      await new Promise((r) => setTimeout(r, 10))
      const adminSwitch = container.querySelector<HTMLInputElement>('[data-testid="admin-auth-switch"]')!
      const exportSwitch = container.querySelector<HTMLInputElement>('[data-testid="export-auth-switch"]')!
      expect(adminSwitch.checked).toBe(admin)
      expect(exportSwitch.checked).toBe(exportAuth)
      container.querySelector<HTMLButtonElement>('[data-testid="save-auth-switches-btn"]')!.click()
      await nextTick()
      expect(put).toHaveBeenCalledWith('/api/v1/settings/auth', { admin_auth_enabled: admin, export_auth_enabled: exportAuth })
    }
  )

  it('shows local preferences on demand without engineering runtime cards', async () => {
    vi.spyOn(api, 'get').mockResolvedValue({ mode: 'open', authenticated: true, subject: 'admin' })

    const { getRuntimeInfo } = mountSettings()
    await nextTick()

    const runtimeInfo = getRuntimeInfo() as HTMLDetailsElement
    expect(runtimeInfo).toBeTruthy()
    expect(runtimeInfo.open).toBe(false)
    runtimeInfo.querySelector('summary')!.click()
    await nextTick()
    expect(runtimeInfo.open).toBe(true)
    expect(runtimeInfo.textContent).toContain('本机偏好信息')
    expect(runtimeInfo.querySelector('dl')?.textContent).toContain('主题')
    expect(runtimeInfo.querySelector('dl')?.textContent).toContain('zh-CN')
    expect(runtimeInfo.textContent).not.toMatch(/Go 1\.22|internal\/webassets/)
  })

  it('displays single accurate token status badge without duplication in zh and en', async () => {
    localStorage.setItem('csp_token', 'token-active-123')
    vi.spyOn(api, 'get').mockImplementation(async (path) =>
      path === '/api/v1/settings/auth' ? settings() : { mode: 'protected', authenticated: true, subject: 'admin' }
    )

    mountSettings()
    await nextTick()
    await new Promise((r) => setTimeout(r, 10))

    const statusBadge = container.querySelector('[data-testid="token-status-badge"]')
    expect(statusBadge).toBeTruthy()
    expect(statusBadge?.textContent?.trim()).toBe('活跃')
    expect(statusBadge?.textContent).not.toContain('活跃 活跃')

    setLocale('en-US')
    await nextTick()
    expect(statusBadge?.textContent?.trim()).toBe('Active')
    expect(statusBadge?.textContent).not.toContain('Active Active')
  })

  it('keeps appearance focused on browser preferences without a duplicate DNS shortcut', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (path) =>
      path === '/api/v1/settings/auth' ? settings() : { mode: 'open' }
    )

    mountSettings()
    await router.isReady()
    await nextTick()
    const displayTab = container.querySelector<HTMLAnchorElement>('[data-testid="settings-tab-display"]')!
    await navigate(() => displayTab.click())
    const panel = container.querySelector('[data-testid="settings-panel-display"]') as HTMLElement
    expect(panel.style.display).not.toBe('none')
    expect(panel.querySelector('[data-testid="theme-settings-card"]')).not.toBeNull()
    expect(panel.querySelector('[data-testid="language-settings-card"]')).not.toBeNull()
    expect(panel.querySelector('[data-testid="settings-dns-card"]')).toBeNull()
    expect(panel.querySelector('[data-testid="jump-to-dns-btn"]')).toBeNull()
    expect(router.resolve('/dns').matched.length).toBeGreaterThan(0)
    expect(router.resolve('/chains').matched.length).toBeGreaterThan(0)
  })

  it('renders 5 category tabs and mobile select with connection panel active by default', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (path) =>
      path === '/api/v1/settings/auth' ? settings() : { mode: 'open' }
    )

    mountSettings()
    await nextTick()

    // 5 category tabs exist
    expect(container.querySelector('[data-testid="settings-tab-connection"]')).toBeTruthy()
    expect(container.querySelector('[data-testid="settings-tab-probe"]')).toBeTruthy()
    const filterTab = container.querySelector('[data-testid="settings-tab-filter"]')
    expect(filterTab).toBeTruthy()
    expect(filterTab?.textContent).toContain('全局筛选')
    expect(filterTab?.textContent).toContain('候选节点、空组处理')
    expect(container.querySelector('[data-testid="settings-tab-security"]')).toBeTruthy()
    expect(container.querySelector('[data-testid="settings-tab-display"]')).toBeTruthy()

    // Mobile select exists with 5 options
    const mobileSelect = container.querySelector(
      '[data-testid="settings-category-select"]'
    ) as HTMLSelectElement
    expect(mobileSelect).toBeTruthy()
    expect(mobileSelect.options).toHaveLength(5)
    expect(mobileSelect.value).toBe('connection')

    // Default active panel is connection
    const panelConnection = container.querySelector('[data-testid="settings-panel-connection"]') as HTMLElement
    const panelProbe = container.querySelector('[data-testid="settings-panel-probe"]') as HTMLElement
    expect(panelConnection.style.display).not.toBe('none')
    expect(panelProbe.style.display).toBe('none')
  })

  it('switches active category panel via desktop tabs and mobile select', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (path) =>
      path === '/api/v1/settings/auth' ? settings() : { mode: 'open' }
    )

    mountSettings()
    await nextTick()

    const probeTab = container.querySelector(
      '[data-testid="settings-tab-probe"]'
    ) as HTMLAnchorElement
    await navigate(() => probeTab.click())

    const panelConnection = container.querySelector('[data-testid="settings-panel-connection"]') as HTMLElement
    const panelProbe = container.querySelector('[data-testid="settings-panel-probe"]') as HTMLElement
    expect(panelConnection.style.display).toBe('none')
    expect(panelProbe.style.display).not.toBe('none')

    // Switch via mobile select to 'filter'
    const mobileSelect = container.querySelector(
      '[data-testid="settings-category-select"]'
    ) as HTMLSelectElement
    mobileSelect.value = 'filter'
    await navigate(() => mobileSelect.dispatchEvent(new Event('change')))

    const panelFilter = container.querySelector('[data-testid="settings-panel-filter"]') as HTMLElement
    expect(panelProbe.style.display).toBe('none')
    expect(panelFilter.style.display).not.toBe('none')

    // Switch via tab to 'security'
    const securityTab = container.querySelector(
      '[data-testid="settings-tab-security"]'
    ) as HTMLAnchorElement
    await navigate(() => securityTab.click())

    const panelSecurity = container.querySelector('[data-testid="settings-panel-security"]') as HTMLElement
    expect(panelFilter.style.display).toBe('none')
    expect(panelSecurity.style.display).not.toBe('none')
  })

  it('marks exactly one section current while retaining unrelated query state', async () => {
    vi.spyOn(api, 'get').mockResolvedValue(settings())
    await router.replace('/settings?section=unknown&context=retained')
    mountSettings()
    await nextTick()
    const nav = container.querySelector('[data-testid="settings-navigation"] nav')!
    expect(nav.querySelectorAll('[aria-current="page"]')).toHaveLength(1)
    expect(nav.querySelector('[aria-current="page"]')?.getAttribute('data-testid')).toBe('settings-tab-connection')
    const security = container.querySelector<HTMLAnchorElement>('[data-testid="settings-tab-security"]')!
    await navigate(() => security.click())
    expect(router.currentRoute.value.query.context).toBe('retained')
    expect(nav.querySelectorAll('[aria-current="page"]')).toHaveLength(1)
    expect(nav.querySelector('[aria-current="page"]')).toBe(security)
  })

  it('conceals a revealed bearer on section changes without discarding its replacement draft', async () => {
    localStorage.setItem('csp_token', 'synthetic-stored-bearer')
    vi.spyOn(api, 'get').mockResolvedValue(settings())
    const { getToggleVisibilityBtn, getStoredTokenDisplay, getTokenInput } = mountSettings()
    await new Promise(resolve => setTimeout(resolve, 10))
    await router.push('/settings?section=security')
    await nextTick()
    const input = getTokenInput()
    input.value = 'synthetic-replacement-draft'
    input.dispatchEvent(new Event('input'))
    getToggleVisibilityBtn().click()
    await nextTick()
    expect(getStoredTokenDisplay()?.textContent).toContain('synthetic-stored-bearer')
    await router.push('/settings?section=display')
    await nextTick()
    expect(container.textContent).not.toContain('synthetic-stored-bearer')
    expect(input.value).toBe('synthetic-replacement-draft')
    expect(container.querySelector('[data-testid="settings-dirty-security"]')).not.toBeNull()
  })

  it('retains unsubmitted token draft across category switching without resetting', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (path) =>
      path === '/api/v1/settings/auth' ? settings() : { mode: 'open' }
    )

    const { getTokenInput } = mountSettings()
    await nextTick()

    // Switch to security tab first
    const securityTab = container.querySelector(
      '[data-testid="settings-tab-security"]'
    ) as HTMLAnchorElement
    await navigate(() => securityTab.click())

    const tokenInput = getTokenInput()
    tokenInput.value = 'my-unsaved-draft-token-999'
    tokenInput.dispatchEvent(new Event('input'))
    await nextTick()

    // Switch category away to display
    const displayTab = container.querySelector(
      '[data-testid="settings-tab-display"]'
    ) as HTMLAnchorElement
    await navigate(() => displayTab.click())

    // Switch category back to security
    await navigate(() => securityTab.click())

    // Draft input is completely preserved
    expect(getTokenInput().value).toBe('my-unsaved-draft-token-999')
  })

  it('session protection: late response does not overwrite active auth mode', async () => {
    let resolveFirstProbe!: (val: any) => void
    const firstProbePromise = new Promise((resolve) => {
      resolveFirstProbe = resolve
    })

    let resolveConnectionTest!: (val: any) => void
    const connectionTestPromise = new Promise((resolve) => {
      resolveConnectionTest = resolve
    })

    let probeCount = 0
    vi.spyOn(api, 'get').mockImplementation(async (path) => {
      if (path === '/api/v1/settings/auth') {
        probeCount++
        if (probeCount === 1) return firstProbePromise
        return settings(true, true, true)
      }
      if (path === '/api/v1/auth/status') {
        return connectionTestPromise
      }
      return { mode: 'protected' }
    })

    const { getAuthModeBadge, getTestConnectionBtn } = mountSettings()
    await nextTick()

    const badge = getAuthModeBadge()
    const testBtn = getTestConnectionBtn()

    // While first probe is pending, badge is in loading/probing state (session busy)
    expect(badge?.textContent).toContain('探测中')
    expect(badge?.getAttribute('aria-busy')).toBe('true')

    // Trigger second session via test connection
    expect(testBtn).toBeTruthy()
    testBtn.click()
    await nextTick()

    // During connection test, button indicates busy state
    expect(testBtn.disabled).toBe(true)

    // Complete second session in protected mode
    resolveConnectionTest({ mode: 'protected', authenticated: true, subject: 'admin' })
    await nextTick()
    await new Promise((r) => setTimeout(r, 10))

    expect(testBtn.disabled).toBe(false)
    expect(badge?.textContent).toContain('受保护')
    expect(badge?.getAttribute('aria-busy')).toBe('false')

    // Simulate late response resolving with open mode from outdated initial session
    resolveFirstProbe(settings(false, false, false))
    await nextTick()
    await new Promise((r) => setTimeout(r, 10))

    // Session protection: late response does NOT overwrite the active auth mode
    expect(badge?.textContent).toContain('受保护')
    expect(badge?.textContent).not.toContain('开放模式')
  })
})

describe('App.vue Integration: Settings View & Topbar Auth Badge', () => {
  let container: HTMLDivElement
  let app: ReturnType<typeof createApp> | null = null

  beforeEach(() => {
    container = document.createElement('div')
    document.body.appendChild(container)
    localStorage.clear()
    toastStore.clear()
    setLocale('zh-CN')
    vi.restoreAllMocks()
  })

  afterEach(() => {
    if (app) {
      app.unmount()
      app = null
    }
    container.remove()
    localStorage.clear()
    toastStore.clear()
    setLocale('zh-CN')
    vi.restoreAllMocks()
  })

  function mountAppWithMocks(authMode: 'open' | 'token' = 'open') {
    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/healthz') return { status: 'healthy' }
      if (path === '/api/v1/settings/auth') return {
        admin_auth_enabled: true,
        export_auth_enabled: true,
        token_configured: authMode !== 'open',
        admin_mode: authMode === 'open' ? 'open' : 'protected',
        export_mode: 'protected',
      }
      if (path === '/api/v1/auth/status') {
        return {
          mode: authMode === 'open' ? 'open' : 'protected',
          authenticated: true,
          subject: 'admin',
        }
      }
      return { items: [], total: 0 }
    })

    app = createApp(App)
    app.use(router)
    app.use(i18n)
    app.mount(container)

    return {
      getHeaderAuthBadge: () => container.querySelector('[data-testid="header-auth-badge"]') as HTMLElement,
      getNavigationLinks: () => Array.from(container.querySelectorAll<HTMLAnchorElement>('[data-testid="desktop-navigation"] a')),
      getMainContent: () => container.querySelector('main'),
    }
  }

  it('renders Open Mode badge in topbar header when auth status is open', async () => {
    const { getHeaderAuthBadge } = mountAppWithMocks('open')
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    const badge = getHeaderAuthBadge()
    expect(badge).toBeTruthy()
    expect(badge.textContent).toContain('开放模式')
  })

  it('renders Protected badge in topbar header when auth status is protected', async () => {
    const { getHeaderAuthBadge } = mountAppWithMocks('token')
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    const badge = getHeaderAuthBadge()
    expect(badge).toBeTruthy()
    expect(badge.textContent).toContain('受保护')
  })

  it('clicking topbar auth badge navigates to Settings view', async () => {
    const { getHeaderAuthBadge, getMainContent } = mountAppWithMocks('token')
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    const badge = getHeaderAuthBadge()
    badge.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    const main = getMainContent()
    expect(main?.textContent).toContain('系统设置')
    expect(['#settings', '#/settings']).toContain(window.location.hash)
  })

  it('switches to Settings view when clicking Settings in navigation, replacing Phase 6.1 card', async () => {
    const { getNavigationLinks, getMainContent } = mountAppWithMocks('open')
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    const settingsLink = getNavigationLinks().find((link) => link.getAttribute('href') === '#/settings')
    expect(settingsLink).toBeTruthy()
    expect(settingsLink?.textContent).toMatch(/系统设置|Settings/)

    settingsLink?.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 25))

    const main = getMainContent()
    expect(main?.textContent).toContain('系统设置')
    expect(main?.textContent).not.toContain('Phase 6.1')
    expect(['#settings', '#/settings']).toContain(window.location.hash)
  })
})
