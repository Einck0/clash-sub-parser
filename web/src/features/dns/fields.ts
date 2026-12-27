import { t } from '@/locale'

export type Area = 'basic' | 'upstreams' | 'policies' | 'filters' | 'yaml'
export function sections() {
  return {
    basic: t('基础解析', 'Resolution'),
    upstreams: t('上游服务器', 'Upstreams'),
    policies: t('域名策略与 hosts', 'Policies & hosts'),
    filters: t('回退与 Fake-IP', 'Fallback & Fake-IP'),
    yaml: t('高级 YAML', 'Advanced YAML'),
  }
}
export interface Field {
  key: string
  label: string
  type: 'text' | 'boolean' | 'number' | 'list' | 'map' | 'choice'
  choices?: string[]
  hint?: string
}
export function fields(): Record<Exclude<Area, 'yaml'>, Field[]> {
  return {
    basic: [
      { key: 'listen', label: t('监听地址', 'Listen address'), type: 'text', hint: '127.0.0.1:1053' },
      { key: 'enhanced-mode', label: t('解析模式', 'Resolution mode'), type: 'choice', choices: ['redir-host', 'fake-ip'] },
      { key: 'ipv6', label: t('解析 IPv6', 'Resolve IPv6'), type: 'boolean' },
      { key: 'prefer-h3', label: t('优先 HTTP/3', 'Prefer HTTP/3'), type: 'boolean' },
      { key: 'respect-rules', label: t('遵循路由规则', 'Respect routing rules'), type: 'boolean' },
      { key: 'use-hosts', label: t('使用自定义 hosts', 'Use custom hosts'), type: 'boolean' },
      { key: 'use-system-hosts', label: t('使用系统 hosts', 'Use system hosts'), type: 'boolean' },
      { key: 'direct-nameserver-follow-policy', label: t('直连遵循域名策略', 'Apply policies to direct queries'), type: 'boolean' },
      { key: 'cache-algorithm', label: t('缓存算法', 'Cache algorithm'), type: 'choice', choices: ['lru', 'arc'] },
      { key: 'cache-max-size', label: t('最大缓存条数', 'Cache entry limit'), type: 'number' },
    ],
    upstreams: [
      { key: 'nameserver', label: t('主解析', 'Main'), type: 'list' },
      { key: 'default-nameserver', label: t('引导解析', 'Bootstrap'), type: 'list', hint: t('用于解析上游域名。探针要求 IP 地址。', 'Resolves upstream names. Probes require IP addresses here.') },
      { key: 'proxy-server-nameserver', label: t('代理节点解析', 'Proxy nodes'), type: 'list', hint: t('启用后，探针优先用此组解析节点地址。', 'Probes prefer this group for node addresses when enabled.') },
      { key: 'direct-nameserver', label: t('直连解析', 'Direct'), type: 'list' },
      { key: 'fallback', label: t('回退解析', 'Fallback'), type: 'list', hint: t('回退条件在“回退与 Fake-IP”中设置。', 'Set conditions in Fallback & Fake-IP.') },
    ],
    policies: [
      { key: 'nameserver-policy', label: t('主解析策略', 'Main policies'), type: 'map' },
      { key: 'proxy-server-nameserver-policy', label: t('代理节点策略', 'Proxy node policies'), type: 'map' },
      { key: 'hosts', label: t('自定义 hosts', 'Custom hosts'), type: 'map' },
    ],
    filters: [
      { key: 'fallback-lazy-query', label: t('延迟回退查询', 'Lazy fallback queries'), type: 'boolean' },
      { key: 'fallback-filter.geoip', label: t('按 IP 地区回退', 'GeoIP filtering'), type: 'boolean' },
      { key: 'fallback-filter.geoip-code', label: t('地区代码', 'GeoIP code'), type: 'text', hint: 'CN' },
      { key: 'fallback-filter.ipcidr', label: t('回退网段', 'Fallback CIDRs'), type: 'list' },
      { key: 'fallback-filter.domain', label: t('回退域名', 'Fallback domains'), type: 'list' },
      { key: 'fallback-filter.geosite', label: t('回退域名集', 'Fallback geosites'), type: 'list' },
      { key: 'fake-ip-range', label: t('Fake-IP 地址段', 'Fake-IP range'), type: 'text', hint: '198.18.0.1/16' },
      { key: 'fake-ip-range6', label: t('Fake-IP IPv6 地址段', 'Fake-IP IPv6 range'), type: 'text' },
      { key: 'fake-ip-filter-mode', label: t('Fake-IP 过滤模式', 'Fake-IP filter mode'), type: 'choice', choices: ['blacklist', 'whitelist', 'rule'] },
      { key: 'store-fake-ip', label: t('保存 Fake-IP 记录', 'Store Fake-IP records'), type: 'boolean' },
      { key: 'fake-ip-filter', label: t('Fake-IP 过滤条目', 'Fake-IP filters'), type: 'list' },
    ],
  }
}
