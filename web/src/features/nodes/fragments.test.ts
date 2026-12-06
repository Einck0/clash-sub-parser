import { describe, expect, it } from 'vitest'
import { savedFragment } from './fragments'
import { nodeRecord } from './inventoryModel'
const node = (protocol: string,credentials: Record<string,unknown>) => nodeRecord({ logical_id: 'fixture',display_name: 'Synthetic node',protocol,active: true,server: 'fixture.invalid',port: 443,credentials,target_compatibility: { mihomo: { status: 'compatible' },singbox: { status: 'compatible' } } })
describe('faithful bounded saved connection fragments', () => {
  for (const protocol of ['vmess','vless']) {
    it(`does not invent TLS for plaintext ${protocol}, even when SNI is stored`, () => {
      const plain = node(protocol,{ uuid: 'synthetic-uuid',sni: 'unused.invalid',transport: { tls: 'false',network: 'tcp' } })
      expect(JSON.parse(savedFragment(plain,'singbox')!).outbounds[0]).not.toHaveProperty('tls')
      expect(JSON.parse(savedFragment(plain,'mihomo')!).proxies[0].tls).toBe(false)
    })
    it(`projects transport-backed ${protocol} TLS/SNI with target field names`, () => {
      const secure = node(protocol,{ uuid: 'synthetic-uuid',sni: 'credential.invalid',alpn: ['h2'],transport: { tls: 'true',sni: 'effective.invalid',alpn: 'http/1.1' } })
      expect(JSON.parse(savedFragment(secure,'singbox')!).outbounds[0].tls).toEqual({ enabled: true,server_name: 'effective.invalid',alpn: ['http/1.1'] })
      const mihomo = JSON.parse(savedFragment(secure,'mihomo')!).proxies[0]
      expect(mihomo).toMatchObject({ tls: true,servername: 'effective.invalid',alpn: ['h2'] }); expect(mihomo).not.toHaveProperty('sni')
    })
  }
  it('keeps absent TLS plaintext and uses each target’s effective SNI/ALPN precedence', () => {
    for (const protocol of ['vmess','vless']) {
      const plain = node(protocol,{ uuid: 'synthetic-uuid',sni: 'stored.invalid' })
      expect(JSON.parse(savedFragment(plain,'singbox')!).outbounds[0]).not.toHaveProperty('tls')
      expect(JSON.parse(savedFragment(plain,'mihomo')!).proxies[0]).toMatchObject({ tls: false,servername: 'stored.invalid' })
      const aliases = node(protocol,{ uuid: 'synthetic-uuid',sni: ' credential.invalid ',alpn: [' h2 ',''],transport: { tls: ' YES ',servername: 'alias.invalid' } })
      expect(JSON.parse(savedFragment(aliases,'mihomo')!).proxies[0]).toMatchObject({ tls: true,servername: 'credential.invalid',alpn: ['h2'] })
      expect(savedFragment(aliases,'singbox')).toBeNull()
      const stored = node(protocol,{ uuid: 'synthetic-uuid',sni: ' credential.invalid ',alpn: [' h2 ',''],transport: { tls: ' YES ' } })
      expect(JSON.parse(savedFragment(stored,'singbox')!).outbounds[0].tls).toEqual({ enabled: true,server_name: ' credential.invalid ',alpn: [' h2 ',''] })
      const transport = node(protocol,{ uuid: 'synthetic-uuid',sni: 'credential.invalid',transport: { tls: 'true',sni: ' transport.invalid ',alpn: ' h2, ,http/1.1 ' } })
      expect(JSON.parse(savedFragment(transport,'singbox')!).outbounds[0].tls).toEqual({ enabled: true,server_name: ' transport.invalid ',alpn: ['h2','http/1.1'] })
      expect(JSON.parse(savedFragment(transport,'mihomo')!).proxies[0]).toMatchObject({ tls: true,servername: 'transport.invalid',alpn: ['h2','http/1.1'] })
    }
  })
  it('keeps implicit TLS protocols encrypted even when their stored transport flag is false', () => {
    for (const protocol of ['trojan','hysteria2','tuic']) {
      const record = node(protocol,{ password: 'synthetic',uuid: 'synthetic-uuid',sni: 'tls.invalid',transport: { tls: 'false' } })
      expect(JSON.parse(savedFragment(record,'singbox')!).outbounds[0].tls).toMatchObject({ enabled: true,server_name: 'tls.invalid' })
      expect(JSON.parse(savedFragment(record,'mihomo')!).proxies[0].sni).toBe('tls.invalid')
    }
  })
  it('withholds transports outside the local projection rather than copying incomplete handshakes', () => {
    for (const transport of [{ network: 'ws',path: '/socket' },{ tls: 'true',pbk: 'synthetic-reality-key' },{ tls: 'true',insecure: 'true' }]) {
      const record = node('vless',{ uuid: 'synthetic-uuid',transport })
      expect(savedFragment(record,'singbox')).toBeNull(); expect(savedFragment(record,'mihomo')).toBeNull()
    }
    const aliases = node('vmess',{ uuid: 'synthetic-uuid',transport: { tls: 'true',servername: 'alias.invalid' } })
    expect(JSON.parse(savedFragment(aliases,'mihomo')!).proxies[0].servername).toBe('alias.invalid')
    expect(savedFragment(aliases,'singbox')).toBeNull()
  })
  it('projects Go base64 reserved bytes as numeric target bytes', () => {
    const record = node('wireguard',{ reserved: 'AQID',local_address: ['10.0.0.2/32'],private_key: 'synthetic',public_key: 'synthetic-public' })
    expect(JSON.parse(savedFragment(record,'singbox')!).endpoints[0].peers[0].reserved).toEqual([1,2,3])
    expect(JSON.parse(savedFragment(record,'mihomo')!).proxies[0]).toMatchObject({ reserved: [1,2,3],ip: '10.0.0.2' })
  })
})
