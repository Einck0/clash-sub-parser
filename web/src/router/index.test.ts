// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from 'vitest'
import { router, routes } from './index'
import { ROUTE_STORAGE_KEY } from '../navigation'

describe('router/index.ts route registry and redirection', () => {
  beforeEach(() => {
    window.localStorage.clear()
  })

  it('registers /chains route record targeting ChainsView', () => {
    const chainRoute = routes.find((r) => r.path === '/chains')
    expect(chainRoute).toBeDefined()
    expect(chainRoute?.name).toBe('chains')
    expect(chainRoute?.meta?.title).toBe('Proxy Chains')
  })

  it('navigates to /chains and synchronizes localStorage active tab', async () => {
    await router.push('/chains')
    await router.isReady()
    expect(router.currentRoute.value.path).toBe('/chains')
    expect(window.localStorage.getItem(ROUTE_STORAGE_KEY)).toBe('chains')
  })

  it.each(['/probes', '/nodes/probes'])('opens node results, not probe history, from %s', async (path) => {
    await router.push('/chains')
    await router.push(path)
    expect(router.currentRoute.value.path).toBe('/nodes')
    expect(router.currentRoute.value.name).toBe('nodes')
    expect(router.currentRoute.value.redirectedFrom?.path).toBe(path)
    expect(window.localStorage.getItem(ROUTE_STORAGE_KEY)).toBe('nodes')
  })

  it('redirects an unknown path to the dashboard', async () => {
    await router.push('/unknown-nonexistent-path')
    expect(router.currentRoute.value.path).toBe('/dashboard')
  })

  it('does not persist a rejected navigation over the active workspace', async () => {
    await router.push('/dashboard')
    await router.push('/chains')
    const remove = router.beforeEach(() => false)
    try {
      expect(await router.push('/settings')).toBeTruthy()
      expect(router.currentRoute.value.name).toBe('chains')
      expect(localStorage.getItem(ROUTE_STORAGE_KEY)).toBe('chains')
    } finally { remove() }
  })
})
