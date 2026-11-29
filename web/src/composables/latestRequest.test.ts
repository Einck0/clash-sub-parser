import { describe, expect, it, vi } from 'vitest'
import { createLatestRequest } from './latestRequest'

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: Error) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}

describe('latest read ownership', () => {
  it('coalesces identical in-flight reads, not settled values', async () => {
    const gate = createLatestRequest<number>()
    const pending = deferred<number>()
    const read = vi.fn(() => pending.promise)
    const first = gate.run('page-1', read)
    expect(gate.run('page-1', read)).toBe(first)
    expect(read).toHaveBeenCalledTimes(1)
    pending.resolve(1)
    await first
    await gate.run('page-1', read)
    expect(read).toHaveBeenCalledTimes(2)
  })

  it('supersedes a read after mutation and ignores older completion/error', async () => {
    const gate = createLatestRequest<void>()
    const old = deferred<number>()
    let value = 0
    const first = gate.run('same', async current => { const result = await old.promise; if (current()) value = result })
    await gate.run('same', async current => { if (current()) value = 2 }, true)
    old.resolve(1)
    await first
    expect(value).toBe(2)
    const failed = gate.run('same', () => Promise.reject(new Error('offline')))
    await expect(failed).rejects.toThrow('offline')
    await gate.run('same', async () => { value = 3 })
    expect(value).toBe(3)
  })

  it('invalidates late writes on owner disposal', async () => {
    const gate = createLatestRequest<void>()
    const pending = deferred<void>()
    const publish = vi.fn()
    const first = gate.run('first', async current => { await pending.promise; if (current()) publish() })
    gate.invalidate()
    pending.resolve()
    await first
    expect(publish).not.toHaveBeenCalled()
  })
})
