// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { api } from '../../api/client'
import { clearPublicationCapabilities, usePublications } from './usePublications'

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
