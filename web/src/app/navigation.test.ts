// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory } from 'vue-router'
import { createAppRouter } from './router'
import { mobilePrimary, navigationGroups, routes, workspaces } from './navigation'

describe('framework navigation contract', () => {
  beforeEach(() => { vi.spyOn(window, 'scrollTo').mockImplementation(() => {}) })
  afterEach(() => vi.restoreAllMocks())
  it('registers every workspace as a distinct lazy route and defaults to nodes', async () => {
    const router = createAppRouter(createMemoryHistory())
    expect(workspaces.map(item => item.id)).toEqual(['overview', 'sources', 'nodes', 'groups', 'rules', 'dns', 'chains', 'exports', 'settings'])
    for (const item of workspaces) {
      const route = router.getRoutes().find(candidate => candidate.name === item.id)
      expect(route?.meta.workspace).toBe(item.id)
      expect(typeof route?.components?.default).toBe('function')
    }
    await router.push('/')
    expect(router.currentRoute.value.path).toBe('/nodes')
    await vi.waitFor(() => expect(window.scrollTo).toHaveBeenCalled())
  })
  it('keeps history paths and settings sections shareable', async () => {
    const router = createAppRouter(createMemoryHistory())
    await router.push('/settings/security')
    expect(router.currentRoute.value.path).toBe('/settings/security')
    await router.push('/settings/appearance')
    expect(router.currentRoute.value.meta.titleKey).toBe('nav.settings')
    await router.push('/nodes')
    expect(router.currentRoute.value.path).toBe('/nodes')
    router.back()
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/settings/appearance'))
    router.forward()
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/nodes'))
    expect(window.scrollTo).toHaveBeenCalled()
  })
  it('declares the mobile primary set and full navigation groups from one catalog', () => {
    expect(mobilePrimary).toEqual(['nodes', 'sources', 'groups', 'exports'])
    expect(navigationGroups).toEqual(['inventory', 'orchestration', 'delivery', 'management'])
    expect(new Set(workspaces.map(item => item.id)).size).toBe(routes.length - 2)
  })
})
