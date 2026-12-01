import { uiText } from '../../locales/redesign'

// Only fixed public tokens may be rendered. Unknown diagnostics must never echo
// server errors, YAML keys, upstream URLs or policy matchers into this panel.
const diagnosticMessages: Record<string, readonly [string, string]> = {
  invalid_source: ['无法确认配置来源。', 'Configuration source could not be confirmed.'],
  invalid_dns_yaml: ['探针无法解析此 DNS 配置。', 'The probe could not parse this DNS configuration.'],
  unsupported_option: ['部分配置选项尚不支持用于探针。', 'Some options are not supported by the probe.'],
  unsupported_h3: ['探针暂不支持 prefer-h3；不会静默降级为普通 DoH。', 'The probe does not support prefer-h3; it will not silently downgrade to ordinary DoH.'],
  unsupported_rule_routing: ['探针暂不支持基于规则的 DNS 出站。', 'Rule-based DNS egress is not supported by the probe.'],
  invalid_server_count: ['解析服务器数量超出探针限额。', 'Resolver count exceeds the probe limit.'],
  invalid_endpoint: ['解析服务器地址不符合探针要求。', 'A resolver endpoint does not meet probe requirements.'],
  invalid_bootstrap_hostname: ['引导解析器需要使用 IP 地址。', 'Bootstrap resolvers require IP addresses.'],
  missing_system_dns: ['缺少可用的系统 DNS 快照，未执行探测。', 'No usable system DNS snapshot; the probe was not executed.'],
  unsupported_cache_algorithm: ['探针不支持此缓存算法。', 'This cache algorithm is not supported by the probe.'],
  invalid_cache_size: ['缓存大小超出探针允许范围。', 'Cache size is outside the probe limits.'],
  unsupported_transport: ['探针不支持此传输协议（包括 H3/DoQ），不会静默降级。', 'This transport (including H3/DoQ) is not supported by the probe; no silent downgrade.'],
  unsupported_endpoint_suffix: ['探针仅支持显式 #DIRECT 出站后缀；不支持接口、代理或规则后缀。', 'Only the explicit #DIRECT egress suffix is supported; interface, proxy and rule suffixes are unsupported.'],
  unsupported_address_zone: ['探针不支持带作用域的地址。', 'Scoped addresses are not supported by the probe.'],
  invalid_policy_count: ['解析策略数量超出探针限额。', 'DNS policy count exceeds the probe limit.'],
  unsupported_policy_matcher: ['探针不支持此策略匹配方式；不会下载外部地理或规则资源。', 'This policy matcher is unsupported; no external geo or rule resources will be downloaded.'],
  invalid_policy_matcher: ['解析策略匹配格式无效。', 'A DNS policy matcher is invalid.'],
  invalid_policy_servers: ['解析策略的服务器配置无效。', 'Resolver configuration in a DNS policy is invalid.'],
  unsupported_policy_without_dedicated: ['代理节点策略需要显式配置专用解析器。', 'Proxy-node policies require explicit dedicated resolvers.'],
  invalid_fallback_filter: ['后备解析筛选配置无效。', 'The fallback filter configuration is invalid.'],
  unsupported_geo_resource: ['探针不支持依赖 GeoIP/geosite 的筛选；显式 fallback 还需配置不依赖外部资源的筛选。', 'GeoIP/geosite-dependent filters are unsupported; explicit fallback also needs resource-free filtering.'],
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

export function publicProbeFields(fields: string[] | undefined): string[] {
  return Array.isArray(fields) ? [...new Set(fields.filter(field => capabilityFields.has(field)))] : []
}

export function probeDiagnosticField(field: string): string {
  if (capabilityFields.has(field)) return field
  if (field === 'auto') return uiText('自动解析', 'Automatic resolution')
  if (field === 'source') return uiText('配置来源', 'Configuration source')
  return uiText('DNS 配置', 'DNS configuration')
}
