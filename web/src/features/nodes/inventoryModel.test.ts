import { describe, expect, it } from 'vitest'
import { connectionDraft, connectionPatch, filterParams, filtersFromRoute, nodeDetail, nodeRecord, sourceHistory, speedFacts, speedMinimum, toggleSelection } from './inventoryModel'
import { savedFragment } from './fragments'
const node = () => nodeRecord({ logical_id: 'node-a',display_name: 'Synthetic: [node]',protocol: 'tuic',active: true,server: 'fixture.invalid',port: 443,health_status: 'healthy',probe_eligibility: { eligible: true,reason: 'eligible' },credentials: { uuid: 'synthetic-id',password: 'synthetic-secret',sni: 'tls.invalid',transport: { preserved: 'unchanged' } },target_compatibility: { mihomo: { status: 'compatible' },singbox: { status: 'incompatible' } } })
describe('inventory facts and input projection', () => {
  it('projects joint server filters and preserves numeric zero without accepting malformed URL thresholds', () => {
    const filters = filtersFromRoute({ q: 'example',health: 'healthy',ip_risk_score_max: '0',speed_min_kib_s: '2.5e2',page: '2',page_size: '20' })
    expect(filterParams(filters)).toMatchObject({ scope: 'enabled_subscriptions',health_status: 'healthy',ip_risk_score_max: '0',speed_min_kib_s: '250',page: 2 })
    for (const value of ['0x10','Infinity','1e-999', ['1','2']]) expect(speedMinimum(value)).toBe('')
  })
  it('retains cross-page ID selections without removing ineligible IDs', () => {
    const selected = toggleSelection(new Set(['off-page','ineligible']),['page-two'],true)
    expect([...selected]).toEqual(['off-page','ineligible','page-two'])
    expect([...toggleSelection(selected,['page-two'],false)]).toEqual(['off-page','ineligible'])
  })
  it('uses server health and eligibility independently of worker activity or missing admission fields', () => {
    const record = node(); expect(record.health_status).toBe('healthy')
    expect(nodeRecord({ ...record,probe_eligibility: null,probe_state: 'running' })).toMatchObject({ health_status: 'healthy',probe_eligibility: { eligible: false,reason: 'unconfirmed' } })
    expect(() => nodeDetail({ node: record },'different-id')).toThrow()
  })
  it('never expires old current speed using browser time and keeps failed-attempt history', () => {
    expect(speedFacts({ verdict: 'available',throughput: 4096,observed_at: '2020-01-01T00:00:00Z',stale: false }).current).toBe(true)
    const facts = speedFacts({ verdict: 'error',reason: 'execution_failed',previous_speed: { throughput: 2048,observed_at: '2020-01-01T00:00:00Z',stale_reason: 'connection_revision_mismatch' } })
    expect(facts.latest).toBeNull(); expect(facts.previous?.throughput).toBe(2048); expect(facts.current).toBe(false)
  })
  it('sends only edited connection fields and keeps unexposed TUIC/WireGuard/TLS fields', () => {
    const initial = connectionDraft(node()); const draft = connectionDraft(node()); draft.credentials.sni = ''; draft.port = 8443
    expect(connectionPatch(initial,draft)).toEqual({ port: 8443,sni: '' })
    expect(initial.credentials.transport).toEqual({ preserved: 'unchanged' })
    const wg = nodeRecord({ ...node(),protocol: 'wireguard',credentials: { local_address: ['10.0.0.2/32'],private_key: 'synthetic',reserved: 'AQID',dns: ['1.1.1.1'] } })
    expect(wg.credentials?.reserved).toEqual([1,2,3])
    const reservedDraft = connectionDraft(wg); reservedDraft.credentials.reserved = [255,0,16]
    expect(connectionPatch(connectionDraft(wg),reservedDraft)).toEqual({ reserved: '/wAQ' })
    reservedDraft.credentials.reserved = []; expect(connectionPatch(connectionDraft(wg),reservedDraft)).toEqual({ reserved: '' })
    for (const reserved of [undefined,null,'']) expect(nodeRecord({ ...node(),credentials: { reserved } }).credentials?.reserved ?? []).toEqual([])
    for (const reserved of ['%%%','AQ==','AQI=',[1,2,3]]) expect(() => nodeRecord({ ...node(),credentials: { reserved } })).toThrow()
    for (const reserved of [[256,0,0],[-1,0,0],[1.5,0,0],[1,2]]) { reservedDraft.credentials.reserved = reserved; expect(() => connectionPatch(connectionDraft(wg),reservedDraft)).toThrow() }
    const wgDraft = connectionDraft(wg); wgDraft.credentials.dns = []; expect(connectionPatch(connectionDraft(wg),wgDraft)).toEqual({ dns: [] })
  })
  it('requires complete source evidence and real target compatibility', () => {
    expect(() => sourceHistory({ current_sources: [],history: [{}],attribution_status: 'unknown' })).toThrow()
    expect(savedFragment(node(),'singbox')).toBeNull()
    expect(savedFragment(node(),'mihomo')).toBeNull() // unprojected saved transport must not be dropped
    expect(JSON.parse(savedFragment({ ...node(),credentials: { ...node().credentials,transport: {} } },'mihomo')!).proxies[0].name).toBe('Synthetic: [node]')
    expect(savedFragment({ ...node(),target_compatibility: undefined },'mihomo')).toBeNull()
  })
})
