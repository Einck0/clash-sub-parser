import { afterEach, describe, expect, it } from 'vitest'
import { setLocale } from '../../locales'
import { probeDiagnosticField, probeDiagnosticMessage, publicProbeFields } from './dnsProbe'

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

describe('public probe evidence presentation', () => {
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
    expect(publicProbeFields(['nameserver', 'listen', '__proto__', 'nameserver', 'secret-field'])).toEqual(['nameserver', 'listen'])
    expect(publicProbeFields(undefined)).toEqual([])
  })
})
