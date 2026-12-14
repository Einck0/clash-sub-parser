// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { setLocale } from '../../locales'
import SubscriptionCard from './SubscriptionCard.vue'
import type { SubscriptionRecord } from './useSubscriptions'

const subscription: SubscriptionRecord = {
  id: 'fixture-subscription',
  name: 'Fixture subscription',
  source_url_secret_ref: 'fixture-source-reference',
  enabled: true,
  prefix: '',
  refresh_policy: {
    fetch_route: 'proxy',
    interval_seconds: 86400,
    user_agent_policy: 'default',
    timeout_seconds: 30,
    max_response_bytes: 10485760,
  },
  revision: 'fixture-revision',
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
}

let app: ReturnType<typeof createApp> | null = null
let container: HTMLDivElement | null = null

afterEach(() => {
  app?.unmount()
  container?.remove()
  app = null
  container = null
  vi.restoreAllMocks()
  setLocale('zh-CN')
})

describe('SubscriptionCard business actions', () => {
  it('distinguishes a missing count from zero and keeps the source URL out of the ledger', async () => {
    const source = ref({ ...subscription })
    container = document.createElement('div')
    document.body.appendChild(container)
    app = createApp({ render: () => h(SubscriptionCard, { subscription: source.value }) })
    app.mount(container)
    const count = container.querySelector('[data-testid="source-node-count"]')!
    expect(count.textContent).toContain('—')
    source.value.node_count = 0
    await nextTick()
    expect(count.textContent).toContain('0')
    expect(count.textContent).not.toContain('—')
    expect(container.innerHTML).not.toContain(subscription.source_url_secret_ref)
  })

  it.each(['zh-CN', 'en-US'] as const)('shows mixed refresh categories compactly in %s', async locale => {
    setLocale(locale)
    const counts = {
      fetch_id: 'fetch-counts', started_at: '2026-01-01T00:00:00Z', finished_at: '2026-01-01T00:01:00Z',
      outcome: 'success', parsed_count: 5, valid_count: 1, error_count: 1, filtered_count: 1, notices_count: 1, conflicts_count: 1, source_revision: 'r1',
    }
    container = document.createElement('div')
    document.body.appendChild(container)
    app = createApp({ render: () => h(SubscriptionCard, { subscription: { ...subscription, last_attempt: counts, applied_snapshot: counts } }) })
    app.mount(container)
    await nextTick()
    container.querySelector<HTMLButtonElement>('[data-testid="subscription-source-details"]')!.click()
    await nextTick()
    await nextTick()

    const history = document.querySelector('[data-testid="subscription-history"]')!
    const latest = history.querySelector('[data-testid="subscription-last-attempt-notices"]')!
    const conflicts = history.querySelector('[data-testid="subscription-last-attempt-conflicts"]')!
    const applied = history.querySelector('[data-testid="subscription-applied-counts"]')!
    expect(latest.textContent).toContain(locale === 'zh-CN' ? '公告' : 'Notices')
    expect(conflicts.textContent).toContain(locale === 'zh-CN' ? '冲突' : 'Conflicts')
    expect(latest.textContent).toContain('1')
    expect(conflicts.textContent).toContain('1')
    expect(applied.textContent).toContain(locale === 'zh-CN' ? '公告' : 'Notices')
    expect(applied.textContent).toContain(locale === 'zh-CN' ? '冲突' : 'Conflicts')
    expect(latest.parentElement?.className).toContain('grid-cols-2')
  })

  it.each(['zh-CN', 'en-US'] as const)('keeps unrecorded notice and conflict counts unknown in %s', async locale => {
    setLocale(locale)
    const snapshot = {
      fetch_id: 'fetch-history', started_at: '2026-01-01T00:00:00Z', finished_at: '2026-01-01T00:01:00Z',
      outcome: 'success', parsed_count: 2, valid_count: 2, error_count: null, filtered_count: null, source_revision: 'r1',
    }
    container = document.createElement('div')
    document.body.appendChild(container)
    app = createApp({ render: () => h(SubscriptionCard, { subscription: { ...subscription, last_attempt: snapshot, applied_snapshot: snapshot } }) })
    app.mount(container)
    await nextTick()
    container.querySelector<HTMLButtonElement>('[data-testid="subscription-source-details"]')!.click()
    await nextTick()
    await nextTick()

    const history = document.querySelector('[data-testid="subscription-history"]')!
    const unknown = locale === 'zh-CN' ? '未知' : 'Unknown'
    expect(history.querySelector('[data-testid="subscription-last-attempt-notices"] dd')?.textContent?.trim()).toBe(unknown)
    expect(history.querySelector('[data-testid="subscription-last-attempt-conflicts"] dd')?.textContent?.trim()).toBe(unknown)
    expect(history.querySelector('[data-testid="subscription-applied-counts"]')?.textContent).toContain(unknown)
    expect(history.querySelector('[data-testid="subscription-applied-counts"]')?.textContent).not.toContain('0')
  })
  it('opens usage and fetch history in a non-expanding, keyboard-dismissible detail dialog', async () => {
    const source = ref({ ...subscription })
    container = document.createElement('div')
    document.body.appendChild(container)
    app = createApp({ render: () => h(SubscriptionCard, { subscription: source.value }) })
    app.mount(container)
    await nextTick()

    const trigger = container.querySelector<HTMLButtonElement>('[data-testid="subscription-source-details"]')!
    expect(trigger.getAttribute('aria-label')).toContain('用量与拉取记录')
    expect(document.querySelector('[data-testid="subscription-history"]')).toBeNull()
    expect(container.querySelector('details')).toBeNull()
    trigger.focus()
    trigger.click()
    await nextTick()
    await nextTick()

    const drawer = document.querySelector('[data-drawer-panel]')!
    expect(drawer.querySelector('[data-testid="subscription-last-refresh"]')).not.toBeNull()
    expect(drawer.textContent).toContain(subscription.name)
    const route = drawer.querySelector('[data-testid="subscription-fetch-route-value"]')!
    expect(route.textContent).toBe('强制使用代理')
    setLocale('en-US')
    await nextTick()
    expect(route.textContent).toBe('Require a proxy')
    expect(document.activeElement).toBe(drawer.querySelector('[data-testid="drawer-close"]'))
    source.value.node_count = 17
    await nextTick()
    expect(drawer.textContent).toContain('17')
    expect(document.body.innerHTML).not.toContain(subscription.source_url_secret_ref)
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }))
    await nextTick()
    await nextTick()
    expect(document.querySelector('[data-drawer-panel]')).toBeNull()
    expect(document.activeElement).toBe(trigger)
  })

  it.each(['zh-CN', 'en-US'] as const)('keeps direct controls and only secondary menu actions in %s', async locale => {
    setLocale(locale)
    const refresh = vi.fn()
    const edit = vi.fn()
    const entries = vi.fn()
    const toggle = vi.fn()
    const primary = vi.fn()
    const copy = vi.fn()
    const remove = vi.fn()
    container = document.createElement('div')
    document.body.appendChild(container)
    app = createApp({ render: () => h(SubscriptionCard, {
      subscription,
      onRefresh: refresh,
      onEdit: edit,
      onOpenEntries: entries,
      onToggle: toggle,
      onSetPrimary: primary,
      onCopy: copy,
      onConfirmRemove: remove,
    }) })
    app.mount(container)
    await nextTick()

    const directActions = [
      ['subscription-card-refresh-btn', refresh],
      ['subscription-edit-btn', edit],
      ['sub-view-entries', entries],
      ['subscription-toggle-btn', toggle],
    ] as const
    for (const [testId, action] of directActions) {
      const button = container.querySelector<HTMLButtonElement>(`[data-testid="${testId}"]`)!
      expect(button.disabled).toBe(false)
      expect(button.textContent?.trim()).toBeTruthy()
      button.click()
      expect(action).toHaveBeenCalledTimes(1)
      expect(action).toHaveBeenCalledWith(subscription)
    }

    const trigger = container.querySelector<HTMLButtonElement>('[data-testid="subscription-actions-trigger"]')!
    vi.spyOn(trigger.parentElement!, 'getBoundingClientRect').mockReturnValue({
      x: 240, y: 100, left: 240, top: 100, right: 264, bottom: 124, width: 24, height: 24, toJSON: () => ({}),
    })
    const secondaryActions = [
      ['sub-action-primary', primary],
      ['sub-action-copy', copy],
      ['sub-action-delete', remove],
    ] as const
    for (const [testId, action] of secondaryActions) {
      trigger.focus()
      trigger.click()
      await nextTick()
      await nextTick() // visible positioning commits before initial focus
      const menu = document.getElementById(trigger.getAttribute('aria-controls')!)!
      expect(trigger.getAttribute('aria-expanded')).toBe('true')
      expect(menu).not.toBeNull()
      expect(menu.getAttribute('role')).toBe('menu')
      expect(menu.style.visibility).toBe('visible')
      expect(document.activeElement).toBe(menu.querySelector('[data-testid="sub-action-primary"]'))
      expect(menu.querySelectorAll('button')).toHaveLength(3)
      expect(menu.querySelector('[data-testid="sub-action-refresh"]')).toBeNull()
      expect(menu.querySelector('[data-testid="sub-action-edit"]')).toBeNull()
      const button = menu.querySelector<HTMLButtonElement>(`[data-testid="${testId}"]`)!
      expect(button.disabled).toBe(false)
      expect(button.textContent?.trim()).toBeTruthy()
      button.click()
      await nextTick()
      expect(action).toHaveBeenCalledTimes(1)
      expect(action).toHaveBeenCalledWith(subscription)
      expect(trigger.getAttribute('aria-expanded')).toBe('false')
      expect(menu.isConnected).toBe(false)
      expect(document.activeElement).toBe(trigger)
    }
  })

  it('only offers list recovery until the fetch result has been reloaded', async () => {
    setLocale('en-US')
    const pending = ref(true)
    const readStatus = vi.fn()
    container = document.createElement('div')
    document.body.appendChild(container)
    app = createApp({ render: () => h(SubscriptionCard, {
      subscription,
      refreshResult: { message: 'Fetch complete', tone: 'success', readbackPending: pending.value },
      onReadStatus: readStatus,
    }) })
    app.mount(container)
    await nextTick()
    const receipt = container.querySelector<HTMLElement>('[data-testid="subscription-fetch-receipt"]')!
    expect(receipt.textContent).toContain('The list has not been updated. Reload it to confirm the result.')
    const reload = receipt.querySelector<HTMLButtonElement>('button')!
    expect(reload.textContent).toBe('Reload list')
    reload.click()
    expect(readStatus).toHaveBeenCalledOnce()
    pending.value = false
    await nextTick()
    expect(receipt.textContent?.trim()).toBe('Fetch complete')
    expect(receipt.querySelector('button')).toBeNull()
  })
})

describe('SubscriptionCard error feedback', () => {
  it('keeps the complete long error readable and preserves dismissal', async () => {
    const rowError = `Fixture refresh failed: ${'long-unbroken-diagnostic-'.repeat(30)}\nRetry after adjusting the source.`
    const dismissed: string[] = []
    container = document.createElement('div')
    document.body.appendChild(container)
    app = createApp({
      render: () => h(SubscriptionCard, {
        subscription,
        rowError,
        onClearError: (id: string) => dismissed.push(id),
      }),
    })
    app.mount(container)
    await nextTick()

    const error = container.querySelector<HTMLElement>('[data-testid="sub-row-error"]')!
    expect(error.getAttribute('role')).toBe('status')
    const message = error.querySelector('span')!
    expect(message.textContent).toBe(rowError)
    expect(message.classList.contains('truncate')).toBe(false)
    expect(message.classList.contains('whitespace-pre-wrap')).toBe(true)
    expect(message.className).toContain('overflow-wrap:anywhere')
    error.querySelector<HTMLButtonElement>('button')!.click()
    expect(dismissed).toEqual(['fixture-subscription'])
  })
})
