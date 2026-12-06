// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MutationObserver } from '@tanstack/vue-query'
import { bindQueryRecovery, createQueryClient } from './client'
import { ApiError } from '../api/transport'

describe('query provider policy', () => {
  afterEach(() => { vi.restoreAllMocks(); vi.useRealTimers() })
  it('configures bounded read freshness, no automatic polling and no mutation retries', async () => {
    const client = createQueryClient()
    expect(client.getDefaultOptions().queries).toMatchObject({ staleTime: 30000, gcTime: 300000, refetchOnWindowFocus: false, refetchOnReconnect: false, refetchInterval: false, refetchIntervalInBackground: false })
    const mutation = vi.fn().mockRejectedValue(new ApiError(503, 'unavailable'))
    const observer = new MutationObserver(client, { mutationFn: mutation })
    await expect(observer.mutate(undefined)).rejects.toMatchObject({ status: 503 })
    expect(mutation).toHaveBeenCalledOnce()
    client.clear()
  })
  it('does not retry authorization or validation failures and retains confirmed data after a failed refresh', async () => {
    const client = createQueryClient()
    const key = ['synthetic', 'fact']
    client.setQueryData(key, { count: 7 })
    const read = vi.fn().mockRejectedValue(new ApiError(403, 'forbidden'))
    await expect(client.fetchQuery({ queryKey: key, staleTime: 0, queryFn: read })).rejects.toMatchObject({ status: 403 })
    expect(read).toHaveBeenCalledOnce()
    expect(client.getQueryData(key)).toEqual({ count: 7 })
    client.clear()
  })
  it('retries a transient read only once', async () => {
    const client = createQueryClient()
    const read = vi.fn().mockRejectedValue(new ApiError(503, 'unavailable'))
    await expect(client.fetchQuery({ queryKey: ['synthetic'], queryFn: read })).rejects.toMatchObject({ status: 503 })
    expect(read).toHaveBeenCalledTimes(2)
    client.clear()
  })
  it('coalesces visibility and online recovery, skips hidden or locked sessions and cleans listeners', async () => {
    vi.useFakeTimers()
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
    const client = createQueryClient()
    const invalidate = vi.spyOn(client, 'invalidateQueries').mockResolvedValue(undefined)
    let canRead = true
    const unbind = bindQueryRecovery(client, () => canRead)
    window.dispatchEvent(new Event('online')); document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(100)
    expect(invalidate).toHaveBeenCalledTimes(1)
    expect(invalidate).toHaveBeenCalledWith({ type: 'active' })
    visibility.mockReturnValue('hidden'); window.dispatchEvent(new Event('online'))
    visibility.mockReturnValue('visible'); canRead = false; window.dispatchEvent(new Event('online'))
    await vi.advanceTimersByTimeAsync(100)
    expect(invalidate).toHaveBeenCalledTimes(1)
    canRead = true; window.dispatchEvent(new Event('online')); unbind()
    await vi.advanceTimersByTimeAsync(100)
    window.dispatchEvent(new Event('online')); await vi.advanceTimersByTimeAsync(100)
    expect(invalidate).toHaveBeenCalledTimes(1)
    client.clear()
  })
})
