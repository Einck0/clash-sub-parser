export class ApiError extends Error {
  readonly details: undefined = undefined
  constructor(readonly status: number, readonly code: string, readonly requestId?: string) {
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
      const requestId = response.headers.get('X-Request-ID') ?? headers.get('X-Request-ID') ?? undefined
      if (response.status === 401 && !url.pathname.startsWith('/api/v1/auth/')) options.onUnauthorized(credentials.epoch)
      throw new ApiError(response.status, code, requestId)
    }
    if (response.status === 204) return undefined as T
    return (record(payload) && 'data' in payload ? payload.data : payload) as T
  }
  return {
    get: <T>(path: string, options?: RequestOptions) => request<T>('GET', path, undefined, options),
    post: <T>(path: string, body?: unknown, options?: RequestOptions) => request<T>('POST', path, body, options),
    put: <T>(path: string, body: unknown, options?: RequestOptions) => request<T>('PUT', path, body, options),
    patch: <T>(path: string, body: unknown, options?: RequestOptions) => request<T>('PATCH', path, body, options),
    delete: <T>(path: string, options?: RequestOptions) => request<T>('DELETE', path, undefined, options),
  }
}
export type Api = ReturnType<typeof createApi>
