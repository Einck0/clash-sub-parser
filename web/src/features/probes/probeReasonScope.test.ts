import { afterEach, expect, it } from 'vitest'
import { setLocale } from '../../locales'
import { formatObservationReasonLabel, formatProbeRunReasonLabel } from './probeTypes'

afterEach(() => setLocale('zh-CN'))

// These are the codes published by executionFailureReason and the run view's
// execution_note. Expected facts are literal assertions, not formatter output.
it.each(['zh-CN', 'en-US'] as const)('keeps aggregate diagnostics scoped to a run in %s', locale => {
  setLocale(locale)
  const cases = [
    ['execution_start_failed', '启动状态保存失败', 'start state could not be saved'],
    ['execution_owner_unconfirmed', '其他实例可能仍在执行', 'another instance may still be executing'],
    ['execution_failed', '本次任务执行出错', 'This run encountered an execution error'],
    ['observation_save_failed', '本次任务中有检测观测保存失败', 'An observation in this run could not be saved'],
    ['risk_result_save_failed', '其来源观测已保存', 'its source observation remains saved'],
    ['risk_provider_settings_read_failed', '读取风险服务配置失败', 'Risk provider settings could not be read in this run'],
    ['probe_dialing_not_configured', '探针拨号服务未配置', 'unconfigured probe dialing service'],
    ['credentials_unavailable', '探针凭据或必要连接参数缺失', 'missing probe credentials or connection parameters'],
    ['client_build_failed', '探针客户端构建失败', 'A probe client in this run could not be created'],
  ] as const
  for (const [reason, zh, en] of cases) {
    const label = formatProbeRunReasonLabel(reason)
    expect(label).toContain(locale === 'zh-CN' ? zh : en)
    expect(label).not.toMatch(/本项|此节点|this item|this node|no outbound|未执行出站|没有新观测|no new observation/i)
  }
  const saveFailure = formatProbeRunReasonLabel('observation_save_failed')
  expect(saveFailure).toContain(locale === 'zh-CN' ? '查看执行项定位未保存的结果' : 'inspect execution items to locate the unsaved result')
})

it.each(['zh-CN', 'en-US'] as const)('retains precise item and downstream-result facts in %s', locale => {
  setLocale(locale)
  expect(formatObservationReasonLabel('observation_save_failed')).toContain(locale === 'zh-CN' ? '本项结果未保存' : 'this item has no saved result')
  expect(formatObservationReasonLabel('risk_result_save_failed')).toContain(locale === 'zh-CN' ? '观测已保存，但风险汇总保存失败' : 'Observation saved, but the risk summary could not be saved')
  expect(formatObservationReasonLabel('credentials_unavailable')).toContain(locale === 'zh-CN' ? '未执行出站检测' : 'no outbound attempt')
  expect(formatObservationReasonLabel('risk_provider_adapter_unavailable')).toContain(locale === 'zh-CN' ? 'IP 风险未执行' : 'IP risk not executed')
})

it('does not invent scope or a reason for unknown and legacy codes', () => {
  expect(formatProbeRunReasonLabel()).toBe('')
  expect(formatProbeRunReasonLabel('')).toBe('')
  expect(formatProbeRunReasonLabel('future_run_fault')).toBe('future_run_fault')
  expect(formatProbeRunReasonLabel('toString')).toBe('toString')
  expect(formatProbeRunReasonLabel('constructor')).toBe('constructor')
  // An item-only code is not safe to translate as if it described a whole run.
  expect(formatProbeRunReasonLabel('dependency_skipped')).toBe('dependency_skipped')
})
