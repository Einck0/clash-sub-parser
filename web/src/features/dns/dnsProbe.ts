import { uiText } from '../../locales/redesign'
import type { ProbeDNSStatus } from './dnsTypes'

export function dnsApplicationState(probe: ProbeDNSStatus | null | undefined, revision: number | undefined) {
  const applied = probe?.state === 'ready'
    && (probe.source === 'saved' || probe.source === 'default')
    && Number.isSafeInteger(probe.settings_revision) && probe.settings_revision >= 0
    && probe.settings_revision === revision
    && typeof probe.generation === 'string' && !!probe.generation.trim()
  const limited = !!probe && ['invalid', 'unsupported', 'unavailable'].includes(probe.state)
  const message = limited
    ? uiText('当前无法用于检测，仍可保存和导出。', 'Not usable for checks; you can still save and export.')
    : applied ? uiText('当前配置已应用', 'Current configuration applied')
    : probe?.state === 'pending' ? uiText('等待应用', 'Waiting to apply')
    : probe?.state === 'not_started' ? uiText('配置可用，尚未用于检测', 'Configuration available; not yet used for checks')
    : uiText('尚未确认应用，请重新读取', 'Application unconfirmed. Reload to check.')
  return { applied, limited, message }
}

// Only fixed public tokens may be rendered. Unknown diagnostics must never echo
// server errors, YAML keys, upstream URLs or policy matchers into this panel.
const diagnosticMessages: Record<string, readonly [string, string]> = {
  invalid_source: ['无法确认配置来源。', 'Configuration source could not be confirmed.'],
  invalid_dns_yaml: ['探针无法解析此 DNS 配置。', 'The probe could not parse this DNS configuration.'],
  unsupported_option: ['部分配置选项尚不支持用于探针。', 'Some options are not supported by the probe.'],
  unsupported_h3: ['prefer-h3 暂不能用于检测。', 'prefer-h3 cannot be used for checks.'],
  unsupported_rule_routing: ['探针暂不支持基于规则的 DNS 出站。', 'Rule-based DNS egress is not supported by the probe.'],
  invalid_server_count: ['解析服务器数量超出探针限额。', 'Resolver count exceeds the probe limit.'],
  invalid_endpoint: ['解析服务器地址不符合探针要求。', 'A resolver endpoint does not meet probe requirements.'],
  invalid_bootstrap_hostname: ['引导解析器需要使用 IP 地址。', 'Bootstrap resolvers require IP addresses.'],
  missing_system_dns: ['缺少可用的系统 DNS 快照，未执行探测。', 'No usable system DNS snapshot; the probe was not executed.'],
  unsupported_cache_algorithm: ['探针不支持此缓存算法。', 'This cache algorithm is not supported by the probe.'],
  invalid_cache_size: ['缓存大小超出探针允许范围。', 'Cache size is outside the probe limits.'],
  unsupported_transport: ['此 DNS 传输协议暂不能用于检测。', 'This DNS transport cannot be used for checks.'],
  unsupported_endpoint_suffix: ['检测仅支持 #DIRECT 地址后缀，请检查解析服务器地址。', 'Checks support only the #DIRECT endpoint suffix. Review the resolver address.'],
  unsupported_address_zone: ['探针不支持带作用域的地址。', 'Scoped addresses are not supported by the probe.'],
  invalid_policy_count: ['解析策略数量超出探针限额。', 'DNS policy count exceeds the probe limit.'],
  unsupported_policy_matcher: ['此策略匹配方式暂不能用于检测。', 'This DNS policy matcher cannot be used for checks.'],
  invalid_policy_matcher: ['解析策略匹配格式无效。', 'A DNS policy matcher is invalid.'],
  invalid_policy_servers: ['解析策略的服务器配置无效。', 'Resolver configuration in a DNS policy is invalid.'],
  unsupported_policy_without_dedicated: ['代理节点策略需要显式配置专用解析器。', 'Proxy-node policies require explicit dedicated resolvers.'],
  invalid_fallback_filter: ['后备解析筛选配置无效。', 'The fallback filter configuration is invalid.'],
  unsupported_geo_resource: ['此后备筛选依赖 GeoIP/geosite，暂不能用于检测。', 'This fallback filter requires GeoIP/geosite and cannot be used for checks.'],
  invalid_fallback_cidr: ['后备解析的 CIDR 筛选无效。', 'A fallback CIDR filter is invalid.'],
  unsupported_fallback_filter: ['探针不支持此后备筛选选项。', 'This fallback filter option is unsupported by the probe.'],
  missing_system_hosts_snapshot: ['缺少系统 hosts 快照，未执行探测。', 'No system hosts snapshot; the probe was not executed.'],
  invalid_system_hosts_count: ['系统 hosts 数量超出探针限额。', 'System hosts count exceeds the probe limit.'],
  invalid_hosts_count: ['hosts 数量超出探针限额。', 'Hosts count exceeds the probe limit.'],
  invalid_hosts_value: ['hosts 地址或别名目标无效。', 'A hosts address or alias target is invalid.'],
  invalid_hosts_name: ['hosts 名称格式无效。', 'A hosts name is invalid.'],
  invalid_hosts_cycle: ['hosts 别名存在循环。', 'A hosts alias cycle was detected.'],
}

export function probeDiagnosticMessage(code: string): string {
  const message = Object.hasOwn(diagnosticMessages, code) ? diagnosticMessages[code] : undefined
  return message ? uiText(...message) : uiText('未识别的探针诊断；请检查配置或稍后重试。', 'Unrecognized probe diagnostic; review the configuration or retry later.')
}

const capabilityFields = new Set([
  'enable', 'ipv6', 'cache-algorithm', 'cache-max-size', 'nameserver',
  'proxy-server-nameserver', 'default-nameserver', 'nameserver-policy',
  'proxy-server-nameserver-policy', 'fallback', 'fallback-filter', 'fallback-lazy-query',
  'direct-nameserver', 'direct-nameserver-follow-policy', 'hosts', 'use-hosts',
  'use-system-hosts', 'prefer-h3', 'respect-rules', 'listen', 'enhanced-mode',
  'fake-ip-range', 'fake-ip-range6', 'fake-ip-filter', 'fake-ip-filter-mode', 'store-fake-ip',
])

export function probeDiagnosticField(field: string): string {
  if (capabilityFields.has(field)) return field
  if (field === 'auto') return uiText('自动解析', 'Automatic resolution')
  if (field === 'source') return uiText('配置来源', 'Configuration source')
  return uiText('DNS 配置', 'DNS configuration')
}
