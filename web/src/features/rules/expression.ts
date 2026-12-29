// Only expressions that can round-trip byte-for-byte are offered as structured input.
export const ruleTypes = ['DOMAIN-SUFFIX','DOMAIN','DOMAIN-KEYWORD','IP-CIDR','IP-CIDR6','SRC-IP-CIDR','GEOIP','GEOSITE','PROCESS-NAME','DST-PORT','SRC-PORT','PORT','MATCH','FINAL'] as const
export const allowsNoResolve = (kind:string) => ['IP-CIDR','IP-CIDR6','SRC-IP-CIDR','GEOIP'].includes(kind)
export const isFallback = (kind:string) => kind === 'MATCH' || kind === 'FINAL'
export interface Structured {kind:string; value:string; noResolve:boolean}
export function serializeRule(input:Structured) {
  if (isFallback(input.kind)) return input.kind
  return `${input.kind},${input.value}${input.noResolve && allowsNoResolve(input.kind) ? ',no-resolve' : ''}`
}
export function parseRule(expression:string): Structured | undefined {
  const match = /^(DOMAIN-SUFFIX|DOMAIN|DOMAIN-KEYWORD|IP-CIDR6?|SRC-IP-CIDR|GEOIP|GEOSITE|PROCESS-NAME|DST-PORT|SRC-PORT|PORT),([^,()\r\n]+)(,no-resolve)?$/.exec(expression)
  if (expression === 'MATCH' || expression === 'FINAL') return {kind:expression,value:'',noResolve:false}
  if (!match || match[2] !== match[2]!.trim() || (match[3] && !allowsNoResolve(match[1]!))) return undefined
  const parsed = {kind:match[1]!,value:match[2]!,noResolve:!!match[3]}
  return serializeRule(parsed) === expression ? parsed : undefined
}
