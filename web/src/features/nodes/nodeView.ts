import type { ToastTone } from '../../ui/toast'
import { displayName, displayText } from '../../utils/displayNames'
import type { CompilerTarget } from '../publications/publicationTypes'
import { uiText } from '../../locales/redesign'
import {
  type PlatformCapability,
  type RiskNetworkClass,
  type RiskAnonymizerTrait,
  type RiskSource,
  type PlatformSubTier,
  type PlatformBadge,
  formatPlatformBadge,
  formatSpeed,
  normalizePlatforms,
  probeVerdictLabel,
  probeFailureLabel,
  probeControlLabel,
  formatCurrentResultReason,
} from '../probes/probeTypes'

export type CapabilityStatus = 'available' | 'abnormal' | 'restricted' | 'unknown' | 'error' | 'skipped' | 'stale' | 'missing'

// A restricted HTTP response still proves baseline connectivity, as on the server.
function isReachableBaselineVerdict(verdict: CapabilityStatus | undefined): boolean {
  return verdict === 'available' || verdict === 'restricted'
}

export interface StructuredCapabilityStatus {
  verdict: CapabilityStatus
  latency_ms?: number
  observed_at?: string
  summary?: string
  stale?: boolean
  stale_reason?: string
  previous_speed?: {
    observed_at: string
    throughput: number
    connection_revision?: number
    stale_reason?: string
  }
  region?: string
  sub_tier?: PlatformSubTier
  throughput?: number
  risk_score?: string
  risk_source?: RiskSource
  network_class?: RiskNetworkClass
  anonymizer_traits?: RiskAnonymizerTrait[]
  executed?: boolean
  failure_stage?: string
  reason?: string
  exit_region?: string
  region_source?: string
  evidence_scope?: string
  platforms?: Record<string, PlatformCapability>
}

export type CapabilityInput =
  | CapabilityStatus
  | (StructuredCapabilityStatus & {
      latencyMs?: number
      observedAt?: string
      subTier?: PlatformSubTier
      riskScore?: string
    })

export type NodeProbeState = 'probing' | 'queued' | 'idle'

export function healthFilterLabel(value: string) {
  return ({ all: uiText('全部', 'All'), probing: uiText('检测中或等待', 'Probing or waiting'), healthy: uiText('正常', 'Healthy'), unhealthy: uiText('异常', 'Unhealthy'), unknown: uiText('未知', 'Unknown') } as Record<string, string>)[value] || uiText('未知', 'Unknown')
}

export function riskFilterLabel(value: string) {
  return ({ low: uiText('低', 'Low'), medium: uiText('中', 'Medium'), high: uiText('高', 'High'), critical: uiText('严重', 'Critical'), unknown: uiText('未知', 'Unknown') } as Record<string, string>)[value] || value
}

export type NodeHealthStatus = 'healthy' | 'unhealthy' | 'untested' | 'degraded' | 'unknown' | 'missing' | 'undetermined' | 'probing' | 'queued'

export type NodeProtocol =
  | 'ss'
  | 'vmess'
  | 'vless'
  | 'trojan'
  | 'hysteria2'
  | 'wireguard'
  | 'tuic'

export const SUPPORTED_NODE_PROTOCOLS: readonly NodeProtocol[] = [
  'ss',
  'vmess',
  'vless',
  'trojan',
  'hysteria2',
  'wireguard',
  'tuic',
] as const

export interface NodeConnectionInput {
  server?: string
  port?: number
  local_address?: string[]
  public_key?: string
  private_key?: string
  pre_shared_key?: string
  preshared_key?: string
  reserved?: number[]
  mtu?: number
  dns?: string[]
  uuid?: string
  password?: string
  method?: string
  alter_id?: number
  congestion_control?: string
  udp_relay_mode?: string
  alpn?: string[]
  sni?: string
  disable_sni?: boolean
  flow?: string
  reality_public_key?: string
  reality_short_id?: string
  client_fingerprint?: string
  up?: string
  down?: string
  obfs?: string
  username?: string
  transport?: Record<string, string>
}

export type ApiSafeNodeConnection = NodeConnectionInput
export type NodeCredentialsInput = NodeConnectionInput

export interface NodeConnectionProfile {
  server: string
  port: number
  localAddress: string[]
  publicKey: string
  privateKey: string
  preSharedKey: string
  reserved: number[]
  mtu?: number
  dns: string[]
  uuid: string
  password: string
  method: string
  congestionControl: string
  udpRelayMode: string
  alpn: string[]
  sni: string
  disableSni: boolean
  flow?: string
  realityPublicKey?: string
  realityShortId?: string
  clientFingerprint?: string
  up?: string
  down?: string
  obfs?: string
}

export type SafeNodeConnectionProfile = NodeConnectionProfile

export interface NodeSourceRecord {
  node_logical_id: string
  subscription_id: string
  last_seen_fetch_id: string
}

export interface IPRiskSummaryRecord {
  decision?: 'allow' | 'review' | 'block' | 'unknown'
  risk_band?: 'low' | 'medium' | 'high' | 'critical' | 'unknown'
  status?: 'fresh' | 'stale' | 'missing' | 'error'
  provider?: string
  reason_code?: string
}

export interface TargetCompatibility {
  status: 'compatible' | 'incompatible' | 'format_error'
  diagnostics?: { node_id?: string; target?: string; code: string; message: string }[]
}

export type ProbeEligibilityRecord = {
  eligible: boolean
  reason: 'eligible' | 'inactive' | 'out_of_inventory'
}

export type ProbeEligibility = ProbeEligibilityRecord | { eligible: false; reason: 'unconfirmed' }

// This is server admission data, not a conclusion derived from health or sources.
export function normalizeProbeEligibility(value: unknown): ProbeEligibility {
  if (value && typeof value === 'object') {
    const state = value as Record<string, unknown>
    if (state.eligible === true && state.reason === 'eligible') return { eligible: true, reason: 'eligible' }
    if (state.eligible === false && (state.reason === 'inactive' || state.reason === 'out_of_inventory')) {
      return { eligible: false, reason: state.reason }
    }
  }
  return { eligible: false, reason: 'unconfirmed' }
}

export function nodeProbeEligibility(node: Pick<NormalizedNode, 'probeEligibility'> | undefined | null): ProbeEligibility {
  return normalizeProbeEligibility(node?.probeEligibility)
}

export function nodeProbeUnavailableReason(node: Pick<NormalizedNode, 'probeEligibility'> | undefined | null): string {
  const state = nodeProbeEligibility(node)
  if (state.eligible) return ''
  if (state.reason === 'inactive') return uiText('节点已停用', 'Node is disabled')
  if (state.reason === 'out_of_inventory') return uiText('已移出当前库存，本次不能检测', 'Removed from current inventory; cannot probe')
  return uiText('无法确认可检测状态，请重新读取', 'Probe eligibility is unconfirmed. Reload to retry.')
}

export interface NodeRecord {
  probe_eligibility: ProbeEligibilityRecord
  logical_id: string
  protocol: string
  display_name: string
  active: boolean
  connection_revision?: number
  created_at?: string
  updated_at?: string
  latency_ms?: number | null
  last_probed_at?: string | null
  capabilities?: Record<string, CapabilityInput>
  probe_stale?: boolean
  probe_missing?: boolean
  probe_state?: NodeProbeState
  health_status?: NodeHealthStatus
  ip_risk_summary?: IPRiskSummaryRecord
  server?: string
  port?: number
  connection?: NodeConnectionInput
  credentials?: NodeCredentialsInput
  sources?: NodeSourceRecord[]
  target_compatibility?: Partial<Record<CompilerTarget, TargetCompatibility>>
}

export interface NormalizedNode {
  probeEligibility: ProbeEligibility
  logicalId: string
  protocol: string
  displayName: string
  active: boolean
  connectionRevision?: number
  createdAt?: string
  updatedAt?: string
  latencyMs?: number | null
  lastProbedAt?: string | null
  capabilities: Record<string, CapabilityStatus>
  capabilityDetails: Record<string, StructuredCapabilityStatus>
  probeStale?: boolean
  probeMissing?: boolean
  probeState: NodeProbeState
  healthStatus?: NodeHealthStatus
  ipRiskSummary?: IPRiskSummaryRecord
  connection: NodeConnectionProfile
  sources?: NodeSourceRecord[]
  targetCompatibility?: Partial<Record<CompilerTarget, TargetCompatibility>>
}

export function nodeSupportedTargets(node: NormalizedNode): readonly CompilerTarget[] {
  if (node.targetCompatibility) {
    return (Object.keys(node.targetCompatibility) as CompilerTarget[])
      .filter((target) => node.targetCompatibility?.[target]?.status === 'compatible')
  }
  return protocolSupportedTargets(node.protocol)
}

export function nodeTargetDiagnostics(node: NormalizedNode): string[] {
  return Object.entries(node.targetCompatibility ?? {})
    .filter(([, capability]) => capability && capability.status !== 'compatible')
    .map(([target, capability]) => `${target}: ${displayText(capability?.diagnostics?.map((d) => d.message).join('; ') || uiText('不兼容', 'Incompatible'))}`)
}

export interface NodeHealthDiagnostic {
  code: string
  shortLabel: string
  detail: string
  isBlockedByPolicyOrConfig: boolean
}

export function extractCapabilityVerdict(val: CapabilityInput | undefined): CapabilityStatus {
  if (!val) return 'unknown'
  if (typeof val === 'string') return val
  if (typeof val === 'object' && typeof val.verdict === 'string') {
    return val.verdict
  }
  return 'unknown'
}

export function isCapabilityStale(val: CapabilityInput | undefined): boolean {
  if (!val) return false
  if (typeof val === 'string') return val === 'stale'
  if (typeof val === 'object') {
    return Boolean(val.stale) || val.verdict === 'stale'
  }
  return false
}

export function extractCapabilityDetail(
  node: NodeRecord | NormalizedNode,
  capability: string
): StructuredCapabilityStatus | null {
  if ('capabilityDetails' in node && node.capabilityDetails?.[capability]) {
    return node.capabilityDetails[capability]
  }
  const raw = node.capabilities?.[capability]
  if (!raw) return null
  if (typeof raw === 'string') {
    return { verdict: raw, stale: raw === 'stale' }
  }
  if (typeof raw === 'object' && raw !== null) {
    const verdict = extractCapabilityVerdict(raw)
    const rawRegion = typeof raw.region === 'string' ? raw.region.trim() : undefined
    const region = rawRegion && rawRegion.toLowerCase() !== 'unknown' ? rawRegion : undefined
    return {
      verdict,
      latency_ms: raw.latency_ms ?? (raw as any).latencyMs,
      observed_at: raw.observed_at ?? (raw as any).observedAt,
      summary: raw.summary,
      stale: Boolean(raw.stale) || verdict === 'stale',
      stale_reason: raw.stale_reason,
      previous_speed: raw.previous_speed,
      region,
      sub_tier: raw.sub_tier ?? (raw as any).subTier,
      throughput: raw.throughput,
      risk_score:
        raw.risk_score != null
          ? String(raw.risk_score)
          : (raw as any).riskScore != null
          ? String((raw as any).riskScore)
          : undefined,
      network_class: raw.network_class,
      anonymizer_traits: raw.anonymizer_traits,
      risk_source: raw.risk_source,
      executed: raw.executed,
      failure_stage: raw.failure_stage,
      reason: raw.reason,
      exit_region: raw.exit_region ?? (raw as any).exitRegion,
      region_source: raw.region_source ?? (raw as any).regionSource,
      evidence_scope: raw.evidence_scope ?? (raw as any).evidenceScope,
      platforms: normalizePlatforms(raw.platforms),
    }
  }
  return null
}

export function protocolSupportedTargets(protocol: string): readonly CompilerTarget[] {
  const norm = protocol.trim().toLowerCase()
  switch (norm) {
    case 'ss':
    case 'shadowsocks':
    case 'vmess':
    case 'trojan':
      return ['mihomo', 'singbox', 'surge', 'qx']
    case 'hysteria2':
    case 'wireguard':
    case 'tuic':
      return ['mihomo', 'singbox', 'surge']
    case 'http':
    case 'socks5':
    case 'anytls':
      return ['mihomo']
    case 'vless':
      return ['mihomo', 'singbox']
    default:
      return []
  }
}

export function sanitizeNodeConnection(node: NodeRecord): NodeConnectionProfile {
  const conn = node.connection
  const raw = node.credentials
  const transport = raw?.transport ?? conn?.transport ?? {}

  const server = (node.server ?? conn?.server ?? raw?.server ?? '').trim()
  const port = node.port ?? conn?.port ?? raw?.port ?? 0

  const rawLocal = raw?.local_address ?? conn?.local_address
  const localAddress = Array.isArray(rawLocal)
    ? rawLocal.map((s) => String(s).trim()).filter(Boolean)
    : []

  const publicKey = (raw?.public_key ?? conn?.public_key ?? transport.public_key ?? '').trim()
  const privateKey = (raw?.private_key ?? conn?.private_key ?? '').trim()
  const preSharedKey = (
    raw?.pre_shared_key ??
    raw?.preshared_key ??
    conn?.pre_shared_key ??
    conn?.preshared_key ??
    ''
  ).trim()

  const rawReserved = raw?.reserved ?? conn?.reserved
  const reserved = Array.isArray(rawReserved)
    ? rawReserved.map((n) => Number(n)).filter((n) => !Number.isNaN(n))
    : []

  const mtu = raw?.mtu ?? conn?.mtu
  const rawDns = raw?.dns ?? conn?.dns
  const dns = Array.isArray(rawDns)
    ? rawDns.map((s) => String(s).trim()).filter(Boolean)
    : []

  const uuid = (raw?.uuid ?? conn?.uuid ?? '').trim()
  const password = (raw?.password ?? conn?.password ?? '').trim()
  const method = (raw?.method ?? conn?.method ?? transport.cipher ?? '').trim()
  const congestionControl = (
    raw?.congestion_control ??
    conn?.congestion_control ??
    transport.congestion_control ??
    ''
  ).trim()
  const udpRelayMode = (
    raw?.udp_relay_mode ??
    conn?.udp_relay_mode ??
    transport.udp_relay_mode ??
    ''
  ).trim()

  const rawAlpn = raw?.alpn ?? conn?.alpn
  const alpn = Array.isArray(rawAlpn)
    ? rawAlpn.map((s) => String(s).trim()).filter(Boolean)
    : transport.alpn
    ? transport.alpn.split(',').map((s) => s.trim()).filter(Boolean)
    : []

  const sni = (raw?.sni ?? conn?.sni ?? transport.sni ?? transport.servername ?? '').trim()
  const disableSni =
    Boolean(raw?.disable_sni ?? conn?.disable_sni) ||
    ['true', '1', 'yes', 'on'].includes((transport.disable_sni || transport['disable-sni'] || '').toLowerCase())

  return {
    server,
    port,
    localAddress,
    publicKey,
    privateKey,
    preSharedKey,
    reserved,
    mtu,
    dns,
    uuid,
    password,
    method,
    congestionControl,
    udpRelayMode,
    alpn,
    sni,
    disableSni,
    flow: conn?.flow || raw?.flow || transport.flow || undefined,
    realityPublicKey: conn?.reality_public_key || raw?.reality_public_key || transport.pbk || undefined,
    realityShortId: conn?.reality_short_id || raw?.reality_short_id || transport.sid || undefined,
    clientFingerprint: conn?.client_fingerprint || raw?.client_fingerprint || transport.fp || undefined,
    up: conn?.up || raw?.up || transport.up || undefined,
    down: conn?.down || raw?.down || transport.down || undefined,
    obfs: conn?.obfs || raw?.obfs || transport.obfs || undefined,
  }
}

export function validateNodeConnectionProfile(
  protocol: string,
  draft: Partial<NodeConnectionProfile>
): string | null {
  const proto = protocol.trim().toLowerCase()
  if (!draft.server || !draft.server.trim()) {
    return uiText('服务器地址不能为空', 'Server address is required')
  }
  if (!draft.port || draft.port < 1 || draft.port > 65535) {
    return uiText('端口必须在 1 到 65535 之间', 'Port must be between 1 and 65535')
  }

  if (proto === 'wireguard') {
    const addrs = (draft.localAddress ?? []).map((a) => a.trim()).filter(Boolean)
    if (addrs.length === 0) {
      return uiText('WireGuard 至少需要配置一个内网地址 (local_address，IPv4/IPv6 CIDR)', 'WireGuard requires at least one local address (local_address, IPv4/IPv6 CIDR)')
    }
    if (!draft.publicKey || !draft.publicKey.trim()) {
      return uiText('WireGuard 需要配置对端公钥 (public_key)', 'WireGuard requires a peer public key (public_key)')
    }
    if (!draft.privateKey || !draft.privateKey.trim()) {
      return uiText('WireGuard 需要配置客户端私钥 (private_key)', 'WireGuard requires a client private key (private_key)')
    }
    if (draft.mtu !== undefined && draft.mtu !== 0 && (draft.mtu < 576 || draft.mtu > 9000)) {
      return uiText('WireGuard MTU 必须在 576 到 9000 之间', 'WireGuard MTU must be between 576 and 9000')
    }
  }

  if (proto === 'tuic') {
    if (!draft.uuid || !draft.uuid.trim()) {
      return uiText('TUIC 需要配置 UUID (uuid)', 'TUIC requires a UUID (uuid)')
    }
    if (!draft.password || !draft.password.trim()) {
      return uiText('TUIC 需要配置认证密码 (password)', 'TUIC requires an authentication password (password)')
    }
  }

  return null
}

export function renderNodePreview(
  node: NormalizedNode,
  target: 'mihomo' | 'singbox' = 'mihomo'
): string {
  const capability = node.targetCompatibility?.[target]
  if (node.targetCompatibility && capability?.status !== 'compatible') {
    const reason = displayText(capability?.diagnostics?.map((d) => d.message).join('; ') || (capability ? uiText('目标不兼容', 'Incompatible target') : uiText('后端未提供该目标兼容状态', 'The server did not provide compatibility status for this target')))
    return uiText(`不参与 ${target} 导出: ${reason}`, `Excluded from ${target} export: ${reason}`)
  }
  const proto = node.protocol.trim().toLowerCase()
  const conn = node.connection

  if (target === 'singbox') {
    if (proto === 'wireguard') {
      const wgEndpoint: Record<string, unknown> = {
        type: 'wireguard',
        tag: node.displayName,
        address: conn.localAddress,
        private_key: conn.privateKey,
        peers: [
          {
            address: conn.server,
            port: conn.port,
            public_key: conn.publicKey,
            ...(conn.preSharedKey ? { pre_shared_key: conn.preSharedKey } : {}),
            ...(conn.reserved.length === 3 ? { reserved: conn.reserved } : {}),
          },
        ],
        ...(conn.mtu ? { mtu: conn.mtu } : {}),
      }
      return JSON.stringify({ endpoints: [wgEndpoint] }, null, 2)
    }

    if (proto === 'tuic') {
      const tuicOutbound: Record<string, unknown> = {
        type: 'tuic',
        tag: node.displayName,
        server: conn.server,
        server_port: conn.port,
        uuid: conn.uuid,
        password: conn.password,
        ...(conn.congestionControl ? { congestion_control: conn.congestionControl } : {}),
        ...(conn.udpRelayMode ? { udp_relay_mode: conn.udpRelayMode } : {}),
        tls: {
          enabled: true,
          ...(conn.sni ? { server_name: conn.sni } : {}),
          ...(conn.alpn.length > 0 ? { alpn: conn.alpn } : {}),
          ...(conn.disableSni ? { disable_sni: true } : {}),
        },
      }
      return JSON.stringify({ outbounds: [tuicOutbound] }, null, 2)
    }

    const genericOutbound: Record<string, unknown> = {
      type: proto,
      tag: node.displayName,
      server: conn.server,
      server_port: conn.port,
      ...(conn.uuid ? { uuid: conn.uuid } : {}),
      ...(conn.method ? { method: conn.method } : {}),
      ...(conn.password ? { password: conn.password } : {}),
      ...(conn.sni || conn.alpn.length > 0 || conn.disableSni
        ? {
            tls: {
              enabled: true,
              ...(conn.sni ? { server_name: conn.sni } : {}),
              ...(conn.alpn.length > 0 ? { alpn: conn.alpn } : {}),
              ...(conn.disableSni ? { disable_sni: true } : {}),
            },
          }
        : {}),
    }
    return JSON.stringify({ outbounds: [genericOutbound] }, null, 2)
  }

  if (proto === 'wireguard') {
    const ipv4 = conn.localAddress.find((a) => !a.includes(':')) || conn.localAddress[0] || ''
    const ipv6 = conn.localAddress.find((a) => a.includes(':'))
    const lines = [
      'proxies:',
      `  - name: ${node.displayName}`,
      '    type: wireguard',
      `    server: ${conn.server}`,
      `    port: ${conn.port}`,
    ]
    if (ipv4) lines.push(`    ip: ${ipv4}`)
    if (ipv6) lines.push(`    ipv6: ${ipv6}`)
    lines.push(`    public-key: ${conn.publicKey}`)
    lines.push(`    private-key: ${conn.privateKey}`)
    if (conn.preSharedKey) {
      lines.push(`    pre-shared-key: ${conn.preSharedKey}`)
    }
    if (conn.mtu) {
      lines.push(`    mtu: ${conn.mtu}`)
    }
    if (conn.dns.length > 0) {
      lines.push(`    dns: [${conn.dns.join(', ')}]`)
    }
    if (conn.reserved.length === 3) {
      lines.push(`    reserved: [${conn.reserved.join(', ')}]`)
    }
    lines.push('    udp: true')
    return lines.join('\n')
  }

  if (proto === 'tuic') {
    const lines = [
      'proxies:',
      `  - name: ${node.displayName}`,
      '    type: tuic',
      `    server: ${conn.server}`,
      `    port: ${conn.port}`,
      `    uuid: ${conn.uuid}`,
      `    password: ${conn.password}`,
    ]
    if (conn.congestionControl) {
      lines.push(`    congestion-controller: ${conn.congestionControl}`)
    }
    if (conn.udpRelayMode) {
      lines.push(`    udp-relay-mode: ${conn.udpRelayMode}`)
    }
    if (conn.alpn.length > 0) {
      lines.push(`    alpn: [${conn.alpn.join(', ')}]`)
    }
    if (conn.sni) {
      lines.push(`    sni: ${conn.sni}`)
    }
    if (conn.disableSni) {
      lines.push('    disable-sni: true')
    }
    lines.push('    udp: true')
    return lines.join('\n')
  }

  const lines = [
    'proxies:',
    `  - name: ${node.displayName}`,
    `    type: ${proto}`,
    `    server: ${conn.server}`,
    `    port: ${conn.port}`,
  ]
  if (conn.uuid) lines.push(`    uuid: ${conn.uuid}`)
  if (conn.method) lines.push(`    cipher: ${conn.method}`)
  if (conn.password) lines.push(`    password: ${conn.password}`)
  if (conn.sni) lines.push(`    sni: ${conn.sni}`)
  if (conn.alpn.length > 0) lines.push(`    alpn: [${conn.alpn.join(', ')}]`)
  if (conn.disableSni) lines.push('    disable-sni: true')
  if (conn.realityPublicKey) {
    lines.push('    reality-opts:')
    lines.push(`      public-key: ${conn.realityPublicKey}`)
    if (conn.realityShortId) lines.push(`      short-id: ${conn.realityShortId}`)
  }
  return lines.join('\n')
}

export const renderSafeNodePreview = renderNodePreview

export function normalizeNode(node: NodeRecord): NormalizedNode {
  const logicalId = node.logical_id || (node as any).logicalId || ''
  const rawDisplayName = node.display_name ?? (node as any).displayName ?? ''
  const normalizedInput: NodeRecord = {
    ...node,
    logical_id: logicalId,
    display_name: rawDisplayName,
  }

  const rawCaps = node.capabilities ?? {}
  const capabilities: Record<string, CapabilityStatus> = {}
  const capabilityDetails: Record<string, StructuredCapabilityStatus> = {}

  for (const [k, v] of Object.entries(rawCaps)) {
    const verdict = extractCapabilityVerdict(v)
    capabilities[k] = verdict
    if (typeof v === 'object' && v !== null) {
      const rawRegion = typeof v.region === 'string' ? v.region.trim() : undefined
      const region = rawRegion && rawRegion.toLowerCase() !== 'unknown' ? rawRegion : undefined
      capabilityDetails[k] = {
        verdict,
        latency_ms: v.latency_ms ?? (v as any).latencyMs,
        observed_at: v.observed_at ?? (v as any).observedAt,
        summary: v.summary,
        stale: Boolean(v.stale) || verdict === 'stale',
        stale_reason: v.stale_reason,
        previous_speed: v.previous_speed,
        region,
        sub_tier: v.sub_tier ?? (v as any).subTier,
        throughput: v.throughput,
        risk_score:
          v.risk_score != null
            ? String(v.risk_score)
            : (v as any).riskScore != null
            ? String((v as any).riskScore)
            : undefined,
        network_class: v.network_class,
        anonymizer_traits: v.anonymizer_traits,
        risk_source: v.risk_source,
        executed: v.executed,
        failure_stage: v.failure_stage,
        reason: v.reason,
        exit_region: v.exit_region ?? (v as any).exitRegion,
        region_source: v.region_source ?? (v as any).regionSource,
        evidence_scope: v.evidence_scope ?? (v as any).evidenceScope,
        platforms: normalizePlatforms(v.platforms),
      }
    } else {
      capabilityDetails[k] = {
        verdict,
        stale: verdict === 'stale',
      }
    }
  }

  const capEntries = Object.values(rawCaps)
  const probeMissing = node.probe_missing ?? capEntries.length === 0
  const probeStale = node.probe_stale ?? capEntries.some(isCapabilityStale)

  const baseline = capabilityDetails.baseline
  const latencyMs = baseline && isReachableBaselineVerdict(baseline.verdict) && !baseline.stale &&
    typeof baseline.latency_ms === 'number' && Number.isFinite(baseline.latency_ms) && baseline.latency_ms > 0 &&
    node.health_status !== 'unhealthy' && node.health_status !== 'unknown' && node.health_status !== 'missing'
    ? baseline.latency_ms : null

  // Auxiliary capability completion must not move the connectivity timestamp.
  const lastProbedAt = capabilityDetails.baseline?.observed_at

  const rawProbeState: NodeProbeState | undefined =
    node.probe_state ??
    (node as any).probeState ??
    (node.health_status === 'probing'
      ? 'probing'
      : node.health_status === 'queued'
      ? 'queued'
      : undefined)

  return {
    logicalId,
    protocol: node.protocol,
    displayName: displayName(rawDisplayName, uiText('未命名节点', 'Unnamed node'), logicalId),
    active: node.active,
    probeEligibility: normalizeProbeEligibility(node.probe_eligibility),
    connectionRevision: node.connection_revision ?? (node as any).connectionRevision,
    createdAt: node.created_at,
    updatedAt: node.updated_at,
    latencyMs,
    lastProbedAt,
    capabilities,
    capabilityDetails,
    probeStale,
    probeMissing,
    probeState: rawProbeState ?? 'idle',
    healthStatus: node.health_status,
    ipRiskSummary: node.ip_risk_summary ?? (node as any).ipRiskSummary,
    connection: sanitizeNodeConnection(normalizedInput),
    sources: node.sources,
    targetCompatibility: node.target_compatibility,
  }
}

function capabilityLabels(): Record<CapabilityStatus, { label: string; tone: ToastTone }> {
  return {
    available: { label: uiText('可用', 'Available'), tone: 'success' },
    abnormal: { label: uiText('异常', 'Abnormal'), tone: 'warning' },
    restricted: { label: uiText('受限', 'Restricted'), tone: 'warning' },
    unknown: { label: uiText('未知', 'Unknown'), tone: 'info' },
    error: { label: uiText('检测失败', 'Probe failed'), tone: 'error' },
    skipped: { label: uiText('未执行', 'Not run'), tone: 'info' },
    stale: { label: uiText('已过期', 'Stale'), tone: 'warning' },
    missing: { label: uiText('未探测', 'Not probed'), tone: 'info' },
  }
}

export function nodeCapabilityLabel(node: NodeRecord | NormalizedNode, capability: string) {
  const detail = extractCapabilityDetail(node, capability)
  const labels = capabilityLabels()
  const failure = probeFailureLabel(detail, capability === 'geo' || capability === 'ip_risk')
  const reason = formatCurrentResultReason(detail?.reason)
  const control = probeControlLabel(detail)
  const recorded = failure
    ? { label: failure, tone: 'error' as const }
    : control ? { label: control, tone: 'info' as const }
      : { ...(labels[detail?.verdict ?? 'unknown'] ?? labels.unknown) }
  if (!failure && !control && reason && detail?.verdict !== 'available') recorded.label += ` · ${reason}`
  if (detail?.stale || detail?.verdict === 'stale') {
    return { label: `${recorded.label}${uiText(' · 非当前记录', ' · Recorded (not current)')}`, tone: 'info' as const }
  }
  return recorded
}

function hasNodeId(collection: Set<string> | Iterable<string> | undefined, id: string): boolean {
  if (!collection || !id) return false
  if (collection instanceof Set) return collection.has(id)
  for (const item of collection) {
    if (item === id) return true
  }
  return false
}

export function resolveNodeProbeState(
  node: NodeRecord | NormalizedNode,
  probingIds?: Set<string> | Iterable<string>,
  queuedIds?: Set<string> | Iterable<string>
): NodeProbeState {
  const logicalId = (node as NormalizedNode).logicalId ?? (node as NodeRecord).logical_id ?? ''
  const probeState = (node as NormalizedNode).probeState ?? (node as NodeRecord).probe_state
  const health = (node as NormalizedNode).healthStatus ?? (node as NodeRecord).health_status
  if (probeState === 'probing' || health === 'probing' || hasNodeId(probingIds, logicalId)) {
    return 'probing'
  }
  if (probeState === 'queued' || health === 'queued' || hasNodeId(queuedIds, logicalId)) {
    return 'queued'
  }
  return 'idle'
}

export function nodeUnderlyingHealthCategory(
  node: NodeRecord | NormalizedNode
): 'healthy' | 'unhealthy' | 'unknown' {
  const health = (node as NormalizedNode).healthStatus ?? (node as NodeRecord).health_status
  if (health === 'healthy' || health === 'degraded' || (health as string) === 'restricted') return 'healthy'
  if (health === 'unhealthy') return 'unhealthy'
  // The API evaluates revision and observation validity. An explicit unknown is
  // authoritative too; a recorded verdict must not reclassify the current node.
  if (health === 'unknown' || health === 'missing' || health === 'untested' || health === 'undetermined') return 'unknown'

  // Older payloads may omit health or encode only probe activity. Preserve that
  // fallback for usable baseline evidence, never for records marked non-current.
  const baseDetail = extractCapabilityDetail(node, 'baseline')
  if (baseDetail && !baseDetail.stale && baseDetail.verdict !== 'stale') {
    if (baseDetail.verdict === 'error') {
      return 'unhealthy'
    }
    if (isReachableBaselineVerdict(baseDetail.verdict)) {
      return 'healthy'
    }
  }

  // Node has observations (e.g. AI, streaming, geo), but NO baseline observation!
  // CRITICAL: NEVER fall back AI.available or auxiliary capability to healthy!
  // Missing or invalid current baseline classifies canonical node health as unknown.
  return 'unknown'
}

export function nodeHealthDiagnostic(node: NodeRecord | NormalizedNode): NodeHealthDiagnostic | null {
  const category = nodeUnderlyingHealthCategory(node)
  if (category === 'healthy') {
    return null
  }

  const baseDetail = extractCapabilityDetail(node, 'baseline')
  if (baseDetail?.stale || baseDetail?.verdict === 'stale') {
    return {
      code: 'baseline_not_current',
      // The current-node payload marks non-current evidence, but does not
      // identify whether the cause is a revision mismatch or an invalid time.
      shortLabel: uiText('请重新检测以确认当前状态', 'Probe again to confirm the current status'),
      detail: '',
      isBlockedByPolicyOrConfig: false,
    }
  }
  const reason = baseDetail?.reason ?? ''

  if (reason === 'unsafe_tls_rejected') {
    return {
      code: 'unsafe_tls_rejected',
      shortLabel: uiText('安全拒绝：跳过证书校验', 'Security rejection: TLS verification skipped'),
      detail: uiText('节点关闭了 TLS 证书校验，为保护连接安全未执行检测；这不代表线路故障', 'TLS certificate verification is disabled. The node was not checked for security reasons; this does not indicate a connection outage.'),
      isBlockedByPolicyOrConfig: true,
    }
  }
  if (reason === 'unsafe_option_rejected') {
    return {
      code: 'unsafe_option_rejected',
      shortLabel: uiText('安全拒绝：不安全协议选项', 'Security rejection: unsafe protocol options'),
      detail: uiText('节点使用了不安全的连接选项，未执行检测；这不代表线路故障', 'The node uses unsafe connection options and was not checked; this does not indicate a connection outage.'),
      isBlockedByPolicyOrConfig: true,
    }
  }
  if (reason === 'private_target_rejected') {
    return {
      code: 'private_target_rejected',
      shortLabel: uiText('安全拒绝：私有目标地址', 'Security rejection: private target address'),
      detail: uiText('节点地址属于内网或保留网段，未执行检测；这不代表线路故障', 'The node address is private or reserved and was not checked; this does not indicate a connection outage.'),
      isBlockedByPolicyOrConfig: true,
    }
  }
  if (reason === 'credentials_unavailable') {
    return {
      code: 'credentials_unavailable',
      shortLabel: uiText('凭据缺失 / 待核验', 'Missing credentials / pending verification'),
      detail: uiText('节点连接凭据或必要参数缺失，未完成检测；这不代表线路故障', 'Required node credentials or connection parameters are missing. The check was not completed; this does not indicate a connection outage.'),
      isBlockedByPolicyOrConfig: true,
    }
  }
  if (
    reason === 'client_build_failed' ||
    reason === 'probe_dialing_not_configured' ||
    reason === 'request_build_failed'
  ) {
    return {
      code: reason,
      shortLabel: uiText('检测无法启动', 'Check could not start'),
      detail: uiText('无法使用当前连接参数启动检测，未完成连接检查；这不代表线路故障', 'The check could not start with the current connection parameters. Connectivity was not checked; this does not indicate a connection outage.'),
      isBlockedByPolicyOrConfig: true,
    }
  }
  if (reason === 'target_unresolvable') {
    return {
      code: 'target_unresolvable',
      shortLabel: uiText('入口域名无法解析', 'Endpoint hostname cannot be resolved'),
      detail: uiText('节点入口域名 DNS 解析失败，无法建立检测连接', 'Endpoint DNS resolution failed. A check connection could not be established.'),
      isBlockedByPolicyOrConfig: false,
    }
  }
  if (reason === 'transport_error') {
    return {
      code: 'transport_error',
      shortLabel: uiText('传输异常', 'Transport error'),
      detail: uiText('检测时连接或握手失败', 'Connection or handshake failed during the check.'),
      isBlockedByPolicyOrConfig: false,
    }
  }
  if (reason === 'timeout' || reason === 'dial_timeout') {
    return {
      code: reason,
      shortLabel: uiText('探测超时', 'Probe timed out'),
      detail: uiText('探测请求超时，节点代理连接不可达', 'The probe request timed out. The node proxy connection is unreachable.'),
      isBlockedByPolicyOrConfig: false,
    }
  }
  if (reason === 'dns_error' || reason === 'dns_resolution_failed') {
    return {
      code: reason,
      shortLabel: uiText('DNS 解析异常', 'DNS resolution error'),
      detail: uiText('探测过程中 DNS 解析异常，无法连接节点', 'DNS resolution failed during probing. The node could not be reached.'),
      isBlockedByPolicyOrConfig: false,
    }
  }
  if (reason === 'region_mismatch') {
    return {
      code: 'region_mismatch',
      shortLabel: uiText('地区异常', 'Region mismatch'),
      detail: uiText('服务观测地区与出口参考地区不一致（非物理路由绝对证明）', 'The observed service region differs from the reference exit region; this is not definitive evidence of the physical route.'),
      isBlockedByPolicyOrConfig: false,
    }
  }
  if (reason === 'not_executed' || baseDetail?.verdict === 'skipped') {
    return {
      code: reason || 'skipped',
      shortLabel: uiText('未执行', 'Not run'),
      detail: uiText('探测跳过或未执行出站检测，整体状态保持未知', 'The probe was skipped or did not attempt outbound checks. Overall status remains unknown.'),
      isBlockedByPolicyOrConfig: false,
    }
  }
  const failure = probeFailureLabel(baseDetail)
  if (failure) return { code: reason || 'detection_failed', shortLabel: failure, detail: '', isBlockedByPolicyOrConfig: false }
  if (category === 'unhealthy') {
    return {
      code: reason || 'node_connect_failed',
      shortLabel: uiText('连接或握手失败', 'Connection or handshake failed'),
      detail: uiText('节点代理连接或握手阶段失败，已证实当前不可达', 'The node proxy connection or handshake failed, confirming that it is currently unreachable.'),
      isBlockedByPolicyOrConfig: false,
    }
  }

  const caps = node.capabilities ?? {}
  const capKeys = Object.keys(caps)
  if (!baseDetail && capKeys.length > 0) {
    return {
      code: 'baseline_missing',
      shortLabel: uiText('缺少基础连通观测', 'Missing baseline connectivity evidence'),
      detail: uiText('仅有流媒体/AI 等辅助能力记录，缺少有效基础连通性 (baseline) 观测，整体状态待核验', 'Only auxiliary streaming or AI capability records exist. Valid baseline connectivity evidence is missing, so overall status is pending verification.'),
      isBlockedByPolicyOrConfig: false,
    }
  }

  if (baseDetail) {
    return {
      code: 'baseline_unconfirmed',
      shortLabel: uiText('当前连通状态待核验', 'Current connectivity is unconfirmed'),
      detail: uiText('已有基础连通记录，但当前健康状态仍未知。请查看原始证据或重新检测当前连接。', 'A baseline record exists, but current health remains unknown. Inspect the recorded evidence or probe the current connection again.'),
      isBlockedByPolicyOrConfig: false,
    }
  }

  return {
    code: 'probe_missing',
    shortLabel: uiText('尚未探测', 'Not probed yet'),
    detail: uiText('尚无探测观测记录，等待 1 分钟增量巡检或手动刷新入池检测', 'No probe observations yet. Wait for the one-minute incremental check or manually refresh to queue a probe.'),
    isBlockedByPolicyOrConfig: false,
  }
}

export function nodeHealthBadge(
  node: NodeRecord | NormalizedNode
): { label: string; tone: ToastTone } {
  const category = nodeUnderlyingHealthCategory(node)
  if (category === 'healthy') return { label: uiText('正常', 'Healthy'), tone: 'success' }
  const base = extractCapabilityDetail(node, 'baseline')
  if (base && !base.stale) {
    const control = probeControlLabel(base)
    if (control) return { label: control, tone: 'info' }
    const failure = probeFailureLabel(base)
    if (failure) return { label: failure, tone: 'error' }
  }
  if (category === 'unhealthy') return { label: uiText('检测失败 · 未记录具体原因', 'Probe failed · Specific reason not recorded'), tone: 'error' }

  return { label: uiText('未知', 'Unknown'), tone: 'info' }
}

// Exit classification comes only from current typed provider findings. The
// score and policy decision never imply residential, VPN, or a negative flag.
export function nodeRiskTypeLabel(node: NodeRecord | NormalizedNode): string {
  const detail = extractCapabilityDetail(node, 'ip_risk')
  const failure = probeFailureLabel(detail, true)
  if (failure && !detail?.stale) return uiText('出口类型未取得', 'Exit type not obtained')
  return riskTypeLabel(detail)
}

// History reads the fields of that observation, never the node's newer result.
export function riskTypeLabel(detail: StructuredCapabilityStatus | null | undefined): string {
  const unknown = uiText('未知', 'Unknown')
  if (!detail || detail.stale || (detail.verdict !== 'available' && detail.verdict !== 'unknown')) return unknown
  const labels: string[] = []
  const classes: Record<RiskNetworkClass, string> = {
    residential: uiText('家宽', 'Residential'),
    datacenter: uiText('机房/服务器', 'Datacenter/server'),
    mobile: uiText('移动网络', 'Mobile'),
    business: uiText('企业网络', 'Business'),
    unknown: '',
  }
  if (detail.network_class && classes[detail.network_class]) labels.push(classes[detail.network_class])
  const traits: Record<RiskAnonymizerTrait, string> = {
    vpn: 'VPN', tor: 'Tor', proxy: uiText('代理', 'Proxy'),
    residential_proxy: uiText('住宅代理', 'Residential proxy'),
    hosting: detail.network_class === 'datacenter' ? '' : uiText('服务器', 'Hosting'), unknown: '',
  }
  for (const trait of new Set(detail.anonymizer_traits ?? [])) {
    if (traits[trait]) labels.push(traits[trait])
  }
  return labels.length ? labels.join(' · ') : unknown
}

export function nodeRiskBadge(node: NodeRecord | NormalizedNode): { label: string; tone: ToastTone } {
  const capDetail = extractCapabilityDetail(node, 'ip_risk')
  // The API marks old revisions/future observations stale. Risk is a score,
  // not a check verdict or the separate export policy's admission decision.
  if (capDetail?.verdict === 'available' && !capDetail.stale) {
    const raw = capDetail.risk_score?.trim() ?? ''
    const parts = raw.split('%')
    const score = parts[0]?.trim() ?? ''
    const label = parts[1] ?? ''
    const validSuffix = parts.length === 1 || (parts.length === 2 && (label === '' || /^[\t\n\v\f\r ]/.test(label)))
    if (validSuffix && /^(0|[1-9]\d?|100)$/.test(score)) {
      const num = Number(score)
      if (num < 25) return { label: uiText(`低风险 (${score})`, `Low risk (${score})`), tone: 'success' }
      if (num < 65) return { label: uiText(`中风险 (${score})`, `Medium risk (${score})`), tone: 'warning' }
      return { label: uiText(`高风险 (${score})`, `High risk (${score})`), tone: 'error' }
    }
  }
  if (capDetail?.stale || capDetail?.verdict === 'stale') {
    const recorded = nodeCapabilityLabel(node, 'ip_risk')
    return { label: `${uiText('风险未知', 'Unknown risk')} · ${recorded.label}`, tone: 'info' }
  }
  const failure = probeFailureLabel(capDetail, true)
  if (failure) return { label: failure, tone: 'error' }
  if (capDetail?.verdict === 'skipped' || probeControlLabel(capDetail)) return nodeCapabilityLabel(node, 'ip_risk')
  if (capDetail?.verdict === 'unknown' && riskTypeLabel(capDetail) !== uiText('未知', 'Unknown')) {
    return { label: uiText('风险未知 · 未取得评分', 'Unknown risk · Score not obtained'), tone: 'info' }
  }
  return { label: uiText('风险未知', 'Unknown risk'), tone: 'info' }
}

export function formatExpandedPlatformLabel(badge: PlatformBadge): string {
  const platMap: Record<string, string> = {
    netflix: 'NETFLIX',
    openai: 'OPENAI',
    disney: 'DISNEY+',
    youtube: 'YOUTUBE',
    claude: 'CLAUDE',
    gemini: 'GEMINI',
    antigravity: 'ANTIGRAVITY',
  }
  const fullPlat = platMap[badge.platform.toLowerCase()] || badge.platform.toUpperCase()
  let expanded = badge.label
  if (badge.platform.toLowerCase() === 'netflix') {
    expanded = expanded.replace(/^NF\b/, fullPlat)
  } else if (badge.platform.toLowerCase() === 'openai') {
    expanded = expanded.replace(/^GPT⁺?\b/, (m) => (m.includes('⁺') ? `${fullPlat}⁺` : fullPlat))
  } else if (badge.platform.toLowerCase() === 'youtube') {
    expanded = expanded.replace(/^YT\b/, fullPlat)
  } else if (badge.platform.toLowerCase() === 'disney') {
    expanded = expanded.replace(/^D\+\b/, fullPlat)
  } else if (badge.platform.toLowerCase() === 'claude') {
    expanded = expanded.replace(/^Claude\b/i, fullPlat)
  } else if (badge.platform.toLowerCase() === 'gemini') {
    expanded = expanded.replace(/^Gemini\b/i, fullPlat)
  } else if (badge.platform.toLowerCase() === 'antigravity') {
    expanded = expanded.replace(/^Antigravity\b/i, fullPlat)
  } else if (!expanded.toUpperCase().includes(fullPlat)) {
    expanded = `${fullPlat}: ${expanded}`
  }
  return expanded
}

export function getNodePlatformBadges(
  node: NodeRecord | NormalizedNode,
  kind: 'streaming' | 'ai'
): PlatformBadge[] {
  const detail = extractCapabilityDetail(node, kind)
  if (!detail || !detail.platforms) {
    return []
  }
  const canonicalOrder =
    kind === 'streaming'
      ? ['netflix', 'youtube', 'disney']
      : ['openai', 'claude', 'gemini', 'antigravity']

  const allKeys = Object.keys(detail.platforms)
  const sortedKeys = [
    ...canonicalOrder.filter((k) => allKeys.includes(k)),
    ...allKeys.filter((k) => !canonicalOrder.includes(k)),
  ]

  return sortedKeys.map((key): PlatformBadge => {
    const badge = formatPlatformBadge(key, detail.platforms![key])
    if (!detail.stale) return badge

    // Current-node views qualify non-current evidence without rewriting its
    // recorded verdict or the formatter shared with observation history.
    const qualification = uiText(
      '之前的检测记录，请重新检测以确认当前状态。',
      'Earlier check record. Probe again to confirm the current status.'
    )
    const recorded = `${uiText('检测结论', 'Recorded verdict')}: ${probeVerdictLabel(badge.verdict)}`
    return {
      ...badge,
      label: `${badge.label}${uiText(' · 非当前记录', ' · Recorded (not current)')}`,
      tone: 'info',
      tooltip: [qualification, recorded, badge.tooltip].filter(Boolean).join(' · '),
    }
  })
}

export function getNodeSpeedBadge(
  node: NodeRecord | NormalizedNode
): { label: string; tone: ToastTone } | null {
  const speedDetail = extractCapabilityDetail(node, 'speed')
  if (!speedDetail) return null
  if (speedDetail.verdict === 'available' && !speedDetail.stale && typeof speedDetail.throughput === 'number' && Number.isFinite(speedDetail.throughput) && speedDetail.throughput > 0) {
    return {
      label: `🚀 ${formatSpeed(speedDetail.throughput)}`,
      tone: 'info',
    }
  }
  return null
}

export function getNodeGeoRegion(node: NodeRecord | NormalizedNode): string | null {
  const geoDetail = extractCapabilityDetail(node, 'geo')
  if (geoDetail?.verdict === 'available' && !geoDetail.stale && /^[A-Za-z]{2}$/.test(geoDetail.region ?? '')) {
    return geoDetail.region!.toUpperCase()
  }
  return null
}

export function resolveNodeLatencyMs(node: NodeRecord | NormalizedNode): number | null {
  const health = (node as NormalizedNode).healthStatus ?? (node as NodeRecord).health_status
  const category = nodeUnderlyingHealthCategory(node)
  if (
    health === 'unhealthy' ||
    health === 'unknown' ||
    health === 'missing' ||
    health === 'untested' ||
    health === 'undetermined' ||
    category === 'unhealthy' ||
    category === 'unknown' ||
    (category as string) === 'untested' ||
    (category as string) === 'unprobed'
  ) {
    return null
  }
  const baseDetail = extractCapabilityDetail(node, 'baseline')
  if (
    baseDetail &&
    isReachableBaselineVerdict(baseDetail.verdict) &&
    !baseDetail.stale &&
    typeof baseDetail.latency_ms === 'number' &&
    Number.isFinite(baseDetail.latency_ms) &&
    baseDetail.latency_ms > 0
  ) {
    return baseDetail.latency_ms
  }
  return null
}

export function formatNodeLatency(node: NodeRecord | NormalizedNode): string {
  const ms = resolveNodeLatencyMs(node)
  if (ms === null || ms <= 0) {
    return '--'
  }
  return `${ms} ms`
}

export function nodeLatencyTone(node: NodeRecord | NormalizedNode): ToastTone {
  const ms = resolveNodeLatencyMs(node)
  if (ms === null || ms <= 0) {
    const health = nodeHealthBadge(node)
    if (health.tone === 'error') return 'error'
    return 'info'
  }
  if (ms < 100) return 'success'
  if (ms <= 250) return 'warning'
  return 'error'
}
