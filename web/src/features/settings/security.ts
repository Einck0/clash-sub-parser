import { computed, ref } from 'vue'
import type { Api } from '../../shared/api/transport'
import type { Session, SecuritySettings, SecurityChange, AuthStatus } from '../../shared/services'
export function checkSecurity(value: unknown): SecuritySettings {
  const v = value as SecuritySettings
  if (!v || typeof v.admin_auth_enabled !== 'boolean' || typeof v.export_auth_enabled !== 'boolean' || typeof v.token_configured !== 'boolean' ||
    v.admin_mode !== (v.admin_auth_enabled && v.token_configured ? 'protected' : 'open') || v.export_mode !== (v.export_auth_enabled ? 'protected' : 'open')) throw new Error('invalid_response')
  return { admin_auth_enabled: v.admin_auth_enabled, export_auth_enabled: v.export_auth_enabled, token_configured: v.token_configured, admin_mode: v.admin_mode, export_mode: v.export_mode }
}
export function createSecurityDesk(api: Api, session: Session) {
  const saved = ref<SecuritySettings | null>(null), admin = ref(true), exports = ref(true), replacement = ref(''), reveal = ref(false)
  const busy = ref(false), error = ref(''), notice = ref(''), connection = ref<'idle' | 'confirmed' | 'failed'>('idle')
  let generation = 0, controller = new AbortController()
  const dirty = computed(() => !!saved.value && (admin.value !== saved.value.admin_auth_enabled || exports.value !== saved.value.export_auth_enabled || !!replacement.value))
  function apply(v: SecuritySettings) { saved.value = { ...v }; admin.value = v.admin_auth_enabled; exports.value = v.export_auth_enabled; replacement.value = ''; reveal.value = false }
  async function load() {
    if (busy.value) return
    const g = generation; busy.value = true; error.value = ''; notice.value = ''
    try { const v = checkSecurity(await api.get('/api/v1/settings/auth', { signal: controller.signal })); if (g === generation) apply(v) }
    catch { if (g === generation) error.value = 'failed' } finally { if (g === generation) busy.value = false }
  }
  async function save(kind: 'switches' | 'token' | 'clear') {
    if (!saved.value || busy.value) return
    if (kind === 'token' && !replacement.value.trim()) { error.value = 'tokenRequired'; return }
    if (kind === 'switches' && replacement.value) { error.value = 'tokenPending'; return }
    const change: SecurityChange = { admin_auth_enabled: admin.value, export_auth_enabled: exports.value,
      ...(kind === 'token' ? { token: replacement.value.trim() } : kind === 'clear' ? { clear_token: true } : {}) }
    busy.value = true; error.value = ''; notice.value = ''
    const g = generation
    try {
      const result = await session.updateSecurity(change)
      // Session owner may deliberately advance epoch and clear all private forms.
      // Only its verified new-session result may restore this settings fact, never the secret.
      if (result.outcome === 'confirmed' && result.settings && session.canRead.value) { apply(checkSecurity(result.settings)); notice.value = 'saved' }
      else if (result.outcome === 'unconfirmed') { if (session.canRead.value) error.value = 'securityUnconfirmed' }
      else if (g === generation) error.value = 'securityRejected'
    } catch { if (g === generation) error.value = 'failed' }
    finally { busy.value = false }
  }
  async function testConnection() {
    if (busy.value) return
    const g = generation; busy.value = true; connection.value = 'idle'
    try {
      const v = await api.get<AuthStatus>('/api/v1/auth/status', { signal: controller.signal })
      if (!v || !['open', 'protected'].includes(v.mode) || typeof v.authenticated !== 'boolean' || typeof v.subject !== 'string' || (v.mode === 'protected' && !v.authenticated)) throw new Error('unconfirmed')
      if (g === generation) connection.value = 'confirmed'
    } catch { if (g === generation) connection.value = 'failed' } finally { if (g === generation) busy.value = false }
  }
  function clear() { generation++; controller.abort(); controller = new AbortController(); saved.value = null; admin.value = true; exports.value = true; replacement.value = ''; reveal.value = false; busy.value = false; error.value = ''; notice.value = ''; connection.value = 'idle' }
  return { saved, admin, exports, replacement, reveal, busy, error, notice, connection, dirty, load, save, testConnection, clear }
}
