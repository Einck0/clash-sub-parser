// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { api } from '../../api/client'
import { clearPublicationCapabilities, getStoredPublication, setStoredPublication, usePublications } from './usePublications'
import type { PublicationDetail } from './publicationTypes'

beforeEach(() => { localStorage.clear(); sessionStorage.clear(); clearPublicationCapabilities() })
afterEach(() => { vi.restoreAllMocks() })

it('does not POST without an explicitly selected or previewed frozen ID', async () => {
  const post = vi.spyOn(api, 'post')
  const state = usePublications('mihomo')
  await expect(state.publish('mihomo')).rejects.toMatchObject({ code: 'snapshot_required' })
  expect(post).not.toHaveBeenCalled()
})
it('does not turn a flat success alias or placeholder token into an active capability', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValueOnce({
    id: 'snapshot-A', target: 'mihomo', state: 'active', export_url: '/publish/v1/snapshot-A?token=pub_test',
  }).mockResolvedValueOnce({
    publication: { id: 'snapshot-A', target: 'mihomo', state: 'active', snapshot_digest: 'digest', created_at: '2026-12-16T00:00:00Z' },
    raw_token: 'active', export_url: '/publish/v1/snapshot-A?token=active',
  })
  const state = usePublications('mihomo')
  await expect(state.publish('mihomo', 'snapshot-A')).rejects.toThrow('canonical contract')
  await expect(state.publish('mihomo', 'snapshot-A')).rejects.toThrow('real token')
  expect(state.activePublication.value).toBeNull()
  expect(post).toHaveBeenCalledTimes(2)
})
it('preserves the last known capability after a lost activation response and never repeats POST', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValueOnce({
    publication: { id: 'snapshot-A', target: 'mihomo', state: 'active', snapshot_digest: 'digest', created_at: '2026-12-16T00:00:00Z' },
    raw_token: 'pub_test', export_url: '/publish/v1/snapshot-A?token=pub_test',
  }).mockRejectedValueOnce(new Error('connection lost'))
  const state = usePublications('mihomo')
  await state.publish('mihomo', 'snapshot-A')
  await expect(state.publish('mihomo', 'snapshot-B')).rejects.toThrow('connection lost')
  expect(state.activePublication.value?.id).toBe('snapshot-A')
  expect(state.getFullExportUrl()).toContain('pub_test')
  expect(post).toHaveBeenCalledTimes(2)
})

function detailResponse(state: 'active' | 'revoked' = 'active') {
  return {
    publication: {
      id: 'snapshot-A', target: 'mihomo', state, snapshot_digest: 'digest', created_at: '2026-12-16T00:00:00Z',
    },
    // The detail endpoint supplies no one-time token.
    export_url: '/publish/v1/snapshot-A',
  }
}

it('keeps a confirmed token through read-only detail refresh without repeating activation', async () => {
  const post = vi.spyOn(api, 'post').mockResolvedValueOnce({
    ...detailResponse(), raw_token: 'pub_test', export_url: '/publish/v1/snapshot-A?token=pub_test',
  })
  const get = vi.spyOn(api, 'get').mockResolvedValueOnce(detailResponse())
  const state = usePublications('mihomo')
  await state.publish('mihomo', 'snapshot-A')
  const refreshed = await state.fetchPublication('snapshot-A')
  expect(refreshed?.export_url).toBe('/publish/v1/snapshot-A?token=pub_test')
  expect(state.activePublication.value?.export_url).toBe(refreshed?.export_url)
  expect(new URL(state.getFullExportUrl()).searchParams.get('token')).toBe('pub_test')
  expect(get).toHaveBeenCalledTimes(1)
  expect(get).toHaveBeenCalledWith('/api/v1/publications/snapshot-A')
  expect(post).toHaveBeenCalledTimes(1)
})

it.each([
  undefined,
  '',
  '/publish/v1/snapshot-A',
  '/publish/v1/snapshot-A?token=active',
  '/publish/v1/another-snapshot?token=pub_test',
  'https://synthetic.invalid/publish/v1/snapshot-A?token=pub_test',
])('does not manufacture a capability from detail when the cached export URL is %s', async exportUrl => {
  const cached: PublicationDetail = {
    id: 'snapshot-A', target: 'mihomo', state: 'active', snapshot_digest: 'digest', created_at: '2026-12-16T00:00:00Z',
    export_url: exportUrl,
  }
  const post = vi.spyOn(api, 'post')
  vi.spyOn(api, 'get').mockResolvedValueOnce(detailResponse())
  const state = usePublications('mihomo')
  // The in-memory model deliberately permits absent credentials; such metadata
  // must not become a usable protected URL merely because GET says active.
  state.activePublication.value = cached
  const refreshed = await state.fetchPublication('snapshot-A')
  expect(refreshed?.export_url).toBe('/publish/v1/snapshot-A')
  expect(state.activePublication.value?.export_url).toBe('/publish/v1/snapshot-A')
  expect(state.getFullExportUrl()).toBe('')
  expect(getStoredPublication('mihomo')).toBeNull()
  expect(post).not.toHaveBeenCalled()
})

it('reads an active publication with unknown credentials without recovering or caching a token', async () => {
  const post = vi.spyOn(api, 'post')
  vi.spyOn(api, 'get').mockResolvedValueOnce(detailResponse())
  const state = usePublications('mihomo')
  const fetched = await state.fetchPublication('snapshot-A')
  expect(fetched?.state).toBe('active')
  expect(fetched?.export_url).toBe('/publish/v1/snapshot-A')
  expect(state.activePublication.value).toBeNull()
  expect(state.getFullExportUrl(fetched)).toBe('')
  expect(getStoredPublication('mihomo')).toBeNull()
  expect(post).not.toHaveBeenCalled()
})

it('does not preserve a cached token as usable after detail confirms revocation', async () => {
  const cached: PublicationDetail = {
    id: 'snapshot-A', target: 'mihomo', state: 'active', snapshot_digest: 'digest', created_at: '2026-12-16T00:00:00Z',
    export_url: '/publish/v1/snapshot-A?token=pub_test',
  }
  setStoredPublication(cached)
  const post = vi.spyOn(api, 'post')
  vi.spyOn(api, 'get').mockResolvedValueOnce(detailResponse('revoked'))
  const state = usePublications('mihomo')
  const refreshed = await state.fetchPublication('snapshot-A')
  expect(refreshed?.state).toBe('revoked')
  expect(refreshed?.export_url).toBe('/publish/v1/snapshot-A')
  expect(state.activePublication.value?.state).toBe('revoked')
  expect(state.getFullExportUrl()).toBe('')
  expect(post).not.toHaveBeenCalled()
})
