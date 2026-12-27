import { t } from '@/locale'

type Scalar = string | number | boolean
export type Query = Record<string, Scalar | readonly Scalar[] | null | undefined>
export interface RequestOptions {
  method?: string
  body?: unknown
  params?: Query
  signal?: AbortSignal
  headers?: HeadersInit
  responseType?: 'json' | 'text' | 'blob'
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    readonly requestId?: string,
    readonly details?: unknown,
  ) {
    super(message)
    this.name = 'ApiError'
  }
}

export function errorText(error: unknown): string {
  const fallback = t('请求未完成，请重试。', 'Request failed. Try again.')
  if (!(error instanceof ApiError)) return fallback
  const byStatus: Record<number, string> = {
    0: t('无法连接服务，请检查网络。', 'Cannot reach the service. Check your connection.'),
    400: t('请求无效，请检查输入。', 'Invalid request. Check your inputs.'),
    401: t('会话已失效，请重新登录。', 'Session expired. Sign in again.'),
    403: error.code === 'csrf_validation_failed'
      ? t('会话校验失败，请重新登录。', 'Session verification failed. Sign in again.')
      : t('无权执行此操作。', 'You do not have permission for this action.'),
    404: t('找不到此资源，请刷新列表。', 'Resource not found. Refresh the list.'),
    409: t('操作冲突，请核对最新状态。', 'Conflict. Check the latest state.'),
    413: t('内容过大，请缩小后重试。', 'Content too large. Reduce its size and retry.'),
    422: t('内容未通过校验，请检查输入。', 'Validation failed. Check your inputs.'),
    429: t('请求过于频繁，请稍后重试。', 'Too many requests. Try again later.'),
    503: t('服务暂不可用，请稍后重试。', 'Service unavailable. Try again later.'),
  }
  const message = error.code === 'invalid_response'
    ? t('服务返回的数据格式异常。', 'Unexpected response format.')
    : byStatus[error.status] ?? fallback
  const id = error.requestId
  return id && /^[\w.-]{1,72}$/.test(id) ? `${message} ${t('请求编号', 'Request ID')}: ${id}` : message
}

const csrfKey = 'csp.session.csrf'
function storedCsrf() {
  try { return window.sessionStorage.getItem(csrfKey) ?? '' } catch { return '' }
}
let csrf = storedCsrf()
let bearer = ''
let epoch = 0
let lock: (() => void) | undefined
export function onExpired(callback: () => void) { lock = callback }
export function invalidateRequests() { epoch++ }
export function credentials(csrfToken = '', token = '') {
  invalidateRequests()
  csrf = csrfToken
  bearer = token
  try {
    if (csrf) window.sessionStorage.setItem(csrfKey, csrf)
    else window.sessionStorage.removeItem(csrfKey)
  } catch { /* a browser with blocked storage can still use the in-memory session */ }
}

function target(path: string, params?: Query) {
  // Never send a session to a provided host or follow a redirect with a token.
  if (!path.startsWith('/') || /[\\#\r\n\t]/.test(path) || path.startsWith('//')) {
    throw new ApiError(400, 'invalid_path', 'Invalid request path')
  }
  const url = new URL(path, 'https://csp.invalid')
  if (url.pathname.startsWith('//')) throw new ApiError(400, 'invalid_path', 'Invalid request path')
  for (const [name, value] of Object.entries(params ?? {})) {
    if (value == null) continue
    const values = Array.isArray(value) ? value : [value]
    for (const item of new Set(values.filter(v => v != null).map(String))) {
      url.searchParams.append(name, item)
    }
  }
  return url.pathname + url.search
}

async function request<T = unknown>(path: string, options: RequestOptions = {}): Promise<T> {
  const url = target(path, options.params)
  const version = epoch
  const method = (options.method ?? 'GET').toUpperCase()
  const headers = new Headers(options.headers)
  if (!headers.has('Accept')) headers.set('Accept', options.responseType === 'text' ? 'text/plain' : options.responseType === 'blob' ? '*/*' : 'application/json')
  if (!headers.has('X-Request-ID')) headers.set('X-Request-ID', `ui-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`)
  if (bearer && !headers.has('Authorization')) headers.set('Authorization', `Bearer ${bearer}`)
  if (csrf && !['GET', 'HEAD', 'OPTIONS'].includes(method)) headers.set('X-CSRF-Token', csrf)
  let body: BodyInit | undefined
  if (options.body instanceof FormData || options.body instanceof Blob) body = options.body
  else if (options.body !== undefined) {
    if (!headers.has('Content-Type')) headers.set('Content-Type', 'application/json')
    body = JSON.stringify(options.body)
  }
  try {
    const response = await fetch(url, {
      method, headers, body, signal: options.signal, cache: 'no-store',
      mode: 'same-origin', redirect: 'error', credentials: 'same-origin',
    })
    const id = response.headers.get('X-Request-ID') ?? headers.get('X-Request-ID') ?? undefined
    if (!response.ok) {
      const payload = await response.json().catch(() => null)
      const reason = payload?.error ?? payload
      const code = typeof reason?.code === 'string' ? reason.code : 'http_error'
      const status = response.status
      if (version === epoch && !url.startsWith('/api/v1/auth/') &&
          (status === 401 || (status === 403 && code === 'csrf_validation_failed'))) lock?.()
      throw new ApiError(status, code, `HTTP ${status}`, payload?.request_id ?? reason?.request_id ?? id,
        reason?.details ?? payload?.details ?? payload)
    }
    if (response.status === 204 || method === 'HEAD') return undefined as T
    if (options.responseType === 'blob') return await response.blob() as T
    if (options.responseType === 'text') return await response.text() as T
    const payload = await response.json().catch(() => {
      if (options.signal?.aborted) throw options.signal.reason
      throw new ApiError(response.status, 'invalid_response', 'Invalid JSON response', id)
    })
    return payload && typeof payload === 'object' && 'data' in payload ? payload.data : payload
  } catch (error) {
    if (error instanceof ApiError || options.signal?.aborted || (error instanceof Error && error.name === 'AbortError')) throw error
    throw new ApiError(0, 'network_error', 'Network error')
  }
}

function mutation(method: string) {
  return <T = unknown>(path: string, body?: unknown, options?: RequestOptions) =>
    request<T>(path, { ...options, method, body })
}
export const api = {
  request,
  get: <T = unknown>(path: string, options?: RequestOptions) => request<T>(path, { ...options, method: 'GET' }),
  delete: <T = unknown>(path: string, options?: RequestOptions) => request<T>(path, { ...options, method: 'DELETE' }),
  post: mutation('POST'),
  put: mutation('PUT'),
  patch: mutation('PATCH'),
}
