import { computed, getCurrentScope, onScopeDispose, ref } from 'vue'
import { createLatestRequest } from '../../composables/latestRequest'
import { api, ApiError } from '../../api/client'
import { toastStore } from '../../ui/toast'
import { generateUUID } from '../../utils/uuid'
import { uiText } from '../../locales/redesign'
import { displayText } from '../../utils/displayNames'

export { generateUUID }

export interface RenameRule {
  pattern: string
  replace: string
}

export interface FilterRule {
  type: 'include' | 'exclude'
  pattern: string
}

export type ProbePolicyMode = 'inherit' | 'disabled' | 'custom'

export interface SubscriptionProbePolicy {
  mode: ProbePolicyMode
  interval_seconds?: number
}

export interface SubscriptionConfig {
  cron_schedule?: string
  auto_test?: boolean
  rename_rules?: RenameRule[]
  filter_rules?: FilterRule[]
  target_groups?: string[]
  probe_policy?: SubscriptionProbePolicy
}

export type EntryKind = 'proxy' | 'notice' | 'unknown' | 'format_error'

export interface SubscriptionEntryDTO {
  entry_id: string
  subscription_id: string
  payload_id: string
  ordinal: number
  name: string
  entry_kind: EntryKind
  user_kind_override?: EntryKind | null
  effective_kind: EntryKind
  node_logical_id?: string
  classification_reason?: string
  rule_version?: string
  override_reason?: string
  override_at?: string // RFC3339
  conflict?: string
}

export interface SubscriptionEntriesResponse {
  items: SubscriptionEntryDTO[]
  total: number
}

export interface EntryOverridePayload {
  user_kind_override: EntryKind | null
  reason?: string
}

export interface RefreshAttempt {
  reason_code?: string
  http_status?: number
  fetch_id: string
  started_at: string
  finished_at: string | null
  outcome: string
  parsed_count: number
  valid_count: number
  error_count: number | null
  filtered_count?: number | null
  notices_count?: number | null
  conflicts_count?: number | null
  source_revision: string | null
}

export interface ReconcileSummary {
  outcome: 'success' | 'partial' | 'failed'
  parsed_count: number
  valid_count: number
  error_count: number | null
  filtered_count: number | null
  notices_count: number | null
  conflicts_count: number | null
}

function isRefreshCount(value: unknown): value is number | null {
  return value === null || (typeof value === 'number' && Number.isSafeInteger(value) && value >= 0)
}

function refreshCategoryNote(summary: ReconcileSummary): string {
  const notes: string[] = []
  const categories: Array<[keyof Pick<ReconcileSummary, 'notices_count' | 'conflicts_count'>, string, string]> = [
    ['notices_count', '公告', 'notices'],
    ['conflicts_count', '冲突', 'conflicts'],
  ]
  for (const [key, zhLabel, enLabel] of categories) {
    const value = summary[key]
    if (value === null) {
      notes.push(uiText(`${zhLabel} 未知`, `unknown ${enLabel}`))
    } else if (value > 0) {
      notes.push(uiText(`${zhLabel} ${value}`, `${enLabel} ${value}`))
    }
  }
  if (notes.length === 0) return ''
  return uiText(`，${notes.join('，')}`, `, ${notes.join(', ')}`)
}

export const fetchRoutes = ['inherit', 'direct', 'proxy'] as const
export type FetchRoute = typeof fetchRoutes[number]

export function fetchRouteLabel(route: FetchRoute): string {
  switch (route) {
    case 'inherit': return uiText('跟随系统设置', 'Use system settings')
    case 'direct': return uiText('始终直连', 'Always connect directly')
    case 'proxy': return uiText('强制使用代理', 'Require a proxy')
  }
}

// Only display known reason codes and validated numeric upstream statuses.
// The API's own HTTP status, free-form message and response text are not diagnostics.
export function fetchFailureMessage(details: unknown, code?: string): string {
  const fields = details && typeof details === 'object' ? details as Record<string, unknown> : {}
  const status = fields.http_status
  const reason = fields.reason_code ?? (code === 'http_error' ? undefined : code)
  switch (reason) {
    case 'http_error':
      return typeof status === 'number' && Number.isInteger(status) && status >= 100 && status <= 599
        ? uiText(`订阅服务返回 HTTP ${status}，请检查订阅地址和 User-Agent。`, `The provider returned HTTP ${status}. Check the subscription URL and User-Agent.`)
        : uiText('订阅服务返回异常 HTTP 响应。', 'The provider returned an unexpected HTTP response.')
    case 'network_error': case 'connection_refused': return uiText('无法连接订阅服务，请检查网络和抓取路由。', 'Could not connect to the provider. Check the network and fetch route.')
    case 'fetch_timeout': case 'network_timeout': case 'tls_handshake_timeout': return uiText('抓取超时，请检查网络或调整超时时间。', 'The fetch timed out. Check the network or adjust the timeout.')
    case 'dns_resolution_failed': case 'proxy_dns_resolution_failed': return uiText('无法解析订阅服务或代理的域名。', 'Could not resolve the provider or proxy hostname.')
    case 'tls_certificate_failed': case 'tls_handshake_failed': return uiText('无法建立安全连接，请检查服务端证书。', 'TLS connection failed. Check the server certificate.')
    case 'empty_subscription_content': return uiText('订阅服务返回了空内容。', 'The provider returned an empty response.')
    case 'empty_subscription': case 'no_valid_nodes': return uiText('订阅内容中没有可采用的节点。', 'The subscription contained no usable nodes.')
    case 'filtered_all': return uiText('全部节点被过滤，请检查订阅过滤规则。', 'All nodes were filtered out. Check subscription filters.')
    case 'no_supported_nodes': case 'parse_failed': return uiText('无法解析出有效节点，请检查订阅格式。', 'Could not parse any valid nodes. Check the subscription format.')
    case 'response_too_large': return uiText('订阅内容超过大小限制。', 'Subscription content exceeds the size limit.')
    case 'read_error': case 'decompression_failed': return uiText('无法读取或解压订阅内容。', 'Could not read or decompress the subscription.')
    case 'invalid_url': case 'unsupported_scheme': case 'too_many_redirects': case 'invalid_redirect': return uiText('订阅地址或重定向无效。', 'The subscription URL or redirect is invalid.')
    case 'ssrf_blocked': case 'proxy_ssrf_blocked': return uiText('安全策略不允许访问该地址。', 'Security policy blocks this address.')
    case 'invalid_user_agent': return uiText('客户端标识无效，请检查 User-Agent。', 'Invalid client identifier. Check the User-Agent.')
    case 'fetch_proxy_required': return uiText('抓取失败：未配置所需的代理。请检查系统抓取设置后重试。', 'Fetch failed: the required proxy is not configured. Check system fetch settings and retry.')
    case 'invalid_proxy_url': return uiText('抓取失败：所选代理配置无效。请检查系统抓取设置后重试。', 'Fetch failed: the selected proxy is invalid. Check system fetch settings and retry.')
    case 'fetch_failed': return uiText('未能完成抓取，请检查抓取设置。', 'Fetch failed. Check system fetch settings.')
    default: return ''
  }
}

export interface SubscriptionRecord {
  id: string
  name: string
  source_url_secret_ref: string
  source_kind?: 'remote' | 'manual'
  enabled: boolean
  is_primary?: boolean
  userinfo?: string
  prefix?: string
  refresh_policy: {
    interval_seconds: number
    user_agent_policy: string
    fetch_route: FetchRoute
    timeout_seconds: number
    max_response_bytes: number
  }
  config?: SubscriptionConfig
  revision: string
  created_at: string
  updated_at: string
  last_attempt?: RefreshAttempt | null
  applied_snapshot?: RefreshAttempt | null
  refresh_activity?: { state: 'idle' | 'running'; started_at: string | null; origin: 'manual' | 'scheduled' | null }
  last_refreshed_at?: string | null
  last_refresh_outcome?: 'success' | 'partial' | 'failed' | string | null
  node_count?: number
  source_node_count?: number
  counts_scope?: 'enabled_subscriptions' | string
}

interface Page<T> {
  items: T[]
  page: number
  page_size: number
  total: number
}

export interface ManualHTTPNodeDraft {
  name: string
  server: string
  port: number | ''
  username: string
  password: string
}

export interface ManualSubscriptionDraft {
  name: string
  enabled: boolean
  nodes: ManualHTTPNodeDraft[]
}

export interface ManualSubscriptionResult { id: string; source_kind: 'manual'; imported_count: number }

export async function createManualSubscription(draft: ManualSubscriptionDraft, key = generateUUID()): Promise<ManualSubscriptionResult> {
  return api.post<ManualSubscriptionResult>('/api/v1/subscriptions/manual', draft, {
    headers: { 'Idempotency-Key': key },
  })
}

export interface SubscriptionDraft {
  name: string
  source_url_secret_ref: string
  enabled: boolean
  prefix?: string
  refresh_policy: SubscriptionRecord['refresh_policy']
  config: SubscriptionConfig
}

export const defaultPolicy = (): SubscriptionRecord['refresh_policy'] => ({
  fetch_route: 'inherit',
  interval_seconds: 86400,
  user_agent_policy: '',
  timeout_seconds: 30,
  max_response_bytes: 10485760,
})

export const defaultConfig = (): SubscriptionConfig => ({
  cron_schedule: '',
  rename_rules: [],
  filter_rules: [],
  target_groups: [],
  probe_policy: {
    mode: 'inherit',
  },
})

export function formatRefreshTime(iso: string | null | undefined, locale: string = 'zh-CN'): string {
  if (!iso) return ''
  try {
    const d = new Date(iso)
    if (isNaN(d.getTime())) return iso
    const now = Date.now()
    const diffMs = now - d.getTime()
    if (diffMs < 0 || diffMs < 60_000) return locale === 'zh-CN' ? '刚刚' : 'just now'
    const mins = Math.floor(diffMs / 60_000)
    if (mins < 60) {
      return locale === 'zh-CN' ? `${mins} 分钟前` : `${mins} min${mins > 1 ? 's' : ''} ago`
    }
    const hrs = Math.floor(mins / 60)
    if (hrs < 24) {
      return locale === 'zh-CN' ? `${hrs} 小时前` : `${hrs} hr${hrs > 1 ? 's' : ''} ago`
    }
    const days = Math.floor(hrs / 24)
    if (days < 30) {
      return locale === 'zh-CN' ? `${days} 天前` : `${days} day${days > 1 ? 's' : ''} ago`
    }
    return d.toLocaleDateString(locale === 'zh-CN' ? 'zh-CN' : 'en-US')
  } catch {
    return iso
  }
}

export function formatFullDateTime(iso: string | null | undefined, locale: string = 'zh-CN'): string {
  if (!iso) return ''
  try {
    const d = new Date(iso)
    if (isNaN(d.getTime())) return iso
    return d.toLocaleString(locale === 'zh-CN' ? 'zh-CN' : 'en-US', { hour12: false })
  } catch {
    return iso
  }
}

export function subscriptionPatchPayload(draft: SubscriptionDraft, manual = false): Partial<SubscriptionDraft> {
  const payload: Partial<SubscriptionDraft> = {
    name: draft.name,
    enabled: draft.enabled,
    prefix: draft.prefix,
    refresh_policy: draft.refresh_policy,
    config: draft.config,
  }
  if (manual) {
    delete payload.refresh_policy
    payload.config = { probe_policy: draft.config.probe_policy, rename_rules: draft.config.rename_rules, filter_rules: draft.config.filter_rules, target_groups: draft.config.target_groups }
    return payload
  }
  if (draft.source_url_secret_ref.trim()) {
    payload.source_url_secret_ref = draft.source_url_secret_ref.trim()
  }
  return payload
}

export interface ParsedUserInfo {
  upload: number
  download: number
  used: number
  total: number
  remaining: number
  expire: number | null
  expireDate: string | null
}

export function parseUserInfo(header?: string | null): ParsedUserInfo | null {
  if (!header || typeof header !== 'string') return null
  const parts = header.split(';')
  const map: Record<string, number> = {}
  for (const part of parts) {
    const [k, v] = part.split('=').map((s) => s.trim())
    if (k && v && !isNaN(Number(v))) {
      map[k.toLowerCase()] = Number(v)
    }
  }
  const upload = map['upload'] || 0
  const download = map['download'] || 0
  const total = map['total'] || 0
  const used = upload + download
  const remaining = total > used ? total - used : 0
  const expire = map['expire'] || null
  let expireDate: string | null = null
  if (expire && expire > 0) {
    const d = new Date(expire * 1000)
    if (!isNaN(d.getTime())) {
      const year = d.getFullYear()
      const month = String(d.getMonth() + 1).padStart(2, '0')
      const day = String(d.getDate()).padStart(2, '0')
      expireDate = `${year}-${month}-${day}`
    }
  }
  return { upload, download, used, total, remaining, expire, expireDate }
}

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  const i = Math.floor(Math.log(bytes) / Math.log(1024))
  const idx = Math.min(Math.max(0, i), units.length - 1)
  const val = bytes / Math.pow(1024, idx)
  return `${val.toFixed(val >= 100 || idx === 0 ? 0 : 1)} ${units[idx]}`
}

/**
 * Extract second-level label from a URL hostname and capitalize its first letter.
 * Following project experience contract:
 * - https://z.7li7li.com/sub -> '7li7li'
 * - https://msub.example.com/api -> 'Example'
 * - https://www.example.com -> 'Example'
 * - https://example.com -> 'Example'
 */
export function extractSecondLevelDomainName(urlStr: string): string {
  if (!urlStr || typeof urlStr !== 'string') return ''
  try {
    const trimmed = urlStr.trim()
    if (!trimmed) return ''
    const normalized = trimmed.includes('://') ? trimmed : `https://${trimmed}`
    const parsed = new URL(normalized)
    const hostname = parsed.hostname.toLowerCase()
    if (!hostname) return ''

    // If it is an IPv4, IPv6, or localhost address
    if (/^(\d{1,3}\.){3}\d{1,3}$/.test(hostname) || hostname.startsWith('[') || hostname === 'localhost') {
      return hostname.charAt(0).toUpperCase() + hostname.slice(1)
    }

    const parts = hostname.split('.').filter(Boolean)
    if (parts.length === 0) return ''
    let label = ''
    if (parts.length === 1) {
      label = parts[0]
    } else {
      label = parts[parts.length - 2]
    }
    if (!label) return ''
    return label.charAt(0).toUpperCase() + label.slice(1)
  } catch {
    return ''
  }
}

export function useSubscriptions() {
  const items = ref<SubscriptionRecord[]>([])
  const loading = ref(false)
  const saving = ref(false)
  const error = ref('')
  const page = ref(1)
  const pageSize = 50
  const total = ref(0)
  const searchText = ref('')
  const enabledOnly = ref(false)
  const pageCount = computed(() => Math.max(1, Math.ceil(total.value / pageSize)))

  const hasItems = computed(() => items.value.length > 0)
  const refreshingIDs = ref(new Set<string>())
  const togglingIDs = ref(new Set<string>())
  const settingPrimaryIDs = ref(new Set<string>())
  const rowErrors = ref<Record<string, string>>({})

  function clearRowError(id: string) {
    if (rowErrors.value[id]) {
      const copy = { ...rowErrors.value }
      delete copy[id]
      rowErrors.value = copy
    }
  }

  function setRowError(id: string, message: string) {
    rowErrors.value = { ...rowErrors.value, [id]: message }
  }

  const listRead = createLatestRequest<boolean>()
  if (getCurrentScope()) onScopeDispose(listRead.invalidate)

  async function setPrimary(subscription: SubscriptionRecord): Promise<boolean> {
    if (settingPrimaryIDs.value.has(subscription.id)) return false
    clearRowError(subscription.id)
    settingPrimaryIDs.value = new Set(settingPrimaryIDs.value).add(subscription.id)
    try {
      await api.patch(
        `/api/v1/subscriptions/${encodeURIComponent(subscription.id)}`,
        { is_primary: true },
        {
          headers: { 'If-Match': subscription.revision },
        }
      )
      toastStore.push({
        message: uiText('已设为主订阅', 'Primary subscription updated'),
        tone: 'success',
      })
      await reloadAfterMutation()
      return true
    } catch (cause) {
      const msg = displayText(cause instanceof Error ? cause.message : uiText('设置主订阅失败', 'Failed to set primary subscription'))
      setRowError(subscription.id, msg)
      toastStore.push({
        message: msg,
        tone: 'error',
      })
      await load().catch(() => {})
      throw cause
    } finally {
      const pending = new Set(settingPrimaryIDs.value)
      pending.delete(subscription.id)
      settingPrimaryIDs.value = pending
    }
  }

  const lastSyncedAt = ref('')
  const loadedQuery = ref('')
  function load(): Promise<boolean> {
    return readList()
  }

  function readList(force = false): Promise<boolean> {
    const params = {
      page: page.value, page_size: pageSize, search_text: searchText.value || undefined,
      ...(enabledOnly.value ? { enabled_only: true } : {}),
    }
    return listRead.run(JSON.stringify(params), async isCurrent => {
      loading.value = true
      try {
        const result = await api.get<Page<SubscriptionRecord>>('/api/v1/subscriptions', { params })
        if (!isCurrent()) return false
        if (!Array.isArray(result?.items) || !Number.isSafeInteger(result.total) || result.total < 0) {
          throw new Error(uiText('订阅源列表响应无效，请重试', 'Invalid subscription list response. Retry.'))
        }
        error.value = ''
        items.value = result.items
        total.value = result.total
        loadedQuery.value = JSON.stringify(params)
        lastSyncedAt.value = new Date().toISOString()
        for (const sub of result.items) {
          const receipt = refreshResults.value[sub.id]
          if (receipt) receipt.readbackPending = false
        }
        if (page.value > pageCount.value) {
          page.value = pageCount.value
          return load()
        }
        return true
      } catch (cause) {
        if (!isCurrent()) return false
        error.value = displayText(cause instanceof Error ? cause.message : uiText('加载订阅源列表失败', 'Failed to load subscriptions'))
        return false
      } finally {
        if (isCurrent()) loading.value = false
      }
    }, force)
  }

  async function setPage(nextPage: number) {
    page.value = Math.max(1, Math.min(pageCount.value, nextPage))
    items.value = []
    lastSyncedAt.value = ''
    error.value = ''
    return load()
  }

  async function search(value: string, onlyEnabled = enabledOnly.value) {
    searchText.value = value.trim()
    enabledOnly.value = onlyEnabled
    total.value = 0
    page.value = 1
    items.value = []
    lastSyncedAt.value = ''
    error.value = ''
    return load()
  }

  async function reloadAfterMutation() {
    const ok = await readList(true)
    if (!ok && error.value) {
      toastStore.push({
        message: uiText(`操作已完成，但刷新列表失败: ${error.value}`, `The change succeeded, but reloading the list failed: ${error.value}`),
        tone: 'warning',
      })
    }
    return ok
  }

  async function save(draft: SubscriptionDraft, current?: SubscriptionRecord): Promise<boolean> {
    if (saving.value) return false
    saving.value = true
    try {
      if (current) {
        await api.patch(`/api/v1/subscriptions/${encodeURIComponent(current.id)}`, subscriptionPatchPayload(draft, current.source_kind === 'manual'), {
          headers: { 'If-Match': current.revision },
        })
        toastStore.push({ message: uiText('订阅源已更新', 'Subscription updated'), tone: 'success' })
      } else {
        await api.post('/api/v1/subscriptions', draft)
        toastStore.push({ message: uiText('订阅源已添加', 'Subscription added'), tone: 'success' })
      }
      await reloadAfterMutation()
      return true
    } catch (cause) {
      toastStore.push({ message: displayText(cause instanceof Error ? cause.message : uiText('保存订阅源失败', 'Failed to save subscription')), tone: 'error' })
      throw cause
    } finally {
      saving.value = false
    }
  }

  async function remove(subscription: SubscriptionRecord): Promise<{ ok: boolean; error?: string }> {
    try {
      await api.delete(`/api/v1/subscriptions/${encodeURIComponent(subscription.id)}`)
    } catch (cause) {
      const msg = displayText(cause instanceof Error ? cause.message : uiText('删除订阅源失败', 'Failed to delete subscription'))
      toastStore.push({ message: msg, tone: 'error' })
      return { ok: false, error: msg }
    }

    // Immediately remove successfully deleted ID and adjust total to eliminate old row
    // and prevent repeated DELETE attempts even if subsequent reload fails
    items.value = items.value.filter((s) => s.id !== subscription.id)
    total.value = Math.max(0, total.value - 1)

    toastStore.push({ message: uiText('订阅源已删除', 'Subscription deleted'), tone: 'success' })
    clearRowError(subscription.id)

    const reloadOk = await readList(true)
    if (!reloadOk && error.value) {
      toastStore.push({
        message: uiText(`订阅源已删除，但刷新列表失败: ${error.value}`, `Subscription deleted, but reloading the list failed: ${error.value}`),
        tone: 'warning',
      })
    }

    return { ok: true }
  }

  const refreshResults = ref<Record<string, { summary?: ReconcileSummary; message: string; tone: 'success' | 'warning' | 'error'; readbackPending: boolean }>>({})
  async function refresh(subscription: SubscriptionRecord) {
    if (refreshingIDs.value.has(subscription.id) || subscription.refresh_activity?.state === 'running') return
    clearRowError(subscription.id)
    refreshingIDs.value = new Set(refreshingIDs.value).add(subscription.id)
    try {
      const summary = await api.post<ReconcileSummary>(`/api/v1/subscriptions/${encodeURIComponent(subscription.id)}/refresh`, undefined, {
        headers: { 'Idempotency-Key': generateUUID() },
      })
      const known = summary && ['success', 'partial', 'failed'].includes(summary.outcome)
        && [summary.parsed_count, summary.valid_count].every(n => Number.isSafeInteger(n) && n >= 0)
        && [summary.error_count, summary.filtered_count, summary.notices_count, summary.conflicts_count].every(isRefreshCount)
      const tone = !known || summary.outcome === 'partial' ? 'warning' : summary.outcome === 'failed' ? 'error' : 'success'
      const categoryNote = known ? refreshCategoryNote(summary) : ''
      const message = !known
        ? uiText('拉取请求已返回，结果尚无法确认；请重新读取状态，不要自动重发。', 'The fetch request returned but its result is unconfirmed. Reload status; do not automatically resubmit.')
        : summary.outcome === 'partial'
          ? uiText(`部分来源条目已采用：解析 ${summary.parsed_count}，有效 ${summary.valid_count}，解析拒绝 ${summary.error_count ?? '未知'}，按配置过滤 ${summary.filtered_count ?? '未知'}${categoryNote}。`, `Partial source applied: ${summary.parsed_count} parsed, ${summary.valid_count} valid, ${summary.error_count ?? 'unknown'} parser-rejected, ${summary.filtered_count ?? 'unknown'} filtered by configuration${categoryNote}.`)
          : summary.outcome === 'failed'
            ? uiText('拉取失败，仍使用上次拉取的内容。', 'Fetch failed; still using the previously fetched content.')
            : uiText(`来源已采用：解析 ${summary.parsed_count}，有效 ${summary.valid_count}${categoryNote}。`, `Source applied: ${summary.parsed_count} parsed, ${summary.valid_count} valid${categoryNote}.`)
      refreshResults.value[subscription.id] = { summary: known ? summary : undefined, message, tone, readbackPending: true }
      toastStore.push({ message, tone })
      if (await reloadAfterMutation()) refreshResults.value[subscription.id]!.readbackPending = false
    } catch (cause) {
      const reason = cause instanceof ApiError ? fetchFailureMessage(cause.details, cause.code) : ''
      const message = reason || uiText('请求未确认；先读取状态以确认服务端结果，不会自动重发拉取。', 'Request unconfirmed. Read status to establish the server result; the fetch is not automatically repeated.')
      refreshResults.value[subscription.id] = { message, tone: reason ? 'error' : 'warning', readbackPending: true }
      toastStore.push({ message, tone: 'error' })
      await readList(true).catch(() => {})
    } finally {
      const pending = new Set(refreshingIDs.value)
      pending.delete(subscription.id)
      refreshingIDs.value = pending
    }
  }

  async function toggle(subscription: SubscriptionRecord): Promise<boolean> {
    if (togglingIDs.value.has(subscription.id)) return false
    clearRowError(subscription.id)
    togglingIDs.value = new Set(togglingIDs.value).add(subscription.id)
    try {
      await api.patch(
        `/api/v1/subscriptions/${encodeURIComponent(subscription.id)}`,
        { enabled: !subscription.enabled },
        {
          headers: { 'If-Match': subscription.revision },
        }
      )
      toastStore.push({
        message: !subscription.enabled ? uiText('订阅源已启用', 'Subscription enabled') : uiText('订阅源已停用', 'Subscription disabled'),
        tone: 'success',
      })
      await reloadAfterMutation()
      return true
    } catch (cause) {
      const msg = displayText(cause instanceof Error ? cause.message : uiText('切换订阅状态失败', 'Failed to change subscription status'))
      setRowError(subscription.id, msg)
      toastStore.push({
        message: msg,
        tone: 'error',
      })
      await load().catch(() => {})
      throw cause
    } finally {
      const pending = new Set(togglingIDs.value)
      pending.delete(subscription.id)
      togglingIDs.value = pending
    }
  }

  return {
    items,
    loading,
    saving,
    error,
    total,
    page,
    pageSize,
    pageCount,
    searchText,
    enabledOnly,
    setPage,
    search,
    hasItems,
    lastSyncedAt,
    loadedQuery,
    refreshingIDs,
    refreshResults,
    togglingIDs,
    settingPrimaryIDs,
    rowErrors,
    clearRowError,
    load,
    save,
    remove,
    refresh,
    toggle,
    setPrimary,
  }
}

export function isFormatErrorEntry(entry: SubscriptionEntryDTO): boolean {
  return entry.entry_kind === 'format_error' || entry.effective_kind === 'format_error'
}

export function useSubscriptionEntries() {
  const entries = ref<SubscriptionEntryDTO[]>([])
  const loading = ref(false)
  const error = ref('')
  const total = ref(0)
  const entryErrors = ref<Record<string, string>>({})
  const pendingKeys = ref(new Set<string>())
  const pendingOperations = new Map<string, symbol>()
  let activeSubscriptionId = ''
  let selectionSequence = 0
  let loadSequence = 0

  function isOverriding(subscriptionId: string, entryId: string) {
    return pendingKeys.value.has(JSON.stringify([subscriptionId, entryId]))
  }

  function resetEntries() {
    ++selectionSequence
    ++loadSequence
    activeSubscriptionId = ''
    entries.value = []
    total.value = 0
    error.value = ''
    entryErrors.value = {}
    pendingOperations.clear()
    pendingKeys.value = new Set()
    loading.value = false
  }

  async function loadEntries(subscriptionId: string) {
    if (activeSubscriptionId !== subscriptionId) {
      resetEntries()
      activeSubscriptionId = subscriptionId
    }
    const sequence = ++loadSequence
    loading.value = true
    error.value = ''
    try {
      const res = await api.get<SubscriptionEntriesResponse>(
        `/api/v1/subscriptions/${encodeURIComponent(subscriptionId)}/entries`
      )
      if (sequence !== loadSequence) return
      entries.value = res?.items ?? []
      total.value = res?.total ?? entries.value.length
    } catch (cause) {
      if (sequence !== loadSequence) return
      error.value = displayText(cause instanceof Error ? cause.message : uiText('加载来源条目失败', 'Failed to load source entries'))
    } finally {
      if (sequence === loadSequence) loading.value = false
    }
  }

  async function setOverride(
    subscriptionId: string,
    entryId: string,
    userKindOverride: EntryKind | null,
    reason?: string
  ): Promise<SubscriptionEntryDTO | null> {
    const entry = entries.value.find((item) => item.entry_id === entryId)
    if (activeSubscriptionId !== subscriptionId || !entry || isFormatErrorEntry(entry) || userKindOverride === 'format_error' || isOverriding(subscriptionId, entryId)) return null
    const key = JSON.stringify([subscriptionId, entryId])
    const operation = Symbol(key)
    const selection = selectionSequence
    pendingOperations.set(key, operation)
    pendingKeys.value = new Set(pendingKeys.value).add(key)
    const nextErrors = { ...entryErrors.value }
    delete nextErrors[entryId]
    entryErrors.value = nextErrors
    try {
      const payload: EntryOverridePayload = { user_kind_override: userKindOverride }
      if (reason) payload.reason = reason
      const updated = await api.post<SubscriptionEntryDTO>(
        `/api/v1/subscriptions/${encodeURIComponent(subscriptionId)}/entries/${encodeURIComponent(entryId)}/override`,
        payload
      )
      if (updated && selection === selectionSequence && activeSubscriptionId === subscriptionId) {
        const idx = entries.value.findIndex((item) => item.entry_id === entryId)
        if (idx !== -1) entries.value[idx] = updated
      }
      toastStore.push({ message: uiText('分类覆盖已生效', 'Classification override saved'), tone: 'success' })
      return updated
    } catch (cause) {
      const message = displayText(cause instanceof Error ? cause.message : uiText('更新分类覆盖失败', 'Failed to update classification override'))
      if (selection === selectionSequence && activeSubscriptionId === subscriptionId) {
        entryErrors.value = { ...entryErrors.value, [entryId]: message }
      }
      toastStore.push({ message, tone: 'error' })
      throw cause
    } finally {
      if (pendingOperations.get(key) === operation) {
        pendingOperations.delete(key)
        const pending = new Set(pendingKeys.value)
        pending.delete(key)
        pendingKeys.value = pending
      }
    }
  }

  return {
    entries,
    loading,
    error,
    total,
    entryErrors,
    isOverriding,
    resetEntries,
    loadEntries,
    setOverride,
  }
}
