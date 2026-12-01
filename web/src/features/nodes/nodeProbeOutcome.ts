import { uiText } from '../../locales'
import { formatObservationReasonLabel, formatProbeRunReasonLabel, probeKindLabel, probeStateLabel, probeVerdictLabel, type ProbeItem, type ProbeRunState } from '../probes/probeTypes'

// The run state describes the request's lifecycle only. Node conclusions always
// come from that run's exact node × kind items and linked observations.
export interface NodeProbeReport {
  runId: string
  runState: ProbeRunState
  readRunState?: ProbeRunState
  createdAt?: string
  deadlineAt?: string
  failureReason?: string
  executionNote?: string
  items: ProbeItem[]
  loaded: boolean
  reading?: boolean
  stale: boolean
  readError: string
  syncedAt?: string
}

export function nodeProbeItemLabel(item: ProbeItem): string {
  const execution = item.state === 'failed' ? uiText('执行出错', 'Execution error') : probeStateLabel(item.state)
  const verdict = item.state === 'completed' && item.verdict ? ` · ${probeVerdictLabel(item.verdict)}` : ''
  const reason = item.reason || item.observation_reason
  const resultError = item.result_error ? ` · ${formatObservationReasonLabel(item.result_error)}` : ''
  return `${probeKindLabel(item.kind)}: ${execution}${verdict}${reason ? ` · ${formatObservationReasonLabel(reason)}` : ''}${resultError}`
}

export function nodeProbeReportSummary(report: NodeProbeReport): string {
  if (report.executionNote && !report.loaded) return formatProbeRunReasonLabel(report.executionNote)
  if (report.reading && report.loaded) return uiText('正在刷新本次执行项；以下暂为上次读取的进度。', 'Refreshing this run’s items; the previous item snapshot is shown below.')
  if (!report.loaded) return report.readError
    ? uiText('本次检测明细读取失败，尚不能判断此节点的完成情况；请重试查看本次检测。', 'This run’s items could not be read. This node’s completion is unconfirmed; retry inspecting this run.')
    : uiText('本次检测已受理；正在读取此节点各项进度。', 'This probe was accepted; reading this node’s item progress.')
  if (report.stale) return uiText('本次检测明细刷新失败，以下保留上次读取的进度；请查看本次检测重试。', 'Item refresh failed. The previous item snapshot is retained; inspect this run to retry.')
  if (!report.items.length) return uiText('本次检测没有此节点的结果；当前显示的健康与能力不代表本次检测结果。请查看本次检测详情。', 'This check has no results for this node. Displayed health and capabilities are not results of this check; view its details.')
  const count = (state: string) => report.items.filter(item => item.state === state).length
  const saved = count('completed'), failed = count('failed'), skipped = count('skipped')
  const cancelled = count('cancelled'), expired = count('expired')
  const active = report.items.length - saved - failed - skipped - cancelled - expired
  const parts = [uiText(`本次此节点 ${saved}/${report.items.length} 项观测已保存`, `This node: ${saved}/${report.items.length} observations saved`)]
  if (active) parts.push(uiText(`${active} 项待完成`, `${active} unfinished`))
  if (failed) parts.push(uiText(`${failed} 项执行出错`, `${failed} execution errors`))
  const resultErrors = report.items.filter(item => item.result_error).length
  if (resultErrors) parts.push(uiText(`${resultErrors} 项后续结果保存失败`, `${resultErrors} downstream result save errors`))
  if (skipped) parts.push(uiText(`${skipped} 项未执行`, `${skipped} not executed`))
  if (cancelled) parts.push(uiText(`${cancelled} 项已取消`, `${cancelled} cancelled`))
  if (expired) parts.push(uiText(`${expired} 项超时`, `${expired} expired`))
  const findings = report.items.filter(item => item.state === 'completed' && item.verdict && item.verdict !== 'available')
  if (findings.length) parts.push(findings.map(item => `${probeKindLabel(item.kind)} ${probeVerdictLabel(item.verdict!)}`).join(' / '))
  const platformFindings = report.items.flatMap(item => Object.entries(item.platforms ?? {})
    .filter(([, result]) => result.verdict !== 'available' && result.verdict !== 'skipped')
    .map(([name, result]) => `${name}: ${probeVerdictLabel(result.verdict)}`))
  if (platformFindings.length) parts.push(platformFindings.join(' / '))
  if (report.executionNote) parts.push(formatProbeRunReasonLabel(report.executionNote))
  return parts.join('；')
}
