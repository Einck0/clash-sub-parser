// @vitest-environment jsdom
import { afterEach, expect, it } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { setLocale } from '../../locales'
import NodeDetailDrawer from '../nodes/NodeDetailDrawer.vue'
import { normalizeNode, type NodeRecord } from '../nodes/nodeView'

let app: ReturnType<typeof createApp> | undefined
let host: HTMLDivElement | undefined
afterEach(() => { app?.unmount(); host?.remove(); app = undefined; host = undefined; setLocale('zh-CN') })

async function mountCurrentNode(node: NodeRecord) {
  host = document.createElement('div')
  document.body.appendChild(host)
  app = createApp({ render: () => h(NodeDetailDrawer, {
    modelValue: true, node: normalizeNode(node), sourceHistory: null, loadingSourceHistory: false,
    sourceHistoryError: '', probeState: 'idle', probeFeedback: '', savingConnection: false,
  }) })
  app.mount(host)
  await nextTick()
  return document.body.querySelector('[data-drawer-panel]')!
}

it('renders current-node anonymous preflight findings with their limitations and per-check evidence', async () => {
  setLocale('zh-CN')
  const dialog = await mountCurrentNode({
    logical_id: 'node-1', display_name: 'Current node', protocol: 'ss', active: true,
    probe_eligibility: { eligible: true, reason: 'eligible' },
    capabilities: { ai: { verdict: 'available', observed_at: '2026-11-25T11:00:00Z', platforms: {
      openai: {
        verdict: 'available', evidence_scope: 'anonymous_preflight', sub_tier: 'full',
        checks: { chatgpt_web: { verdict: 'available', status_code: 200, evidence_scope: 'anonymous_preflight' } },
      },
    } } },
  })
  const preflight = [...dialog.querySelectorAll<HTMLElement>('[title]')]
    .find(element => element.textContent?.includes('OpenAI 预检通过'))
  expect(preflight).toBeDefined()
  expect(preflight!.title).toContain('匿名公开入口预检')
  expect(preflight!.title).toContain('账号登录、付费模型')
  expect(preflight!.title).toContain('API 鉴权、API 调用和模型推理未检测')
  expect(preflight!.title).toContain('网页入口: 已确认 · HTTP 200')
  expect(document.body.querySelectorAll('[data-drawer-panel]')).toHaveLength(1)
})

it('shows current node findings without exposing internal object keys or fingerprints', async () => {
  setLocale('zh-CN')
  const dialog = await mountCurrentNode({
    logical_id: 'node_private', display_name: 'Current node', protocol: 'ss', active: true,
    probe_eligibility: { eligible: true, reason: 'eligible' }, health_status: 'healthy', latency_ms: 42,
    capabilities: { baseline: { verdict: 'available', latency_ms: 42, observed_at: '2026-11-15T11:00:00Z',
      summary: '节点 node_private 已连接，run_private obs_private sha256:private_digest',
    } },
  })
  const evidence = dialog.querySelector('[data-testid="node-baseline-evidence"]')!
  expect(evidence.textContent).toContain('已连接')
  expect(dialog.querySelector('[data-testid="node-drawer-health-badge"]')?.textContent).toContain('健康')
  expect(dialog.querySelector('[data-testid="node-drawer-latency-badge"]')?.textContent).toContain('42 ms')
  expect(document.body.textContent).not.toMatch(/run_private|node_private|obs_private|private_digest/)
})

it.each(['zh-CN', 'en-US'] as const)('does not promote a previous baseline finding to current connectivity (%s)', async locale => {
  setLocale(locale)
  const dialog = await mountCurrentNode({
    logical_id: 'changed', display_name: 'Changed endpoint', protocol: 'ss', active: true,
    probe_eligibility: { eligible: true, reason: 'eligible' },
    connection_revision: 2, health_status: 'unknown', probe_stale: true,
    capabilities: { baseline: { verdict: 'error', stale: true,
      observed_at: '2026-11-30T01:24:29Z', summary: 'reason=transport_error',
    } },
  })
  expect(dialog.querySelector('[data-testid="node-drawer-health-badge"]')?.textContent)
    .toContain(locale === 'zh-CN' ? '未知' : 'Unknown')
  expect(dialog.querySelector('[data-testid="node-current-connection-revision"]')?.textContent)
    .toContain(locale === 'zh-CN' ? '当前连接版本: 2' : 'Current connection revision: 2')
  expect(dialog.querySelector('[data-testid="node-baseline-not-current"]')?.textContent)
    .toContain(locale === 'zh-CN' ? '原始结论不代表当前连接状态' : 'the recorded verdict does not establish current connectivity')
  expect(dialog.querySelector('[data-testid="node-baseline-evidence"]')?.textContent).toContain('2026-11-30T01:24:29Z')
  expect(dialog.querySelector('[data-testid="node-drawer-latency-badge"]')?.textContent).not.toMatch(/\d+\s*ms/)
})
