import { ApiError, errorText } from '@/api/client'
import { t } from '@/locale'

export const chains='/api/v1/proxy-chains'
export type Dialer='node'|'node_group'
export type Target=Dialer|'subscription'
export const targets:Target[]=['node','node_group','subscription']
export const dialers:Dialer[]=['node','node_group']
export interface Binding {
  id?:string;revision?:number;target_type:Target;target_id:string;dialer_type:Dialer;dialer_id:string
  enabled:boolean;sort_order:number;note:string
}
export type Saved=Binding & {id:string;revision:number}
export interface Config {bindings:Saved[];version:string}
export interface Candidate {id:string;name:string;enabled?:boolean}
export interface Candidates {nodes:Candidate[];groups:Candidate[];subscriptions:Candidate[]}
export interface NodeEffect {logical_id:string;display_name:string;dialer_proxy?:string;chain_binding_id?:string;chain_source?:string}
export interface Effect {binding_id:string;target_count:number;chain_count:number;skip_count:number;overridden_count:number;chain_samples?:string[];skip_samples?:string[]}
export interface Resolution {version:string;effects:Effect[];nodes:NodeEffect[]}
export function kind(type:Target) {
  if(type==='node') return t('节点','Node')
  if(type==='node_group') return t('策略组','Group')
  return t('订阅','Subscription')
}
export function candidates(options:Candidates|undefined,type:Target) {
  return options?.[type==='node'?'nodes':type==='node_group'?'groups':'subscriptions']??[]
}
export function references(options?:Candidates) {
  const names=new Map<string,Candidate>()
  for(const type of targets) for(const row of candidates(options,type)) names.set(`${type}:${row.id}`,row)
  function name(type:Target,id:string) {
    const row=names.get(`${type}:${id}`)
    if (!row) return `${id} · ${options?t('不在候选中','Not a candidate'):t('未核实','Unverified')}`
    return `${row.name} · ${id.slice(-8)}`
  }
  function missing(b:Binding) {
    if (!options) return false
    const target=names.get(`${b.target_type}:${b.target_id}`)
    return !target||target.enabled===false||!names.has(`${b.dialer_type}:${b.dialer_id}`)
  }
  return {name,missing}
}
export function chainError(e:unknown) {
  if (e instanceof ApiError) {
    switch(e.code) {
      case 'proxy_chain_conflict':return t('绑定或整组配置已改变，请核对新版。','The binding or configuration changed. Compare the latest version.')
      case 'chain_reference_missing':return t('引用不存在、已停用或不在可导出范围内。请更换引用或停用绑定。','A reference is missing, disabled or unavailable for export. Change it or disable the binding.')
      case 'chain_cycle':return t('跳板形成循环。请选择不依赖此出口的上游。','Circular path. Choose an upstream independent of the exit.')
      case 'chain_all_targets_overlap':return t('所有出口都与跳板重合，请选择其他跳板。','All exits overlap the dialer. Pick another dialer.')
      case 'no_active_revision':return t('尚未激活策略版本，请先前往策略页。','Activate a policy revision first.')
      case 'chain_binding_not_found':return t('该绑定已不存在。','The binding no longer exists.')
      case 'version_mismatch':return t('效果与绑定版本不同。请重读后再核对。','Effects and bindings have different versions. Reload to compare.')
    }
  }
  return errorText(e)
}
// A winner identifies a binding. Follow its stable dialer ID, never a display name or sort priority.
export function paths(nodes:NodeEffect[], bindings:Binding[]) {
  const exits=new Map(nodes.map(n=>[n.logical_id,n]))
  const links=new Map(bindings.map(b=>[b.id??'preview-temp-binding',b]))
  return (node:NodeEffect)=>{
    const seen=new Set<string>()
    const hops:string[]=[]
    let current:NodeEffect|undefined=node
    while (current) {
      if (seen.has(current.logical_id)) {hops.push(t('循环引用','Cycle'));break}
      seen.add(current.logical_id)
      hops.push(`${current.display_name} · ${current.logical_id.slice(-8)}`)
      if (!current.chain_binding_id) break
      const link=links.get(current.chain_binding_id)
      if (!link) {hops.push(t('未确认跳点','Unverified hop'));break}
      if (link.dialer_type==='node_group') {
        hops.push(`${current.dialer_proxy??link.dialer_id} · ${t('动态组','Dynamic group')}`);break
      }
      current=exits.get(link.dialer_id)
      if (!current) hops.push(`${link.dialer_id} · ${t('待核实','Unverified')}`)
    }
    return hops.reverse()
  }
}
