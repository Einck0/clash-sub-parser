import { describe, expect, it } from 'vitest'
import { connectionPatch, networkClass, riskScore, speedValue, type Capability, type NodeRow } from './evidence'

const observation = (fields: Partial<Capability> = {}): Capability => ({ verdict: 'available', observed_at: '2026-01-01T00:00:00Z', stale: false, ...fields })
const node = (fields: Partial<NodeRow> = {}): NodeRow => ({ logical_id: 'n', display_name: 'Node', protocol: 'ss', active: true, updated_at: '', health_status: 'unknown', probe_state: 'idle', probe_eligibility: { eligible: true, reason: 'eligible' }, network_class: 'unknown', target_compatibility: {}, ...fields })

describe('current node evidence', () => {
  it('uses the independent current classification without requiring a score', () => {
    expect(networkClass(node({ network_class: 'residential', capabilities: { ip_risk: observation({ verdict: 'unknown' }) } }))).toBe('residential')
    expect(networkClass(node({ network_class: 'datacenter', capabilities: { ip_risk: observation({ risk_score: '95' }) } }))).toBe('datacenter')
    expect(networkClass(node({ network_class: 'unknown', capabilities: { ip_risk: observation({ risk_score: '4', anonymizer_traits: ['hosting'] }) } }))).toBe('unknown')
    expect(networkClass(node({ network_class: 'unrecognized' }))).toBe('unknown')
  })

  it('does not treat historical speed or a failed or stale score as current', () => {
    expect(speedValue(observation({ throughput: 1234 }))).toBe(1234)
    expect(speedValue(observation({ verdict: 'error', throughput: 42, previous_speed: { throughput: 1234, observed_at: '2025-01-01T00:00:00Z' } }))).toBeUndefined()
    expect(speedValue(observation({ stale: true, throughput: 1234 }))).toBeUndefined()
    expect(speedValue(observation({ throughput: 0 }))).toBeUndefined()
    expect(riskScore(observation({ risk_score: '0' }))).toBe(0)
    expect(riskScore(observation({ risk_score: '42%' }))).toBe(42)
    expect(riskScore(observation({ verdict: 'error', risk_score: '42' }))).toBeUndefined()
    expect(riskScore(observation({ stale: true, risk_score: '42' }))).toBeUndefined()
    expect(riskScore(observation({ risk_score: '101' }))).toBeUndefined()
    expect(riskScore()).toBeUndefined()
  })
})

describe('connection changes', () => {
  it('sends only changed fields, converts the port and preserves literal password spaces', () => {
    const before = { server: 'one.example', port: '443', password: ' old ', username: 'same' }
    const after = { server: 'two.example', port: '8443', password: ' new password ', username: 'same' }
    expect(connectionPatch(before, after)).toEqual({ server: 'two.example', port: 8443, password: ' new password ' })
    expect(connectionPatch(after, after)).toEqual({})
    expect(connectionPatch(before, { ...before, password: '' })).toEqual({ password: '' })
  })
  it.each(['0', '65536', '-1', 'abc'])('rejects invalid port %s', port => {
    expect(() => connectionPatch({ port: '443' }, { port })).toThrow()
  })
})
