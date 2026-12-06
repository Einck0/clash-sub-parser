import { describe, expect, it, vi } from 'vitest'
import { ApiError, type Api } from '../../shared/api/transport'
import { createProbeController, scheduleKinds, validatePlan } from './controller'
const detail = (id: string,eligible = true) => ({ node: { logical_id: id,display_name: id,protocol: 'ss',active: true,probe_eligibility: { eligible,reason: eligible ? 'eligible' : 'out_of_inventory' } } })
function apiFixture(get = vi.fn(),post = vi.fn()) { return { get,post,patch: vi.fn(),put: vi.fn(),delete: vi.fn() } as unknown as Api }
function deferred<T>() { let resolve!: (value: T) => void; const promise = new Promise<T>(done => { resolve = done }); return { promise,resolve } }
describe('new probe execution consumer', () => {
  it('atomically refuses an ineligible explicit selection and keeps every selected identity', async () => {
    const get = vi.fn(async (path: string) => detail(path.endsWith('/a') ? 'a' : 'b',path.endsWith('/a'))); const post = vi.fn(); const controller = createProbeController(apiFixture(get,post),vi.fn())
    const ids = ['a','b']; await controller.submit({ target: 'selected',ids,kinds: ['baseline'] })
    expect(post).not.toHaveBeenCalled(); expect(controller.error.value).toBe('ineligible'); expect(controller.blockedIDs.value).toEqual(['b']); expect(ids).toEqual(['a','b'])
  })
  it('delegates all scope to the server rather than submitting loaded page identities', async () => {
    const get = vi.fn(); const post = vi.fn(async (_path: string, _body?: unknown, _options?: unknown) => ({ run_id: 'run-all',state: 'queued' })); const controller = createProbeController(apiFixture(get,post),vi.fn())
    await controller.submit({ target: 'all',ids: ['loaded-page-only'],kinds: ['geo'] })
    expect(get).not.toHaveBeenCalled(); expect(post.mock.calls[0]?.[1]).toMatchObject({ target: 'all',node_logical_ids: [],kinds: ['geo'] })
    expect(controller.runs[0]?.state).toBe('queued'); expect(controller.runs[0]?.readback).toBe('waiting')
  })
  it('preserves the exact idempotent request on ambiguous acceptance', async () => {
    const get = vi.fn(async () => detail('a')); const post = vi.fn().mockRejectedValueOnce(new ApiError(0,'network_error')).mockResolvedValueOnce({ run_id: 'accepted',state: 'queued' }); const controller = createProbeController(apiFixture(get,post),vi.fn())
    await controller.submit({ target: 'selected',ids: ['a'],kinds: ['baseline'] })
    await controller.submit({ target: 'selected',ids: ['other'],kinds: ['geo'] })
    expect(post).toHaveBeenCalledTimes(1)
    await controller.reconcile()
    expect(post.mock.calls[1]?.[1]).toEqual(post.mock.calls[0]?.[1]); expect(post.mock.calls[1]?.[2]).toEqual(post.mock.calls[0]?.[2]); expect(get).toHaveBeenCalledTimes(1)
    expect(controller.uncertain.value).toBe(false)
  })
  it('separates terminal execution from failed canonical fact readback', async () => {
    const get = vi.fn(async (path: string) => path.includes('/runs/') ? { id: 'run-a',state: 'succeeded' } : detail('a'))
    const readFacts = vi.fn().mockRejectedValueOnce(new ApiError(0,'network_error')).mockResolvedValueOnce(undefined)
    const controller = createProbeController(apiFixture(get,vi.fn(async () => ({ run_id: 'run-a',state: 'running' }))),readFacts)
    await controller.submit({ target: 'selected',ids: ['a'],kinds: ['baseline'] }); await controller.sync()
    expect(controller.runs[0]).toMatchObject({ state: 'succeeded',readback: 'failed' }); await controller.readback(controller.runs[0]!)
    expect(controller.runs[0]?.readback).toBe('confirmed')
  })
  it('does not submit after a session reset while admission GET is pending', async () => {
    const pending = deferred<unknown>(); const post = vi.fn(); const controller = createProbeController(apiFixture(vi.fn(() => pending.promise),post),vi.fn())
    const job = controller.submit({ target: 'selected',ids: ['a'],kinds: ['baseline'] }); controller.reset(); pending.resolve(detail('a')); await job
    expect(post).not.toHaveBeenCalled(); expect(controller.runs).toHaveLength(0)
  })
  it('keeps saved selected/all speed plans distinct from the dedicated speed action', async () => {
    const get = vi.fn(async (path: string) => detail(path.split('/').pop()!)); const post = vi.fn(async (_path: string,_body?: unknown,_options?: unknown) => ({ run_id: crypto.randomUUID(),state: 'queued' })); const controller = createProbeController(apiFixture(get,post),vi.fn())
    await controller.submit({ target: 'selected',ids: ['a','b'],kinds: ['ai','speed'] })
    expect(post.mock.calls[0]?.[1]).toEqual({ target: 'selected',config_revision: '',node_logical_ids: ['a','b'],kinds: ['ai','speed'] })
    await controller.submit({ target: 'all',ids: [],kinds: ['baseline','speed'] })
    expect(post.mock.calls[1]?.[1]).toEqual({ target: 'all',config_revision: '',node_logical_ids: [],kinds: ['baseline','speed'] })
    await controller.submit({ target: 'all',ids: [],kinds: ['speed'] })
    expect(post.mock.calls[2]?.[1]).not.toHaveProperty('manual_speed')
    await controller.submit({ target: 'selected',ids: ['a'],kinds: ['speed'],manualSpeed: true })
    expect(post.mock.calls[3]?.[1]).toMatchObject({ target: 'selected',node_logical_ids: ['a'],kinds: ['speed'],manual_speed: true })
  })
  it('does not infer the dedicated action from a selected speed-only configured plan', async () => {
    const post = vi.fn(async (_path: string,_body?: unknown,_options?: unknown) => ({ run_id: 'configured-speed',state: 'queued' }))
    const controller = createProbeController(apiFixture(vi.fn(async () => detail('a')),post),vi.fn())
    await controller.submit({ target: 'selected',ids: ['a'],kinds: ['speed'] })
    expect(post).toHaveBeenCalledTimes(1)
    expect(post.mock.calls[0]?.[1]).toEqual({ target: 'selected',config_revision: '',node_logical_ids: ['a'],kinds: ['speed'] })
  })
  it('rejects invalid dedicated speed intent before admission or mutation requests', async () => {
    const get = vi.fn(); const post = vi.fn(); const controller = createProbeController(apiFixture(get,post),vi.fn())
    for (const plan of [
      { target: 'all' as const,ids: [],kinds: ['speed' as const],manualSpeed: true },
      { target: 'selected' as const,ids: ['a','b'],kinds: ['speed' as const],manualSpeed: true },
      { target: 'selected' as const,ids: ['a'],kinds: ['baseline' as const,'speed' as const],manualSpeed: true },
    ]) {
      await controller.submit(plan); expect(controller.error.value).toBe('speedSingle'); expect(controller.submitting.value).toBe(false)
    }
    expect(get).not.toHaveBeenCalled(); expect(post).not.toHaveBeenCalled()
  })
  it('never substitutes schedule defaults and restricts only dedicated manual speed', () => {
    expect(() => scheduleKinds({})).toThrow(); expect(() => scheduleKinds({ kinds: ['unknown'] })).toThrow()
    expect(() => validatePlan({ target: 'all',ids: [],kinds: ['speed'],manualSpeed: true })).toThrow('speedSingle')
    expect(() => validatePlan({ target: 'selected',ids: ['a','b'],kinds: ['speed'],manualSpeed: true })).toThrow('speedSingle')
    expect(() => validatePlan({ target: 'selected',ids: ['a'],kinds: ['baseline','speed'],manualSpeed: true })).toThrow('speedSingle')
    expect(() => validatePlan({ target: 'selected',ids: ['a'],kinds: ['speed'],manualSpeed: true })).not.toThrow()
    expect(() => validatePlan({ target: 'all',ids: [],kinds: ['speed'] })).not.toThrow()
    expect(() => validatePlan({ target: 'selected',ids: ['a','b'],kinds: ['baseline','speed'] })).not.toThrow()
  })
})
