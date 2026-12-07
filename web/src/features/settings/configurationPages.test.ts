// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, defineComponent, h, nextTick, type App } from 'vue'
import { createRouter, createMemoryHistory, RouterView } from 'vue-router'
import { VueQueryPlugin } from '@tanstack/vue-query'
import { createSession } from '../auth/session'
import { createQueryClient } from '../../shared/query/client'
import { servicesKey } from '../../shared/services'
import { createAppI18n } from '../../shared/i18n'
import { zh as baseZh, en as baseEn } from '../../shared/i18n/messages'
import { createAppearance, appearanceKey } from '../../shared/ui/appearance'
import { zh as dnsZh, en as dnsEn } from '../dns/messages'
import { zh as chainZh, en as chainEn } from '../chains/messages'
import { zh as settingsZh, en as settingsEn } from './messages'
import { zh as groupZh, en as groupEn } from '../groups/messages'
import SettingsPage from './SettingsPage.vue'
import DnsPage from '../dns/DnsPage.vue'
import ChainsPage from '../chains/ChainsPage.vue'
import { KINDS } from './models'
const response = (data: unknown) => new Response(JSON.stringify({ data }))
const flush = async () => { for (let i = 0; i < 8; i++) { await new Promise(resolve => setTimeout(resolve, 0)); await nextTick() } }
let app: App | undefined, host: HTMLElement | undefined, dispose: (() => void) | undefined
async function mount(path: string, filterReply?: () => Response) {
  sessionStorage.clear(); localStorage.clear()
  const fetcher = vi.fn<typeof fetch>().mockImplementation(async url => {
    switch (String(url)) {
      case '/api/v1/auth/status': return response({ mode: 'open', authenticated: true, subject: 'synthetic-admin' })
      case '/api/v1/settings/auth': return response({ admin_auth_enabled: true, export_auth_enabled: true, token_configured: false, admin_mode: 'open', export_mode: 'protected' })
      case '/api/v1/settings/public-base-url': return response({ public_base_url: 'https://synthetic.example' })
      case '/api/v1/settings/subscription-fetch': return response({ mode: 'environment', effective_mode: 'direct', effective_source: 'environment', configured_proxy_endpoint: '', effective_proxy_endpoint: '', credentials_present: false, effective_credentials_present: false })
      case '/api/v1/probes/schedule': return response({ enabled: false, kinds: ['baseline'], kind_intervals_seconds: Object.fromEntries(KINDS.map(k => [k, 3600])), generation: 1, updated_at: '', next_due_at: null })
      case '/api/v1/settings/probe-timeout': return response({ probe_timeout_seconds: 5 })
      case '/api/v1/policies/global-node-filter': return filterReply?.() ?? response({ spec: { conditions: [{ field: 'display_name', op: 'contains', value: 'Synthetic' }] }, empty_fallback_pass: true })
      case '/api/v1/settings/dns': return response({ enabled: true, raw_yaml: 'enable: true\nnameserver: [1.1.1.1]\n', config: { enable: true, nameserver: ['1.1.1.1'] }, revision: 1, source: 'saved', updated_at: null, probe: { state: 'pending', source: 'saved', settings_revision: 1, generation: null, node_source: 'nameserver', bootstrap_source: 'auto', active_fields: ['nameserver'], export_only_fields: [], diagnostics: [], target_resolution: 'remote_except_l3' } })
      case '/api/v1/proxy-chains': return response({ version: 'v1', bindings: [{ id: 'synthetic-binding', target_type: 'subscription', target_id: 'synthetic-source', dialer_type: 'node', dialer_id: 'synthetic-node', enabled: true, sort_order: 1, note: 'Saved synthetic', revision: 1 }] })
      case '/api/v1/proxy-chains/options': return response({ nodes: [], groups: [], subscriptions: [] })
      case '/api/v1/proxy-chains/effects': return response({ version: 'v1', effects: [], nodes: [] })
      default: throw new Error(`Unexpected synthetic endpoint ${url}`)
    }
  })
  const session = createSession(fetcher); await session.probe()
  const queryClient = createQueryClient(), appearance = createAppearance()
  const i18n = createAppI18n('en-US', { zh: { ...baseZh, dnsDesk: dnsZh, chainDesk: chainZh, settingsDesk: settingsZh, groupDesk: groupZh }, en: { ...baseEn, dnsDesk: dnsEn, chainDesk: chainEn, settingsDesk: settingsEn, groupDesk: groupEn } })
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/settings/:section?', component: SettingsPage, meta: { titleKey: 'nav.settings' } }, { path: '/dns', component: DnsPage, meta: { titleKey: 'nav.dns' } }, { path: '/chains', component: ChainsPage, meta: { titleKey: 'nav.chains' } }, { path: '/away', component: defineComponent({ render: () => h('p', 'Away') }) }] })
  await router.push(path); await router.isReady()
  app = createApp(defineComponent({ render: () => h(RouterView) })); app.use(router); app.use(i18n); app.use(VueQueryPlugin, { queryClient }); app.provide(servicesKey, { api: session.api, session, queryClient }); app.provide(appearanceKey, appearance)
  host = document.createElement('div'); document.body.append(host); app.mount(host)
  dispose = () => { session.dispose(); queryClient.clear(); appearance.dispose() }
  await flush(); return { router, i18n, session, fetcher, appearance }
}
function button(text: string) { const el = [...host!.querySelectorAll('button')].find(b => b.textContent?.trim() === text); if (!el) throw new Error(`Missing button: ${text}`); return el }
function edit(input: HTMLInputElement | HTMLTextAreaElement, value: string) { input.value = value; input.dispatchEvent(new Event('input', { bubbles: true })) }
afterEach(() => { app?.unmount(); dispose?.(); host?.remove(); vi.restoreAllMocks(); app = undefined; dispose = undefined; host = undefined })
describe('configuration page consumers', () => {
  it('keeps independent input and focus across locale/theme/navigation/resize, and cancels navigation without discarding', async () => {
    const { router, i18n, appearance } = await mount('/settings/connection')
    const input = host!.querySelector<HTMLInputElement>('input[type="url"]')!; edit(input, 'https://unsaved.synthetic.example'); input.focus(); await nextTick()
    i18n.global.locale.value = 'zh-CN'; appearance.setTheme('dark'); appearance.setNavigation('compact'); window.dispatchEvent(new Event('resize')); await nextTick()
    expect(host!.querySelector('input[type="url"]')).toBe(input); expect(input.value).toBe('https://unsaved.synthetic.example'); expect(document.activeElement).toBe(input)
    vi.spyOn(window, 'confirm').mockReturnValue(false); await router.push('/away'); expect(router.currentRoute.value.path).toBe('/settings/connection'); expect(input.value).toBe('https://unsaved.synthetic.example')
  })
  it('uses the shared navigation preference control without server writes or remounting drafts', async () => {
    const { router, appearance, fetcher } = await mount('/settings/connection')
    const input = host!.querySelector<HTMLInputElement>('input[type="url"]')!; edit(input, 'https://retained.synthetic.example'); await nextTick()
    vi.spyOn(window, 'confirm').mockReturnValue(true); await router.push('/settings/appearance'); await nextTick()
    const navigation = host!.querySelector<HTMLSelectElement>('[data-testid="navigation-preference"]')!
    expect(navigation.value).toBe('expanded'); navigation.value = 'compact'; navigation.dispatchEvent(new Event('change', { bubbles: true })); await nextTick()
    expect(appearance.navigation.value).toBe('compact'); expect(localStorage.getItem('csp.navigation')).toBe('compact')
    appearance.setNavigation('expanded'); await nextTick(); expect(navigation.value).toBe('expanded')
    await router.push('/settings/connection'); await nextTick()
    expect(host!.querySelector('input[type="url"]')).toBe(input); expect(input.value).toBe('https://retained.synthetic.example')
    expect(fetcher.mock.calls.every(([, init]) => init?.method === 'GET')).toBe(true)
  })
  it.each([false, true])('recovers the actual filter page from a read failure to editable null conditions with fallback %s', async fallback => {
    let failRead = true
    const { fetcher } = await mount('/settings/filter', () => failRead
      ? new Response(JSON.stringify({ error: { code: 'test_failure' } }), { status: 503 })
      : response({ spec: { conditions: null }, empty_fallback_pass: fallback }))
    const section = [...host!.querySelectorAll<HTMLElement>('.setting-section')].find(item => item.querySelector('h2')?.textContent === 'Global node filter')!
    expect(section.querySelector('.filter-editor')).toBeNull()
    expect(section.querySelector('[role="alert"]')).not.toBeNull()
    const save = [...section.querySelectorAll('button')].find(item => item.textContent?.trim() === 'Save this setting')!
    expect(save.disabled).toBe(true)
    failRead = false
    const reload = [...section.querySelectorAll('button')].find(item => item.textContent?.trim() === 'Reload')!
    reload.click(); await flush()
    expect(section.querySelector('[role="alert"]')).toBeNull()
    expect(section.querySelector('.filter-editor')).not.toBeNull()
    expect(section.querySelectorAll('.condition')).toHaveLength(0)
    expect(section.querySelector<HTMLInputElement>('input[type="checkbox"]')!.checked).toBe(fallback)
    expect(save.disabled).toBe(false)
    const add = section.querySelector<HTMLButtonElement>('.filter-editor > button')!
    expect(add.disabled).toBe(false); add.click(); await nextTick()
    expect(section.querySelectorAll('.condition')).toHaveLength(1)
    expect(fetcher.mock.calls.every(([, init]) => init?.method === 'GET')).toBe(true)
  })
  it('keeps an invalid structured filter row across settings section changes', async () => {
    const { router } = await mount('/settings/filter')
    const input = host!.querySelector<HTMLInputElement>('.filter-editor input')!; edit(input, ''); await nextTick()
    expect(input.getAttribute('aria-invalid')).toBe('true')
    vi.spyOn(window, 'confirm').mockReturnValue(true); await router.push('/settings/appearance'); await router.push('/settings/filter'); await nextTick()
    expect(host!.querySelector('.filter-editor input')).toBe(input); expect(input.value).toBe(''); expect(input.getAttribute('aria-invalid')).toBe('true')
  })
  it('retains invalid raw DNS input when visual switch or reload is cancelled', async () => {
    await mount('/dns'); button('Full YAML').click(); await nextTick()
    const raw = host!.querySelector<HTMLTextAreaElement>('textarea[rows="24"]')!; edit(raw, 'nameserver: ['); await nextTick(); button('Visual editor').click(); await nextTick()
    expect(raw.value).toBe('nameserver: ['); expect(host!.textContent).toContain('Invalid YAML')
    vi.spyOn(window, 'confirm').mockReturnValue(false); button('Reload').click(); await flush(); expect(raw.value).toBe('nameserver: [')
  })
  it('offers disabling a missing chain reference without fabricating new candidates', async () => {
    await mount('/chains'); button('Edit').click(); await nextTick()
    const editor = host!.querySelector('.chain-editor')!, toggle = editor.querySelector<HTMLInputElement>('input[type="checkbox"]')!
    expect(editor.textContent).toContain('Reference missing'); expect(toggle.disabled).toBe(false); expect(toggle.checked).toBe(true)
    toggle.checked = false; toggle.dispatchEvent(new Event('change', { bubbles: true })); await nextTick(); expect(toggle.checked).toBe(false)
  })
})
