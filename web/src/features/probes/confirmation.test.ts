import { describe, expect, it, vi } from 'vitest'
import { ApiError } from '../../shared/api/transport'
import { createConfirmation } from './confirmation'
function deferred<T>() { let resolve!: (value: T) => void; const promise = new Promise<T>(done => { resolve = done }); return { promise, resolve } }
describe('mutation acceptance and canonical confirmation', () => {
  it('never resubmits an accepted mutation when its canonical GET fails', async () => {
    const confirmation = createConfirmation<string>(); const write = vi.fn(async () => 'saved-id'); const read = vi.fn().mockRejectedValueOnce(new ApiError(0,'network_error')).mockResolvedValueOnce(undefined)
    expect(await confirmation.submit(write,read)).toBe(false)
    expect(confirmation.state.value).toBe('accepted')
    await confirmation.submit(write,read)
    expect(write).toHaveBeenCalledTimes(1)
    expect(await confirmation.reconcile(read)).toBe(true)
    expect(confirmation.state.value).toBe('confirmed')
    expect(read).toHaveBeenLastCalledWith('saved-id')
  })
  it('preserves conflict versus ambiguous network outcome and blocks fresh duplicate writes', async () => {
    const conflict = createConfirmation<string>(); const read = vi.fn()
    await conflict.submit(async () => { throw new ApiError(409,'revision_conflict') },read)
    expect(conflict.state.value).toBe('conflict'); expect(read).not.toHaveBeenCalled()
    const uncertain = createConfirmation<string>(); const write = vi.fn(async () => { throw new ApiError(0,'network_error') })
    await uncertain.submit(write,read); await uncertain.submit(write,read)
    expect(uncertain.state.value).toBe('uncertain'); expect(write).toHaveBeenCalledTimes(1)
  })
  it.each<[number, string]>([
    [408, 'request_timeout'], [499, 'client_closed_request'], [200, 'invalid_response'],
    [422, 'invalid_response'], [0, 'network_error'], [503, 'unavailable'],
  ])('keeps ambiguous write %s/%s locked without replay', async (status, code) => {
    const confirmation = createConfirmation<string>()
    const write = vi.fn(async () => { throw new ApiError(status, code) })
    const read = vi.fn()
    expect(await confirmation.submit(write, read)).toBe(false)
    expect(confirmation.state.value).toBe('uncertain')
    expect(await confirmation.submit(write, read)).toBe(false)
    expect(write).toHaveBeenCalledTimes(1); expect(read).not.toHaveBeenCalled()
  })
  it('allows correction after a definitive validation rejection', async () => {
    const confirmation = createConfirmation<string>()
    const write = vi.fn().mockRejectedValueOnce(new ApiError(422, 'validation_error')).mockResolvedValueOnce('saved-id')
    const read = vi.fn().mockResolvedValue(undefined)
    expect(await confirmation.submit(write, read)).toBe(false)
    expect(confirmation.state.value).toBe('rejected')
    expect(await confirmation.submit(write, read)).toBe(true)
    expect(write).toHaveBeenCalledTimes(2); expect(read).toHaveBeenCalledWith('saved-id')
  })
  it('does not adopt late write results after session cleanup', async () => {
    const confirmation = createConfirmation<string>(); const pending = deferred<string>(); const read = vi.fn()
    const job = confirmation.submit(() => pending.promise,read)
    confirmation.reset(); pending.resolve('old-session-id'); await job
    expect(confirmation.state.value).toBe('idle'); expect(read).not.toHaveBeenCalled()
  })
})
