// @vitest-environment jsdom
import { afterEach, expect, it } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { setLocale } from '../../locales'
import { normalizeNode } from '../nodes/nodeView'
import ProbeEvidenceSheet from './ProbeEvidenceSheet.vue'
import { formatObservationReasonLabel, type ProbeObservation, type ProbeRun } from './probeTypes'

const sampledAt = '2026-11-30T18:00:00Z'
const run: ProbeRun = {
  id: 'private-run', state: 'failed', failure_reason: 'risk_result_save_failed',
  created_at: '2026-11-30T17:59:00Z', updated_at: sampledAt, deadline_at: sampledAt,
  idempotency_key: '', actor_scope: '', config_revision: '',
}
const observation: ProbeObservation = {
  id: 'private-observation', probe_run_id: run.id, node_logical_id: 'private-node',
  kind: 'baseline', verdict: 'available', observed_at: sampledAt, latency_ms: 9,
  evidence_digest: '', redacted_summary: 'profile=baseline version=v1 verdict=available reason=contract_matched status=204 latency_ms=9',
}
const node = normalizeNode({ logical_id: 'private-node', display_name: 'Sample node', protocol: 'ss', active: true, health_status: 'healthy', latency_ms: 9 })
let app: ReturnType<typeof createApp> | undefined
let host: HTMLDivElement | undefined
afterEach(() => { app?.unmount(); host?.remove(); app = undefined; host = undefined; setLocale('zh-CN') })

it.each([
  ['zh-CN', false], ['en-US', false], ['zh-CN', true], ['en-US', true],
] as const)('scopes failed-run evidence without changing the available observation (%s, current node=%s)', async (locale, currentNode) => {
  setLocale(locale)
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeEvidenceSheet, {
    open: true, run, node: currentNode ? node : null, nodeMap: { [node.logicalId]: node },
    observations: [observation], loading: false,
  }) }); app.mount(host); await nextTick()
  const sheet = document.querySelector('[data-testid="probe-evidence-sheet"]')!
  const state = sheet.querySelector('[data-testid="evidence-run-state-badge"]')!
  expect(state.textContent?.trim()).toBe(locale === 'zh-CN' ? '整次任务: 已失败' : 'Entire run: Failed')
  expect(state.className).toContain('error')
  const reason = sheet.querySelector('[data-testid="evidence-run-failure-reason"]')!
  expect(reason.textContent).toContain(locale === 'zh-CN' ? '整次任务执行原因' : 'Entire run execution reason')
  expect(reason.textContent).toContain(formatObservationReasonLabel('risk_result_save_failed'))
  expect(sheet.textContent).toContain(locale === 'zh-CN' ? '整次任务状态不是下方单项观测的结论' : 'The entire run state is not the verdict')
  const card = sheet.querySelector('[data-testid="observation-card"]')!
  expect(card.textContent).toContain(locale === 'zh-CN' ? '可用' : 'Available')
  expect(card.textContent).toContain(locale === 'zh-CN' ? '基础连通性' : 'Connectivity')
  expect(card.textContent).toContain('Sample node')
  expect(card.textContent).toContain('HTTP 204')
  expect(card.textContent).toContain(new Date(sampledAt).toLocaleString())
  expect(card.textContent).not.toContain(locale === 'zh-CN' ? '已失败' : 'Failed')
  expect(sheet.querySelector('[data-testid="evidence-node-health-badge"]') !== null).toBe(currentNode)
  expect(sheet.textContent).not.toMatch(/private-run|private-node|private-observation/)
})

it.each(['zh-CN', 'en-US'] as const)('retains a scoped unknown legacy failure reason in %s', async locale => {
  setLocale(locale)
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeEvidenceSheet, { open: true, run: { ...run, failure_reason: undefined }, observations: [observation], loading: false }) })
  app.mount(host); await nextTick()
  expect(document.querySelector('[data-testid="evidence-run-failure-reason"]')?.textContent).toContain(locale === 'zh-CN' ? '旧记录未提供具体原因' : 'This record has no specific reason')
})

it('does not invent a run outcome for current-node evidence without a run', async () => {
  setLocale('en-US')
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeEvidenceSheet, { open: true, node, observations: [observation], loading: false }) })
  app.mount(host); await nextTick()
  expect(document.querySelector('[data-testid="evidence-node-health-badge"]')).not.toBeNull()
  expect(document.querySelector('[data-testid="evidence-run-state-badge"]')).toBeNull()
  expect(document.querySelector('[data-testid="evidence-run-failure-reason"]')).toBeNull()
  expect(document.querySelector('[data-testid="observation-card"]')?.textContent).toContain('Available')
})
