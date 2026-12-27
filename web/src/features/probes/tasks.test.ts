import { describe, expect, it, vi } from 'vitest'
import { buildRun } from './tasks'
import { latest } from './reads'

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}

describe('selected probe run admission', () => {
  it('deduplicates targets and kinds and explicitly targets the selected IDs', () => {
    expect(buildRun(['a', 'b', 'a'], ['geo', 'ai', 'geo'], false)).toEqual({ target: 'selected', node_logical_ids: ['a', 'b'], kinds: ['geo', 'ai'], manual_speed: false })
    expect(buildRun(['a'], ['speed'], true)).toEqual({ target: 'selected', node_logical_ids: ['a'], kinds: ['speed'], manual_speed: true })
  })
  it('rejects empty or invalid selections and multi-target manual speed', () => {
    expect(() => buildRun([], ['geo'], false)).toThrow()
    expect(() => buildRun(['a'], [], false)).toThrow()
    expect(() => buildRun([''], ['geo'], false)).toThrow()
    expect(() => buildRun(['a'], ['invalid'], false)).toThrow()
    expect(() => buildRun(['a', 'b'], ['speed'], true)).toThrow()
  })
  it('counts the implicit baseline when enforcing the 10000 item plan limit', () => {
    const ids = Array.from({ length: 5001 }, (_, i) => `n${i}`)
    expect(buildRun(ids.slice(0, 5000), ['geo'], false).node_logical_ids).toHaveLength(5000)
    expect(() => buildRun(ids, ['geo'], false)).toThrow()
    expect(buildRun(ids, ['baseline'], false).node_logical_ids).toHaveLength(5001)
  })
})

describe('latest request', () => {
  it('aborts the previous read and ignores its late response and failure', async () => {
    const old = deferred<string>()
    const current = deferred<string>()
    const signals: AbortSignal[] = []
    const read = vi.fn((signal: AbortSignal) => { signals.push(signal); return signals.length === 1 ? old.promise : current.promise })
    const accept = vi.fn()
    const fail = vi.fn()
    const request = latest(read, accept, fail)
    const first = request.run()
    const second = request.run()
    expect(signals[0].aborted).toBe(true)
    current.resolve('current')
    await second
    old.resolve('old')
    await first
    expect(accept).toHaveBeenCalledOnce()
    expect(accept).toHaveBeenCalledWith('current')
    expect(fail).not.toHaveBeenCalled()
  })
  it('reports the latest timeout, ignores an older failure and accepts a successful retry', async () => {
    const old = deferred<string>()
    const current = deferred<string>()
    const retry = deferred<string>()
    const read = vi.fn().mockReturnValueOnce(old.promise).mockReturnValueOnce(current.promise).mockReturnValueOnce(retry.promise)
    const accept = vi.fn()
    const fail = vi.fn()
    const request = latest<string>(read, accept, fail)
    const first = request.run()
    const second = request.run()
    const timeout = new Error('timeout')
    current.reject(timeout)
    await second
    old.reject(new Error('old failure'))
    await first
    expect(fail).toHaveBeenCalledOnce()
    expect(fail).toHaveBeenCalledWith(timeout)
    const third = request.run()
    retry.resolve('recovered')
    await third
    expect(accept).toHaveBeenCalledWith('recovered')
  })
  it('ignores completion after stop', async () => {
    const pending = deferred<string>()
    const accept = vi.fn()
    const fail = vi.fn()
    const request = latest(() => pending.promise, accept, fail)
    const run = request.run()
    request.stop()
    pending.resolve('late')
    await run
    expect(accept).not.toHaveBeenCalled()
    expect(fail).not.toHaveBeenCalled()
  })
})
