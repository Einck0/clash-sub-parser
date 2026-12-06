import { computed, readonly, ref } from 'vue'
import { ApiError, createApi, type Credentials } from '../../shared/api/transport'
import { classifyMutationFailure } from '../../shared/api/mutationOutcome'
import { readStorage, writeStorage } from '../../shared/api/storage'

import type { AuthStatus, SessionState, SessionFailure, SecurityChange, SecuritySettings, SecurityResult } from '../../shared/services'
interface LoginResult extends AuthStatus { csrf_token?: string }
const TOKEN = 'csp.admin.token'
const CSRF = 'csp.admin.csrf'
const LOCKED = 'csp.admin.signedOut'

export function createSession(fetcher?: typeof fetch) {
  const state = ref<SessionState>('checking')
  const status = ref<AuthStatus | null>(null)
  const failure = ref<SessionFailure>(null)
  const pending = ref(false)
  const epoch = ref(0)
  const knownToken = ref(readStorage('sessionStorage', TOKEN))
  let bearer = knownToken.value
  let csrf = readStorage('sessionStorage', CSRF)
  let signedOut = readStorage('sessionStorage', LOCKED) === '1'
  const setSignedOut = (value: boolean) => { signedOut = value; writeStorage('sessionStorage', LOCKED, value ? '1' : null) }
  let operation: AbortController | undefined
  const cleanups = new Set<() => void>()
  const credentials = (): Credentials => ({ epoch: epoch.value, bearer, csrf })
  const clearPrivateState = () => { for (const cleanup of cleanups) cleanup() }
  const replaceCredentials = (token: string | null, nonce: string | null) => {
    bearer = token; csrf = nonce; knownToken.value = token
    writeStorage('sessionStorage', TOKEN, token)
    writeStorage('sessionStorage', CSRF, nonce)
  }
  function begin(clear = true) {
    operation?.abort()
    operation = new AbortController()
    epoch.value++
    if (clear) clearPrivateState()
    failure.value = null
    return { id: epoch.value, signal: operation.signal }
  }
  const api = createApi({ fetcher, credentials, onUnauthorized: (requestEpoch) => {
    if (requestEpoch !== epoch.value) return
    begin()
    replaceCredentials(null, null)
    state.value = 'signedOut'
    status.value = null
    failure.value = 'invalid'
    pending.value = false
  } })
  function validStatus(value: AuthStatus): boolean {
    return !!value && ['open', 'protected'].includes(value.mode) && typeof value.authenticated === 'boolean' && typeof value.subject === 'string'
  }
  async function probe() {
    const current = begin()
    state.value = 'checking'
    pending.value = false
    try {
      const result = await api.get<AuthStatus>('/api/v1/auth/status', { signal: current.signal })
      if (current.id !== epoch.value) return
      if (!validStatus(result)) throw new ApiError(200, 'invalid_response')
      status.value = result
      if (result.mode === 'open') {
        replaceCredentials(null, null)
        setSignedOut(false)
        state.value = 'ready'
      } else if (signedOut) {
        replaceCredentials(null, null)
        state.value = 'signedOut'
      } else if (result.authenticated) {
        state.value = 'ready'
      } else {
        replaceCredentials(null, null)
        state.value = 'signedOut'
      }
    } catch {
      if (current.id !== epoch.value) return
      state.value = 'error'
      failure.value = 'unavailable'
    }
  }
  async function login(token: string): Promise<boolean> {
    if (!token.trim()) { failure.value = 'empty'; return false }
    const current = begin()
    pending.value = true
    // Login itself is public; do not send an obsolete bearer token.
    replaceCredentials(null, null)
    try {
      const result = await api.post<LoginResult>('/api/v1/auth/login', { token: token.trim() }, { signal: current.signal })
      if (current.id !== epoch.value) return false
      if (!validStatus(result) || !result.authenticated || (result.csrf_token !== undefined && typeof result.csrf_token !== 'string')) {
        failure.value = 'invalid'; state.value = 'signedOut'; return false
      }
      // Advance again: any anonymous requests started during login cannot populate this session.
      epoch.value++
      clearPrivateState()
      replaceCredentials(result.mode === 'open' ? null : token.trim(), result.csrf_token ?? null)
      setSignedOut(false)
      status.value = result
      state.value = 'ready'
      return true
    } catch (error) {
      if (current.id !== epoch.value) return false
      failure.value = error instanceof ApiError && error.status === 401 ? 'invalid' : 'unavailable'
      state.value = 'signedOut'
      return false
    } finally {
      // A late operation cannot reset another operation's pending flag.
      if (operation?.signal === current.signal) pending.value = false
    }
  }
  async function logout() {
    const current = begin()
    // Capture old credentials in the dispatch before synchronously clearing local state.
    const request = api.post<{ message: string } | null>('/api/v1/auth/logout', undefined, { signal: current.signal })
    replaceCredentials(null, null)
    setSignedOut(true)
    state.value = 'signedOut'
    status.value = null
    pending.value = true
    try {
      const result = await request
      if (result?.message !== 'Logged out successfully') throw new ApiError(200, 'invalid_response')
    } catch {
      if (current.id === epoch.value) failure.value = 'logoutUnconfirmed'
    } finally {
      if (current.id === epoch.value) pending.value = false
    }
  }
  function validSettings(value: unknown): value is SecuritySettings {
    if (!value || typeof value !== 'object') return false
    const v = value as SecuritySettings
    return typeof v.token_configured === 'boolean' && typeof v.admin_auth_enabled === 'boolean' && typeof v.export_auth_enabled === 'boolean'
      && v.admin_mode === (v.admin_auth_enabled && v.token_configured ? 'protected' : 'open')
      && v.export_mode === (v.export_auth_enabled ? 'protected' : 'open')
  }
  async function updateSecurity(change: SecurityChange): Promise<SecurityResult> {
    if (pending.value || state.value !== 'ready') return { outcome: 'rejected' }
    // Fence requests immediately; retain drafts until the server accepts the change.
    const requested = { ...change, ...(change.token ? { token: change.token.trim() } : {}) }
    const previousToken = bearer
    const previousCSRF = csrf
    const current = begin(false)
    pending.value = true
    let accepted = false
    try {
      await api.put('/api/v1/settings/auth', requested, { signal: current.signal })
      if (current.id !== epoch.value) return { outcome: 'unconfirmed' }
      accepted = true
      // Quarantine any private request dispatched while the write was in flight.
      epoch.value++; current.id = epoch.value; clearPrivateState()
      const nextToken = requested.clear_token ? null : requested.token || previousToken
      replaceCredentials(nextToken, requested.clear_token || requested.token ? null : previousCSRF)
      const settings = await api.get<unknown>('/api/v1/settings/auth', { signal: current.signal })
      if (!validSettings(settings) || settings.admin_auth_enabled !== requested.admin_auth_enabled || settings.export_auth_enabled !== requested.export_auth_enabled || (requested.clear_token && settings.token_configured) || (requested.token && !settings.token_configured)) throw new ApiError(200, 'invalid_response')
      const verified = await api.get<AuthStatus>('/api/v1/auth/status', { signal: current.signal })
      if (!validStatus(verified) || verified.mode !== settings.admin_mode || (verified.mode === 'protected' && !verified.authenticated)) throw new ApiError(200, 'invalid_response')
      if (current.id !== epoch.value) return { outcome: 'unconfirmed' }
      if (verified.mode === 'open') replaceCredentials(null, null)
      status.value = verified; state.value = 'ready'; setSignedOut(false)
      return { outcome: 'confirmed', settings }
    } catch (error) {
      if (current.id !== epoch.value) {
        if (accepted && (state.value as SessionState) === 'signedOut' && failure.value === 'invalid') { failure.value = 'securityUnconfirmed'; setSignedOut(true) }
        return { outcome: 'unconfirmed' }
      }
      if (accepted || classifyMutationFailure(error) === 'unknown') {
        // Never retry a possibly committed token rotation. Re-authenticate to reconcile.
        begin(); replaceCredentials(null, null); setSignedOut(true); state.value = 'signedOut'; status.value = null; failure.value = 'securityUnconfirmed'
        return { outcome: 'unconfirmed' }
      }
      return { outcome: 'rejected' }
    } finally {
      if (operation?.signal === current.signal) pending.value = false
      else if (state.value === 'signedOut') pending.value = false
    }
  }
  function registerCleanup(cleanup: () => void) { cleanups.add(cleanup); return () => cleanups.delete(cleanup) }
  function dispose() { operation?.abort(); epoch.value++; clearPrivateState(); cleanups.clear(); bearer = null; csrf = null; knownToken.value = null }
  return {
    api, state: readonly(state), status: readonly(status), failure: readonly(failure), pending: readonly(pending),
    epoch: readonly(epoch), knownToken: readonly(knownToken), canRead: computed(() => state.value === 'ready' && !pending.value), probe, login, logout, updateSecurity, registerCleanup, dispose,
  }
}
export type Session = ReturnType<typeof createSession>
