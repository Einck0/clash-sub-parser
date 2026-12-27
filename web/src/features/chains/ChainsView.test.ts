// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter, RouterView, useRoute } from 'vue-router'
import { backToList } from '@/router'
import ChainsView from './ChainsView.vue'
import { api, ApiError } from '@/api/client'
import { locale } from '@/locale'
import type { Candidates, Config, Resolution, Saved } from './bindings'

vi.mock('@/router', () => ({ backToList: vi.fn(() => Promise.resolve()) }))

const chainId = 'binding-01'
const baseBinding: Saved = {
  id: chainId, revision: 4, target_type: 'node', target_id: 'exit-01',
  dialer_type: 'node', dialer_id: 'dialer-01', enabled: true, sort_order: 99, note: '出口备注',
}
const secondBinding: Saved = {
  id: 'binding-02', revision: 5, target_type: 'node_group', target_id: 'group-01',
  dialer_type: 'node', dialer_id: 'dialer-02', enabled: true, sort_order: 1, note: '上游备注',
}
const config: Config = { bindings: [baseBinding, secondBinding], version: 'config-v4' }
const options: Candidates = {
  nodes: [{ id: 'exit-01', name: '出口节点' }, { id: 'dialer-01', name: '前置节点' }, { id: 'dialer-02', name: '上游节点' }],
  groups: [{ id: 'group-01', name: '上游策略组' }], subscriptions: [],
}
const effects: Resolution = {
  version: config.version,
  effects: [
    { binding_id: chainId, target_count: 1, chain_count: 1, skip_count: 0, overridden_count: 0 },
    { binding_id: 'binding-02', target_count: 1, chain_count: 1, skip_count: 0, overridden_count: 0 },
  ],
  nodes: [
    { logical_id: 'exit-01', display_name: '出口节点', chain_binding_id: chainId, dialer_proxy: '前置节点' },
    { logical_id: 'dialer-01', display_name: '前置节点', chain_binding_id: 'binding-02', dialer_proxy: '上游节点' },
    { logical_id: 'dialer-02', display_name: '上游节点' },
  ],
}
function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}
async function settle() {
  for (let i = 0; i < 12; i++) { await Promise.resolve(); await nextTick() }
}
const apps: Array<ReturnType<typeof createApp>> = []
async function mount(path: string) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{
    path: '/chains', name: 'chains', component: ChainsView,
  }, {
    path: '/chains/:id', name: 'chains-detail', component: ChainsView,
  }, {
    path: '/chains/:id/:action', name: 'chains-action', component: ChainsView,
  }] })
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({ setup() {
    const route = useRoute()
    // The production route remounts on a deep path change; keep the harness from reusing stale editor state.
    return () => h(RouterView, { key: route.path })
  } })
  apps.push(app)
  app.use(router)
  await router.push(path)
  await router.isReady()
  app.mount(host)
  await settle()
  return { host, router }
}
function button(root: ParentNode, name: string) {
  const found = [...root.querySelectorAll<HTMLButtonElement>('button')].find(el => {
    const text = el.textContent?.trim() ?? ''
    return text === name || el.getAttribute('aria-label') === name || (name === '筛选' && /^筛选\s*\d*$/.test(text))
  })
  expect(found, `missing button: ${name}`).toBeTruthy()
  return found!
}
function field(root: ParentNode, label: string) {
  const parent = [...root.querySelectorAll('label')].find(el => el.textContent?.trim().startsWith(label))
  const found = parent?.querySelector<HTMLInputElement | HTMLSelectElement>('input,select')
  expect(found, `missing field: ${label}`).toBeTruthy()
  return found!
}
async function fill(root: ParentNode, label: string, value: string) {
  const control = field(root, label)
  control.value = value
  control.dispatchEvent(new Event(control instanceof HTMLSelectElement ? 'change' : 'input', { bubbles: true }))
  await settle()
  return control
}
async function submit(root: ParentNode) {
  const form = root.querySelector('form')
  expect(form).toBeTruthy()
  form!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
  await settle()
}
function bodyOf(call: readonly unknown[] | undefined) {
  return call?.[1] as Record<string, unknown> | undefined
}
function routeCalls() {
  return vi.mocked(api.get).mockImplementation(async (path, _options) => {
    if (path === '/api/v1/proxy-chains') return config as never
    if (path === '/api/v1/proxy-chains/options') return options as never
    if (path === '/api/v1/proxy-chains/effects') return effects as never
    throw new Error(`unexpected GET ${path}`)
  })
}
beforeEach(() => {
  locale.value = 'zh-CN'
  vi.spyOn(api, 'get').mockRejectedValue(new Error('unexpected GET'))
  vi.spyOn(api, 'post').mockRejectedValue(new Error('unexpected POST'))
  vi.spyOn(api, 'put').mockRejectedValue(new Error('unexpected PUT'))
  vi.spyOn(api, 'delete').mockRejectedValue(new Error('unexpected DELETE'))
})
afterEach(() => {
  for (const app of apps.splice(0)) app.unmount()
  vi.clearAllTimers()
  vi.clearAllMocks()
  vi.useRealTimers()
  vi.restoreAllMocks()
  document.body.replaceChildren()
})

describe('proxy-chain list and detail', () => {
  it('reads config, options and effects together and follows binding_id/dialer_id in reverse path order', async () => {
    const get = routeCalls()
    const { host, router } = await mount('/chains')
    expect(get.mock.calls.map(call => call[0])).toEqual(expect.arrayContaining([
      '/api/v1/proxy-chains', '/api/v1/proxy-chains/options', '/api/v1/proxy-chains/effects',
    ]))
    expect(host.querySelectorAll('[data-anchor]').length).toBe(2)
    expect(host.querySelectorAll('ol')).toHaveLength(0)
    await router.push(`/chains/${chainId}`)
    await settle()
    expect(host.textContent).toContain('出口节点')
    const paths = [...host.querySelectorAll('ol li')].map(el => el.textContent?.trim())
    expect(paths).toEqual(['客户端', '上游节点 · ialer-02', '前置节点 · ialer-01', '出口节点 · exit-01'])
  })

  it('reads options and effects on a real detail route and remounts when the deep id changes', async () => {
    const get = routeCalls()
    const { host, router } = await mount(`/chains/${chainId}`)
    expect(get.mock.calls.map(call => call[0])).toEqual(expect.arrayContaining(['/api/v1/proxy-chains/options', '/api/v1/proxy-chains/effects']))
    expect(host.textContent).toContain('出口节点')
    const before = get.mock.calls.length
    await router.push('/chains/missing-binding')
    await settle()
    expect(get.mock.calls.length).toBeGreaterThan(before)
    expect(router.currentRoute.value.path).toBe('/chains/missing-binding')
    expect(host.textContent).toContain('此绑定不存在')
  })

  it('uses stable references for multi-select filters and does not refetch when filtering local rows', async () => {
    const get = routeCalls()
    const { host, router } = await mount('/chains')
    const before = get.mock.calls.length
    button(host, '筛选').click()
    await settle()
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!
    const targetTypes = [...dialog.querySelectorAll<HTMLButtonElement>('button')].find(el => el.textContent?.startsWith('目标类型'))!
    targetTypes.click()
    await settle()
    const picker = [...document.querySelectorAll<HTMLElement>('[role="dialog"]')].at(-1)!
    const nodeOption = [...picker.querySelectorAll('label')].find(el => el.textContent?.trim() === '节点')!
    nodeOption.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click()
    button(picker, '完成').click()
    await vi.waitFor(() => expect(router.currentRoute.value.query.target_type).toEqual(['node']))
    expect(get).toHaveBeenCalledTimes(before)
    expect(host.querySelectorAll('[data-anchor="binding-01"]')).toHaveLength(1)
    expect(host.querySelectorAll('[data-anchor="binding-02"]')).toHaveLength(0)
  })

  it('sends both config version and expected revision for toggle and confirmed deletion', async () => {
    routeCalls()
    const put = vi.mocked(api.put).mockResolvedValue({ binding: { ...baseBinding, enabled: false }, version: config.version })
    const del = vi.mocked(api.delete).mockResolvedValue({ version: 'config-v5' })
    const { host } = await mount(`/chains/${chainId}`)
    button(host, '停用').click()
    await settle()
    expect(put).toHaveBeenCalledTimes(1)
    expect(bodyOf(put.mock.calls[0])).toEqual(expect.objectContaining({ config_version: 'config-v4', expected_revision: 4, binding: expect.objectContaining({ enabled: false }) }))
    expect(put.mock.calls[0]?.[2]).toEqual({ signal: expect.any(AbortSignal) })
    button(host, '删除').click()
    await settle()
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!
    expect(dialog.textContent).toContain('删除绑定')
    button(dialog, '确认删除').click()
    await settle()
    expect(del).toHaveBeenCalledWith('/api/v1/proxy-chains/binding-01', expect.objectContaining({ body: { config_version: 'config-v4', expected_revision: 4 }, signal: expect.anything() }))
    expect(backToList).toHaveBeenCalled()
  })
})

describe('disabled subscription references', () => {
  const disabledSubscriptionOptions: Candidates = {
    nodes: options.nodes,
    groups: options.groups,
    subscriptions: [{ id: 'subscription-disabled', name: '禁用来源' }],
  }
  const disabledSubscriptionBinding: Saved = {
    ...baseBinding, target_type: 'subscription', target_id: 'subscription-disabled',
  }

  function mockDisabledSubscription(enabled: boolean) {
    const binding = { ...disabledSubscriptionBinding, enabled }
    const bindingConfig: Config = { bindings: [binding], version: 'subscription-config-v1' }
    const get = vi.mocked(api.get).mockImplementation(async (path, request) => {
      if (path === '/api/v1/proxy-chains') return bindingConfig as never
      if (path === '/api/v1/proxy-chains/options') return disabledSubscriptionOptions as never
      if (path === '/api/v1/subscriptions') return { items: [], page: 1, total: 0, page_size: 100 } as never
      if (path === '/api/v1/proxy-chains/effects') {
        if (enabled) throw new ApiError(422, 'chain_reference_missing', '')
        return { version: bindingConfig.version, effects: [], nodes: [] } as never
      }
      throw new Error(`unexpected GET ${path} ${JSON.stringify(request?.params)}`)
    })
    return get
  }

  it('shows an enabled binding to a disabled subscription as missing but leaves disable and delete available', async () => {
    const get = mockDisabledSubscription(true)
    const del = vi.mocked(api.delete).mockResolvedValue({ version: 'subscription-config-v2' })
    const put = vi.mocked(api.put).mockResolvedValue({ binding: { ...disabledSubscriptionBinding, enabled: false }, version: 'subscription-config-v2' })
    const { host } = await mount(`/chains/${disabledSubscriptionBinding.id}`)
    expect(host.textContent).toContain('引用失效')
    expect(get).toHaveBeenCalledWith('/api/v1/subscriptions', {
      params: { enabled_only: true, page: 1, page_size: 100 }, signal: expect.any(AbortSignal),
    })
    expect(button(host, '停用').disabled).toBe(false)
    button(host, '停用').click()
    await settle()
    expect(put).toHaveBeenCalledTimes(1)
    const remove = button(host, '删除')
    expect(remove.disabled).toBe(false)
    remove.click()
    await settle()
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!
    const confirm = button(dialog, '确认删除')
    expect(confirm.disabled).toBe(false)
    confirm.click()
    await settle()
    expect(del).toHaveBeenCalledTimes(1)
  })

  it('disables re-enabling a disabled binding whose subscription is still unavailable', async () => {
    const get = mockDisabledSubscription(false)
    const { host } = await mount(`/chains/${disabledSubscriptionBinding.id}`)
    expect(get).toHaveBeenCalledWith('/api/v1/subscriptions', {
      params: { enabled_only: true, page: 1, page_size: 100 }, signal: expect.any(AbortSignal),
    })
    expect(button(host, '启用').disabled).toBe(true)
  })
})


describe('proxy-chain editor preview and conflicts', () => {
  it('sends preview A, invalidates its late response after a note change, then saves only after matching preview B', async () => {
    vi.useFakeTimers()
    routeCalls()
    const previewA = deferred<Resolution>()
    const previewB = deferred<Resolution>()
    const preview = vi.mocked(api.post).mockReturnValueOnce(previewA.promise).mockReturnValueOnce(previewB.promise)
    const put = vi.mocked(api.put).mockResolvedValue({ binding: { ...baseBinding, note: '新备注' }, version: 'config-v5' })
    const { host, router } = await mount(`/chains/${chainId}/edit`)
    vi.advanceTimersByTime(249)
    await settle()
    expect(preview).not.toHaveBeenCalled()
    vi.advanceTimersByTime(1)
    await settle()
    expect(preview).toHaveBeenCalledTimes(1)
    expect(preview.mock.calls[0]?.[0]).toBe('/api/v1/proxy-chains/preview')
    expect(bodyOf(preview.mock.calls[0])).toEqual(expect.objectContaining({ config_version: 'config-v4', binding: expect.objectContaining({ note: '出口备注', id: chainId }) }))
    await fill(host, '备注', '新备注')
    vi.advanceTimersByTime(250)
    await settle()
    expect(preview).toHaveBeenCalledTimes(2)
    expect(bodyOf(preview.mock.calls[1])).toEqual(expect.objectContaining({ config_version: 'config-v4', binding: expect.objectContaining({ note: '新备注', id: chainId }) }))
    previewA.resolve(effects)
    await settle()
    expect(button(host, '保存').disabled).toBe(true)
    previewB.resolve(effects)
    await settle()
    expect(button(host, '保存').disabled).toBe(false)
    button(host, '保存').click()
    await settle()
    expect(put).toHaveBeenCalledWith('/api/v1/proxy-chains/binding-01', expect.objectContaining({
      config_version: 'config-v4', expected_revision: 4, binding: expect.objectContaining({ note: '新备注' }),
    }), { signal: expect.any(AbortSignal) })
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe(`/chains/${chainId}`))
  })

  it.each([
    ['chain_reference_missing', '引用不存在、已停用或不在可导出范围内'],
    ['chain_cycle', '跳板形成循环'],
  ] as const)('shows the safe message for %s preview failure', async (code, message) => {
    vi.useFakeTimers()
    routeCalls()
    const preview = vi.mocked(api.post).mockRejectedValue(new ApiError(422, code, 'internal detail not rendered'))
    const { host } = await mount(`/chains/${chainId}/edit`)
    vi.advanceTimersByTime(250)
    await settle()
    expect(preview).toHaveBeenCalledWith('/api/v1/proxy-chains/preview', expect.anything(), expect.objectContaining({ signal: expect.anything() }))
    expect(host.textContent).toContain(message)
    expect(host.textContent).not.toContain('internal detail not rendered')
    expect(button(host, '保存').disabled).toBe(true)
  })

  it('keeps the draft through a 409, rebases onto the refreshed revision, and saves with that newer revision', async () => {
    vi.useFakeTimers()
    const latestBinding = { ...baseBinding, revision: 6, note: '服务器版本' }
    const latestConfig: Config = { bindings: [latestBinding, secondBinding], version: 'config-v6' }
    const latestEffects: Resolution = { ...effects, version: 'config-v6' }
    let configReads = 0
    const get = vi.mocked(api.get).mockImplementation(async path => {
      if (path === '/api/v1/proxy-chains') return (configReads++ === 0 ? config : latestConfig) as never
      if (path === '/api/v1/proxy-chains/options') return options as never
      if (path === '/api/v1/proxy-chains/effects') return (configReads > 1 ? latestEffects : effects) as never
      throw new Error(`unexpected GET ${path}`)
    })
    const firstPreview = deferred<Resolution>()
    const post = vi.mocked(api.post).mockReturnValueOnce(firstPreview.promise).mockResolvedValueOnce(effects).mockResolvedValue(latestEffects)
    const put = vi.mocked(api.put).mockRejectedValueOnce(new ApiError(409, 'proxy_chain_conflict', '')).mockResolvedValue({ binding: latestBinding, version: 'config-v6' })
    const { host, router } = await mount(`/chains/${chainId}/edit`)
    vi.advanceTimersByTime(250)
    await settle()
    firstPreview.resolve(effects)
    await settle()
    expect(button(host, '保存').disabled).toBe(false)
    await fill(host, '备注', '冲突后保留')
    vi.advanceTimersByTime(250)
    await settle()
    button(host, '保存').click()
    await settle()
    expect(put).toHaveBeenCalledWith('/api/v1/proxy-chains/binding-01', expect.objectContaining({
      config_version: 'config-v4', expected_revision: 4, binding: expect.objectContaining({ note: '冲突后保留' }),
    }), { signal: expect.any(AbortSignal) })
    expect(field(host, '备注').value).toBe('冲突后保留')
    expect(host.textContent).toContain('绑定或整组配置已改变')
    expect(get).toHaveBeenCalledWith('/api/v1/proxy-chains', expect.anything())
    button(host, '保留草稿并重新预览').click()
    vi.advanceTimersByTime(250)
    await settle()
    expect(post).toHaveBeenCalledTimes(3)
    expect(bodyOf(post.mock.calls[2])).toEqual(expect.objectContaining({ config_version: 'config-v6', binding: expect.objectContaining({ note: '冲突后保留', revision: 6 }) }))
    expect(button(host, '保存').disabled).toBe(false)
    button(host, '保存').click()
    await settle()
    expect(put).toHaveBeenCalledWith('/api/v1/proxy-chains/binding-01', expect.objectContaining({
      config_version: 'config-v6', expected_revision: 6, binding: expect.objectContaining({ note: '冲突后保留' }),
    }), { signal: expect.any(AbortSignal) })
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe(`/chains/${chainId}`))
  })
})
