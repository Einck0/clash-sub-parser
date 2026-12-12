import { computed, ref, watch } from 'vue'
import { displayText } from '../../utils/displayNames'
import { api, ApiError } from '../../api/client'
import {
  DEFAULT_COMPILER_TARGET,
  VALID_COMPILER_TARGETS,
  isValidCompilerTarget,
  targetLabel,
  type CompilerTarget,
  type Diagnostic,
  type PreviewResult,
  type PublicationDetail,
  type SubscriptionLink,
  type SubscriptionLinkCheckResult,
  type SubscriptionLinkCopyResult,
  type PublicBaseURLResponse,
} from './publicationTypes'

export const TARGET_STORAGE_KEY = 'csp_publication_target'
export const PUBLICATION_STORAGE_PREFIX = 'csp_publication_active_'
export const PUBLICATION_LATEST_KEY = 'csp_publication_latest'

export const publicationSession = ref(0)
let publicationClearPending = false

function browserStorage(kind: 'localStorage' | 'sessionStorage'): Storage | undefined {
  // The browser property getter itself can reject access before any Storage method runs.
  try {
    return typeof window !== 'undefined' ? window[kind] : undefined
  } catch {
    return undefined
  }
}

function flushPublicationClear(storage: Storage): boolean {
  if (!publicationClearPending) return true
  try {
    storage.removeItem(PUBLICATION_LATEST_KEY)
    for (let i = storage.length - 1; i >= 0; i--) {
      const key = storage.key(i)
      if (key?.startsWith(PUBLICATION_STORAGE_PREFIX)) storage.removeItem(key)
    }
    publicationClearPending = false
    return true
  } catch {
    // Never restore an old capability if logout could not finish deleting its cache.
    return false
  }
}

export function clearPublicationCapabilities(): void {
  clearStoredPublication()
  publicationSession.value++
}

// The settings endpoint uses an explicit empty string for an unset base. A
// malformed response must never silently change the credential destination.
export function clientExportBase(response: PublicBaseURLResponse): string {
  const base = response?.public_base_url
  if (base === '') return window.location.origin
  if (typeof base !== 'string' || !/^https?:\/\/[^/]+/i.test(base) || /[?#\\\s\x00-\x1f\x7f]/.test(base)) {
    throw new Error('Invalid public base URL')
  }
  const url = new URL(base)
  if (url.username || url.password || base.split('/')[2]?.includes('@') || /(?:^|\/)(?:\.|%2e){1,2}(?:\/|$)/i.test(base)) {
    throw new Error('Invalid public base URL')
  }
  return url.origin + url.pathname.replace(/\/+$/, '')
}

export function getDirectSubscriptionUrl(
  target: CompilerTarget,
  options?: {
    origin?: string
    token?: string
    mode?: 'open' | 'protected'
  }
): string {
  const origin = (
    options?.origin !== undefined
      ? options.origin
      : typeof window !== 'undefined' && window.location?.origin
      ? window.location.origin
      : ''
  ).replace(/\/+$/, '')

  const pathMap: Record<CompilerTarget, string> = {
    mihomo: '/clash',
    singbox: '/singbox',
    surge: '/surge',
    qx: '/qx',
  }

  const path = pathMap[target] || `/${target}`

  const token = options?.token !== undefined ? options.token : api.getAuthToken() || ''
  // An unreadable or absent browser token is not evidence that exports are public.
  const isProtected = options?.mode !== 'open'
  if (isProtected && !token) return ''

  let fullUrl = origin ? `${origin}${path}` : path
  if (isProtected && token) {
    fullUrl += `?token=${encodeURIComponent(token)}`
  }
  return fullUrl
}

export function getTargetFilename(target: CompilerTarget): string {
  switch (target) {
    case 'mihomo':
      return 'mihomo.yaml'
    case 'singbox':
      return 'sing-box.json'
    case 'surge':
      return 'surge.conf'
    case 'qx':
      return 'quantumult-x.conf'
    default:
      return `${target}.conf`
  }
}

export function buildValidatedSubscriptionUrl(
  copyRes: SubscriptionLinkCopyResult,
  linkId: string,
  originOverride?: string
): string {
  const expectedPathname = `/subscribe/v1/${encodeURIComponent(linkId)}`

  let candidatePath = (copyRes.path || '').trim()
  let candidateBase = (copyRes.public_base_url || '').trim()

  if (!candidatePath && copyRes.url) {
    const trimmedUrl = copyRes.url.trim()
    if (/^https?:\/\//i.test(trimmedUrl)) {
      try {
        const u = new URL(trimmedUrl)
        candidatePath = u.pathname + u.search
        if (!candidateBase) {
          candidateBase = u.origin
        }
      } catch {
        throw new Error('Invalid subscription link url format')
      }
    } else {
      candidatePath = trimmedUrl
    }
  }

  if (!candidatePath) {
    throw new Error('Subscription link path is missing')
  }

  // Must be a relative path: forbid scheme (e.g. javascript:, https:), authority, protocol-relative (//)
  if (/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(candidatePath) || candidatePath.startsWith('//')) {
    throw new Error('Subscription link path must be relative: scheme and authority are forbidden')
  }

  let parsed: URL
  try {
    parsed = new URL(candidatePath, 'http://127.0.0.1')
  } catch {
    throw new Error('Invalid subscription link path format')
  }

  if (parsed.hash) {
    throw new Error('Subscription link path cannot contain hash fragment')
  }

  if (parsed.pathname !== expectedPathname && decodeURIComponent(parsed.pathname) !== `/subscribe/v1/${linkId}`) {
    throw new Error(`Subscription link path mismatch: expected ${expectedPathname}, got ${parsed.pathname}`)
  }

  for (const [key] of parsed.searchParams.entries()) {
    if (key !== 'token') {
      throw new Error(`Unexpected query parameter ${key} in subscription link path`)
    }
  }

  const token = parsed.searchParams.get('token') || copyRes.token || ''
  if (!token) {
    throw new Error('Subscription link token is missing')
  }

  const verifiedSubPath = `${expectedPathname}?token=${encodeURIComponent(token)}`

  let resolvedBase = ''
  if (candidateBase) {
    try {
      const baseParsed = new URL(candidateBase)
      if (baseParsed.protocol !== 'http:' && baseParsed.protocol !== 'https:') {
        throw new Error('public_base_url must use http or https protocol')
      }
      resolvedBase = baseParsed.origin + (baseParsed.pathname === '/' ? '' : baseParsed.pathname.replace(/\/+$/, ''))
    } catch {
      throw new Error('Invalid public_base_url format')
    }
  } else if (originOverride && originOverride.trim()) {
    resolvedBase = originOverride.trim().replace(/\/+$/, '')
  } else if (typeof window !== 'undefined' && window.location && window.location.origin) {
    resolvedBase = window.location.origin.replace(/\/+$/, '')
  }

  if (resolvedBase) {
    return `${resolvedBase}${verifiedSubPath}`
  }
  return verifiedSubPath
}

export function getStoredTarget(
  storage: Storage | undefined = browserStorage('localStorage')
): CompilerTarget {
  if (!storage) return DEFAULT_COMPILER_TARGET
  try {
    const raw = storage.getItem(TARGET_STORAGE_KEY)
    return isValidCompilerTarget(raw) ? raw : DEFAULT_COMPILER_TARGET
  } catch {
    return DEFAULT_COMPILER_TARGET
  }
}

export function setStoredTarget(
  target: CompilerTarget,
  storage: Storage | undefined = browserStorage('localStorage')
): boolean {
  if (!storage || !isValidCompilerTarget(target)) {
    return false
  }
  try {
    storage.setItem(TARGET_STORAGE_KEY, target)
    return true
  } catch {
    return false
  }
}

export function getStoredPublication(
  target?: CompilerTarget,
  storage: Storage | undefined = browserStorage('sessionStorage')
): PublicationDetail | null {
  if (!storage || !flushPublicationClear(storage)) return null
  try {
    const key = target ? `${PUBLICATION_STORAGE_PREFIX}${target}` : PUBLICATION_LATEST_KEY
    let raw = storage.getItem(key)
    if (!raw && target) {
      const latestRaw = storage.getItem(PUBLICATION_LATEST_KEY)
      if (latestRaw) {
        const parsed = JSON.parse(latestRaw)
        if (parsed?.target === target) {
          raw = latestRaw
        }
      }
    } else if (!raw && !target) {
      raw = storage.getItem(PUBLICATION_LATEST_KEY)
    }
    if (!raw) return null
    const parsed = JSON.parse(raw)
    if (parsed && typeof parsed === 'object' && parsed.id && parsed.export_url && (!target || parsed.target === target)) {
      return parsed as PublicationDetail
    }
    return null
  } catch {
    return null
  }
}

export function setStoredPublication(
  pub: PublicationDetail,
  storage: Storage | undefined = browserStorage('sessionStorage')
): boolean {
  if (!storage || !pub || !pub.id || !flushPublicationClear(storage)) return false
  try {
    const serialized = JSON.stringify(pub)
    storage.setItem(PUBLICATION_LATEST_KEY, serialized)
    if (pub.target) {
      storage.setItem(`${PUBLICATION_STORAGE_PREFIX}${pub.target}`, serialized)
    }
    return true
  } catch {
    return false
  }
}

export function clearStoredPublication(
  target?: CompilerTarget,
  storage: Storage | undefined = browserStorage('sessionStorage')
): void {
  if (!target) publicationClearPending = true
  if (!storage || !flushPublicationClear(storage)) return
  try {
    if (target) {
      storage.removeItem(`${PUBLICATION_STORAGE_PREFIX}${target}`)
      const latest = storage.getItem(PUBLICATION_LATEST_KEY)
      if (latest && JSON.parse(latest)?.target === target) {
        storage.removeItem(PUBLICATION_LATEST_KEY)
      }
    }
  } catch {}
}

export function usePublications(initialTarget?: CompilerTarget) {
  const resolvedInitial: CompilerTarget =
    initialTarget && isValidCompilerTarget(initialTarget)
      ? initialTarget
      : getStoredTarget()

  const selectedTarget = ref<CompilerTarget>(resolvedInitial)
  const preview = ref<PreviewResult | null>(null)
  const activePublication = ref<PublicationDetail | null>(getStoredPublication(resolvedInitial))
  const loadingPreview = ref(false)
  const publishing = ref(false)
  const revoking = ref(false)
  const error = ref('')
  const errorDetail = ref<ApiError | Error | null>(null)
  const preflightDiagnostics = ref<Diagnostic[]>([])
  const copied = ref(false)
  let previewRequest = 0
  const publishRequests = new Map<CompilerTarget, number>()

  // Client subscription links state
  const subscriptionLinks = ref<SubscriptionLink[]>([])
  const loadingLinks = ref(false)
  const copyingLink = ref(false)
  const copyingTargets = ref<Record<CompilerTarget, boolean>>({
    mihomo: false,
    singbox: false,
    surge: false,
    qx: false,
  })
  const resettingTargets = ref<Record<CompilerTarget, boolean>>({
    mihomo: false,
    singbox: false,
    surge: false,
    qx: false,
  })
  const copyingTarget = computed<CompilerTarget | null>(() => {
    for (const t of VALID_COMPILER_TARGETS) {
      if (copyingTargets.value[t]) return t
    }
    return null
  })
  const resettingTarget = computed<CompilerTarget | null>(() => {
    for (const t of VALID_COMPILER_TARGETS) {
      if (resettingTargets.value[t]) return t
    }
    return null
  })
  const rotatingLinkId = ref<string | null>(null)
  const revokingLinkId = ref<string | null>(null)
  const checkingLinkId = ref<string | null>(null)
  const updatingLinkId = ref<string | null>(null)
  const linkCheckResults = ref<Record<string, SubscriptionLinkCheckResult>>({})
  const manualCopyUrl = ref<string>('')
  const manualCopyModalOpen = ref(false)

  const targetLinkErrors = ref<Record<CompilerTarget, string>>({
    mihomo: '',
    singbox: '',
    surge: '',
    qx: '',
  })
  const targetGenerationWarnings = ref<Record<CompilerTarget, string>>({
    mihomo: '',
    singbox: '',
    surge: '',
    qx: '',
  })
  const generalLinkError = ref<string>('')
  const generalGenerationWarning = ref<string>('')

  const linkError = computed({
    get: () => {
      if (targetLinkErrors.value[selectedTarget.value]) {
        return targetLinkErrors.value[selectedTarget.value]
      }
      for (const t of VALID_COMPILER_TARGETS) {
        if (targetLinkErrors.value[t]) return targetLinkErrors.value[t]
      }
      return generalLinkError.value
    },
    set: (val: string) => {
      generalLinkError.value = val
      if (!val) {
        for (const t of VALID_COMPILER_TARGETS) {
          targetLinkErrors.value[t] = ''
        }
      } else {
        targetLinkErrors.value[selectedTarget.value] = val
      }
    },
  })

  const generationWarning = computed({
    get: () => {
      if (targetGenerationWarnings.value[selectedTarget.value]) {
        return targetGenerationWarnings.value[selectedTarget.value]
      }
      for (const t of VALID_COMPILER_TARGETS) {
        if (targetGenerationWarnings.value[t]) return targetGenerationWarnings.value[t]
      }
      return generalGenerationWarning.value
    },
    set: (val: string) => {
      generalGenerationWarning.value = val
      if (!val) {
        for (const t of VALID_COMPILER_TARGETS) {
          targetGenerationWarnings.value[t] = ''
        }
      } else {
        targetGenerationWarnings.value[selectedTarget.value] = val
      }
    },
  })

  const linkActionRequests = new Map<string, number>()
  const clientCopyRequests = new Map<CompilerTarget, number>()

  const copiedTarget = ref<CompilerTarget | null>(null)
  let copyRequest = 0
  function resetCopy() {
    ++copyRequest
    copiedTarget.value = null
    manualCopyUrl.value = ''
    manualCopyModalOpen.value = false
  }
  function resetOutput() {
    resetCopy()
    ++previewRequest
    loadingPreview.value = false
    preview.value = null
    error.value = ''
    errorDetail.value = null
    preflightDiagnostics.value = []
    generalGenerationWarning.value = ''
    generalLinkError.value = ''
  }
  watch(selectedTarget, target => {
    resetOutput()
    setStoredTarget(target)
    activePublication.value = getStoredPublication(target)
  }, { flush: 'sync' })

  const isNoActiveRevision = computed(() => {
    const err = errorDetail.value
    if (err && err instanceof ApiError) {
      return err.status === 409 && err.code === 'no_active_revision'
    }
    return false
  })

  async function fetchPreview(
    target: CompilerTarget,
    revisionId?: string
  ): Promise<PreviewResult | null> {
    const request = ++previewRequest
    const session = publicationSession.value
    preview.value = null
    loadingPreview.value = true
    error.value = ''
    errorDetail.value = null
    preflightDiagnostics.value = []
    try {
      const payload: Record<string, string> = { target }
      if (revisionId) payload.revision_id = revisionId
      const res = await api.post<PreviewResult>('/api/v1/publications/preview', payload)
      if (request === previewRequest && selectedTarget.value === target && session === publicationSession.value) {
        preview.value = res
        if (res?.diagnostics && res.diagnostics.length > 0) {
          preflightDiagnostics.value = res.diagnostics
        }
      }
      return res
    } catch (err) {
      if (request === previewRequest && selectedTarget.value === target && session === publicationSession.value) {
        preview.value = null
        errorDetail.value = err instanceof Error ? err : new Error(String(err))
        error.value = displayText(err instanceof Error ? err.message : '获取配置预览失败')
        if (err instanceof ApiError) {
          const details = err.details as any
          const diags = details?.diagnostics || details?.error?.details?.diagnostics || (Array.isArray(details) ? details : undefined)
          if (Array.isArray(diags)) {
            preflightDiagnostics.value = diags
          }
        }
      }
      return null
    } finally {
      if (request === previewRequest) loadingPreview.value = false
    }
  }

  async function publish(target: CompilerTarget, snapshotIdOrRevisionId?: string): Promise<PublicationDetail> {
    const session = publicationSession.value
    const request = (publishRequests.get(target) ?? 0) + 1
    publishRequests.set(target, request)
    publishing.value = true
    error.value = ''
    errorDetail.value = null
    preflightDiagnostics.value = []

    let effectiveSnapshotId: string | undefined
    if (snapshotIdOrRevisionId) {
      effectiveSnapshotId = snapshotIdOrRevisionId
    } else if (preview.value?.snapshot_id) {
      effectiveSnapshotId = preview.value.snapshot_id
    }

    if (preview.value?.snapshot_id && preview.value.target && preview.value.target !== target) {
      const mismatchErr = new ApiError(
        422,
        'snapshot_target_mismatch',
        `当前快照目标 (${preview.value.target}) 与请求发布目标 (${target}) 不匹配，请重新生成预览`
      )
      errorDetail.value = mismatchErr
      error.value = displayText(mismatchErr.message)
      publishing.value = false
      throw mismatchErr
    }

    try {
      const payload: Record<string, string> = { target }
      if (effectiveSnapshotId) {
        payload.snapshot_id = effectiveSnapshotId
      }
      const rawRes = await api.post<any>('/api/v1/publications', payload)
      if (session !== publicationSession.value) throw new Error('publication session changed')
      const resolvedTarget: CompilerTarget = isValidCompilerTarget(rawRes?.publication?.target)
        ? rawRes.publication.target
        : isValidCompilerTarget(rawRes?.target)
        ? rawRes.target
        : target
      const res: PublicationDetail = {
        id: rawRes?.publication?.id || rawRes?.id || '',
        target: resolvedTarget,
        state: rawRes?.publication?.state || rawRes?.state || 'active',
        snapshot_digest: rawRes?.publication?.snapshot_digest || rawRes?.snapshot_digest || '',
        content_digest: rawRes?.content_digest,
        content_type: rawRes?.content_type,
        filename: rawRes?.filename,
        export_url: rawRes?.export_url,
        revoked_at: rawRes?.publication?.revoked_at || rawRes?.revoked_at,
        created_at: rawRes?.publication?.created_at || rawRes?.created_at || new Date().toISOString(),
      }
      if (!res.id || !res.export_url || new URL(res.export_url, 'http://localhost').pathname !== `/publish/v1/${encodeURIComponent(res.id)}`) {
        throw new Error('Publication response does not contain a valid ID and export URL')
      }
      const responseUrl = new URL(res.export_url, 'http://localhost')
      if (rawRes?.raw_token === 'active' || responseUrl.searchParams.get('token') === 'active') {
        const previous = getStoredPublication(resolvedTarget)
        const previousUrl = previous?.export_url ? new URL(previous.export_url, 'http://localhost') : null
        const previousToken = previousUrl?.searchParams.get('token')
        res.export_url = previous?.id === res.id
          && previous.target === resolvedTarget
          && previousUrl?.pathname === responseUrl.pathname
          && previousToken && previousToken !== 'active'
          ? previous.export_url
          : responseUrl.pathname
      }
      if (request === publishRequests.get(target)) {
        setStoredPublication(res)
        if (selectedTarget.value === target) activePublication.value = res
      }
      return res
    } catch (err) {
      if (session === publicationSession.value && request === publishRequests.get(target) && selectedTarget.value === target) {
        errorDetail.value = err instanceof Error ? err : new Error(String(err))
        const msg = displayText(err instanceof Error ? err.message : '创建订阅发布失败')
        error.value = msg
        if (err instanceof ApiError) {
          const details = err.details as any
          const diags = details?.diagnostics || details?.error?.details?.diagnostics
          if (Array.isArray(diags)) {
            preflightDiagnostics.value = diags
          }
        }
      }
      throw err
    } finally {
      publishing.value = false
    }
  }

  async function fetchPublication(id: string): Promise<PublicationDetail | null> {
    const session = publicationSession.value
    try {
      const rawRes = await api.get<any>(`/api/v1/publications/${id}`)
      if (session !== publicationSession.value) return null
      const rawTarget = rawRes?.publication?.target || rawRes?.target
      const res: PublicationDetail = {
        id: rawRes?.publication?.id || rawRes?.id || '',
        target: isValidCompilerTarget(rawTarget) ? rawTarget : DEFAULT_COMPILER_TARGET,
        state: rawRes?.publication?.state || rawRes?.state || 'active',
        snapshot_digest: rawRes?.publication?.snapshot_digest || rawRes?.snapshot_digest || '',
        content_digest: rawRes?.content_digest,
        content_type: rawRes?.content_type,
        filename: rawRes?.filename,
        export_url: rawRes?.export_url,
        revoked_at: rawRes?.publication?.revoked_at || rawRes?.revoked_at,
        created_at: rawRes?.publication?.created_at || rawRes?.created_at || new Date().toISOString(),
      }
      if (res.id !== id || !res.export_url || new URL(res.export_url, 'http://localhost').pathname !== `/publish/v1/${encodeURIComponent(id)}`) {
        throw new Error('Publication detail does not match the requested ID')
      }
      if (selectedTarget.value === res.target && activePublication.value?.id === id) {
        // The GET response cannot recover the one-time publication token.
        res.export_url = activePublication.value.export_url
        activePublication.value = res
      }
      return res
    } catch (err) {
      if (session === publicationSession.value) {
        errorDetail.value = err instanceof Error ? err : new Error(String(err))
        error.value = displayText(err instanceof Error ? err.message : '获取发布详情失败')
      }
      return null
    }
  }

  async function revoke(id: string) {
    const session = publicationSession.value
    revoking.value = true
    error.value = ''
    try {
      await api.post(`/api/v1/publications/${id}/revoke`)
      if (session !== publicationSession.value) return
      if (activePublication.value?.id === id) {
        activePublication.value.revoked_at = new Date().toISOString()
        activePublication.value.state = 'revoked'
        clearStoredPublication(activePublication.value.target)
      }
    } finally {
      revoking.value = false
    }
  }

  async function copyToClipboard(text: string): Promise<boolean> {
    try {
      if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(text)
      } else {
        const textarea = document.createElement('textarea')
        textarea.value = text
        textarea.style.position = 'fixed'
        textarea.style.opacity = '0'
        document.body.appendChild(textarea)
        textarea.select()
        try {
          if (!document.execCommand('copy')) return false
        } finally {
          textarea.remove()
        }
      }
      copied.value = true
      setTimeout(() => {
        copied.value = false
      }, 2000)
      return true
    } catch {
      return false
    }
  }

  function downloadFile(filename: string, content: string, contentType: string) {
    const blob = new Blob([content], { type: contentType || 'text/plain' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    try {
      a.href = url
      a.download = filename
      document.body.appendChild(a)
      a.click()
    } finally {
      a.remove()
      URL.revokeObjectURL(url)
    }
  }

  function restoreActivePublication(target?: CompilerTarget): PublicationDetail | null {
    const found = getStoredPublication(target ?? selectedTarget.value)
    activePublication.value = found
    return found
  }

  function getFullExportUrl(pub?: PublicationDetail | null, protectedExport = true, suppliedToken = ''): string {
    const targetPub = pub ?? activePublication.value
    if (!targetPub?.id || !targetPub.export_url || targetPub.target !== selectedTarget.value || targetPub.revoked_at || targetPub.state === 'revoked') return ''
    const origin = typeof window !== 'undefined' ? window.location.origin : 'http://localhost'
    const url = new URL(targetPub.export_url, origin)
    if (url.origin !== origin || url.pathname !== `/publish/v1/${encodeURIComponent(targetPub.id)}`) return ''
    const token = suppliedToken.trim() || url.searchParams.get('token') || ''
    url.search = ''
    url.hash = ''
    if (protectedExport) {
      if (!token || token === 'active') return ''
      url.searchParams.set('token', token)
    }
    return url.toString()
  }

  const defaultLinkForSelectedTarget = computed(() => {
    return (
      subscriptionLinks.value.find(
        (l) => l.target === selectedTarget.value && l.is_default && l.state === 'active'
      ) ?? null
    )
  })

  watch(publicationSession, () => {
    resetOutput()
    activePublication.value = null
  }, { flush: 'sync' })

  function getDirectUrl(
    target: CompilerTarget,
    options?: { origin?: string; token?: string; mode?: 'open' | 'protected' }
  ): string {
    return getDirectSubscriptionUrl(target, options)
  }

  async function copyDirectUrl(
    target: CompilerTarget,
    options?: { origin?: string; token?: string; mode?: 'open' | 'protected' }
  ): Promise<{ url: string; copied: boolean }> {
    const request = ++copyRequest
    const session = publicationSession.value
    const url = getDirectUrl(target, options)
    if (!url) return { url: '', copied: false }
    let clipOk = false

    if (
      typeof navigator !== 'undefined' &&
      navigator.clipboard &&
      typeof navigator.clipboard.writeText === 'function'
    ) {
      try {
        await navigator.clipboard.writeText(url)
        clipOk = true
      } catch {
        clipOk = false
      }
    }

    if (request !== copyRequest || session !== publicationSession.value || selectedTarget.value !== target) return { url: '', copied: false }
    if (clipOk) {
      copiedTarget.value = target
      if (typeof window !== 'undefined') {
        window.setTimeout(() => {
          if (request === copyRequest && copiedTarget.value === target) {
            copiedTarget.value = null
          }
        }, 2000)
      }
      return { url, copied: true }
    }

    manualCopyUrl.value = url
    manualCopyModalOpen.value = true
    return { url, copied: false }
  }

  function redactSensitive(text: string): string {
    if (!text) return ''
    return text
      .replace(/(token=)[^& \s"']+/gi, '$1***')
      .replace(/(Bearer\s+)[a-zA-Z0-9._-]+/gi, '$1***')
      .replace(/(password=)[^& \s"']+/gi, '$1***')
      .replace(/("password"\s*:\s*")[^"]+(")/gi, '$1***$2')
      .replace(/("token"\s*:\s*")[^"]+(")/gi, '$1***$2')
  }

  const downloadingTargets = ref<Record<CompilerTarget, boolean>>({
    mihomo: false,
    singbox: false,
    surge: false,
    qx: false,
  })

  async function downloadDirectConfig(
    target: CompilerTarget,
    options?: { origin?: string; token?: string; mode?: 'open' | 'protected' }
  ): Promise<boolean> {
    downloadingTargets.value[target] = true
    try {
      const url = getDirectUrl(target, options)
      if (!url) throw new Error('A protected export link requires an available token')
      if (new URL(url).origin !== window.location.origin) throw new Error('Downloads require the console origin')
      const filename = getTargetFilename(target)

      const headers: Record<string, string> = {
        Accept: '*/*',
      }
      const token = options?.token !== undefined ? options.token : api.getAuthToken() || ''
      if (token && !headers.Authorization) {
        headers.Authorization = `Bearer ${token}`
      }

      const fetcher = globalThis.fetch || fetch
      const res = await fetcher(url, {
        method: 'GET',
        redirect: 'error',
        headers,
      })

      if (!res.ok) {
        let errorCode = 'download_compiler_error'
        let errorMsg = `HTTP ${res.status}`
        let requestId = res.headers.get('X-Request-ID') || undefined
        try {
          const text = await res.text()
          if (text) {
            try {
              const json = JSON.parse(text)
              if (json && typeof json === 'object') {
                const errObj = json.error && typeof json.error === 'object' ? json.error : json
                if (typeof errObj.code === 'string' && errObj.code) errorCode = errObj.code
                else if (typeof json.code === 'string' && json.code) errorCode = json.code
                if (typeof errObj.message === 'string' && errObj.message) errorMsg = errObj.message
                else if (typeof json.message === 'string' && json.message) errorMsg = json.message
                if (typeof json.request_id === 'string' && json.request_id) requestId = json.request_id
                else if (typeof errObj.request_id === 'string' && errObj.request_id) requestId = errObj.request_id
              }
            } catch {
              errorMsg = text.length > 200 ? text.slice(0, 200) : text
            }
          }
        } catch {
          // Preserve the HTTP failure even if its body cannot be read.
        }
        errorMsg = redactSensitive(errorMsg)
        throw new ApiError(res.status, errorCode, errorMsg, requestId)
      }

      const blob = await res.blob()
      if (typeof document !== 'undefined') {
        let blobUrl = ''
        if (typeof URL !== 'undefined' && typeof URL.createObjectURL === 'function') {
          try {
            blobUrl = URL.createObjectURL(blob)
          } catch {
            blobUrl = ''
          }
        }
        const a = document.createElement('a')
        a.href = blobUrl || url
        a.download = filename
        document.body.appendChild(a)
        a.click()
        document.body.removeChild(a)
        if (blobUrl && typeof URL !== 'undefined' && typeof URL.revokeObjectURL === 'function') {
          URL.revokeObjectURL(blobUrl)
        }
      }
      return true
    } finally {
      downloadingTargets.value[target] = false
    }
  }

  async function fetchSubscriptionLinks(): Promise<SubscriptionLink[]> {
    return subscriptionLinks.value
  }

  function fetchPublicBaseUrl() {
    return api.get<PublicBaseURLResponse>('/api/v1/settings/public-base-url')
  }

  async function ensureDefaultSubscriptionLink(target: CompilerTarget): Promise<SubscriptionLink> {
    return {
      id: target,
      label: targetLabel(target),
      target,
      token_masked: '******',
      state: 'active',
      is_default: true,
      created_at: new Date().toISOString(),
      updated_at: new Date().toISOString(),
    }
  }

  async function copySubscriptionLink(
    linkId: string,
    target?: CompilerTarget
  ): Promise<{ url: string; copied: boolean; allowed: boolean; warning?: string }> {
    const tgt = target ?? selectedTarget.value
    const res = await copyDirectUrl(tgt)
    return { url: res.url, copied: res.copied, allowed: true }
  }

  async function copyDefaultClientSubscription(
    target: CompilerTarget = selectedTarget.value
  ): Promise<{ url: string; copied: boolean; allowed: boolean; warning?: string }> {
    const res = await copyDirectUrl(target)
    return { url: res.url, copied: res.copied, allowed: true }
  }

  async function resetDefaultSubscriptionLink(target: CompilerTarget): Promise<SubscriptionLink> {
    return ensureDefaultSubscriptionLink(target)
  }

  async function rotateSubscriptionToken(linkId: string): Promise<SubscriptionLink> {
    return ensureDefaultSubscriptionLink('mihomo')
  }

  async function revokeSubscriptionLink(linkId: string): Promise<void> {}

  async function updateSubscriptionLinkLabel(linkId: string, label: string): Promise<SubscriptionLink> {
    return ensureDefaultSubscriptionLink('mihomo')
  }

  async function checkSubscriptionLink(linkId: string): Promise<SubscriptionLinkCheckResult> {
    return {
      id: linkId,
      target: selectedTarget.value,
      allowed: true,
      as_of: new Date().toISOString(),
      node_count: 0,
      message: 'OK',
    }
  }

  return {
    selectedTarget,
    preview,
    activePublication,
    loadingPreview,
    publishing,
    revoking,
    error,
    errorDetail,
    preflightDiagnostics,
    isNoActiveRevision,
    copied,
    fetchPreview,
    publish,
    fetchPublication,
    revoke,
    copyToClipboard,
    downloadFile,
    restoreActivePublication,
    getFullExportUrl,
    // Direct clean client subscriptions
    getDirectUrl,
    copyDirectUrl,
    resetCopy,
    downloadDirectConfig,
    downloadingTargets,
    copiedTarget,
    // Client subscription link exports
    subscriptionLinks,
    loadingLinks,
    copyingLink,
    copyingTarget,
    resettingTarget,
    copyingTargets,
    resettingTargets,
    targetLinkErrors,
    targetGenerationWarnings,
    rotatingLinkId,
    revokingLinkId,
    checkingLinkId,
    updatingLinkId,
    linkCheckResults,
    generationWarning,
    manualCopyUrl,
    manualCopyModalOpen,
    linkError,
    defaultLinkForSelectedTarget,
    fetchSubscriptionLinks,
    fetchPublicBaseUrl,
    ensureDefaultSubscriptionLink,
    copySubscriptionLink,
    copyDefaultClientSubscription,
    resetDefaultSubscriptionLink,
    rotateSubscriptionToken,
    revokeSubscriptionLink,
    updateSubscriptionLinkLabel,
    checkSubscriptionLink,
  }
}
