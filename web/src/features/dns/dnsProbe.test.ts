import { afterEach, describe, expect, it } from 'vitest'
import { setLocale } from '../../locales'
import { dnsApplicationState, probeDiagnosticField, probeDiagnosticMessage } from './dnsProbe'
import { probeFixture } from './dnsProbe.fixtures'

// Fixed public codes from the plan compiler, not raw error-message matching.
const diagnosticCodes = [
  'invalid_source', 'invalid_dns_yaml', 'unsupported_option', 'unsupported_h3',
  'unsupported_rule_routing', 'invalid_server_count', 'invalid_endpoint',
  'invalid_bootstrap_hostname', 'missing_system_dns', 'unsupported_cache_algorithm',
  'invalid_cache_size', 'unsupported_transport', 'unsupported_endpoint_suffix',
  'unsupported_address_zone', 'invalid_policy_count', 'unsupported_policy_matcher',
  'invalid_policy_matcher', 'invalid_policy_servers', 'unsupported_policy_without_dedicated',
  'invalid_fallback_filter', 'unsupported_geo_resource', 'invalid_fallback_cidr',
  'unsupported_fallback_filter', 'missing_system_hosts_snapshot', 'invalid_system_hosts_count',
  'invalid_hosts_count', 'invalid_hosts_value', 'invalid_hosts_name', 'invalid_hosts_cycle',
]

afterEach(() => setLocale('zh-CN'))

describe('DNS application status and safe field diagnostics', () => {
  it.each(['invalid', 'unsupported', 'unavailable'] as const)('keeps export available when DNS is %s for checks', state => {
    const result = dnsApplicationState(probeFixture({ state }), 3)
    expect(result).toMatchObject({ applied: false, limited: true })
    expect(result.message).toBe('当前无法用于检测，仍可保存和导出。')
    setLocale('en-US')
    expect(dnsApplicationState(probeFixture({ state }), 3).message).toBe('Not usable for checks; you can still save and export.')
  })

  it('does not claim application when status is absent or unconfirmed', () => {
    for (const probe of [undefined, null, probeFixture({ state: 'ready', settings_revision: -1, generation: 'reported' })]) {
      expect(dnsApplicationState(probe, 3)).toMatchObject({ applied: false, limited: false, message: '尚未确认应用，请重新读取' })
    }
  })
  it.each(diagnosticCodes)('maps the fixed %s diagnostic in Chinese and English without echoing tokens', code => {
    setLocale('zh-CN')
    const chinese = probeDiagnosticMessage(code)
    expect(chinese).not.toContain('未识别')
    expect(chinese).not.toContain(code)
    setLocale('en-US')
    const english = probeDiagnosticMessage(code)
    expect(english).not.toContain('Unrecognized')
    expect(english).not.toContain(code)
    expect(english).not.toBe(chinese)
  })

  it('does not interpret prototype names or render arbitrary server input as public diagnostics or fields', () => {
    for (const token of ['__proto__', 'constructor', 'https://private.invalid/?token=DO-NOT-RENDER']) {
      expect(probeDiagnosticMessage(token)).toContain('未识别')
      expect(probeDiagnosticMessage(token)).not.toContain(token)
      expect(probeDiagnosticField(token)).toBe('DNS 配置')
    }
  })
})
