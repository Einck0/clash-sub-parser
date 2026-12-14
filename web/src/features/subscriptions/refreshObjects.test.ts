// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { api, ApiError } from '../../api/client'
import { setLocale } from '../../locales'
import { toastStore } from '../../ui/toast'
import SubscriptionCard from './SubscriptionCard.vue'
import { defaultPolicy, useSubscriptions, type SubscriptionRecord } from './useSubscriptions'

const sub: SubscriptionRecord = { id: 'sub-fixture', name: 'Synthetic source', source_url_secret_ref: '', enabled: true, revision: 'r1', created_at: '', updated_at: '', refresh_policy: defaultPolicy() }
let app: ReturnType<typeof createApp> | undefined
let host: HTMLDivElement | undefined
beforeEach(() => { setLocale('en-US'); vi.spyOn(toastStore, 'push').mockReturnValue('fixture') })
afterEach(() => { app?.unmount(); host?.remove(); app = undefined; host = undefined; vi.restoreAllMocks(); setLocale('zh-CN') })

it.each(['success', 'partial', 'failed'] as const)('consumes the actual %s reconcile result independently of readback', async outcome => {
  const post = vi.spyOn(api, 'post').mockResolvedValue({ outcome, parsed_count: 3, valid_count: 2, error_count: 1, filtered_count: 0, notices_count: 0, conflicts_count: 0 })
  const get = vi.spyOn(api, 'get').mockRejectedValue(new Error('readback offline'))
  const state = useSubscriptions()
  state.items.value = [sub]
  await state.refresh(sub)
  expect(post).toHaveBeenCalledOnce()
  expect(state.refreshResults.value[sub.id]).toMatchObject({ tone: outcome === 'success' ? 'success' : outcome === 'partial' ? 'warning' : 'error', readbackPending: true, summary: { outcome, valid_count: 2 } })
  expect(state.items.value).toEqual([sub])
  if (outcome === 'failed') {
    expect(state.refreshResults.value[sub.id]?.message).toBe('Fetch failed; still using the previously fetched content.')
  }
  get.mockResolvedValue({ items: [sub], total: 1 })
  await state.load()
  expect(state.refreshResults.value[sub.id]?.readbackPending).toBe(false)
  expect(post).toHaveBeenCalledOnce()
})

it.each(['zh-CN', 'en-US'] as const)('shows nonzero notice and conflict counts without adding zero noise in %s', async locale => {
  setLocale(locale)
  const post = vi.spyOn(api, 'post').mockResolvedValue({
    outcome: 'success', parsed_count: 3, valid_count: 1, error_count: 0, filtered_count: 0, notices_count: 1, conflicts_count: 1,
  })
  vi.spyOn(api, 'get').mockResolvedValue({ items: [sub], total: 1 })
  const state = useSubscriptions()
  await state.refresh(sub)
  const message = state.refreshResults.value[sub.id]?.message
  expect(post).toHaveBeenCalledOnce()
  expect(message).toContain(locale === 'zh-CN' ? '公告 1，冲突 1' : 'notices 1, conflicts 1')
  expect(message).not.toContain(locale === 'zh-CN' ? '公告 0' : 'notices 0')
  expect(message).not.toContain(locale === 'zh-CN' ? '冲突 0' : 'conflicts 0')
})

it.each(['error_count', 'filtered_count', 'notices_count', 'conflicts_count'] as const)('does not confirm a refresh missing %s', async field => {
  const response: Record<string, unknown> = {
    outcome: 'success', parsed_count: 1, valid_count: 1, error_count: 0, filtered_count: 0, notices_count: 0, conflicts_count: 0,
  }
  delete response[field]
  const post = vi.spyOn(api, 'post').mockResolvedValue(response)
  vi.spyOn(api, 'get').mockResolvedValue({ items: [sub], total: 1 })
  const state = useSubscriptions()
  await state.refresh(sub)
  const receipt = state.refreshResults.value[sub.id]
  expect(receipt?.tone).toBe('warning')
  expect(receipt?.summary).toBeUndefined()
  expect(receipt?.message).toContain('result is unconfirmed')
  expect(post).toHaveBeenCalledOnce()
})

it.each([
  ['notices_count', { outcome: 'success', parsed_count: 1, valid_count: 1, error_count: 0, filtered_count: 0, notices_count: -1, conflicts_count: 0 }],
  ['conflicts_count', { outcome: 'partial', parsed_count: 2, valid_count: 1, error_count: 1, filtered_count: 0, notices_count: 0, conflicts_count: '1' }],
] as const)('treats invalid %s as an unconfirmed refresh result', async (_field, response) => {
  vi.spyOn(api, 'post').mockResolvedValue(response)
  vi.spyOn(api, 'get').mockResolvedValue({ items: [sub], total: 1 })
  const state = useSubscriptions()
  await state.refresh(sub)
  expect(state.refreshResults.value[sub.id]).toMatchObject({ tone: 'warning', readbackPending: false })
  expect(state.refreshResults.value[sub.id]?.summary).toBeUndefined()
  expect(state.refreshResults.value[sub.id]?.message).toContain('result is unconfirmed')
})
it.each([
  ['http_error', 'HTTP 400'], ['network_error', 'connect'], ['fetch_timeout', 'timed out'],
  ['empty_subscription_content', 'empty response'], ['parse_failed', 'parse'], ['filtered_all', 'filtered out'], ['no_valid_nodes', 'no usable nodes'],
] as const)('renders only safe %s details and never replays refresh', async (reason, expected) => {
  const post = vi.spyOn(api, 'post').mockRejectedValue(new ApiError(500, 'fetch_failed', 'https://private.invalid/feed', 'req', { reason_code: reason, http_status: 400, debug: 'private' }))
  vi.spyOn(api, 'get').mockResolvedValue({ items: [sub], total: 1 })
  const state = useSubscriptions()
  await state.refresh(sub)
  const receipt = state.refreshResults.value[sub.id]
  expect(receipt?.tone).toBe('error')
  expect(receipt?.message).toContain(expected)
  expect(receipt?.message).not.toMatch(/private|500/)
  expect(post).toHaveBeenCalledOnce()
})

it.each(['fetch_proxy_required', 'invalid_proxy_url'])('explains %s without displaying diagnostics or retrying', async code => {
  const post = vi.spyOn(api, 'post').mockRejectedValue(new ApiError(422, code, 'fixture-private-diagnostic'))
  vi.spyOn(api, 'get').mockResolvedValue({ items: [sub], total: 1 })
  const state = useSubscriptions()
  await state.refresh(sub)
  const receipt = state.refreshResults.value[sub.id]
  expect(receipt).toMatchObject({ tone: 'error', readbackPending: false })
  expect(receipt?.message).toContain('Check system fetch settings')
  expect(receipt?.message).not.toContain('fixture-private')
  expect(post).toHaveBeenCalledOnce()
})

it('does not turn historical unknown rejection/filter counts into zero or an invalid outcome', async () => {
  vi.spyOn(api, 'post').mockResolvedValue({ outcome: 'partial', parsed_count: 5, valid_count: 3, error_count: null, filtered_count: null, notices_count: null, conflicts_count: null })
  vi.spyOn(api, 'get').mockResolvedValue({ items: [sub], total: 1 })
  const state = useSubscriptions()
  await state.refresh(sub)
  expect(state.refreshResults.value[sub.id]).toMatchObject({ tone: 'warning', summary: { error_count: null } })
  expect(state.refreshResults.value[sub.id]?.message).toContain('unknown parser-rejected, unknown filtered by configuration, unknown notices, unknown conflicts')
})

it('does not replay an unconfirmed fetch or duplicate a fetch active in another tab', async () => {
  const post = vi.spyOn(api, 'post').mockRejectedValue(new Error('network uncertain'))
  vi.spyOn(api, 'get').mockResolvedValue({ items: [sub], total: 1 })
  const state = useSubscriptions()
  await state.refresh(sub)
  await state.load()
  expect(post).toHaveBeenCalledOnce()
  expect(state.refreshResults.value[sub.id]?.message).toContain('not automatically repeated')
  await state.refresh({ ...sub, refresh_activity: { state: 'running', started_at: '', origin: 'scheduled' } })
  expect(post).toHaveBeenCalledOnce()
})

it.each([
  ['en-US', 'Scheduled fetch is running', 'Still using the previously fetched content', 'Content in use', 'Valid source entries (before node deduplication): 3'],
  ['zh-CN', '定时拉取正在进行', '仍使用上次拉取的内容', '当前使用的内容', '来源有效条目（非去重节点）: 3'],
] as const)('shows failed fetch impact and content in use without a snapshot glossary in %s', async (locale, activity, retained, contentHeading, count) => {
  setLocale(locale)
  const snapshot = { fetch_id: 'fetch-applied', started_at: '2026-11-20T10:00:00Z', finished_at: '2026-11-20T10:01:00Z', outcome: 'success', parsed_count: 4, valid_count: 3, error_count: 1, source_revision: 'r1' }
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(SubscriptionCard, { subscription: { ...sub, last_attempt: { ...snapshot, fetch_id: 'fetch-new', outcome: 'failed', valid_count: 0, reason_code: 'http_error', http_status: 400 }, applied_snapshot: snapshot, refresh_activity: { state: 'running', origin: 'scheduled', started_at: snapshot.started_at } }, refreshing: true }) })
  app.mount(host); await nextTick()
  expect(host.textContent).toContain(activity)
  const currentResult = host.querySelector('[data-testid="subscription-current-result"]')!
  expect(currentResult.textContent).toContain(locale === 'zh-CN' ? '失败' : 'Failed')
  expect(currentResult.textContent).toContain(retained)
  expect(host.textContent?.split(retained)).toHaveLength(2)
  host.querySelector<HTMLButtonElement>('[data-testid="subscription-source-details"]')!.click()
  await nextTick()
  const history = document.querySelector('[data-testid="subscription-history"]')!
  expect(history.textContent).toContain(contentHeading)
  expect(history.textContent).toContain('HTTP 400')
  expect(history.textContent).toContain(count)
  expect(history.querySelectorAll('time')).toHaveLength(2)
  expect(history.textContent).not.toMatch(/snapshot|revision|快照|修订|历史未记录|Unrecorded historical/)
  expect(host.querySelector<HTMLButtonElement>('[data-testid="subscription-card-refresh-btn"]')?.disabled).toBe(true)
})
