// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { api } from '@/api/client'
import { session } from '@/features/auth/session'

vi.mock('vue-router', () => ({
  useRoute: () => ({ params: { id: 'probe-timeout' }, query: { section: 'probe' } }),
  useRouter: () => ({ push: vi.fn() }),
  RouterLink: {
    props: ['to'],
    template: '<a><slot /></a>',
  },
}))

import SettingsView from './SettingsView.vue'
import ServerSection from './ServerSection.vue'

const flush = async () => {
  for (let i = 0; i < 12; i++) {
    await Promise.resolve()
    await nextTick()
  }
}

const endpoint = '/api/v1/settings/probe-timeout'

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}

describe('SettingsView probe-timeout route', () => {
  let root: HTMLDivElement
  let app: ReturnType<typeof createApp>
  let priorSession: typeof session

  const find = <T extends HTMLElement>(selector: string) =>
    root.querySelector(selector) as T

  beforeEach(() => {
    vi.restoreAllMocks()
    priorSession = { ...session }
    root = document.createElement('div')
    document.body.append(root)
    app = createApp({ render: () => h(SettingsView) })
  })

  afterEach(() => {
    app.unmount()
    root.remove()
    Object.assign(session, priorSession)
    vi.restoreAllMocks()
  })

  it('loads the server value, PUTs only the timeout field, re-reads on success, and never publishes', async () => {
    const get = vi.spyOn(api, 'get')
    let readCount = 0
    get.mockImplementation(async (path: string) => {
      if (path === endpoint) {
        readCount += 1
        return { probe_timeout_seconds: readCount === 1 ? 10 : 12 }
      }
      return {}
    })
    const put = vi.spyOn(api, 'put').mockResolvedValue({ probe_timeout_seconds: 12 })
    const post = vi.spyOn(api, 'post')

    app.mount(root)
    await flush()

    const probeGetCalls = () => get.mock.calls.filter(([path]) => path === endpoint)
    expect(probeGetCalls()).toHaveLength(1)
    const input = find<HTMLInputElement>('input[type="number"]')
    expect(input.value).toBe('10')
    input.value = '12'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()

    const form = find<HTMLFormElement>('form')
    expect(form.querySelector('button[type="submit"]')).not.toBeNull()
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await flush()

    expect(put).toHaveBeenCalledTimes(1)
    expect(put).toHaveBeenCalledWith(endpoint, { probe_timeout_seconds: 12 }, { signal: expect.any(AbortSignal) })
    expect(probeGetCalls()).toHaveLength(2)
    expect(find<HTMLInputElement>('input[type="number"]').value).toBe('12')
    expect(post).not.toHaveBeenCalled()
  })

  it('does not repeat a successful PUT when the readback GET fails; retry performs only GET', async () => {
    const get = vi.spyOn(api, 'get')
    let probeReads = 0
    get.mockImplementation(async (path: string) => {
      if (path !== endpoint) return {}
      probeReads += 1
      if (probeReads === 2) throw new Error('readback unavailable')
      return { probe_timeout_seconds: probeReads === 1 ? 10 : 14 }
    })
    const put = vi.spyOn(api, 'put').mockResolvedValue({ probe_timeout_seconds: 12 })
    const post = vi.spyOn(api, 'post')

    app.mount(root)
    await flush()

    const probeGetCalls = () => get.mock.calls.filter(([path]) => path === endpoint)
    expect(probeGetCalls()).toHaveLength(1)
    const input = find<HTMLInputElement>('input[type="number"]')
    expect(input.value).toBe('10')
    input.value = '12'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()

    find<HTMLButtonElement>('form button[type="submit"]').click()
    await flush()

    expect(put).toHaveBeenCalledTimes(1)
    expect(put).toHaveBeenCalledWith(endpoint, { probe_timeout_seconds: 12 }, { signal: expect.any(AbortSignal) })
    expect(probeGetCalls()).toHaveLength(2)

    const retry = find<HTMLButtonElement>('.notice button, .probe-timeout-error button')
    expect(retry).not.toBeNull()
    retry.click()
    await flush()

    expect(probeGetCalls()).toHaveLength(3)
    expect(put).toHaveBeenCalledTimes(1)
    expect(find<HTMLInputElement>('input[type="number"]').value).toBe('14')
    expect(post).not.toHaveBeenCalled()
  })

  it('retains the edited draft after a rejected PUT', async () => {
    const get = vi.spyOn(api, 'get').mockImplementation(async (path: string) =>
      path === endpoint ? { probe_timeout_seconds: 10 } : {})
    const put = vi.spyOn(api, 'put').mockRejectedValueOnce(new Error('save rejected'))
    const post = vi.spyOn(api, 'post')

    app.mount(root)
    await flush()

    const input = find<HTMLInputElement>('input[type="number"]')
    expect(input.value).toBe('10')
    input.value = '17'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    find<HTMLButtonElement>('form button[type="submit"]').click()
    await flush()

    expect(put).toHaveBeenCalledTimes(1)
    expect(put).toHaveBeenCalledWith(endpoint, { probe_timeout_seconds: 17 }, { signal: expect.any(AbortSignal) })
    expect(find<HTMLInputElement>('input[type="number"]').value).toBe('17')
    expect(get.mock.calls.filter(([path]) => path === endpoint)).toHaveLength(1)
    expect(post).not.toHaveBeenCalled()
  })

  it.each([
    ['success', false],
    ['failure', true],
  ] as const)('ignores a late %s from the initial GET after the session generation changes', async (_kind, fails) => {
    const pending = deferred<{ probe_timeout_seconds: number }>()
    const get = vi.spyOn(api, 'get')
      .mockImplementationOnce(async (path: string) => path === endpoint ? pending.promise : {})
      .mockResolvedValueOnce({ probe_timeout_seconds: 11 })

    app.mount(root)
    await nextTick()
    const signal = get.mock.calls[0]?.[1]?.signal as AbortSignal
    session.generation += 1
    expect(signal.aborted).toBe(true)

    if (fails) pending.reject(new Error('late initial read failed'))
    else pending.resolve({ probe_timeout_seconds: 10 })
    await flush()

    expect(root.querySelector('form')).toBeNull()
    expect(root.querySelector('[role="alert"]')).toBeNull()

    const retry = find<HTMLButtonElement>('.notice button')
    expect(retry).not.toBeNull()
    retry.click()
    await flush()
    expect(get.mock.calls.filter(([path]) => path === endpoint)).toHaveLength(2)
    expect(find<HTMLInputElement>('input[type="number"]').value).toBe('11')
  })

  it.each([
    ['success', false],
    ['failure', true],
  ] as const)('keeps the draft and does not read back after a late %s PUT', async (_kind, fails) => {
    const get = vi.spyOn(api, 'get')
      .mockResolvedValueOnce({ probe_timeout_seconds: 10 })
      .mockResolvedValueOnce({ probe_timeout_seconds: 19 })
    const pending = deferred<{ probe_timeout_seconds: number }>()
    const put = vi.spyOn(api, 'put').mockImplementation(() => pending.promise)

    app.mount(root)
    await flush()
    const input = find<HTMLInputElement>('input[type="number"]')
    input.value = '17'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    find<HTMLButtonElement>('form button[type="submit"]').click()
    await flush()

    const signal = put.mock.calls[0]?.[2]?.signal as AbortSignal
    session.generation += 1
    expect(signal.aborted).toBe(true)
    if (fails) pending.reject(new Error('late PUT failed'))
    else pending.resolve({ probe_timeout_seconds: 17 })
    await flush()

    expect(get).toHaveBeenCalledTimes(1)
    expect(put).toHaveBeenCalledTimes(1)
    expect(input.value).toBe('17')
    expect(root.querySelector('.notice.success')).toBeNull()

    const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true)
    const retry = find<HTMLButtonElement>('.notice button')
    retry.click()
    await flush()
    expect(confirm).toHaveBeenCalledTimes(1)
    expect(get).toHaveBeenCalledTimes(1)
    expect(input.value).toBe('17')
    expect(root.querySelector('.notice.success')).toBeNull()

    find<HTMLButtonElement>('.notice button').click()
    await flush()
    expect(confirm).toHaveBeenCalledTimes(2)
    expect(get).toHaveBeenCalledTimes(2)
    expect(put).toHaveBeenCalledTimes(1)
    expect(input.value).toBe('19')
  })

  it.each([
    ['success', false],
    ['failure', true],
  ] as const)('keeps a new GET busy while a late readback %s is settled', async (_kind, fails) => {
    const oldReadback = deferred<{ probe_timeout_seconds: number }>()
    const newReadback = deferred<{ probe_timeout_seconds: number }>()
    let reads = 0
    const get = vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path !== endpoint) return {}
      reads += 1
      if (reads === 1) return { probe_timeout_seconds: 10 }
      if (reads === 2) return oldReadback.promise
      return newReadback.promise
    })
    const put = vi.spyOn(api, 'put').mockResolvedValue({ probe_timeout_seconds: 12 })

    app.mount(root)
    await flush()
    const input = find<HTMLInputElement>('input[type="number"]')
    input.value = '12'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    find<HTMLButtonElement>('form button[type="submit"]').click()
    await flush()
    expect(get).toHaveBeenCalledTimes(2)

    const oldSignal = get.mock.calls[1]?.[1]?.signal as AbortSignal
    session.generation += 1
    expect(oldSignal.aborted).toBe(true)
    await flush()

    vi.spyOn(window, 'confirm').mockReturnValue(true)
    const retry = find<HTMLButtonElement>('.notice button')
    expect(retry).not.toBeNull()
    retry.click()
    await flush()
    expect(get).toHaveBeenCalledTimes(3)
    expect(put).toHaveBeenCalledTimes(1)
    const newSignal = get.mock.calls[2]?.[1]?.signal as AbortSignal
    expect(newSignal.aborted).toBe(false)
    expect(root.querySelector('p[role="status"]')).not.toBeNull()

    if (fails) oldReadback.reject(new Error('late readback failed'))
    else oldReadback.resolve({ probe_timeout_seconds: 19 })
    await flush()
    expect(newSignal.aborted).toBe(false)
    expect(input.value).toBe('12')
    expect(get).toHaveBeenCalledTimes(3)
    expect(root.querySelector('p[role="status"]')).not.toBeNull()
    expect(root.querySelector('.notice.success')).toBeNull()

    newReadback.resolve({ probe_timeout_seconds: 18 })
    await flush()
    expect(input.value).toBe('18')
  })

  it('does not run auth status after a stale auth PUT', async () => {
    const authSettings = {
      admin_auth_enabled: true, export_auth_enabled: true, token_configured: true,
      admin_mode: 'protected', export_mode: 'protected',
    }
    const get = vi.spyOn(api, 'get').mockResolvedValue(authSettings)
    const pending = deferred<typeof authSettings>()
    const put = vi.spyOn(api, 'put').mockImplementation(() => pending.promise)
    session.authenticated = true
    session.mode = 'protected'
    session.phase = 'ready'
    app = createApp({ render: () => h(ServerSection, { section: 'auth' }) })
    app.mount(root)
    await flush()

    find<HTMLInputElement>('input[type="checkbox"]').click()
    await flush()
    find<HTMLFormElement>('form').requestSubmit()
    await flush()
    document.querySelector<HTMLButtonElement>('[role="dialog"] button.danger')!.click()
    await flush()
    const signal = put.mock.calls[0]?.[2]?.signal as AbortSignal
    session.generation += 1
    expect(signal.aborted).toBe(true)
    pending.resolve(authSettings)
    await flush()

    expect(get.mock.calls.some(([path]) => path === '/api/v1/auth/status')).toBe(false)
  })

  it('uses real refreshSession for auth changes, clears secrets, keeps switches, and reloads only after re-login', async () => {
    const initial = {
      admin_auth_enabled: true, export_auth_enabled: true, token_configured: true,
      admin_mode: 'protected', export_mode: 'protected',
    }
    const saved = { ...initial, export_auth_enabled: false, export_mode: 'open' }
    let settingsReads = 0
    const get = vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/auth/status') return { mode: 'protected', authenticated: false }
      if (path === '/api/v1/settings/auth') return settingsReads++ === 0 ? initial : saved
      return {}
    })
    const put = vi.spyOn(api, 'put').mockResolvedValue(saved)
    session.authenticated = true
    session.mode = 'protected'
    session.phase = 'ready'
    app = createApp({ render: () => h(ServerSection, { section: 'auth' }) })
    app.mount(root)
    await flush()

    const switches = root.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')
    switches[1].click()
    const secretMode = root.querySelector<HTMLSelectElement>('select')!
    secretMode.value = 'replace'
    secretMode.dispatchEvent(new Event('change', { bubbles: true }))
    await flush()
    const secrets = root.querySelectorAll<HTMLInputElement>('input[type="password"]')
    secrets[0].value = 'new-token'
    secrets[0].dispatchEvent(new Event('input', { bubbles: true }))
    secrets[1].value = 'new-token'
    secrets[1].dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    find<HTMLFormElement>('form').requestSubmit()
    await flush()
    document.querySelector<HTMLButtonElement>('[role="dialog"] button.danger')!.click()
    await flush()

    expect(put).toHaveBeenCalledWith('/api/v1/settings/auth', {
      admin_auth_enabled: true, export_auth_enabled: false, token: 'new-token',
    }, { signal: expect.any(AbortSignal) })
    expect(get.mock.calls.filter(([path]) => path === '/api/v1/auth/status')).toHaveLength(1)
    expect(session.authenticated).toBe(false)
    expect(root.querySelectorAll<HTMLInputElement>('input[type="password"]')).toHaveLength(0)
    expect(root.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')[0]?.checked).toBe(true)
    expect(root.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')[1]?.checked).toBe(false)
    expect(secretMode.value).toBe('keep')

    session.authenticated = true
    session.phase = 'ready'
    find<HTMLButtonElement>('.notice button').click()
    await flush()
    expect(get.mock.calls.filter(([path]) => path === '/api/v1/settings/auth')).toHaveLength(2)
    expect(put).toHaveBeenCalledTimes(1)
    expect(root.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')[0]?.checked).toBe(true)
    expect(root.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')[1]?.checked).toBe(false)
    expect(root.textContent).toContain('开放')
  })
})
