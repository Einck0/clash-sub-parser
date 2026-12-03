// @vitest-environment jsdom
import { afterEach, expect, it } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { setLocale } from '../../locales'
import { normalizeNode } from '../nodes/nodeView'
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
    capabilities: { ip_risk: { verdict: 'unknown', network_class: 'datacenter', anonymizer_traits: ['vpn', 'hosting'], observed_at: sampledAt, summary: 'Type evidence recorded; score unavailable' } },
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
  expect(document.querySelector('[data-testid="node-risk-evidence"]')?.textContent).toContain('Type evidence recorded; score unavailable')
})
