// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { backToList, clearNavigation, router, routes } from './index'

describe('hash route registry and list context', () => {
  beforeEach(async () => {
    clearNavigation()
    await router.push('/dashboard')
  })
  afterEach(() => vi.restoreAllMocks())

  it('registers real list, detail, and action routes for every workspace', () => {
    for (const section of ['subscriptions', 'nodes', 'probes', 'policy', 'rules', 'dns', 'chains', 'publications', 'settings']) {
      expect(routes.find(route => route.name === section)?.path).toBe(`/${section}`)
      expect(routes.find(route => route.name === `${section}-detail`)?.path).toBe(`/${section}/:id`)
      expect(routes.find(route => route.name === `${section}-action`)?.path).toBe(`/${section}/:id/:action`)
    }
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
