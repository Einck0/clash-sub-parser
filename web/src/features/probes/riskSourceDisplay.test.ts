// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { setLocale } from '../../locales'
import NodeDetailDrawer from '../nodes/NodeDetailDrawer.vue'
import { extractCapabilityDetail, normalizeNode, type NodeRecord, type StructuredCapabilityStatus } from '../nodes/nodeView'
import { riskSourceLabel, type RiskSource } from './probeTypes'

const observedAt = '2026-12-01T00:00:00Z'
const publicSource: RiskSource = { provider: 'scamalytics', schema_version: 'public-v1' }
const node = (risk: StructuredCapabilityStatus): NodeRecord => ({
  logical_id: 'node_0123456789abcdef', protocol: 'ss', display_name: 'Provenance fixture', active: true,
  probe_eligibility: { eligible: true, reason: 'eligible' }, capabilities: { ip_risk: risk },
})
let app: ReturnType<typeof createApp> | undefined
let host: HTMLDivElement | undefined
afterEach(() => { app?.unmount(); host?.remove(); app = undefined; host = undefined; setLocale('zh-CN') })
const field = (testID: string) => document.querySelector(`[data-testid="${testID}"]`)?.textContent

describe('canonical risk provenance', () => {
  it.each(['zh-CN', 'en-US'] as const)('labels only a complete provider/schema reference (%s)', locale => {
    setLocale(locale)
    const unknown = locale === 'zh-CN' ? '未知' : 'Unknown'
    for (const source of [undefined, null, { provider: '', schema_version: 'v1' }, { provider: 'scamalytics', schema_version: '  ' }]) {
      expect(riskSourceLabel(source)).toBe(unknown)
    }
    expect(riskSourceLabel(publicSource)).toBe(locale === 'zh-CN' ? 'Scamalytics 公开页' : 'Scamalytics public page')
    expect(riskSourceLabel({ provider: 'fixture', schema_version: 'v2' })).toBe('fixture')
    expect(riskSourceLabel({ provider: 'scamalytics', schema_version: 'other-version' })).toBe('scamalytics')
  })

  it('preserves source in raw API conversion and normalized capability details without inferring it', () => {
    const raw = node({ verdict: 'available', risk_score: '7', risk_source: publicSource, observed_at: observedAt })
    expect(extractCapabilityDetail(raw, 'ip_risk')?.risk_source).toEqual({ provider: 'scamalytics', schema_version: 'public-v1' })
    expect(normalizeNode(raw).capabilityDetails.ip_risk?.risk_source).toEqual({ provider: 'scamalytics', schema_version: 'public-v1' })
    expect(extractCapabilityDetail(normalizeNode(raw), 'ip_risk')?.risk_source).toEqual({ provider: 'scamalytics', schema_version: 'public-v1' })
    const unattributed = node({ verdict: 'available', risk_score: '7', summary: 'scamalytics public-v1 success', observed_at: observedAt })
    expect(extractCapabilityDetail(unattributed, 'ip_risk')?.risk_source).toBeUndefined()
    expect(extractCapabilityDetail(normalizeNode(unattributed), 'ip_risk')?.risk_source).toBeUndefined()
  })

  it.each(['zh-CN', 'en-US'] as const)('updates node source, score and type from only the selected result (%s)', async locale => {
    setLocale(locale)
    const zh = locale === 'zh-CN'
    const unknown = zh ? '未知' : 'Unknown'
    const risk = ref<StructuredCapabilityStatus>({ verdict: 'available', risk_score: '7', risk_source: publicSource,
      network_class: 'residential', anonymizer_traits: ['residential_proxy', 'hosting'], observed_at: observedAt })
    host = document.createElement('div'); document.body.append(host)
    app = createApp({ render: () => h(NodeDetailDrawer, {
      modelValue: true, node: normalizeNode(node(risk.value)), sourceHistory: null, loadingSourceHistory: false,
      sourceHistoryError: '', probeState: 'idle', probeFeedback: '', savingConnection: false,
    }) }); app.mount(host); await nextTick()
    expect(field('node-risk-evidence-source')).toContain(zh ? 'Scamalytics 公开页' : 'Scamalytics public page')
    expect(field('node-drawer-risk-badge')).toContain(zh ? '低风险 (7)' : 'Low risk (7)')
    expect(field('node-drawer-risk-type')).toContain(zh ? '家宽 · 住宅代理 · 服务器' : 'Residential · Residential proxy · Hosting')

    risk.value = { ...risk.value, verdict: 'unknown', risk_score: undefined }
    await nextTick()
    expect(field('node-risk-evidence-source')).toContain(zh ? 'Scamalytics 公开页' : 'Scamalytics public page')
    expect(field('node-drawer-risk-badge')).toContain(zh ? '风险未知' : 'Unknown risk')
    expect(field('node-drawer-risk-type')).toContain(zh ? '住宅代理' : 'Residential proxy')

    // Latest failure carries no source: neither the previous success nor its
    // summary/provider setting may fill it in.
    risk.value = { verdict: 'error', observed_at: '2026-12-01T00:01:00Z', summary: 'scamalytics public-v1 transport_error' }
    await nextTick()
    expect(field('node-risk-evidence-source')).toContain(unknown)
    expect(field('node-risk-evidence-source')).not.toContain('Scamalytics')
    expect(field('node-drawer-risk-badge')).toContain(zh ? '检测失败' : 'Probe failed')
    expect(field('node-drawer-risk-type')).toContain(zh ? '出口类型未取得' : 'Exit type not obtained')
    expect(field('node-risk-evidence')).toContain('2026-12-01T00:01:00Z')

    // A selected old-revision observation keeps its own historical provenance,
    // but does not certify the current connection's score or type.
    risk.value = { verdict: 'available', stale: true, risk_score: '99', risk_source: { provider: 'fixture', schema_version: 'v1' },
      network_class: 'datacenter', anonymizer_traits: ['vpn'], observed_at: observedAt }
    await nextTick()
    expect(field('node-risk-evidence-source')).toContain('fixture')
    expect(field('node-risk-evidence-source')).not.toContain('/v1')
    expect(field('node-drawer-risk-badge')).toContain(zh ? '风险未知' : 'Unknown risk')
    expect(field('node-drawer-risk-type')).toContain(unknown)
    expect(field('node-risk-evidence')).toContain(zh ? '这是之前的检测记录' : 'This is an earlier check')
  })

})
