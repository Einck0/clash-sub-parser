// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, reactive } from 'vue'
import { setLocale } from '@/locale'
import { Overlay } from '@/ui'
import { backToList, clearNavigation, pageName, router, routes } from './index'

describe('hash route registry and list context', () => {
  beforeEach(async () => {
    setLocale('en-US')
    clearNavigation()
    await router.push('/dashboard')
  })
  afterEach(() => {
    setLocale('zh-CN')
    vi.restoreAllMocks()
  })

  it('registers list routes for every workspace but no publication detail or action routes', () => {
    for (const section of ['subscriptions', 'nodes', 'probes', 'policy', 'rules', 'dns', 'chains', 'publications', 'settings']) {
      expect(routes.find(route => route.name === section)?.path).toBe(`/${section}`)
      const detail = routes.find(route => route.name === `${section}-detail`)
      const action = routes.find(route => route.name === `${section}-action`)
      if (section === 'publications') {
        expect(detail).toBeUndefined()
        expect(action).toBeUndefined()
      } else {
        expect(detail?.path).toBe(`/${section}/:id`)
        expect(action?.path).toBe(`/${section}/:id/:action`)
      }
    }
  })

  it('falls back from removed publication detail and action paths without query or hash', async () => {
    for (const path of ['/publications/legacy/edit?x=example#more', '/publications/legacy']) {
      await router.push(path)
      expect(router.currentRoute.value.name).toBe('dashboard')
      expect(router.currentRoute.value.fullPath).toBe('/dashboard')
      expect(router.currentRoute.value.query).toEqual({})
      expect(router.currentRoute.value.hash).toBe('')
    }
  })

  it('uses the export and links label in both locales', () => {
    expect(pageName('publications')).toBe('Exports & links')
    setLocale('zh-CN')
    expect(pageName('publications')).toBe('导出与链接')
  })

  it('opens detail and action paths through hash navigation without losing params', async () => {
    await router.push({ name: 'nodes-detail', params: { id: 'node-17' }, query: { health_status: 'unhealthy' } })
    expect(router.currentRoute.value.name).toBe('nodes-detail')
    expect(router.currentRoute.value.params.id).toBe('node-17')
    expect(router.currentRoute.value.query.health_status).toBe('unhealthy')
    await router.push({ name: 'nodes-action', params: { id: 'node-17', action: 'edit' } })
    expect(router.currentRoute.value.fullPath).toBe('/nodes/node-17/edit')
  })

  it('restores the module list query when returning from a detail page', async () => {
    await router.push({ name: 'nodes', query: { protocol: ['ss', 'trojan'], page: '3', selected: 'node-17' } })
    await router.push({ name: 'nodes-detail', params: { id: 'node-17' } })
    await backToList()
    expect(router.currentRoute.value.name).toBe('nodes')
    expect(router.currentRoute.value.query).toEqual({ protocol: ['ss', 'trojan'], page: '3', selected: 'node-17' })
  })

  it('restores the focused row itself when its article is the saved control', async () => {
    const host = document.createElement('div')
    const main = document.createElement('main')
    main.tabIndex = -1
    host.append(main)
    document.body.append(host)
    const scroll = vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
    const row = document.createElement('article')
    row.dataset.anchor = 'rule-a'
    row.tabIndex = -1
    row.innerHTML = '<button type="button">Child action</button>'
    main.append(row)
    try {
      await router.push('/rules')
      row.focus()
      await router.push('/rules/rule-a')
      main.replaceChildren()
      await backToList()
      const returned = document.createElement('article')
      returned.dataset.anchor = 'rule-a'
      returned.tabIndex = -1
      returned.innerHTML = '<button type="button">Child action</button>'
      main.append(returned)
      await nextTick()
      await new Promise(resolve => setTimeout(resolve, 0))
      expect(document.activeElement).toBe(returned)
      expect(document.activeElement).not.toBe(returned.querySelector('button'))
    } finally {
      clearNavigation()
      scroll.mockRestore()
      host.remove()
    }
  })

  it('restores the page trigger after a confirmation-origin navigation', async () => {
    const state = reactive({ open: false })
    const host = document.createElement('div')
    document.body.append(host)
    const app = createApp({
      render: () => h('main', [
        h('article', { 'data-anchor': 'rule-a', tabindex: -1 }, [
          h('button', { id: 'rule-trigger', onClick: () => { state.open = true } }, 'Open confirmation'),
        ]),
        h(Overlay, { open: state.open, title: 'Confirm', onClose: () => { state.open = false } }, {
          default: () => h('button', { id: 'confirm-action' }, 'Confirm'),
        }),
      ]),
    })
    const scroll = vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
    app.mount(host)
    try {
      await router.push('/rules')
      const trigger = host.querySelector<HTMLButtonElement>('#rule-trigger')!
      trigger.focus()
      trigger.click()
      await nextTick()
      await nextTick()
      expect(document.body.querySelector('[role="dialog"]')).toBeTruthy()
      await router.push('/rules/rule-a')
      state.open = false
      await nextTick()
      await backToList()
      await nextTick()
      await new Promise(resolve => setTimeout(resolve, 0))
      expect(document.activeElement).toBe(trigger)
    } finally {
      app.unmount()
      clearNavigation()
      scroll.mockRestore()
      host.remove()
    }
  })
  it('does not navigate away from an expired session', async () => {
    const auth = await import('@/features/auth/session')
    const original = auth.session.expired
    auth.session.expired = true
    try {
      await router.push('/settings')
      expect(router.currentRoute.value.name).not.toBe('settings')
    } finally {
      auth.session.expired = original
    }
  })
})
