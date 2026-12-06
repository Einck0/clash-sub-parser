import { computed, ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import { createApi } from '../../shared/api/transport'
import type { Session, SecurityResult, SecuritySettings } from '../../shared/services'
import { createSecurityDesk } from './security'
const settings: SecuritySettings = { admin_auth_enabled: true, export_auth_enabled: true, token_configured: true, admin_mode: 'protected', export_mode: 'protected' }
const response = (data: unknown) => new Response(JSON.stringify({ data }))
function harness() {
  const fetcher = vi.fn<typeof fetch>(), updateSecurity = vi.fn<(change: unknown) => Promise<SecurityResult>>()
  const session = { knownToken: ref<string | null>(null), canRead: computed(() => true), updateSecurity } as unknown as Session
  const api = createApi({ fetcher, credentials: () => ({ epoch: 1, bearer: null, csrf: null }), onUnauthorized: vi.fn() })
  return { fetcher, updateSecurity, session, m: createSecurityDesk(api, session) }
}
describe('security settings through shared session authority', () => {
  it('shows server configuration but never fabricates a local token for cookie-only sessions', async () => {
    const { fetcher, session, m } = harness(); fetcher.mockResolvedValueOnce(response(settings)); await m.load()
    expect(m.saved.value?.token_configured).toBe(true); expect(session.knownToken.value).toBeNull(); expect(m.replacement.value).toBe('')
  })
  it('sends independent switches and optional token only to the session owner and retains rejected draft', async () => {
    const { fetcher, updateSecurity, m } = harness(); fetcher.mockResolvedValueOnce(response(settings)); await m.load(); m.exports.value = false; m.replacement.value = 'synthetic-replacement'
    await m.save('switches'); expect(updateSecurity).not.toHaveBeenCalled(); expect(m.error.value).toBe('tokenPending')
    updateSecurity.mockResolvedValueOnce({ outcome: 'rejected' }); await m.save('token')
    expect(updateSecurity).toHaveBeenCalledWith({ admin_auth_enabled: true, export_auth_enabled: false, token: 'synthetic-replacement' }); expect(m.replacement.value).toBe('synthetic-replacement'); expect(m.dirty.value).toBe(true)
    updateSecurity.mockResolvedValueOnce({ outcome: 'confirmed', settings: { ...settings, export_auth_enabled: false, export_mode: 'open' } }); await m.save('token')
    expect(m.replacement.value).toBe(''); expect(m.saved.value?.export_mode).toBe('open'); expect(m.notice.value).toBe('saved'); expect(fetcher).toHaveBeenCalledTimes(1)
  })
  it('clears all private input on session cleanup and accepts only a verified post-rotation result', async () => {
    const { fetcher, updateSecurity, m } = harness(); fetcher.mockResolvedValueOnce(response(settings)); await m.load(); m.replacement.value = 'synthetic-replacement'; m.reveal.value = true
    updateSecurity.mockImplementationOnce(async () => { m.clear(); return { outcome: 'confirmed', settings: { ...settings, admin_mode: 'open', token_configured: false } } })
    await m.save('clear'); expect(updateSecurity).toHaveBeenCalledWith({ admin_auth_enabled: true, export_auth_enabled: true, clear_token: true }); expect(m.replacement.value).toBe(''); expect(m.reveal.value).toBe(false); expect(m.saved.value?.token_configured).toBe(false)
  })
  it('does not call an unauthenticated protected response a successful connection', async () => {
    const { fetcher, m } = harness(); fetcher.mockResolvedValueOnce(response({ mode: 'protected', authenticated: false, subject: '' })); await m.testConnection(); expect(m.connection.value).toBe('failed')
    fetcher.mockResolvedValueOnce(response({ mode: 'protected', authenticated: true, subject: 'synthetic' })); await m.testConnection(); expect(m.connection.value).toBe('confirmed')
  })
})
