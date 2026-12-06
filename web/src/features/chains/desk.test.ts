import { describe, expect, it, vi } from 'vitest'
import { ApiError, createApi } from '../../shared/api/transport'
import { createChainDesk, reference, type Binding, type Effects } from './desk'
const binding: Binding = { id: 'synthetic-binding', target_type: 'subscription', target_id: 'synthetic-source', dialer_type: 'node_group', dialer_id: 'synthetic-group', enabled: true, sort_order: 1, note: 'Synthetic note', revision: 1 }
const effects: Effects = { version: 'v1', effects: [{ binding_id: binding.id, target_count: 3, chain_count: 2, skip_count: 1, overridden_count: 0, chain_samples: ['Synthetic node'], skip_samples: ['Synthetic overlapping relay'], diagnostics: [{ code: 'chain_overlap_skipped', excluded_count: 1 }] }], nodes: [] }
const response = (data: unknown, status = 200) => new Response(JSON.stringify({ data }), { status })
function harness() { const fetcher = vi.fn<typeof fetch>(); const api = createApi({ fetcher, credentials: () => ({ epoch: 1, bearer: null, csrf: null }), onUnauthorized: vi.fn() }); return { fetcher, api, m: createChainDesk(api) } }
describe('new chain desk behavior', () => {
  it('loads independent facts and distinguishes failed candidates from missing references', async () => {
    const { fetcher, m } = harness()
    fetcher.mockResolvedValueOnce(response({ version: 'v1', bindings: [binding] })).mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce(response(effects))
    await m.load(); await m.loadOptions(); await m.loadEffects()
    expect(m.config.value?.bindings).toEqual([binding]); expect(m.effects.value?.effects[0]?.skip_count).toBe(1)
    expect(reference('node', 'absent', m.options.value, m.optionsVerified.value).state).toBe('unverified')
    fetcher.mockResolvedValueOnce(response({ nodes: [], groups: [], subscriptions: [] })); await m.loadOptions()
    expect(reference('node', 'absent', m.options.value, m.optionsVerified.value).state).toBe('missing')
    expect(m.effects.value).toEqual(effects)
  })
  it('sends exact draft plus config version to preview, including enable/order/note', async () => {
    const { fetcher, m } = harness(); fetcher.mockResolvedValueOnce(response({ version: 'v1', bindings: [binding] })); await m.load(); m.edit(binding)
    m.draft.value!.sort_order = 8; m.draft.value!.note = 'Changed'; m.draft.value!.enabled = false
    fetcher.mockResolvedValueOnce(response(effects)); await m.previewDraft()
    expect(JSON.parse(String(fetcher.mock.calls[1]?.[1]?.body))).toEqual({ config_version: 'v1', binding: { ...binding, enabled: false, sort_order: 8, note: 'Changed' } })
    expect(m.previewStale.value).toBe(false); m.draft.value!.note = 'Later'; expect(m.previewStale.value).toBe(true)
  })
  it('does not let delayed pre-mutation reload v1 replace confirmed v2; candidates remain independent', async () => {
    const { fetcher, m } = harness(), updated = { ...binding, note: 'Confirmed newer note', revision: 2 }
    fetcher.mockResolvedValueOnce(response({ version: 'v1', bindings: [binding] })); await m.load(); m.edit(binding); m.draft.value!.note = updated.note
    let finishReload!: (value: Response) => void, finishOptions!: (value: Response) => void
    fetcher.mockImplementationOnce(() => new Promise(resolve => { finishReload = resolve }))
      .mockImplementationOnce(() => new Promise(resolve => { finishOptions = resolve }))
      .mockResolvedValueOnce(response({ version: 'v2', binding: updated }))
      .mockResolvedValueOnce(response({ version: 'v2', bindings: [updated] }))
      .mockResolvedValueOnce(response({ ...effects, version: 'v2' }))
    const oldRead = m.load(), optionsRead = m.loadOptions()
    await m.save(); expect(m.config.value?.version).toBe('v2'); expect(m.notice.value).toBe('saved')
    finishReload(response({ version: 'v1', bindings: [binding] })); await oldRead
    expect(m.config.value?.version).toBe('v2'); expect(m.config.value?.bindings[0]?.note).toBe(updated.note); expect(m.loading.value).toBe(false)
    finishOptions(response({ nodes: [{ id: 'synthetic-node', name: 'Candidate returned independently' }], groups: [], subscriptions: [] })); await optionsRead
    expect(m.options.value?.nodes[0]?.name).toBe('Candidate returned independently'); expect(m.optionsVerified.value).toBe(true)
    expect(m.effects.value?.version).toBe('v2'); m.edit(m.config.value!.bindings[0]); expect(m.draftVersion.value).toBe('v2')
  })
  it('invalidates an earlier successful preview when unchanged-input refresh fails with 422', async () => {
    const { fetcher, m } = harness(); fetcher.mockResolvedValueOnce(response({ version: 'v1', bindings: [binding] })); await m.load(); m.edit(binding)
    fetcher.mockResolvedValueOnce(response(effects)); await m.previewDraft()
    expect(m.preview.value?.effects[0]?.chain_count).toBe(2); expect(m.previewStale.value).toBe(false)
    let finish!: (value: Response) => void
    fetcher.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const retry = m.previewDraft(); expect(m.preview.value).toBeNull()
    finish(new Response(JSON.stringify({ error: { code: 'chain_reference_missing' } }), { status: 422 })); await retry
    expect(m.error.value).toBe('rejected'); expect(m.errorCode.value).toBe('chain_reference_missing'); expect(m.preview.value).toBeNull()
    expect(m.config.value?.version).toBe('v1'); expect(m.draft.value).toEqual(binding)
    expect(fetcher.mock.calls[1]?.[1]?.body).toBe(fetcher.mock.calls[2]?.[1]?.body)
  })
  it('allows disabling invalid references and confirms updates with canonical list before success', async () => {
    const { fetcher, m } = harness(), updated = { ...binding, enabled: false, revision: 2 }
    fetcher.mockResolvedValueOnce(response({ version: 'v1', bindings: [binding] })); await m.load(); m.edit(binding); m.draft.value!.enabled = false
    fetcher.mockResolvedValueOnce(response({ version: 'v2', binding: updated })).mockResolvedValueOnce(response({ version: 'v2', bindings: [updated] })).mockResolvedValueOnce(response({ ...effects, version: 'v2' }))
    await m.save(); expect(JSON.parse(String(fetcher.mock.calls[1]?.[1]?.body))).toMatchObject({ config_version: 'v1', expected_revision: 1, binding: { enabled: false } })
    expect(m.notice.value).toBe('saved'); expect(m.draft.value).toBeNull(); expect(m.config.value?.version).toBe('v2')
  })
  it('retains a real 422 and 409 draft without calling it successful', async () => {
    const { fetcher, m } = harness(); fetcher.mockResolvedValueOnce(response({ version: 'v1', bindings: [binding] })); await m.load(); m.edit(binding); m.draft.value!.note = 'Retain'
    fetcher.mockResolvedValueOnce(new Response(JSON.stringify({ error: { code: 'chain_cycle' } }), { status: 422 })); await m.save()
    expect(m.error.value).toBe('rejected'); expect(m.errorCode.value).toBe('chain_cycle'); expect(m.notice.value).toBe(''); expect(m.draft.value?.note).toBe('Retain')
    fetcher.mockResolvedValueOnce(response({}, 409)); await m.save(); expect(m.conflict.value).toBe(true)
    fetcher.mockResolvedValueOnce(response({ version: 'v2', bindings: [{ ...binding, note: 'Other author', revision: 2 }] })); await m.compareServer(); m.rebase('local')
    expect(m.draft.value?.note).toBe('Retain'); expect(m.draft.value?.revision).toBe(2); expect(m.draftVersion.value).toBe('v2'); expect(m.conflict.value).toBe(false); expect(m.dirty.value).toBe(true)
  })
  it('sends DELETE body revision guards and never repeats accepted delete after failed read', async () => {
    const { fetcher, m } = harness(); fetcher.mockResolvedValueOnce(response({ version: 'v1', bindings: [binding] })); await m.load(); m.edit(binding)
    fetcher.mockResolvedValueOnce(response({ version: 'v2' })).mockRejectedValueOnce(new Error('offline')); await m.save(true)
    expect(fetcher.mock.calls[1]?.[1]?.method).toBe('DELETE'); expect(JSON.parse(String(fetcher.mock.calls[1]?.[1]?.body))).toEqual({ config_version: 'v1', expected_revision: 1 })
    expect(m.accepted.value).toBe(true); await m.save(true); expect(fetcher).toHaveBeenCalledTimes(3)
    fetcher.mockResolvedValueOnce(response({ version: 'v2', bindings: [] })).mockResolvedValueOnce(response({ version: 'v2', effects: [], nodes: [] })); await m.confirmSave()
    expect(fetcher.mock.calls.filter(([, init]) => init?.method === 'DELETE')).toHaveLength(1); expect(m.accepted.value).toBe(false); expect(m.config.value?.bindings).toEqual([])
  })
  it('creates without an invented ID and blocks duplicate create after malformed success', async () => {
    const { fetcher, m } = harness(); fetcher.mockResolvedValueOnce(response({ version: 'v1', bindings: [] })); await m.load(); m.edit()
    m.draft.value!.target_id = 'source'; m.draft.value!.dialer_id = 'hop'; fetcher.mockResolvedValueOnce(response({})); await m.save()
    expect(JSON.parse(String(fetcher.mock.calls[1]?.[1]?.body)).binding.id).toBe(''); expect(m.accepted.value).toBe(true)
    await m.save(); expect(fetcher).toHaveBeenCalledTimes(2)
  })
  it.each([
    new ApiError(408, 'http_error'), new ApiError(499, 'http_error'),
    new ApiError(422, 'invalid_response'), new ApiError(422, 'network_error'),
    new DOMException('Synthetic cancellation', 'AbortError'), new Error('Synthetic unknown write outcome'),
  ])('keeps an uncertain chain write GET-only for %s', async failure => {
    const { fetcher, api, m } = harness()
    fetcher.mockResolvedValueOnce(response({ version: 'v1', bindings: [binding] })); await m.load(); m.edit(binding); m.draft.value!.note = 'Retained uncertain input'
    const put = vi.spyOn(api, 'put').mockRejectedValueOnce(failure)
    await m.save(); expect(m.accepted.value).toBe(true); expect(m.error.value).toBe('accepted'); expect(m.draft.value?.note).toBe('Retained uncertain input')
    await m.save(); expect(put).toHaveBeenCalledTimes(1); expect(fetcher).toHaveBeenCalledTimes(1)
    fetcher.mockResolvedValueOnce(response({ version: 'v2', bindings: [{ ...binding, note: 'Retained uncertain input', revision: 2 }] })); await m.confirmSave()
    expect(fetcher.mock.calls[1]?.[1]?.method).toBe('GET'); expect(m.accepted.value).toBe(true); expect(m.error.value).toBe('reviewAccepted')
    fetcher.mockResolvedValueOnce(response({ ...effects, version: 'v2' })); m.adoptServer(); expect(m.accepted.value).toBe(false); expect(m.config.value?.version).toBe('v2')
    expect(put).toHaveBeenCalledTimes(1)
  })
  it('prevents a late candidates response from restoring cleared session data', async () => {
    const { fetcher, m } = harness(); let finish!: (value: Response) => void; fetcher.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const request = m.loadOptions(); m.clear(); finish(response({ nodes: [{ id: 'old', name: 'Old session' }], subscriptions: [], groups: [] })); await request
    expect(m.options.value).toBeNull(); expect(m.optionsLoading.value).toBe(false)
  })
})
