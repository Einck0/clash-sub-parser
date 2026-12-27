import { computed, onScopeDispose, ref } from 'vue'
import { useRoute, useRouter, type LocationQuery } from 'vue-router'
import { session } from '@/features/auth/session'
import { api, ApiError, errorText } from '@/api/client'
import { locale, t } from '@/locale'
import { complete } from '../probes/reads'

export const root = '/api/v1/subscriptions'
export function path(id:string) { return `${root}/${encodeURIComponent(id)}` }
export interface Attempt {
  fetch_id:string; outcome:'success'|'partial'|'failed'; finished_at?:string; started_at?:string; refreshed_at?:string
  reason_code?:string; http_status?:number; parsed_count:number; valid_count:number; error_count:number|null
  filtered_count:number|null; notices_count:number|null; conflicts_count:number|null; source_revision?:string
}
export interface Rules {
  cron_schedule?:string; probe_policy?:{mode:string;interval_seconds?:number}
  rename_rules?:{pattern:string;replace:string}[];filter_rules?:{type:string;pattern:string}[]
}
type Usage=Partial<Record<'upload'|'download'|'total'|'expire',number>>
function usageFields(value:unknown) {
  const result:Usage={}
  const entries=typeof value==='string'?value.split(';').map(token=>token.split('=')):value && typeof value==='object'?Object.entries(value):[]
  const seen=new Set<string>()
  for(const [field,raw,...extra] of entries) {
    const key=String(field).trim().toLowerCase()
    if(key!=='upload'&&key!=='download'&&key!=='total'&&key!=='expire') continue
    if(seen.has(key)) {delete result[key];continue}
    seen.add(key)
    const text=String(raw).trim(), number=Number(text)
    if(extra.length || !/^\d+$/.test(text) || !Number.isSafeInteger(number) || (key==='expire' && (!number||number>8640000000000))) continue
    result[key]=number
  }
  return result
}
export interface Source {
  usage?:Usage
  id:string; name:string; source_kind:'manual'|'remote'; revision:string; enabled:boolean; is_primary:boolean; prefix?:string
  last_attempt:Attempt|null; applied_snapshot:Attempt|null; refresh_activity?:{state:string;origin?:string;started_at?:string}
  node_count:number;source_node_count:number;config:Rules
  refresh_policy:{interval_seconds:number;timeout_seconds:number;max_response_bytes:number;fetch_route:string;user_agent_policy:string}
}
// Do not retain address, raw upstream userinfo, or free-form fetch diagnostics in view state.
function safeSource(row:Source):Source {
  const {id,name,source_kind,revision,enabled,is_primary,prefix,last_attempt,applied_snapshot,refresh_activity,node_count,source_node_count,config,refresh_policy}=row
  const usage=usageFields(row.usage??(row as {userinfo?:unknown}).userinfo)
  return {id,name,source_kind,revision,enabled,is_primary,prefix,last_attempt,applied_snapshot,refresh_activity,node_count,source_node_count,config,refresh_policy,usage}
}
export async function readSource(id:string,signal:AbortSignal) {
  return safeSource(await api.get<Source>(path(id),{signal}))
}
export async function allSources(signal:AbortSignal) {
  return (await complete<Source>(root,signal,s=>s.id)).map(safeSource)
}
// Early feedback only; the repository must also guard concurrent binding changes.
export async function checkReferences(id:string,signal:AbortSignal) {
  const result=await api.get<{bindings:{target_type:string;target_id:string;enabled:boolean}[]}>('/api/v1/proxy-chains',{signal})
  if (signal.aborted) throw signal.reason
  if (result.bindings.some(b=>b.enabled && b.target_type==='subscription' && b.target_id===id)) {
    throw new ApiError(409,'subscription_chain_referenced','')
  }
}
export function intentKey() {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)),b=>b.toString(16).padStart(2,'0')).join('')
}
export function sourceType(kind:string) { return kind==='manual'?t('手动 HTTP','Manual HTTP'):t('远程','Remote') }
export function outcome(kind?:string) {
  if (kind==='success') return t('成功','Success')
  if (kind==='partial') return t('部分成功','Partial success')
  if (kind==='failed') return t('失败','Failed')
  return t('未尝试','Not attempted')
}
export function when(value?:string) {
  if (!value || !Number.isFinite(Date.parse(value))) return '—'
  return new Date(value).toLocaleString(locale.value,{dateStyle:'short',timeStyle:'medium'})
}
const safeCodes = new Set('http_error network_error connection_refused network_timeout fetch_timeout dns_resolution_failed proxy_dns_resolution_failed tls_handshake_timeout tls_handshake_failed tls_certificate_failed fetch_proxy_required invalid_proxy_url invalid_user_agent invalid_url unsupported_scheme invalid_redirect too_many_redirects ssrf_blocked proxy_ssrf_blocked response_too_large read_error decompression_failed empty_subscription_content empty_subscription parse_failed no_valid_nodes filtered_all fetch_failed'.split(' '))
export function diagnostic(value:unknown) {
  const {reason_code:code,http_status:status}=(value??{}) as Partial<Attempt>
  if (!code || !safeCodes.has(code)) return ''
  if (code==='http_error' && typeof status==='number' && Number.isInteger(status) && status>=100 && status<=599) return `HTTP ${status} · ${t('检查上游服务与订阅有效期。','Check the upstream service and subscription expiry.')}`
  if (code==='filtered_all') return t('所有节点均被过滤。请核对包含和排除规则。','All entries were filtered. Review include and exclude rules.')
  if (['empty_subscription_content','empty_subscription','parse_failed','no_valid_nodes'].includes(code)) return `${code} · ${t('检查内容格式与条目诊断。','Review the format and entry diagnostics.')}`
  return `${code} · ${t('检查地址、网络和抓取设置。','Check the address, network and fetch settings.')}`
}
export function explain(error:unknown) {
  if (error instanceof ApiError) {
    const code=error.code
    if (code==='subscription_chain_referenced') return t('代理链正在引用该来源，请先修复绑定。','Update the proxy chain referencing this source first.')
    if (code==='subscription_refresh_in_progress') return t('此来源已在抓取，请稍后重读。','A fetch is running. Reload shortly.')
    if (code==='subscription_refresh_busy') return t('抓取任务已满，请稍后再试。','Fetch capacity reached. Try again later.')
    if (code==='invalid_cron_schedule') return t('请检查五段定时表达式。','Check the five-field cron schedule.')
    if (code==='invalid_user_agent') return t('客户端标识无效，请勿填写地址或凭据。','Invalid User-Agent. Do not include URLs or credentials.')
    if (code==='subscription_revision_conflict'||code==='subscription_refresh_conflict') return t('抓取时配置或内容发生变化，请重读核对。','Configuration or content changed during the fetch. Reload to compare.')
    const reason=diagnostic(error.details)
    if (reason) return reason
  }
  return errorText(error)
}
export function useLifetime() {
  const control=new AbortController()
  onScopeDispose(()=>control.abort())
  return {signal:control.signal, current:(generation:number)=>!control.signal.aborted && generation===session.generation}
}
export function values(value:LocationQuery[string]) {
  return [...new Set((Array.isArray(value)?value:[value]).filter((item):item is string=>!!item))]
}
export function useFilters() {
  const route=useRoute(), router=useRouter()
  function set(key:string,value:string|string[]|undefined) {
    void router.replace({query:{...route.query,page:undefined,[key]:value?.length?value:undefined}})
  }
  function many(key:string) { return computed({get:()=>values(route.query[key]),set:(v:string[])=>set(key,[...new Set(v)])}) }
  function one(key:string) { return computed({get:()=>values(route.query[key])[0]??'',set:(v:string)=>set(key,v)}) }
  const search=one('q'), searchError=ref(false)
  function find(event:Event) {
    const text=(event.target as HTMLInputElement).value.trim()
    searchError.value=/:\/\/|[@?=&]|\bbearer\s/i.test(text)
    if (!searchError.value) search.value=text
  }
  const page=computed(()=>Math.max(1,parseInt(String(route.query.page),10)||1))
  return {many,one,search,find,searchError,page,go:(n:number)=>set('page',String(n)),reset:()=>{searchError.value=false;void router.replace({query:{}})}}
}
