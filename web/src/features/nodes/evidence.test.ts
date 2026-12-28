import { describe, expect, it } from 'vitest'
import { connectionPatch, currentLatency, latencyPoints, networkClass, riskScore, speedValue, type Capability, type NodeRow } from './evidence'
import type { Observation } from '../probes/tasks'

const observation = (fields: Partial<Capability> = {}): Capability => ({ verdict: 'available', observed_at: '2026-01-01T00:00:00Z', stale: false, ...fields })
const node = (fields: Partial<NodeRow> = {}): NodeRow => ({ logical_id: 'n', display_name: 'Node', protocol: 'ss', active: true, updated_at: '', health_status: 'unknown', probe_state: 'idle', probe_eligibility: { eligible: true, reason: 'eligible' }, network_class: 'unknown', target_compatibility: {}, ...fields })
const item = (fields: Partial<Observation> = {}): Observation => ({ id: 'o', node_logical_id: 'n', probe_run_id: 'r', kind: 'baseline', verdict: 'available', observed_at: '2026-01-01T00:00:00Z', latency_ms: 42, redacted_summary: '', connection_revision: 7, ...fields })

describe('latency evidence', () => {
  it('projects only comparable available baseline samples in ascending time order', () => {
    const target = node({ connection_revision: 7 })
    const points = latencyPoints(target, [
      item({ id: 'later', observed_at: '2026-01-03T00:00:00Z', latency_ms: 30 }),
      item({ id: 'earlier', observed_at: '2026-01-01T00:00:00Z', latency_ms: 50 }),
      item({ id: 'other-node', node_logical_id: 'other' }),
      item({ id: 'other-kind', kind: 'geo' }),
      item({ id: 'unavailable', verdict: 'error' }),
      item({ id: 'other-revision', connection_revision: 8 }),
      item({ id: 'unknown-revision', connection_revision: undefined }),
      item({ id: 'zero', latency_ms: 0 }),
      item({ id: 'negative', latency_ms: -1 }),
      item({ id: 'infinite', latency_ms: Infinity }),
      item({ id: 'nan', latency_ms: NaN }),
      item({ id: 'bad-time', observed_at: 'not-a-time' }),
      item({ id: 'stale', verdict: 'stale' }),
    ])
    expect(points).toEqual([
      { time: Date.parse('2026-01-01T00:00:00Z'), ms: 50 },
      { time: Date.parse('2026-01-03T00:00:00Z'), ms: 30 },
    ])
  })

  it('requires a known positive connection revision and never uses stale or failed baseline latency as current', () => {
    const point = item()
    expect(latencyPoints(node({ connection_revision: undefined }), [point])).toEqual([])
    expect(latencyPoints(node({ connection_revision: 0 }), [point])).toEqual([])
    expect(latencyPoints(node({ connection_revision: 8 }), [point])).toEqual([])
    expect(currentLatency(node({ capabilities: { baseline: observation({ latency_ms: 81 }) } }))).toBe(81)
    expect(currentLatency(node({ capabilities: { baseline: observation({ latency_ms: 81, stale: true }) }, latency_ms: 19 }))).toBeUndefined()
    expect(currentLatency(node({ capabilities: { baseline: observation({ latency_ms: 81, verdict: 'error' }) }, latency_ms: 19 }))).toBeUndefined()
    expect(currentLatency(node({ capabilities: { baseline: observation({ latency_ms: 0 }) } }))).toBeUndefined()
  })
})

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
