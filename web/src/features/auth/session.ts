import { computed, readonly, ref } from 'vue'
import { ApiError, createApi, type Credentials } from '../../shared/api/transport'
import { readStorage, writeStorage } from '../../shared/api/storage'

import type { AuthStatus, SessionState, SessionFailure } from '../../shared/services'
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
  let bearer = readStorage('sessionStorage', TOKEN)
  let csrf = readStorage('sessionStorage', CSRF)
  let signedOut = readStorage('sessionStorage', LOCKED) === '1'
  const setSignedOut = (value: boolean) => { signedOut = value; writeStorage('sessionStorage', LOCKED, value ? '1' : null) }
  let operation: AbortController | undefined
  const cleanups = new Set<() => void>()
  const credentials = (): Credentials => ({ epoch: epoch.value, bearer, csrf })
  const clearPrivateState = () => { for (const cleanup of cleanups) cleanup() }
  const replaceCredentials = (token: string | null, nonce: string | null) => {
    bearer = token; csrf = nonce
    writeStorage('sessionStorage', TOKEN, token)
    writeStorage('sessionStorage', CSRF, nonce)
  }
  function begin() {
    operation?.abort()
    operation = new AbortController()
    epoch.value++
    clearPrivateState()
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
  function registerCleanup(cleanup: () => void) { cleanups.add(cleanup); return () => cleanups.delete(cleanup) }
  function dispose() { operation?.abort(); epoch.value++; clearPrivateState(); cleanups.clear(); bearer = null; csrf = null }
  return {
    api, state: readonly(state), status: readonly(status), failure: readonly(failure), pending: readonly(pending),
    epoch: readonly(epoch), canRead: computed(() => state.value === 'ready'), probe, login, logout, registerCleanup, dispose,
  }
}
export type Session = ReturnType<typeof createSession>
