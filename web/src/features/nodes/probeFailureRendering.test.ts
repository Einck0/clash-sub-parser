// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { setLocale } from '../../locales'
import NodeCompactRow from './NodeCompactRow.vue'
import NodeDetailDrawer from './NodeDetailDrawer.vue'
import { normalizeNode, nodeCapabilityLabel, nodeRiskBadge, getNodeGeoRegion, type NodeRecord } from './nodeView'
import { formatPlatformBadge, probeFailureLabel } from '../probes/probeTypes'

vi.mock('../../ui/DrawerCard.vue', () => ({ default: { props: ['modelValue'], template: '<section v-if="modelValue"><slot/><slot name="footer"/></section>' } }))
let app: ReturnType<typeof createApp> | undefined
let host: HTMLDivElement | undefined
afterEach(() => { app?.unmount(); host?.remove(); app = undefined; host = undefined; setLocale('zh-CN') })

const raw: NodeRecord = {
  logical_id: 'synthetic-71', display_name: 'Synthetic failure node', protocol: 'ss', active: true,
  health_status: 'healthy', probe_eligibility: { eligible: true, reason: 'eligible' },
  capabilities: {
    baseline: { verdict: 'available', executed: true, latency_ms: 414, reason: 'contract_matched' },
    geo: { verdict: 'error', executed: true, reason: 'transport_error', failure_stage: 'transport' },
    ip_risk: { verdict: 'error', executed: true, reason: 'transport_error', failure_stage: 'risk_score', risk_score: '99', network_class: 'residential' },
    streaming: { verdict: 'available', platforms: {
      netflix: { verdict: 'available', region: 'US', sub_tier: 'full' },
      disney: { verdict: 'available', region: 'US', sub_tier: 'unlocked' },
      youtube: { verdict: 'available', region: 'US' },
    } },
    speed: { verdict: 'error', reason: 'timeout', previous_speed: { observed_at: '2026-12-19T10:00:00Z', throughput: 1000, stale_reason: 'latest_attempt_not_usable' } },
  },
}

describe('detection failure consumers', () => {
  it.each(['zh-CN', 'en-US'] as const)('shows baseline, platforms and geo/score failures together in list and detail (%s)', async locale => {
    setLocale(locale)
    const node = normalizeNode(raw)
    const original = JSON.stringify(raw)
    host = document.createElement('div'); document.body.append(host)
    app = createApp({ render: () => h('main', [
      h(NodeCompactRow, { node, selected: false, probeState: 'idle' }),
      h(NodeDetailDrawer, { modelValue: true, node, sourceHistory: null, loadingSourceHistory: false, sourceHistoryError: '', probeState: 'idle', probeFeedback: '', savingConnection: false }),
    ]) }); app.mount(host); await nextTick()
    const zh = locale === 'zh-CN'
    expect(host.querySelector('[data-testid="node-geo-result"]')?.textContent).toContain(zh ? '检测失败 · 网络连接或握手异常' : 'Probe failed · Connection or handshake error')
    for (const id of ['node-risk-badge', 'node-drawer-risk-badge']) {
      const text = host.querySelector(`[data-testid="${id}"]`)?.textContent ?? ''
      expect(text).toContain(zh ? '检测失败 · 评分查询' : 'Probe failed · Score query')
      expect(text).not.toMatch(/高风险|High risk|99/)
    }
    expect(host.textContent).toContain('414 ms')
    expect(host.querySelector('[data-testid="node-platform-matrix"]')?.textContent).toContain('US')
    expect(host.querySelector('[data-testid="node-check-result-geo"]')?.textContent).toContain(zh ? '检测失败' : 'Probe failed')
    expect(host.querySelector('[data-testid="node-speed-result"]')?.textContent).toContain(zh ? '检测失败 · 探测连接或响应超时' : 'Probe failed · Probe connection or response timed out')
    expect(host.textContent).not.toMatch(/transport_error|risk_score|timeout|99|https:\/\//)
    expect(getNodeGeoRegion(node)).toBeNull()
    expect(JSON.stringify(raw)).toBe(original)
  })

  it('keeps controls, missing, historical, real mismatch and type-only outcomes distinct', () => {
    const node = (capabilities: NodeRecord['capabilities']) => ({ ...raw, capabilities })
    expect(nodeCapabilityLabel(node({}), 'geo').label).toBe('未知')
    expect(nodeCapabilityLabel(node({ geo: { verdict: 'skipped', reason: 'dependency_skipped', executed: false } }), 'geo').label).toContain('未执行')
    expect(nodeCapabilityLabel(node({ geo: { verdict: 'unknown', reason: 'contract_drift', executed: true } }), 'geo').label).toContain('检测失败')
    expect(nodeCapabilityLabel(node({ geo: { verdict: 'unknown', reason: 'support_unverified', executed: true } }), 'geo').label).not.toContain('检测失败')
    expect(nodeCapabilityLabel(node({ geo: { verdict: 'error', reason: 'transport_error', stale: true } }), 'geo').label).toContain('非当前记录')
    expect(probeFailureLabel({ verdict: 'error', reason: 'cancelled', executed: false })).toBe('')
    expect(formatPlatformBadge('netflix', { verdict: 'abnormal', reason: 'region_mismatch', region: 'US', exit_region: 'JP' }).label).toContain('异常')
    expect(nodeRiskBadge(node({ ip_risk: { verdict: 'available', risk_score: '0' } })).label).toBe('低风险 (0)')
    expect(nodeRiskBadge(node({ ip_risk: { verdict: 'unknown', reason: 'risk_score_unavailable', network_class: 'datacenter' } })).label).toContain('未取得评分')
    expect(getNodeGeoRegion(node({ geo: { verdict: 'error', region: 'US' }, baseline: { verdict: 'available', region: 'US' } }))).toBeNull()
  })

  it('uses safe fixed reasons, never arbitrary summaries or reason strings', () => {
    const detail = { verdict: 'error' as const, executed: true, reason: 'https://private.invalid/?token=synthetic', summary: 'reason=transport_error secret=synthetic' }
    const node = { ...raw, capabilities: { geo: detail, ip_risk: detail } }
    expect(nodeCapabilityLabel(node, 'geo').label).toBe('检测失败 · 未记录具体原因')
    expect(nodeRiskBadge(normalizeNode(node)).label).toBe('检测失败 · 未记录具体原因')
    expect(probeFailureLabel({ verdict: 'restricted', reason: 'access_restricted', failure_stage: 'risk_identity' }, true)).toBe('检测失败 · 出口识别: 查询被拒绝')
  })
})
