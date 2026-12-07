import { describe, expect, it, vi } from 'vitest'
import { ApiError, createApi } from '../../shared/api/transport'
import { connectionSettings, probeSettings, filterSettings, fetchPayload, checkFetch, validSchedule, KINDS } from './models'
const response = (data: unknown, status = 200) => new Response(JSON.stringify({ data }), { status })
const fetchSnapshot = { mode: 'proxy', effective_mode: 'proxy', effective_source: 'settings', configured_proxy_endpoint: 'http://proxy.example:7890', effective_proxy_endpoint: 'http://proxy.example:7890', credentials_present: true, effective_credentials_present: true }
function harness() { const fetcher = vi.fn<typeof fetch>(); const api = createApi({ fetcher, credentials: () => ({ epoch: 1, bearer: null, csrf: null }), onUnauthorized: vi.fn() }); return { fetcher, api } }
describe('independent configuration endpoints', () => {
  it('omits absent replacement credentials, only clears explicitly and redacts returned endpoint userinfo', () => {
    expect(fetchPayload({ mode: 'direct', replacement: '', clear: false })).toEqual({ mode: 'direct' })
    expect(fetchPayload({ mode: 'environment', replacement: '', clear: false })).toEqual({ mode: 'environment' })
    expect(fetchPayload({ mode: 'proxy', replacement: ' http://synthetic:secret@proxy.example:7890 ', clear: false })).toEqual({ mode: 'proxy', proxy_url: 'http://synthetic:secret@proxy.example:7890' })
    expect(fetchPayload({ mode: 'direct', replacement: 'ignored', clear: true })).toEqual({ mode: 'direct', clear_proxy_url: true })
    expect(checkFetch({ ...fetchSnapshot, effective_proxy_endpoint: 'http://synthetic:secret@proxy.example:7890/private?token=synthetic' }).effective_proxy_endpoint).toBe('http://proxy.example:7890')
  })
  it('saves public base URL independently and uses canonical GET response, never an optimistic draft', async () => {
    const { fetcher, api } = harness(), models = connectionSettings(api), m = models.publicURL
    fetcher.mockResolvedValueOnce(response({ public_base_url: '' })); await m.load(); m.draft.value.public_base_url = 'https://synthetic.example/'
    fetcher.mockResolvedValueOnce(response({ public_base_url: 'https://synthetic.example' })).mockResolvedValueOnce(response({ public_base_url: 'https://synthetic.example' })); await m.save()
    expect(fetcher.mock.calls.map(([path]) => path)).toEqual(Array(3).fill('/api/v1/settings/public-base-url'))
    expect(m.draft.value.public_base_url).toBe('https://synthetic.example'); expect(m.notice.value).toBe('saved'); expect(models.fetch.saved.value).toBeNull()
  })
  it('preserves 409 input and read failures, with no fake save', async () => {
    const { fetcher, api } = harness(), m = connectionSettings(api).fetch
    fetcher.mockResolvedValueOnce(response(fetchSnapshot)); await m.load(); m.draft.value.replacement = 'http://synthetic:secret@replacement.example'; m.draft.value.mode = 'direct'
    fetcher.mockResolvedValueOnce(response({}, 409)); await m.save()
    expect(m.error.value).toBe('conflict'); expect(m.draft.value.replacement).toContain('replacement.example'); expect(m.dirty.value).toBe(true); expect(m.accepted.value).toBe(false)
    fetcher.mockRejectedValueOnce(new Error('offline')); await m.load(); expect(m.draft.value.mode).toBe('direct'); expect(m.saved.value?.mode).toBe('proxy')
  })
  it('blocks repeated writes after accepted but failed read and confirms by GET only', async () => {
    const { fetcher, api } = harness(), m = probeSettings(api).timeout
    fetcher.mockResolvedValueOnce(response({ probe_timeout_seconds: 5 })); await m.load(); m.draft.value.probe_timeout_seconds = 7
    fetcher.mockResolvedValueOnce(response({ probe_timeout_seconds: 7 })).mockRejectedValueOnce(new Error('offline')); await m.save()
    expect(m.accepted.value).toBe(true); expect(m.error.value).toBe('accepted'); await m.save(); expect(fetcher).toHaveBeenCalledTimes(3)
    fetcher.mockResolvedValueOnce(response({ probe_timeout_seconds: 7 })); await m.confirmSave()
    expect(fetcher.mock.calls[3]?.[1]?.method).toBe('GET'); expect(m.notice.value).toBe('saved'); expect(m.dirty.value).toBe(false)
  })
  it.each([
    new ApiError(408, 'http_error'), new ApiError(499, 'http_error'),
    new ApiError(422, 'invalid_response'), new ApiError(422, 'network_error'),
    new DOMException('Synthetic cancellation', 'AbortError'), new Error('Synthetic unknown write outcome'),
  ])('keeps an uncertain endpoint write GET-only for %s', async failure => {
    const { fetcher, api } = harness(), m = probeSettings(api).timeout
    fetcher.mockResolvedValueOnce(response({ probe_timeout_seconds: 5 })); await m.load(); m.draft.value.probe_timeout_seconds = 7
    const put = vi.spyOn(api, 'put').mockRejectedValueOnce(failure)
    await m.save(); expect(m.accepted.value).toBe(true); expect(m.error.value).toBe('accepted'); expect(m.draft.value.probe_timeout_seconds).toBe(7)
    await m.save(); expect(put).toHaveBeenCalledTimes(1); expect(fetcher).toHaveBeenCalledTimes(1)
    fetcher.mockResolvedValueOnce(response({ probe_timeout_seconds: 7 })); await m.confirmSave()
    expect(fetcher.mock.calls[1]?.[1]?.method).toBe('GET'); expect(m.serverCopy.value?.probe_timeout_seconds).toBe(7); expect(m.accepted.value).toBe(true)
    m.adoptServer(); expect(m.accepted.value).toBe(false); expect(m.saved.value?.probe_timeout_seconds).toBe(7)
  })
  it('quarantines a dispatched write when the shared epoch changes without draft cleanup', async () => {
    let epoch = 1, finish!: (response: Response) => void
    const fetcher = vi.fn<typeof fetch>().mockResolvedValueOnce(response({ probe_timeout_seconds: 5 })).mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const api = createApi({ fetcher, credentials: () => ({ epoch, bearer: null, csrf: null }), onUnauthorized: vi.fn() }), m = probeSettings(api).timeout
    await m.load(); m.draft.value.probe_timeout_seconds = 7
    const saving = m.save(); epoch++; finish(response({ probe_timeout_seconds: 7 })); await saving
    expect(m.accepted.value).toBe(true); expect(m.draft.value.probe_timeout_seconds).toBe(7); expect(m.saved.value?.probe_timeout_seconds).toBe(5)
    await m.save(); expect(fetcher).toHaveBeenCalledTimes(2)
  })
  it('keeps a changed server copy separate from the draft after an accepted write', async () => {
    const { fetcher, api } = harness(), m = probeSettings(api).timeout
    fetcher.mockResolvedValueOnce(response({ probe_timeout_seconds: 5 })); await m.load(); m.draft.value.probe_timeout_seconds = 7
    fetcher.mockResolvedValueOnce(response({ probe_timeout_seconds: 7 })).mockResolvedValueOnce(response({ probe_timeout_seconds: 9 })); await m.save()
    expect(m.error.value).toBe('reviewAccepted'); expect(m.draft.value.probe_timeout_seconds).toBe(7); expect(m.accepted.value).toBe(true)
    m.adoptServer(); expect(m.draft.value.probe_timeout_seconds).toBe(9); expect(m.accepted.value).toBe(false)
  })
  it('enforces all six schedule intervals and at least one kind without interpreting next due as expiry', async () => {
    const { fetcher, api } = harness(), m = probeSettings(api).schedule
    const schedule = { enabled: true, kinds: ['baseline'], kind_intervals_seconds: Object.fromEntries(KINDS.map(k => [k, 3600])), next_due_at: '2026-12-07T00:00:00Z', generation: 2, updated_at: '2026-12-06T00:00:00Z' }
    fetcher.mockResolvedValueOnce(response(schedule)); await m.load(); expect(validSchedule(m.draft.value)).toBe(true)
    m.draft.value.kinds = []; expect(validSchedule(m.draft.value)).toBe(false); m.draft.value.kinds = ['baseline']; m.draft.value.kind_intervals_seconds.speed = 59; expect(validSchedule(m.draft.value)).toBe(false)
    expect(m.saved.value?.next_due_at).toBe(schedule.next_due_at)
  })
  it('uses the shared filter shape, retains invalid drafts, removes deprecated freshness on save', async () => {
    const { fetcher, api } = harness(), m = filterSettings(api), c = { field: 'probe_verdict', op: 'equals', value: 'available', probe_kind: 'baseline', freshness_seconds: 60 }
    fetcher.mockResolvedValueOnce(response({ spec: { conditions: [c] }, empty_fallback_pass: true })); await m.load()
    m.draft.value.spec.conditions[0]!.value = ''; expect(m.dirty.value).toBe(true); m.draft.value.spec.conditions[0]!.value = 'available'
    const normalized = { ...c, freshness_seconds: undefined }; const saved = { spec: { conditions: [normalized] }, empty_fallback_pass: true }
    fetcher.mockResolvedValueOnce(response(saved)).mockResolvedValueOnce(response(saved)); await m.save()
    expect(JSON.parse(String(fetcher.mock.calls[1]?.[1]?.body)).spec.conditions[0].freshness_seconds).toBeUndefined(); expect(m.notice.value).toBe('saved')
  })
  it.each([false, true])('normalizes the API null conditions empty state without changing fallback %s, including save/readback', async fallback => {
    const { fetcher, api } = harness(), m = filterSettings(api)
    const empty = { spec: { conditions: null }, empty_fallback_pass: fallback }
    fetcher.mockResolvedValueOnce(response(empty)); await m.load()
    expect(m.error.value).toBe(''); expect(m.saved.value?.spec.conditions).toEqual([])
    expect(m.draft.value).toEqual({ spec: { conditions: [] }, empty_fallback_pass: fallback })
    fetcher.mockResolvedValueOnce(response(empty)).mockResolvedValueOnce(response({ ...empty, spec: { conditions: [] } })); await m.save()
    expect(JSON.parse(String(fetcher.mock.calls[1]?.[1]?.body))).toEqual({ spec: { conditions: [] }, empty_fallback_pass: fallback })
    expect(m.notice.value).toBe('saved'); expect(m.accepted.value).toBe(false)
  })
  it.each([
    undefined, null, {}, { spec: null, empty_fallback_pass: false },
    { spec: {}, empty_fallback_pass: false }, { spec: { conditions: {} }, empty_fallback_pass: false },
    { spec: { conditions: [null] }, empty_fallback_pass: false },
    { spec: { conditions: [{ field: 'protocol', op: 'equals' }] }, empty_fallback_pass: false },
    { spec: { conditions: null } }, { spec: { conditions: null }, empty_fallback_pass: 'false' },
  ])('keeps malformed filter responses as failures rather than inventing empty settings: %j', async malformed => {
    const { fetcher, api } = harness(), m = filterSettings(api)
    fetcher.mockResolvedValueOnce(response({ spec: { conditions: [] }, empty_fallback_pass: false })); await m.load()
    m.draft.value.empty_fallback_pass = true
    fetcher.mockResolvedValueOnce(response(malformed)); await m.load()
    expect(m.error.value).toBe('failed'); expect(m.saved.value?.empty_fallback_pass).toBe(false)
    expect(m.draft.value.empty_fallback_pass).toBe(true); expect(m.dirty.value).toBe(true)
  })
  it('recovers a real filter read failure by GET of the null empty state, never by an implicit write', async () => {
    const { fetcher, api } = harness(), m = filterSettings(api)
    fetcher.mockResolvedValueOnce(response({}, 503)); await m.load()
    expect(m.error.value).toBe('failed'); expect(m.saved.value).toBeNull()
    await m.save(); expect(fetcher).toHaveBeenCalledTimes(1)
    fetcher.mockResolvedValueOnce(response({ spec: { conditions: null }, empty_fallback_pass: false })); await m.load()
    expect(m.error.value).toBe(''); expect(m.saved.value?.spec.conditions).toEqual([])
    expect(m.draft.value.empty_fallback_pass).toBe(false)
    expect(fetcher.mock.calls.every(([, init]) => init?.method === 'GET')).toBe(true)
  })
  it('treats only defined optional-filter 404 as empty and discards late private reads', async () => {
    const { fetcher, api } = harness(), m = filterSettings(api)
    fetcher.mockResolvedValueOnce(response({}, 404)); await m.load(); expect(m.draft.value.spec.conditions).toEqual([])
    let finish!: (value: Response) => void; fetcher.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const pending = m.load(); m.clear(); finish(response({ spec: { conditions: [] }, empty_fallback_pass: false })); await pending
    expect(m.saved.value).toBeNull(); expect(m.draft.value.empty_fallback_pass).toBe(true)
  })
})
