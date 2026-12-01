// @vitest-environment jsdom
import { afterEach, expect, it } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import { setLocale } from '../../locales'
import ProbeItemsSheet from './ProbeItemsSheet.vue'
import type { ProbeItem, ProbeRun } from './probeTypes'

let app: ReturnType<typeof createApp> | undefined
let host: HTMLDivElement | undefined
afterEach(() => { app?.unmount(); host?.remove(); app = undefined; host = undefined; setLocale('zh-CN') })

it.each([
  ['zh-CN', 'risk_provider_not_configured', '尚未配置风险服务'],
  ['en-US', 'risk_provider_not_configured', 'provider is not configured'],
  ['zh-CN', 'risk_provider_disabled', '风险服务已禁用'],
  ['en-US', 'risk_provider_disabled', 'provider is disabled'],
  ['zh-CN', 'risk_provider_configuration_invalid', '风险服务配置无效'],
  ['en-US', 'risk_provider_configuration_invalid', 'provider configuration is invalid'],
  ['zh-CN', 'risk_provider_adapter_unavailable', '风险查询适配器未就绪'],
  ['en-US', 'risk_provider_adapter_unavailable', 'provider query adapter is not ready'],
] as const)('shows an unqueried risk item with its real prerequisite reason (%s, %s)', async (locale, reason, expected) => {
  setLocale(locale)
  const run: ProbeRun = { id: 'run', state: 'succeeded', idempotency_key: '', actor_scope: '', config_revision: '', created_at: '2026-11-30T18:00:00Z', updated_at: '', deadline_at: '' }
  const item: ProbeItem = { id: 'item', run_id: run.id, node_logical_id: 'private-node', connection_revision: 1, kind: 'ip_risk', state: 'skipped', reason, created_at: run.created_at, updated_at: run.created_at }
  host = document.createElement('div'); document.body.append(host)
  app = createApp({ render: () => h(ProbeItemsSheet, {
    open: true, run, items: [item], total: 1, page: 1, pageSize: 25, requestedPage: 1,
    loaded: true, loading: false, stale: false, error: '', selectedItem: null, observation: null,
    observationLoading: false, observationError: '',
  }) }); app.mount(host); await nextTick()
  const row = document.querySelector('[data-testid="probe-item-row"]')!
  expect(row.textContent).toContain(locale === 'zh-CN' ? '未执行' : 'Not executed')
  expect(row.textContent).toContain(expected)
  expect(row.textContent).toContain(locale === 'zh-CN' ? '风险结论未知' : 'risk is unknown')
  expect(row.textContent).not.toContain(reason)
  expect(row.querySelector('.badge')).toBeNull() // No provider verdict was invented.
  expect([...row.querySelectorAll('button')].some(button => button.textContent?.includes(locale === 'zh-CN' ? '查看该项精确观测' : 'Inspect exact observation'))).toBe(false)
})
