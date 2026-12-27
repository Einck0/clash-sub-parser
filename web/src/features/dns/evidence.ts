import { t } from '@/locale'
import type { Probe } from './editor'

export function stateLabel(probe?: Probe) {
  if (!probe) return t('待校验', 'Not checked')
  switch (probe.state) {
    case 'ready': return probe.source !== 'draft' && probe.generation ? t('已就绪', 'Ready') : t('未确认就绪', 'Readiness unconfirmed')
    case 'pending': return t('等待启动', 'Pending')
    case 'not_started': return t('计划可用，未启动', 'Plan valid, not started')
    case 'invalid': return t('计划无效', 'Invalid plan')
    case 'unsupported': return t('不适用', 'Unsupported')
    case 'unavailable': return t('不可用', 'Unavailable')
    default: return t('未知', 'Unknown')
  }
}
export function reason(code: string) {
  switch (code) {
    case 'missing_system_dns': return t('缺少可用的系统 DNS 快照。', 'A usable system DNS snapshot is missing.')
    case 'missing_system_hosts_snapshot': return t('缺少系统 hosts 快照。', 'The system hosts snapshot is missing.')
    case 'unsupported_option': return t('探针不支持文档中的某些选项。', 'Some document options are unsupported by probes.')
    case 'unsupported_geo_resource': return t('不能加载地理资源。启用回退时请显式关闭 geoip。', 'Geo resources are unavailable. Explicitly disable geoip for fallback.')
    case 'unsupported_policy_without_dedicated': return t('代理节点策略需要专用上游。', 'Node policies need dedicated upstreams.')
    case 'invalid_server_count': return t('每组探针上游最多 32 项。', 'Probe groups support at most 32 upstreams.')
    case 'invalid_bootstrap_hostname': return t('引导上游请使用 IP 地址。', 'Use an IP address for bootstrap.')
    case 'invalid_cache_size': return t('缓存条数需为 1 至 65536 的整数。', 'Use an integer cache size from 1 to 65536.')
    case 'invalid_hosts_cycle': return t('hosts 别名有循环或层级过深。', 'Check hosts aliases for cycles or excessive depth.')
    case 'unsupported_transport': return t('请改用 UDP、TCP、DoT 或常规 DoH。', 'Use UDP, TCP, DoT or ordinary DoH.')
    case 'unsupported_h3_preference': return t('探针不支持优先 HTTP/3。', 'Probes cannot prefer HTTP/3.')
    case 'invalid_endpoint': return t('检查上游地址、协议和参数。', 'Check upstream addresses, protocols and parameters.')
    default: return code.startsWith('unsupported_') ? t('探针不支持此用法。', 'Unsupported by probes.') : t('请检查此项和运行环境。', 'Check this field and the runtime environment.')
  }
}
