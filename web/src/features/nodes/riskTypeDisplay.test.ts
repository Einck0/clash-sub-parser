// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { setLocale } from '../../locales'
import NodeCompactRow from './NodeCompactRow.vue'
import NodeDetailDrawer from './NodeDetailDrawer.vue'
import { normalizeNode, nodeRiskBadge, nodeRiskTypeLabel, type NodeRecord, type StructuredCapabilityStatus } from './nodeView'

vi.mock('../../ui/DrawerCard.vue', () => ({ default: {
  props: ['modelValue', 'title', 'description'], template: '<section v-if="modelValue"><slot/><slot name="footer"/></section>',
} }))

const node = (risk: StructuredCapabilityStatus) => ({
  logical_id: 'node-risk-display', protocol: 'ss', display_name: 'Risk fixture', active: true,
  probe_eligibility: { eligible: true, reason: 'eligible' },
  capabilities: { ip_risk: risk },
} satisfies NodeRecord)

let app: ReturnType<typeof createApp> | undefined
let host: HTMLDivElement | undefined
afterEach(() => { app?.unmount(); host?.remove(); app = undefined; host = undefined; setLocale('zh-CN') })

describe('independent risk type evidence', () => {
  it.each([
    [{ verdict: 'available', risk_score: '0' }, '未知'],
    [{ verdict: 'unknown', network_class: 'datacenter', anonymizer_traits: ['vpn', 'hosting'] }, '机房/服务器 · VPN'],
    [{ verdict: 'available', risk_score: '100', network_class: 'residential', anonymizer_traits: ['vpn', 'residential_proxy'] }, '家宽 · VPN · 住宅代理'],
    [{ verdict: 'unknown', network_class: 'unknown', anonymizer_traits: ['hosting'] }, '服务器'],
    [{ verdict: 'restricted', network_class: 'residential', anonymizer_traits: ['vpn'] }, '出口类型未取得'],
    [{ verdict: 'available', stale: true, network_class: 'residential' }, '未知'],
  ] as const)('renders only current type evidence independently of score (%j)', (risk, label) => {
    setLocale('zh-CN')
    const raw = node({ ...risk, anonymizer_traits: 'anonymizer_traits' in risk ? [...risk.anonymizer_traits] : undefined })
    expect(nodeRiskTypeLabel(raw)).toBe(label)
    expect(nodeRiskTypeLabel(normalizeNode(raw))).toBe(label)
  })

  it('shows type-only findings with unknown risk in both node surfaces and changes language', async () => {
    setLocale('zh-CN')
    const record = normalizeNode(node({ verdict: 'unknown', network_class: 'datacenter', anonymizer_traits: ['vpn', 'hosting'] }))
    expect(nodeRiskBadge(record).label).toBe('风险未知 · 未取得评分')
    host = document.createElement('div'); document.body.append(host)
    app = createApp({ render: () => h('main', [
      h(NodeCompactRow, { node: record, selected: false, probeState: 'idle' }),
      h(NodeDetailDrawer, { modelValue: true, node: record, sourceHistory: null, loadingSourceHistory: false, sourceHistoryError: '', probeState: 'idle', probeFeedback: '', savingConnection: false }),
    ]) }); app.mount(host); await nextTick()
    for (const id of ['node-risk-type', 'node-drawer-risk-type']) expect(host.querySelector(`[data-testid="${id}"]`)?.textContent).toContain('机房/服务器 · VPN')
    expect(host.querySelector('[data-testid="node-risk-badge"]')?.textContent).toContain('风险未知')
    setLocale('en-US'); await nextTick()
    for (const id of ['node-risk-type', 'node-drawer-risk-type']) expect(host.querySelector(`[data-testid="${id}"]`)?.textContent).toContain('Datacenter/server · VPN')
    expect(host.querySelector('[data-testid="node-risk-badge"]')?.textContent).toContain('Unknown risk')
  })
})
