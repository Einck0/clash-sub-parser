import type { Check, Observation } from '../probes/tasks'

export interface Capability {
  verdict:string; observed_at:string; stale:boolean; stale_reason?:string; reason?:string; summary?:string; latency_ms?:number
  executed?:boolean; failure_stage?:string; region?:string; sub_tier?:string; throughput?:number; risk_score?:string
  risk_source?:{provider:string;schema_version:string}; anonymizer_traits?:string[]; platforms?:Record<string,Check>
  previous_speed?:{throughput:number;observed_at:string;connection_revision?:number;stale_reason?:string}
}
export interface NodeRow {
  logical_id:string; display_name:string; protocol:string; server?:string; port?:number; connection_revision?:number
  credentials?:Record<string,unknown>; active:boolean; updated_at:string; health_status:string; latency_ms?:number
  probe_state:string; probe_eligibility:{eligible:boolean;reason:string}; capabilities?:Record<string,Capability>
  network_class:string; network_class_reason?:string; sources?:{subscription_id:string}[]
  ip_risk_summary?:{status:string;provider:string;risk_band:string;decision:string;reason_code:string;observed_at:string;expires_at:string}
  target_compatibility:Record<string,{status:string;diagnostics?:{code:string;message:string}[]}>
}
export interface Detail {node:NodeRow}
export const classes = ['residential','datacenter','mobile','business','unknown']
// The projection, not the score, provider policy, previous observation or traits,
// carries the server's connection-revision and observation-time decision.
export function networkClass(node:NodeRow) {
  return classes.includes(node.network_class) ? node.network_class : 'unknown'
}
export function currentLatency(node:NodeRow) {
  const baseline = node.capabilities?.baseline
  if (!baseline || baseline.stale || baseline.verdict !== 'available' || baseline.executed === false) return
  const value = baseline.latency_ms ?? node.latency_ms
  if (value != null && Number.isFinite(value) && value > 0) return value
}

export function knownRevision(node:NodeRow) {
  return Number.isSafeInteger(node.connection_revision) && (node.connection_revision ?? 0) > 0
}

// This page mixes kinds and connection revisions. Never substitute a historical
// measurement for the inventory projection, even if it is the newest point.
export function latencyPoints(node:NodeRow, items:Observation[]) {
  if (!knownRevision(node)) return []
  const points:{time:number;ms:number}[] = []
  const now = Date.now()
  for (const item of items) {
    if (item.node_logical_id !== node.logical_id || item.connection_revision !== node.connection_revision ||
      item.kind !== 'baseline' || item.verdict !== 'available' || item.attempt?.executed === false ||
      !Number.isFinite(item.latency_ms) || item.latency_ms <= 0) continue
    // The API emits RFC3339. Date.parse alone accepts numeric strings and
    // silently rolls dates such as February 30 into the next month.
    const day = item.observed_at?.slice(0,10)
    if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/.test(item.observed_at)) continue
    const time = Date.parse(item.observed_at)
    if (time > 0 && time <= now && new Date(day).toISOString().startsWith(day)) points.push({time,ms:item.latency_ms})
  }
  return points.sort((a,b) => a.time - b.time)
}

export function speedValue(cap?:Capability) {
  if (cap?.verdict === 'available' && !cap.stale && cap.throughput != null && Number.isFinite(cap.throughput) && cap.throughput > 0) return cap.throughput
}
export function riskScore(cap?:Capability) {
  if (cap?.verdict !== 'available' || cap.stale) return
  const score = /^(0|[1-9]\d?|100)(?:\s*%(?:\s[^%]*)?)?$/.exec(cap.risk_score?.trim() ?? '')
  return score ? Number(score[1]) : undefined
}
export function currentState(cap?:Capability) {
  if (!cap) return 'untested'
  if (cap.stale) return 'stale'
  return cap.verdict
}
export function eligible(node:NodeRow) { return node.active && node.probe_eligibility?.eligible === true }
export function connectionPatch(before:Record<string,string>, after:Record<string,string>) {
  const patch: Record<string,unknown> = {}
  for (const [key,value] of Object.entries(after)) {
    if (value === before[key]) continue
    if (['port','mtu','alter_id'].includes(key)) {
      if (!/^\d+$/.test(value) || !Number.isSafeInteger(Number(value)) || (key === 'port' && (+value < 1 || +value > 65535))) throw Error(key)
      patch[key] = Number(value)
    } else if (['local_address','dns','alpn'].includes(key)) {
      patch[key] = value.split(',').map(part => part.trim()).filter(Boolean)
    } else if (key === 'disable_sni') patch[key] = value === 'true'
    else if (key === 'reserved') {
      const bytes = value.trim() ? value.split(',').map(part => part.trim()) : []
      if (bytes.length && (bytes.length !== 3 || bytes.some(part => !/^\d+$/.test(part) || +part > 255))) throw Error(key)
      patch[key] = bytes.map(Number)
    } else if (key === 'transport') {
      const parsed:unknown = JSON.parse(value || '{}')
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed) || Object.values(parsed).some(v => typeof v !== 'string')) throw Error(key)
      patch[key] = parsed
    } else if (['password','uuid','private_key','pre_shared_key','public_key','username'].includes(key)) patch[key] = value
    else patch[key] = value.trim()
  }
  return patch
}
