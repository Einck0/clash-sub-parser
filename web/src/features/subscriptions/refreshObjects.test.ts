// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { api } from '../../api/client'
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
  const post = vi.spyOn(api, 'post').mockResolvedValue({ outcome, parsed_count: 3, valid_count: 2, error_count: 1 })
  const get = vi.spyOn(api, 'get').mockRejectedValue(new Error('readback offline'))
  const state = useSubscriptions()
  state.items.value = [sub]
  await state.refresh(sub)
  expect(post).toHaveBeenCalledOnce()
  expect(state.refreshResults.value[sub.id]).toMatchObject({ tone: outcome === 'success' ? 'success' : outcome === 'partial' ? 'warning' : 'error', readbackPending: true, summary: { outcome, valid_count: 2 } })
  expect(state.items.value).toEqual([sub])
  get.mockResolvedValue({ items: [sub], total: 1 })
  await state.load()
  expect(state.refreshResults.value[sub.id]?.readbackPending).toBe(false)
  expect(post).toHaveBeenCalledOnce()
})

it('does not turn historical unknown rejection/filter counts into zero or an invalid outcome', async () => {
  vi.spyOn(api, 'post').mockResolvedValue({ outcome: 'partial', parsed_count: 5, valid_count: 3, error_count: null, filtered_count: null })
  vi.spyOn(api, 'get').mockResolvedValue({ items: [sub], total: 1 })
  const state = useSubscriptions()
  await state.refresh(sub)
  expect(state.refreshResults.value[sub.id]).toMatchObject({ tone: 'warning', summary: { error_count: null } })
  expect(state.refreshResults.value[sub.id]?.message).toContain('unknown parser-rejected, unknown filtered')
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

it('renders failed latest attempt, retained applied data, source counts and external activity together', async () => {
  const snapshot = { fetch_id: 'fetch-applied', started_at: '2026-11-20T10:00:00Z', finished_at: '2026-11-20T10:01:00Z', outcome: 'success', parsed_count: 4, valid_count: 3, error_count: 1, source_revision: 'r1' }
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(SubscriptionCard, { subscription: { ...sub, last_attempt: { ...snapshot, fetch_id: 'fetch-new', outcome: 'failed', valid_count: 0 }, applied_snapshot: snapshot, refresh_activity: { state: 'running', origin: 'scheduled', started_at: snapshot.started_at } }, refreshing: true }) })
  app.mount(host); await nextTick()
  expect(host.textContent).toContain('Scheduled fetch is running')
  expect(host.textContent).toContain('prior data is retained')
  expect(host.textContent).toContain('Valid source entries (before node deduplication): 3')
  expect(host.querySelector<HTMLButtonElement>('[data-testid="subscription-card-refresh-btn"]')?.disabled).toBe(true)
})
