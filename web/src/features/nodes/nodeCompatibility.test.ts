import { describe, expect, it } from 'vitest'
import { normalizeNode, nodeSupportedTargets, nodeTargetDiagnostics, renderNodePreview } from './nodeView'

describe('target-scoped node compatibility', () => {
  it('uses static protocol support only when backend compatibility is absent', () => {
    const record = { probe_eligibility: { eligible: true, reason: 'eligible' as const }, logical_id: 'old', display_name: 'Legacy API', protocol: 'ss', active: true }
    expect(nodeSupportedTargets(normalizeNode(record))).toEqual(['mihomo', 'singbox', 'surge', 'qx'])
    const withoutTarget = normalizeNode({ ...record, target_compatibility: {} })
    expect(nodeSupportedTargets(withoutTarget)).toEqual([])
    expect(renderNodePreview(withoutTarget, 'mihomo')).toContain('后端未提供该目标兼容状态')
    expect(nodeSupportedTargets(normalizeNode({ ...record, target_compatibility: {
      mihomo: { status: 'incompatible' }, singbox: { status: 'compatible' },
    } }))).toEqual(['singbox'])
  })

  it('shows a stored format error without offering an export preview', () => {
    const node = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'corrupt', display_name: 'Corrupt node', protocol: 'ss', active: true,
      server: '192.0.2.1', port: 8388,
      target_compatibility: {
        mihomo: { status: 'format_error', diagnostics: [{ code: 'format_error', message: 'missing_credential: password' }] },
      },
    })
    expect(nodeSupportedTargets(node)).toEqual([])
    expect(nodeTargetDiagnostics(node)).toEqual(['mihomo: missing_credential: password'])

    const redacted = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'corrupt-redacted',
      display_name: 'Corrupt redacted node',
      protocol: 'ss',
      active: true,
      server: '192.0.2.2',
      port: 8389,
      target_compatibility: {
        mihomo: { status: 'format_error', diagnostics: [{ code: 'format_error', message: 'node_private run_private batch_private 8ef0ce60-c175-4265-8fa1-1a1bc5658bf0 sha256:abcdef0123456789abcdef0123456789' }] },
      },
    })
    const diagnostic = nodeTargetDiagnostics(redacted)[0]
    expect(diagnostic).toContain('标识已省略')
    expect(diagnostic).not.toContain('node_private')
    expect(diagnostic).not.toContain('run_private')
    expect(diagnostic).not.toContain('batch_private')
    expect(diagnostic).not.toContain('8ef0ce60-c175-4265-8fa1-1a1bc5658bf0')
    expect(diagnostic).not.toContain('sha256:abcdef0123456789abcdef0123456789')
    expect(renderNodePreview(node, 'mihomo')).toContain('不参与 mihomo 导出')
    expect(renderNodePreview(node, 'mihomo')).not.toContain('proxies:')
  })

  it('keeps a saved node visible but replaces incompatible target preview with its reason', () => {
    const node = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'legacy', display_name: 'Legacy SS', protocol: 'ss', active: true,
      server: '192.0.2.1', port: 8388,
      credentials: { method: 'aes-128-gcm', password: 'test' },
      target_compatibility: {
        mihomo: { status: 'incompatible', diagnostics: [{ target: 'mihomo', code: 'unsupported_target_capability', message: 'unsupported transport skip_cert_verify' }] },
        singbox: { status: 'compatible' },
      },
    })
    expect(node.active).toBe(true)
    expect(nodeSupportedTargets(node)).toEqual(['singbox'])
    expect(nodeTargetDiagnostics(node)).toEqual(['mihomo: unsupported transport skip_cert_verify'])
    expect(renderNodePreview(node, 'mihomo')).toContain('不参与 mihomo 导出')
    expect(renderNodePreview(node, 'mihomo')).not.toContain('proxies:')
    expect(renderNodePreview(node, 'singbox')).toContain('"outbounds"')
  })
})
