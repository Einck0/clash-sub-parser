import { beforeEach, describe, expect, it, vi } from 'vitest'
import { api, ApiError } from '@/api/client'
import { createEditor } from './editor'
import { parse } from './document'

vi.mock('@/api/client', () => {
  class ApiError extends Error {
    status: number
    code: string
    constructor(status: number, code = 'error', message = code) {
      super(message)
      this.status = status
      this.code = code
    }
  }
  return { api: { get: vi.fn(), post: vi.fn(), put: vi.fn() }, ApiError, errorText: () => 'error' }
})

const path = '/api/v1/settings/dns'
const original = 'enable: true\nnameserver: [system]\ncustom: { keep: true }\n'
const probe = { state: 'not_started', source: 'default', settings_revision: 0, generation: null, node_source: 'auto', bootstrap_source: 'auto', diagnostics: [], active_fields: [], export_only_fields: [], target_resolution: 'auto' }
const settings = (revision: number, raw = original, enabled = true) => ({ enabled, raw_yaml: raw, revision, updated_at: null, source: revision ? 'saved' : 'default', config: {}, probe })
const validated = (raw: string) => ({ raw_yaml: raw, config: {}, probe: { ...probe, source: 'draft' } })
const deferred = <T>() => {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(r => { resolve = r })
  return { promise, resolve }
}
const calls = (mock: { mock: { calls: unknown[][] } }) => mock.mock.calls

beforeEach(() => {
  vi.resetAllMocks()
  vi.mocked(api.get).mockResolvedValue(settings(0))
  vi.mocked(api.post).mockImplementation((_path, body) => Promise.resolve(validated(String((body as { raw_yaml?: string } | undefined)?.raw_yaml ?? original))))
  vi.mocked(api.put).mockResolvedValue(settings(1))
})

describe('DNS editor transaction', () => {
  it('blocks saving a merged domain list under a locally changed rule mode', async () => {
    const base = 'enhanced-mode: fake-ip\nfake-ip-filter-mode: blacklist\nfake-ip-filter: []\n'
    const remote = 'enhanced-mode: fake-ip\nfake-ip-filter-mode: blacklist\nfake-ip-filter:\n  - "+.lan"\n'
    vi.mocked(api.get)
      .mockResolvedValueOnce(settings(1, base))
      .mockResolvedValueOnce(settings(2, remote))
    vi.mocked(api.put).mockRejectedValueOnce(new ApiError(409, 'conflict', 'conflict'))

    const editor = createEditor()
    await editor.load()
    editor.patch('fake-ip-filter-mode', 'rule')
    await editor.save()
    expect(api.put).toHaveBeenCalledTimes(1)
    expect(editor.conflict.value?.keys).toEqual([])
    await editor.merge(new Map())
    expect(editor.doc.value?.get('fake-ip-filter-mode')).toBe('rule')
    expect(editor.doc.value?.get('fake-ip-filter')).toEqual(['+.lan'])
    expect(editor.preview.value).toBeUndefined()
    expect(editor.filterError.value).toBeTruthy()
    await editor.save()
    expect(api.put).toHaveBeenCalledTimes(1)
  })
  it('loads default revision, validates the authoritative disabled toggle, writes and reads back', async () => {
    const editor = createEditor()
    await editor.load()
    expect(editor.base.value?.revision).toBe(0)
    expect(editor.dirty.value).toBe(false)
    editor.enabled.value = false
    expect(editor.dirty.value).toBe(true)
    vi.mocked(api.get).mockResolvedValueOnce(settings(1, original, false))
    vi.mocked(api.put).mockResolvedValueOnce(settings(1, original, false))
    await editor.save()
    const post = calls(vi.mocked(api.post))[0]
    const put = calls(vi.mocked(api.put))[0]
    expect(post[0]).toBe(`${path}/validate`)
    expect(post[1]).toEqual(expect.objectContaining({ enabled: false, raw_yaml: expect.stringContaining('custom:') }))
    expect(put[0]).toBe(path)
    expect(put[1]).toEqual(expect.objectContaining({ enabled: false, expected_revision: 0, raw_yaml: expect.stringContaining('custom:') }))
    expect(calls(vi.mocked(api.get)).map(call => call[0])).toEqual([path, path])
    expect(editor.base.value?.revision).toBe(1)
    expect(editor.enabled.value).toBe(false)
  })

  it('does not re-submit after an uncertain PUT receipt and an unchanged baseline read', async () => {
    const editor = createEditor()
    await editor.load()
    const draft = 'listen: 127.0.0.1:5353\n'
    editor.raw.value = draft
    vi.mocked(api.post).mockResolvedValueOnce(validated(draft))
    vi.mocked(api.put).mockRejectedValueOnce(new ApiError(0, 'network_error', 'receipt lost'))
    vi.mocked(api.get).mockResolvedValueOnce(settings(0))
    await editor.save()

    expect(editor.pending.value).toBe(true)
    expect(editor.unchanged.value).toBe(true)
    expect(editor.locked.value).toBe(true)
    expect(editor.raw.value).toBe(draft)
    await editor.save()
    editor.patch('listen', 'other')
    editor.reset()
    expect(editor.raw.value).toBe(draft)
    expect(api.put).toHaveBeenCalledTimes(1)
    expect(api.get).toHaveBeenCalledTimes(2)
    editor.resumeEditing()
    expect(editor.raw.value).toBe(draft)
    expect(editor.locked.value).toBe(false)
    expect(editor.pending.value).toBe(false)
    vi.mocked(api.post).mockResolvedValueOnce(validated(draft))
    vi.mocked(api.put).mockResolvedValueOnce(settings(1, draft))
    vi.mocked(api.get).mockResolvedValueOnce(settings(1, draft))
    await editor.save()
    expect(calls(vi.mocked(api.put))[1][1]).toEqual(expect.objectContaining({ expected_revision: 0, raw_yaml: draft }))
    expect(editor.confirmed.value).toBe(true)
  })

  it('recognizes a normalized exact remote match after an unknown PUT outcome without calling it confirmed', async () => {
    const editor = createEditor()
    await editor.load()
    const draft = 'listen:  127.0.0.1:5353\n'
    const normalized = 'listen: 127.0.0.1:5353\n'
    editor.raw.value = draft
    vi.mocked(api.post).mockResolvedValueOnce(validated(normalized))
    vi.mocked(api.put).mockRejectedValueOnce(new ApiError(0, 'network_error', 'receipt lost'))
    vi.mocked(api.get).mockResolvedValueOnce(settings(1, normalized))
    await editor.save()

    expect(editor.matched.value).toBe(true)
    expect(editor.confirmed.value).toBe(false)
    expect(editor.base.value?.raw_yaml).toBe(normalized)
    expect(editor.pending.value).toBe(false)
    expect(editor.raw.value).toBe(normalized)
    expect(api.put).toHaveBeenCalledTimes(1)
    expect(api.get).toHaveBeenCalledTimes(2)
  })

  it('requires an explicit resume to reuse the unchanged baseline after a lost receipt', async () => {
    const editor = createEditor()
    await editor.load()
    const draft = 'listen: 127.0.0.1:5353\n'
    editor.raw.value = draft
    vi.mocked(api.post).mockResolvedValueOnce(validated(draft))
    vi.mocked(api.put).mockRejectedValueOnce(new ApiError(0, 'network_error', 'receipt lost'))
    vi.mocked(api.get).mockResolvedValueOnce(settings(0))
    await editor.save()

    expect(editor.pending.value).toBe(true)
    expect(editor.unchanged.value).toBe(true)
    expect(editor.locked.value).toBe(true)
    await editor.save()
    expect(api.put).toHaveBeenCalledTimes(1)
    editor.patch('listen', '8.8.8.8')
    editor.reset()
    expect(editor.raw.value).toBe(draft)
    editor.resumeEditing()
    expect(editor.raw.value).toBe(draft)
    expect(editor.locked.value).toBe(false)
    expect(editor.pending.value).toBe(false)
    vi.mocked(api.post).mockResolvedValueOnce(validated(draft))
    vi.mocked(api.put).mockResolvedValueOnce(settings(1, draft))
    vi.mocked(api.get).mockResolvedValueOnce(settings(1, draft))
    await editor.save()
    expect(calls(vi.mocked(api.put))[1][1]).toEqual(expect.objectContaining({ expected_revision: 0, raw_yaml: draft }))
    expect(editor.confirmed.value).toBe(true)
  })

  it('requires merge, not automatic PUT, when an uncertain remote version has diverged', async () => {
    const editor = createEditor()
    await editor.load()
    const local = 'listen: local\n'
    const remote = 'listen: remote\n'
    editor.raw.value = local
    vi.mocked(api.post).mockResolvedValueOnce(validated(local))
    vi.mocked(api.put).mockRejectedValueOnce(new ApiError(0, 'network_error', 'receipt lost'))
    vi.mocked(api.get).mockResolvedValueOnce(settings(2, remote))
    await editor.save()

    expect(editor.conflict.value?.remote.raw_yaml).toBe(remote)
    expect(editor.raw.value).toBe(local)
    expect(editor.base.value?.revision).toBe(0)
    expect(api.put).toHaveBeenCalledTimes(1)
    expect(api.get).toHaveBeenCalledTimes(2)
  })

  it.each([
    [new ApiError(503, 'http_error', 'server error'), 'server error'],
    [new ApiError(200, 'invalid_response', 'bad response'), 'bad response'],
    [new Error('empty receipt'), 'empty receipt'],
  ])('keeps an uncertain result pending after an unusable PUT response: %s', async (failure) => {
    const editor = createEditor()
    await editor.load()
    editor.raw.value = 'listen: 127.0.0.1:5353\n'
    vi.mocked(api.put).mockRejectedValueOnce(failure)
    vi.mocked(api.get).mockResolvedValueOnce(settings(0))
    await editor.save()
    expect(editor.pending.value).toBe(true)
    expect(editor.locked.value).toBe(true)
    expect(api.put).toHaveBeenCalledTimes(1)
    expect(api.get).toHaveBeenCalledTimes(2)
  })

  it.each([400, 401, 403, 422])('retains the editable draft on explicit HTTP %i rejection without readback', async status => {
    const editor = createEditor()
    await editor.load()
    const draft = 'listen: 127.0.0.1:5353\n'
    editor.raw.value = draft
    vi.mocked(api.put).mockRejectedValueOnce(new ApiError(status, 'http_error', 'rejected'))
    await editor.save()
    expect(editor.raw.value).toBe(draft)
    expect(editor.pending.value).toBe(false)
    expect(editor.locked.value).toBe(false)
    expect(editor.dirty.value).toBe(true)
    expect(api.get).toHaveBeenCalledTimes(1)
    expect(api.put).toHaveBeenCalledTimes(1)
  })

  it('keeps an invalid draft and does not submit', async () => {
    const editor = createEditor()
    await editor.load()
    editor.raw.value = 'nameserver: [\n'
    vi.mocked(api.post).mockRejectedValue(new ApiError(422, 'invalid_dns_yaml', 'invalid'))
    await editor.save()
    expect(api.put).not.toHaveBeenCalled()
    expect(editor.raw.value).toBe('nameserver: [\n')
    expect(editor.dirty.value).toBe(true)
  })

  it('keeps valid YAML local when the backend rejects it and never submits', async () => {
    const editor = createEditor()
    await editor.load()
    const valid = 'nameserver: [9.9.9.9]\n'
    editor.raw.value = valid
    vi.mocked(api.post).mockRejectedValue(new ApiError(422, 'invalid_dns_yaml', 'backend rejected'))
    await editor.save()
    expect(api.post).toHaveBeenCalledWith(`${path}/validate`, { enabled: true, raw_yaml: valid })
    expect(api.put).not.toHaveBeenCalled()
    expect(editor.preview.value).toBeUndefined()
    expect(editor.raw.value).toBe(valid)
    expect(editor.dirty.value).toBe(true)
  })

  it('invalidates validation synchronously and ignores an older response arriving last', async () => {
    const editor = createEditor()
    await editor.load()
    const older = deferred<ReturnType<typeof validated>>()
    const newer = deferred<ReturnType<typeof validated>>()
    vi.mocked(api.post).mockReturnValueOnce(older.promise).mockReturnValueOnce(newer.promise)
    editor.raw.value = 'listen: old\n'
    const first = editor.validate()
    editor.raw.value = 'listen: new\n'
    const second = editor.validate()
    newer.resolve(validated('listen: new\n'))
    await second
    expect(editor.preview.value?.raw_yaml).toBe('listen: new\n')
    older.resolve(validated('listen: old\n'))
    await first
    expect(editor.preview.value?.raw_yaml).toBe('listen: new\n')
    editor.raw.value = 'listen: newest\n'
    expect(editor.preview.value).toBeUndefined()
  })

  it('never writes an old input when a validation is still in flight', async () => {
    const editor = createEditor()
    await editor.load()
    const old = deferred<ReturnType<typeof validated>>()
    const current = deferred<ReturnType<typeof validated>>()
    vi.mocked(api.post).mockReturnValueOnce(old.promise).mockReturnValueOnce(current.promise)
    editor.raw.value = 'listen: old\n'
    const validation = editor.validate()
    editor.raw.value = 'listen: new\n'
    vi.mocked(api.post).mockResolvedValueOnce(validated('listen: new\n'))
    vi.mocked(api.put).mockResolvedValueOnce(settings(1, 'listen: new\n'))
    vi.mocked(api.get).mockResolvedValueOnce(settings(1, 'listen: new\n'))
    const saving = editor.save()
    old.resolve(validated('listen: old\n'))
    await validation
    expect(api.put).not.toHaveBeenCalled()
    current.resolve(validated('listen: new\n'))
    await saving
    expect(api.post).toHaveBeenCalledTimes(2)
    expect(api.put).toHaveBeenCalledTimes(1)
    expect(calls(vi.mocked(api.put))[0][1]).toEqual(expect.objectContaining({ raw_yaml: 'listen: new\n', expected_revision: 0 }))
  })

  it('keeps the local draft and requires merge when readBack is newer than the PUT receipt', async () => {
    const baseRaw = 'listen: old\n'
    const localRaw = 'listen: local\n'
    const remoteRaw = 'listen: remote\n'
    vi.mocked(api.get).mockResolvedValueOnce(settings(1, baseRaw)).mockResolvedValueOnce(settings(3, remoteRaw))
    vi.mocked(api.post).mockResolvedValueOnce(validated(localRaw))
    vi.mocked(api.put).mockResolvedValueOnce(settings(2, localRaw))
    const editor = createEditor()
    await editor.load()
    editor.raw.value = localRaw
    await editor.save()
    expect(editor.raw.value).toBe(localRaw)
    expect(editor.base.value?.revision).toBe(1)
    expect(editor.conflict.value?.keys).toEqual(['listen'])
    expect(editor.pending.value).toBe(false)
    await editor.save()
    expect(api.put).toHaveBeenCalledTimes(1)
    await editor.merge(new Map([['listen', 'local']]))
    expect(editor.conflict.value).toBeUndefined()
    expect(editor.base.value?.revision).toBe(3)
    expect(parse(editor.raw.value).get('listen')).toBe('local')
    expect(api.put).toHaveBeenCalledTimes(1)
  })

  it('locks repeated writes after failed readback and recovers through readBack', async () => {
    const editor = createEditor()
    await editor.load()
    const changed = 'listen: 127.0.0.1:5353\n'
    editor.raw.value = changed
    vi.mocked(api.post).mockResolvedValueOnce(validated(changed))
    vi.mocked(api.put).mockResolvedValueOnce(settings(1, changed))
    vi.mocked(api.get).mockRejectedValueOnce(new Error('offline'))
    await editor.save()
    expect(editor.raw.value).toBe(changed)
    expect(editor.pending.value).toBe(true)
    await editor.save()
    expect(api.put).toHaveBeenCalledTimes(1)
    vi.mocked(api.get).mockResolvedValueOnce(settings(1, changed))
    await editor.readBack()
    expect(editor.pending.value).toBe(false)
    expect(editor.base.value?.revision).toBe(1)
    expect(api.put).toHaveBeenCalledTimes(1)
  })
})

describe('DNS editor conflict resolution', () => {
  const base = 'listen: old\ncustom: { value: old }\n'
  const local = 'listen: local\ncustom: { value: local }\n'
  const remote = 'listen: remote\ncustom: { value: remote }\n'

  it('requires a choice for each conflicting top-level key and revalidates at the latest revision', async () => {
    vi.mocked(api.get).mockResolvedValueOnce(settings(3, base)).mockResolvedValueOnce(settings(4, remote))
    vi.mocked(api.put).mockRejectedValueOnce(new ApiError(409, 'conflict', 'conflict'))
    const editor = createEditor()
    await editor.load()
    editor.raw.value = local
    await editor.save()
    expect(editor.conflict.value?.keys.slice().sort()).toEqual(['custom', 'listen'])
    const priorValidations = calls(vi.mocked(api.post)).length
    await editor.merge(new Map([['listen', 'local']]))
    expect(editor.conflict.value).toBeDefined()
    expect(calls(vi.mocked(api.post))).toHaveLength(priorValidations)
    expect(api.put).toHaveBeenCalledTimes(1)
    await editor.merge(new Map([['listen', 'local'], ['custom', 'remote']]))
    expect(editor.conflict.value).toBeUndefined()
    expect(editor.base.value?.revision).toBe(4)
    expect(parse(editor.raw.value).get('listen')).toBe('local')
    expect(parse(editor.raw.value).get('custom')).toEqual(new Map([['value', 'remote']]))
    expect(calls(vi.mocked(api.post)).length).toBeGreaterThan(priorValidations)
    expect(api.put).toHaveBeenCalledTimes(1)
    vi.mocked(api.get).mockResolvedValueOnce(settings(5, editor.raw.value))
    vi.mocked(api.post).mockResolvedValueOnce(validated(editor.raw.value))
    vi.mocked(api.put).mockResolvedValueOnce(settings(5, editor.raw.value))
    await editor.save()
    expect(calls(vi.mocked(api.put))[1][1]).toEqual(expect.objectContaining({ expected_revision: 4 }))
  })

  it('treats concurrent policy reordering as a top-level conflict', async () => {
    const start = 'nameserver-policy:\n  a.test: [system]\n  b.test: [system]\n  c.test: [system]\n'
    const mine = 'nameserver-policy:\n  b.test: [system]\n  a.test: [system]\n  c.test: [system]\n'
    const theirs = 'nameserver-policy:\n  a.test: [system]\n  c.test: [system]\n  b.test: [system]\n'
    vi.mocked(api.get).mockResolvedValueOnce(settings(1, start)).mockResolvedValueOnce(settings(2, theirs))
    vi.mocked(api.put).mockRejectedValueOnce(new ApiError(409, 'conflict', 'conflict'))
    const editor = createEditor()
    await editor.load()
    editor.raw.value = mine
    await editor.save()
    expect(editor.conflict.value?.keys).toContain('nameserver-policy')
    await editor.merge(new Map([['nameserver-policy', 'local']]))
    expect([...(parse(editor.raw.value).get('nameserver-policy') as Map<string, unknown>).keys()]).toEqual(['b.test', 'a.test', 'c.test'])
    expect(api.put).toHaveBeenCalledTimes(1)
  })

  it('requires an explicit merge even when remote and local changes do not overlap', async () => {
    vi.mocked(api.get).mockResolvedValueOnce(settings(2, 'listen: old\nipv6: false\n')).mockResolvedValueOnce(settings(3, 'listen: old\nipv6: true\n'))
    vi.mocked(api.put).mockRejectedValueOnce(new ApiError(409, 'conflict', 'conflict'))
    const editor = createEditor()
    await editor.load()
    editor.raw.value = 'listen: local\nipv6: false\n'
    await editor.save()
    expect(editor.conflict.value?.keys).toEqual([])
    const before = calls(vi.mocked(api.post)).length
    await editor.save()
    expect(api.put).toHaveBeenCalledTimes(1)
    await editor.merge(new Map())
    expect(editor.conflict.value).toBeUndefined()
    expect(editor.base.value?.revision).toBe(3)
    expect(parse(editor.raw.value).get('listen')).toBe('local')
    expect(parse(editor.raw.value).get('ipv6')).toBe(true)
    expect(calls(vi.mocked(api.post)).length).toBeGreaterThan(before)
    expect(api.put).toHaveBeenCalledTimes(1)
  })
})
