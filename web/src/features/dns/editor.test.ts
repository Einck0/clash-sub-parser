import { describe, expect, it, vi } from 'vitest'
import { ApiError, createApi } from '../../shared/api/transport'
import { createDnsEditor, checkedProbe } from './editor'
import { applied } from './probeEvidence'
import yaml from 'js-yaml'
import { compare, effective, equal, merge, parse, parseMapping, stringify, projection, setValue, choiceId, keys, fieldDocument } from './document'
import type { DnsSettings, ProbeDNSStatus } from './dnsTypes'
const probe: ProbeDNSStatus = { state: 'pending', source: 'saved', settings_revision: 1, generation: null, node_source: 'nameserver', bootstrap_source: 'auto', diagnostics: [], active_fields: ['nameserver'], export_only_fields: ['fake-ip-range'], target_resolution: 'remote_except_l3' }
const snapshot = (revision = 1, extra: Record<string, unknown> = {}): DnsSettings => ({ enabled: true, raw_yaml: yaml.dump({ enable: true, nameserver: ['1.1.1.1'], ...extra }), revision, updated_at: null, source: 'saved', config: { enable: true, nameserver: ['1.1.1.1'], ...extra }, probe: { ...probe, settings_revision: revision } })
const response = (data: unknown, status = 200) => new Response(JSON.stringify({ data }), { status })
function harness() {
  const fetcher = vi.fn<typeof fetch>()
  const api = createApi({ fetcher, credentials: () => ({ epoch: 1, bearer: null, csrf: null }), onUnauthorized: vi.fn() })
  return { fetcher, api, model: createDnsEditor(api) }
}
const POLICY_KEYS = ['+.example.com', '+.com', 'exact.example.com']
const orderedRaw = (order = POLICY_KEYS) => `enable: true\nnameserver-policy:\n${order.map((key, i) => `  '${key}': ['https://resolver${POLICY_KEYS.indexOf(key) + 1}.example/dns-query']`).join('\n')}\nnameserver: [1.1.1.1]\n`
// Emulate Go's structural JSON projection: key order does NOT represent YAML execution order.
function structural(raw: string): Record<string, unknown> {
  const sorted = (value: unknown): unknown => Array.isArray(value) ? value.map(sorted) : value && typeof value === 'object' ? Object.fromEntries(Object.keys(value).sort().map(k => [k, sorted((value as Record<string, unknown>)[k])])) : value
  return sorted(yaml.load(raw)) as Record<string, unknown>
}
const orderedSnapshot = (raw_yaml = orderedRaw(), revision = 1): DnsSettings => ({ ...snapshot(revision), raw_yaml, config: structural(raw_yaml) })
const policyOrder = (raw: string) => keys(fieldDocument(parse(raw, true), 'nameserver-policy')!)
function backendFor(initial: DnsSettings) {
  let stored = initial
  const fetcher = vi.fn<typeof fetch>().mockImplementation(async (path, init) => {
    if (init?.method === 'GET') return response(stored)
    const body = JSON.parse(String(init?.body))
    if (String(path).endsWith('/validate')) return response({ raw_yaml: body.raw_yaml, config: structural(body.raw_yaml), probe })
    stored = { ...orderedSnapshot(body.raw_yaml, stored.revision + 1), enabled: body.enabled }
    return response(stored)
  })
  const api = createApi({ fetcher, credentials: () => ({ epoch: 1, bearer: null, csrf: null }), onUnauthorized: vi.fn() })
  return { fetcher, m: createDnsEditor(api) }
}
describe('new DNS editor behavior', () => {
  it('creates scalar AST keys for every insertion without changing the source document', () => {
    const base = parseMapping('nameserver: [1.1.1.1]\n')
    const parsed = parse(stringify(base), true), active = effective(base, false)
    const edited = setValue(parsed, 'listen', ':5353')
    expect(keys(base)).toEqual(['nameserver'])
    expect(keys(parsed)).toEqual(['nameserver', 'enable'])
    expect(keys(active)).toEqual(['nameserver', 'enable'])
    expect(keys(edited)).toEqual(['nameserver', 'enable', 'listen'])
    for (const doc of [parsed, active, edited]) {
      expect(equal(doc, parseMapping(stringify(doc)))).toBe(true)
    }
    expect(compare(parsed, edited).map(change => change.key)).toEqual(['listen', null])
  })
  it('merges independently added fields and preserves ordered unknown mappings before serialization', () => {
    const base = parse('enable: true\nnameserver: [1.1.1.1]\n', true)
    const local = setValue(base, 'future', parseMapping("'10': 123456789012345678901\n'2': retained\n"))
    const server = setValue(base, 'ipv6', true)
    expect(() => merge(base, local, server, {})).toThrow('unresolved')
    for (const choice of ['local', 'server'] as const) {
      const merged = merge(base, local, server, { [choiceId(null)]: choice })
      expect(keys(merged)).toEqual(choice === 'local'
        ? ['enable', 'nameserver', 'future', 'ipv6'] : ['enable', 'nameserver', 'ipv6', 'future'])
      expect(merged.get('ipv6')).toBe(true)
      expect(keys(fieldDocument(merged, 'future')!)).toEqual(['10', '2'])
      expect(stringify(merged)).toContain('123456789012345678901')
      expect(equal(merged, parse(stringify(merged), true))).toBe(true)
      expect(keys(base)).toEqual(['enable', 'nameserver'])
    }
  })
  it('preserves unknown nested keys, explicit empties and outer enabled through visual/raw round trips', async () => {
    const { fetcher, model: m } = harness()
    fetcher.mockResolvedValueOnce(response(snapshot(1, { future: { nested: [1, { enabled: false }] } })))
    await m.load(); m.enabled.value = false; m.setField('fallback', [])
    m.switchMode('raw'); const doc = parse(m.raw.value, false)
    expect(projection(doc).enable).toBe(false); expect(projection(doc).future).toEqual({ nested: [1, { enabled: false }] }); expect(projection(doc).fallback).toEqual([])
    m.switchMode('visual'); expect(m.draft.value).toEqual(projection(doc))
  })
  it('keeps invalid YAML and unfinished mapping/list input on failed mode changes', async () => {
    const { fetcher, model: m } = harness(); fetcher.mockResolvedValueOnce(response(snapshot())); await m.load()
    m.switchMode('raw'); m.raw.value = 'nameserver: [unterminated'; m.switchMode('visual')
    expect(m.mode.value).toBe('raw'); expect(m.raw.value).toBe('nameserver: [unterminated'); expect(m.error.value).toBe('invalidYaml')
    m.raw.value = 'nameserver: [1.1.1.1]'; m.switchMode('visual'); m.setMapping('nameserver-policy', 'broken: [')
    m.switchMode('raw'); expect(m.mode.value).toBe('visual'); expect(m.mapInputs.value['nameserver-policy']).toBe('broken: [')
    m.unset('nameserver-policy'); m.listInputs.value.fallback = '9.9.9.9\n8.8.8.8'; m.switchMode('raw'); expect(m.mode.value).toBe('visual')
    m.addList('fallback'); m.moveList('fallback', 0, 1); expect(m.list('fallback')).toEqual(['8.8.8.8', '9.9.9.9'])
    m.setField('fallback', []); expect(m.draft.value.fallback).toEqual([]); m.unset('fallback'); expect(Object.hasOwn(m.draft.value, 'fallback')).toBe(false)
  })
  it('retains a 409 draft and requires explicit top-level choices before validated rebase', async () => {
    const { fetcher, model: m } = harness(), initial = snapshot(1, { future: { a: 1 } }), latest = snapshot(2, { future: { a: 3 }, ipv6: true })
    fetcher.mockResolvedValueOnce(response(initial)); await m.load(); m.setField('future', { a: 2 })
    fetcher.mockResolvedValueOnce(response({ raw_yaml: stringify(m.document.value!), config: m.draft.value, probe })).mockResolvedValueOnce(new Response(JSON.stringify({ error: { code: 'dns_revision_conflict' } }), { status: 409 }))
    await m.save(); expect(m.conflict.value).toBe(true); expect(m.draft.value.future).toEqual({ a: 2 }); expect(m.saved.value?.revision).toBe(1)
    fetcher.mockResolvedValueOnce(response(latest)); await m.compareServer(); expect(m.unresolved.value).toBe(true)
    await m.rebase(); expect(fetcher).toHaveBeenCalledTimes(4)
    m.choices.value[choiceId('future')] = 'local'
    expect(m.unresolved.value).toBe(false)
    delete m.choices.value[choiceId('future')]
    expect(m.unresolved.value).toBe(true)
    await m.rebase(); expect(fetcher).toHaveBeenCalledTimes(4)
    m.choices.value[choiceId('future')] = 'local'
    expect(m.unresolved.value).toBe(false)
    fetcher.mockImplementation(async (_url, init) => { const body = JSON.parse(String(init?.body)); return response({ raw_yaml: body.raw_yaml, config: projection(parse(body.raw_yaml, body.enabled)), probe }) })
    await m.rebase()
    expect(fetcher).toHaveBeenCalledTimes(6)
    expect(fetcher.mock.calls.slice(4).map(([path, init]) => [path, init?.method])).toEqual([
      ['/api/v1/settings/dns/validate', 'POST'], ['/api/v1/settings/dns/validate', 'POST'],
    ])
    expect(m.saved.value?.raw_yaml).toBe(latest.raw_yaml)
    expect(m.error.value).toBe(''); expect(m.notice.value).toBe('rebased')
    expect(m.saved.value?.revision).toBe(2); expect(m.draft.value.future).toEqual({ a: 2 }); expect(m.draft.value.ipv6).toBe(true); expect(m.dirty.value).toBe(true); expect(m.conflict.value).toBe(false)
  })
  it('confirms an accepted write with GET only after read failure; newer edits survive', async () => {
    const { fetcher, model: m } = harness(), saved = snapshot(2, { ipv6: true })
    fetcher.mockResolvedValueOnce(response(snapshot())); await m.load(); m.setField('ipv6', true)
    fetcher.mockResolvedValueOnce(response({ raw_yaml: saved.raw_yaml, config: saved.config, probe })).mockResolvedValueOnce(response(saved)).mockRejectedValueOnce(new TypeError('offline'))
    await m.save(); expect(m.accepted.value).toBe(true); expect(m.error.value).toBe('accepted')
    m.setField('listen', ':5353'); await m.save(); expect(fetcher).toHaveBeenCalledTimes(4)
    fetcher.mockResolvedValueOnce(response(saved)); await m.confirmSave()
    expect(fetcher.mock.calls[4]?.[1]?.method).toBe('GET'); expect(m.draft.value.listen).toBe(':5353'); expect(m.dirty.value).toBe(true); expect(m.saved.value?.revision).toBe(2)
  })
  it('quarantines malformed success and unknown write outcomes instead of enabling resubmission', async () => {
    const { fetcher, model: m } = harness(); fetcher.mockResolvedValueOnce(response(snapshot())); await m.load()
    fetcher.mockResolvedValueOnce(response({ raw_yaml: m.raw.value, config: m.draft.value, probe })).mockResolvedValueOnce(new Response('broken JSON', { status: 200 }))
    await m.save(); expect(m.accepted.value).toBe(true); await m.save(); expect(fetcher).toHaveBeenCalledTimes(3)
    fetcher.mockResolvedValueOnce(response(snapshot())); await m.confirmSave(); expect(m.server.value?.revision).toBe(1); expect(m.accepted.value).toBe(true)
    m.adoptServer(); expect(m.accepted.value).toBe(false)
  })
  it.each([
    new ApiError(408, 'http_error'), new ApiError(499, 'http_error'),
    new ApiError(422, 'invalid_response'), new ApiError(422, 'network_error'),
    new DOMException('Synthetic cancellation', 'AbortError'), new Error('Synthetic unknown write outcome'),
  ])('keeps an uncertain DNS write GET-only for %s', async failure => {
    const { fetcher, api, model: m } = harness()
    fetcher.mockResolvedValueOnce(response(snapshot())); await m.load(); m.setField('ipv6', true)
    fetcher.mockResolvedValueOnce(response({ raw_yaml: stringify(m.document.value!), config: m.draft.value, probe }))
    const put = vi.spyOn(api, 'put').mockRejectedValueOnce(failure)
    await m.save(); expect(m.accepted.value).toBe(true); expect(m.error.value).toBe('accepted'); expect(m.draft.value.ipv6).toBe(true)
    await m.save(); expect(put).toHaveBeenCalledTimes(1); expect(fetcher).toHaveBeenCalledTimes(2)
    fetcher.mockResolvedValueOnce(response(snapshot(2, { ipv6: true }))); await m.confirmSave()
    expect(fetcher.mock.calls[2]?.[1]?.method).toBe('GET'); expect(m.server.value?.revision).toBe(2); expect(m.accepted.value).toBe(true)
    m.adoptServer(); expect(m.accepted.value).toBe(false); expect(m.saved.value?.revision).toBe(2)
  })
  it('keeps overlapping policy execution order from raw, not sorted API config, through edit/save/readback', async () => {
    const initial = orderedSnapshot(), { fetcher, m } = backendFor(initial)
    expect(Object.keys(initial.config['nameserver-policy'] as object)).not.toEqual(POLICY_KEYS)
    await m.load(); expect(m.dirty.value).toBe(false)
    expect(keys(parse(m.mappingText('nameserver-policy'), true)).filter(k => k !== 'enable')).toEqual(POLICY_KEYS)
    m.switchMode('raw'); expect(policyOrder(m.raw.value)).toEqual(POLICY_KEYS); expect(m.dirty.value).toBe(false)
    m.switchMode('visual'); m.setField('listen', ':5353'); await m.save()
    const put = fetcher.mock.calls.find(([, init]) => init?.method === 'PUT')!
    expect(policyOrder(JSON.parse(String(put[1]?.body)).raw_yaml)).toEqual(POLICY_KEYS)
    expect(policyOrder(m.saved.value!.raw_yaml)).toEqual(POLICY_KEYS)
    expect(Object.keys(m.saved.value!.config['nameserver-policy'] as object)).not.toEqual(POLICY_KEYS)
    expect(m.notice.value).toBe('saved'); expect(m.dirty.value).toBe(false)
    m.switchMode('raw'); expect(policyOrder(m.raw.value)).toEqual(POLICY_KEYS)
  })
  it('treats a mapping-only reorder as a dirty executable change across both modes and save', async () => {
    const { m } = backendFor(orderedSnapshot()), reversed = [...POLICY_KEYS].reverse()
    await m.load(); m.setMapping('nameserver-policy', stringify(fieldDocument(parse(orderedRaw(reversed), true), 'nameserver-policy')!))
    expect(m.dirty.value).toBe(true); expect(m.changes.value.find(c => c.key === 'nameserver-policy')?.kind).toBe('local')
    m.switchMode('raw'); expect(policyOrder(m.raw.value)).toEqual(reversed); m.switchMode('visual'); expect(m.dirty.value).toBe(true)
    await m.save(); expect(policyOrder(m.saved.value!.raw_yaml)).toEqual(reversed); expect(m.dirty.value).toBe(false)
  })
  it('detects ordered read-back disagreement even when revision and unordered config are identical', async () => {
    const { fetcher, model: m } = harness(), ack = orderedSnapshot(orderedRaw(), 2), readback = orderedSnapshot(orderedRaw([...POLICY_KEYS].reverse()), 2)
    expect(ack.config).toEqual(readback.config)
    fetcher.mockResolvedValueOnce(response(orderedSnapshot())); await m.load()
    fetcher.mockResolvedValueOnce(response({ raw_yaml: ack.raw_yaml, config: ack.config, probe })).mockResolvedValueOnce(response(ack)).mockResolvedValueOnce(response(readback))
    await m.save(); expect(m.conflict.value).toBe(true); expect(m.notice.value).not.toBe('saved')
    expect(policyOrder(m.server.value!.raw_yaml)).toEqual([...POLICY_KEYS].reverse())
    expect(policyOrder(stringify(m.document.value!))).toEqual(POLICY_KEYS)
  })
  it('keeps explicit local/server order-only conflict choices through validation and 409 rebase', async () => {
    const localOrder = ['+.com', '+.example.com', 'exact.example.com'], serverOrder = ['exact.example.com', '+.example.com', '+.com']
    for (const choice of ['local', 'server'] as const) {
      const { fetcher, model: m } = harness(), latest = orderedSnapshot(orderedRaw(serverOrder), 2)
      fetcher.mockResolvedValueOnce(response(orderedSnapshot())); await m.load()
      m.setMapping('nameserver-policy', stringify(fieldDocument(parse(orderedRaw(localOrder), true), 'nameserver-policy')!)); m.setField('listen', ':5353')
      fetcher.mockResolvedValueOnce(response({ raw_yaml: stringify(m.document.value!), config: structural(stringify(m.document.value!)), probe })).mockResolvedValueOnce(response({}, 409))
      await m.save(); expect(m.conflict.value).toBe(true)
      fetcher.mockResolvedValueOnce(response(latest)); await m.compareServer()
      expect(m.changes.value.find(c => c.key === 'nameserver-policy')?.kind).toBe('conflict'); expect(m.unresolved.value).toBe(true)
      m.choices.value[choiceId('nameserver-policy')] = choice
      expect(m.unresolved.value).toBe(false)
      fetcher.mockImplementation(async (_path, init) => { const body = JSON.parse(String(init?.body)); return response({ raw_yaml: body.raw_yaml, config: structural(body.raw_yaml), probe }) })
      await m.rebase()
      expect(fetcher).toHaveBeenCalledTimes(6)
      expect(fetcher.mock.calls.slice(4).map(([path, init]) => [path, init?.method])).toEqual([
        ['/api/v1/settings/dns/validate', 'POST'], ['/api/v1/settings/dns/validate', 'POST'],
      ])
      expect(m.saved.value?.raw_yaml).toBe(latest.raw_yaml)
      expect(m.error.value).toBe(''); expect(m.notice.value).toBe('rebased')
      expect(m.saved.value?.revision).toBe(2); expect(m.conflict.value).toBe(false)
      expect(policyOrder(stringify(m.document.value!))).toEqual(choice === 'local' ? localOrder : serverOrder)
      expect(m.draft.value.listen).toBe(':5353'); expect(m.dirty.value).toBe(true)
      const canonical = orderedSnapshot(stringify(m.document.value!), 3)
      fetcher.mockImplementationOnce(async (_path, init) => { const body = JSON.parse(String(init?.body)); return response({ raw_yaml: body.raw_yaml, config: structural(body.raw_yaml), probe }) })
        .mockResolvedValueOnce(response(canonical)).mockResolvedValueOnce(response(canonical))
      await m.save()
      const writes = fetcher.mock.calls.filter(([, init]) => init?.method === 'PUT'), lastWrite = writes[writes.length - 1]!
      expect(JSON.parse(String(lastWrite[1]?.body)).expected_revision).toBe(2)
      expect(policyOrder(m.saved.value!.raw_yaml)).toEqual(choice === 'local' ? localOrder : serverOrder)
      expect(m.saved.value?.revision).toBe(3); expect(m.notice.value).toBe('saved'); expect(m.dirty.value).toBe(false)
    }
  })
  it('preserves integer-looking mapping key order and large untouched scalar values without object enumeration', async () => {
    const raw = `${orderedRaw()}future:\n  '10': 123456789012345678901\n  '2': retained\n`
    const { fetcher, model: m } = harness(); fetcher.mockResolvedValueOnce(response(orderedSnapshot(raw))); await m.load()
    m.setField('ipv6', true); m.switchMode('raw'); m.switchMode('visual'); m.switchMode('raw')
    expect(keys(fieldDocument(parse(m.raw.value, true), 'future')!)).toEqual(['10', '2'])
    expect(m.raw.value).toContain('123456789012345678901'); expect(policyOrder(m.raw.value)).toEqual(POLICY_KEYS)
    const a = parse(raw, true), b = parse(raw.replace("  '10': 123456789012345678901\n  '2': retained", "  '2': retained\n  '10': 123456789012345678901"), true)
    expect(compare(a, b).find(c => c.key === 'future')?.kind).toBe('local')
  })
  it('discards late load results after session cleanup', async () => {
    const { fetcher, model: m } = harness(); let resolve!: (r: Response) => void
    fetcher.mockImplementationOnce(() => new Promise(done => { resolve = done }))
    const loading = m.load(); m.clear(); resolve(response(snapshot())); await loading
    expect(m.saved.value).toBeNull(); expect(m.raw.value).toBe(''); expect(m.busy.value).toBe(false)
  })
  it('treats absent keys as different from explicit empty and protects __proto__ data', () => {
    const base = parse('enable: true\nfuture: {}\n__proto__: { safe: true }', true), local = setValue(base, 'future', []), server = setValue(base, 'future', { changed: true })
    expect(compare(base, local, server).find(c => c.key === 'future')?.kind).toBe('conflict')
    expect(() => merge(base, local, server, {})).toThrow('unresolved')
    expect(projection(merge(base, local, server, { [choiceId('future')]: 'server' })).future).toEqual({ changed: true })
    expect(Object.hasOwn(projection(merge(base, local, server, { [choiceId('future')]: 'local' })), '__proto__')).toBe(true)
    expect(({} as Record<string, unknown>).safe).toBeUndefined()
  })
  it('does not turn pending probe evidence into active success or malformed evidence into empty counts', () => {
    expect(checkedProbe(probe).state).toBe('pending'); expect(checkedProbe(probe).generation).toBeNull()
    expect(() => checkedProbe({ ...probe, active_fields: undefined })).toThrow()
    const unsafe = checkedProbe({ ...probe, diagnostics: [{ code: 'synthetic-secret', field: 'https://synthetic:secret@invalid' }] })
    expect(unsafe.diagnostics).toEqual([{ code: 'unknown', field: 'raw_yaml' }])
    expect(applied({ ...probe, state: 'ready', generation: 'g1' }, 2)).toBe(false)
    expect(applied({ ...probe, state: 'ready', generation: null }, 1)).toBe(false)
    expect(applied({ ...probe, state: 'ready', generation: 'g1' }, 1)).toBe(true)
  })
})
