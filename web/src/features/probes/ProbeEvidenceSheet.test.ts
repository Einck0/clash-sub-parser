// @vitest-environment jsdom
import { afterEach, expect, it } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { setLocale } from '../../locales'
import { normalizeNode } from '../nodes/nodeView'
import ProbeEvidenceSheet from './ProbeEvidenceSheet.vue'
import type { ProbeObservation, ProbeRun } from './probeTypes'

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
  ['zh-CN', false, 'observation_save_failed'], ['en-US', false, 'observation_save_failed'],
  ['zh-CN', true, 'observation_save_failed'], ['en-US', true, 'observation_save_failed'],
  ['zh-CN', false, 'risk_result_save_failed'], ['en-US', false, 'risk_result_save_failed'],
  ['zh-CN', true, 'risk_result_save_failed'], ['en-US', true, 'risk_result_save_failed'],
] as const)('scopes failed-run evidence without changing the available observation (%s, current node=%s, %s)', async (locale, currentNode, failureReason) => {
  setLocale(locale)
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeEvidenceSheet, {
    open: true, run: { ...run, failure_reason: failureReason }, node: currentNode ? node : null, nodeMap: { [node.logicalId]: node },
    observations: [observation], loading: false,
  }) }); app.mount(host); await nextTick()
  const sheet = document.querySelector('[data-testid="probe-evidence-sheet"]')!
  const state = sheet.querySelector('[data-testid="evidence-run-state-badge"]')!
  expect(state.textContent?.trim()).toBe(locale === 'zh-CN' ? '整次任务: 已失败' : 'Entire run: Failed')
  expect(state.className).toContain('error')
  const reason = sheet.querySelector('[data-testid="evidence-run-failure-reason"]')!
  expect(reason.textContent).toContain(locale === 'zh-CN' ? '整次任务执行原因' : 'Entire run execution reason')
  expect(reason.textContent).toContain(failureReason === 'observation_save_failed'
    ? locale === 'zh-CN' ? '本次任务中有检测观测保存失败' : 'An observation in this run could not be saved'
    : locale === 'zh-CN' ? '本次任务中有风险汇总保存失败，其来源观测已保存' : 'A risk summary in this run could not be saved; its source observation remains saved')
  expect(reason.textContent).toMatch(locale === 'zh-CN' ? /查看执行项/ : /inspect execution items/i)
  expect(reason.textContent).not.toMatch(/本项结果未保存|this item has no saved result|没有新观测|no new observation|no outbound/i)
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

it.each(['zh-CN', 'en-US'] as const)('shows an active run execution note without inventing an observation failure in %s', async locale => {
  setLocale(locale)
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeEvidenceSheet, {
    open: true, run: { ...run, state: 'running', failure_reason: undefined, execution_note: 'execution_owner_unconfirmed' },
    observations: [observation], loading: false,
  }) })
  app.mount(host); await nextTick()
  const sheet = document.querySelector('[data-testid="probe-evidence-sheet"]')!
  expect(sheet.textContent).toContain(locale === 'zh-CN' ? '其他实例可能仍在执行' : 'another instance may still be executing')
  expect(sheet.querySelector('[data-testid="evidence-run-failure-reason"]')).toBeNull()
  expect(sheet.querySelector('[data-testid="observation-card"]')?.textContent).toContain('HTTP 204')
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
