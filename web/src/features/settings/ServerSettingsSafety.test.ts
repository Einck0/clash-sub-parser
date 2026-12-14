// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { api, ApiError } from '../../api/client'
import { setLocale } from '../../locales'
import { toastStore } from '../../ui/toast'
import PublicBaseUrlSettings from './PublicBaseUrlSettings.vue'
import ProbeTimeoutSettings from './ProbeTimeoutSettings.vue'
import ProbeScheduleSettings from './ProbeScheduleSettings.vue'
import SubscriptionFetchSettings from './SubscriptionFetchSettings.vue'
import GlobalNodeFilterSettings from './GlobalNodeFilterSettings.vue'
import AuthSecuritySettings from './AuthSecuritySettings.vue'
import { useAuthSettings } from './useAuthSettings'

const flush = async () => { await nextTick(); await Promise.resolve(); await nextTick(); await Promise.resolve(); await nextTick() }
const cycleDefaults = { baseline: 86400, geo: 86400, streaming: 86400, ai: 86400, speed: 86400, ip_risk: 86400 }
const schedule = { enabled: false, kind_intervals_seconds: cycleDefaults, kinds: ['baseline'], generation: 1, next_due_at: null, updated_at: 'now' }
const fetchSettings = {
  user_agent: 'clash-verge/v2.5.6',
  mode: 'environment', effective_mode: 'direct', effective_source: 'environment',
  configured_proxy_endpoint: '', effective_proxy_endpoint: '', credentials_present: false,
  effective_credentials_present: false,
}
const cases = [
  {
    name: 'public URL', component: PublicBaseUrlSettings, endpoint: '/api/v1/settings/public-base-url',
    input: 'settings-public-base-url-input', save: 'settings-save-public-base-url-btn', draft: 'https://draft.example.test',
    initial: { public_base_url: '' }, canonical: { public_base_url: 'https://canonical.example.test' }, expected: 'https://canonical.example.test',
  },
  {
    name: 'probe timeout', component: ProbeTimeoutSettings, endpoint: '/api/v1/settings/probe-timeout',
    input: 'probe-timeout-input', save: 'save-probe-timeout-btn', draft: '9',
    initial: { probe_timeout_seconds: 5 }, canonical: { probe_timeout_seconds: 10 }, expected: '10',
  },
  {
    name: 'probe schedule', component: ProbeScheduleSettings, endpoint: '/api/v1/probes/schedule',
    input: 'probe-cycle-baseline', save: 'save-probe-schedule-btn', draft: '7200',
    initial: schedule, canonical: { ...schedule, kind_intervals_seconds: { ...cycleDefaults, baseline: 14400 } }, expected: '14400',
  },
  {
    name: 'subscription fetch', component: SubscriptionFetchSettings, endpoint: '/api/v1/settings/subscription-fetch',
    input: 'fetch-proxy-url', save: 'fetch-save', draft: 'http://fixture:replacement@proxy.example:7890',
    initial: fetchSettings, canonical: fetchSettings, expected: '',
  },
  {
    name: 'global filter', component: GlobalNodeFilterSettings, endpoint: '/api/v1/policies/global-node-filter',
    input: 'global-empty-pass', save: 'filter-save', draft: false,
    initial: { spec: { conditions: [] }, empty_fallback_pass: true, updated_at: 'now' },
    canonical: { spec: { conditions: [] }, empty_fallback_pass: true, updated_at: 'later' }, expected: true,
  },
]

describe('server settings persistence boundary', () => {
  let root: HTMLDivElement
  let app: ReturnType<typeof createApp> | null = null
  const find = (id: string) => root.querySelector(`[data-testid="${id}"]`)
  const unsaved = () => {
    const event = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(event)
    return event.defaultPrevented
  }

  beforeEach(() => {
    vi.restoreAllMocks()
    toastStore.clear()
    setLocale('zh-CN')
    root = document.createElement('div')
    document.body.append(root)
  })
  afterEach(() => {
    app?.unmount()
    app = null
    root.remove()
    toastStore.clear()
    vi.restoreAllMocks()
  })

  it.each(cases)('$name hides unconfirmed defaults, retains failed drafts and accepts only canonical server state', async fixture => {
    let failRead = true
    let readValue: unknown = fixture.initial
    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path !== fixture.endpoint) return { items: [], total: 0 }
      if (failRead) throw new Error('Read unavailable')
      return structuredClone(readValue)
    })
    const put = vi.spyOn(api, 'put')
    app = createApp({ render: () => h(fixture.component) })
    app.mount(root)
    await flush()
    expect(find(fixture.input)).toBeNull()
    expect(root.textContent).toContain('Read unavailable')
    expect(put).not.toHaveBeenCalled()

    failRead = false
    const retry = root.querySelector('[role="alert"] button') ?? find('filter-refresh')
    ;(retry as HTMLButtonElement).click()
    await flush()
    const input = find(fixture.input) as HTMLInputElement
    expect(input).not.toBeNull()
    if (input.type === 'checkbox') input.click()
    else {
      input.value = String(fixture.draft)
      input.dispatchEvent(new Event('input', { bubbles: true }))
    }
    await nextTick()
    expect(unsaved()).toBe(true)

    put.mockRejectedValueOnce(new Error('Write rejected'))
    ;(find(fixture.save) as HTMLButtonElement).click()
    await flush()
    expect(root.textContent).toContain('Write rejected')
    expect(input.type === 'checkbox' ? input.checked : input.value).toBe(fixture.draft)
    expect(unsaved()).toBe(true)

    put.mockResolvedValueOnce({})
    ;(find(fixture.save) as HTMLButtonElement).click()
    await flush()
    expect(root.textContent).toContain('无法确认')
    expect(input.type === 'checkbox' ? input.checked : input.value).toBe(fixture.draft)
    expect(unsaved()).toBe(true)
    expect(toastStore.items.value.some(item => item.tone === 'success')).toBe(false)
    const writeCount = put.mock.calls.length
    ;(find(fixture.save) as HTMLButtonElement).click()
    await flush()
    expect(put).toHaveBeenCalledTimes(writeCount)

    readValue = fixture.canonical
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    ;((root.querySelector('[role="alert"] button') ?? find('filter-refresh')) as HTMLButtonElement).click()
    await flush()
    expect(input.type === 'checkbox' ? input.checked : input.value).toBe(fixture.expected)
    expect(unsaved()).toBe(false)

    // A fresh edit can now be persisted using the confirmed server baseline.
    if (input.type === 'checkbox') input.click()
    else {
      input.value = String(fixture.draft)
      input.dispatchEvent(new Event('input', { bubbles: true }))
    }
    await nextTick()
    put.mockResolvedValueOnce(structuredClone(fixture.canonical))
    ;(find(fixture.save) as HTMLButtonElement).click()
    await flush()
    expect(input.type === 'checkbox' ? input.checked : input.value).toBe(fixture.expected)
    expect(unsaved()).toBe(false)
  })

  it.each([
    { name: 'one-day defaults', intervals: cycleDefaults },
    { name: 'saved independent periods', intervals: { baseline: 7200, geo: 7200, streaming: 7200, ai: 7200, speed: 72000, ip_risk: 72000 } },
  ])('preserves all $name and saves only the edited schedule', async ({ intervals }) => {
    const initial = { ...schedule, enabled: true, kind_intervals_seconds: { ...intervals }, kinds: ['baseline', 'geo', 'ip_risk'] }
    vi.spyOn(api, 'get').mockResolvedValue(initial)
    const expected = { enabled: true, kinds: [...initial.kinds], kind_intervals_seconds: { ...intervals, geo: 14400 } }
    const put = vi.spyOn(api, 'put').mockResolvedValue({ ...initial, ...expected, generation: 2 })
    app = createApp({ render: () => h(ProbeScheduleSettings) }); app.mount(root); await flush()
    for (const [kind, seconds] of Object.entries(intervals)) {
      expect((find(`probe-cycle-${kind}`) as HTMLInputElement).value).toBe(String(seconds))
    }
    expect(put).not.toHaveBeenCalled()
    const geo = find('probe-cycle-geo') as HTMLInputElement
    geo.value = '14400'; geo.dispatchEvent(new Event('input', { bubbles: true })); await nextTick()
    ;(find('save-probe-schedule-btn') as HTMLButtonElement).click(); await flush()
    expect(put).toHaveBeenCalledTimes(1)
    expect(put).toHaveBeenCalledWith('/api/v1/probes/schedule', expected)
    for (const [kind, seconds] of Object.entries(expected.kind_intervals_seconds)) {
      expect((find(`probe-cycle-${kind}`) as HTMLInputElement).value).toBe(String(seconds))
    }
    expect(unsaved()).toBe(false)
  })

  it('retains a rejected public URL draft, saves a corrected URL, and reloads the canonical value', async () => {
    let persisted = 'https://initial.example.test'
    const get = vi.spyOn(api, 'get').mockImplementation(async () => ({ public_base_url: persisted }))
    const put = vi.spyOn(api, 'put')
      .mockRejectedValueOnce(new ApiError(422, 'validation_error', 'Public URL must use http or https'))
      .mockImplementationOnce(async (_path, value) => {
        persisted = (value as { public_base_url: string }).public_base_url
        return { public_base_url: persisted }
      })
    app = createApp({ render: () => h(PublicBaseUrlSettings) }); app.mount(root); await flush()
    const input = find('settings-public-base-url-input') as HTMLInputElement
    input.focus()
    expect(document.activeElement).toBe(input)
    input.value = 'ftp://invalid.example.test'
    input.dispatchEvent(new Event('input', { bubbles: true })); await nextTick()
    ;(find('settings-save-public-base-url-btn') as HTMLButtonElement).click(); await flush()
    expect(root.querySelector('[role="alert"]')?.textContent).toContain('Public URL must use http or https')
    expect(input.value).toBe('ftp://invalid.example.test')
    expect(unsaved()).toBe(true)
    expect(persisted).toBe('https://initial.example.test')
    expect(toastStore.items.value.some(item => item.tone === 'success')).toBe(false)
    expect(put).toHaveBeenCalledTimes(1)

    input.value = '  https://corrected.example.test/path  '
    input.dispatchEvent(new Event('input', { bubbles: true })); await nextTick()
    ;(find('settings-save-public-base-url-btn') as HTMLButtonElement).click(); await flush()
    expect(put).toHaveBeenLastCalledWith('/api/v1/settings/public-base-url', { public_base_url: 'https://corrected.example.test/path' })
    expect(input.value).toBe('https://corrected.example.test/path')
    expect(unsaved()).toBe(false)
    expect(toastStore.items.value.some(item => item.tone === 'success')).toBe(true)
    app.unmount()
    app = createApp({ render: () => h(PublicBaseUrlSettings) }); app.mount(root); await flush()
    expect((find('settings-public-base-url-input') as HTMLInputElement).value).toBe(persisted)
    expect(get).toHaveBeenCalledTimes(2)
    expect(put).toHaveBeenCalledTimes(2)
  })

  it('keeps authentication recovery enabled after a failed read and blocks writes until confirmed', async () => {
    const confirmed = {
      admin_auth_enabled: true, export_auth_enabled: true, token_configured: true,
      admin_mode: 'protected' as const, export_mode: 'protected' as const,
    }
    const get = vi.spyOn(api, 'get').mockRejectedValueOnce(new Error('Auth read unavailable')).mockResolvedValue(confirmed)
    const put = vi.spyOn(api, 'put').mockResolvedValueOnce({})
    const auth = useAuthSettings()
    app = createApp({ render: () => h(AuthSecuritySettings, { auth }) })
    app.mount(root)
    await auth.probeAuthMode()
    await flush()
    const retry = root.querySelector('[role="alert"] button') as HTMLButtonElement
    expect(retry.disabled).toBe(false)
    retry.click()
    await flush()
    expect(get).toHaveBeenCalledTimes(2)
    expect(auth.authMode.value).toBe('token')

    auth.exportEnabled.value = false
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    await auth.saveSwitches()
    await flush()
    expect(auth.settingsError.value).toContain('无法确认')
    expect(auth.isDirty.value).toBe(true)
    await auth.saveSwitches()
    expect(put).toHaveBeenCalledTimes(1)
    expect((root.querySelector('[role="alert"] button') as HTMLButtonElement).disabled).toBe(false)
    await auth.probeAuthMode()
    expect(auth.isDirty.value).toBe(false)
  })
})
