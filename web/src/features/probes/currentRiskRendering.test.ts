// @vitest-environment jsdom
import { afterEach, expect, it } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { setLocale } from '../../locales'
import { normalizeNode, type NodeRecord } from '../nodes/nodeView'
import NodeCompactRow from '../nodes/NodeCompactRow.vue'
import NodeDetailDrawer from '../nodes/NodeDetailDrawer.vue'

const sampledAt = '2026-11-30T18:00:00Z'
let app: ReturnType<typeof createApp> | undefined
let host: HTMLDivElement | undefined
afterEach(() => { app?.unmount(); host?.remove(); app = undefined; host = undefined; setLocale('zh-CN') })

it.each(['zh-CN', 'en-US'] as const)('shows type-only findings separately from unknown risk in both node surfaces (%s)', async locale => {
  setLocale(locale)
  const typeOnly = normalizeNode({
    probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'type-only',
    display_name: 'Type-only node', protocol: 'ss', active: true,
    capabilities: { ip_risk: { verdict: 'unknown', network_class: 'datacenter', anonymizer_traits: ['vpn', 'hosting'], observed_at: sampledAt, reason: 'risk_score_unavailable', summary: 'Type evidence recorded; score unavailable' } },
  })
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h('main', [
    h(NodeCompactRow, { node: typeOnly, selected: false, probeState: 'idle' }),
    h(NodeDetailDrawer, { modelValue: true, node: typeOnly, sourceHistory: null, loadingSourceHistory: false, sourceHistoryError: '', probeState: 'idle', probeFeedback: '', savingConnection: false }),
  ]) }); app.mount(host); await nextTick()
  const type = locale === 'zh-CN' ? '机房/服务器 · VPN' : 'Datacenter/server · VPN'
  expect(host.querySelector('[data-testid="node-risk-type"]')?.textContent).toContain(type)
  expect(document.querySelector('[data-testid="node-drawer-risk-type"]')?.textContent).toContain(type)
  expect(host.querySelector('[data-testid="node-risk-badge"]')?.textContent).toContain(locale === 'zh-CN' ? '风险未知' : 'Unknown risk')
  expect(document.querySelector('[data-testid="node-risk-evidence"]')?.textContent).toContain(sampledAt)
  expect(document.querySelector('[data-testid="node-risk-evidence"]')?.textContent).toContain(locale === 'zh-CN' ? '已取得出口类型，风险分数未知' : 'Exit type found; risk score unknown')
  expect(document.querySelector('[data-testid="node-risk-evidence"]')?.textContent).not.toContain('Type evidence recorded; score unavailable')
})

it.each(['zh-CN', 'en-US'] as const)('renders human current results without diagnostic dumps across refreshes (%s)', async locale => {
  setLocale(locale)
  const zh = locale === 'zh-CN'
  const baselineSummary = 'profile=baseline version=baseline-v2-any2xx verdict=available reason=contract_matched status=204 latency_ms=14'
  const riskSummary = 'profile=ip_risk version=internal-v1 verdict=available reason=risk_provider_scored error=internal_diagnostic'
  const raw = {
    probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'display-only',
    display_name: 'Current result node', protocol: 'ss', active: true, health_status: 'healthy' as const,
    capabilities: {
      baseline: { verdict: 'available' as const, observed_at: sampledAt, latency_ms: 14, reason: 'contract_matched', summary: baselineSummary },
      ip_risk: { verdict: 'available' as const, observed_at: sampledAt, risk_score: '7', reason: 'risk_provider_scored', summary: riskSummary,
        risk_source: { provider: 'scamalytics', schema_version: 'public-v1' }, network_class: 'residential' as const },
      streaming: { verdict: 'available' as const, platforms: { netflix: {
        verdict: 'available' as const, sub_tier: 'full' as const, region: 'US', exit_region: 'JP', latency_ms: 23,
        region_source: 'service', evidence_scope: 'network_entry', summary: 'profile=netflix version=private-v1 reason=contract_matched',
      } } },
    },
  } satisfies NodeRecord
  const before = JSON.stringify(raw)
  const node = ref(normalizeNode(raw))
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h('main', [
    h(NodeCompactRow, { node: node.value, selected: false, probeState: 'idle' }),
    h(NodeDetailDrawer, { modelValue: true, node: node.value, sourceHistory: null, loadingSourceHistory: false, sourceHistoryError: '', probeState: 'idle', probeFeedback: '', savingConnection: false }),
  ]) }); app.mount(host); await nextTick()
  const field = (id: string) => document.querySelector(`[data-testid="${id}"]`)?.textContent || ''
  const noDumps = () => {
    const drawer = document.querySelector('[data-testid="node-detail-drawer"]')!
    const displayed = drawer.textContent + [...document.querySelectorAll('[title]')].map(el => el.getAttribute('title')).join(' ')
    expect(displayed).not.toMatch(/profile=|version=|verdict=|reason=|latency_ms=|contract_matched|risk_provider_scored|transport_error|private_diagnostic|network_entry|public-v1/)
  }
  expect(field('node-baseline-evidence')).toContain(zh ? '可用' : 'Available')
  expect(field('node-baseline-evidence')).toContain(sampledAt)
  expect(field('node-drawer-latency-badge')).toContain('14 ms')
  expect(field('node-drawer-risk-badge')).toContain(zh ? '低风险 (7)' : 'Low risk (7)')
  expect(field('node-drawer-risk-type')).toContain(zh ? '家宽' : 'Residential')
  expect(field('node-risk-evidence-source')).toContain(zh ? 'Scamalytics 公开页' : 'Scamalytics public page')
  const toggle = host.querySelector<HTMLButtonElement>('[data-testid="node-platform-details-toggle"]')!
  toggle.click(); await nextTick()
  for (const scope of [host.querySelector('[data-testid="node-platform-details-expanded"]')!, document.querySelector('[data-testid="node-platform-matrix"]')!]) {
    const tooltip = [...scope.querySelectorAll('[title]')].map(el => el.getAttribute('title')).join(' ')
    for (const text of ['US', 'JP', '23 ms', zh ? '网站入口连通性' : 'Site entry connectivity']) expect(tooltip).toContain(text)
    expect(tooltip).toContain(zh ? 'Netflix 全量剧集解锁' : 'Netflix full catalog observed')
    const standaloneTier = [...scope.querySelectorAll('*')].find(element => element.textContent?.trim() === 'full')
    expect(standaloneTier).toBeUndefined()
  }
  noDumps()
  expect(JSON.stringify(raw)).toBe(before)
  expect(node.value.capabilityDetails.baseline?.summary).toBe(baselineSummary)
  expect(node.value.capabilityDetails.ip_risk?.summary).toBe(riskSummary)

  node.value = normalizeNode({ ...raw, health_status: 'unhealthy', capabilities: {
    baseline: { verdict: 'error', observed_at: sampledAt, reason: 'transport_error', summary: 'profile=baseline version=private-v1 reason=transport_error error=private_diagnostic' },
    ip_risk: { verdict: 'unknown', observed_at: sampledAt, reason: 'risk_identity_mismatch', summary: riskSummary },
  } })
  await nextTick()
  expect(field('node-baseline-evidence')).toContain(zh ? '网络连接或握手异常' : 'Connection or handshake error')
  expect(field('node-risk-evidence')).toContain(zh ? '查询结果与当前出口不符' : 'Result does not match the current exit')
  expect(field('node-drawer-latency-badge')).not.toContain('14 ms')
  expect(field('node-drawer-risk-badge')).not.toContain('(7)')
  noDumps()

  node.value = normalizeNode({ ...raw, health_status: 'unknown', capabilities: {
    baseline: { verdict: 'error', observed_at: sampledAt, summary: 'reason=private_diagnostic error=private_diagnostic' },
    ip_risk: { verdict: 'unknown', observed_at: sampledAt, reason: 'private_diagnostic', summary: riskSummary },
  } })
  await nextTick()
  expect(field('node-baseline-evidence')).toContain(zh ? '检测失败' : 'Probe failed')
  expect(field('node-risk-evidence')).toContain(zh ? '未知' : 'Unknown')
  noDumps()

  node.value = normalizeNode({ ...raw, health_status: 'unknown', capabilities: {
    ...raw.capabilities,
    baseline: { ...raw.capabilities.baseline, stale: true },
    ip_risk: { ...raw.capabilities.ip_risk, stale: true },
    streaming: { ...raw.capabilities.streaming, stale: true },
  } })
  await nextTick()
  expect(field('node-baseline-not-current')).toContain(zh ? '请重新检测' : 'Probe again')
  expect(field('node-risk-evidence')).toContain(zh ? '之前的检测记录' : 'earlier check')
  expect(field('node-drawer-risk-badge')).not.toContain('(7)')
  expect(field('node-drawer-risk-type')).not.toContain(zh ? '家宽' : 'Residential')
  expect(field('node-drawer-latency-badge')).not.toContain('14 ms')
  const staleTitle = document.querySelector('[data-testid="node-platform-matrix"] [title]')?.getAttribute('title')
  expect(staleTitle).toContain(zh ? '之前的检测记录' : 'Earlier check record')
  noDumps()
})
