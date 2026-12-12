// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, nextTick } from 'vue'
import { createRouter, createMemoryHistory, type Router } from 'vue-router'
import yaml from 'js-yaml'
import { api } from '../../api/client'
import { setLocale } from '../../locales'
import type { DnsSettings, ValidatedDns } from './dnsTypes'
import DnsView from './DnsView.vue'
import { probeFixture } from './dnsProbe.fixtures'

const base = (overrides?: Partial<DnsSettings>): DnsSettings => ({
  enabled: true,
  raw_yaml: 'dns:\n  enable: true\n',
  revision: 3,
  updated_at: '2026-10-25T10:00:00Z',
  source: 'saved',
  probe: probeFixture(),
  config: {
    enable: true,
    ipv6: false,
    'enhanced-mode': 'fake-ip',
    listen: '0.0.0.0:1053',
    'fake-ip-range': '198.18.0.1/16',
    'cache-algorithm': 'arc',
    'use-hosts': true,
    'use-system-hosts': false,
    'respect-rules': true,
    'fake-ip-filter': ['*.lan', '+.local'],
    nameserver: ['1.1.1.1'],
    'default-nameserver': ['114.114.114.114'],
    fallback: ['8.8.8.8'],
    'proxy-server-nameserver': ['1.0.0.1'],
    'direct-nameserver': ['223.5.5.5'],
    'nameserver-policy': { 'geosite:cn': '223.5.5.5' },
    'fallback-filter': { geoip: true },
    'proxy-server-nameserver-policy': { 'geosite:netflix': '1.0.0.1' },
    'direct-nameserver-follow-policy': true,
    'prefer-h3': false,
    extra: { kept: true, deep: { id: 100 } },
  },
  ...overrides,
})

let mountEl: HTMLDivElement
let app: ReturnType<typeof createApp>
let router: Router

function createTestRouter(): Router {
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/settings', component: { render: () => null } },
      { path: '/dns', component: DnsView },
      { path: '/chains', component: { render: () => null } },
    ],
  })
}

const flush = async () => {
  await Promise.resolve()
  await nextTick()
  await Promise.resolve()
  await nextTick()
}
function mount() {
  mountEl = document.createElement('div')
  document.body.appendChild(mountEl)
  app = createApp(DnsView)
  app.use(router)
  app.mount(mountEl)
}

let currentSettings: DnsSettings = base()

describe('DNS settings page (DnsView)', () => {
  beforeEach(async () => {
    setLocale('zh-CN')
    router = createTestRouter()
    await router.push('/dns')
    await router.isReady()
    document.body.innerHTML = ''
    currentSettings = base()
    vi.spyOn(api, 'get').mockImplementation(async () => ({ ...currentSettings }))
    vi.spyOn(api, 'post').mockImplementation(async (_path, body) => {
      const rawYaml = String((body as any).raw_yaml)
      let cfg: Record<string, unknown> = {}
      try {
        cfg = (yaml.load(rawYaml) as Record<string, unknown>) || {}
      } catch {
        cfg = { enable: false }
      }
      return { raw_yaml: rawYaml, config: cfg, probe: probeFixture({ source: 'draft', settings_revision: 0 }) } as ValidatedDns
    })
    vi.spyOn(api, 'put').mockImplementation(async (_path, body: any) => {
      currentSettings = {
        ...currentSettings,
        enabled: body.enabled !== undefined ? body.enabled : currentSettings.enabled,
        raw_yaml: body.raw_yaml !== undefined ? body.raw_yaml : currentSettings.raw_yaml,
        revision: currentSettings.revision + 1,
        probe: { ...currentSettings.probe, source: 'saved', settings_revision: currentSettings.revision + 1 },
        config: { ...(yaml.load(body.raw_yaml) as Record<string, unknown>), enable: body.enabled },
      }
      return { ...currentSettings }
    })
  })

  afterEach(() => {
    app?.unmount()
    mountEl?.remove()
    document.body.innerHTML = ''
    setLocale('zh-CN')
    vi.restoreAllMocks()
  })

  it('shows only actionable DNS status without mechanism panels or extra settings navigation', async () => {
    currentSettings = base({ probe: probeFixture({ node_source: 'proxy-server-nameserver', bootstrap_source: 'default-nameserver' }) })
    mount()
    await flush()

    expect(mountEl.querySelector('[data-testid="dns-application-status"]')?.textContent).toBe('配置可用，尚未用于检测')
    expect(mountEl.querySelector('[data-testid="dns-probe-guide"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="settings-sections-nav"]')).toBeNull()
    expect(mountEl.textContent).not.toMatch(/ECH|WireGuard|L3|generation|代际/)
    expect(api.get).toHaveBeenCalledTimes(1)
    expect(api.get).toHaveBeenCalledWith('/api/v1/settings/dns')
    expect(api.post).not.toHaveBeenCalled()
    expect(api.put).not.toHaveBeenCalled()
  })

  it('distinguishes never-saved auto defaults and disabled export from turning probe DNS off', async () => {
    currentSettings = base({ enabled: false, source: 'default', revision: 0, probe: probeFixture({ source: 'default', settings_revision: 0, node_source: 'auto', active_fields: [], export_only_fields: [] }) })
    mount()
    await flush()

    expect(mountEl.querySelector('[data-testid="dns-probe-guide"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-disabled-notice"]')?.textContent).toContain('客户端配置中的 DNS 已停用')
    expect(mountEl.querySelector('[data-testid="dns-disabled-notice"]')?.textContent).toContain('不会更改服务器的 DNS')
    expect((mountEl.querySelector('[data-testid="dns-enabled"]') as HTMLInputElement).checked).toBe(false)
    expect(mountEl.querySelector('[data-testid="dns-workspace-status"]')?.textContent).toBe('使用默认配置，尚未保存')

    setLocale('en-US')
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-application-status"]')?.textContent).toBe('Configuration available; not yet used for checks')
    expect(mountEl.querySelector('[data-testid="dns-disabled-notice"]')?.textContent).toContain('DNS is disabled in client configuration')
    expect(mountEl.querySelector('[data-testid="dns-workspace-status"]')?.textContent).toBe('Using defaults, not saved yet')
  })

  it('keeps unsupported draft preflight separate, marks it stale, and still saves client-valid settings losslessly', async () => {
    const unsupported = probeFixture({ state: 'unsupported', diagnostics: [{ code: 'unsupported_h3', field: 'prefer-h3' }], active_fields: ['nameserver', 'prefer-h3'] })
    currentSettings = base({ config: { ...base().config, 'prefer-h3': true }, probe: unsupported })
    vi.mocked(api.post).mockImplementation(async (_path, body: any) => ({ raw_yaml: body.raw_yaml, config: yaml.load(body.raw_yaml), probe: { ...unsupported, source: 'draft', settings_revision: 0 } }))
    mount()
    await flush()
    const nameserver = mountEl.querySelector('[aria-label="nameserver"]') as HTMLTextAreaElement
    nameserver.value = '9.9.9.9'
    nameserver.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    ;(mountEl.querySelector('[data-testid="dns-preview-btn"]') as HTMLButtonElement).click()
    await flush()

    expect(mountEl.querySelector('[data-testid="dns-preview-status-current"]')?.textContent).toContain('尚未保存')
    expect(mountEl.querySelector('[data-testid="dns-preview-limitation"]')?.textContent).toBe('当前无法用于检测，仍可保存和导出。')
    expect(mountEl.querySelector('[data-testid="dns-preview-diagnostics"]')?.textContent).toContain('prefer-h3 暂不能用于检测')
    expect(mountEl.querySelector('[data-testid="dns-application-status"]')).toBeNull()
    expect(currentSettings.config.nameserver).toEqual(['1.1.1.1'])
    expect(api.put).not.toHaveBeenCalled()

    nameserver.value = '149.112.112.112'
    nameserver.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-preview-status-stale"]')?.textContent).toContain('请重新校验')
    expect(mountEl.querySelector('[data-testid="dns-preview-limitation"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-preview-diagnostics"]')).toBeNull()
    const save = mountEl.querySelector('[data-testid="dns-save"]') as HTMLButtonElement
    expect(save.disabled).toBe(false)
    save.click()
    await flush()

    expect(api.put).toHaveBeenCalledTimes(1)
    expect(api.put).toHaveBeenCalledWith('/api/v1/settings/dns', expect.objectContaining({ raw_yaml: expect.stringContaining('prefer-h3: true'), expected_revision: 3 }))
    expect(currentSettings.config.nameserver).toEqual(['149.112.112.112'])
    expect(currentSettings.config.extra).toEqual(base().config.extra)
    expect(currentSettings.revision).toBe(4)
    expect(mountEl.querySelector('[data-testid="dns-application-status"]')?.textContent).toContain('当前无法用于检测，仍可保存和导出')
    expect(mountEl.querySelector('[data-testid="dns-preview-section"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-clean-badge"]')).not.toBeNull()
  })

  it('never echoes unknown diagnostic codes, fields or capability tokens and falls back safely in both locales', async () => {
    const secret = 'https://private.invalid/?token=DO-NOT-RENDER'
    currentSettings = base({ probe: probeFixture({ state: 'unsupported', diagnostics: [{ code: secret, field: secret }, { code: '__proto__', field: 'constructor' }], active_fields: ['nameserver', secret], export_only_fields: ['listen', secret] }) })
    mount()
    await flush()
    const panel = mountEl.querySelector('[data-testid="dns-application-diagnostics"]')!
    expect(panel.textContent).toContain('未识别的探针诊断')
    expect(panel.textContent).not.toContain(secret)
    expect(panel.textContent).not.toContain('__proto__')
    expect(panel.textContent).not.toContain('constructor')

    setLocale('en-US')
    await flush()
    expect(panel.textContent).toContain('Unrecognized probe diagnostic')
    expect(panel.textContent).not.toContain(secret)
  })

  it('renders a reported pending state without inventing a generation or polling a new endpoint', async () => {
    currentSettings = base({ probe: probeFixture({ state: 'pending' }) })
    mount()
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-application-status"]')?.textContent).toBe('等待应用')
    expect(mountEl.querySelector('[data-testid="dns-application-status"]')?.classList.contains('text-success')).toBe(false)
    expect(mountEl.querySelector('[data-testid="dns-workspace-status"]')?.textContent).toBe('已保存')
    expect(mountEl.querySelector('[data-testid="dns-application-status"]')?.textContent).not.toMatch(/rev \d|generation|代际/i)
    expect(api.get).toHaveBeenCalledTimes(1)
    expect(api.get).toHaveBeenCalledWith('/api/v1/settings/dns')
    expect(api.post).not.toHaveBeenCalled()
  })

  // These are DTO-consumer fixtures, not evidence that a real worker is ready.
  it.each(['default', 'saved'] as const)('accepts explicitly ready %s baseline evidence with matching revision and a supplied generation', async source => {
    const revision = source === 'default' ? 0 : 3
    currentSettings = base({ source, revision, enabled: source === 'saved', probe: probeFixture({ source, state: 'ready', settings_revision: revision, generation: 'fixture-reported-generation', node_source: source === 'default' ? 'auto' : 'nameserver' }) })
    mount()
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-application-status"]')?.textContent).toBe('当前配置已应用')
    expect(mountEl.querySelector('[data-testid="dns-application-status"]')?.classList.contains('text-success')).toBe(true)
    expect(mountEl.querySelector('[data-testid="dns-application-status"]')?.textContent).not.toMatch(/fixture-reported-generation|rev \d|联网成功/)
    expect(mountEl.querySelector('[data-testid="dns-workspace-status"]')?.textContent).toBe(source === 'default' ? '使用默认配置，尚未保存' : '已保存')
  })

  it.each([
    { baseline: { source: 'saved' as const, revision: 3 }, evidence: probeFixture({ state: 'ready', generation: null }) },
    { baseline: { source: 'saved' as const, revision: 3 }, evidence: probeFixture({ state: 'ready', generation: 'fixture-generation', settings_revision: 2 }) },
    { baseline: { source: 'default' as const, revision: 0 }, evidence: probeFixture({ source: 'default', state: 'ready', generation: null, settings_revision: 0 }) },
    { baseline: { source: 'default' as const, revision: 0 }, evidence: probeFixture({ source: 'default', state: 'ready', generation: '', settings_revision: 0 }) },
    { baseline: { source: 'default' as const, revision: 0 }, evidence: probeFixture({ source: 'default', state: 'ready', generation: '  ', settings_revision: 0 }) },
    { baseline: { source: 'default' as const, revision: 0 }, evidence: probeFixture({ source: 'default', state: 'ready', generation: 'fixture-generation', settings_revision: 1 }) },
    { baseline: { source: 'default' as const, revision: 0 }, evidence: probeFixture({ source: 'draft', state: 'ready', generation: 'fixture-generation', settings_revision: 0 }) },
    { baseline: { source: 'default' as const, revision: 0 }, evidence: probeFixture({ source: 'unknown', state: 'ready', generation: 'fixture-generation', settings_revision: 0 }) },
  ])('does not turn draft, unknown, incomplete or mismatched ready evidence into readiness: %j', async ({ baseline, evidence }) => {
    currentSettings = base({ ...baseline, probe: evidence })
    mount()
    await flush()
    const state = mountEl.querySelector('[data-testid="dns-application-status"]')!
    expect(state.textContent).toBe('尚未确认应用，请重新读取')
    expect(state.textContent).not.toMatch(/fixture-generation|rev \d|generation/)
    expect(state.classList.contains('text-success')).toBe(false)
  })

  it('does not infer ready from a matching default revision and generation when state is not_started', async () => {
    currentSettings = base({ source: 'default', revision: 0, probe: probeFixture({ source: 'default', state: 'not_started', settings_revision: 0, generation: 'fixture-generation' }) })
    mount()
    await flush()
    const state = mountEl.querySelector('[data-testid="dns-application-status"]')!
    expect(state.textContent).toBe('配置可用，尚未用于检测')
    expect(state.classList.contains('text-success')).toBe(false)
  })

  it('does not present an unreadable initial configuration as defaults or editable settings', async () => {
    vi.mocked(api.get).mockRejectedValueOnce(new Error('DNS settings could not be read'))
    mount()
    await flush()

    expect(mountEl.querySelector('[data-testid="dns-error"]')?.textContent).toContain('could not be read')
    expect(mountEl.querySelector('[data-testid="dns-clean-badge"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-save"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-enabled"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-raw-tab"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-visual-panel"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-probe-saved"]')).toBeNull()
    expect(mountEl.textContent).not.toContain('使用默认配置')
    expect(api.post).not.toHaveBeenCalled()
    expect(api.put).not.toHaveBeenCalled()

    ;(mountEl.querySelector('[data-testid="dns-error-retry"]') as HTMLButtonElement).click()
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-common-section"]')).not.toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-error"]')).toBeNull()
    expect(api.get).toHaveBeenCalledTimes(2)
    expect((mountEl.querySelector('[data-testid="dns-enabled"]') as HTMLInputElement).checked).toBe(true)
  })

  it('finds advanced fields without discarding a pending quick-entry input or unknown keys', async () => {
    mount()
    await flush()
    const addInput = mountEl.querySelector('[data-testid="dns-list-new-nameserver"]') as HTMLInputElement
    addInput.value = '9.9.9.9'
    addInput.dispatchEvent(new Event('input', { bubbles: true }))
    const search = mountEl.querySelector('[data-testid="dns-field-search"]') as HTMLInputElement
    search.value = 'proxy-server-nameserver-policy'
    search.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()

    const groupToggle = mountEl.querySelector('[data-testid="dns-group-toggle-routing-policy"]') as HTMLElement
    expect(groupToggle.tagName).toBe('SUMMARY')
    expect(groupToggle.closest('details')?.open).toBe(true)
    expect((mountEl.querySelector('[data-testid="dns-group-content-routing-policy"]') as HTMLElement).style.display).not.toBe('none')
    expect((mountEl.querySelector('[data-testid="dns-common-section"]') as HTMLElement).style.display).toBe('none')
    expect(mountEl.querySelector('[data-testid="dns-dirty-badge"]')).not.toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-pending-inputs"]')?.textContent).toContain('尚未添加')
    expect(addInput.value).toBe('9.9.9.9')
    expect((mountEl.querySelector('[data-testid="dns-save"]') as HTMLButtonElement).disabled).toBe(true)
    expect((mountEl.querySelector('[data-testid="dns-preview-btn"]') as HTMLButtonElement).disabled).toBe(true)
    expect(mountEl.querySelector('[data-testid="dns-unknown-keys"]')?.textContent).toContain('extra')

    ;(mountEl.querySelector('[data-testid="dns-raw-tab"]') as HTMLButtonElement).click()
    await flush()
    ;(mountEl.querySelector('[data-testid="dns-visual-tab"]') as HTMLButtonElement).click()
    await flush()
    const restoredInput = mountEl.querySelector('[data-testid="dns-list-new-nameserver"]') as HTMLInputElement
    expect(restoredInput.value).toBe('9.9.9.9')
    // The search input is remounted after switching back; clear the current control.
    const currentSearch = mountEl.querySelector('[data-testid="dns-field-search"]') as HTMLInputElement
    currentSearch.value = ''
    currentSearch.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    ;(mountEl.querySelector('[data-testid="dns-list-add-nameserver"]') as HTMLButtonElement).click()
    await flush()
    expect((mountEl.querySelector('[aria-label="nameserver"]') as HTMLTextAreaElement).value).toContain('9.9.9.9')
  })

  it('renders all resolver roles before client behavior without changing the saved configuration', async () => {
    mount()
    await flush()
    const resolverSection = mountEl.querySelector('[data-testid="dns-resolvers-section"]')!
    const fields = Array.from(resolverSection.querySelectorAll<HTMLTextAreaElement>('textarea[id^="field-"]')).map((field) => field.getAttribute('aria-label'))
    expect(fields).toEqual(['nameserver', 'default-nameserver', 'proxy-server-nameserver', 'direct-nameserver', 'fallback'])
    expect(resolverSection.querySelector('[data-testid="dns-list-proxy-server-nameserver"]')).not.toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-group-toggle-dedicated-servers"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-clean-badge"]')).not.toBeNull()
    expect(api.post).not.toHaveBeenCalled()
    expect(api.put).not.toHaveBeenCalled()
  })

  it('explains resolver roles and pending entries in English', async () => {
    setLocale('en-US')
    mount()
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-resolvers-section"]')?.textContent).toContain('Resolves proxy server hostnames')
    expect(mountEl.querySelector('[data-testid="dns-resolvers-section"]')?.textContent).toContain('Resolves upstream DoH/DoT hostnames, not proxy node hostnames')
    const input = mountEl.querySelector('[data-testid="dns-list-new-proxy-server-nameserver"]') as HTMLInputElement
    input.value = 'system'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-pending-inputs"]')?.textContent).toContain('have not been added')
    expect(input.value).toBe('system')
    expect((mountEl.querySelector('[data-testid="dns-save"]') as HTMLButtonElement).disabled).toBe(true)
  })

  it('guards reload for pending quick-entry text and clears it only after accepted successful reload', async () => {
    mount()
    await flush()
    const input = mountEl.querySelector('[data-testid="dns-list-new-proxy-server-nameserver"]') as HTMLInputElement
    input.value = 'system'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false)
    const reload = mountEl.querySelector('[data-testid="dns-reload"]') as HTMLButtonElement
    reload.click()
    await flush()
    expect(confirm).toHaveBeenCalled()
    expect(api.get).toHaveBeenCalledTimes(1)
    expect(input.value).toBe('system')

    confirm.mockReturnValueOnce(true)
    reload.click()
    await flush()
    expect(api.get).toHaveBeenCalledTimes(2)
    expect(input.value).toBe('')
    expect(mountEl.querySelector('[data-testid="dns-pending-inputs"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-clean-badge"]')).not.toBeNull()
  })

  it('can review and focus pending input hidden by a field search', async () => {
    mount()
    await flush()
    const input = mountEl.querySelector('[data-testid="dns-list-new-nameserver"]') as HTMLInputElement
    input.value = '9.9.9.9'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    const search = mountEl.querySelector('[data-testid="dns-field-search"]') as HTMLInputElement
    search.value = 'ipv6'
    search.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    ;(mountEl.querySelector('[data-testid="dns-review-pending"]') as HTMLButtonElement).click()
    await flush()
    expect(search.value).toBe('')
    expect(document.activeElement).toBe(input)
    ;(mountEl.querySelector('[data-testid="dns-list-add-nameserver"]') as HTMLButtonElement).click()
    await flush()
    expect(input.value).toBe('')
    expect(mountEl.querySelector('[data-testid="dns-pending-inputs"]')).toBeNull()
    expect((mountEl.querySelector('[data-testid="dns-save"]') as HTMLButtonElement).disabled).toBe(false)
  })

  it('shows read-back failure and confirms it without a second PUT', async () => {
    mount()
    await flush()
    ;(mountEl.querySelector('[data-testid="dns-enabled"]') as HTMLInputElement).click()
    await flush()
    vi.mocked(api.get).mockRejectedValueOnce(new Error('connection lost after write'))
    ;(mountEl.querySelector('[data-testid="dns-save"]') as HTMLButtonElement).click()
    await flush()

    expect(api.put).toHaveBeenCalledTimes(1)
    expect(mountEl.querySelector('[data-testid="dns-save-state"]')?.textContent).toContain('保存尚未确认，请重新读取确认')
    expect(api.get).toHaveBeenCalledTimes(2)
    expect(mountEl.querySelector('[data-testid="dns-error-retry"]')?.textContent).toContain('确认保存结果')
    expect(mountEl.querySelector('[data-testid="dns-error"]')?.textContent).toContain('DNS 保存已受理，暂时无法确认结果。草稿已保留，请点击“确认保存结果”，不要重复提交。')
    expect(mountEl.querySelector('[data-testid="dns-error"]')?.textContent).not.toMatch(/revision|generation|connection lost after write/i)
    expect(mountEl.querySelector('[data-testid="dns-dirty-badge"]')).not.toBeNull()
    ;(mountEl.querySelector('[data-testid="dns-error-retry"]') as HTMLButtonElement).click()
    await flush()

    expect(api.put).toHaveBeenCalledTimes(1)
    expect(api.get).toHaveBeenCalledTimes(3)
    expect(api.post).toHaveBeenCalledTimes(1)
    expect(mountEl.querySelector('[data-testid="dns-save-state"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-clean-badge"]')).not.toBeNull()
  })

  it('keeps DNS editing separate from general settings and chains', async () => {
    mount()
    await flush()

    expect(mountEl.querySelector('[data-testid="settings-sections-nav"]')).toBeNull()
    expect(mountEl.querySelector('a[href="/settings"]')).toBeNull()
    expect(mountEl.querySelector('a[href="/chains"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-resolvers-section"]')).not.toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-enabled"]')).not.toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-save"]')).not.toBeNull()
  })

  it('renders common core fields upfront without folding in accordions (nameserver, fallback, default-nameserver, fake-ip)', async () => {
    mount()
    await flush()

    const commonSection = mountEl.querySelector('[data-testid="dns-common-section"]')
    expect(commonSection).not.toBeNull()

    // Upfront fields are all immediately in DOM and visible
    expect(commonSection?.querySelector('[aria-label="nameserver"]')).not.toBeNull()
    expect(commonSection?.querySelector('[aria-label="fallback"]')).not.toBeNull()
    expect(commonSection?.querySelector('[aria-label="default-nameserver"]')).not.toBeNull()
    expect(commonSection?.querySelector('[aria-label="enhanced-mode"]')).not.toBeNull()
    expect(commonSection?.querySelector('[aria-label="fake-ip-range"]')).not.toBeNull()
    expect(commonSection?.querySelector('[aria-label="fake-ip-filter"]')).not.toBeNull()
    expect(commonSection?.querySelector('[aria-label="ipv6"]')).not.toBeNull()
    expect(commonSection?.querySelector('[aria-label="listen"]')).not.toBeNull()
  })

  it('preserves unfinished lines while typing, with live parsed changes and jump navigation', async () => {
    mount()
    await flush()
    mountEl.querySelector<HTMLElement>('[data-testid="dns-bulk-nameserver"]')!.click()
    const bulk = mountEl.querySelector<HTMLTextAreaElement>('[data-testid="dns-list-nameserver"]')!
    bulk.focus()
    bulk.value = '9.9.9.9\n'
    bulk.dispatchEvent(new Event('input'))
    await flush()
    expect(bulk.value).toBe('9.9.9.9\n')
    expect(mountEl.querySelector('[data-testid="dns-change-nameserver"]')?.textContent).toContain('9.9.9.9')
    mountEl.querySelector<HTMLButtonElement>('[data-testid="dns-jump-routing-policy"]')!.click()
    const policy = mountEl.querySelector<HTMLTextAreaElement>('[data-testid="dns-yaml-nameserver-policy"]')!
    expect(policy.closest('details')?.open).toBe(true)
    policy.focus()
    policy.value = 'example.org:\n  '
    policy.dispatchEvent(new Event('input'))
    await flush()
    expect(policy.value).toBe('example.org:\n  ')
    expect(api.put).not.toHaveBeenCalled()
  })

  it('supports list individual item remove and quick item add', async () => {
    mount()
    await flush()

    // Primary nameserver has 1 item initial ('1.1.1.1')
    expect(mountEl.querySelector('[data-testid="dns-list-item-nameserver-0"]')?.textContent).toContain('1.1.1.1')

    // Add new item via input
    const addInput = mountEl.querySelector('[data-testid="dns-list-new-nameserver"]') as HTMLInputElement
    const addBtn = mountEl.querySelector('[data-testid="dns-list-add-nameserver"]') as HTMLButtonElement
    addInput.value = '8.8.8.8'
    addInput.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()

    addBtn.click()
    await flush()

    expect(mountEl.querySelector('[data-testid="dns-list-item-nameserver-1"]')?.textContent).toContain('8.8.8.8')

    // Remove item at index 0 ('1.1.1.1')
    const removeBtn0 = mountEl.querySelector('[data-testid="dns-list-remove-nameserver-0"]') as HTMLButtonElement
    removeBtn0.click()
    await flush()

    // Now index 0 is '8.8.8.8'
    expect(mountEl.querySelector('[data-testid="dns-list-item-nameserver-0"]')?.textContent).toContain('8.8.8.8')
    expect(mountEl.querySelector('[data-testid="dns-list-item-nameserver-1"]')).toBeNull()
  })

  it('supports multiline paste into list input and batch textarea', async () => {
    mount()
    await flush()

    const addInput = mountEl.querySelector('[data-testid="dns-list-new-fallback"]') as HTMLInputElement
    expect(addInput).not.toBeNull()

    // Simulate paste event with multiple lines
    const pasteEvent = new Event('paste', { bubbles: true, cancelable: true }) as any
    pasteEvent.clipboardData = {
      getData: (type: string) => (type === 'text' ? '9.9.9.9\n149.112.112.112\n' : ''),
    }
    addInput.dispatchEvent(pasteEvent)
    await flush()

    // Fallback initially had '8.8.8.8', now should also have the pasted items
    expect(mountEl.querySelector('[data-testid="dns-list-item-fallback-0"]')?.textContent).toContain('8.8.8.8')
    expect(mountEl.querySelector('[data-testid="dns-list-item-fallback-1"]')?.textContent).toContain('9.9.9.9')
    expect(mountEl.querySelector('[data-testid="dns-list-item-fallback-2"]')?.textContent).toContain('149.112.112.112')
  })

  it.each([
    ['valid', '9.9.9.9\n149.112.112.112\n', 0, 0],
    ['valid', '9.9.9.9\n149.112.112.112\n', 6, 6],
    ['valid', '9.9.9.9\n149.112.112.112\n', 0, 6],
    ['blank', ' \n ', 6, 6],
    ['blank', ' \n ', 0, 6],
  ])('keeps pending input on multiline paste case %#', async (_kind, clipboard, start, end) => {
    mount()
    await flush()
    const input = mountEl.querySelector('[data-testid="dns-list-new-nameserver"]') as HTMLInputElement
    input.value = 'system'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    input.focus()
    input.setSelectionRange(Number(start), Number(end))
    const event = new Event('paste', { bubbles: true, cancelable: true })
    Object.defineProperty(event, 'clipboardData', { value: { getData: () => clipboard } })
    input.dispatchEvent(event)
    await flush()

    // Batch paste deliberately adds clipboard entries separately; selection
    // never authorizes dropping an existing pending entry in this control.
    expect(event.defaultPrevented).toBe(true)
    expect(input.value).toBe('system')
    expect(mountEl.querySelector('[data-testid="dns-pending-inputs"]')?.textContent).toContain('尚未添加')
    expect(mountEl.querySelector('[data-testid="dns-dirty-badge"]')).not.toBeNull()
    expect((mountEl.querySelector('[data-testid="dns-preview-btn"]') as HTMLButtonElement).disabled).toBe(true)
    expect((mountEl.querySelector('[data-testid="dns-save"]') as HTMLButtonElement).disabled).toBe(true)
    const list = mountEl.querySelector('[aria-label="nameserver"]') as HTMLTextAreaElement
    expect(list.value.split('\n')).toEqual(_kind === 'valid' ? ['1.1.1.1', '9.9.9.9', '149.112.112.112'] : ['1.1.1.1'])
    expect(api.post).not.toHaveBeenCalled()
    expect(api.put).not.toHaveBeenCalled()
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
    ;(mountEl.querySelector('[data-testid="dns-reload"]') as HTMLButtonElement).click()
    await flush()
    expect(confirm).toHaveBeenCalledOnce()
    expect(input.value).toBe('system')
    expect(api.get).toHaveBeenCalledTimes(1)

    ;(mountEl.querySelector('[data-testid="dns-list-add-nameserver"]') as HTMLButtonElement).click()
    await flush()
    expect(list.value.split('\n').at(-1)).toBe('system')
    expect(input.value).toBe('')
    expect(mountEl.querySelector('[data-testid="dns-pending-inputs"]')).toBeNull()
    expect((mountEl.querySelector('[data-testid="dns-preview-btn"]') as HTMLButtonElement).disabled).toBe(false)
  })

  it('loads config and visual edits validate with exact request body, PUT with expected revision, then GETs saved record', async () => {
    mount()
    await flush()
    expect(api.get).toHaveBeenCalledWith('/api/v1/settings/dns')
    expect(mountEl.querySelector('[data-testid="dns-view"]')?.getAttribute('aria-label')).toBe('DNS 配置')

    // Test primary nameserver batch textarea
    const nameserver = mountEl.querySelector('[aria-label="nameserver"]') as HTMLTextAreaElement
    nameserver.value = '9.9.9.9\n8.8.8.8'
    nameserver.dispatchEvent(new Event('input', { bubbles: true }))
    nameserver.dispatchEvent(new Event('change', { bubbles: true }))
    await flush()

    // Test enhanced-mode select
    const modeSelect = mountEl.querySelector('[aria-label="enhanced-mode"]') as HTMLSelectElement
    expect(modeSelect.value).toBe('fake-ip')
    modeSelect.value = 'redir-host'
    modeSelect.dispatchEvent(new Event('change', { bubbles: true }))
    await flush()

    // Test ipv6 tri-state select
    const ipv6Select = mountEl.querySelector('[aria-label="ipv6"]') as HTMLSelectElement
    expect(ipv6Select.value).toBe('false')
    ipv6Select.value = 'true'
    ipv6Select.dispatchEvent(new Event('change', { bubbles: true }))
    await flush()

    // Test listen text input
    const listenInput = mountEl.querySelector('[aria-label="listen"]') as HTMLInputElement
    expect(listenInput.value).toBe('0.0.0.0:1053')
    listenInput.value = '127.0.0.1:5353'
    listenInput.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()

    ;(mountEl.querySelector('[data-testid="dns-save"]') as HTMLButtonElement).click()
    await flush()

    expect(api.post).toHaveBeenCalledWith('/api/v1/settings/dns/validate', {
      enabled: true,
      raw_yaml: expect.stringContaining('9.9.9.9'),
    })
    expect(api.put).toHaveBeenCalledWith(
      '/api/v1/settings/dns',
      expect.objectContaining({
        enabled: true,
        expected_revision: 3,
        raw_yaml: expect.stringContaining('9.9.9.9'),
      })
    )
    expect(api.get).toHaveBeenCalledTimes(2)
  })

  it('removes a saved success message immediately when a newer raw draft is invalid, without another PUT', async () => {
    setLocale('en-US')
    mount()
    await flush()
    ;(mountEl.querySelector('[data-testid="dns-raw-tab"]') as HTMLButtonElement).click()
    await flush()

    const raw = mountEl.querySelector('[data-testid="dns-raw-editor"]') as HTMLTextAreaElement
    raw.value = 'nameserver:\n  - 9.9.9.9\n'
    raw.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    ;(mountEl.querySelector('[data-testid="dns-save"]') as HTMLButtonElement).click()
    await flush()

    const success = 'DNS settings saved and reloaded from server.'
    expect(mountEl.textContent).toContain(success)
    expect(mountEl.querySelector('[data-testid="dns-clean-badge"]')).not.toBeNull()
    const saved = structuredClone(currentSettings)
    const validationCalls = vi.mocked(api.post).mock.calls.length

    raw.value = 'nameserver: [\n  unfinished'
    raw.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()

    expect(mountEl.textContent).not.toContain(success)
    expect(raw.value).toBe('nameserver: [\n  unfinished')
    expect(mountEl.querySelector('[data-testid="dns-dirty-badge"]')).not.toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-clean-badge"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-raw-panel"] [role="alert"]')?.textContent).toContain('unfinished')
    expect(mountEl.querySelector('[data-testid="dns-workspace-status"]')?.textContent).toBe('Unsaved')
    expect(mountEl.querySelector('[data-testid="dns-draft-changes"]')).toBeNull()
    expect((mountEl.querySelector('[data-testid="dns-preview-btn"]') as HTMLButtonElement).disabled).toBe(true)
    expect((mountEl.querySelector('[data-testid="dns-save"]') as HTMLButtonElement).disabled).toBe(true)
    expect(currentSettings).toEqual(saved)
    expect(api.put).toHaveBeenCalledTimes(1)
    expect(api.post).toHaveBeenCalledTimes(validationCalls)

    ;(mountEl.querySelector('[data-testid="dns-save"]') as HTMLButtonElement).click()
    await flush()
    expect(api.post).toHaveBeenCalledTimes(validationCalls)
    expect(api.put).toHaveBeenCalledTimes(1)

    vi.mocked(api.post).mockRejectedValueOnce(new Error('DNS configuration must be valid YAML'))
    ;(mountEl.querySelector('[data-testid="dns-visual-tab"]') as HTMLButtonElement).click()
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-error"]')?.textContent).toContain('must be valid YAML')
    expect(mountEl.querySelector('[data-testid="dns-raw-tab"]')?.getAttribute('aria-selected')).toBe('true')
    expect(raw.value).toBe('nameserver: [\n  unfinished')
    expect(mountEl.textContent).not.toContain(success)
    expect(currentSettings).toEqual(saved)
    expect(api.post).toHaveBeenCalledTimes(validationCalls + 1)
    expect(api.put).toHaveBeenCalledTimes(1)
  })

  it('accurately tracks dirty indicator badges near toolbar', async () => {
    mount()
    await flush()

    expect(mountEl.querySelector('[data-testid="dns-clean-badge"]')?.textContent).toContain('已保存')
    expect(mountEl.querySelector('[data-testid="dns-dirty-badge"]')).toBeNull()

    // Modify a field -> becomes dirty
    const nameserver = mountEl.querySelector('[aria-label="nameserver"]') as HTMLTextAreaElement
    nameserver.value = '1.0.0.1'
    nameserver.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()

    expect(mountEl.querySelector('[data-testid="dns-dirty-badge"]')?.textContent).toContain('未保存')
    expect(mountEl.querySelector('[data-testid="dns-clean-badge"]')).toBeNull()

    // Save -> becomes clean
    ;(mountEl.querySelector('[data-testid="dns-save"]') as HTMLButtonElement).click()
    await flush()

    expect(mountEl.querySelector('[data-testid="dns-clean-badge"]')?.textContent).toContain('已保存')
    expect(mountEl.querySelector('[data-testid="dns-dirty-badge"]')).toBeNull()
  })

  it('handles natural YAML mapping: renders clean YAML, displays errors on invalid YAML syntax, preserves input', async () => {
    mount()
    await flush()

    // Open routing-policy group
    const policyGroupToggle = mountEl.querySelector('[data-testid="dns-group-toggle-routing-policy"]') as HTMLButtonElement
    expect(policyGroupToggle).not.toBeNull()
    policyGroupToggle.click()
    await flush()

    const policyEditor = mountEl.querySelector('[data-testid="dns-yaml-nameserver-policy"]') as HTMLTextAreaElement
    expect(policyEditor).not.toBeNull()
    expect(policyEditor.value).toContain('geosite:cn: 223.5.5.5')

    // Input invalid YAML syntax
    policyEditor.value = 'invalid: [ unclosed yaml array'
    policyEditor.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()

    // Error is displayed and invalid text is preserved
    expect(mountEl.querySelector('[data-testid="dns-error"]')?.textContent).toContain('nameserver-policy YAML 格式无效')
    expect(policyEditor.value).toBe('invalid: [ unclosed yaml array')

    // Save button is disabled
    const saveBtn = mountEl.querySelector('[data-testid="dns-save"]') as HTMLButtonElement
    expect(saveBtn.disabled).toBe(true)

    // Preview button is disabled
    const previewBtn = mountEl.querySelector('[data-testid="dns-preview-btn"]') as HTMLButtonElement
    expect(previewBtn.disabled).toBe(true)

    // Restore to valid natural YAML mapping
    policyEditor.value = 'geosite:cn: 119.29.29.29\ngeosite:google:\n  - 8.8.8.8\n  - 8.8.4.4'
    policyEditor.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()

    expect(mountEl.querySelector('[data-testid="dns-error"]')).toBeNull()
    expect(saveBtn.disabled).toBe(false)
    expect(previewBtn.disabled).toBe(false)

    saveBtn.click()
    await flush()

    expect(api.post).toHaveBeenCalledWith(
      '/api/v1/settings/dns/validate',
      expect.objectContaining({
        raw_yaml: expect.stringContaining('119.29.29.29'),
      })
    )
  })

  it('generates server-normalized YAML preview with current vs stale state tracking', async () => {
    mount()
    await flush()

    expect(mountEl.querySelector('[data-testid="dns-preview-section"]')).toBeNull()

    const previewBtn = mountEl.querySelector('[data-testid="dns-preview-btn"]') as HTMLButtonElement
    previewBtn.click()
    await flush()

    // Preview section is displayed with CURRENT status badge
    expect(mountEl.querySelector('[data-testid="dns-preview-section"]')).not.toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-preview-status-current"]')).not.toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-preview-status-stale"]')).toBeNull()

    // Modify a draft field -> status becomes STALE
    const nameserver = mountEl.querySelector('[aria-label="nameserver"]') as HTMLTextAreaElement
    nameserver.value = '10.0.0.1'
    nameserver.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()

    expect(mountEl.querySelector('[data-testid="dns-preview-status-stale"]')).not.toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-preview-status-current"]')).toBeNull()

    // Regenerate preview -> becomes CURRENT again
    previewBtn.click()
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-preview-status-current"]')).not.toBeNull()

    // Close preview via close button
    const closeBtn = mountEl.querySelector('[data-testid="dns-close-preview"]') as HTMLButtonElement
    closeBtn.click()
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-preview-section"]')).toBeNull()
    expect(document.activeElement).toBe(previewBtn)
  })

  it.each(['pending', 'invalid', 'busy'])('returns close-preview focus to the DNS region when the trigger is disabled by %s', async reason => {
    mount()
    await flush()
    const previewBtn = mountEl.querySelector('[data-testid="dns-preview-btn"]') as HTMLButtonElement
    previewBtn.click()
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-preview-section"]')).not.toBeNull()
    let finish: (() => void) | undefined
    if (reason === 'pending') {
      const input = mountEl.querySelector('[data-testid="dns-list-new-nameserver"]') as HTMLInputElement
      input.value = 'system'
      input.dispatchEvent(new Event('input', { bubbles: true }))
    } else if (reason === 'invalid') {
      ;(mountEl.querySelector('[data-testid="dns-group-toggle-routing-policy"]') as HTMLButtonElement).click()
      await flush()
      const input = mountEl.querySelector('[data-testid="dns-yaml-nameserver-policy"]') as HTMLTextAreaElement
      input.value = 'nameserver: ['
      input.dispatchEvent(new Event('input', { bubbles: true }))
    } else {
      const response = { raw_yaml: 'enable: true', config: { enable: true }, probe: probeFixture({ source: 'draft', settings_revision: 0 }) } as ValidatedDns
      vi.mocked(api.post).mockImplementationOnce(() => new Promise(resolve => { finish = () => resolve(response as any) }))
      previewBtn.click()
    }
    await flush()
    expect(previewBtn.disabled).toBe(true)
    const close = mountEl.querySelector('[data-testid="dns-close-preview"]') as HTMLButtonElement
    close.focus()
    close.click()
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-preview-section"]')).toBeNull()
    expect(document.activeElement).toBe(mountEl.querySelector('[data-testid="dns-view"]'))
    expect(previewBtn.disabled).toBe(true)
    finish?.()
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-preview-section"]')).toBeNull()
  })

  it('sends the standalone enabled toggle and preserves drafts on revision conflict (409)', async () => {
    mount()
    await flush()

    const toggle = mountEl.querySelector('[data-testid="dns-enabled"]') as HTMLInputElement
    toggle.click()
    await flush()

    const editorTab = mountEl.querySelector('[data-testid="dns-raw-tab"]') as HTMLButtonElement
    editorTab.click()
    await flush()

    const editor = mountEl.querySelector('[data-testid="dns-raw-editor"]') as HTMLTextAreaElement
    editor.value = 'enable: false'
    editor.dispatchEvent(new Event('input', { bubbles: true }))

    vi.mocked(api.put).mockRejectedValueOnce(Object.assign(new Error('conflict'), { status: 409, name: 'ApiError' }))
    ;(mountEl.querySelector('[data-testid="dns-save"]') as HTMLButtonElement).click()
    await flush()

    expect(api.put).toHaveBeenCalledWith(
      '/api/v1/settings/dns',
      expect.objectContaining({ enabled: false, raw_yaml: 'enable: false', expected_revision: 3 })
    )
    expect((mountEl.querySelector('[data-testid="dns-raw-editor"]') as HTMLTextAreaElement).value).toBe('enable: false')
    expect(mountEl.querySelector('[data-testid="dns-error"]')?.textContent).toContain('DNS 设置已被其他操作更改。草稿已保留，请读取服务器副本，比较并合并后再保存。')
    expect(mountEl.querySelector('[data-testid="dns-error"]')?.textContent).not.toMatch(/revision|generation|409/i)
    expect(mountEl.querySelector('[data-testid="dns-save-state"]')?.textContent).toContain('其他位置已修改，请比较后再保存')
    expect((mountEl.querySelector('[data-testid="dns-save"]') as HTMLButtonElement).disabled).toBe(true)

    currentSettings = {
      ...currentSettings,
      revision: 4,
      raw_yaml: 'enable: true\nlisten: 192.0.2.53:53\n',
      config: { enable: true, listen: '192.0.2.53:53' },
    }
    const confirmSpy = vi.spyOn(window, 'confirm')
    ;(mountEl.querySelector('[data-testid="dns-error-retry"]') as HTMLButtonElement).click()
    await flush()
    expect(confirmSpy).not.toHaveBeenCalled()
    expect(mountEl.querySelector('[data-testid="dns-save-state"]')).not.toBeNull()
    expect((mountEl.querySelector('[data-testid="dns-raw-editor"]') as HTMLTextAreaElement).value).toBe('enable: false')
    expect(mountEl.querySelector('[data-testid="dns-compare-revisions"]')?.textContent).toBe('已取得服务器副本；下方选择不会立即保存。')
    expect(mountEl.querySelector('[data-testid="dns-compare-revisions"]')?.textContent).not.toContain('rev 4')
    expect(mountEl.querySelector('[data-testid="dns-conflict-key-listen"]')?.textContent).toContain('192.0.2.53:53')
    expect(Array.from(mountEl.querySelectorAll('[data-testid="dns-conflict-key-listen"] h3')).map(heading => heading.textContent)).toEqual(['原配置', '我的修改', '已保存配置'])
    const merged = mountEl.querySelector('[data-testid="dns-apply-merge"]') as HTMLButtonElement
    expect(merged.disabled).toBe(true)
    ;(mountEl.querySelector('[data-testid="dns-choose-server-listen"]') as HTMLInputElement).click()
    await flush()
    expect(merged.disabled).toBe(false)
    merged.click()
    await flush()
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-save-state"]')).toBeNull()
    expect((mountEl.querySelector('[data-testid="dns-raw-editor"]') as HTMLTextAreaElement).value).toContain('enable: false')
    expect((mountEl.querySelector('[data-testid="dns-raw-editor"]') as HTMLTextAreaElement).value).toContain('192.0.2.53:53')
    expect(api.put).toHaveBeenCalledTimes(1)
    expect(document.activeElement).toBe(mountEl.querySelector('[data-testid="dns-draft-changes"]'))
    expect((mountEl.querySelector('[data-testid="dns-draft-changes"]') as HTMLDetailsElement).open).toBe(true)
    ;(mountEl.querySelector('[data-testid="dns-save"]') as HTMLButtonElement).click()
    await flush()
    expect(api.put).toHaveBeenLastCalledWith('/api/v1/settings/dns', expect.objectContaining({ expected_revision: 4, enabled: false }))
  })

  it('shows workspace baseline, exact changes, and version-bound preview without claiming client network validation', async () => {
    setLocale('en-US')
    mount()
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-workspace-status"]')?.textContent).toBe('Saved')
    expect(mountEl.querySelector('[data-testid="dns-draft-changes"]')).toBeNull()
    const saved = structuredClone(currentSettings)
    const list = mountEl.querySelector('[data-testid="dns-list-fallback"]') as HTMLTextAreaElement
    list.value = ''
    list.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-workspace-status"]')?.textContent).toBe('Unsaved')
    const changes = mountEl.querySelector('[data-testid="dns-draft-changes"]') as HTMLDetailsElement
    expect(changes.open).toBe(false)
    ;(changes.querySelector('summary') as HTMLElement).click()
    await flush()
    expect(changes.open).toBe(true)
    const change = mountEl.querySelector('[data-testid="dns-change-fallback"]')!
    expect(Array.from(change.querySelectorAll('pre')).map(pre => pre.textContent)).toEqual(['- 8.8.8.8', '[]'])
    expect(mountEl.querySelector('[data-testid="dns-empty-fallback"]')?.textContent).toContain('not unset')
    ;(mountEl.querySelector('[data-testid="dns-preview-btn"]') as HTMLButtonElement).click()
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-preview-status-current"]')?.textContent).toBe('Configuration validated, not saved.')
    expect(mountEl.querySelector('[data-testid="dns-preview-limitation"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-preview-section"]')?.textContent).not.toMatch(/network-success|generation|ECH|L3/)
    const previewYaml = mountEl.querySelector('[data-testid="dns-preview-yaml"]')?.textContent || ''
    expect(yaml.load(previewYaml)).toEqual({ ...saved.config, fallback: [] })
    expect(currentSettings).toEqual(saved)
    expect(api.put).not.toHaveBeenCalled()
    ;(mountEl.querySelector('[data-testid="dns-reset-fallback"]') as HTMLButtonElement).click()
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-change-fallback"]')?.textContent).toContain('Unset (key absent)')
    expect(mountEl.querySelector('[data-testid="dns-unset-hint-fallback"]')).not.toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-preview-status-stale"]')?.textContent).toContain('Changed since validation')
    expect(mountEl.querySelector('[data-testid="dns-preview-limitation"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-preview-yaml"]')?.textContent).toBe(previewYaml)
    expect(currentSettings).toEqual(saved)
    expect(api.post).toHaveBeenCalledTimes(1)
    expect(api.put).not.toHaveBeenCalled()
  })

  it('keeps long URI parameters readable, moves entries with focus, and preserves explicit empty until Reset', async () => {
    const uri = 'https://resolver.example/dns-query#DIRECT&ecs=192.0.2.1/24&h3=true'
    currentSettings.config.nameserver = [uri, 'system']
    mount()
    await flush()
    const down = mountEl.querySelector('[data-testid="dns-list-down-nameserver-0"]') as HTMLButtonElement
    down.focus()
    down.click()
    await flush()
    expect((mountEl.querySelector('[data-testid="dns-list-nameserver"]') as HTMLTextAreaElement).value).toBe(`system\n${uri}`)
    expect(mountEl.querySelector('[data-testid="dns-list-item-nameserver-1"]')?.textContent).toContain(uri)
    expect(document.activeElement).toBe(mountEl.querySelector('[data-testid="dns-list-item-nameserver-1"]'))
    ;(mountEl.querySelector('[data-testid="dns-list-remove-nameserver-1"]') as HTMLButtonElement).click()
    await flush()
    ;(mountEl.querySelector('[data-testid="dns-list-remove-nameserver-0"]') as HTMLButtonElement).click()
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-empty-nameserver"]')).not.toBeNull()
    expect(document.activeElement).toBe(mountEl.querySelector('[data-testid="dns-list-new-nameserver"]'))
    expect(mountEl.querySelector('[data-testid="dns-reset-nameserver"]')).not.toBeNull()
    ;(mountEl.querySelector('[data-testid="dns-reset-nameserver"]') as HTMLButtonElement).click()
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-empty-nameserver"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-unset-hint-nameserver"]')).not.toBeNull()
  })

  it('keeps pending inputs accessible in raw mode even when invalid YAML prevents returning to visual mode', async () => {
    mount()
    await flush()
    const input = mountEl.querySelector('[data-testid="dns-list-new-nameserver"]') as HTMLInputElement
    input.value = 'system'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    ;(mountEl.querySelector('[data-testid="dns-raw-tab"]') as HTMLButtonElement).click()
    await flush()
    const raw = mountEl.querySelector('[data-testid="dns-raw-editor"]') as HTMLTextAreaElement
    raw.value = 'broken: ['
    raw.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    vi.mocked(api.post).mockRejectedValueOnce(new Error('DNS configuration must be valid YAML'))
    ;(mountEl.querySelector('[data-testid="dns-visual-tab"]') as HTMLButtonElement).click()
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-raw-tab"]')?.getAttribute('aria-selected')).toBe('true')
    expect(mountEl.querySelector('[data-testid="dns-error"]')?.textContent).toContain('must be valid YAML')
    const validationCalls = vi.mocked(api.post).mock.calls.length
    const saved = structuredClone(currentSettings)
    const pending = mountEl.querySelector('[data-testid="dns-pending-input-nameserver"]') as HTMLTextAreaElement
    expect(pending.value).toBe('system')
    expect(mountEl.querySelector(`label[for="${pending.id}"]`)?.textContent).toContain('待添加')
    expect(pending.disabled).toBe(false)

    ;(mountEl.querySelector('[data-testid="dns-review-pending"]') as HTMLButtonElement).click()
    await flush()
    expect(document.activeElement).toBe(pending)
    pending.value = 'system\n9.9.9.9'
    pending.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    expect(pending.value).toBe('system\n9.9.9.9')
    expect(raw.value).toBe('broken: [')
    expect(mountEl.querySelector('[data-testid="dns-dirty-badge"]')).not.toBeNull()
    expect((mountEl.querySelector('[data-testid="dns-preview-btn"]') as HTMLButtonElement).disabled).toBe(true)
    expect((mountEl.querySelector('[data-testid="dns-save"]') as HTMLButtonElement).disabled).toBe(true)

    const clear = mountEl.querySelector('[data-testid="dns-clear-pending-nameserver"]') as HTMLButtonElement
    expect(clear.getAttribute('aria-label')).toContain('清空待添加条目')
    clear.click()
    await flush()
    expect(mountEl.querySelector('[data-testid="dns-pending-inputs"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-raw-pending-inputs"]')).toBeNull()
    expect(document.activeElement).toBe(raw)
    expect(raw.value).toBe('broken: [')
    expect(mountEl.querySelector('[data-testid="dns-raw-tab"]')?.getAttribute('aria-selected')).toBe('true')
    expect(mountEl.querySelector('[data-testid="dns-raw-panel"] [role="alert"]')?.textContent).toContain('broken')
    expect(mountEl.querySelector('[data-testid="dns-draft-changes"]')).toBeNull()
    expect(mountEl.querySelector('[data-testid="dns-dirty-badge"]')).not.toBeNull()
    expect((mountEl.querySelector('[data-testid="dns-preview-btn"]') as HTMLButtonElement).disabled).toBe(true)
    expect((mountEl.querySelector('[data-testid="dns-save"]') as HTMLButtonElement).disabled).toBe(true)
    expect(currentSettings).toEqual(saved)
    expect(api.get).toHaveBeenCalledTimes(1)
    expect(api.post).toHaveBeenCalledTimes(validationCalls)
    expect(api.put).not.toHaveBeenCalled()
  })

  it('keeps pending line breaks editable across modes and adds separate entries only on confirmation', async () => {
    mount()
    await flush()
    const editor = (id: string) => mountEl.querySelector<HTMLTextAreaElement>(`[data-testid="${id}"]`)!
    const type = async (field: HTMLTextAreaElement, text: string) => {
      field.value = text
      field.dispatchEvent(new Event('input', { bubbles: true }))
      await flush()
    }
    await type(editor('dns-list-new-nameserver'), 'system')
    mountEl.querySelector<HTMLButtonElement>('[data-testid="dns-raw-tab"]')!.click()
    await flush()
    await type(editor('dns-pending-input-nameserver'), 'system\n9.9.9.')
    mountEl.querySelector<HTMLButtonElement>('[data-testid="dns-visual-tab"]')!.click()
    await flush()
    const pending = editor('dns-list-new-nameserver')
    expect(pending.value).toBe('system\n9.9.9.')
    await type(pending, pending.value + '9')
    pending.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', isComposing: true }))
    await flush()
    expect(editor('dns-list-nameserver').value).toBe('1.1.1.1')
    expect(mountEl.querySelector<HTMLButtonElement>('[data-testid="dns-save"]')!.disabled).toBe(true)
    pending.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }))
    await flush()
    expect(editor('dns-list-nameserver').value).toBe('1.1.1.1\nsystem\n9.9.9.9')
    expect(pending.value).toBe('')
    expect(api.put).not.toHaveBeenCalled()
  })

  it('supports keyboard-only mode tabs with a stable roving tab stop', async () => {
    mount()
    await flush()
    const visual = mountEl.querySelector('[data-testid="dns-visual-tab"]') as HTMLButtonElement
    visual.focus()
    visual.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }))
    await flush()
    const raw = mountEl.querySelector('[data-testid="dns-raw-tab"]') as HTMLButtonElement
    expect(raw.getAttribute('tabindex')).toBe('0')
    expect(visual.getAttribute('tabindex')).toBe('-1')
    expect(document.activeElement).toBe(raw)
    raw.dispatchEvent(new KeyboardEvent('keydown', { key: 'Home', bubbles: true }))
    await flush()
    expect(document.activeElement).toBe(visual)
    expect(visual.getAttribute('tabindex')).toBe('0')
  })

  it('preserves draft and displays error on 422 validation failure', async () => {
    mount()
    await flush()

    const toggle = mountEl.querySelector('[data-testid="dns-enabled"]') as HTMLInputElement
    toggle.click()
    await flush()

    vi.mocked(api.put).mockRejectedValueOnce(
      Object.assign(new Error('Invalid DNS YAML parameters'), { status: 422, name: 'ApiError' })
    )
    ;(mountEl.querySelector('[data-testid="dns-save"]') as HTMLButtonElement).click()
    await flush()

    expect(mountEl.querySelector('[data-testid="dns-error"]')?.textContent).toContain('Invalid DNS YAML parameters')
  })

  it('confirms before discarding dirty draft on reload and disables reload during busy', async () => {
    mount()
    await flush()

    const toggle = mountEl.querySelector('[data-testid="dns-enabled"]') as HTMLInputElement
    toggle.click()
    await flush()

    const confirmSpy = vi.spyOn(window, 'confirm')
    confirmSpy.mockReturnValueOnce(false)

    // A failed mode switch must not replace the dirty raw draft.
    const rawTab = mountEl.querySelector('[data-testid="dns-raw-tab"]') as HTMLButtonElement
    rawTab.click()
    await flush()
    vi.mocked(api.post).mockRejectedValueOnce(new Error('YAML validation failed'))
    const visualTab = mountEl.querySelector('[data-testid="dns-visual-tab"]') as HTMLButtonElement
    visualTab.click()
    await flush()

    const reloadBtn = mountEl.querySelector('[data-testid="dns-reload"]') as HTMLButtonElement
    const raw = mountEl.querySelector('[data-testid="dns-raw-editor"]') as HTMLTextAreaElement
    const dirtyRaw = raw.value
    const validationCalls = vi.mocked(api.post).mock.calls.length
    const saved = structuredClone(currentSettings)
    expect(reloadBtn.disabled).toBe(false)
    reloadBtn.click()
    await flush()
    expect(confirmSpy).toHaveBeenCalledWith(expect.stringContaining('放弃未保存的 DNS 草稿'))
    expect(api.get).toHaveBeenCalledTimes(1)
    expect(raw.value).toBe(dirtyRaw)
    expect(toggle.checked).toBe(false)
    expect(mountEl.querySelector('[data-testid="dns-dirty-badge"]')).not.toBeNull()

    let rejectReload!: (reason: Error) => void
    const reloadResponse = new Promise<DnsSettings>((_resolve, reject) => { rejectReload = reject })
    vi.mocked(api.get).mockReturnValueOnce(reloadResponse)
    confirmSpy.mockReturnValueOnce(true)
    reloadBtn.click()
    await flush()
    try {
      expect(confirmSpy).toHaveBeenCalledTimes(2)
      expect(api.get).toHaveBeenCalledTimes(2)
      for (const testId of ['dns-reload', 'dns-enabled', 'dns-visual-tab', 'dns-raw-tab', 'dns-preview-btn', 'dns-save', 'dns-raw-editor']) {
        expect((mountEl.querySelector(`[data-testid="${testId}"]`) as HTMLButtonElement | HTMLInputElement | HTMLTextAreaElement).disabled).toBe(true)
      }
      expect(raw.value).toBe(dirtyRaw)
      expect(toggle.checked).toBe(false)
      expect(mountEl.querySelector('[data-testid="dns-dirty-badge"]')).not.toBeNull()
      reloadBtn.click()
      await flush()
      expect(api.get).toHaveBeenCalledTimes(2)
    } finally {
      rejectReload(new Error('DNS read unavailable'))
      await flush()
    }
    expect(reloadBtn.disabled).toBe(false)
    expect(mountEl.querySelector('[data-testid="dns-error"]')?.textContent).toContain('DNS read unavailable')
    expect(raw.value).toBe(dirtyRaw)
    expect(toggle.checked).toBe(false)
    expect(mountEl.querySelector('[data-testid="dns-dirty-badge"]')).not.toBeNull()
    expect(currentSettings).toEqual(saved)
    expect(api.post).toHaveBeenCalledTimes(validationCalls)
    expect(api.put).not.toHaveBeenCalled()
  })

  it('provides a named DNS region, tab semantics, and an accessible raw editor', async () => {
    mount()
    await flush()

    const toolbar = mountEl.querySelector('[data-testid="page-toolbar"]')
    expect(toolbar).not.toBeNull()
    const region = mountEl.querySelector('section[data-testid="dns-view"]')
    expect(region?.getAttribute('aria-label')).toBe('DNS 配置')
    expect(region?.contains(toolbar)).toBe(true)

    // Tab semantics
    const visualTab = mountEl.querySelector('[data-testid="dns-visual-tab"]') as HTMLButtonElement
    const rawTab = mountEl.querySelector('[data-testid="dns-raw-tab"]') as HTMLButtonElement
    expect(visualTab.getAttribute('role')).toBe('tab')
    expect(visualTab.getAttribute('aria-selected')).toBe('true')
    expect(rawTab.getAttribute('role')).toBe('tab')
    expect(rawTab.getAttribute('aria-selected')).toBe('false')

    // Switch to raw tab
    rawTab.click()
    await flush()
    expect(visualTab.getAttribute('aria-selected')).toBe('false')
    expect(rawTab.getAttribute('aria-selected')).toBe('true')

    const rawEditor = mountEl.querySelector('[data-testid="dns-raw-editor"]') as HTMLTextAreaElement
    expect(rawEditor.id).toBe('dns-raw-editor')
    expect(mountEl.querySelector(`label[for="${rawEditor.id}"]`)?.textContent).toBe('DNS 配置（YAML）')
    expect(rawEditor.closest('[role="tabpanel"]')?.getAttribute('aria-labelledby')).toBe(rawTab.id)
    expect(rawEditor.disabled).toBe(false)
  })
})
