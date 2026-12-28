import { api, ApiError } from '@/api/client'
import { t } from '@/locale'

export const targets = [
  { value: 'mihomo', label: 'Mihomo', protocols: 'SS, VMess, VLESS, Trojan, Hysteria2, WireGuard, TUIC, HTTP, SOCKS5, AnyTLS' },
  { value: 'singbox', label: 'sing-box', protocols: 'SS, VMess, VLESS, Trojan, Hysteria2, WireGuard, TUIC' },
  { value: 'surge', label: 'Surge', protocols: 'SS, VMess, Trojan, Hysteria2, TUIC, WireGuard' },
  { value: 'qx', label: 'Quantumult X', protocols: 'SS, VMess, Trojan' },
]
export function targetName(value: string) { return targets.find(x => x.value === value)?.label ?? value }
export function stateName(state: string) {
  if (state === 'active') return t('已激活', 'Active')
  return state === 'revoked' ? t('已撤销', 'Revoked') : t('未知', 'Unknown')
}
export interface Diagnostic { code: string; node_id?: string; severity?: string; target?: string }
export interface Manifest {
  node_count: number; excluded_count: number; configuration_revision?: string; rules_digest?: string
  excluded?: { node_id: string; display_name?: string; code: string; reason: string }[]
}
export interface Preview {
  target: string; snapshot_digest: string; content_digest: string
  content: string; content_type: string; filename: string; manifest: Manifest; diagnostics?: Diagnostic[]
  filter_counts?: { raw_total: number; admitted_total: number; global_filtered_total: number; group_filtered_total: number }
}
export interface Link {
  id: string; target: string; label: string; is_default: boolean; state: 'active' | 'revoked'
  created_at: string; updated_at: string; revoked_at?: string
}
interface Preflight { target: string; allowed: boolean; diagnostics?: Diagnostic[] }
export interface Check extends Preflight { id: string; node_count: number; as_of: string; content_digest?: string }
export const links = '/api/v1/subscription-links'
export function validLinkId(value: string) { return typeof value === 'string' && /^[a-zA-Z0-9_-]{1,128}$/.test(value) }
export function invalidResponse() { return new ApiError(200, 'invalid_response', 'Invalid response') }

export async function prepare(target: string, prune: boolean, signal: AbortSignal) {
  const payload = { target, ...(prune && target === 'mihomo' ? { prune_unavailable_optional_groups: true } : {}) }
  const check = await api.post<Preflight>('/api/v1/publications/preflight', payload, { signal })
  signal.throwIfAborted()
  if (check?.target !== target || typeof check.allowed !== 'boolean') throw invalidResponse()
  if (!check.allowed) throw new ApiError(409, 'publication_preflight_rejected', 'Preflight rejected', undefined, check)
  const result = await api.post<Preview>('/api/v1/publications/preview', payload, { signal })
  signal.throwIfAborted()
  if (result?.target !== target || !result.content_digest || !result.snapshot_digest || !result.manifest ||
      typeof result.content !== 'string' || !result.content) throw invalidResponse()
  return result
}

export function revoke(id: string, signal: AbortSignal) {
  if (!validLinkId(id)) throw invalidResponse()
  return api.post(`${links}/${id}/revoke`, undefined, { signal })
}

// URLs containing tokens go only to the clipboard on explicit request. Do not
// navigate, persist them, or render them as links (which browsers may prefetch).
export function clientURL(base: string, path: string) {
  const url = new URL(base || window.location.origin)
  if (!/^https?:\/\//i.test(base || window.location.origin) || /[\\?#\s]/.test(base) || !['https:', 'http:'].includes(url.protocol) || url.username || url.password || url.search || url.hash) throw invalidResponse()
  return url.href.replace(/\/+$/, '') + path
}

export async function copyClient(base: string, path: string) {
  const value = clientURL(base, path)
  const origin = new URL(value).origin
  if (origin !== window.location.origin && !window.confirm(t(`仅向可信服务器提供凭据。确认复制指向 ${origin} 的链接？`, `Only send credentials to a trusted host. Copy link to ${origin}?`))) return false
  try { await navigator.clipboard.writeText(value) }
  catch { throw new ApiError(0, 'clipboard_unavailable', 'Clipboard unavailable') }
  return true
}
