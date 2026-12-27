<script setup lang="ts">
import { onMounted, onUnmounted, reactive, ref } from 'vue'
import { api, errorText, type Query } from '@/api/client'
import { locale, t } from '@/locale'
import { Notice, PageHeader } from '@/ui'

interface Row { id: string; name: string; status?: string }
interface Reading {
  busy: boolean
  error?: unknown
  count?: number
  rows: Row[]
  checked?: Date
}
interface Result {
  total?: number
  status?: string
  items?: {
    logical_id?: string; display_name?: string; health_status?: string
    id?: string; name?: string; last_attempt?: { outcome: string } | null
  }[]
}
const health = ['unhealthy', 'unknown', 'healthy'] as const
const resources = ['subscriptions','nodes','active','policy','rules'] as const
type Key = typeof health[number] | typeof resources[number] | 'service'
const fields: Record<Key, [string, string]> = {
  service: ['管理服务','Management service'], subscriptions: ['订阅','Subscriptions'],
  nodes: ['启用订阅中的节点','Nodes in enabled subscriptions'], active: ['活跃节点','Active nodes'],
  policy: ['策略组','Policy groups'], rules: ['规则','Rules'],
  unhealthy: ['异常','Unhealthy'], unknown: ['未知','Unknown'], healthy: ['健康','Healthy'],
}
const requests: Record<Key, [string, Query?]> = {
  service: ['/healthz'],
  subscriptions: ['/api/v1/subscriptions', { page: 1, page_size: 5 }],
  policy: ['/api/v1/policies/groups', { page: 1, page_size: 1 }],
  rules: ['/api/v1/policies/rules', { page: 1, page_size: 1 }],
  nodes: ['/api/v1/nodes', nodes()],
  active: ['/api/v1/nodes', nodes({ active_only: true })],
  unhealthy: ['/api/v1/nodes', nodes({ health_status: 'unhealthy', page_size: 3 })],
  unknown: ['/api/v1/nodes', nodes({ health_status: 'unknown', page_size: 3 })],
  healthy: ['/api/v1/nodes', nodes({ health_status: 'healthy' })],
}
function nodes(params?: Query) { return { scope: 'enabled_subscriptions', page: 1, page_size: 1, ...params } }
const keys = Object.keys(requests) as Key[]
const readings = reactive(Object.fromEntries(keys.map(key => {
  const state: Reading = { busy: true, rows: [] }
  return [key, state] as const
})) as Record<Key, Reading>)
const running = new Map<Key, AbortController>()
const refreshing = ref(false)
function display(key: Key) {
  const { count, busy, error } = readings[key]
  if (count !== undefined) return count.toLocaleString(locale.value)
  if (busy) return t('加载中…','Loading…')
  return error ? t('失败','Failed') : t('未知','Unknown')
}
function rows(key: Key, result: Result): Row[] {
  if (!Array.isArray(result?.items)) return []
  if (key === 'subscriptions') return result.items.flatMap(item => item?.id ? [{
    id: item.id, name: item.name || item.id, status: item.last_attempt?.outcome,
  }] : [])
  if (key !== 'unhealthy' && key !== 'unknown') return []
  return result.items.flatMap(item => item?.logical_id && item.health_status === key ? [{
    id: item.logical_id, name: item.display_name || item.logical_id,
  }] : [])
}
async function read(key: Key) {
  running.get(key)?.abort()
  const controller = new AbortController()
  running.set(key, controller)
  const timer = window.setTimeout(() => controller.abort(), 15000)
  const target = readings[key]
  target.busy = true
  const [path, params] = requests[key]
  try {
    const result = await api.get<Result>(path, { params, signal: controller.signal })
    if (running.get(key) !== controller) return
    if (key === 'service' && result?.status !== 'ok') throw new Error('Liveness not confirmed')
    const count = result?.total
    if (key !== 'service' && (typeof count !== 'number' || !Number.isSafeInteger(count) || count < 0)) {
      throw new Error('Invalid total')
    }
    target.count = count
    target.rows = rows(key, result)
    target.checked = new Date()
    target.error = undefined
  } catch (error) {
    if (running.get(key) === controller) target.error = error
  } finally {
    window.clearTimeout(timer)
    if (running.get(key) === controller) {
      target.busy = false
      running.delete(key)
    }
  }
}
async function refresh() {
  refreshing.value = true
  await Promise.all(keys.map(read))
  refreshing.value = false
}
function attempt(value?: string) {
  if (value === 'success') return t('成功','Succeeded')
  if (value === 'partial') return t('部分成功','Partial')
  if (value === 'failed') return t('失败','Failed')
  return t('无结果','No result')
}
onMounted(refresh)
onUnmounted(() => {
  for (const controller of running.values()) controller.abort()
  running.clear()
})
</script>

<template>
  <PageHeader :title="t('概览','Overview')">
    <button type="button" class="primary refresh" :disabled="refreshing" @click="refresh">
      {{ refreshing ? t('刷新中…','Refreshing…') : t('刷新','Refresh') }}
      <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 11A8 8 0 1 1 5 16M4 4v7h7"/></svg>
    </button>
  </PageHeader>
  <div class="service" role="status">
    <strong>{{ t(...fields.service) }}</strong>
    <span v-if="readings.service.error" class="failed">{{ t('连接检查失败','Connection check failed') }}</span>
    <span v-else-if="readings.service.checked" class="healthy">{{ t('在线','Online') }}</span>
    <span v-else>{{ t('检查中…','Checking…') }}</span>
    <span v-if="readings.service.checked" class="muted">{{ t('上次响应','Last response') }} {{ readings.service.checked.toLocaleTimeString(locale) }}</span>
    <button v-if="readings.service.error" type="button" class="ghost" :disabled="readings.service.busy" @click="read('service')">{{ t('重试','Retry') }}</button>
  </div>
  <div class="overview">
    <section>
      <h2>{{ t('节点健康','Node health') }}</h2>
      <p class="muted">{{ t('仅统计启用的订阅。按当前连接的探测结果分类。','Enabled subscriptions only. Results reflect the current connection.') }}</p>
      <div v-for="key in health" :key="key" class="reading">
        <RouterLink class="result-link" :to="{ name: 'nodes', query: { health_status: key } }">
          <svg viewBox="0 0 24 24" :class="key" aria-hidden="true">
            <circle cx="12" cy="12" r="9"/>
            <path v-if="key === 'unhealthy'" d="M8 8l8 8m0-8-8 8"/>
            <path v-else-if="key === 'unknown'" d="M9 9a3 3 0 1 1 4 3l-1 2m0 2v2"/>
            <path v-else d="m7 12 3 3 7-7"/>
          </svg>
          <span>{{ t(...fields[key]) }}</span><span class="mono">{{ display(key) }}</span>
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 12h17m-7-7 7 7-7 7"/></svg>
        </RouterLink>
        <Notice v-if="readings[key].error" tone="error" @retry="read(key)">
          {{ readings[key].checked ? t('显示上次结果。','Showing previous results.') : '' }} {{ errorText(readings[key].error) }}
        </Notice>
        <div v-if="readings[key].rows.length" class="examples">
          <RouterLink v-for="row in readings[key].rows" :key="row.id" :to="{name:'nodes-detail',params:{id:row.id}}">{{ row.name }}</RouterLink>
        </div>
      </div>
      <p class="muted footnote">{{ t('未知不表示故障，可能尚未探测或没有当前证据。','Unknown is not a failure. A probe may not have run, or current evidence is missing.') }}</p>
      <RouterLink class="ghost" to="/probes">{{ t('查看探测任务','View probe jobs') }}</RouterLink>
    </section>
    <section>
      <h2>{{ t('资源与配置','Resources and configuration') }}</h2>
      <div v-for="key in resources" :key="key" class="reading">
        <RouterLink class="result-link" :to="key === 'active' ? '/nodes?active_only=true' : `/${key}`">
          <span>{{ t(...fields[key]) }}</span><span class="mono">{{ display(key) }}</span>
        </RouterLink>
        <Notice v-if="readings[key].error" tone="error" @retry="read(key)">
          {{ readings[key].checked ? t('显示上次结果。','Showing previous results.') : '' }} {{ errorText(readings[key].error) }}
        </Notice>
      </div>
      <RouterLink class="ghost" to="/publications">{{ t('查看发布','View publications') }}</RouterLink>
    </section>
    <section v-if="readings.subscriptions.rows.length" class="sources">
      <h2>{{ t('订阅刷新','Subscription refresh') }}</h2>
      <p class="muted">{{ t('列表前五项的最近一次尝试，不代表已采用的配置。','Last attempt for the first five subscriptions, not necessarily the applied configuration.') }}</p>
      <p v-if="readings.subscriptions.error" class="failed">{{ t('显示上次结果。','Showing previous results.') }}</p>
      <RouterLink v-for="row in readings.subscriptions.rows" :key="row.id" class="result-link" :to="{name:'subscriptions-detail',params:{id:row.id}}">
        <span>{{ row.name }}</span><span :class="{failed:row.status==='failed'}">{{ attempt(row.status) }}</span>
      </RouterLink>
    </section>
  </div>
</template>

<style scoped>
.refresh { min-width: 136px; justify-content: space-between; }
.service { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; background: var(--surface); min-height: 48px; padding: 4px 16px; }
.service .muted { margin-inline-start: auto; }
.overview { display: grid; gap: 32px; margin-top: 32px; grid-template-columns: minmax(0, 3fr) minmax(0, 2fr); }
.overview section { min-width: 0; }
h2 { margin-bottom: 12px; }
h2 + p { margin-bottom: 16px; }
.footnote { margin-top: 16px; }
.reading, .sources .result-link { border-top: 1px solid var(--line); }
.result-link { display: flex; align-items: center; gap: 12px; min-height: 52px; padding: 8px; text-decoration: none; }
.result-link:hover { background: var(--surface); text-decoration: underline; }
.result-link > span:first-of-type { flex: 1; min-width: 0; color: var(--text); }
.result-link .mono { font-size: 1rem; }
.examples { display: flex; flex-wrap: wrap; column-gap: 24px; padding: 0 8px 8px 38px; }
.examples a { display: flex; align-items: center; min-height: 44px; max-width: 100%; }
.unhealthy, .failed { color: var(--danger); }
.unknown { color: var(--muted); }
.healthy { color: var(--success); }
.sources { grid-column: 1 / -1; }
@media (max-width: 799px) { .overview { grid-template-columns: minmax(0,1fr); } }
@media (max-width: 480px) { .service .muted { width: 100%; } .service { padding-block: 10px; } }
</style>
