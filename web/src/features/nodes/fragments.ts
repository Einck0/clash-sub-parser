import type { InventoryNode } from './inventoryModel'

/** Narrow saved-node projection, not a compiler. Unsupported transports are withheld rather than approximated. */
export function savedFragment(node: InventoryNode, target: 'mihomo' | 'singbox'): string | null {
  if (node.target_compatibility?.[target]?.status !== 'compatible') return null
  const c = node.credentials ?? {}
  const protocol = node.protocol === 'shadowsocks' ? 'ss' : node.protocol
  if (!['ss','vmess','vless','trojan','hysteria2','tuic','wireguard'].includes(protocol)) return null
  const transport = c.transport ?? {}
  const supportedKeys = target === 'mihomo' ? ['tls','sni','servername','serverName','peer','alpn','network'] : ['tls','sni','alpn','network']
  // WS/gRPC/Reality/obfuscation/fingerprints/insecure aliases need the real compiler.
  if (Object.entries(transport).some(([key,value]) => value.trim() && !supportedKeys.includes(key))) return null
  if (transport.network?.trim() && transport.network.trim().toLowerCase() !== 'tcp') return null
  if (c.disable_sni && protocol !== 'tuic') return null
  const truthy = (value?: string) => ['true','1','yes','on'].includes(value?.trim().toLowerCase() ?? '')
  const tls = ['trojan','hysteria2','tuic'].includes(protocol) || (['vmess','vless'].includes(protocol) && truthy(transport.tls))
  // Match target-specific precedence: Mihomo consults credential SNI before the later aliases;
  // sing-box uses transport.sni before credential SNI and does not interpret those aliases.
  const sni = target === 'mihomo'
    ? transport.sni?.trim() || c.sni?.trim() || transport.servername?.trim() || transport.serverName?.trim() || transport.peer?.trim()
    : transport.sni || c.sni || undefined
  // Only Mihomo normalizes credential ALPN; sing-box keeps that stored list unchanged.
  const storedALPN = target === 'mihomo' ? c.alpn?.map(value => value.trim()).filter(Boolean) ?? [] : c.alpn ?? []
  const transportALPN = (transport.alpn ?? '').split(',').map(value => value.trim()).filter(Boolean)
  const alpn = target === 'mihomo' ? storedALPN.length ? storedALPN : transportALPN : transportALPN.length ? transportALPN : storedALPN
  const effectiveALPN = alpn.length ? alpn : undefined
  if (target === 'singbox') {
    if (protocol === 'wireguard') return JSON.stringify({ endpoints: [{ type: 'wireguard', tag: node.display_name, address: c.local_address, private_key: c.private_key, mtu: c.mtu || 1420, peers: [{ address: node.server, port: node.port, public_key: c.public_key, pre_shared_key: c.pre_shared_key || c.preshared_key, allowed_ips: c.local_address?.some(value => value.includes(':')) ? ['0.0.0.0/0','::/0'] : ['0.0.0.0/0'], reserved: c.reserved }] }] }, null, 2)
    const auth = protocol === 'ss' ? { method: c.method, password: c.password }
      : protocol === 'vmess' ? { uuid: c.uuid, security: c.method || 'auto', alter_id: c.alter_id }
      : protocol === 'vless' ? { uuid: c.uuid }
      : protocol === 'tuic' ? { uuid: c.uuid, password: c.password, congestion_control: c.congestion_control, udp_relay_mode: c.udp_relay_mode }
      : { password: c.password }
    // An omitted server_name uses the unchanged server hostname, not a guessed TLS identity.
    return JSON.stringify({ outbounds: [{ type: protocol === 'ss' ? 'shadowsocks' : protocol, tag: node.display_name, server: node.server, server_port: node.port, ...auth, ...(tls ? { tls: { enabled: true, server_name: sni, alpn: effectiveALPN, ...(protocol === 'tuic' ? { disable_sni: c.disable_sni } : {}) } } : {}) }] }, null, 2)
  }
  if (protocol === 'wireguard') return JSON.stringify({ proxies: [{ name: node.display_name, type: protocol, server: node.server, port: node.port, ip: c.local_address?.find(value => !value.includes(':'))?.split('/')[0], ipv6: c.local_address?.find(value => value.includes(':'))?.split('/')[0], 'private-key': c.private_key, 'public-key': c.public_key, 'pre-shared-key': c.pre_shared_key || c.preshared_key, mtu: c.mtu, dns: c.dns, 'remote-dns-resolve': !!c.dns?.length, reserved: c.reserved, udp: true }] }, null, 2)
  const auth = protocol === 'ss' ? { cipher: c.method, password: c.password }
    : protocol === 'vmess' ? { uuid: c.uuid, cipher: c.method || 'auto', alterId: c.alter_id }
    : protocol === 'vless' ? { uuid: c.uuid }
    : protocol === 'tuic' ? { uuid: c.uuid, password: c.password, 'congestion-controller': c.congestion_control, 'udp-relay-mode': c.udp_relay_mode, 'disable-sni': c.disable_sni }
    : { password: c.password }
  const security = ['vmess','vless'].includes(protocol) ? { tls, servername: sni, alpn: effectiveALPN }
    : ['trojan','hysteria2','tuic'].includes(protocol) ? { sni, alpn: effectiveALPN } : {}
  return JSON.stringify({ proxies: [{ name: node.display_name, type: protocol, server: node.server, port: node.port, ...auth, ...security }] }, null, 2)
}
