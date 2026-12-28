// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter, RouterView, useRoute } from 'vue-router'
import SubscriptionsView from './SubscriptionsView.vue'
import { api, ApiError, type RequestOptions } from '@/api/client'
import { locale } from '@/locale'
import { session } from '@/features/auth/session'
import type { Attempt, Source } from './sources'

vi.mock('@/router', () => ({ backToList: vi.fn(() => Promise.resolve()) }))

const id = 'source-01'
function attempt(overrides: Partial<Attempt> = {}): Attempt {
  return {
    fetch_id: 'fetch-applied', outcome: 'success', parsed_count: 21, valid_count: 19,
    error_count: 2, filtered_count: 0, notices_count: 0, conflicts_count: 0,
    finished_at: '2026-12-20T12:00:00Z', source_revision: 'rev-7', ...overrides,
  }
}
function source(overrides: Partial<Source> = {}): Source {
  return {
    id, name: '线路订阅', source_kind: 'remote', enabled: true, is_primary: false, revision: 'rev-7',
    node_count: 18, source_node_count: 19, config: {},
    refresh_policy: { interval_seconds: 86400, timeout_seconds: 30, max_response_bytes: 10485760, fetch_route: 'inherit', user_agent_policy: '' },
    last_attempt: attempt(), applied_snapshot: attempt(), ...overrides,
  }
}
function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}
async function flush() {
  // Network mocks resolve on the microtask queue; allow chained router and Vue jobs to settle.
  for (let i = 0; i < 12; i++) { await Promise.resolve(); await nextTick() }
}
const apps: Array<ReturnType<typeof createApp>> = []
let priorGeneration = 0
async function mount(path: string) {
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path: '/subscriptions', name: 'subscriptions', component: SubscriptionsView },
    { path: '/subscriptions/:id', name: 'subscriptions-detail', component: SubscriptionsView },
    { path: '/subscriptions/:id/:action', name: 'subscriptions-action', component: SubscriptionsView },
    { path: '/nodes', name: 'nodes', component: { render: () => null } },
    { path: '/chains', name: 'chains', component: { render: () => null } },
  ] })
  const host = document.createElement('div')
  document.body.append(host)
  const app = createApp({ setup() {
    const route = useRoute()
    return () => h(RouterView, { key: route.path })
  } })
  apps.push(app)
  app.use(router)
  await router.push(path)
  await router.isReady()
  app.mount(host)
  await flush()
  return { host, router }
}
function button(root: ParentNode, name: string) {
  const found = [...root.querySelectorAll<HTMLButtonElement>('button')].find(el => {
    const text = el.textContent?.trim() ?? ''
    return text === name || el.getAttribute('aria-label') === name || text.startsWith(`${name}:`) || (name === '筛选' && /^筛选\s*\d*$/.test(text))
  })
  expect(found, `missing button: ${name}`).toBeTruthy()
  return found!
}
function field(root: ParentNode, label: string) {
  const byLabel = [...root.querySelectorAll('label')].find(el => el.textContent?.trim().startsWith(label))
  const found = byLabel?.querySelector<HTMLInputElement | HTMLSelectElement>('input,select')
    ?? root.querySelector<HTMLInputElement | HTMLSelectElement>(`[aria-label="${label}"]`)
  expect(found, `missing form field: ${label}`).toBeTruthy()
  return found!
}
async function fill(root: ParentNode, label: string, value: string) {
  const control = field(root, label)
  control.value = value
  control.dispatchEvent(new Event(control instanceof HTMLSelectElement ? 'change' : 'input', { bubbles: true }))
  await flush()
  return control
}
async function submit(root: ParentNode) {
  const form = root.querySelector('form')
  expect(form).toBeTruthy()
  form!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
  await flush()
}
async function chooseMany(name: string, labels: string[], router: ReturnType<typeof createRouter>, queryKey: string, values: string[]) {
  button(document.body, name).click()
  await flush()
  const dialog = [...document.querySelectorAll<HTMLElement>('[role="dialog"]')].at(-1)!
  for (const [index, text] of labels.entries()) {
    const label = [...dialog.querySelectorAll('label')].find(el => el.textContent?.trim() === text)
    expect(label, `missing option: ${text}`).toBeTruthy()
    label!.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click()
    await vi.waitFor(() => expect(router.currentRoute.value.query[queryKey]).toEqual(values.slice(0, index + 1)))
  }
  button(dialog, '完成').click()
  await flush()
}
function page(items: Source[], total = items.length, n = 1) { return { items, total, page: n, page_size: 100 } }
async function manualForm(host: HTMLElement) {
  for (const [label, value] of Object.entries({ '订阅名称': '手工来源', '节点名称': '入口甲', '服务器': 'edge.invalid', '端口': '443', '用户名': 'fixture-user', '密码': 'fixture-password' })) {
    await fill(host, label, value)
  }
}
function headersOf(call: readonly unknown[] | undefined) {
  return (call?.[2] as RequestOptions | undefined)?.headers
}

beforeEach(() => {
  locale.value = 'zh-CN'
  priorGeneration = session.generation
  vi.stubGlobal('fetch', vi.fn(() => Promise.reject(new Error('unmocked network boundary'))))
  vi.spyOn(api, 'get').mockRejectedValue(new Error('unexpected GET'))
  vi.spyOn(api, 'post').mockRejectedValue(new Error('unexpected POST'))
  vi.spyOn(api, 'patch').mockRejectedValue(new Error('unexpected PATCH'))
  vi.spyOn(api, 'put').mockRejectedValue(new Error('unexpected PUT'))
  vi.spyOn(api, 'delete').mockRejectedValue(new Error('unexpected DELETE'))
})
afterEach(() => {
  for (const app of apps.splice(0)) app.unmount()
  vi.clearAllTimers()
  vi.useRealTimers()
  session.generation = priorGeneration
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  document.body.replaceChildren()
})

describe('subscription library and evidence routes', () => {
  it('waits for all 101 records, then applies name, multi-type/result and enabled filters without fetching', async () => {
    const first = Array.from({ length: 100 }, (_, n) => source({ id: `row-${n}`, name: `其他 ${n}` }))
    first[0] = source({ id: 'remote-ok', name: '目标甲' })
    first[1] = source({ id: 'manual-partial', name: '目标乙', source_kind: 'manual', last_attempt: attempt({ outcome: 'partial' }) })
    const last = source({ id: 'last-row', name: '目标丙', enabled: false, last_attempt: attempt({ outcome: 'failed' }) })
    const second = deferred<ReturnType<typeof page>>()
    const get = vi.mocked(api.get).mockImplementation(async (_path, options) => Number(options?.params?.page) === 2 ? second.promise : page(first, 101))
    const { host, router } = await mount('/subscriptions?page=3')
    expect(host.querySelectorAll('article[data-anchor]')).toHaveLength(0)
    second.resolve(page([last], 101, 2))
    await flush()
    expect(get.mock.calls.map(([, options]) => options?.params)).toEqual([
      { page: 1, page_size: 100 }, { page: 2, page_size: 100 },
    ])
    await fill(host, '搜索订阅名称', '目标')
    await vi.waitFor(() => {
      expect(router.currentRoute.value.query.q).toBe('目标')
      expect(router.currentRoute.value.query.page).toBeUndefined()
    })
    expect(host.querySelectorAll('article[data-anchor]')).toHaveLength(3)
    button(host, '筛选').click()
    await flush()
    await chooseMany('来源类型', ['远程', '手动 HTTP'], router, 'source_kind', ['remote', 'manual'])
    await chooseMany('最近结果', ['成功', '部分成功'], router, 'attempt_outcome', ['success', 'partial'])
    const filterDialog = document.querySelector<HTMLElement>('[role="dialog"]')!
    button(filterDialog, '完成').click()
    await flush()
    expect(router.currentRoute.value.query.source_kind).toEqual(['remote', 'manual'])
    expect(router.currentRoute.value.query.attempt_outcome).toEqual(['success', 'partial'])
    expect([...host.querySelectorAll('article[data-anchor]')].map(row => row.getAttribute('data-anchor'))).toEqual(['remote-ok', 'manual-partial'])
    await fill(host, '启用状态', 'false')
    await vi.waitFor(() => expect(router.currentRoute.value.query.enabled).toBe('false'))
    expect(host.textContent).toContain('没有匹配的订阅')
    expect(get).toHaveBeenCalledTimes(2)
    expect(api.post).not.toHaveBeenCalled()
  })

  it('rejects incomplete pagination and recovers through the read-only retry', async () => {
    const get = vi.mocked(api.get).mockResolvedValueOnce(page([source()], 101)).mockResolvedValue(page([source()]))
    const { host } = await mount('/subscriptions')
    expect(host.querySelector('[role="alert"]')).toBeTruthy()
    expect(host.querySelectorAll('article[data-anchor]')).toHaveLength(0)
    button(host, '重试').click()
    await flush()
    expect(host.textContent).toContain('线路订阅')
    expect(get).toHaveBeenCalledTimes(2)
    expect(api.post).not.toHaveBeenCalled()
  })

  it.each(['partial', 'failed'] as const)('separates the adopted success from a %s attempt and preserves source counts', async outcome => {
    vi.mocked(api.get).mockResolvedValue(source({ last_attempt: attempt({ fetch_id: 'fetch-latest', outcome, parsed_count: 3, valid_count: 0, error_count: null }) }))
    const { host } = await mount(`/subscriptions/${id}`)
    const adopted = [...host.querySelectorAll('section')].find(el => el.querySelector('h2')?.textContent === '已采用快照')!
    const latest = [...host.querySelectorAll('section')].find(el => el.querySelector('h2')?.textContent === '最近尝试')!
    expect(adopted.textContent).toContain('成功')
    expect(adopted.textContent).toContain('19')
    expect(latest.textContent).toContain(outcome === 'partial' ? '部分成功' : '失败')
    expect(latest.querySelector('dd')?.textContent).toBe('3')
    expect([...latest.querySelectorAll('dd')].map(el => el.textContent)).toContain('—')
    expect(host.textContent).toContain('最近尝试未替换已采用内容')
    expect(host.textContent).toContain('当前来源节点 19')
  })

  it('renders absent evidence as unknown rather than successful zero counts', async () => {
    vi.mocked(api.get).mockResolvedValue(source({ last_attempt: null, applied_snapshot: null }))
    const { host } = await mount(`/subscriptions/${id}`)
    expect([...host.querySelectorAll('section')].filter(el => ['已采用快照', '最近尝试'].includes(el.querySelector('h2')?.textContent ?? '')).every(el => el.textContent?.includes('暂无记录'))).toBe(true)
  })

  it('blocks duplicate fetches, sends an idempotency key and rereads a failed result without replay', async () => {
    const get = vi.mocked(api.get).mockResolvedValue(source())
    const fetch = deferred<Attempt>()
    const post = vi.mocked(api.post).mockReturnValue(fetch.promise)
    const { host } = await mount(`/subscriptions/${id}`)
    const trigger = button(host, '抓取更新')
    trigger.click(); trigger.click()
    await flush()
    expect(post).toHaveBeenCalledTimes(1)
    expect(trigger.disabled).toBe(true)
    expect(post.mock.calls[0]?.[0]).toBe(`/api/v1/subscriptions/${id}/refresh`)
    expect(new Headers(headersOf(post.mock.calls[0])).get('Idempotency-Key')).toMatch(/^[a-f0-9]{32}$/)
    fetch.reject(new ApiError(503, 'unavailable', 'do-not-display-upstream-secret'))
    await flush()
    expect(get).toHaveBeenCalledTimes(2)
    expect(host.textContent).toContain('不会自动重新抓取')
    expect(host.textContent).not.toContain('do-not-display-upstream-secret')
    button(host, '重读').click()
    await flush()
    expect(post).toHaveBeenCalledTimes(1)
    expect(get).toHaveBeenCalledTimes(3)
  })

  it('keeps manual sources free of remote-fetch controls', async () => {
    vi.mocked(api.get).mockResolvedValue(source({ source_kind: 'manual' }))
    const { host } = await mount(`/subscriptions/${id}`)
    expect([...host.querySelectorAll('button')].some(el => /抓取更新|下载原文|设为唯一主订阅/.test(el.textContent ?? ''))).toBe(false)
  })
})

describe('subscription reference safety and fetch settings', () => {
  it('checks enabled direct references before disabling a remote subscription', async () => {
    const get = vi.mocked(api.get).mockImplementation(async path => {
      if (path === `/api/v1/subscriptions/${id}`) return source() as never
      if (path === '/api/v1/proxy-chains') return { bindings: [{ target_type: 'subscription', target_id: id, enabled: true }] } as never
      throw new Error(`unexpected GET ${path}`)
    })
    const patch = vi.mocked(api.patch)
    const { host } = await mount(`/subscriptions/${id}`)
    button(host, '停用').click()
    await flush()
    expect(get.mock.calls.map(([path]) => path).slice(0, 2)).toEqual([`/api/v1/subscriptions/${id}`, '/api/v1/proxy-chains'])
    expect(patch).not.toHaveBeenCalled()
    expect(host.textContent).toContain('代理链正在引用该来源')
  })

  it('checks enabled direct references before confirming subscription deletion', async () => {
    const get = vi.mocked(api.get).mockImplementation(async path => {
      if (path === `/api/v1/subscriptions/${id}`) return source() as never
      if (path === '/api/v1/proxy-chains') return { bindings: [{ target_type: 'subscription', target_id: id, enabled: true }] } as never
      throw new Error(`unexpected GET ${path}`)
    })
    const del = vi.mocked(api.delete)
    const patch = vi.mocked(api.patch)
    const { host } = await mount(`/subscriptions/${id}`)
    button(host, '删除订阅').click()
    await flush()
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!
    button(dialog, '确认删除').click()
    await flush()
    expect(get.mock.calls.map(([path]) => path).slice(0, 2)).toEqual([`/api/v1/subscriptions/${id}`, '/api/v1/proxy-chains'])
    expect(del).not.toHaveBeenCalled()
    expect(patch).not.toHaveBeenCalled()
    expect(host.textContent).toContain('代理链正在引用该来源')
  })

  it('allows disabling when only disabled direct references remain and sends the current revision', async () => {
    const get = vi.mocked(api.get).mockImplementation(async path => {
      if (path === `/api/v1/subscriptions/${id}`) return source() as never
      if (path === '/api/v1/proxy-chains') return { bindings: [{ target_type: 'subscription', target_id: id, enabled: false }] } as never
      throw new Error(`unexpected GET ${path}`)
    })
    const patch = vi.mocked(api.patch).mockResolvedValue(source({ enabled: false, revision: 'rev-8' }))
    const { host } = await mount(`/subscriptions/${id}`)
    button(host, '停用').click()
    await flush()
    expect(patch).toHaveBeenCalledWith(`/api/v1/subscriptions/${id}`, { enabled: false }, {
      headers: { 'If-Match': 'rev-7' }, signal: expect.any(AbortSignal),
    })
  })

  it('preserves configured proxy credentials while changing only User-Agent and reads the saved settings back', async () => {
    const initial = {
      mode: 'direct', user_agent: 'fixture-agent', configured_proxy_endpoint: 'http://proxy.invalid:8080',
      effective_proxy_endpoint: 'http://fixture-proxy-secret@proxy.invalid:8080', credentials_present: true,
      effective_credentials_present: true, effective_mode: 'direct',
    }
    const saved = { ...initial, user_agent: 'replacement-agent' }
    let reads = 0
    const get = vi.mocked(api.get).mockImplementation(async path => {
      if (path === '/api/v1/settings/subscription-fetch') return (reads++ === 0 ? initial : saved) as never
      throw new Error(`unexpected GET ${path}`)
    })
    const put = vi.mocked(api.put).mockResolvedValue(saved)
    const { host } = await mount('/subscriptions/fetch-settings')
    expect(host.textContent).toContain('已配置凭据')
    const userAgent = () => {
      const form = host.querySelector('form')
      expect(form).toBeTruthy()
      const label = form!.querySelector<HTMLLabelElement>('label[for="user-agent"]')
      expect(label).toBeInstanceOf(HTMLLabelElement)
      expect(label!.textContent?.trim()).toBe('User-Agent')
      const input = label!.control
      expect(input).toBeInstanceOf(HTMLInputElement)
      expect(input).toBe(form!.querySelector('input#user-agent'))
      return input as HTMLInputElement
    }
    const input = userAgent()
    input.value = 'replacement-agent'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await flush()
    expect(host.textContent).not.toContain('fixture-proxy-secret')
    await submit(host)
    expect(host.textContent).not.toContain('fixture-proxy-secret')
    expect(put).toHaveBeenCalledWith('/api/v1/settings/subscription-fetch', { mode: 'direct', user_agent: 'replacement-agent' }, {
      signal: expect.any(AbortSignal),
    })
    expect(get.mock.calls.filter(([path]) => path === '/api/v1/settings/subscription-fetch')).toHaveLength(2)
    expect(userAgent().value).toBe('replacement-agent')
    expect(host.textContent).not.toContain('fixture-proxy-secret')
  })
})

describe('manual import and source editing', () => {
  it('validates credential pairing before calling the API', async () => {
    const { host } = await mount('/subscriptions/new/manual')
    await manualForm(host)
    await fill(host, '密码', '')
    await submit(host)
    expect(host.textContent).toContain('第 1 行需要同时填写用户名和密码')
    expect(api.post).not.toHaveBeenCalled()
  })

  it('retains a failed row, reuses its key for unchanged retries, prevents duplicates and clears secrets on success', async () => {
    vi.mocked(api.get).mockResolvedValue(source({ source_kind: 'manual' }))
    const pending = deferred<{ id: string; imported_count: number }>()
    const post = vi.mocked(api.post).mockRejectedValueOnce(new ApiError(503, 'unavailable', '')).mockReturnValueOnce(pending.promise)
    const { host, router } = await mount('/subscriptions/new/manual')
    await manualForm(host)
    await submit(host)
    expect(host.textContent).toContain('导入结果未确认')
    expect(field(host, '密码').value).toBe('fixture-password')
    await submit(host)
    await submit(host)
    expect(post).toHaveBeenCalledTimes(2)
    expect(new Headers(headersOf(post.mock.calls[0])).get('Idempotency-Key')).toMatch(/^[a-f0-9]{32}$/)
    expect(new Headers(headersOf(post.mock.calls[1])).get('Idempotency-Key')).toBe(new Headers(headersOf(post.mock.calls[0])).get('Idempotency-Key'))
    expect(post.mock.calls[0]?.[1]).toEqual({ name: '手工来源', enabled: true, nodes: [{ name: '入口甲', server: 'edge.invalid', port: 443, username: 'fixture-user', password: 'fixture-password' }] })
    pending.resolve({ id, imported_count: 1 })
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe(`/subscriptions/${id}`))
    expect(host.querySelector('input[type="password"]')).toBeNull()
    expect(host.textContent).not.toContain('fixture-password')
    await router.push('/subscriptions/new/manual')
    await flush()
    expect(field(host, '密码').value).toBe('')
    expect(field(host, '用户名').value).toBe('')
  })

  it('maps server row errors without showing raw diagnostics and issues a new key after editing', async () => {
    const post = vi.mocked(api.post).mockRejectedValue(new ApiError(422, 'invalid_manual_input', 'sensitive diagnostic', undefined, { field: 'nodes.1.server' }))
    const { host } = await mount('/subscriptions/new/manual')
    await manualForm(host)
    await submit(host)
    expect(host.textContent).toContain('第 1 行 · server 无效')
    expect(host.textContent).not.toContain('sensitive diagnostic')
    await fill(host, '服务器', 'other.invalid')
    await submit(host)
    expect(new Headers(headersOf(post.mock.calls[1])).get('Idempotency-Key')).not.toBe(new Headers(headersOf(post.mock.calls[0])).get('Idempotency-Key'))
  })

  it.each([false, true])('PATCHes with If-Match, keeps a conflict draft and includes replacement address only when supplied (%s)', async replace => {
    const latest = source({ name: '服务器改名', revision: 'rev-8' })
    vi.mocked(api.get).mockResolvedValueOnce(source()).mockResolvedValue(latest)
    const patch = vi.mocked(api.patch).mockRejectedValueOnce(new ApiError(409, 'revision_conflict', '')).mockResolvedValue(source({ name: '保留草稿', revision: 'rev-9' }))
    const { host, router } = await mount(`/subscriptions/${id}/edit`)
    expect(field(host, '替换地址').value).toBe('')
    await fill(host, '订阅名称', '保留草稿')
    if (replace) await fill(host, '替换地址', 'https://replacement.invalid/feed')
    await submit(host)
    expect(new Headers(headersOf(patch.mock.calls[0])).get('If-Match')).toBe('rev-7')
    expect(patch.mock.calls[0]?.[1]).toEqual({ name: '保留草稿', ...(replace ? { source_url_secret_ref: 'https://replacement.invalid/feed' } : {}) })
    expect(field(host, '订阅名称').value).toBe('保留草稿')
    expect(field(host, '替换地址').value).toBe(replace ? 'https://replacement.invalid/feed' : '')
    expect(button(host, '保存').disabled).toBe(true)
    expect(host.textContent).toContain('服务器改名')
    button(host, '在新版应用我的改动').click()
    await flush()
    await submit(host)
    expect(new Headers(headersOf(patch.mock.calls[1])).get('If-Match')).toBe('rev-8')
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe(`/subscriptions/${id}`))
  })
})

describe('entry diagnostics', () => {
  function entry(entryId: string, kind: string) {
    return { subscription_id: id, entry_id: entryId, payload_id: 'payload-1', name: entryId, entry_kind: kind, effective_kind: kind }
  }
  const entriesPath = `/api/v1/subscriptions/${id}/entries`
  function confirmedEntry(overrides: Record<string, unknown> = {}) {
    return { ...entry('unknown-line', 'unknown'), effective_kind: 'notice', user_kind_override: 'notice', override_reason: '人工确认通知', ...overrides }
  }
  async function openCorrection(host: HTMLElement, reason = '  人工确认通知  ') {
    button(host.querySelector('[data-anchor="unknown-line"]')!, '纠偏').click()
    await flush()
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!
    await fill(dialog, '覆盖类型', 'notice')
    await fill(dialog, '原因', reason)
    return dialog
  }
  it('keeps format errors read-only but allows a real entry override', async () => {
    const get = vi.mocked(api.get).mockResolvedValue({ items: [entry('bad-line', 'format_error'), entry('unknown-line', 'unknown')], total: 2 })
    const post = vi.mocked(api.post).mockResolvedValue({})
    const { host } = await mount(`/subscriptions/${id}/entries`)
    const bad = host.querySelector('[data-anchor="bad-line"]')!
    expect(bad.textContent).toContain('格式错误')
    expect(bad.textContent).toContain('只读')
    expect([...bad.querySelectorAll('button')].some(el => el.textContent === '纠偏')).toBe(false)
    button(host.querySelector('[data-anchor="unknown-line"]')!, '纠偏').click()
    await flush()
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!
    await fill(dialog, '覆盖类型', 'notice')
    await fill(dialog, '原因', '人工确认通知')
    button(dialog, '保存').click()
    await flush()
    expect(post).toHaveBeenCalledWith(`/api/v1/subscriptions/${id}/entries/unknown-line/override`, { user_kind_override: 'notice', reason: '人工确认通知' }, { signal: expect.any(AbortSignal) })
    expect(get).toHaveBeenCalledTimes(2)
  })

  it('refuses entries belonging to another subscription', async () => {
    vi.mocked(api.get).mockResolvedValue({ items: [{ ...entry('wrong-source', 'unknown'), subscription_id: 'other' }], total: 1 })
    const { host } = await mount(`/subscriptions/${id}/entries`)
    expect(host.querySelector('[role="alert"]')).toBeTruthy()
    expect(host.querySelector('article')).toBeNull()
    expect(api.post).not.toHaveBeenCalled()
  })

  it.each([
    ['success', false],
    ['failure', true],
  ] as const)('keeps the correction draft while a late %s POST is followed by a new POST', async (_kind, fails) => {
    const row = entry('unknown-line', 'unknown')
    vi.mocked(api.get).mockResolvedValue({ items: [row], total: 1 })
    const oldPost = deferred<Record<string, never>>()
    const newPost = deferred<Record<string, never>>()
    const post = vi.mocked(api.post)
      .mockImplementationOnce(() => oldPost.promise)
      .mockImplementationOnce(() => newPost.promise)
    const { host } = await mount(`/subscriptions/${id}/entries`)

    button(host.querySelector('[data-anchor="unknown-line"]')!, '纠偏').click()
    await flush()
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!
    await fill(dialog, '覆盖类型', 'notice')
    await fill(dialog, '原因', '人工确认通知')
    button(dialog, '保存').click()
    await flush()
    const oldSignal = post.mock.calls[0]?.[2]?.signal as AbortSignal
    session.generation += 1
    expect(oldSignal.aborted).toBe(true)
    await flush()

    expect(field(dialog, '覆盖类型').value).toBe('notice')
    expect(field(dialog, '原因').value).toBe('人工确认通知')
    button(dialog, '保存').click()
    await flush()
    expect(post).toHaveBeenCalledTimes(2)
    const newSignal = post.mock.calls[1]?.[2]?.signal as AbortSignal
    expect(newSignal.aborted).toBe(false)

    if (fails) oldPost.reject(new Error('late override failure'))
    else oldPost.resolve({})
    await flush()
    expect(document.querySelector('[role="dialog"]')).not.toBeNull()
    expect(dialog.isConnected).toBe(true)
    expect(field(dialog, '覆盖类型').value).toBe('notice')
    expect(field(dialog, '原因').value).toBe('人工确认通知')
    expect(dialog.querySelector('[role="alert"]')).toBeNull()
    expect(api.get).toHaveBeenCalledTimes(1)
    expect(newSignal.aborted).toBe(false)
    expect(button(dialog, '保存').disabled).toBe(true)

    newPost.resolve({})
    await flush()
    expect(document.querySelector('[role="dialog"]')).toBeNull()
    expect(api.get).toHaveBeenCalledTimes(2)
  })

  it('does not accept a cross-generation readback and can recover through manual reload', async () => {
    const initial = entry('unknown-line', 'unknown')
    const stale = { ...initial, name: 'late-stale-entry', user_kind_override: 'notice', override_reason: 'stale' }
    const current = { ...initial, name: 'fresh-entry', user_kind_override: 'notice', override_reason: 'fresh' }
    const oldReadback = deferred<{ items: Array<typeof initial>; total: number }>()
    const newReadback = deferred<{ items: Array<typeof initial>; total: number }>()
    let reads = 0
    const get = vi.mocked(api.get).mockImplementation(async path => {
      if (path !== `/api/v1/subscriptions/${id}/entries`) throw new Error(`unexpected GET ${path}`)
      reads += 1
      if (reads === 1) return { items: [initial], total: 1 }
      if (reads === 2) return oldReadback.promise
      return newReadback.promise
    })
    const post = vi.mocked(api.post).mockResolvedValue({})
    const { host } = await mount(`/subscriptions/${id}/entries`)

    button(host.querySelector('[data-anchor="unknown-line"]')!, '纠偏').click()
    await flush()
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!
    await fill(dialog, '覆盖类型', 'notice')
    await fill(dialog, '原因', '人工确认通知')
    button(dialog, '保存').click()
    await flush()
    expect(post).toHaveBeenCalledWith(
      `/api/v1/subscriptions/${id}/entries/unknown-line/override`,
      { user_kind_override: 'notice', reason: '人工确认通知' },
      { signal: expect.any(AbortSignal) },
    )
    expect(get).toHaveBeenCalledTimes(2)

    const oldSignal = get.mock.calls[1]?.[1]?.signal as AbortSignal
    session.generation += 1
    expect(oldSignal.aborted).toBe(true)
    oldReadback.resolve({ items: [stale], total: 1 })
    await flush()
    expect(host.textContent).not.toContain('late-stale-entry')
    expect(get).toHaveBeenCalledTimes(2)

    button(host, '重读').click()
    await flush()
    expect(get).toHaveBeenCalledTimes(3)
    const newSignal = get.mock.calls[2]?.[1]?.signal as AbortSignal
    expect(newSignal.aborted).toBe(false)
    newReadback.resolve({ items: [current], total: 1 })
    await flush()
    expect(host.textContent).toContain('fresh-entry')
  })

  it.each([
    ['network', new ApiError(0, 'network_error', '')],
    ['timeout', new Error('timeout')],
    ['408', new ApiError(408, 'timeout', '')],
    ['500', new ApiError(500, 'server_error', '')],
    ['invalid response', new ApiError(200, 'invalid_response', '')],
  ] as const)('reconciles an uncertain %s correction only after a matching manual read', async (_kind, cause) => {
    const initial = entry('unknown-line', 'unknown')
    const get = vi.mocked(api.get).mockResolvedValue({ items: [initial], total: 1 })
    const post = vi.mocked(api.post).mockRejectedValueOnce(cause)
    const { host } = await mount(`/subscriptions/${id}/entries`)
    const dialog = await openCorrection(host)
    button(dialog, '保存').click()
    await flush()

    expect(post).toHaveBeenCalledWith(
      `${entriesPath}/unknown-line/override`,
      { user_kind_override: 'notice', reason: '人工确认通知' },
      { signal: expect.any(AbortSignal) },
    )
    expect(get).toHaveBeenCalledTimes(1)
    expect(dialog.textContent).toContain('待确认')
    expect(button(dialog, '重读核对')).toBeTruthy()
    const save = [...dialog.querySelectorAll<HTMLButtonElement>('button')].find(el => el.textContent?.trim() === '保存')
    expect(!save || save.disabled).toBe(true)

    get.mockResolvedValueOnce({ items: [confirmedEntry()], total: 1 })
    button(dialog, '重读核对').click()
    await flush()
    expect(get).toHaveBeenCalledTimes(2)
    expect(get.mock.calls[1]?.[0]).toBe(entriesPath)
    expect(document.querySelector('[role="dialog"]')).toBeNull()
    expect(host.textContent).toContain('当前状态与提交内容一致')
    expect(post).toHaveBeenCalledTimes(1)
  })

  it('treats clearing an old override as consistent when the read omits override fields', async () => {
    const initial = { ...entry('unknown-line', 'unknown'), effective_kind: 'notice', user_kind_override: 'notice', override_reason: '旧原因' }
    const cleared = entry('unknown-line', 'unknown')
    const get = vi.mocked(api.get).mockResolvedValue({ items: [initial], total: 1 })
    const post = vi.mocked(api.post).mockRejectedValueOnce(new ApiError(500, 'server_error', ''))
    const { host } = await mount(`/subscriptions/${id}/entries`)
    button(host.querySelector('[data-anchor="unknown-line"]')!, '纠偏').click()
    await flush()
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!
    await fill(dialog, '覆盖类型', '')
    expect(field(dialog, '原因').value).toBe('旧原因')
    button(dialog, '保存').click()
    await flush()

    expect(post.mock.calls[0]?.[1]).toMatchObject({ user_kind_override: null })
    expect(get).toHaveBeenCalledTimes(1)
    expect(cleared).not.toHaveProperty('user_kind_override')
    expect(cleared).not.toHaveProperty('override_reason')
    get.mockResolvedValueOnce({ items: [cleared], total: 1 })
    button(dialog, '重读核对').click()
    await flush()
    expect(get).toHaveBeenCalledTimes(2)
    expect(document.querySelector('[role="dialog"]')).toBeNull()
    expect(host.textContent).toContain('当前状态与提交内容一致')
  })

  it.each([
    ['no explicit override', { effective_kind: 'notice', user_kind_override: undefined }],
    ['different reason', { effective_kind: 'notice', user_kind_override: 'notice', override_reason: '另一个原因' }],
  ] as const)('keeps a conflict when reconciliation has %s', async (_kind, mismatch) => {
    const initial = entry('unknown-line', 'unknown')
    const get = vi.mocked(api.get).mockResolvedValue({ items: [initial], total: 1 })
    const post = vi.mocked(api.post).mockRejectedValueOnce(new ApiError(500, 'server_error', ''))
    const { host } = await mount(`/subscriptions/${id}/entries`)
    const dialog = await openCorrection(host)
    button(dialog, '保存').click()
    await flush()

    get.mockResolvedValueOnce({ items: [{ ...confirmedEntry(), ...mismatch }], total: 1 })
    button(dialog, '重读核对').click()
    await flush()
    expect(document.querySelector('[role="dialog"]')).not.toBeNull()
    expect(dialog.textContent).toContain('冲突')
    expect(field(dialog, '覆盖类型').value).toBe('notice')
    expect(field(dialog, '原因').value).toBe('  人工确认通知  ')
    expect(button(dialog, '重读核对')).toBeTruthy()
    expect(post).toHaveBeenCalledTimes(1)
  })

  it('offers continue editing after a same-identity mismatch and never writes until manually saved', async () => {
    const initial = entry('unknown-line', 'unknown')
    const get = vi.mocked(api.get).mockResolvedValue({ items: [initial], total: 1 })
    const post = vi.mocked(api.post)
      .mockRejectedValueOnce(new ApiError(500, 'server_error', ''))
      .mockRejectedValueOnce(new ApiError(422, 'invalid_entry_kind', ''))
    const { host } = await mount(`/subscriptions/${id}/entries`)
    const dialog = await openCorrection(host)
    button(dialog, '保存').click()
    await flush()

    get.mockResolvedValueOnce({ items: [confirmedEntry({ override_reason: '不同原因' })], total: 1 })
    button(dialog, '重读核对').click()
    await flush()
    expect(dialog.textContent).toContain('冲突')
    expect(button(dialog, '继续编辑')).toBeTruthy()
    expect(post).toHaveBeenCalledTimes(1)
    expect(get).toHaveBeenCalledTimes(2)

    button(dialog, '继续编辑').click()
    await flush()
    expect(post).toHaveBeenCalledTimes(1)
    await fill(dialog, '原因', '  新原因  ')
    button(dialog, '保存').click()
    await flush()
    expect(post).toHaveBeenCalledTimes(2)
    expect(get).toHaveBeenCalledTimes(2)
  })

  it.each([
    { items: [] },
    { items: [confirmedEntry({ payload_id: 'payload-2' })] },
  ])('does not offer continue editing when reconciliation has no safe original row', async ({ items }) => {
    const initial = entry('unknown-line', 'unknown')
    const get = vi.mocked(api.get).mockResolvedValue({ items: [initial], total: 1 })
    const post = vi.mocked(api.post).mockRejectedValueOnce(new ApiError(500, 'server_error', ''))
    const { host } = await mount(`/subscriptions/${id}/entries`)
    const dialog = await openCorrection(host)
    button(dialog, '保存').click()
    await flush()

    get.mockResolvedValueOnce({ items, total: items.length })
    button(dialog, '重读核对').click()
    await flush()
    expect(dialog.textContent).toContain('冲突')
    expect([...dialog.querySelectorAll('button')].some(el => el.textContent?.trim() === '继续编辑')).toBe(false)
    expect(button(dialog, '重读核对')).toBeTruthy()
    expect(post).toHaveBeenCalledTimes(1)
  })

  it('parks an uncertain draft, retries reconciliation after a failed read, then accepts a matching read', async () => {
    const initial = entry('unknown-line', 'unknown')
    const get = vi.mocked(api.get).mockResolvedValue({ items: [initial], total: 1 })
    const post = vi.mocked(api.post).mockRejectedValueOnce(new ApiError(500, 'server_error', ''))
    const { host } = await mount(`/subscriptions/${id}/entries`)
    const dialog = await openCorrection(host)
    button(dialog, '保存').click()
    await flush()

    document.querySelector<HTMLButtonElement>('[role="dialog"] button[aria-label="关闭"]')!.click()
    await flush()
    expect(document.querySelector('[role="dialog"]')).toBeNull()
    expect(button(host, '继续核对')).toBeTruthy()
    expect(post).toHaveBeenCalledTimes(1)
    button(host, '继续核对').click()
    await flush()
    const resumed = document.querySelector<HTMLElement>('[role="dialog"]')!
    expect(field(resumed, '覆盖类型').value).toBe('notice')
    expect(field(resumed, '原因').value).toBe('  人工确认通知  ')
    expect(button(resumed, '重读核对')).toBeTruthy()
    expect(post).toHaveBeenCalledTimes(1)

    get.mockRejectedValueOnce(new Error('reconciliation read failed'))
    button(resumed, '重读核对').click()
    await flush()
    expect(document.querySelector('[role="dialog"]')).not.toBeNull()
    expect(resumed.textContent).toContain('待确认')
    expect(button(resumed, '重读核对')).toBeTruthy()
    expect(get).toHaveBeenCalledTimes(2)

    get.mockResolvedValueOnce({ items: [confirmedEntry()], total: 1 })
    button(resumed, '重读核对').click()
    await flush()
    expect(get).toHaveBeenCalledTimes(3)
    expect(document.querySelector('[role="dialog"]')).toBeNull()
    expect(host.textContent).toContain('当前状态与提交内容一致')
  })

  it('keeps a conflict through a generation change during reconciliation and recovers on a fresh read', async () => {
    const initial = entry('unknown-line', 'unknown')
    const oldRead = deferred<{ items: ReturnType<typeof entry>[]; total: number }>()
    const freshRead = deferred<{ items: ReturnType<typeof entry>[]; total: number }>()
    const get = vi.mocked(api.get)
      .mockResolvedValueOnce({ items: [initial], total: 1 })
      .mockImplementationOnce(() => oldRead.promise)
      .mockImplementationOnce(() => freshRead.promise)
    const post = vi.mocked(api.post).mockRejectedValueOnce(new ApiError(500, 'server_error', ''))
    const { host } = await mount(`/subscriptions/${id}/entries`)
    const dialog = await openCorrection(host)
    button(dialog, '保存').click()
    await flush()

    button(dialog, '重读核对').click()
    await flush()
    const signal = get.mock.calls[1]?.[1]?.signal as AbortSignal
    session.generation += 1
    expect(signal.aborted).toBe(true)
    oldRead.resolve({ items: [confirmedEntry()], total: 1 })
    await flush()
    expect(document.querySelector('[role="dialog"]')).not.toBeNull()
    expect(dialog.textContent).toContain('冲突')
    expect(button(dialog, '重读核对')).toBeTruthy()

    button(dialog, '重读核对').click()
    await flush()
    expect(get).toHaveBeenCalledTimes(3)
    freshRead.resolve({ items: [confirmedEntry()], total: 1 })
    await flush()
    expect(document.querySelector('[role="dialog"]')).toBeNull()
    expect(host.textContent).toContain('当前状态与提交内容一致')
  })

  it.each([400, 422] as const)('keeps invalid_entry_kind %s editable without reconciliation GET', async status => {
    const initial = entry('unknown-line', 'unknown')
    const error = new ApiError(status, 'invalid_entry_kind', '')
    const get = vi.mocked(api.get).mockResolvedValue({ items: [initial], total: 1 })
    const post = vi.mocked(api.post).mockRejectedValueOnce(error).mockRejectedValueOnce(error)
    const { host } = await mount(`/subscriptions/${id}/entries`)
    const dialog = await openCorrection(host)
    button(dialog, '保存').click()
    await flush()

    expect(get).toHaveBeenCalledTimes(1)
    expect(button(dialog, '保存').disabled).toBe(false)
    await fill(dialog, '原因', '  再次提交  ')
    button(dialog, '保存').click()
    await flush()
    expect(post).toHaveBeenCalledTimes(2)
    expect(get).toHaveBeenCalledTimes(1)
    expect(document.querySelector('[role="dialog"]')).not.toBeNull()
  })

})
