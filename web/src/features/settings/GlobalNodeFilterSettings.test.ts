// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type Component } from 'vue'
import GlobalNodeFilterSettings from './GlobalNodeFilterSettings.vue'
import { api, ApiError } from '../../api/client'
import { setLocale } from '../../locales'
import PolicyView from '../policy/PolicyView.vue'
import { SUPPORTED_PROBE_VERDICTS, validateConditionInput, type FilterCondition } from '../policy/policyTypes'

const endpoint = '/api/v1/policies/global-node-filter'
const baseline = { spec: { conditions: [{ field: 'probe_verdict', op: 'equals', value: 'available', probe_kind: 'baseline', freshness_seconds: 3600 }] }, updated_at: '2026-01-01T00:00:00Z' }
const flush = async () => { await nextTick(); await Promise.resolve(); await nextTick() }

describe('global export filter settings', () => {
  let root: HTMLDivElement
  let app: ReturnType<typeof createApp> | undefined
  const find = (id: string) => root.querySelector(`[data-testid="${id}"]`) as HTMLElement | null
  const button = (id: string) => find(id) as HTMLButtonElement
  const conditions = () => [...root.querySelectorAll('[data-testid="filter-condition"]')]
  const input = (element: HTMLInputElement | HTMLSelectElement, value: string) => {
    element.value = value
    element.dispatchEvent(new Event(element instanceof HTMLSelectElement ? 'change' : 'input', { bubbles: true }))
  }
  const mount = (view: Component = GlobalNodeFilterSettings) => {
    app = createApp({ render: () => h(view) })
    app.mount(root)
  }

  beforeEach(() => {
    vi.restoreAllMocks()
    HTMLDialogElement.prototype.showModal = function () { this.setAttribute('open', '') }
    HTMLDialogElement.prototype.close = function () { this.removeAttribute('open') }
    setLocale('zh-CN')
    root = document.createElement('div')
    document.body.append(root)
    vi.spyOn(api, 'get').mockImplementation(async (path: string) => path === endpoint ? structuredClone(baseline) : path === '/api/v1/subscriptions' ? { items: [{ id: '019520c3-8268-7000-8000-000000000001', name: '我的订阅' }], total: 1 } : {})
    vi.spyOn(api, 'put').mockImplementation(async (_path, payload: any) => ({ ...payload, updated_at: 'now' }))
  })
  afterEach(() => { app?.unmount(); app = undefined; root.remove(); setLocale('zh-CN'); vi.restoreAllMocks() })

  it('loads persisted probe kind/verdict/freshness and keeps the same GET endpoint on remount', async () => {
    mount()
    await flush()
    expect(api.get).toHaveBeenCalledWith(endpoint)
    expect(conditions()).toHaveLength(1)
    expect([...conditions()[0]!.querySelectorAll('select')].map((s) => s.value)).toEqual(['probe_verdict', 'equals', 'baseline', 'available'])
    expect(conditions()[0]!.querySelector('input[type=number]')).toBeNull()
    expect(root.textContent).toContain('当前连接版本')
    expect(root.textContent).toContain('最新有效检测')
    expect(root.textContent).toContain('未知地区或平台判定对等于与不等于（neq）均不匹配')
    expect(root.textContent).toContain('时间不自然失效')
    expect(root.textContent).toContain('queued/probing')
    expect(root.textContent).toContain('实时导出')
    expect(root.textContent).toContain('WARP')
    expect(root.textContent).toContain('节点停用、来源禁用和安全限制仍然生效')
    expect(root.textContent).not.toContain('重新发布')
    app!.unmount(); app = undefined
    mount()
    await flush()
    expect(api.get).toHaveBeenCalledTimes(2)
    expect(conditions()).toHaveLength(1)
  })

  it('edits each supported field and writes unchanged persisted payload plus new AND conditions', async () => {
    mount(); await flush()
    const first = conditions()[0]!
    input(first.querySelector('select[aria-label="运算符"]')!, 'not_equals')
    button('filter-add').click(); await flush()
    expect(conditions()).toHaveLength(2)
    input(conditions()[1]!.querySelector('select[aria-label="字段"]')!, 'protocol'); await flush()
    input(conditions()[1]!.querySelector('select[aria-label="值"]')!, 'vless'); await flush()
    button('filter-save').click(); await flush()
    expect(api.put).toHaveBeenCalledWith(endpoint, { spec: { conditions: [
      { ...baseline.spec.conditions[0], op: 'not_equals' },
      { field: 'protocol', op: 'equals', value: 'vless' },
    ] }, empty_fallback_pass: true })
    expect(root.textContent).not.toContain('未保存的修改')
    button('filter-clear').click(); await flush()
    button('filter-save').click(); await flush()
    expect(api.put).toHaveBeenLastCalledWith(endpoint, { spec: { conditions: [] }, empty_fallback_pass: true })
    expect(find('filter-empty')).not.toBeNull()
  })

  it('supports all domain fields and en-US labels, restores server values after refresh', async () => {
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true)
    setLocale('en-US'); mount(); await flush()
    const field = conditions()[0]!.querySelector('select[aria-label="Field"]') as HTMLSelectElement
    expect([...field.options].map((o) => o.value)).toEqual([
      'health_status',
      'ip_risk_band',
      'ip_risk_score',
      'exit_region',
      'platform_verdict',
      'display_name',
      'protocol',
      'source_subscription_ids',
      'probe_latency_ms',
      'probe_verdict',
    ])
    expect([...conditions()[0]!.querySelectorAll<HTMLOptionElement>('select[aria-label="Probe kind"] option')].map((o) => o.value)).toEqual(['baseline', 'geo', 'streaming', 'ai', 'speed', 'ip_risk'])
    expect([...conditions()[0]!.querySelectorAll<HTMLOptionElement>('select[aria-label="Value"] option')].map((o) => o.value)).toEqual(['available', 'abnormal', 'restricted', 'unknown', 'error', 'skipped', 'stale'])
    expect(root.textContent).toContain('current connection revision')
    expect(root.textContent).toContain('latest valid check')
    expect(root.textContent).toContain('matches neither equals nor not_equals (neq)')
    expect(root.textContent).toContain('do not naturally expire over time')
    input(field, 'display_name'); await flush()
    input(conditions()[0]!.querySelector('input[aria-label="Value"]')!, 'My node'); await flush()
    expect(find('settings-save-status')?.textContent?.trim()).toBe('Unsaved')
    button('filter-refresh').click(); await flush()
    expect(confirm).toHaveBeenCalledOnce()
    expect((conditions()[0]!.querySelector('select[aria-label="Field"]') as HTMLSelectElement).value).toBe('probe_verdict')
    expect(find('settings-save-status')?.textContent?.trim()).toBe('No unsaved changes')
  })

  it('saves the global empty-group switch and reloads its persisted state', async () => {
    let saved = true
    vi.mocked(api.get).mockImplementation(async (path: string) => path === endpoint ? { ...structuredClone(baseline), empty_fallback_pass: saved } : {})
    vi.mocked(api.put).mockImplementation(async (_path, payload: any) => { saved = payload.empty_fallback_pass; return { ...payload, updated_at: 'now' } })
    mount(); await flush()
    const toggle = find('global-empty-pass') as HTMLInputElement
    expect(toggle.checked).toBe(true)
    expect(root.textContent).toContain('空策略组使用 PASS')
    expect(root.textContent).toContain('对所有策略组生效；非空组不受影响。')
    toggle.click(); await flush()
    button('filter-save').click(); await flush()
    expect(saved).toBe(false)
    button('filter-refresh').click(); await flush()
    expect((find('global-empty-pass') as HTMLInputElement).checked).toBe(false)
    ;(find('global-empty-pass') as HTMLInputElement).click(); await flush()
    button('filter-save').click(); await flush()
    button('filter-refresh').click(); await flush()
    expect((find('global-empty-pass') as HTMLInputElement).checked).toBe(true)
  })

  it('rejects invalid kind, verdict and missing values without PUT', async () => {
    mount(); await flush()
    input(conditions()[0]!.querySelector('select[aria-label="探针类型"]')!, 'invalid'); button('filter-save').click(); await flush()
    expect(find('filter-validation-error')?.textContent).toMatch(/探针类型/)
    input(conditions()[0]!.querySelector('select[aria-label="探针类型"]')!, 'baseline')
    input(conditions()[0]!.querySelector('select[aria-label="值"]')!, 'queued'); button('filter-save').click(); await flush()
    expect(find('filter-validation-error')?.textContent).toMatch(/判定/)
    input(conditions()[0]!.querySelector('select[aria-label="字段"]')!, 'probe_latency_ms'); await flush()
    button('filter-save').click(); await flush()
    expect(find('filter-validation-error')?.textContent).toMatch(/延迟/)
    expect(api.put).not.toHaveBeenCalled()
  })

  it('supports latency, source, name and protocol input without silently changing saved conditions', async () => {
    mount(); await flush()
    const field = () => conditions()[0]!.querySelector('select[aria-label="字段"]') as HTMLSelectElement
    const value = () => conditions()[0]!.querySelector('input[aria-label="值"]') as HTMLInputElement
    input(field(), 'probe_latency_ms'); await flush()
    input(value(), '125'); await flush()
    button('filter-save').click(); await flush()
    expect(api.put).toHaveBeenLastCalledWith(endpoint, { spec: { conditions: [
      { field: 'probe_latency_ms', op: 'lte', value: '125', probe_kind: 'baseline', freshness_seconds: 3600 },
    ] }, empty_fallback_pass: true })
    input(field(), 'source_subscription_ids'); await flush(); await flush()
    const subscription = conditions()[0]!.querySelector<HTMLSelectElement>('select[aria-label="值"]')!
    expect(subscription.textContent).toContain('我的订阅')
    expect(subscription.textContent).not.toContain('019520c3')
    input(subscription, '019520c3-8268-7000-8000-000000000001'); await flush()
    button('filter-save').click(); await flush()
    expect(api.put).toHaveBeenLastCalledWith(endpoint, { spec: { conditions: [
      { field: 'source_subscription_ids', op: 'contains', value: '019520c3-8268-7000-8000-000000000001' },
    ] }, empty_fallback_pass: true })
    input(field(), 'display_name'); await flush()
    input(value(), '节点A'); await flush()
    button('filter-save').click(); await flush()
    expect(api.put).toHaveBeenLastCalledWith(endpoint, { spec: { conditions: [
      { field: 'display_name', op: 'contains', value: '节点A' },
    ] }, empty_fallback_pass: true })
    input(value(), '中'.repeat(100)); await flush()
    button('filter-save').click(); await flush()
    expect(find('filter-validation-error')?.textContent).toContain('255 字节')
  })

  it('treats only a missing record as empty; read failures do not unlock an empty save', async () => {
    vi.mocked(api.get).mockImplementation(async (path: string) => {
      if (path === endpoint) throw new Error('database unavailable')
      return {}
    })
    mount(); await flush()
    expect(find('filter-request-error')?.textContent).toContain('database unavailable')
    expect(find('filter-empty')).toBeNull()
    expect(button('filter-save')).toBeNull()
    expect(api.put).not.toHaveBeenCalled()
    app!.unmount(); app = undefined
    vi.mocked(api.get).mockImplementation(async (path: string) => {
      if (path === endpoint) throw new ApiError(404, 'not_found', 'missing')
      return {}
    })
    mount(); await flush()
    expect(find('filter-empty')).not.toBeNull()
  })

  it('retains edited conditions and shows the server error on failed PUT', async () => {
    vi.mocked(api.put).mockRejectedValue(new Error('write rejected'))
    mount(); await flush()
    button('filter-add').click(); await flush()
    button('filter-save').click(); await flush()
    expect(conditions()).toHaveLength(2)
    expect(find('settings-save-status')?.textContent?.trim()).toBe('未保存')
    expect(find('filter-request-error')?.textContent).toContain('write rejected')
  })

  it.each(['settings', 'policy'] as const)('preserves supported abnormal/skipped verdicts through the %s editor and saved-config consumer', async entry => {
    let persisted: FilterCondition[] = [
      { field: 'probe_verdict', op: 'equals', value: 'abnormal', probe_kind: 'baseline' },
      { field: 'probe_verdict', op: 'not_equals', value: 'skipped', probe_kind: 'geo' },
    ]
    const config = () => ({ spec: { conditions: structuredClone(persisted) }, empty_fallback_pass: true, updated_at: 'now' })
    const get = vi.spyOn(api, 'get').mockImplementation(async (path: string) => path === endpoint ? config() : { items: [], total: 0 })
    const put = vi.spyOn(api, 'put').mockImplementation(async (_path, payload: any) => {
      persisted = structuredClone(payload.spec.conditions)
      return config()
    })
    vi.spyOn(api, 'post').mockResolvedValue({ valid: true })
    const settle = async () => { for (let i = 0; i < 10; i++) await Promise.resolve(); await nextTick() }
    const open = async () => {
      if (entry === 'policy') (root.querySelector('[data-testid="global-filter-btn"]') as HTMLButtonElement).click()
      await settle()
    }
    mount(entry === 'policy' ? PolicyView : GlobalNodeFilterSettings)
    await settle()
    await open()
    expect(conditions()).toHaveLength(2)
    const verdictSelects = () => conditions().map(row => row.querySelector<HTMLSelectElement>('select[aria-label="值"]')!)
    expect(verdictSelects().map(select => select.value)).toEqual(['abnormal', 'skipped'])
    expect([...verdictSelects()[0].options].map(option => option.value)).toEqual([...SUPPORTED_PROBE_VERDICTS])
    const unchanged = structuredClone(persisted)
    button('filter-save').click()
    await settle()
    expect(find('filter-validation-error')).toBeNull()
    expect(put).toHaveBeenCalledWith(endpoint, { spec: { conditions: unchanged }, empty_fallback_pass: true })

    await open()
    input(verdictSelects()[0], 'skipped')
    input(verdictSelects()[1], 'abnormal')
    await settle()
    const changed = [
      { ...unchanged[0], value: 'skipped' },
      { ...unchanged[1], value: 'abnormal' },
    ]
    button('filter-save').click()
    await settle()
    expect(put).toHaveBeenLastCalledWith(endpoint, { spec: { conditions: changed }, empty_fallback_pass: true })
    expect(put).toHaveBeenCalledTimes(2)
    // Both the settings view and Policy shortcut consume the saved endpoint, without remapping verdicts.
    app!.unmount(); app = undefined
    mount(entry === 'policy' ? PolicyView : GlobalNodeFilterSettings)
    await settle()
    await open()
    expect(get).toHaveBeenCalledWith(endpoint)
    expect(verdictSelects().map(select => select.value)).toEqual(['skipped', 'abnormal'])
    expect(persisted.map(validateConditionInput)).toEqual([null, null])
    expect(root.textContent).not.toContain('未保存的修改')
  })

  it('keeps the existing Policy page entry and corrects its credential-version claim', async () => {
    // PolicyView has other independently loaded resources; avoid exercising those unrelated endpoints.
    vi.spyOn(api, 'post').mockResolvedValue({})
    mount(PolicyView); await flush()
    const entry = root.querySelector('[data-testid="global-filter-btn"]') as HTMLButtonElement
    expect(entry).not.toBeNull()
    entry.click(); await flush()
    const scope = root.querySelector<HTMLDetailsElement>('[data-testid="global-filter-settings"] details')!
    expect(scope.open).toBe(false)
    scope.querySelector('summary')!.click(); await flush()
    expect(scope.open).toBe(true)
    expect(scope.textContent).toContain('queued/probing')
    expect(scope.textContent).toContain('实时导出')
    expect(scope.textContent).toContain('WARP')
    expect(scope.textContent).toContain('当前连接版本')
    expect(scope.textContent).toContain('节点停用、来源禁用和安全限制仍然生效')
    expect(root.textContent).not.toContain('重新发布')
    expect(root.textContent).toContain('空条件不做额外软筛选')
    expect(root.textContent).not.toContain('硬性准入规则')
    expect(root.textContent).not.toContain('全量准入节点')
  })

  it('displays updated candidate-scope guidance without retired admission rules claim', async () => {
    mount(GlobalNodeFilterSettings); await flush()
    expect(root.textContent).toContain('空条件不做额外软筛选')
    expect(root.textContent).toContain('专用线路组可在策略组中关闭继承')
    expect(root.textContent).toContain('节点停用、来源禁用和安全限制仍然生效')
    expect(root.textContent).not.toContain('硬性准入规则')
    expect(root.textContent).not.toContain('全量准入节点')
  })
})
