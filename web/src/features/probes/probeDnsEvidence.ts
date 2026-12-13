import { uiText } from '../../locales'
import type { ProbeObservation } from './probeTypes'

type Labels = readonly [string, string]
const codeLabels: Record<string, Labels> = {
  dns_lookup_timeout: ['DNS 解析超时', 'DNS lookup timed out'],
  dns_egress_denied: ['DNS 出站被拒绝', 'DNS egress denied'],
  dns_lookup_cancelled: ['DNS 解析已取消', 'DNS lookup cancelled'],
  node_dns_no_address: ['未返回地址', 'No address returned'],
  node_dns_lookup_failed: ['地址解析失败', 'Address lookup failed'],
  address_returned: ['已返回地址', 'Address returned'],
  ech_lookup_failed: ['未取得 ECH 配置数据', 'ECH configuration data lookup failed'],
  ech_material_returned: ['已返回 ECH 配置数据', 'ECH configuration data returned'],
  bootstrap_lookup_failed: ['上游域名引导解析失败', 'Upstream hostname bootstrap lookup failed'],
  dns_initialization_failed: ['DNS 初始化失败', 'DNS initialization failed'],
  dns_environment_failed: ['DNS 运行环境故障', 'DNS runtime environment failed'],
  dns_role_unavailable: ['所需目标 DNS 角色不可用', 'Required target DNS role unavailable'],
  outbound_dial_failed: ['出站连接失败，具体阶段未知', 'Outbound connection failed; exact stage unknown'],
  ipc_listen_failed: ['探针通信监听失败', 'Probe IPC listener failed'],
  session_admission_failed: ['探针会话准入失败', 'Probe session admission failed'],
  node_build_failed: ['节点出站构建失败', 'Node outbound construction failed'],
  ipc_invalid_operation: ['探针通信操作无效', 'Invalid probe IPC operation'],
  session_closed: ['探针会话已关闭', 'Probe session closed'],
  worker_dial_failed: ['探针工作进程连接失败', 'Probe worker connection failed'],
  worker_reply_invalid: ['探针工作进程响应无效', 'Invalid probe worker reply'],
}
const reasonLabels: Record<string, Labels> = {
  dns_error: ['DNS 解析失败', 'DNS resolution failed'],
  dns_resolution_failed: ['DNS 解析失败', 'DNS resolution failed'],
  dns_settings_unavailable: ['DNS 设置读取失败，未执行探测', 'DNS settings unavailable; probe not executed'],
  dns_system_dns_read_failed: ['系统 DNS 快照读取失败，未执行探测', 'System DNS snapshot unavailable; probe not executed'],
  dns_system_hosts_read_failed: ['系统 hosts 快照读取失败，未执行探测', 'System hosts snapshot unavailable; probe not executed'],
  dns_configuration_invalid: ['DNS 探针配置无效，未执行探测', 'Invalid DNS probe configuration; probe not executed'],
  dns_configuration_unsupported: ['DNS 探针配置暂不支持，未执行探测', 'Unsupported DNS probe configuration; probe not executed'],
  dns_configuration_unavailable: ['DNS 探针配置不可用，未执行探测', 'DNS probe configuration unavailable; probe not executed'],
  dns_runtime_unavailable: ['DNS 探针运行环境不可用，未执行探测', 'DNS probe runtime unavailable; probe not executed'],
  dns_runtime_closed: ['DNS 探针运行环境已关闭，未执行探测', 'DNS probe runtime closed; probe not executed'],
}
const stageLabels: Record<string, Labels> = {
  node_address: ['节点地址', 'Node address'],
  target_address: ['目标地址', 'Target address'],
  ech: ['动态 ECH', 'Dynamic ECH'],
  bootstrap: ['上游域名引导', 'Upstream hostname bootstrap'],
  initialization: ['DNS 初始化', 'DNS initialization'],
  dns_runtime: ['DNS 运行环境', 'DNS runtime environment'],
  outbound_unknown: ['出站（阶段未知）', 'Outbound (unknown stage)'],
  control: ['探针控制', 'Probe control'],
}
const methodLabels: Record<string, Labels> = {
  lookup_ip: ['地址解析（IPv4 / IPv6）', 'Address lookup (IPv4 / IPv6)'],
  lookup_ipv4: ['IPv4 地址解析', 'IPv4 address lookup'],
  lookup_ipv6: ['IPv6 地址解析', 'IPv6 address lookup'],
  resolve_ech: ['ECH 配置数据解析', 'ECH configuration data lookup'],
  exchange: ['DNS 消息交换', 'DNS message exchange'],
}

function label(labels: Record<string, Labels>, value: unknown): string | undefined {
  if (typeof value !== 'string' || !Object.hasOwn(labels, value)) return undefined
  const pair = labels[value]!
  return uiText(pair[0], pair[1])
}

// Also used by item/summary reason consumers. DNS namespaces are never echoed.
export function formatDNSReason(reason: string): string | undefined {
  return label(codeLabels, reason) ?? label(reasonLabels, reason)
    ?? (/^(dns_|node_dns_|ech_|bootstrap_lookup_|outbound_|ipc_|session_|worker_|node_build_)/.test(reason) ? uiText('未知 DNS 原因', 'Unknown DNS reason') : undefined)
}

function record(value: unknown): Record<string, unknown> | undefined {
  return value !== null && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : undefined
}
function nonnegativeInteger(value: unknown): number | null {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : null
}
function missing(): string { return uiText('当时未记录／未知', 'Not recorded / unknown') }

// Mirror domain.DNSStageCode and its terminal/observed restrictions. Neither a
// lease fingerprint nor the untrusted environment flag establishes execution.
function validStageCode(stage: unknown, code: unknown): boolean {
  switch (stage) {
    case 'node_address': case 'ech': case 'bootstrap':
      switch (code) {
        case 'dns_lookup_timeout': case 'dns_egress_denied': case 'dns_lookup_cancelled': return true
        case 'node_dns_no_address': case 'node_dns_lookup_failed': case 'address_returned': return stage !== 'ech'
        case 'ech_lookup_failed': case 'ech_material_returned': return stage === 'ech'
        case 'bootstrap_lookup_failed': return stage === 'bootstrap'
        default: return false
      }
    case 'initialization': return code === 'dns_initialization_failed' || code === 'dns_egress_denied'
    case 'dns_runtime': return code === 'dns_environment_failed'
    case 'target_address': return code === 'dns_role_unavailable'
    case 'outbound_unknown': return code === 'outbound_dial_failed'
    case 'control': return typeof code === 'string' && [
      'dns_initialization_failed', 'ipc_listen_failed', 'session_admission_failed', 'node_build_failed',
      'ipc_invalid_operation', 'session_closed', 'worker_dial_failed', 'worker_reply_invalid',
    ].includes(code)
    default: return false
  }
}

interface LookupDisplay { key: string; stage: string; method: string; result: string; count: number }
function lookups(value: unknown): { rows: LookupDisplay[]; unknown: boolean } {
  if (value === undefined || value === null) return { rows: [], unknown: false }
  if (!Array.isArray(value) || value.length > 64) return { rows: [], unknown: true }
  const rows = new Map<string, LookupDisplay>()
  let unknown = false
  for (const raw of value) {
    const event = record(raw)
    const stage = event?.stage, method = event?.method, code = event?.code
    const count = nonnegativeInteger(event?.count)
    const validMethod = stage === 'ech' && method === 'resolve_ech'
      || (stage === 'node_address' || stage === 'bootstrap') && typeof method === 'string' && ['lookup_ip', 'lookup_ipv4', 'lookup_ipv6'].includes(method)
      || stage === 'target_address' && typeof method === 'string' && ['lookup_ip', 'lookup_ipv4', 'lookup_ipv6', 'resolve_ech', 'exchange'].includes(method)
    if (!validMethod || !validStageCode(stage, code) || count === null || count === 0 || count > 255) {
      unknown = true
      continue
    }
    const key = `${stage}/${method}/${code}`
    const previous = rows.get(key)
    rows.set(key, { key, stage: label(stageLabels, stage)!, method: label(methodLabels, method)!, result: label(codeLabels, code)!, count: Math.min(255, (previous?.count ?? 0) + count) })
  }
  return { rows: [...rows.values()].sort((a, b) => a.key.localeCompare(b.key)), unknown }
}

export function observationDNSEvidence(obs: ProbeObservation) {
  const attempt = record(obs.attempt), detail = record(obs.safe_detail)
  // Select a whole object from this observation, never field-merge different
  // leases or use the current settings/node as a substitute for historical data.
  const dns = record(attempt?.dns ?? detail?.dns)
  const query = record(attempt?.dns_query ?? detail?.dns_query)
  const source = label({ default: ['内置默认值 · 尚未保存', 'Built-in defaults · not saved'], saved: ['已保存配置', 'Saved configuration'] }, dns?.source) ?? missing()
  const nodeSource = label({
    'proxy-server-nameserver': ['proxy-server-nameserver', 'proxy-server-nameserver'],
    nameserver: ['nameserver', 'nameserver'], auto: ['自动选择', 'Automatic selection'],
  }, dns?.node_source) ?? missing()
  const bootstrapSource = label({
    'default-nameserver': ['default-nameserver', 'default-nameserver'], auto: ['自动选择', 'Automatic selection'],
  }, dns?.bootstrap_source) ?? missing()
  const revision = nonnegativeInteger(dns?.settings_revision)
  const generation = typeof dns?.generation === 'string' && /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(dns.generation) ? dns.generation : missing()
  let terminal = uiText('未记录终止阶段', 'No terminal stage recorded')
  if (query?.stage || query?.code) {
    terminal = validStageCode(query.stage, query.code) && query.code !== 'address_returned' && query.code !== 'ech_material_returned'
      ? `${label(stageLabels, query.stage)} · ${label(codeLabels, query.code)}`
      : uiText('未知终止阶段／结果', 'Unknown terminal stage / result')
  }
  const observed = lookups(query?.observed)
  const elapsed = nonnegativeInteger(detail?.elapsed_ms)
  const timeout = nonnegativeInteger(detail?.configured_timeout_ms)
  const legacyTime = elapsed === null && timeout === null ? nonnegativeInteger(detail?.timeout) : null
  return { source, nodeSource, bootstrapSource, revision: revision === null ? missing() : `rev ${revision}`, generation, terminal, observed, elapsed, timeout, legacyTime }
}
