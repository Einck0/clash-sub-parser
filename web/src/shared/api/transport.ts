export interface ErrorDetails {
  diagnostics?: { code: string; severity?: string; target?: string; excluded_count?: number }[]
  fields?: string[]
}

/** Only machine-readable, bounded diagnostics cross the error boundary; never response messages/values. */
function safeDetails(payload: unknown): ErrorDetails | undefined {
  if (!record(payload)) return undefined
  const source = record(payload.details) ? payload.details : payload
  const details: ErrorDetails = {}
  if (Array.isArray(source.diagnostics)) {
    details.diagnostics = source.diagnostics.slice(0, 200).flatMap(item => {
      if (!record(item) || typeof item.code !== 'string' || !/^[a-z_]{1,80}$/.test(item.code)) return []
      return [{ code: item.code,
        ...(typeof item.severity === 'string' && ['error', 'warning', 'info'].includes(item.severity) ? { severity: item.severity } : {}),
        ...(typeof item.target === 'string' && ['mihomo', 'singbox', 'surge', 'qx'].includes(item.target) ? { target: item.target } : {}),
        ...(typeof item.excluded_count === 'number' && Number.isSafeInteger(item.excluded_count) && item.excluded_count >= 0 ? { excluded_count: item.excluded_count } : {}),
      }]
    })
  }
  return Object.keys(details).length ? details : undefined
}

export class ApiError extends Error {
  constructor(readonly status: number, readonly code: string, readonly requestId?: string, readonly details?: ErrorDetails) {
    // Never render a server body: it may contain subscription URLs or credentials.
    super(`Request failed (${status}, ${code})`)
    this.name = 'ApiError'
  }
}

export class StaleSessionError extends Error {
  constructor() { super('Session changed'); this.name = 'StaleSessionError' }
}

export interface Credentials { epoch: number; bearer: string | null; csrf: string | null }
export interface RequestOptions {
  /** DELETE commands such as batch removal may require a JSON body. Other methods use their body argument. */
  body?: unknown
  signal?: AbortSignal
  headers?: Partial<Record<'If-Match' | 'Idempotency-Key', string>>
  responseType?: 'json' | 'text'
  params?: Record<string, string | number | boolean | null | undefined>
}
export interface TransportOptions {
  fetcher?: typeof fetch
  credentials: () => Credentials
  onUnauthorized: (epoch: number) => void
}

function record(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
}

function adminPath(path: string): string {
  if (!path.startsWith('/') || path.startsWith('//') || /[\\#]/.test(path)) throw new Error('Only same-origin administration paths are allowed')
  const parsed = new URL(path, 'https://csp.invalid')
  if (parsed.origin !== 'https://csp.invalid' || !(parsed.pathname.startsWith('/api/v1/') || ['/healthz', '/readyz'].includes(parsed.pathname))) {
    throw new Error('Only same-origin administration paths are allowed')
  }
  return parsed.pathname + parsed.search
}

export function createApi(options: TransportOptions) {
  const fetcher = options.fetcher ?? ((...args: Parameters<typeof fetch>) => globalThis.fetch(...args))
  async function request<T>(method: string, path: string, body: unknown, input: RequestOptions = {}): Promise<T> {
    const url = new URL(adminPath(path), 'https://csp.invalid')
    for (const [key, value] of Object.entries(input.params ?? {})) {
      if (value !== null && value !== undefined) url.searchParams.set(key, String(value))
    }
    const credentials = options.credentials()
    const headers = new Headers(input.headers)
    headers.set('Accept', input.responseType === 'text' ? 'text/plain' : 'application/json')
    headers.set('X-Request-ID', globalThis.crypto?.randomUUID?.() ?? `csp-${Date.now()}-${Math.random().toString(36).slice(2)}`)
    if (credentials.bearer) headers.set('Authorization', `Bearer ${credentials.bearer}`)
    if (!['GET', 'HEAD'].includes(method) && credentials.csrf) headers.set('X-CSRF-Token', credentials.csrf)
    if (body !== undefined) headers.set('Content-Type', 'application/json')
    const assertCurrent = () => {
      if (input.signal?.aborted) throw new DOMException('Aborted', 'AbortError')
      if (credentials.epoch !== options.credentials().epoch) throw new StaleSessionError()
    }
    assertCurrent()
    let response: Response
    try {
      response = await fetcher(url.pathname + url.search, {
        method, headers, body: body === undefined ? undefined : JSON.stringify(body),
        signal: input.signal, credentials: 'same-origin', redirect: 'error', cache: 'no-store',
      })
    } catch (error) {
      assertCurrent()
      if (error instanceof DOMException && error.name === 'AbortError') throw error
      throw new ApiError(0, 'network_error')
    }
    assertCurrent()
    let payload: unknown
    let text = ''
    try { text = await response.text() } catch {
      assertCurrent()
      if (response.ok) throw new ApiError(0, 'network_error')
    }
    assertCurrent()
    if (response.ok && input.responseType === 'text') return text as T
    if (text) {
      try { payload = JSON.parse(text) } catch {
        if (response.ok) throw new ApiError(response.status, 'invalid_response')
      }
    }
    if (!response.ok) {
      const error = record(payload) && record(payload.error) ? payload.error : payload
      const code = record(error) && typeof error.code === 'string' && /^[a-z_]{1,64}$/.test(error.code) ? error.code : 'http_error'
      const rawRequestId = response.headers.get('X-Request-ID') ?? headers.get('X-Request-ID') ?? undefined
      const requestId = rawRequestId && /^[a-zA-Z0-9._:-]{1,128}$/.test(rawRequestId) ? rawRequestId : undefined
      if (response.status === 401 && !url.pathname.startsWith('/api/v1/auth/')) options.onUnauthorized(credentials.epoch)
      throw new ApiError(response.status, code, requestId, safeDetails(error))
    }
    if (response.status === 204) return undefined as T
    return (record(payload) && 'data' in payload ? payload.data : payload) as T
  }
  return {
    get: <T>(path: string, options?: RequestOptions) => request<T>('GET', path, undefined, options),
    post: <T>(path: string, body?: unknown, options?: RequestOptions) => request<T>('POST', path, body, options),
    put: <T>(path: string, body: unknown, options?: RequestOptions) => request<T>('PUT', path, body, options),
    patch: <T>(path: string, body: unknown, options?: RequestOptions) => request<T>('PATCH', path, body, options),
    delete: <T>(path: string, options?: RequestOptions) => request<T>('DELETE', path, options?.body, options),
  }
}
export type Api = ReturnType<typeof createApi>
