// @vitest-environment jsdom
import { describe, expect, it, vi, beforeEach, onTestFinished } from 'vitest'
import { setLocale } from '../../locales'
import {
  SUPPORTED_NODE_PROTOCOLS,
  normalizeNode,
  nodeCapabilityLabel,
  nodeHealthBadge,
  nodeHealthDiagnostic,
  nodeUnderlyingHealthCategory,
  nodeRiskBadge,
  formatNodeLatency,
  nodeLatencyTone,
  resolveNodeLatencyMs,
  protocolSupportedTargets,
  renderNodePreview,
  renderSafeNodePreview,
  validateNodeConnectionProfile,
  getNodeGeoRegion,
  getNodePlatformBadges,
  type NodeRecord,
} from './nodeView'
import { subscriptionPatchPayload } from '../subscriptions/useSubscriptions'
import { api } from '../../api/client'
import { uiText } from '../../locales/redesign'
import { formatPlatformBadge, probeVerdictLabel, type PlatformCapability } from '../probes/probeTypes'

vi.mock('../../locales/redesign', () => ({
  uiText: vi.fn((zh: string, _en: string) => zh),
}))

vi.mock('../../ui/PageToolbar.vue', () => ({
  default: {
    name: 'PageToolbar',
    props: ['title', 'description'],
    template: `
      <div data-testid="page-toolbar" class="flex flex-wrap items-center justify-between gap-3 mb-2">
        <div class="flex items-center gap-2">
          <slot name="default" />
        </div>
        <div class="flex items-center gap-2">
          <slot name="actions" />
        </div>
      </div>
    `,
  },
}))

async function openNodeConfirmation(host: HTMLElement, testId: string) {
  await vi.waitFor(() => expect(host.querySelector<HTMLDialogElement>(`[data-testid="${testId}"]`)?.open).toBe(true))
  return host.querySelector<HTMLDialogElement>(`[data-testid="${testId}"]`)!
}

describe('current-node platform evidence projection', () => {
  const base: NodeRecord = { probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'recorded', display_name: 'Recorded node', protocol: 'ss', active: true }
  const claude: PlatformCapability = {
    verdict: 'available', sub_tier: 'unlocked', region: 'US', exit_region: 'JP',
    reason: 'claude_available', region_source: 'cdn_trace', evidence_scope: 'cdn_trace',
    summary: 'CDN trace region (US); account/chat eligibility unverified',
  }
  const qualification = '之前的检测记录，请重新检测以确认当前状态。'

  it.each(['ai', 'streaming'] as const)('qualifies all %s conclusions without mutating raw or normalized evidence', (kind) => {
    const platforms: Record<string, PlatformCapability> = kind === 'ai'
      ? {
          future_platform: { verdict: 'skipped', reason: 'cancelled' },
          gemini: { verdict: 'error', reason: 'gemini_marker_missing' },
          claude,
          openai: { verdict: 'restricted', reason: 'access_restricted', evidence_scope: 'anonymous_preflight' },
          antigravity: { verdict: 'available', sub_tier: 'reachable', reason: 'antigravity_entry_reachable', evidence_scope: 'network_entry' },
        }
      : {
          future_platform: { verdict: 'skipped', reason: 'cancelled' },
          disney: { verdict: 'error', reason: 'transport_error' },
          youtube: { verdict: 'restricted', sub_tier: 'banned', region: 'CN' },
          netflix: { verdict: 'available', sub_tier: 'full', region: 'US' },
        }
    const node: NodeRecord = { ...base, capabilities: { [kind]: { verdict: 'available', stale: true, platforms } } }
    const order = kind === 'ai'
      ? ['openai', 'claude', 'gemini', 'antigravity', 'future_platform']
      : ['netflix', 'youtube', 'disney', 'future_platform']
    for (const input of [node, normalizeNode(node)]) {
      const before = JSON.stringify(input)
      const badges = getNodePlatformBadges(input, kind)
      expect(badges.map((badge) => badge.platform)).toEqual(order)
      for (const badge of badges) {
        const original = formatPlatformBadge(badge.platform, platforms[badge.platform])
        expect(badge).toEqual({
          ...original,
          label: `${original.label} · 非当前记录`,
          tone: 'info',
          tooltip: [qualification, `检测结论: ${probeVerdictLabel(original.verdict)}`, original.tooltip].filter(Boolean).join(' · '),
        })
      }
      expect(JSON.stringify(input)).toBe(before)
    }
    for (const stale of [false, undefined]) {
      const currentNode: NodeRecord = { ...base, capabilities: { [kind]: { verdict: 'available', stale, platforms } } }
      const originals = order.map((key) => formatPlatformBadge(key, platforms[key]))
      expect(getNodePlatformBadges(currentNode, kind)).toEqual(originals)
      expect(getNodePlatformBadges(normalizeNode(currentNode), kind)).toEqual(originals)
    }
    const projected = getNodePlatformBadges(node, kind)
    if (kind === 'ai') {
      const tooltip = projected.find((badge) => badge.platform === 'claude')!.tooltip!
      for (const text of ['US', 'JP', 'CDN 追踪', '账号登录和对话权限未核验']) expect(tooltip).toContain(text)
      expect(tooltip).not.toContain('cdn_trace')
      expect(tooltip).not.toContain(claude.summary!)
      expect(projected.find((badge) => badge.platform === 'antigravity')!.tooltip).toContain('模型资格未核验')
      // Presentation changes do not rewrite the recorded verdict or badge tone.
      expect(formatPlatformBadge('claude', claude).tone).toBe('success')
      expect(formatPlatformBadge('claude', claude).label).toBe('Claude (US)')
    }
  })

  it('uses the same neutral qualification for every API stale cause and the parent stale verdict', () => {
    for (const detail of [
      { verdict: 'available' as const, stale: true, observed_at: '2026-11-27T01:00:00Z' },
      { verdict: 'available' as const, stale: true, observed_at: '2099-01-01T00:00:00Z' },
      { verdict: 'available' as const, stale: true, observed_at: '' },
      { verdict: 'stale' as const },
    ]) {
      const node: NodeRecord = { ...base, capabilities: { ai: { ...detail, platforms: { claude } } } }
      for (const input of [node, normalizeNode(node)]) {
        const [badge] = getNodePlatformBadges(input, 'ai')
        expect(badge.label).toBe('Claude (US) · 非当前记录')
        expect(badge.tone).toBe('info')
        expect(badge.tooltip).toMatch(/^之前的检测记录，请重新检测以确认当前状态。/)
        expect(badge.tooltip).not.toContain(`(${badge.verdict})`)
        expect(badge.tooltip).not.toMatch(/连接已修改|旧版本|小时|曾经可用/)
      }
    }
  })

  it('leaves current results and the non-stale sibling unchanged and restores current projection on refresh', () => {
    const current = formatPlatformBadge('claude', claude)
    for (const stale of [false, undefined]) {
      const node: NodeRecord = {
        ...base,
        capabilities: {
          ai: { verdict: 'available', stale, platforms: { claude } },
          streaming: { verdict: 'available', stale: true, platforms: { netflix: { verdict: 'available' } } },
        },
      }
      expect(getNodePlatformBadges(node, 'ai')).toEqual([current])
      expect(getNodePlatformBadges(normalizeNode(node), 'ai')).toEqual([current])
      expect(getNodePlatformBadges(node, 'streaming')[0].label).toContain('非当前记录')
    }
    const old: NodeRecord = { ...base, capabilities: { ai: { verdict: 'available', stale: true, platforms: { claude } } } }
    expect(getNodePlatformBadges(old, 'ai')[0].tone).toBe('info')
    const refreshed: NodeRecord = { ...base, capabilities: { ai: { verdict: 'available', stale: false, platforms: { claude } } } }
    expect(getNodePlatformBadges(refreshed, 'ai')).toEqual([current])
    expect(getNodePlatformBadges(old, 'ai')[0].tone).toBe('info')
  })

  it('localizes the qualification and recorded verdict even without an original tooltip', () => {
    vi.mocked(uiText).mockImplementation((_zh, en) => en)
    try {
      const cap: PlatformCapability = { verdict: 'available' }
      const node: NodeRecord = { ...base, capabilities: { ai: { verdict: 'available', stale: true, platforms: { future_platform: cap } } } }
      const original = formatPlatformBadge('future_platform', cap)
      expect(original.tooltip).toBeUndefined()
      const [badge] = getNodePlatformBadges(node, 'ai')
      expect(badge.label).toBe(`${original.label} · Recorded (not current)`)
      expect(badge.tone).toBe('info')
      expect(badge.tooltip).toBe('Earlier check record. Probe again to confirm the current status. · Recorded verdict: Available')
    } finally {
      vi.mocked(uiText).mockImplementation((zh) => zh)
    }
  })
})

describe('current health authority and recorded baseline evidence', () => {
  const base: NodeRecord = { probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'revision-2', display_name: 'Changed connection', protocol: 'ss', active: true, connection_revision: 2 }

  it.each([
    { name: 'old-revision error', verdict: 'error' as const, observed_at: '2026-11-30T01:24:29Z' },
    { name: 'old-revision success', verdict: 'available' as const, observed_at: '2026-11-30T01:24:29Z' },
    { name: 'future observation', verdict: 'error' as const, observed_at: '2099-01-01T00:00:00Z' },
    { name: 'invalid observation time', verdict: 'available' as const, observed_at: '' },
  ])('keeps $name inspectable without classifying current health', ({ verdict, observed_at }) => {
    // The API marks revision mismatch and invalid observation times stale; no TTL is inferred here.
    const node: NodeRecord = {
      ...base, health_status: 'unknown', probe_state: 'idle', probe_stale: true,
      capabilities: {
        baseline: { verdict, stale: true, observed_at, latency_ms: 45, summary: 'reason=transport_error' },
        ai: { verdict: 'available', stale: false },
      },
    }
    const original = JSON.stringify(node)
    for (const view of [node, normalizeNode(node)]) {
      expect(nodeUnderlyingHealthCategory(view)).toBe('unknown')
      expect(nodeHealthBadge(view)).toEqual({ label: '未知', tone: 'info' })
      expect(nodeHealthDiagnostic(view)?.code).toBe('baseline_not_current')
      expect(nodeHealthDiagnostic(view)?.shortLabel).toBe('请重新检测以确认当前状态')
      expect(nodeHealthDiagnostic(view)?.detail).toBe('')
      expect(resolveNodeLatencyMs(view)).toBeNull()
      expect(nodeCapabilityLabel(view, 'baseline').tone).toBe('info')
      expect(nodeCapabilityLabel(view, 'baseline').label).toContain('非当前记录')
      expect(nodeCapabilityLabel(view, 'ai')).toEqual({ label: '可用', tone: 'success' })
    }
    expect(normalizeNode(node).capabilityDetails.baseline).toMatchObject(node.capabilities!.baseline as object)
    expect(JSON.stringify(node)).toBe(original)
  })

  it('respects explicit unknown even for an unqualified verdict and preserves current diagnostics', () => {
    for (const verdict of ['available', 'error'] as const) {
      const node: NodeRecord = { ...base, health_status: 'unknown', capabilities: { baseline: { verdict, stale: false, reason: 'transport_error', summary: 'reason=transport_error' } } }
      expect(nodeUnderlyingHealthCategory(node)).toBe('unknown')
      expect(nodeUnderlyingHealthCategory(normalizeNode(node))).toBe('unknown')
      expect(nodeHealthDiagnostic(node)?.code).toBe('transport_error')
    }
    expect(nodeHealthDiagnostic({ ...base, health_status: 'unknown', capabilities: { baseline: 'available' } })?.code).toBe('baseline_unconfirmed')
  })

  it('retains valid current outcomes and legacy activity fallback without expiring old observations', () => {
    for (const [verdict, category] of [['available', 'healthy'], ['restricted', 'healthy'], ['error', 'unhealthy']] as const) {
      for (const health_status of [undefined, 'queued', 'probing', category] as const) {
        const node: NodeRecord = {
          ...base, health_status, probe_state: 'queued',
          capabilities: { baseline: { verdict, stale: false, observed_at: '2020-01-01T00:00:00Z', latency_ms: 42, reason: 'transport_error', summary: 'reason=transport_error' } },
        }
        for (const view of [node, normalizeNode(node)]) {
          expect(nodeUnderlyingHealthCategory(view)).toBe(category)
          expect(nodeHealthDiagnostic(view)?.code ?? null).toBe(category === 'healthy' ? null : 'transport_error')
          expect(resolveNodeLatencyMs(view)).toBe(category === 'healthy' ? 42 : null)
        }
        const nonCurrent: NodeRecord = { ...node, health_status: health_status === category ? undefined : health_status, capabilities: { baseline: { verdict, stale: true } } }
        expect(nodeUnderlyingHealthCategory(nonCurrent)).toBe('unknown')
        expect(nodeUnderlyingHealthCategory(normalizeNode(nonCurrent))).toBe('unknown')
      }
    }
    for (const health_status of ['unknown', 'missing', 'untested', 'undetermined'] as const) {
      expect(nodeUnderlyingHealthCategory({ ...base, health_status, capabilities: { baseline: 'error' } })).toBe('unknown')
    }
    expect(nodeUnderlyingHealthCategory({ ...base, capabilities: { baseline: 'stale' } })).toBe('unknown')
  })

  it.each(['available', 'restricted'] as const)('keeps a current %s baseline latency and its own time through normalization and presentation', verdict => {
    const baselineAt = '2026-12-01T12:00:00Z'
    const auxiliaryAt = '2026-12-01T12:05:00Z'
    const node: NodeRecord = {
      ...base, health_status: 'healthy', latency_ms: 999, last_probed_at: auxiliaryAt,
      capabilities: {
        baseline: { verdict, stale: false, latency_ms: 39, observed_at: baselineAt },
        ai: { verdict: 'available', latency_ms: 150, observed_at: auxiliaryAt },
      },
    }
    const normalized = normalizeNode(node)
    expect(normalized.latencyMs).toBe(39)
    expect(normalized.lastProbedAt).toBe(baselineAt)
    for (const view of [node, normalized]) {
      expect(nodeUnderlyingHealthCategory(view)).toBe('healthy')
      expect(resolveNodeLatencyMs(view)).toBe(39)
      expect(formatNodeLatency(view)).toBe('39 ms')
    }
    expect(node.last_probed_at).toBe(auxiliaryAt)
    expect(node.latency_ms).toBe(999)
  })

  it.each(['available', 'restricted'] as const)('does not borrow latency for invalid or non-current %s baseline measurements', verdict => {
    const baseline = { verdict, stale: false, latency_ms: 39, observed_at: '2026-12-01T12:00:00Z' }
    const cases: NodeRecord[] = [
      ...[0, -1, Number.NaN, Number.POSITIVE_INFINITY].map(latency_ms => ({ ...base, health_status: 'healthy' as const, latency_ms: 999, capabilities: { baseline: { ...baseline, latency_ms } } })),
      ...(['unknown', 'unhealthy', 'missing'] as const).map(health_status => ({ ...base, health_status, latency_ms: 999, capabilities: { baseline } })),
      { ...base, health_status: 'unknown', latency_ms: 999, capabilities: { baseline: { ...baseline, stale: true } } },
    ]
    for (const node of cases) {
      const normalized = normalizeNode(node)
      expect(normalized.latencyMs).toBeNull()
      for (const view of [node, normalized]) {
        expect(resolveNodeLatencyMs(view)).toBeNull()
        expect(formatNodeLatency(view)).toBe('--')
      }
    }
  })
})

describe('node view helpers & plaintext WireGuard / TUIC connection handling', () => {
  it('supports all 7 modern protocols and maps target compatibility accurately', () => {
    expect(SUPPORTED_NODE_PROTOCOLS).toEqual([
      'ss',
      'vmess',
      'vless',
      'trojan',
      'hysteria2',
      'wireguard',
      'tuic',
    ])
    expect(protocolSupportedTargets('wireguard')).toEqual(['mihomo', 'singbox', 'surge'])
    expect(protocolSupportedTargets('tuic')).toEqual(['mihomo', 'singbox', 'surge'])
    expect(protocolSupportedTargets('vless')).toEqual(['mihomo', 'singbox'])
    expect(protocolSupportedTargets('hysteria2')).toEqual(['mihomo', 'singbox', 'surge'])
    expect(protocolSupportedTargets('ss')).toEqual(['mihomo', 'singbox', 'surge', 'qx'])
    expect(protocolSupportedTargets('vmess')).toEqual(['mihomo', 'singbox', 'surge', 'qx'])
    expect(protocolSupportedTargets('trojan')).toEqual(['mihomo', 'singbox', 'surge', 'qx'])
  })

  it('shows risk score bands without turning failed checks or stale scores into risk', () => {
    const base: NodeRecord = { probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'risk', protocol: 'ss', display_name: 'Risk', active: true }
    for (const [score, label] of [['0', '低风险 (0)'], ['24% low', '低风险 (24)'], ['25', '中风险 (25)'], ['64', '中风险 (64)'], ['65', '高风险 (65)'], ['100', '高风险 (100)']]) {
      expect(nodeRiskBadge({ ...base, capabilities: { ip_risk: { verdict: 'available', risk_score: score } } }).label).toBe(label)
    }
    for (const cap of [
      { verdict: 'error' as const, risk_score: '65' },
      { verdict: 'available' as const, risk_score: '0', stale: true },
      { verdict: 'available' as const, risk_score: '101' },
      { verdict: 'available' as const, risk_score: '15%garbage' },
      { verdict: 'available' as const, risk_score: '01' },
    ]) {
      expect(nodeRiskBadge({ ...base, capabilities: { ip_risk: cap } })).toEqual(cap.verdict === 'error'
        ? { label: '检测失败 · 未记录具体原因', tone: 'error' }
        : 'stale' in cap && cap.stale ? { label: '风险未知 · 可用 · 非当前记录', tone: 'info' }
        : { label: '风险未知', tone: 'info' })
    }
  })

  it.each(['zh-CN', 'en-US'] as const)('renders executed failures separately from missing and control outcomes (%s)', locale => {
    setLocale(locale)
    onTestFinished(() => setLocale('zh-CN'))
    const base = { probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'failure', protocol: 'ss', display_name: 'failure', active: true } satisfies NodeRecord
    const failed = normalizeNode({ ...base, capabilities: {
      baseline: { verdict: 'error', reason: 'transport_error', executed: true },
      geo: { verdict: 'error', reason: 'timeout', executed: true, failure_stage: 'timeout' },
      ip_risk: { verdict: 'restricted', reason: 'rate_limited', executed: true, failure_stage: 'risk_score' },
    } })
    const missing = normalizeNode({ ...base })
    const skipped = normalizeNode({ ...base, capabilities: { geo: { verdict: 'skipped', reason: 'budget_not_executed', executed: false } } })
    const zh = locale === 'zh-CN'
    expect(nodeCapabilityLabel(failed, 'baseline').label).toContain(zh ? '检测失败 · 网络连接或握手异常' : 'Probe failed · Connection or handshake error')
    expect(nodeCapabilityLabel(failed, 'geo').label).toContain(zh ? '检测失败 · 探测连接或响应超时' : 'Probe failed · Probe connection or response timed out')
    expect(nodeRiskBadge(failed).label).toContain(zh ? '查询被限流' : 'Query rate limited')
    expect(nodeRiskBadge(failed).label).not.toMatch(/高风险|High risk/)
    expect(nodeCapabilityLabel(missing, 'geo').label).toBe(zh ? '未知' : 'Unknown')
    expect(nodeCapabilityLabel(skipped, 'geo').label).toContain(zh ? '未执行' : 'Not run')
  })

  it('normalizes empty node connection cleanly without fabricated defaults', () => {
    const node = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'node-1',
      protocol: 'wireguard',
      display_name: ' Tokyo 01 ',
      active: true,
    })
    expect(node).toMatchObject({
      probeEligibility: { eligible: true, reason: 'eligible' },
      logicalId: 'node-1',
      displayName: 'Tokyo 01',
      protocol: 'wireguard',
      active: true,
    })
    expect(node.connection.server).toBe('')
    expect(node.connection.port).toBe(0)
    expect(node.connection.localAddress).toEqual([])
    expect(node.connection.publicKey).toBe('')
    expect(node.connection.privateKey).toBe('')
    expect(node.connection.preSharedKey).toBe('')
    expect(node.connection.password).toBe('')
  })

  it('maps API node plaintext credentials and renders Mihomo/sing-box previews directly', () => {
    const wgNode = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'node-wg-jp',
      protocol: 'wireguard',
      display_name: 'JP WireGuard 01',
      active: true,
      server: '198.51.100.10',
      port: 51820,
      credentials: {
        local_address: ['10.0.0.2/32', 'fd00::2/128'],
        public_key: 'peer-pub-key-base64',
        private_key: 'wg-plaintext-private-key',
        pre_shared_key: 'wg-plaintext-psk',
        mtu: 1400,
        dns: ['1.1.1.1', '8.8.8.8'],
        reserved: [1, 2, 3],
      },
    })

    expect(wgNode.connection.server).toBe('198.51.100.10')
    expect(wgNode.connection.port).toBe(51820)
    expect(wgNode.connection.localAddress).toEqual(['10.0.0.2/32', 'fd00::2/128'])
    expect(wgNode.connection.publicKey).toBe('peer-pub-key-base64')
    expect(wgNode.connection.privateKey).toBe('wg-plaintext-private-key')
    expect(wgNode.connection.preSharedKey).toBe('wg-plaintext-psk')
    expect(wgNode.connection.mtu).toBe(1400)
    expect(wgNode.connection.dns).toEqual(['1.1.1.1', '8.8.8.8'])
    expect(wgNode.connection.reserved).toEqual([1, 2, 3])

    const tuicNode = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'node-tuic-sg',
      protocol: 'tuic',
      display_name: 'SG TUIC 01',
      active: true,
      server: '198.51.100.11',
      port: 8443,
      credentials: {
        uuid: '11111111-2222-4333-8444-555555555555',
        password: 'tuic-plaintext-password',
        congestion_control: 'bbr',
        udp_relay_mode: 'quic',
        alpn: ['h3'],
        sni: 'tuic.sg.example.com',
        disable_sni: false,
      },
    })

    expect(tuicNode.connection.server).toBe('198.51.100.11')
    expect(tuicNode.connection.port).toBe(8443)
    expect(tuicNode.connection.uuid).toBe('11111111-2222-4333-8444-555555555555')
    expect(tuicNode.connection.password).toBe('tuic-plaintext-password')
    expect(tuicNode.connection.congestionControl).toBe('bbr')
    expect(tuicNode.connection.udpRelayMode).toBe('quic')
    expect(tuicNode.connection.alpn).toEqual(['h3'])
    expect(tuicNode.connection.sni).toBe('tuic.sg.example.com')

    const wgYaml = renderNodePreview(wgNode, 'mihomo')
    expect(wgYaml).toContain('type: wireguard')
    expect(wgYaml).toContain('ip: 10.0.0.2/32')
    expect(wgYaml).toContain('ipv6: fd00::2/128')
    expect(wgYaml).toContain('public-key: peer-pub-key-base64')
    expect(wgYaml).toContain('private-key: wg-plaintext-private-key')
    expect(wgYaml).toContain('pre-shared-key: wg-plaintext-psk')

    const tuicJson = renderSafeNodePreview(tuicNode, 'singbox')
    expect(tuicJson).toContain('"type": "tuic"')
    expect(tuicJson).toContain('"uuid": "11111111-2222-4333-8444-555555555555"')
    expect(tuicJson).toContain('"congestion_control": "bbr"')
    expect(tuicJson).toContain('"udp_relay_mode": "quic"')
    expect(tuicJson).toContain('"password": "tuic-plaintext-password"')
  })

  it('validates WireGuard and TUIC required connection fields', () => {
    expect(
      validateNodeConnectionProfile('wireguard', {
        server: '198.51.100.10',
        port: 51820,
        localAddress: [],
        publicKey: 'pub-key',
        privateKey: 'priv-key',
      })
    ).toContain('local_address')

    expect(
      validateNodeConnectionProfile('wireguard', {
        server: '198.51.100.10',
        port: 51820,
        localAddress: ['10.0.0.2/32'],
        publicKey: '',
        privateKey: 'priv-key',
      })
    ).toContain('public_key')

    expect(
      validateNodeConnectionProfile('wireguard', {
        server: '198.51.100.10',
        port: 51820,
        localAddress: ['10.0.0.2/32'],
        publicKey: 'pub-key',
        privateKey: '',
      })
    ).toContain('private_key')

    expect(
      validateNodeConnectionProfile('tuic', {
        server: '198.51.100.11',
        port: 8443,
        uuid: '',
        password: 'tuic-password',
      })
    ).toContain('uuid')

    expect(
      validateNodeConnectionProfile('tuic', {
        server: '198.51.100.11',
        port: 8443,
        uuid: '11111111-2222-4333-8444-555555555555',
        password: '',
      })
    ).toContain('password')
  })

  it('renders probe status, health badge, and risk badge as localized Chinese labels', () => {
    const node: NodeRecord = {
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'node-2',
      protocol: 'ss',
      display_name: 'Seoul',
      active: false,
      capabilities: { streaming: 'available', ai: 'restricted' },
      ip_risk_summary: { risk_band: 'low', decision: 'allow', status: 'fresh' },
    }
    expect(nodeCapabilityLabel(node, 'streaming')).toEqual({ label: '可用', tone: 'success' })
    expect(nodeCapabilityLabel(node, 'ai')).toEqual({ label: '受限', tone: 'warning' })
    expect(nodeCapabilityLabel(node, 'geo')).toEqual({ label: '未知', tone: 'info' })
    expect(nodeCapabilityLabel({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'abn', display_name: 'abn', protocol: 'ss', active: true, capabilities: { ai: 'abnormal' } }, 'ai')).toEqual({ label: '异常', tone: 'warning' })
    expect(nodeCapabilityLabel({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'skp', display_name: 'skp', protocol: 'ss', active: true, capabilities: { ai: 'skipped' } }, 'ai')).toEqual({ label: '未执行', tone: 'info' })
    expect(nodeCapabilityLabel({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'err', display_name: 'err', protocol: 'ss', active: true, capabilities: { ai: 'error' } }, 'ai')).toEqual({ label: '检测失败 · 未记录具体原因', tone: 'error' })

    // Auxiliary-only capability records do not establish health
    expect(nodeHealthBadge({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'n1', protocol: 'ss', display_name: 'N1', active: true, capabilities: { streaming: 'available' } })).toEqual({
      label: '未知',
      tone: 'info',
    })
    expect(nodeHealthBadge({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'n1-baseline', protocol: 'ss', display_name: 'N1', active: true, capabilities: { baseline: { verdict: 'available', latency_ms: 50 } } })).toEqual({
      label: '正常',
      tone: 'success',
    })
    expect(nodeHealthBadge(node)).toEqual({ label: '未知', tone: 'info' })
    expect(nodeHealthBadge({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'n2', protocol: 'ss', display_name: 'N2', active: true, capabilities: { baseline: 'error' } })).toEqual({
      label: '检测失败 · 未记录具体原因',
      tone: 'error',
    })
    expect(nodeHealthBadge({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'n3', protocol: 'ss', display_name: 'N3', active: true })).toEqual({
      label: '未知',
      tone: 'info',
    })

    // Policy admission summaries are separate from current probe risk evidence.
    expect(nodeRiskBadge(node)).toEqual({ label: '风险未知', tone: 'info' })
    expect(nodeRiskBadge({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'n4', protocol: 'ss', display_name: 'N4', active: true, ip_risk_summary: { risk_band: 'medium' } })).toEqual({
      label: '风险未知',
      tone: 'info',
    })
    expect(nodeRiskBadge({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'n5', protocol: 'ss', display_name: 'N5', active: true, ip_risk_summary: { risk_band: 'high' } })).toEqual({
      label: '风险未知',
      tone: 'info',
    })

    const enrichedNode = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'n-enriched',
      protocol: 'vless',
      display_name: 'Tokyo Enriched',
      active: true,
      latency_ms: 42,
      last_probed_at: '2026-09-26T10:00:00Z',
      health_status: 'healthy',
      probe_missing: false,
      probe_stale: false,
      capabilities: {
        baseline: { verdict: 'available', latency_ms: 42, observed_at: '2026-09-26T10:00:00Z', stale: false },
        streaming: { verdict: 'available', latency_ms: 85, observed_at: '2026-09-26T10:00:00Z', stale: false },
      },
    })
    expect(enrichedNode.latencyMs).toBe(42)
    expect(formatNodeLatency(enrichedNode)).toBe('42 ms')
    expect(nodeLatencyTone(enrichedNode)).toBe('success')
    expect(nodeHealthBadge(enrichedNode)).toEqual({ label: '正常', tone: 'success' })
    expect(nodeCapabilityLabel(enrichedNode, 'streaming')).toEqual({ label: '可用', tone: 'success' })

    const probingNode = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'n-probing',
      protocol: 'vless',
      display_name: 'HK Probing 01',
      active: true,
      probe_state: 'probing',
      health_status: 'probing',
      latency_ms: 35,
    })
    expect(probingNode.probeState).toBe('probing')
    expect(nodeHealthBadge(probingNode)).toEqual({ label: '未知', tone: 'info' })

    const queuedNode = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'n-queued',
      protocol: 'trojan',
      display_name: 'SG Queued 02',
      active: true,
      probe_state: 'queued',
    })
    expect(queuedNode.probeState).toBe('queued')
    expect(nodeHealthBadge(queuedNode)).toEqual({ label: '未知', tone: 'info' })

    // Health badge remains underlying canonical health
    expect(nodeHealthBadge(enrichedNode)).toEqual({
      label: '正常',
      tone: 'success',
    })

    // Unhealthy / failed node with latency_ms=0 never resolves to 0 ms or green 'success' badge
    const failedZeroLatencyNode = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'n-failed-0',
      protocol: 'ss',
      display_name: 'RU Failed 0ms',
      active: true,
      health_status: 'unhealthy',
      latency_ms: 0,
      capabilities: {
        baseline: { verdict: 'error', latency_ms: 0, observed_at: '2026-09-26T10:00:00Z' },
      },
    })
    expect(failedZeroLatencyNode.latencyMs).toBeNull()
    expect(resolveNodeLatencyMs(failedZeroLatencyNode)).toBeNull()
    expect(formatNodeLatency(failedZeroLatencyNode)).toBe('--')
    expect(nodeLatencyTone(failedZeroLatencyNode)).toBe('error')

    // Confirmed current policy/configuration failures retain actionable diagnostics.
    const unsafeTlsNode = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'n-unsafe-tls',
      protocol: 'hysteria2',
      display_name: 'Hy2 SkipCert',
      active: true,
      health_status: 'unhealthy',
      probe_missing: false,
      capabilities: {
        baseline: {
          verdict: 'error',
          latency_ms: 0,
          reason: 'unsafe_tls_rejected',
          summary: 'profile=baseline version=baseline-v1 verdict=error reason=unsafe_tls_rejected status=0 latency_ms=0',
        },
      },
    })
    expect(nodeUnderlyingHealthCategory(unsafeTlsNode)).toBe('unhealthy')
    expect(resolveNodeLatencyMs(unsafeTlsNode)).toBeNull()
    expect(nodeHealthBadge(unsafeTlsNode)).toEqual({ label: '检测失败 · 节点关闭了证书校验，未执行检测', tone: 'error' })
    expect(nodeHealthDiagnostic(unsafeTlsNode)?.shortLabel).toContain('安全拒绝：跳过证书校验')
    expect(nodeHealthDiagnostic(unsafeTlsNode)?.detail).not.toMatch(/skip_cert_verify|unsafe_tls_rejected/)

    const credsMissingNode = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'n-creds-missing',
      protocol: 'vless',
      display_name: 'VLESS Missing Creds',
      active: true,
      health_status: 'unhealthy',
      probe_missing: false,
      capabilities: {
        baseline: {
          verdict: 'error',
          latency_ms: 0,
          reason: 'credentials_unavailable',
          summary: 'profile=baseline version=baseline-v1 verdict=error reason=credentials_unavailable status=0 latency_ms=0',
        },
      },
    })
    expect(nodeUnderlyingHealthCategory(credsMissingNode)).toBe('unhealthy')
    expect(nodeHealthBadge(credsMissingNode)).toEqual({ label: '检测失败 · 探针凭据或必要连接参数缺失（未执行出站检测）', tone: 'error' })
    expect(nodeHealthDiagnostic(credsMissingNode)?.detail).toContain('未完成检测')
    expect(nodeHealthDiagnostic(credsMissingNode)?.detail).not.toContain('credentials_unavailable')

    // A confirmed current timeout is unhealthy and retains its specific diagnostic.
    const timeoutNode = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'n-timeout',
      protocol: 'ss',
      display_name: 'Timeout Node',
      active: true,
      health_status: 'unhealthy',
      capabilities: {
        baseline: {
          verdict: 'error',
          latency_ms: 0,
          reason: 'timeout',
          summary: 'profile=baseline version=baseline-v1 verdict=error reason=timeout status=0 latency_ms=0',
        },
      },
    })
    expect(nodeUnderlyingHealthCategory(timeoutNode)).toBe('unhealthy')
    expect(nodeHealthDiagnostic(timeoutNode)?.code).toBe('timeout')
    expect(nodeHealthDiagnostic(timeoutNode)?.shortLabel).toBe('探测超时')

    // Region mismatch diagnostic
    const mismatchNode = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'n-mismatch',
      protocol: 'ss',
      display_name: 'Mismatch Node',
      active: true,
      health_status: 'unknown',
      capabilities: {
        baseline: {
          verdict: 'abnormal',
          reason: 'region_mismatch',
          summary: 'reason=region_mismatch',
        },
      },
    })
    expect(nodeHealthDiagnostic(mismatchNode)?.code).toBe('region_mismatch')
    expect(nodeHealthDiagnostic(mismatchNode)?.shortLabel).toBe('地区异常')

    // Skipped diagnostic
    const skippedNode = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'n-skipped',
      protocol: 'ss',
      display_name: 'Skipped Node',
      active: true,
      health_status: 'unknown',
      capabilities: {
        baseline: {
          verdict: 'skipped',
          reason: 'not_executed',
          summary: 'reason=not_executed',
        },
      },
    })
    expect(nodeHealthDiagnostic(skippedNode)?.code).toBe('not_executed')
    expect(nodeHealthDiagnostic(skippedNode)?.shortLabel).toBe('未执行')

    // A retained available verdict cannot establish the changed connection's health.
    const staleBaselineNode = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'n-stale-baseline',
      protocol: 'vless',
      display_name: 'Stale Baseline Node',
      active: true,
      health_status: 'unknown',
      probe_stale: true,
      probe_missing: false,
      capabilities: {
        baseline: { verdict: 'available', latency_ms: 48, stale: true },
        streaming: { verdict: 'available', latency_ms: 92, stale: false },
      },
    })
    expect(nodeUnderlyingHealthCategory(staleBaselineNode)).toBe('unknown')
    expect(nodeHealthBadge({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'legacy-degraded', protocol: 'ss', display_name: 'legacy', active: true, health_status: 'degraded' })).toEqual({ label: '正常', tone: 'success' })
    for (const status of ['unknown', 'undetermined', 'missing'] as const) {
      expect(nodeUnderlyingHealthCategory({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: status, protocol: 'ss', display_name: status, active: true, health_status: status })).toBe('unknown')
    }
    expect(nodeHealthBadge({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'queued-healthy', protocol: 'ss', display_name: 'queued', active: true, health_status: 'healthy', probe_state: 'queued' })).toEqual({ label: '正常', tone: 'success' })
    expect(nodeHealthBadge({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'transport-fail', protocol: 'ss', display_name: 'failed', active: true, health_status: 'unhealthy', capabilities: { baseline: { verdict: 'error', reason: 'transport_error', summary: 'reason=transport_error' } } })).toEqual({ label: '检测失败 · 网络连接或握手异常（阶段未确权，待核验）', tone: 'error' })
    expect(nodeHealthBadge(staleBaselineNode)).toEqual({ label: '未知', tone: 'info' })
    expect(nodeHealthDiagnostic(staleBaselineNode)?.code).toBe('baseline_not_current')

    // Auxiliary-only records remain unknown and do not pollute baseline latency
    const aiOnlyNode = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'n-ai-only',
      protocol: 'ss',
      display_name: 'AI Fast Node',
      active: true,
      health_status: 'unknown',
      capabilities: {
        ai: { verdict: 'available', latency_ms: 120, observed_at: '2026-09-26T10:00:00Z' },
      },
    })
    expect(nodeUnderlyingHealthCategory(aiOnlyNode)).toBe('unknown')
    expect(resolveNodeLatencyMs(aiOnlyNode)).toBeNull()
    expect(nodeHealthBadge(aiOnlyNode)).toEqual({ label: '未知', tone: 'info' })

    // Zero observations: classified as unknown
    const unprobedNode = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'n-unprobed',
      protocol: 'ss',
      display_name: 'Never Probed Node',
      active: true,
      health_status: 'unknown',
      probe_missing: true,
      capabilities: {},
    })
    expect(nodeUnderlyingHealthCategory(unprobedNode)).toBe('unknown')
    expect(nodeHealthBadge(unprobedNode)).toEqual({ label: '未知', tone: 'info' })
  })

  it('includes plaintext source_url_secret_ref in subscriptionPatchPayload and omits blank URL', () => {
    expect(
      subscriptionPatchPayload({
        name: 'Renamed',
        source_url_secret_ref: ' https://sub.example.com/api/v1/client/subscribe?token=abc ',
        enabled: true,
        config: {},
        refresh_policy: {
          fetch_route: 'inherit',
          interval_seconds: 86400,
          user_agent_policy: 'default',
          timeout_seconds: 30,
          max_response_bytes: 10485760,
        },
      })
    ).toHaveProperty(
      'source_url_secret_ref',
      'https://sub.example.com/api/v1/client/subscribe?token=abc'
    )

    expect(
      subscriptionPatchPayload({
        name: 'Renamed',
        source_url_secret_ref: '   ',
        enabled: true,
        config: {},
        refresh_policy: {
          fetch_route: 'inherit',
          interval_seconds: 86400,
          user_agent_policy: 'default',
          timeout_seconds: 30,
          max_response_bytes: 10485760,
        },
      })
    ).not.toHaveProperty('source_url_secret_ref')
  })
})

describe('NodesView real API detail, plaintext PATCH edit, and failure draft preservation', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    if (typeof globalThis.ResizeObserver === 'undefined') {
      globalThis.ResizeObserver = class {
        observe() {}
        unobserve() {}
        disconnect() {}
      } as any
    }
  })

  it('loads plaintext node detail from GET, sends direct plaintext PATCH to /connection, and preserves draft on failure', async () => {
    const { default: NodesView } = await import('./NodesView.vue')
    const { createApp, h, nextTick } = await import('vue')

    const mockItems: NodeRecord[] = [
      {
        probe_eligibility: { eligible: true, reason: 'eligible' },
        logical_id: 'node-wg-1',
        protocol: 'wireguard',
        display_name: 'WG Tokyo Edge',
        active: true,
        server: '198.51.100.10',
        port: 51820,
      },
      {
        probe_eligibility: { eligible: true, reason: 'eligible' },
        logical_id: 'node-tuic-1',
        protocol: 'tuic',
        display_name: 'TUIC Seoul Edge',
        active: true,
        server: '198.51.100.11',
        port: 8443,
      },
    ]

    const wgDetailNode: NodeRecord = {
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'node-wg-1',
      protocol: 'wireguard',
      display_name: 'WG Tokyo Edge',
      active: true,
      server: '198.51.100.10',
      port: 51820,
      credentials: {
        local_address: ['10.0.0.2/32'],
        public_key: 'wg-peer-public-key-initial',
        private_key: 'wg-private-key-initial',
        pre_shared_key: 'wg-psk-initial',
        mtu: 1420,
        dns: ['1.1.1.1'],
        reserved: [0, 0, 0],
      },
    }

    const tuicDetailNode: NodeRecord = {
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'node-tuic-1',
      protocol: 'tuic',
      display_name: 'TUIC Seoul Edge',
      active: true,
      server: '198.51.100.11',
      port: 8443,
      credentials: {
        uuid: '00000000-0000-4000-8000-000000000077',
        password: 'tuic-password-initial',
        congestion_control: 'bbr',
        udp_relay_mode: 'native',
        alpn: ['h3'],
        sni: 'tuic.kr.example.com',
        disable_sni: false,
      },
    }

    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/nodes') {
        return {
          items: mockItems,
          page: 1,
          page_size: 100,
          total: 2,
        }
      }
      if (path === '/api/v1/nodes/node-wg-1') {
        return {
          node: wgDetailNode,
          sources: [
            {
              node_logical_id: 'node-wg-1',
              subscription_id: 'sub-upstream-tokyo',
              last_seen_fetch_id: 'fetch-01',
            },
          ],
        }
      }
      if (path === '/api/v1/nodes/node-tuic-1') {
        return {
          node: tuicDetailNode,
          sources: [
            {
              node_logical_id: 'node-tuic-1',
              subscription_id: 'sub-upstream-seoul',
              last_seen_fetch_id: 'fetch-02',
            },
          ],
        }
      }
      return {}
    })

    let shouldFailPatch = false
    const patchSpy = vi.spyOn(api, 'patch').mockImplementation(async (path: string, body?: any) => {
      if (shouldFailPatch) {
        throw new Error('422 Unprocessable Entity: invalid_sni')
      }
      if (path === '/api/v1/nodes/node-wg-1/connection') {
        return {
          node: {
            ...wgDetailNode,
            display_name: body.display_name ?? wgDetailNode.display_name,
            server: body.server ?? wgDetailNode.server,
            port: body.port ?? wgDetailNode.port,
            credentials: {
              ...wgDetailNode.credentials,
              local_address: body.local_address ?? wgDetailNode.credentials?.local_address,
              mtu: body.mtu ?? wgDetailNode.credentials?.mtu,
              private_key: body.private_key ?? wgDetailNode.credentials?.private_key,
              pre_shared_key: body.pre_shared_key ?? wgDetailNode.credentials?.pre_shared_key,
            },
          },
          sources: [
            {
              node_logical_id: 'node-wg-1',
              subscription_id: 'sub-upstream-tokyo',
              last_seen_fetch_id: 'fetch-01',
            },
          ],
        }
      }
      throw new Error(`Unexpected PATCH path: ${path}`)
    })

    const mountEl = document.createElement('div')
    document.body.appendChild(mountEl)
    const app = createApp({
      render() {
        return h(NodesView)
      },
    })
    onTestFinished(() => {
      app.unmount()
      mountEl.remove()
    })
    app.mount(mountEl)
    await nextTick()
    await new Promise((r) => setTimeout(r, 30))

    const cards = mountEl.querySelectorAll('[data-testid="node-card"]')
    expect(cards.length).toBe(2)
    const healthFilterSelect = mountEl.querySelector('[data-testid="node-health-filter"]') as HTMLSelectElement | null
    expect(healthFilterSelect).not.toBeNull()
    expect(Array.from(healthFilterSelect!.options, option => [option.value, option.textContent?.trim()])).toEqual([
      ['all', '全部'],
      ['healthy', '正常'],
      ['unhealthy', '异常'],
      ['unknown', '未知'],
    ])

    // 1. Inspect & edit WireGuard node via real API detail + direct plaintext PATCH
    ;cards[0]!.querySelector<HTMLButtonElement>('[data-testid="node-inspect-btn"]')!.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 30))

    const drawer = document.body.querySelector('[data-testid="node-detail-drawer"]')
    expect(drawer).not.toBeNull()
    expect(drawer?.textContent).toContain('WireGuard 端点与对端配置')
    for (const [inputId, labelText] of [
      ['node-display-name-input', '节点显示名称'],
      ['node-server-input', '服务器地址 / IP'],
      ['node-port-input', '端口'],
      ['wg-local-address-input', '内网地址 (CIDR)'],
      ['wg-private-key-input', '客户端私钥 (Private Key)'],
    ]) {
      expect(drawer?.querySelector(`label[for="${inputId}"]`)?.textContent).toContain(labelText)
      expect(drawer?.querySelector(`#${inputId}`)).not.toBeNull()
    }
    expect(drawer?.querySelector('[data-testid="node-reconcile-overwrite-notice"]')?.textContent).toContain(
      '订阅同步'
    )
    expect(drawer?.querySelector('[data-testid="node-reconcile-overwrite-notice"]')?.textContent).toContain('来源提供的连接参数可能覆盖这些修改')
    expect(drawer?.querySelector('[data-testid="node-provenance-sources"]')?.textContent).not.toContain('sub-upstream-tokyo')
    expect(drawer?.querySelector('[data-testid="node-provenance-sources"]')?.textContent).toContain('来源订阅')

    const wgAddrInput = drawer?.querySelector('[data-testid="wg-local-address-input"]') as HTMLInputElement | null
    const wgMtuInput = drawer?.querySelector('[data-testid="wg-mtu-input"]') as HTMLInputElement | null
    const wgPrivInput = drawer?.querySelector('[data-testid="wg-private-key-input"]') as HTMLInputElement | null
    const wgPskInput = drawer?.querySelector('[data-testid="wg-psk-input"]') as HTMLInputElement | null
    expect(wgAddrInput?.value).toBe('10.0.0.2/32')
    expect(wgPrivInput?.value).toBe('wg-private-key-initial')
    expect(wgPskInput?.value).toBe('wg-psk-initial')

    if (wgAddrInput && wgMtuInput && wgPrivInput && wgPskInput) {
      wgAddrInput.value = '10.0.0.9/32, fd00::9/128'
      wgAddrInput.dispatchEvent(new Event('input'))
      wgMtuInput.value = '1380'
      wgMtuInput.dispatchEvent(new Event('input'))
      wgPrivInput.value = 'UPDATED-WG-PRIVATE-KEY'
      wgPrivInput.dispatchEvent(new Event('input'))
      wgPskInput.value = 'UPDATED-WG-PSK'
      wgPskInput.dispatchEvent(new Event('input'))
    }

    const saveBtn = drawer?.querySelector('[data-testid="node-save-connection-btn"]') as HTMLButtonElement | null
    saveBtn?.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 30))

    expect(patchSpy).toHaveBeenCalledTimes(1)
    expect(patchSpy).toHaveBeenCalledWith(
      '/api/v1/nodes/node-wg-1/connection',
      expect.objectContaining({
        local_address: ['10.0.0.9/32', 'fd00::9/128'],
        mtu: 1380,
        private_key: 'UPDATED-WG-PRIVATE-KEY',
        pre_shared_key: 'UPDATED-WG-PSK',
      })
    )

    expect(wgPrivInput?.value).toBe('UPDATED-WG-PRIVATE-KEY')
    expect(wgPskInput?.value).toBe('UPDATED-WG-PSK')
    expect(drawer?.querySelector('[data-testid="node-connection-saved"]')?.textContent).toContain(
      '连接参数已保存'
    )

    const previewEl = drawer?.querySelector('[data-testid="node-config-preview"]')
    expect(previewEl?.textContent).toContain('ip: 10.0.0.9/32')
    expect(previewEl?.textContent).toContain('ipv6: fd00::9/128')
    expect(previewEl?.textContent).toContain('mtu: 1380')
    expect(previewEl?.textContent).toContain('private-key: UPDATED-WG-PRIVATE-KEY')

    // Switch preview to sing-box JSON
    const sbBtn = drawer?.querySelector('[data-testid="node-preview-target-singbox"]') as HTMLButtonElement | null
    sbBtn?.click()
    await nextTick()
    expect(previewEl?.textContent).toContain('"type": "wireguard"')
    expect(previewEl?.textContent).toContain('"private_key": "UPDATED-WG-PRIVATE-KEY"')

    // 2. Inspect TUIC node and verify PATCH failure preserves uncommitted draft without fake in-memory save
    ;cards[1]!.querySelector<HTMLButtonElement>('[data-testid="node-inspect-btn"]')!.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 30))

    expect(drawer?.textContent).toContain('TUIC v5 连接与 QUIC 传输参数')
    const tuicPassInput = drawer?.querySelector('[data-testid="tuic-password-input"]') as HTMLInputElement | null
    const tuicSniInput = drawer?.querySelector('[data-testid="tuic-sni-input"]') as HTMLInputElement | null
    expect(tuicPassInput?.value).toBe('tuic-password-initial')
    expect(tuicSniInput?.value).toBe('tuic.kr.example.com')

    shouldFailPatch = true
    if (tuicSniInput) {
      tuicSniInput.value = 'mutated-sni.kr.example.com'
      tuicSniInput.dispatchEvent(new Event('input'))
    }
    expect(saveBtn?.isConnected).toBe(false)
    const tuicSaveBtn = drawer!.querySelector<HTMLButtonElement>('[data-testid="node-save-connection-btn"]')!
    expect(tuicSaveBtn.isConnected).toBe(true)
    expect(tuicSaveBtn.disabled).toBe(false)
    tuicSaveBtn.click()
    await vi.waitFor(() => {
      expect(patchSpy).toHaveBeenCalledTimes(2)
      expect(drawer?.querySelector('[data-testid="node-connection-error"]')?.textContent).toContain('invalid_sni')
    })
    expect(patchSpy).toHaveBeenLastCalledWith(
      '/api/v1/nodes/node-tuic-1/connection',
      expect.objectContaining({ sni: 'mutated-sni.kr.example.com' })
    )
    expect(drawer?.querySelector('[data-testid="node-connection-saved"]')).toBeNull()
    expect(tuicSniInput?.value).toBe('mutated-sni.kr.example.com')
    expect(previewEl?.textContent).toContain('tuic.kr.example.com')
    expect(previewEl?.textContent).not.toContain('mutated-sni.kr.example.com')
  })

  it('filters the full inventory before paginating health-filtered nodes', async () => {
    const { default: NodesView } = await import('./NodesView.vue')
    const { createApp, h, nextTick } = await import('vue')

    const inventory: NodeRecord[] = [
      ...Array.from({ length: 150 }, (_, i) => ({
        probe_eligibility: { eligible: true, reason: 'eligible' as const },
        logical_id: `node-healthy-${i}`,
        protocol: 'vmess',
        display_name: `Healthy Node ${i}`,
        active: true,
        health_status: 'healthy' as const,
        latency_ms: 50,
        last_probed_at: new Date().toISOString(),
      })),
      {
        probe_eligibility: { eligible: true, reason: 'eligible' as const },
        logical_id: 'node-unhealthy-150',
        protocol: 'vmess',
        display_name: 'Unhealthy Node 150',
        active: true,
        health_status: 'unhealthy' as const,
        latency_ms: 0,
        last_probed_at: new Date().toISOString(),
      },
    ]

    const nodeRequests: Array<{ page: number; page_size: number; health_status?: string }> = []
    vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
      if (path === '/api/v1/nodes') {
        const params = options?.params || {}
        const page = Number(params.page || 1)
        const pageSize = Number(params.page_size || 100)
        const healthStatus = params.health_status as string | undefined
        nodeRequests.push({ page, page_size: pageSize, health_status: healthStatus })

        // Model the API contract: apply filters to the complete inventory, then paginate.
        const filtered = healthStatus
          ? inventory.filter((node) => node.health_status === healthStatus)
          : inventory
        const start = (page - 1) * pageSize
        return {
          items: filtered.slice(start, start + pageSize),
          total: filtered.length,
          page,
          page_size: pageSize,
        }
      }
      if (path === '/api/v1/probes/pool') {
        return {
          queue_nodes_count: 0,
          probing_count: 0,
          queued_waiting_count: 0,
          untested_count: 0,
          total_count: inventory.length,
          unavailable_count: 1,
          available_count: 150,
          healthy_count: 150,
          degraded_count: 0,
          probing_node_ids: [],
          queued_node_ids: [],
          updated_at: new Date().toISOString(),
        }
      }
      return {}
    })

    const mountEl = document.createElement('div')
    document.body.appendChild(mountEl)
    const app = createApp({
      render() {
        return h(NodesView)
      },
    })
    app.mount(mountEl)
    await nextTick()
    await new Promise((r) => setTimeout(r, 40))

    const initialRequestCount = nodeRequests.length
    expect(nodeRequests[0]).toEqual({ page: 1, page_size: 50, health_status: undefined })
    expect(mountEl.textContent).not.toContain('Unhealthy Node 150')

    const unhealthyPill = Array.from(mountEl.querySelectorAll('button')).find((button) =>
      button.textContent?.includes('异常')
    )
    expect(unhealthyPill).toBeDefined()
    unhealthyPill?.click()

    await nextTick()
    await new Promise((r) => setTimeout(r, 60))

    const filteredRequests = nodeRequests.slice(initialRequestCount)
    expect(filteredRequests).toEqual([{ page: 1, page_size: 50, health_status: 'unhealthy' }])
    expect(mountEl.textContent).toContain('Unhealthy Node 150')
    expect(mountEl.textContent).not.toContain('Healthy Node 0')

    app.unmount()
    mountEl.remove()
  })

  it('handles explicit selection, empty selection, fleet confirmation, and the saved global kind subset', async () => {
    HTMLDialogElement.prototype.showModal = function () { this.setAttribute('open', '') }
    HTMLDialogElement.prototype.close = function () { this.removeAttribute('open'); this.dispatchEvent(new Event('close')) }

    const { default: NodesView } = await import('./NodesView.vue')
    const { createApp, h, nextTick } = await import('vue')

    const postCalls: Array<{ path: string; body: any }> = []
    let getPoolCount = 0

    const nodesPage1: NodeRecord[] = [
      {
        probe_eligibility: { eligible: true, reason: 'eligible' },
        logical_id: 'node-p1-1',
        display_name: 'Node P1-1',
        protocol: 'vmess',
        active: true,
        connection: { server: '1.1.1.1', port: 443 },
        capabilities: {},
        updated_at: new Date().toISOString(),
      },
      {
        probe_eligibility: { eligible: true, reason: 'eligible' },
        logical_id: 'node-p1-2',
        display_name: 'Node P1-2',
        protocol: 'vless',
        active: true,
        connection: { server: '1.1.1.2', port: 443 },
        capabilities: {},
        updated_at: new Date().toISOString(),
      },
    ]

    vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
      if (path === '/api/v1/probes/schedule') {
        return {
          enabled: true,
          kind_intervals_seconds: { baseline: 7200, geo: 86400, streaming: 86400, ai: 86400, speed: 86400, ip_risk: 86400 },
          kinds: ['baseline', 'ai'],
          updated_at: new Date().toISOString(),
        }
      }
      if (path === '/api/v1/nodes') {
        return { items: nodesPage1, total: 2, page: 1, page_size: 10 }
      }
      if (path === '/api/v1/probes/pool') {
        getPoolCount++
        return {
          probing_node_ids: [],
          queued_node_ids: [],
          queue_nodes_count: 0,
          probing_count: 0,
          total_count: 2,
        }
      }
      if (path === '/api/v1/probes/runs') {
        return {
          items: [
            {
              id: 'run-test-1',
              state: 'running',
              kinds: ['baseline'],
              created_at: new Date().toISOString(),
              target_nodes_count: 2,
            },
          ],
          total: 1,
        }
      }
      if (path === '/api/v1/probes/batches') {
        return {
          items: [
            {
              id: 'batch-active-101',
              window_at: '2026-10-19T10:00:00Z',
              state: 'running',
              counts: { total_nodes: 10, dispatched_runs: 5, completed_runs: 2, skipped_nodes: 3 },
            },
          ],
          total: 1,
        }
      }
      return {}
    })

    vi.spyOn(api, 'post').mockImplementation(async (path: string, body?: any) => {
      postCalls.push({ path, body })
      if (path === '/api/v1/probes/runs') {
        return { run_id: 'run-test-1', state: 'queued' }
      }
      return {}
    })

    const mountEl = document.createElement('div')
    document.body.appendChild(mountEl)
    const app = createApp({
      render() {
        return h(NodesView)
      },
    })
    onTestFinished(() => { app.unmount(); mountEl.remove() })
    app.mount(mountEl)
    await nextTick()
    await new Promise((r) => setTimeout(r, 60))

    // 1. Initial empty selection: probe-selected-btn is disabled
    const probeSelectedBtn = mountEl.querySelector('[data-testid="probe-selected-btn"]') as HTMLButtonElement
    expect(probeSelectedBtn).not.toBeNull()
    expect(probeSelectedBtn.disabled).toBe(true)

    // 2. Select first node
    const cb1 = mountEl.querySelector('[data-testid="node-checkbox-node-p1-1"]') as HTMLInputElement
    expect(cb1).not.toBeNull()
    cb1.click()
    await nextTick()

    expect(probeSelectedBtn.disabled).toBe(false)
    const countBadge = mountEl.querySelector('[data-testid="selected-count-badge"]')
    expect(countBadge?.textContent).toContain('1')

    // 3. Manual probes consume the saved subset, independently of automatic scheduling.
    probeSelectedBtn.click()
    const selectedModal = await openNodeConfirmation(mountEl, 'confirm-probe-selected-modal')
    expect(selectedModal.textContent).toContain('AI')
    expect(postCalls).toHaveLength(0)
    selectedModal.querySelector<HTMLButtonElement>('[data-testid="confirm-modal-confirm"]')!.click()
    await vi.waitFor(() => expect(postCalls).toHaveLength(1))

    const runCall = postCalls.find((c) => c.path === '/api/v1/probes/runs')
    expect(runCall).toBeDefined()
    expect(runCall?.body.target).toBe('selected')
    expect(runCall?.body.node_logical_ids).toEqual(['node-p1-1'])
    expect(runCall?.body.kinds).toEqual(['baseline', 'ai'])
    expect(api.get).toHaveBeenCalledWith('/api/v1/probes/schedule')

    // 4. Full fleet probe confirmation modal
    const probeAllBtn = mountEl.querySelector('[data-testid="probe-all-btn"]') as HTMLButtonElement
    expect(probeAllBtn).not.toBeNull()
    await vi.waitFor(() => expect(probeAllBtn.disabled).toBe(false))
    probeAllBtn.click()
    const fleetModal = await openNodeConfirmation(mountEl, 'confirm-probe-all-modal')
    expect(fleetModal.textContent).toContain('AI')

    // Merely opening confirmation must not submit a fleet probe.
    expect(postCalls.filter((c) => c.path === '/api/v1/probes/runs')).toHaveLength(1)
    // Confirm modal should be open
    const modalConfirmBtn = fleetModal.querySelector<HTMLButtonElement>('[data-testid="confirm-modal-confirm"]')!
    expect(modalConfirmBtn).not.toBeNull()
    modalConfirmBtn.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    const probeAllCall = postCalls.filter((c) => c.path === '/api/v1/probes/runs')[1]
    expect(probeAllCall).toBeDefined()
    expect(probeAllCall?.body.target).toBe('all')
    expect(probeAllCall?.body.node_logical_ids).toEqual([])
    expect(probeAllCall?.body.kinds).toEqual(['baseline', 'ai'])

    // 5. Run progress/history entrances and display-only collection requests are gone.
    expect(mountEl.querySelector('[data-testid="node-probe-history-btn"]')).toBeNull()
    expect(document.body.querySelector('[data-testid="node-probe-history-drawer-content"]')).toBeNull()
    expect(document.body.querySelector('[data-testid="probe-work-panel"]')).toBeNull()
    expect(vi.mocked(api.get).mock.calls.some(([path]) => path === '/api/v1/probes/runs' || path === '/api/v1/probes/batches')).toBe(false)

    // 6. Final node UI still renders no connection secrets.
    const bodyText = document.body.textContent || ''
    expect(bodyText).not.toContain('secret_raw_token')
    expect(bodyText).not.toContain('password123')
  })

  it('preserves cross-page and hidden selections, confirms the full batch, and never prunes a removed selected node', async () => {
    HTMLDialogElement.prototype.showModal = function () { this.setAttribute('open', '') }
    HTMLDialogElement.prototype.close = function () { this.removeAttribute('open'); this.dispatchEvent(new Event('close')) }
    const { default: NodesView } = await import('./NodesView.vue')
    const { createApp, h, nextTick } = await import('vue')
    const originalUrl = location.href
    history.replaceState({}, '', '/')
    let removed = false
    const records: NodeRecord[] = ['node-page-a', ...Array.from({ length: 49 }, (_, i) => `ineligible-${i}`), 'node-page-b'].map((id): NodeRecord => ({
      logical_id: id, display_name: id, protocol: 'ss', active: true,
      probe_eligibility: id.startsWith('ineligible-') ? { eligible: false, reason: 'out_of_inventory' } : { eligible: true, reason: 'eligible' }, capabilities: {},
    }))
    vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
      if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [] }
      if (path === '/api/v1/nodes') {
        const page = Number(options?.params?.page ?? 1)
        const size = Number(options?.params?.page_size)
        const matching = options?.params?.search === 'page-b' ? records.slice(-1) : records
        return { items: matching.slice((page - 1) * size, page * size), total: matching.length, page, page_size: size }
      }
      if (path === '/api/v1/probes/schedule') return { enabled: false, kinds: ['baseline'] }
      const found = records.find(node => path === `/api/v1/nodes/${node.logical_id}`)
      if (found) return removed && found.logical_id === 'node-page-a'
        ? { ...found, probe_eligibility: { eligible: false, reason: 'out_of_inventory' } } : found
      return { items: [], total: 0 }
    })
    const post = vi.spyOn(api, 'post').mockResolvedValue({ run_id: 'selection-run', state: 'queued' })
    const mountEl = document.createElement('div')
    document.body.appendChild(mountEl)
    const app = createApp({ render: () => h(NodesView) })
    onTestFinished(() => { app.unmount(); mountEl.remove(); history.replaceState({}, '', originalUrl) })
    app.mount(mountEl)
    await vi.waitFor(() => expect(mountEl.querySelector('[data-testid="nodes-total-badge"]')?.textContent).toContain('第 1–50 项 / 共 51'))
    // Selection belongs to the whole server page, not the virtual rows that a
    // zero-layout JSDOM viewport happens to mount. Only page-a is eligible here.
    mountEl.querySelector<HTMLInputElement>('[data-testid="select-all-visible-checkbox"]')!.click()
    await nextTick()
    expect(mountEl.querySelector('[data-testid="selected-count-badge"]')?.textContent).toContain('已选择 1 个节点')
    mountEl.querySelector<HTMLButtonElement>('[data-testid="node-page-next"]')!.click()
    await vi.waitFor(() => expect(mountEl.querySelector('[data-testid="nodes-total-badge"]')?.textContent).toContain('第 51–51 项 / 共 51'))
    mountEl.querySelector<HTMLInputElement>('[data-testid="select-all-visible-checkbox"]')!.click()
    await nextTick()
    expect(mountEl.querySelector('[data-testid="selected-count-badge"]')?.textContent).toContain('2')
    const search = mountEl.querySelector<HTMLInputElement>('[data-testid="node-search-input"]')!
    search.value = 'page-b'
    search.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()
    search.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
    await vi.waitFor(() => {
      expect(mountEl.querySelector('[data-testid="node-checkbox-node-page-a"]')).toBeNull()
      expect(mountEl.querySelector('[data-testid="node-checkbox-node-page-b"]')).not.toBeNull()
    })
    expect(mountEl.querySelector('[data-testid="selected-count-badge"]')?.textContent).toContain('2')
    const selectedProbe = mountEl.querySelector<HTMLButtonElement>('[data-testid="probe-selected-btn"]')!
    await vi.waitFor(() => expect(selectedProbe.disabled).toBe(false))
    selectedProbe.click()
    const selectionModal = await openNodeConfirmation(mountEl, 'confirm-probe-selected-modal')
    expect(selectionModal.textContent).toContain('全部 2 个节点')
    expect(post).not.toHaveBeenCalled()
    selectionModal.querySelector<HTMLButtonElement>('[data-testid="confirm-modal-confirm"]')!.click()
    await vi.waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    expect(post).toHaveBeenCalledWith('/api/v1/probes/runs', expect.objectContaining({
      node_logical_ids: ['node-page-a', 'node-page-b'], kinds: ['baseline'],
    }), expect.anything())
    removed = true
    const reread = mountEl.querySelector<HTMLButtonElement>('[data-testid="node-reread-selection"]')!
    await vi.waitFor(() => expect(reread.disabled).toBe(false))
    reread.click()
    await nextTick()
    await vi.waitFor(() => expect(api.get).toHaveBeenCalledWith('/api/v1/nodes/node-page-a'))
    await vi.waitFor(() => expect(reread.disabled).toBe(false))
    expect(mountEl.querySelector('[data-testid="selected-count-badge"]')?.textContent).toContain('2')
    await vi.waitFor(() => expect(selectedProbe.disabled).toBe(false))
    selectedProbe.click()
    const blockedModal = await openNodeConfirmation(mountEl, 'confirm-probe-selected-modal')
    expect(blockedModal.textContent).toContain('全部 2 个节点')
    blockedModal.querySelector<HTMLButtonElement>('[data-testid="confirm-modal-confirm"]')!.click()
    await nextTick()
    expect(post).toHaveBeenCalledTimes(1)
    expect(mountEl.querySelector('[data-testid="selected-count-badge"]')?.textContent).toContain('2')
  })

  it('retains explicit selection and restricts polling to visible running state', async () => {
    let getPoolCount = 0

    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/probes/schedule') {
        return { enabled: true, kind_intervals_seconds: { baseline: 86400, geo: 86400, streaming: 86400, ai: 86400, speed: 86400, ip_risk: 86400 }, kinds: ['baseline'] }
      }
      if (path === '/api/v1/nodes') {
        return {
          items: [
            {
              probe_eligibility: { eligible: true, reason: 'eligible' },
              logical_id: 'node-live-1',
              display_name: 'Node Live 1',
              protocol: 'vmess',
              active: true,
              connection: { server: '1.1.1.1', port: 443 },
              capabilities: {},
              updated_at: new Date().toISOString(),
            },
          ],
          total: 1,
          page: 1,
          page_size: 10,
        }
      }
      if (path === '/api/v1/probes/pool') {
        getPoolCount++
        return {
          probing_node_ids: [],
          queued_node_ids: [],
          queue_nodes_count: 0,
          probing_count: 0,
          total_count: 1,
        }
      }
      return {}
    })

    const { default: NodesView } = await import('./NodesView.vue')
    const { createApp, h, nextTick } = await import('vue')

    const mountEl = document.createElement('div')
    document.body.appendChild(mountEl)
    const app = createApp({
      render() {
        return h(NodesView)
      },
    })
    app.mount(mountEl)
    await nextTick()
    await new Promise((r) => setTimeout(r, 60))

    // Check live node
    const cb = mountEl.querySelector('[data-testid="node-checkbox-node-live-1"]') as HTMLInputElement
    expect(cb).not.toBeNull()
    cb.click()
    await nextTick()

    const countBadge = mountEl.querySelector('[data-testid="selected-count-badge"]')
    expect(countBadge?.textContent).toContain('1')

    // Simulate hidden document
    Object.defineProperty(document, 'visibilityState', { value: 'hidden', writable: true })
    const prevPoolCount = getPoolCount

    // Advance timer: should not poll pool because document is hidden and no active tasks
    await new Promise((r) => setTimeout(r, 50))
    expect(getPoolCount).toBe(prevPoolCount)

    // Restore visibilityState
    Object.defineProperty(document, 'visibilityState', { value: 'visible', writable: true })

    app.unmount()
    mountEl.remove()
  })

  it('renders responsive desktop compact row and mobile card layout with accessible columns and operable controls', async () => {
    const { createApp, h, nextTick } = await import('vue')
    const { default: NodesView } = await import('./NodesView.vue')

    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/nodes') {
        return {
          items: [
            {
              probe_eligibility: { eligible: true, reason: 'eligible' },
              logical_id: 'node-layout-1',
              display_name: 'Tokyo Fast 01',
              protocol: 'vmess',
              active: true,
              connection: { server: 'tokyo.example.com', port: 443 },
              capabilities: {},
              updated_at: new Date().toISOString(),
            },
          ],
          total: 1,
        }
      }
      if (path === '/api/v1/probes/schedule') return { enabled: true, kind_intervals_seconds: { baseline: 86400, geo: 86400, streaming: 86400, ai: 86400, speed: 86400, ip_risk: 86400 }, kinds: ['baseline'] }
      if (path === '/api/v1/probes/pool') return { probing_node_ids: [], queued_node_ids: [], queue_nodes_count: 0, probing_count: 0, total_count: 1 }
      if (path === '/api/v1/probes/runs') return { items: [], total: 0 }
      if (path === '/api/v1/probes/batches') return { items: [], total: 0 }
      return {}
    })

    const mountEl = document.createElement('div')
    document.body.appendChild(mountEl)
    const app = createApp({
      render() {
        return h(NodesView)
      },
    })
    app.mount(mountEl)
    await nextTick()
    await new Promise((r) => setTimeout(r, 60))

    // 1. Desktop table header is rendered with accessible column descriptions
    const headerEl = mountEl.querySelector('[data-testid="node-ledger-header"]')
    expect(headerEl).not.toBeNull()
    expect(headerEl?.textContent).toContain('节点信息')
    expect(headerEl?.textContent).toContain('检测与详情')
    expect(headerEl?.textContent).toContain('健康与延迟')
    expect(headerEl?.textContent).toContain('带宽采样')
    expect(headerEl?.textContent).toContain('出口风险')

    // 2. One consistent row stacks on narrow screens and aligns with the desktop grid.
    const cardEl = mountEl.querySelector('[data-testid="node-card"]') as HTMLElement
    expect(cardEl).not.toBeNull()
    const innerRow = cardEl.firstElementChild as HTMLElement
    expect(innerRow.classList.contains('grid')).toBe(true)
    expect(innerRow.classList.contains('node-columns')).toBe(true)
    expect(headerEl?.classList.contains('node-columns')).toBe(true)
    expect(cardEl.classList.contains('min-w-0')).toBe(true)

    // 3. Checkbox, probe button, and inspect button are accessible and operable
    const cb = cardEl.querySelector('[data-testid="node-checkbox-node-layout-1"]') as HTMLInputElement
    expect(cb).not.toBeNull()
    expect(cb.checked).toBe(false)
    expect(cb.getAttribute('aria-label')).toContain('Tokyo Fast 01')
    cb.click()
    await nextTick()
    expect(cb.checked).toBe(true)
    expect(cardEl.classList.contains('is-selected')).toBe(true)

    const probeBtn = cardEl.querySelector('[data-testid="node-card-probe-btn"]') as HTMLButtonElement
    expect(probeBtn).not.toBeNull()
    expect(probeBtn.disabled).toBe(false)

    const inspectBtn = cardEl.querySelector('[data-testid="node-inspect-btn"]') as HTMLButtonElement
    expect(inspectBtn).not.toBeNull()
    expect(inspectBtn.getAttribute('aria-label')).toBeTruthy()

    app.unmount()
    mountEl.remove()
  })

  it('retains canonical health and risk without showing active operation progress, while preventing duplicate probes', async () => {
    const { createApp, h, nextTick } = await import('vue')
    const { default: NodesView } = await import('./NodesView.vue')

    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/nodes') {
        return {
          items: [
            {
              probe_eligibility: { eligible: true, reason: 'eligible' },
              logical_id: 'node-probing-live',
              display_name: 'Tokyo Live Probing',
              protocol: 'ss',
              active: true,
              health_status: 'healthy',
              probe_state: 'probing',
              connection: { server: 'tokyo.example.com', port: 8388 },
              capabilities: {
                baseline: { verdict: 'available', latency_ms: 45 },
                ip_risk: { verdict: 'available', risk_score: '10' },
              },
              updated_at: new Date().toISOString(),
            },
          ],
          total: 1,
        }
      }
      if (path === '/api/v1/probes/schedule') return { enabled: true, kind_intervals_seconds: { baseline: 86400, geo: 86400, streaming: 86400, ai: 86400, speed: 86400, ip_risk: 86400 }, kinds: ['baseline'] }
      if (path === '/api/v1/probes/pool') return {
        probing_node_ids: ['node-probing-live'],
        queued_node_ids: [],
        queue_nodes_count: 1,
        probing_count: 1,
        total_count: 1,
      }
      if (path === '/api/v1/probes/runs') return { items: [], total: 0 }
      if (path === '/api/v1/probes/batches') return { items: [], total: 0 }
      return {}
    })

    const mountEl = document.createElement('div')
    document.body.appendChild(mountEl)
    const app = createApp({
      render() {
        return h(NodesView)
      },
    })
    app.mount(mountEl)
    await nextTick()
    await new Promise((r) => setTimeout(r, 60))

    // Internal occupancy prevents duplicates; the row presents only final findings.
    const probeBadge = mountEl.querySelector('[data-testid="node-probe-state-badge"]')
    expect(probeBadge).toBeNull()
    expect(mountEl.querySelector<HTMLButtonElement>('[data-testid="node-card-probe-btn"]')?.disabled).toBe(true)

    const healthBadge = mountEl.querySelector('[data-testid="node-health-badge"]')
    expect(healthBadge).not.toBeNull()
    expect(healthBadge?.textContent).toContain('健康: 正常')

    // Risk badge is rendered independently
    const riskBadge = mountEl.querySelector('[data-testid="node-risk-badge"]')
    expect(riskBadge).not.toBeNull()
    expect(riskBadge?.textContent).toContain('低风险')

    app.unmount()
    mountEl.remove()
  })

  it('restores URL search, risk, speed, protocol, health and node filters and resets them together', async () => {
    const { createApp, h, nextTick } = await import('vue')
    const { createRouter, createMemoryHistory, RouterView } = await import('vue-router')
    const { default: NodesView } = await import('./NodesView.vue')

    const mockNodes: NodeRecord[] = [
      {
        probe_eligibility: { eligible: true, reason: 'eligible' },
        logical_id: 'node-hy2-1',
        display_name: 'Tokyo Hy2 Safe',
        protocol: 'hysteria2',
        active: true,
        health_status: 'healthy',
        capabilities: { baseline: { verdict: 'available', latency_ms: 35 } },
      },
    ]

    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/nodes') {
        return { items: mockNodes, total: 1, page: 1, page_size: 100 }
      }
      if (path === '/api/v1/probes/pool') {
        return { probing_node_ids: [], queued_node_ids: [], total_count: 1 }
      }
      if (path === '/api/v1/nodes/node-hy2-1') {
        return { node: mockNodes[0], sources: [] }
      }
      if (path === '/api/v1/nodes/node-hy2-1/source-history') {
        return { attribution_status: 'unknown', current_sources: [], history: [] }
      }
      return {}
    })

    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: '/nodes', component: NodesView }],
    })

    const post = vi.spyOn(api, 'post').mockRejectedValue(new Error('Filtering must not start a probe'))
    await router.push('/nodes?q=Tokyo&protocol=hysteria2&health=healthy&ip_risk_band=low&ip_risk_score_max=0&speed_min_kib_s=12.5&node=node-hy2-1')
    await router.isReady()

    const mountEl = document.createElement('div')
    document.body.appendChild(mountEl)
    const app = createApp({ render: () => h(RouterView) })
    try {
      app.use(router)
      app.mount(mountEl)
      await nextTick()
      await new Promise((r) => setTimeout(r, 60))

      // Search input should have 'Tokyo'
      const searchInput = mountEl.querySelector('[data-testid="node-search-input"]') as HTMLInputElement
      expect(searchInput).not.toBeNull()
      expect(searchInput.value).toBe('Tokyo')

      // Protocol filter pill for hysteria2 should be present
      const protoGroup = mountEl.querySelector('[data-testid="node-protocol-filter"]')
      expect(protoGroup?.textContent?.toUpperCase()).toContain('HYSTERIA2')

      // Health filter select should be 'healthy'
      const healthSelect = mountEl.querySelector('[data-testid="node-health-filter"]') as HTMLSelectElement
      expect(healthSelect.value).toBe('healthy')

      // Deep link drawer should be open for node-hy2-1
      const drawer = document.body.querySelector('[data-testid="node-detail-drawer"]')
      expect(drawer).not.toBeNull()
      const panel = drawer!.closest('[data-drawer-panel]')!
      const title = document.getElementById(panel.getAttribute('aria-labelledby')!)
      expect(title?.textContent).toContain('Tokyo Hy2 Safe')
      expect(drawer!.querySelector<HTMLInputElement>('[data-testid="node-display-name-input"]')?.value).toBe('Tokyo Hy2 Safe')
      expect(router.currentRoute.value.query.node).toBe('node-hy2-1')

      const riskBand = mountEl.querySelector('[data-testid="node-risk-band-filter"]') as HTMLSelectElement
      const riskScore = mountEl.querySelector('[data-testid="node-risk-score-max"]') as HTMLInputElement
      expect(riskBand.value).toBe('low')
      expect(riskScore.value).toBe('0')
      ;(mountEl.querySelector('[data-testid="node-advanced-filters-toggle"]') as HTMLButtonElement).click()
      await nextTick()
      expect(mountEl.querySelector<HTMLElement>('[data-testid="node-filter-details"]')!.style.display).not.toBe('none')
      const speed = mountEl.querySelector<HTMLInputElement>('[data-testid="node-speed-min"]')!
      const listCalls = () => vi.mocked(api.get).mock.calls.filter(([path]) => path === '/api/v1/nodes')
      expect(speed.value).toBe('12.5')
      expect(listCalls()[0]?.[1]?.params).toMatchObject({ speed_min_kib_s: '12.5', ip_risk_score_max: '0', page: 1 })

      await router.push({ query: { ...router.currentRoute.value.query, speed_min_kib_s: '75' } })
      await nextTick()
      expect(speed.value).toBe('75')
      await vi.waitFor(() => expect(listCalls().at(-1)?.[1]?.params).toMatchObject({ speed_min_kib_s: '75', page: 1 }))
      speed.value = '0'
      speed.dispatchEvent(new Event('change', { bubbles: true }))
      await vi.waitFor(() => expect(router.currentRoute.value.query.speed_min_kib_s).toBe('0'))
      await vi.waitFor(() => expect(listCalls().at(-1)?.[1]?.params).toMatchObject({ speed_min_kib_s: '0', page: 1 }))

      riskBand.value = 'high'
      riskBand.dispatchEvent(new Event('change', { bubbles: true }))
      await nextTick()
      await new Promise((r) => setTimeout(r, 30))
      expect(router.currentRoute.value.query.ip_risk_band).toBe('high')
      expect(router.currentRoute.value.query.ip_risk_score_max).toBe('0')

      ;(mountEl.querySelector('[data-testid="node-reset-filters"]') as HTMLButtonElement).click()
      await nextTick()
      await new Promise((r) => setTimeout(r, 30))
      expect(riskBand.value).toBe('all')
      expect(riskScore.value).toBe('')
      expect(searchInput.value).toBe('')
      expect(router.currentRoute.value.query.ip_risk_band).toBeUndefined()
      expect(router.currentRoute.value.query.ip_risk_score_max).toBeUndefined()
      expect(speed.value).toBe('')
      expect(router.currentRoute.value.query.speed_min_kib_s).toBeUndefined()
      expect(listCalls().at(-1)?.[1]?.params).not.toHaveProperty('speed_min_kib_s')
      expect(post).not.toHaveBeenCalled()

      // Safe fallback when invalid protocol, health and risk are pushed.
      await router.push('/nodes?protocol=bogus_protocol&health=invalid_health&ip_risk_band=critical&ip_risk_score_max=101')
      await nextTick()
      await new Promise((r) => setTimeout(r, 30))

      expect(healthSelect.value).toBe('all')
      expect(riskBand.value).toBe('all')
      expect(riskScore.value).toBe('')
    } finally {
      app.unmount()
      mountEl.remove()
    }
  })

  it('retains hidden selections across filters, displays visible vs total counts, allows clearing invisible selections, and confirms exact scope before probing', async () => {
    HTMLDialogElement.prototype.showModal = function () { this.setAttribute('open', '') }
    HTMLDialogElement.prototype.close = function () { this.removeAttribute('open'); this.dispatchEvent(new Event('close')) }

    const { createApp, h, nextTick } = await import('vue')
    const { default: NodesView } = await import('./NodesView.vue')

    const postCalls: Array<{ path: string; body: any }> = []
    const nodeRequests: Array<Record<string, any>> = []

    const mockNodes: NodeRecord[] = [
      {
        probe_eligibility: { eligible: true, reason: 'eligible' },
        logical_id: 'node-healthy-item',
        display_name: 'Tokyo Healthy Node',
        protocol: 'vmess',
        active: true,
        health_status: 'healthy',
        capabilities: { baseline: { verdict: 'available', latency_ms: 45 } },
      },
      {
        probe_eligibility: { eligible: true, reason: 'eligible' },
        logical_id: 'node-unhealthy-item',
        display_name: 'Seoul Unhealthy Node',
        protocol: 'vless',
        active: true,
        health_status: 'unhealthy',
        capabilities: { baseline: { verdict: 'error' } },
      },
    ]

    vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
      if (path === '/api/v1/nodes') {
        const params = options?.params || {}
        nodeRequests.push(params)
        const filteredNodes = params.health_status
          ? mockNodes.filter((node) => node.health_status === params.health_status)
          : mockNodes
        return { items: filteredNodes, total: filteredNodes.length, page: 1, page_size: 100 }
      }
      if (path === '/api/v1/probes/pool') {
        return { probing_node_ids: [], queued_node_ids: [], total_count: 2 }
      }
      if (path === '/api/v1/probes/schedule') return { enabled: false, kinds: ['baseline'] }
      return {}
    })

    vi.spyOn(api, 'post').mockImplementation(async (path: string, body?: any) => {
      postCalls.push({ path, body })
      return { run_id: 'run-selected-1', state: 'queued' }
    })

    const mountEl = document.createElement('div')
    document.body.appendChild(mountEl)
    const app = createApp({
      render() {
        return h(NodesView)
      },
    })
    try {
      app.mount(mountEl)
      await nextTick()
      await new Promise((r) => setTimeout(r, 60))

      // 1. Select the unhealthy node
      const unhealthyCb = mountEl.querySelector('[data-testid="node-checkbox-node-unhealthy-item"]') as HTMLInputElement
      expect(unhealthyCb).not.toBeNull()
      unhealthyCb.click()
      await nextTick()

      const selectedBadge = mountEl.querySelector('[data-testid="selected-count-badge"]')
      expect(selectedBadge?.textContent).toContain('1')

      // 2. Switch health filter to "healthy" (so unhealthy node is hidden from current view)
      const healthSelect = mountEl.querySelector('[data-testid="node-health-filter"]') as HTMLSelectElement
      healthSelect.value = 'healthy'
      healthSelect.dispatchEvent(new Event('change'))
      await vi.waitFor(() => {
        expect(nodeRequests.some((params) => params.health_status === 'healthy')).toBe(true)
      })
      await new Promise((r) => setTimeout(r, 20))

      // The badge reports total selection and the count outside this page.
      // The confirmation below independently checks that zero are on this page.
      expect(selectedBadge?.textContent).toContain('已选择 1 个节点')
      expect(selectedBadge?.textContent).toContain('本页之外: 1')

      // 4. Clear invisible selection button appears
      const clearInvisibleBtn = mountEl.querySelector('[data-testid="clear-invisible-selection-btn"]') as HTMLButtonElement
      expect(clearInvisibleBtn).not.toBeNull()
      expect(clearInvisibleBtn.textContent).toContain('清除页外所选')

      // 5. Clicking probe selected triggers scope confirmation modal because of hidden selections
      const probeSelectedBtn = mountEl.querySelector('[data-testid="probe-selected-btn"]') as HTMLButtonElement
      await vi.waitFor(() => expect(probeSelectedBtn.disabled).toBe(false))
      probeSelectedBtn.click()
      const confirmScopeModal = await openNodeConfirmation(mountEl, 'confirm-probe-selected-modal')
      expect(confirmScopeModal).not.toBeNull()
      expect(confirmScopeModal?.textContent).toContain('当前已选 1 个节点')
      expect(confirmScopeModal?.textContent).toContain('本页 0 项')

      // Confirming executes probe for node-unhealthy-item
      const modalConfirmBtn = confirmScopeModal?.querySelector('[data-testid="confirm-modal-confirm"]') as HTMLButtonElement
      modalConfirmBtn?.click()
      await nextTick()
      await new Promise((r) => setTimeout(r, 20))

      const runCall = postCalls.find((c) => c.path === '/api/v1/probes/runs')
      expect(runCall).toBeDefined()
      expect(runCall?.body.node_logical_ids).toEqual(['node-unhealthy-item'])

      // 6. Test clear invisible selections
      clearInvisibleBtn.click()
      await nextTick()
      expect(selectedBadge?.textContent).toContain('0')
      expect(mountEl.querySelector('[data-testid="clear-invisible-selection-btn"]')).toBeNull()
    } finally {
      app.unmount()
      mountEl.remove()
    }
  })

  it('distinguishes loaded count vs full total, renders placeholder instead of 0 on initial loading, and preserves existing items on refresh failure', async () => {
    const { createApp, h, nextTick } = await import('vue')
    const { default: NodesView } = await import('./NodesView.vue')

    let shouldFailNodes = false
    let resolveFirst: any = null
    let hasWaitedFirst = false
    const firstGate = new Promise((r) => { resolveFirst = r })

    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/nodes') {
        if (!hasWaitedFirst) {
          hasWaitedFirst = true
          await firstGate
        }
        if (shouldFailNodes) {
          throw new Error('500 Internal Server Error: Database timeout')
        }
        return {
          items: [
            { probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'node-persist-1', display_name: 'Tokyo Preserved 1', protocol: 'ss', active: true, health_status: 'healthy' },
            { probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'node-persist-2', display_name: 'Tokyo Preserved 2', protocol: 'ss', active: true, health_status: 'healthy' },
          ],
          total: 50,
          page: 1,
          page_size: 2,
        }
      }
      if (path === '/api/v1/probes/pool') {
        return { probing_node_ids: [], queued_node_ids: [], total_count: 50 }
      }
      return {}
    })

    const mountEl = document.createElement('div')
    document.body.appendChild(mountEl)
    const app = createApp({
      render() {
        return h(NodesView)
      },
    })

    try {
      app.mount(mountEl)
      await nextTick()

      // Pending inventory is not a successful zero count.
      const totalBadge = mountEl.querySelector('[data-testid="nodes-total-badge"]')
      expect(totalBadge?.textContent).toContain('正在读取节点')

      // Now resolve initial request
      resolveFirst()
      await nextTick()
      await new Promise((r) => setTimeout(r, 40))

      // The total comes from the server; the range covers this page only.
      expect(totalBadge?.textContent).toContain('第 1–2 项 / 共 50')

      // Now trigger refresh with failure
      shouldFailNodes = true
      const refreshBtn = mountEl.querySelector('button[title="刷新"]') as HTMLButtonElement
      refreshBtn?.click()
      await nextTick()
      await new Promise((r) => setTimeout(r, 40))

      // Verification: Error is shown, but existing 2 items ARE PRESERVED!
      expect(mountEl.textContent).toContain('Database timeout')
      const cards = mountEl.querySelectorAll('[data-testid="node-card"]')
      expect(cards.length).toBe(2)
      expect(mountEl.textContent).toContain('Tokyo Preserved 1')
      expect(mountEl.textContent).toContain('Tokyo Preserved 2')
    } finally {
      app.unmount()
      mountEl.remove()
    }
  })

  it('discards out-of-order responses from different queries to prevent stale write-backs', async () => {
    const { useNodes } = await import('./useNodes')

    let resolveReq1: any
    let resolveReq2: any

    const req1Promise = new Promise((r) => { resolveReq1 = r })
    const req2Promise = new Promise((r) => { resolveReq2 = r })
    let signalFirst!: () => void
    let signalSecond!: () => void
    const firstStarted = new Promise<void>(resolve => { signalFirst = resolve })
    const secondStarted = new Promise<void>(resolve => { signalSecond = resolve })

    let callCount = 0
    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/nodes') {
        callCount++
        if (callCount === 1) {
          signalFirst()
          await req1Promise
          return {
            items: [{ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'node-slow-1', display_name: 'Slow Response Node', protocol: 'ss', active: true }],
            total: 1,
            page: 1,
            page_size: 10,
          }
        }
        if (callCount === 2) {
          signalSecond()
          await req2Promise
          return {
            items: [{ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'node-fast-2', display_name: 'Fast Response Node', protocol: 'ss', active: true }],
            total: 1,
            page: 1,
            page_size: 10,
          }
        }
      }
      if (path === '/api/v1/probes/pool') {
        return { probing_node_ids: [], queued_node_ids: [], total_count: 1 }
      }
      return {}
    })

    const hook = useNodes()

    // Trigger request 1
    const p1 = hook.load()
    await firstStarted
    // A different query supersedes the pending read; identical loads coalesce.
    hook.searchQuery.value = 'fast'
    const p2 = hook.load()
    await secondStarted
    expect(callCount).toBe(2)

    // Resolve request 2 first (fast response)
    resolveReq2()
    await p2
    expect(hook.items.value[0]?.logicalId).toBe('node-fast-2')

    // Now resolve request 1 later (stale out-of-order response)
    resolveReq1()
    await p1

    // State MUST remain fast response 2, slow response 1 must be discarded!
    expect(hook.items.value[0]?.logicalId).toBe('node-fast-2')
  })

  it('shares one in-flight node GET for identical loads and rereads after completion', async () => {
    const { useNodes } = await import('./useNodes')
    let release!: () => void
    const response = new Promise<void>(resolve => { release = resolve })
    let signalStarted!: () => void
    const started = new Promise<void>(resolve => { signalStarted = resolve })
    const get = vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/nodes') {
        signalStarted()
        await response
        return {
          items: [{ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'shared-node', display_name: 'Shared', protocol: 'ss', active: true }],
          total: 1, page: 1, page_size: 100,
        }
      }
      return { probing_node_ids: [], queued_node_ids: [] }
    })
    const hook = useNodes()
    const first = hook.load()
    const second = hook.load()
    expect(second).toBe(first)
    await started
    expect(get.mock.calls.filter(([path]) => path === '/api/v1/nodes')).toHaveLength(1)
    release()
    await Promise.all([first, second])
    expect(hook.items.value[0]?.logicalId).toBe('shared-node')
    expect(hook.loading.value).toBe(false)
    await hook.load()
    expect(get.mock.calls.filter(([path]) => path === '/api/v1/nodes')).toHaveLength(2)
  })

  it('displays actual geo region from capabilities without fake country guessing and expands platform details on toggle', async () => {
    const { createApp, h, nextTick } = await import('vue')
    const { default: NodesView } = await import('./NodesView.vue')

    const mockNodes: NodeRecord[] = [
      {
        probe_eligibility: { eligible: true, reason: 'eligible' },
        logical_id: 'node-geo-jp',
        display_name: 'JP Linode 101',
        protocol: 'vmess',
        active: true,
        health_status: 'healthy',
        capabilities: {
          baseline: { verdict: 'available', latency_ms: 38 },
          geo: { verdict: 'available', region: 'JP' },
          streaming: {
            verdict: 'available',
            platforms: {
              netflix: { verdict: 'available', region: 'JP' },
              youtube: { verdict: 'available' },
            },
          },
          ai: {
            verdict: 'available',
            platforms: {
              openai: { verdict: 'available' },
            },
          },
          speed: {
            verdict: 'available',
            throughput: 12500000,
          },
        },
      },
    ]

    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/nodes') {
        return { items: mockNodes, total: 1, page: 1, page_size: 10 }
      }
      if (path === '/api/v1/probes/pool') {
        return { probing_node_ids: [], queued_node_ids: [], total_count: 1 }
      }
      return {}
    })

    const mountEl = document.createElement('div')
    document.body.appendChild(mountEl)
    const app = createApp({
      render() {
        return h(NodesView)
      },
    })
    try {
      app.mount(mountEl)
      await nextTick()
      await new Promise((r) => setTimeout(r, 60))

      // 1. Geo region badge is rendered with actual region 'JP'
      const geoBadge = mountEl.querySelector('[data-testid="node-geo-badge"]')
      expect(geoBadge).not.toBeNull()
      expect(geoBadge?.textContent?.trim()).toBe('JP')

      // 2. Latency badge is prominently displayed
      const latencyBadge = mountEl.querySelector('[data-testid="node-latency-badge"]')
      expect(latencyBadge).not.toBeNull()
      expect(latencyBadge?.textContent).toContain('38 ms')

      // 3. Platform details accordion is initially collapsed
      expect(mountEl.querySelector('[data-testid="node-platform-details-expanded"]')).toBeNull()

      // 4. Toggle platform details
      const toggleBtn = mountEl.querySelector('[data-testid="node-platform-details-toggle"]') as HTMLButtonElement
      expect(toggleBtn).not.toBeNull()
      expect(toggleBtn.textContent).toContain('能力与端点')
      expect(toggleBtn.getAttribute('aria-expanded')).toBe('false')
      // Saved speed remains in the secondary summary even when details are collapsed.
      expect(mountEl.querySelector('[data-testid="node-secondary-status"]')?.textContent).toContain('MB/s')
      toggleBtn.click()
      await nextTick()
      expect(toggleBtn.getAttribute('aria-expanded')).toBe('true')

      // 5. Expanded accordion displays endpoint, streaming and AI evidence without duplicating speed
      const expandedEl = mountEl.querySelector('[data-testid="node-platform-details-expanded"]')
      expect(expandedEl).not.toBeNull()
      expect(expandedEl?.textContent).toContain('NETFLIX')
      // Legacy OpenAI `available` observations are retained as endpoint history,
      // not represented as verified service capability.
      expect(expandedEl?.textContent).toContain('旧版探测结果，需重新检测')
      expect(expandedEl?.textContent).not.toContain('MB/s')
      expect(mountEl.querySelector('[data-testid="node-secondary-status"]')?.textContent).toContain('MB/s')
      expect(expandedEl?.querySelector('[data-testid="node-target-compatibility"]')).not.toBeNull()

      // 6. getNodeGeoRegion unit checks: does NOT guess country from name
      expect(getNodeGeoRegion({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'node-name-kr', display_name: '🇰🇷 Seoul Korea 01', protocol: 'ss', active: true })).toBeNull()
      expect(getNodeGeoRegion({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'node-geo-us', display_name: 'US Server', protocol: 'ss', active: true, capabilities: { geo: { verdict: 'available', region: 'US' } } })).toBe('US')
    } finally {
      app.unmount()
      mountEl.remove()
    }
  })
})
