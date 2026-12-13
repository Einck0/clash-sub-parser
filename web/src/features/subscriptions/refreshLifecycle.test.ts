// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest'
import { effectScope } from 'vue'
import { api } from '../../api/client'
import { useSubscriptions, type SubscriptionRecord } from './useSubscriptions'
import { useChains } from '../chains/useChains'
import { useNodes } from '../nodes/useNodes'

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(yes => { resolve = yes })
  return { promise, resolve }
}
const source = { id: 'source', name: 'Source', revision: 'r1' } as SubscriptionRecord
afterEach(() => vi.restoreAllMocks())

it('coalesces repeated source reloads but rereads after an acknowledged write', async () => {
  const old = deferred<any>()
  const get = vi.spyOn(api, 'get').mockReturnValueOnce(old.promise).mockResolvedValue({ items: [{ ...source, name: 'Saved' }], total: 1 })
  vi.spyOn(api, 'patch').mockResolvedValue({})
  const state = useSubscriptions()
  const first = state.load()
  expect(state.load()).toBe(first)
  expect(get).toHaveBeenCalledTimes(1)
  await state.toggle(source)
  expect(get).toHaveBeenCalledTimes(2)
  old.resolve({ items: [source], total: 1 })
  await first
  expect(state.items.value[0]?.name).toBe('Saved')
  get.mockResolvedValueOnce(null)
  expect(await state.load()).toBe(false)
  expect(state.items.value[0]?.name).toBe('Saved')
  expect(state.error.value).toBeTruthy()
})

it('chain reread cannot overwrite a save and effects failure prevents all-success', async () => {
  const bindings = deferred<any>()
  const effects = deferred<any>()
  const get = vi.spyOn(api, 'get').mockImplementation((path: string) => {
    if (path.endsWith('/effects')) return effects.promise
    if (path.endsWith('/options')) return Promise.resolve({ nodes: [], groups: [], subscriptions: [] })
    return bindings.promise
  })
  const state = useChains()
  const first = state.loadBindings()
  expect(state.loadBindings()).toBe(first)
  state.onBindingSaved({ id: 'saved', enabled: true } as any, 'new-version')
  bindings.resolve({ bindings: [], version: 'old-version' })
  effects.resolve({ effects: [], nodes: [], version: 'new-version' })
  await first
  expect(state.bindings.value[0]?.id).toBe('saved')
  expect(state.configVersion.value).toBe('new-version')
  get.mockImplementation(async (path: string) => {
    if (path.endsWith('/effects')) throw new Error('effects offline')
    return path.endsWith('/options') ? {} : { bindings: state.bindings.value, version: 'new-version' }
  })
  expect(await state.loadAll()).toBe(false)
  expect(state.effectsError.value).toContain('effects offline')
})

it('node list keeps known activity when its initial pool read fails', async () => {
  vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
    if (path.endsWith('/pool')) throw new Error('offline')
    return { items: [{ logical_id: 'n', protocol: 'ss', active: true, probe_state: 'probing' }], page: 1, total: 1 }
  })
  const state = useNodes()
  await state.load()
  expect(state.items.value[0]?.probeState).toBe('probing')
  expect(state.poolError.value).toBeTruthy()
})

it('unmounted list owner ignores late responses', async () => {
  const response = deferred<any>()
  vi.spyOn(api, 'get').mockReturnValue(response.promise)
  const scope = effectScope()
  const state = scope.run(useSubscriptions)!
  const first = state.load()
  scope.stop()
  response.resolve({ items: [source], total: 1 })
  await first
  expect(state.items.value).toEqual([])
})
