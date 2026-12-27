import { reactive } from 'vue'
import { api, ApiError, credentials, invalidateRequests, onExpired } from '@/api/client'

type Mode = 'open' | 'protected'
type Phase = 'checking' | 'locked' | 'ready' | 'failed'
interface Status { mode: Mode; authenticated: boolean; export_mode?: Mode; csrf_token?: string }
interface Session {
  mode: Mode | 'unknown'
  exportMode: Mode | 'unknown'
  authenticated: boolean
  phase: Phase
  busy: boolean
  expired: boolean
  failure: 'invalid' | 'logout' | 'login' | 'cookie' | null
  generation: number
}
export const session = reactive<Session>({
  mode: 'unknown', exportMode: 'unknown', authenticated: false,
  phase: 'checking', expired: false, busy: false, failure: null, generation: 0,
})

// The replaced client persisted administrator credentials and export capabilities.
// Never read or migrate those secrets into the new session.
try { window.localStorage.removeItem('csp_token') } catch { /* storage unavailable */ }
try {
  const storage = window.sessionStorage
  storage.removeItem('csp_csrf_token')
  storage.removeItem('csp_publication_latest')
  for (let i = storage.length - 1; i >= 0; --i) {
    const key = storage.key(i)
    if (key?.startsWith('csp_publication_active_')) storage.removeItem(key)
  }
} catch { /* storage unavailable */ }

let revision = 0
function begin() {
  invalidateRequests()
  session.busy = true
  session.failure = null
  return ++revision
}
function clear() {
  credentials()
  session.authenticated = false
  session.generation++
}
function lock() {
  ++revision
  session.expired ||= session.authenticated
  clear()
  session.phase = 'locked'
  session.busy = false
}
onExpired(lock)

function accept(status: Status) {
  if (!status || !['open', 'protected'].includes(status.mode) || typeof status.authenticated !== 'boolean') {
    throw new Error('Invalid session response')
  }
  session.mode = status.mode
  session.exportMode = status.export_mode ?? 'unknown'
  if (!status.authenticated) return lock()
  if (status.mode === 'open') credentials()
  session.authenticated = true
  session.expired = false
  session.phase = 'ready'
}

function status() {
  return api.get<Status>('/api/v1/auth/status', { signal: AbortSignal.timeout(15000) })
}
export async function refreshSession() {
  const op = begin()
  if (!session.authenticated) session.phase = 'checking'
  try {
    const result = await status()
    if (op === revision) accept(result)
  } catch {
    if (op !== revision) return
    session.expired ||= session.authenticated
    session.authenticated = false
    session.phase = 'failed'
  } finally {
    if (op === revision) session.busy = false
  }
}

export async function login(input: string) {
  const token = input.trim()
  if (!token) { session.failure = 'invalid'; return }
  const op = begin()
  try {
    const result = await api.post<Status>('/api/v1/auth/login', { token }, { signal: AbortSignal.timeout(15000) })
    if (op !== revision) return
    if (!result?.authenticated) throw new ApiError(401, 'unauthorized', 'Login denied')
    if (result.mode === 'protected' && result.csrf_token) {
      credentials(result.csrf_token)
      const checked = await status()
      if (op !== revision) return
      accept(checked)
      if (!session.authenticated) session.failure = 'cookie'
    } else {
      // A service without a session store accepts bearer requests only in this tab.
      credentials('', result.mode === 'protected' ? token : '')
      accept(result)
    }
  } catch (error) {
    if (op !== revision) return
    clear()
    session.phase = 'locked'
    session.failure = error instanceof ApiError && error.status === 401 ? 'invalid' : 'login'
  } finally {
    if (op === revision) session.busy = false
  }
}

export async function logout() {
  const op = begin()
  const request = api.post('/api/v1/auth/logout', undefined, { signal: AbortSignal.timeout(15000) })
  clear()
  session.expired = false
  session.phase = 'locked'
  try { await request } catch {
    if (op === revision) session.failure = 'logout'
  } finally {
    if (op === revision) session.busy = false
  }
}
