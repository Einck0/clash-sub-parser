// @vitest-environment jsdom
import { afterEach, expect, it } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { setLocale } from '../../locales'
import { normalizeNode } from '../nodes/nodeView'
import NodeCompactRow from '../nodes/NodeCompactRow.vue'
import NodeDetailDrawer from '../nodes/NodeDetailDrawer.vue'
import ProbeEvidenceSheet from './ProbeEvidenceSheet.vue'
import ProbeItemsSheet from './ProbeItemsSheet.vue'
import type { ProbeItem, ProbeObservation, ProbeRun } from './probeTypes'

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
const node = normalizeNode({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'private-node', display_name: 'Sample node', protocol: 'ss', active: true, health_status: 'healthy', latency_ms: 9 })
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

it.each(['zh-CN', 'en-US'] as const)('keeps historical risk score, type and source tied to their own observation (%s)', async locale => {
  setLocale(locale)
  const typeOnly: ProbeObservation = {
    ...observation, kind: 'ip_risk', verdict: 'unknown', risk_score: undefined,
    network_class: 'datacenter', anonymizer_traits: ['vpn', 'hosting'],
    redacted_summary: 'Type evidence recorded; score unavailable',
    attempt: { executed: true, category: 'success', reason: 'fixture', raw_verdict: 'unknown', source: 'public_page' },
  }
  const scoreOnly: ProbeObservation = { ...observation, id: 'score-only', kind: 'ip_risk', risk_score: '0' }
  const refused: ProbeObservation = { ...typeOnly, id: 'refused', verdict: 'restricted', risk_score: '0', redacted_summary: 'Access restricted', attempt: undefined }
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeEvidenceSheet, {
    open: true, node, observations: [typeOnly, scoreOnly, refused], loading: false,
  }) }); app.mount(host); await nextTick()
  const cards = [...document.querySelectorAll('[data-testid="observation-card"]')]
  const unknown = locale === 'zh-CN' ? '未知' : 'Unknown'
  expect(cards[0]?.querySelector('[data-testid="observation-risk-row"]')?.textContent).toContain(unknown)
  expect(cards[0]?.querySelector('[data-testid="observation-risk-type"]')?.textContent).toContain(locale === 'zh-CN' ? '机房/服务器 · VPN' : 'Datacenter/server · VPN')
  expect(cards[0]?.querySelector('[data-testid="observation-risk-source"]')?.textContent).toContain(unknown)
  expect(cards[0]?.querySelector('[data-testid="observation-risk-source"]')?.textContent).not.toContain('public_page')
  expect(cards[0]?.textContent).toContain(new Date(sampledAt).toLocaleString())
  expect(cards[1]?.querySelector('[data-testid="observation-risk-row"]')?.textContent).toContain('0')
  expect(cards[1]?.querySelector('[data-testid="observation-risk-type"]')?.textContent).toContain(unknown)
  expect(cards[1]?.querySelector('[data-testid="observation-risk-source"]')?.textContent).toContain(unknown)
  expect(cards[2]?.querySelector('[data-testid="observation-risk-row"]')?.textContent).toContain(unknown)
  expect(cards[2]?.querySelector('[data-testid="observation-risk-type"]')?.textContent).toContain(unknown)
})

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

// Public run-observation response shape, not evidence_data or current settings.
// JSON round-tripping intentionally retains unknown server fields for leak tests.
function apiObservation(overrides: Record<string, unknown>): ProbeObservation {
  return JSON.parse(JSON.stringify({ ...observation, connection_revision: 19, ...overrides }))
}
const generationA = '019d31c0-aaaa-7000-8000-111111111111'
const generationB = '019d31c0-bbbb-7000-8000-222222222222'
const savedDNS = { source: 'saved', settings_revision: 31, generation: generationB, node_source: 'proxy-server-nameserver', bootstrap_source: 'default-nameserver', state: 'ready' }
const defaultDNS = { source: 'default', settings_revision: 0, generation: generationA, node_source: 'auto', bootstrap_source: 'auto', state: 'ready' }
const executedAttempt = { executed: true, category: 'network_error', reason: 'outbound_dial_failed', raw_verdict: 'error' }
async function mountEvidence(observations: ProbeObservation[]) {
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeEvidenceSheet, { open: true, observations, nodeMap: { [node.logicalId]: node }, loading: false, stale: true }) })
  app.mount(host); await nextTick()
  return document.querySelector('[data-testid="probe-evidence-sheet"]')!
}
function field(element: Element, testId: string): string {
  const target = element.querySelector(`[data-testid="${testId}"]`)
  expect(target, testId).not.toBeNull()
  return target!.textContent!.trim()
}

it.each(['zh-CN', 'en-US'] as const)('keeps DNS provenance, lookup observations, HTTP/platform verdicts and timings scoped to each API observation (%s)', async locale => {
  setLocale(locale)
  const zh = locale === 'zh-CN'
  const sheet = await mountEvidence([
    apiObservation({ id: 'obs-a', attempt: { ...executedAttempt, reason: 'contract_matched', category: '', raw_verdict: 'available', dns: defaultDNS }, safe_detail: { elapsed_ms: 42, configured_timeout_ms: 5000 }, platforms: { netflix: { verdict: 'available', reason: 'contract_matched', status_code: 204 } } }),
    apiObservation({ id: 'obs-b', verdict: 'error', redacted_summary: 'profile=baseline reason=outbound_dial_failed', attempt: executedAttempt, safe_detail: { dns: savedDNS, dns_query: { stage: 'outbound_unknown', code: 'outbound_dial_failed', observed: [
      { stage: 'ech', method: 'resolve_ech', code: 'ech_material_returned', count: 2 },
      { stage: 'node_address', method: 'lookup_ipv4', code: 'address_returned', count: 1 },
    ] }, elapsed_ms: 89, configured_timeout_ms: 6000 } }),
  ])
  const cards = sheet.querySelectorAll('[data-testid="observation-card"]')
  expect(cards).toHaveLength(2)
  const first = cards[0]!, second = cards[1]!
  expect(field(first, 'observation-dns-source')).toBe(zh ? '内置默认值 · 尚未保存' : 'Built-in defaults · not saved')
  expect(field(first, 'observation-dns-revision')).toBe('rev 0')
  expect(field(first, 'observation-dns-generation')).toBe(generationA)
  expect(field(first, 'observation-dns-node-source')).toBe(zh ? '自动选择' : 'Automatic selection')
  expect(field(first, 'observation-dns-bootstrap-source')).toBe(zh ? '自动选择' : 'Automatic selection')
  expect(field(first, 'observation-dns-not-observed')).toBe(zh ? '未记录解析器返回' : 'No resolver returns recorded')
  expect(field(first, 'observation-dns-terminal')).toContain(zh ? '未记录终止阶段' : 'No terminal stage recorded')
  expect(field(first, 'observation-elapsed')).toContain(zh ? '实际耗时42 ms' : 'Actual elapsed time42 ms')
  expect(field(first, 'observation-timeout')).toContain(zh ? '配置超时5000 ms' : 'Configured timeout5000 ms')
  expect(first.textContent).not.toContain(generationB)
  expect(first.textContent).not.toContain('6000 ms')
  expect(first.textContent).toContain('HTTP 204')
  expect(first.textContent).toContain('NETFLIX')
  expect(first.textContent).toContain(zh ? '可用' : 'Available')
  expect(first.textContent).toContain(zh ? '观测连接修订 19' : 'Observed connection revision 19')
  expect(field(second, 'observation-dns-source')).toBe(zh ? '已保存配置' : 'Saved configuration')
  expect(field(second, 'observation-dns-revision')).toBe('rev 31')
  expect(field(second, 'observation-dns-generation')).toBe(generationB)
  expect(field(second, 'observation-dns-node-source')).toBe('proxy-server-nameserver')
  expect(field(second, 'observation-dns-bootstrap-source')).toBe('default-nameserver')
  expect(field(second, 'observation-dns-terminal')).toContain(zh ? '出站连接失败，具体阶段未知' : 'Outbound connection failed; exact stage unknown')
  const returns = second.querySelectorAll('[data-testid="observation-dns-lookup"]')
  expect(returns).toHaveLength(2)
  expect(returns[0]!.textContent).toContain(zh ? '动态 ECH' : 'Dynamic ECH')
  expect(returns[0]!.textContent).toContain(zh ? '已返回 ECH 配置数据' : 'ECH configuration data returned')
  expect(returns[0]!.textContent).toContain(zh ? '2 次' : '2 returns')
  expect(returns[1]!.textContent).toContain(zh ? 'IPv4 地址解析' : 'IPv4 address lookup')
  expect(returns[1]!.textContent).toContain(zh ? '已返回地址' : 'Address returned')
  expect(returns[1]!.textContent).toContain(zh ? '1 次' : '1 returns')
  expect(second.textContent).not.toContain(generationA)
  expect(field(second, 'observation-timing')).not.toContain('5000 ms')
  expect(field(second, 'observation-timing')).toContain('89 ms')
  expect(field(second, 'observation-timing')).toContain('6000 ms')
  expect(second.textContent).not.toMatch(/ECH accepted|ECH valid|ECH 验证成功/)
  expect(field(second, 'observation-dns-evidence')).toContain(zh ? '方法返回不等于线上 DNS 查询或节点连接成功' : 'A method return is not a wire DNS query or node connection success')
  expect(sheet.textContent).toContain(zh ? '上次成功载入' : 'previously loaded') // Existing stale-snapshot notice.
  const generation = first.querySelector('[data-testid="observation-dns-generation"]')!
  expect(generation.className).toContain('break-all')
  expect(generation.className).toContain('[overflow-wrap:anywhere]')
  expect(sheet.textContent).not.toMatch(/obs-a|obs-b|private-node/)
})

it.each(['zh-CN', 'en-US'] as const)('uses whole attempt objects before same-observation safe_detail and never derives lookups from a lease (%s)', async locale => {
  setLocale(locale)
  const sheet = await mountEvidence([apiObservation({ attempt: { ...executedAttempt, dns: { ...defaultDNS, node_source: undefined }, dns_query: {} }, safe_detail: { dns: savedDNS, dns_query: { stage: 'ech', code: 'ech_lookup_failed', observed: [{ stage: 'ech', method: 'resolve_ech', code: 'ech_lookup_failed', count: 1 }] } } })])
  const card = sheet.querySelector('[data-testid="observation-card"]')!
  expect(field(card, 'observation-dns-source')).toBe(locale === 'zh-CN' ? '内置默认值 · 尚未保存' : 'Built-in defaults · not saved')
  expect(field(card, 'observation-dns-node-source')).toBe(locale === 'zh-CN' ? '当时未记录／未知' : 'Not recorded / unknown')
  expect(field(card, 'observation-dns-revision')).toBe('rev 0')
  expect(card.textContent).not.toContain(generationB)
  expect(card.querySelectorAll('[data-testid="observation-dns-lookup"]')).toHaveLength(0)
  expect(field(card, 'observation-dns-not-observed')).toBe(locale === 'zh-CN' ? '未记录解析器返回' : 'No resolver returns recorded')
})

it.each(['zh-CN', 'en-US'] as const)('labels actual elapsed, budget, legacy and missing time fields truthfully (%s)', async locale => {
  setLocale(locale)
  const missing = locale === 'zh-CN' ? '当时未记录／未知' : 'Not recorded / unknown'
  const sheet = await mountEvidence([
    apiObservation({ id: 'legacy', safe_detail: { timeout: 1234 } }),
    apiObservation({ id: 'missing', latency_ms: 731, attempt: { ...executedAttempt, started_at: sampledAt, finished_at: sampledAt, budget_limit: 9999 } }),
    apiObservation({ id: 'zero', safe_detail: { elapsed_ms: 0, configured_timeout_ms: 0, timeout: 9999 } }),
    apiObservation({ id: 'invalid', safe_detail: { elapsed_ms: -1, configured_timeout_ms: 1.5, timeout: 'SECRET_TIME' } }),
    apiObservation({ id: 'budget-only', safe_detail: { elapsed_ms: Number.MAX_SAFE_INTEGER + 1, configured_timeout_ms: 5000 } }),
    apiObservation({ id: 'elapsed-only', safe_detail: { elapsed_ms: 42, configured_timeout_ms: '5000' } }),
  ])
  const cards = sheet.querySelectorAll('[data-testid="observation-card"]')
  expect(field(cards[0]!, 'observation-legacy-time')).toContain(locale === 'zh-CN' ? '历史时间字段，用途未记录' : 'Historical time field; purpose not recorded')
  expect(field(cards[0]!, 'observation-legacy-time')).toContain('1234')
  expect(field(cards[0]!, 'observation-legacy-time')).not.toContain('ms')
  expect(cards[0]!.querySelector('[data-testid="observation-elapsed"]')).toBeNull()
  expect(field(cards[0]!, 'observation-timeout-unknown')).toContain(missing)
  expect(field(cards[1]!, 'observation-timing-unknown')).toContain(missing)
  expect(field(cards[1]!, 'observation-timing')).not.toMatch(/731|9999/)
  expect(field(cards[1]!, 'observation-dns-source')).toBe(missing)
  expect(field(cards[1]!, 'observation-dns-revision')).toBe(missing)
  expect(field(cards[1]!, 'observation-dns-generation')).toBe(missing)
  expect(field(cards[2]!, 'observation-elapsed')).toContain('0 ms')
  expect(field(cards[2]!, 'observation-timeout')).toContain('0 ms')
  expect(cards[2]!.querySelector('[data-testid="observation-legacy-time"]')).toBeNull()
  expect(field(cards[3]!, 'observation-timing-unknown')).toContain(missing)
  expect(cards[4]!.querySelector('[data-testid="observation-elapsed"]')).toBeNull()
  expect(field(cards[4]!, 'observation-timeout')).toContain('5000 ms')
  expect(field(cards[5]!, 'observation-elapsed')).toContain('42 ms')
  expect(cards[5]!.querySelector('[data-testid="observation-timeout"]')).toBeNull()
  expect(sheet.innerHTML).not.toContain('SECRET_TIME')
})

it.each(['zh-CN', 'en-US'] as const)('keeps environment category distinct from terminal and observed evidence (%s)', async locale => {
  setLocale(locale)
  const sheet = await mountEvidence([
    apiObservation({ id: 'environment', verdict: 'error', attempt: { ...executedAttempt, category: 'environment', reason: 'dns_environment_failed', dns_query: { stage: 'dns_runtime', code: 'dns_environment_failed', environment: false, observed: [{ stage: 'bootstrap', method: 'lookup_ipv6', code: 'dns_lookup_timeout', count: 3 }] } } }),
    apiObservation({ id: 'network', verdict: 'error', attempt: { ...executedAttempt, dns_query: { stage: 'ech', code: 'ech_lookup_failed', environment: true } } }),
  ])
  const cards = sheet.querySelectorAll('[data-testid="observation-card"]')
  expect(field(cards[0]!, 'observation-attempt-box')).toContain(locale === 'zh-CN' ? '探针环境故障' : 'Probe environment failure')
  expect(field(cards[0]!, 'observation-dns-terminal')).toContain(locale === 'zh-CN' ? 'DNS 运行环境故障' : 'DNS runtime environment failed')
  expect(field(cards[0]!, 'observation-dns-lookup')).toContain(locale === 'zh-CN' ? '上游域名引导' : 'Upstream hostname bootstrap')
  expect(field(cards[0]!, 'observation-dns-lookup')).toContain(locale === 'zh-CN' ? 'DNS 解析超时' : 'DNS lookup timed out')
  expect(field(cards[0]!, 'observation-dns-lookup')).toContain(locale === 'zh-CN' ? '3 次' : '3 returns')
  expect(field(cards[1]!, 'observation-attempt-box')).toContain(locale === 'zh-CN' ? '网络故障' : 'Network error')
  expect(field(cards[1]!, 'observation-attempt-box')).not.toContain(locale === 'zh-CN' ? '探针环境故障' : 'Probe environment failure')
  expect(field(cards[1]!, 'observation-dns-terminal')).toContain(locale === 'zh-CN' ? '未取得 ECH 配置数据' : 'ECH configuration data lookup failed')
})

it.each(['zh-CN', 'en-US'] as const)('shows unavailable target DNS roles through the bounded evidence allowlist (%s)', async locale => {
  setLocale(locale)
  const sheet = await mountEvidence([
    apiObservation({ verdict: 'error', attempt: { ...executedAttempt, category: 'environment', reason: 'dns_role_unavailable', dns_query: { stage: 'target_address', code: 'dns_role_unavailable', environment: false, observed: [
      { stage: 'target_address', method: 'lookup_ipv4', code: 'dns_role_unavailable', count: 1 },
      { stage: 'target_address', method: 'exchange', code: 'dns_role_unavailable', count: 2 },
      { stage: 'node_address', method: 'lookup_ipv4', code: 'dns_role_unavailable', count: 1 },
      { stage: 'target_address', method: 'lookup_ipv4', code: 'address_returned', count: 1 },
      { stage: 'target_address', method: 'SECRET_ROLE_METHOD', code: 'dns_role_unavailable', count: 1 },
    ] } } }),
  ])
  const card = sheet.querySelector('[data-testid="observation-card"]')!
  expect(field(card, 'observation-attempt-box')).toContain(locale === 'zh-CN' ? '探针环境故障' : 'Probe environment failure')
  expect(field(card, 'observation-dns-terminal')).toBe(locale === 'zh-CN' ? '终止归属: 目标地址 · 所需目标 DNS 角色不可用' : 'Terminal attribution: Target address · Required target DNS role unavailable')
  const rows = card.querySelectorAll('[data-testid="observation-dns-lookup"]')
  expect(rows).toHaveLength(2)
  expect([...rows].map(row => row.textContent).join(' ')).toContain(locale === 'zh-CN' ? 'DNS 消息交换' : 'DNS message exchange')
  expect(card.querySelector('[data-testid="observation-dns-unknown-lookup"]')).not.toBeNull()
  expect(sheet.innerHTML).not.toMatch(/SECRET_ROLE_METHOD|target_address|dns_role_unavailable/)
})

it.each(['zh-CN', 'en-US'] as const)('rejects unknown DNS tokens, invalid combinations and extra secret-bearing data without echoing it (%s)', async locale => {
  setLocale(locale)
  const secret = 'SECRET_DNS_SENTINEL'
  const sheet = await mountEvidence([apiObservation({
    redacted_summary: `profile=baseline reason=dns_${secret}`,
    evidence_data: JSON.stringify({ dns: savedDNS, raw: secret }),
    attempt: { ...executedAttempt, reason: `dns_${secret}`, config_fingerprint: secret, dns: { source: `https://${secret}/?token=secret`, settings_revision: -1, generation: `https://${secret}`, node_source: secret, bootstrap_source: '__proto__', state: secret, fallback_reason: secret, ech: secret }, dns_query: { stage: secret, code: 'dns_lookup_timeout', observed: [
      { stage: 'ech', method: 'lookup_ipv4', code: 'node_dns_no_address', count: 1 },
      { stage: 'node_address', method: 'resolve_ech', code: 'ech_material_returned', count: 1 },
      { stage: 'ech', method: 'resolve_ech', code: secret, count: 1 },
      { stage: 'bootstrap', method: secret, code: 'dns_lookup_timeout', count: 1 },
      { stage: 'node_address', method: 'lookup_ip', code: 'address_returned', count: 0 },
      { stage: 'node_address', method: 'lookup_ip', code: 'address_returned', count: 1.5 },
      { stage: 'ech', method: 'resolve_ech', code: 'ech_material_returned', count: 256 },
      { stage: 'ech', method: 'resolve_ech', code: 'ech_material_returned', count: 200, ech_material: secret },
      { stage: 'ech', method: 'resolve_ech', code: 'ech_material_returned', count: 100 },
    ], raw_error: secret } },
    safe_detail: { dns: savedDNS, dns_query: { stage: 'ech', code: 'ech_lookup_failed' }, url: `https://${secret}`, query_name: secret, answers: [secret], body: secret },
  })])
  const card = sheet.querySelector('[data-testid="observation-card"]')!
  expect(field(card, 'observation-dns-source')).toBe(locale === 'zh-CN' ? '当时未记录／未知' : 'Not recorded / unknown')
  expect(field(card, 'observation-dns-generation')).toBe(locale === 'zh-CN' ? '当时未记录／未知' : 'Not recorded / unknown')
  expect(field(card, 'observation-dns-terminal')).toContain(locale === 'zh-CN' ? '未知终止阶段／结果' : 'Unknown terminal stage / result')
  expect(field(card, 'observation-dns-unknown-lookup')).toContain(locale === 'zh-CN' ? '无法识别' : 'unknown observations')
  expect(card.querySelectorAll('[data-testid="observation-dns-lookup"]')).toHaveLength(1)
  expect(field(card, 'observation-dns-lookup')).toContain(locale === 'zh-CN' ? '255 次' : '255 returns')
  expect(field(card, 'observation-attempt-box')).toContain(locale === 'zh-CN' ? '未知 DNS 原因' : 'Unknown DNS reason')
  expect(sheet.innerHTML).not.toMatch(new RegExp(`${secret}|https://|__proto__`))
  expect(sheet.textContent).not.toContain(generationB)
})

it.each(['zh-CN', 'en-US'] as const)('rejects success tokens as terminal attribution, mismatched stage/code and oversized observation sets (%s)', async locale => {
  setLocale(locale)
  const sheet = await mountEvidence([
    apiObservation({ id: 'success-not-terminal', attempt: { ...executedAttempt, dns_query: { stage: 'ech', code: 'ech_material_returned', observed: Array.from({ length: 65 }, () => ({ stage: 'ech', method: 'resolve_ech', code: 'ech_material_returned', count: 1 })) } } }),
    apiObservation({ id: 'invalid-pair', attempt: { ...executedAttempt, dns_query: { stage: 'node_address', code: 'ech_lookup_failed', observed: [{ stage: 'ech', method: 'resolve_ech', code: 'address_returned', count: 1 }] } } }),
  ])
  for (const card of sheet.querySelectorAll('[data-testid="observation-card"]')) {
    expect(field(card, 'observation-dns-terminal')).toContain(locale === 'zh-CN' ? '未知终止阶段／结果' : 'Unknown terminal stage / result')
    expect(card.querySelectorAll('[data-testid="observation-dns-lookup"]')).toHaveLength(0)
    expect(field(card, 'observation-dns-not-observed')).toBe(locale === 'zh-CN' ? '未记录解析器返回' : 'No resolver returns recorded')
    expect(card.querySelector('[data-testid="observation-dns-unknown-lookup"]')).not.toBeNull()
  }
})

it.each(['zh-CN', 'en-US'] as const)('uses localized DNS reasons in the execution item and its exact shared observation consumer (%s)', async locale => {
  setLocale(locale)
  const selected = ref<ProbeItem | null>(null)
  const item: ProbeItem = { id: 'item-dns', run_id: run.id, node_logical_id: node.logicalId, kind: 'baseline', connection_revision: 19, state: 'completed', reason: 'dns_lookup_timeout', observation_id: observation.id, created_at: sampledAt, updated_at: sampledAt }
  const exact = apiObservation({ verdict: 'error', redacted_summary: 'profile=baseline reason=dns_lookup_timeout', attempt: { ...executedAttempt, reason: 'dns_lookup_timeout', dns: savedDNS, dns_query: { stage: 'node_address', code: 'dns_lookup_timeout' } } })
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeItemsSheet, {
    open: true, run, nodeMap: { [node.logicalId]: node }, items: [item], total: 1, page: 1, pageSize: 25, requestedPage: 1, loaded: true, loading: false, stale: false, error: '', selectedItem: selected.value, observation: selected.value ? exact : null, observationLoading: false, observationError: '',
    onInspect: (value: ProbeItem) => { selected.value = value }, 'onClose-observation': () => { selected.value = null },
  }) })
  app.mount(host); await nextTick()
  const row = document.querySelector('[data-testid="probe-item-row"]')!
  expect(row.textContent).toContain(locale === 'zh-CN' ? 'DNS 解析超时' : 'DNS lookup timed out')
  expect(row.textContent).not.toContain('dns_lookup_timeout')
  const inspect = [...row.querySelectorAll('button')].find(button => button.textContent?.includes(locale === 'zh-CN' ? '查看该项精确观测' : 'Inspect exact observation'))!
  inspect.click(); await nextTick(); await nextTick()
  const card = document.querySelector('[data-testid="observation-card"]')!
  expect(card).not.toBeNull()
  expect(field(card, 'observation-dns-generation')).toBe(generationB)
  expect(field(card, 'observation-dns-terminal')).toContain(locale === 'zh-CN' ? 'DNS 解析超时' : 'DNS lookup timed out')
  expect(card.textContent).not.toContain('dns_lookup_timeout')
  setLocale(locale === 'zh-CN' ? 'en-US' : 'zh-CN'); await nextTick()
  expect(field(card, 'observation-dns-source')).toBe(locale === 'zh-CN' ? 'Saved configuration' : '已保存配置')
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
  await nextTick(); await nextTick()
  expect(selected.value).toBeNull()
  expect(document.querySelector('[data-testid="observation-card"]')).toBeNull()
  expect(document.querySelector('[data-testid="probe-item-row"]')).not.toBeNull()
})

it.each(['zh-CN', 'en-US'] as const)('localizes initialization/control failures without presenting them as resolver method returns (%s)', async locale => {
  setLocale(locale)
  const terminals = [
    ['initialization', 'dns_initialization_failed', 'DNS 初始化失败', 'DNS initialization failed'],
    ['initialization', 'dns_egress_denied', 'DNS 出站被拒绝', 'DNS egress denied'],
    ['control', 'ipc_listen_failed', '探针通信监听失败', 'Probe IPC listener failed'],
    ['control', 'session_admission_failed', '探针会话准入失败', 'Probe session admission failed'],
    ['control', 'node_build_failed', '节点出站构建失败', 'Node outbound construction failed'],
    ['control', 'ipc_invalid_operation', '探针通信操作无效', 'Invalid probe IPC operation'],
    ['control', 'session_closed', '探针会话已关闭', 'Probe session closed'],
    ['control', 'worker_dial_failed', '探针工作进程连接失败', 'Probe worker connection failed'],
    ['control', 'worker_reply_invalid', '探针工作进程响应无效', 'Invalid probe worker reply'],
  ] as const
  const sheet = await mountEvidence(terminals.map(([stage, code], index) => apiObservation({ id: `terminal-${index}`, verdict: 'skipped', redacted_summary: `profile=baseline reason=${code}`, attempt: { executed: false, category: 'environment', reason: code, raw_verdict: 'skipped', dns_query: { stage, code } } })))
  const cards = sheet.querySelectorAll('[data-testid="observation-card"]')
  terminals.forEach(([, code, zh, en], index) => {
    expect(field(cards[index]!, 'observation-dns-terminal')).toContain(locale === 'zh-CN' ? zh : en)
    expect(cards[index]!.textContent).not.toContain(code)
    expect(cards[index]!.querySelectorAll('[data-testid="observation-dns-lookup"]')).toHaveLength(0)
    expect(field(cards[index]!, 'observation-dns-not-observed')).toBe(locale === 'zh-CN' ? '未记录解析器返回' : 'No resolver returns recorded')
  })
})
