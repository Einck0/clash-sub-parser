import { ApiError } from '../../shared/api/transport'

export const targets = [
  { id: 'mihomo', label: 'Mihomo', path: '/clash', filename: 'mihomo.yaml' },
  { id: 'singbox', label: 'sing-box', path: '/singbox', filename: 'sing-box.json' },
  { id: 'surge', label: 'Surge', path: '/surge', filename: 'surge.conf' },
  { id: 'qx', label: 'Quantumult X', path: '/qx', filename: 'quantumult-x.conf' },
] as const
export type Target = typeof targets[number]['id']
export type ExportMode = 'open' | 'protected'
export interface Diagnostic { code: string; severity?: string; excluded_count?: number }
export interface Preview {
  snapshot_id: string; target: Target; snapshot_digest: string; content_digest: string
  content: string; content_type: string; filename: string
  manifest: { node_count: number; excluded_count: number; excluded: { node_id: string; code: string; display_name: string }[] }
  diagnostics: Diagnostic[]
}
export interface Publication { id: string; target: Target; state: 'draft' | 'active' | 'revoked'; snapshot_digest: string; content_digest: string; created_at: string; revoked_at?: string }
export function object(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new ApiError(200, 'invalid_response')
  return value as Record<string, unknown>
}
function string(value: unknown): string {
  if (typeof value !== 'string') throw new ApiError(200, 'invalid_response')
  return value
}
function nonempty(value: unknown): string { const text = string(value); if (!text) throw new ApiError(200, 'invalid_response'); return text }
function count(value: unknown): number {
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < 0) throw new ApiError(200, 'invalid_response')
  return value
}
export function readMode(value: unknown): ExportMode {
  const mode = object(value).export_mode
  if (mode !== 'open' && mode !== 'protected') throw new ApiError(200, 'invalid_response')
  return mode
}
export function readBase(value: unknown): string { return validateBase(string(object(value).public_base_url), true) }
export function validateBase(base: string, allowEmpty = false): string {
  if (!base.trim() && allowEmpty) return ''
  const parsed = new URL(base)
  if (!['http:', 'https:'].includes(parsed.protocol) || parsed.username || parsed.password || parsed.search || parsed.hash || /[\\\s]/.test(base)) throw new Error('Invalid public base URL')
  return (parsed.origin + parsed.pathname).replace(/\/+$/, '')
}
export function directURL(target: Target, base: string, mode: ExportMode, secret: string, origin: string): string {
  const root = validateBase(base || origin)
  if (mode === 'protected' && !secret.trim()) return ''
  return root + targets.find(item => item.id === target)!.path + (mode === 'protected' ? `?token=${encodeURIComponent(secret.trim())}` : '')
}
export function readPreview(value: unknown, expected: Target): Preview {
  const data = object(value)
  if (data.target !== expected) throw new ApiError(200, 'invalid_response')
  const manifest = object(data.manifest)
  if (manifest.excluded != null && !Array.isArray(manifest.excluded)) throw new ApiError(200, 'invalid_response')
  const diagnostics = Array.isArray(data.diagnostics) ? data.diagnostics.map(value => {
    const d = object(value)
    return { code: typeof d.code === 'string' && /^[a-z_]{1,80}$/.test(d.code) ? d.code : 'unknown',
      severity: ['error', 'warning', 'info'].includes(String(d.severity)) ? String(d.severity) : undefined,
      excluded_count: typeof d.excluded_count === 'number' ? count(d.excluded_count) : undefined }
  }) : []
  return {
    snapshot_id: nonempty(data.snapshot_id), target: expected, snapshot_digest: nonempty(data.snapshot_digest), content_digest: nonempty(data.content_digest),
    content: string(data.content), content_type: string(data.content_type), filename: string(data.filename),
    manifest: { node_count: count(manifest.node_count), excluded_count: count(manifest.excluded_count), excluded: ((manifest.excluded ?? []) as unknown[]).map(value => {
      const node = object(value)
      return { node_id: nonempty(node.node_id), code: typeof node.code === 'string' && /^[a-z_]{1,80}$/.test(node.code) ? node.code : 'unknown', display_name: typeof node.display_name === 'string' ? node.display_name : '' }
    }) }, diagnostics,
  }
}
export function readPublication(value: unknown, expected: Target): Publication {
  const data = object(value)
  const pub = object(data.publication)
  if (pub.target !== expected || !['draft', 'active', 'revoked'].includes(String(pub.state))) throw new ApiError(200, 'invalid_response')
  return { id: nonempty(pub.id), target: expected, state: pub.state as Publication['state'], snapshot_digest: nonempty(pub.snapshot_digest ?? data.snapshot_digest), content_digest: nonempty(pub.content_digest ?? data.content_digest), created_at: string(pub.created_at), revoked_at: typeof pub.revoked_at === 'string' ? pub.revoked_at : undefined }
}
/** Never accept an arbitrary returned URL or inherit administrator headers. */
export function publicationPath(value: unknown, id: string): string {
  const path = string(object(value).export_url)
  const parsed = new URL(path, 'https://csp.invalid')
  if (!path.startsWith('/') || path.startsWith('//') || /[\\#]/.test(path) || parsed.origin !== 'https://csp.invalid' || parsed.pathname !== `/publish/v1/${encodeURIComponent(id)}` || [...parsed.searchParams.keys()].some(key => key !== 'token') || parsed.searchParams.getAll('token').length !== 1 || !parsed.searchParams.get('token') || parsed.searchParams.get('token') === 'active') throw new ApiError(200, 'invalid_response')
  return parsed.pathname + parsed.search
}
export function downloadText(content: string | Blob, filename: string, type = 'text/plain') {
  const url = URL.createObjectURL(typeof content === 'string' ? new Blob([content], { type }) : content)
  const link = document.createElement('a')
  link.href = url; link.download = filename.replace(/[^\w.\-]/g, '_'); document.body.append(link)
  try { link.click() } finally { link.remove(); setTimeout(() => URL.revokeObjectURL(url), 0) }
}
