// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest'
import { createVisibilityPoller } from './visibilityPoller'

afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks() })

it('discovers idle-page work, waits for completion and pauses when hidden', async () => {
  vi.useFakeTimers()
  let visible = true
  vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() => visible ? 'visible' : 'hidden')
  let finish!: () => void
  const refresh = vi.fn(() => new Promise<void>(resolve => { finish = resolve }))
  const poller = createVisibilityPoller(refresh, () => 10000)
  poller.start()
  try {
    await vi.advanceTimersByTimeAsync(10000)
    expect(refresh).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(30000)
    expect(refresh).toHaveBeenCalledTimes(1)
    finish()
    await Promise.resolve()
    visible = false
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(20000)
    expect(refresh).toHaveBeenCalledTimes(1)
    visible = true
    document.dispatchEvent(new Event('visibilitychange'))
    expect(refresh).toHaveBeenCalledTimes(2)
    poller.stop()
    finish()
    await Promise.resolve()
    await vi.advanceTimersByTimeAsync(20000)
    expect(refresh).toHaveBeenCalledTimes(2)
  } finally { poller.stop() }
})

it('recovers after read failure without leaving a detached timer on stop', async () => {
  vi.useFakeTimers()
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible')
  const refresh = vi.fn().mockRejectedValueOnce(new Error('offline')).mockResolvedValue(undefined)
  const poller = createVisibilityPoller(refresh, () => 2000)
  poller.start()
  try {
    await vi.advanceTimersByTimeAsync(4000)
    expect(refresh).toHaveBeenCalledTimes(2)
    poller.stop()
    await vi.advanceTimersByTimeAsync(10000)
    expect(refresh).toHaveBeenCalledTimes(2)
  } finally { poller.stop() }
})
