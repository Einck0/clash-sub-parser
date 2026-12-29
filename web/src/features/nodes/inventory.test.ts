import { afterEach, describe, expect, it, vi } from 'vitest'
import { api } from '@/api/client'
import { collectRange, nodeParams, readQuery } from './inventory'
import type { NodeRow } from './evidence'

function node(id: string, eligible = true, active = true): NodeRow {
  return { logical_id: id, display_name: id, protocol: 'ss', active, updated_at: '', health_status: 'unknown', probe_state: 'idle', probe_eligibility: { eligible, reason: eligible ? 'eligible' : 'inactive' }, network_class: 'unknown', target_compatibility: {} }
}
function page(items: NodeRow[], total: number, index: number) {
  return { items, total, page: index, page_size: 100, summary: { all: 999, healthy: 998, unhealthy: 1, unknown: 0, probing: 0 } }
}

afterEach(() => vi.restoreAllMocks())

describe('node inventory filters and complete selection', () => {
  it('preserves combined repeated filters, zero thresholds and stable deduplication', () => {
    const filters = readQuery({ protocol: ['ss', 'trojan', 'ss'], subscription_id: ['a', 'b', 'a'], health_status: ['unhealthy', 'unknown'], network_class: ['residential', 'datacenter'], exit_region: ['JP', 'US'], ip_risk_score_max: '0', speed_min_kib_s: '0', search: ' tokyo ' })
    expect(nodeParams(filters, 2, 25)).toMatchObject({ scope: 'enabled_subscriptions', protocol: ['ss', 'trojan'], subscription_id: ['a', 'b'], health_status: ['unhealthy', 'unknown'], network_class: ['residential', 'datacenter'], exit_region: ['JP', 'US'], ip_risk_score_max: '0', speed_min_kib_s: '0', search: 'tokyo', page: 2, page_size: 25 })
    expect(nodeParams(readQuery({}), 1, 25)).not.toHaveProperty('protocol')
  })

  it('serializes server-side latency and speed ordering without a client sort fallback', () => {
    const filters = readQuery({ sort_by: 'latency_ms', sort_order: 'asc' })
    expect(nodeParams(filters, 1, 25)).toMatchObject({ sort_by: 'latency_ms', sort_order: 'asc' })
    expect(nodeParams(readQuery({ sort_by: 'speed_kib_s', sort_order: 'desc' }), 2, 50)).toMatchObject({ sort_by: 'speed_kib_s', sort_order: 'desc', page: 2, page_size: 50 })
  })
  it('normalizes an unmeasured deep link by removing its incompatible speed threshold', () => {
    expect(readQuery({ speed_status: 'unmeasured', speed_min_kib_s: '10' })).toMatchObject({ speed_status: 'unmeasured', speed_min_kib_s: '' })
  })
  it('reads every filtered page, uses total rather than summary and excludes ineligible nodes', async () => {
    const first = Array.from({ length: 100 }, (_, i) => node(`n${i}`, i !== 1, i !== 2))
    const get = vi.spyOn(api, 'get').mockResolvedValueOnce(page(first, 102, 1) as never).mockResolvedValueOnce(page([node('n100'), node('n101')], 102, 2) as never)
    const signal = new AbortController().signal
    const filters = readQuery({ protocol: ['ss', 'trojan', 'ss'], health_status: ['unhealthy'], network_class: ['residential', 'mobile'], ip_risk_score_max: '0' })
    const result = await collectRange(filters, signal)
    expect(result).toEqual({ ids: [...first.filter(n => n.active && n.probe_eligibility.eligible).map(n => n.logical_id), 'n100', 'n101'], total: 102 })
    expect(get).toHaveBeenCalledTimes(2)
    for (const [index, call] of get.mock.calls.entries()) {
      expect(call[0]).toBe('/api/v1/nodes')
      expect(call[1]).toMatchObject({ signal, params: { scope: 'enabled_subscriptions', protocol: ['ss', 'trojan'], health_status: ['unhealthy'], network_class: ['residential', 'mobile'], ip_risk_score_max: '0', page: index + 1, page_size: 100 } })
    }
  })

  it('returns an empty selection for zero matches even when the summary is nonzero', async () => {
    vi.spyOn(api, 'get').mockResolvedValue(page([], 0, 1) as never)
    await expect(collectRange(readQuery({ health_status: ['unhealthy'] }), new AbortController().signal)).resolves.toEqual({ ids: [], total: 0 })
  })

  it.each(['total changed', 'missing row', 'duplicate id', 'missing id', 'wrong page'])('rejects an incomplete or inconsistent range: %s', async problem => {
    const first = Array.from({ length: 100 }, (_, i) => node(`n${i}`))
    const second = page([node('n100'), node('n101')], 102, 2)
    if (problem === 'total changed') second.total = 103
    if (problem === 'missing row') second.items.pop()
    if (problem === 'duplicate id') second.items[1] = node('n0')
    if (problem === 'missing id') second.items[1] = node('')
    if (problem === 'wrong page') second.page = 1
    vi.spyOn(api, 'get').mockResolvedValueOnce(page(first, 102, 1) as never).mockResolvedValueOnce(second as never)
    await expect(collectRange(readQuery({}), new AbortController().signal)).rejects.toThrow()
  })

  it('propagates a failed page read so the caller can retry', async () => {
    const get = vi.spyOn(api, 'get').mockRejectedValueOnce(new Error('timeout')).mockResolvedValueOnce(page([node('n')], 1, 1) as never)
    const signal = new AbortController().signal
    await expect(collectRange(readQuery({}), signal)).rejects.toThrow('timeout')
    await expect(collectRange(readQuery({}), signal)).resolves.toEqual({ ids: ['n'], total: 1 })
    expect(get).toHaveBeenCalledTimes(2)
  })
})
