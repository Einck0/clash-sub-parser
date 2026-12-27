import { locale, t } from '@/locale'

export const kinds = ['baseline','geo','streaming','ai','ip_risk','speed']
export const runStates = ['queued','running','succeeded','failed','cancelled','expired']
export const itemStates = ['pending','queued','running','completed','skipped','failed','cancelled','expired']
export const verdicts = ['available','restricted','unknown','error','abnormal','skipped','stale']
export const active = (state: string) => ['pending','queued','running'].includes(state)

const labels: Record<string,[string,string]> = {
  baseline:['连通性','Connectivity'], geo:['出口地区','Exit region'], streaming:['流媒体','Streaming'],
  ai:['AI 服务','AI services'], ip_risk:['IP 风险','IP risk'], speed:['测速','Speed'],
  pending:['待调度','Pending'], queued:['排队中','Queued'], running:['检测中','Running'], probing:['检测中','Probing'],
  succeeded:['执行完成','Finished'], failed:['执行失败','Failed'], cancelled:['已取消','Cancelled'], expired:['已超时','Expired'],
  completed:['已执行','Completed'], skipped:['已跳过','Skipped'], error:['检测失败','Check failed'], available:['可用','Available'],
  restricted:['受限','Restricted'], abnormal:['异常','Abnormal'], stale:['已失效','Stale'], unknown:['未知','Unknown'],
  healthy:['健康','Healthy'], unhealthy:['不可用','Unhealthy'], untested:['未测','Untested'], degraded:['降级','Degraded'],
  manual:['手动','Manual'], periodic:['周期','Periodic'], scheduled:['定时','Scheduled'],
  residential:['住宅 / 家宽','Residential'], datacenter:['数据中心 / 机房','Data center'], mobile:['移动','Mobile'], business:['企业','Business'],
  low:['低','Low'], medium:['中','Medium'], high:['高','High'], critical:['严重','Critical'],
  allow:['允许','Allow'], review:['复核','Review'], block:['阻止','Block'],
  missing:['没有风险观测','No risk observation'], invalid_revision:['连接版本不匹配','Connection revision mismatch'],
  invalid_time:['观测时间无效','Invalid observation time'], invalid_class:['无有效分类','No valid classification'],
  inactive:['节点未激活','Inactive node'], out_of_inventory:['不在启用订阅的有效范围内','Outside enabled inventory'],
  supported:['支持','Supported'], unsupported:['不支持','Unsupported'], format_error:['格式错误','Invalid format'],
  eligible:['可探测','Eligible'], not_executed:['未执行','Not executed'], detection_failed:['检测失败','Check failed'],
}
export function label(key?:string) {
  if (!key) return '—'
  return Object.hasOwn(labels, key) ? t(...labels[key]) : key
}
export function options(keys:string[]) { return keys.map(value => ({ value, label: label(value) })) }
export function date(raw?:string|null) {
  if (!raw || raw.startsWith('0001-') || !Number.isFinite(Date.parse(raw))) return '—'
  return new Date(raw).toLocaleString(locale.value, { hour12:false })
}

export interface Progress {
  total:number; pending:number; queued:number; running:number; completed:number
  skipped:number; failed:number; cancelled:number; expired:number
}
export interface Run {
  id:string; source:string; state:string; created_at:string; updated_at:string; kinds:string[]; deadline_at:string
  target_node_count:number; progress_available:boolean; progress?:Progress; failure_reason?:string; execution_note?:string
}
export interface Batch {
  id:string; state:string; created_at:string; generation:number; window_at:string; run_ids:string[]; redacted_error?:string
  counts:{total_nodes:number; dispatched_runs:number; completed_runs:number; skipped_nodes:number}
}
export interface Check {
  verdict:string; reason?:string; status_code?:number; evidence_scope?:string; failure_stage?:string
  latency_ms?:number; region?:string; exit_region?:string; sub_tier?:string; summary?:string; checks?:Record<string,Check>
}
export interface Item {
  id:string; state:string; kind:string; node_logical_id:string; connection_revision?:number
  reason?:string; observation_reason?:string; result_error?:string; verdict?:string; observation_id?:string
  platforms?:Record<string,Check>; started_at?:string; finished_at?:string
}
export interface Observation {
  id:string; node_logical_id:string; probe_run_id:string; kind:string; verdict:string; observed_at:string; latency_ms:number
  redacted_summary:string; connection_revision?:number; region?:string; throughput?:number; risk_score?:string
  network_class?:string; risk_source?:{provider:string;schema_version:string}; platforms?:Record<string,Check>
  attempt?:{ executed:boolean; reason:string; category:string; failure_stage?:string; status:number; engine:string
    dns?:{source:string;node_source?:string;bootstrap_source?:string;state:string;settings_revision:number}
    dns_query?:{ stage?:string;code?:string;observed?:{stage:string;method:string;code:string;count:number}[] } }
}
export interface Pool {
  inventory_total:number; candidate_total:number; total_count:number; probing_count:number; queued_waiting_count:number
  healthy_count:number; degraded_count:number; unavailable_count:number; untested_count:number; undetermined_count:number
}
export const base = '/api/v1/probes'
export function planSize(count:number, requested:string[]) {
  // The producer always adds baseline, including for a speed-only request.
  return count * new Set(['baseline', ...requested]).size
}
export function buildRun(ids:string[], requested:string[], manualSpeed:boolean) {
  const targets = [...new Set(ids)]
  const checks = [...new Set(requested)]
  if (!targets.length || targets.some(id => !id || id.trim() !== id) || !checks.length || checks.some(k => !kinds.includes(k))) throw Error('invalid_probe_target')
  if (manualSpeed && (ids.length !== 1 || checks.length !== 1 || checks[0] !== 'speed')) throw Error('invalid_speed_target')
  if (planSize(targets.length,checks) > 10000) throw Error('probe_plan_too_large')
  return {target:'selected', node_logical_ids:targets, kinds:checks, manual_speed:manualSpeed}
}
