import { describe, expect, it } from 'vitest'
import {
  probeKindLabel,
  probeStateLabel,
  probeStateTone,
  probeVerdictLabel,
  probeVerdictTone,
  formatLatency,
  formatAttemptCategory,
  formatAttemptReason,
  generateIdempotencyKey,
  parseRedactedSummary,
  intervalLabel,
  latencyTone,
} from './probeTypes'

describe('probes types and helpers', () => {
  it('maps probe states to accurate badge tones and Chinese labels', () => {
    expect(probeStateTone('queued')).toBe('warning')
    expect(probeStateTone('running')).toBe('primary')
    expect(probeStateTone('succeeded')).toBe('success')
    expect(probeStateTone('failed')).toBe('error')
    expect(probeStateTone('cancelled')).toBe('neutral')
    expect(probeStateTone('expired')).toBe('neutral')

    expect(probeStateLabel('pending')).toBe('等待准入或前置结果')
    expect(probeStateLabel('completed')).toBe('观测已保存')
    expect(probeStateLabel('skipped')).toBe('未执行')
    expect(probeStateLabel('queued')).toBe('排队中')
    expect(probeStateLabel('running')).toBe('运行中')
    expect(probeStateLabel('succeeded')).toBe('已完成')
    expect(probeStateLabel('failed')).toBe('已失败')
    expect(probeStateLabel('cancelled')).toBe('已取消')
    expect(probeStateLabel('expired')).toBe('已过期')
  })

  it('maps probe verdicts and kinds to accurate badge tones and Chinese labels', () => {
    expect(probeVerdictTone('available')).toBe('success')
    expect(probeVerdictTone('abnormal')).toBe('warning')
    expect(probeVerdictTone('restricted')).toBe('warning')
    expect(probeVerdictTone('unknown')).toBe('info')
    expect(probeVerdictTone('error')).toBe('error')
    expect(probeVerdictTone('skipped')).toBe('info')
    expect(probeVerdictTone('stale')).toBe('neutral')

    expect(probeVerdictLabel('available')).toBe('可用')
    expect(probeVerdictLabel('abnormal')).toBe('异常')
    expect(probeVerdictLabel('restricted')).toBe('降级/受限')
    expect(probeVerdictLabel('unknown')).toBe('未知')
    expect(probeVerdictLabel('error')).toBe('连接或响应异常')
    expect(probeVerdictLabel('skipped')).toBe('未执行')
    expect(probeVerdictLabel('stale')).toBe('已过期')

    expect(probeKindLabel('baseline')).toBe('基础连通性')
    expect(probeKindLabel('geo')).toBe('地域与出口 IP')
    expect(probeKindLabel('streaming')).toBe('流媒体解锁')
    expect(probeKindLabel('ai')).toBe('AI 服务')
    expect(probeKindLabel('speed')).toBe('带宽测速')
    expect(probeKindLabel('ip_risk')).toBe('IP 风险')

    expect(formatAttemptCategory('control_skip')).toBe('控制跳过')
    expect(formatAttemptCategory('budget_exceeded')).toBe('超出预算')
    expect(formatAttemptCategory('policy_rejected')).toBe('策略拒绝')
    expect(formatAttemptCategory('network_error')).toBe('网络故障')
    expect(formatAttemptCategory('custom_cat')).toBe('custom_cat')

    expect(formatAttemptReason('contract_matched')).toBe('协议握手与响应校验通过')
    expect(formatAttemptReason('region_mismatch')).toBe('服务观测地区与出口参考地区不一致（地区异常）')
    expect(formatAttemptReason('detection_failed')).toBe('响应未通过检测规则')
    expect(formatAttemptReason('skipped')).toBe('跳过执行')
  })

  it('formats latency and parses redacted summaries into human-readable labels', () => {
    expect(formatLatency(42)).toBe('42 ms')
    expect(formatLatency(0)).toBe('0 ms')
    expect(formatLatency(-1)).toBe('--')
    expect(latencyTone(42)).toBe('success')
    expect(latencyTone(180)).toBe('warning')
    expect(latencyTone(320)).toBe('error')
    expect(latencyTone(null)).toBe('neutral')
    expect(intervalLabel(900)).toBe('每 15 分钟')
    expect(intervalLabel(3600)).toBe('每 1 小时')
    expect(intervalLabel(86400)).toBe('每 1 天')
    const parsed = parseRedactedSummary(
      'profile=baseline version=baseline-v1 verdict=available reason=contract_matched status=204 latency_ms=42'
    )
    expect(parsed.profile).toBe('baseline')
    expect(parsed.statusCode).toBe(204)
    expect(parsed.latencyMs).toBe(42)
    expect(parsed.reasonLabel).toBe('协议握手与响应校验通过')
  })

  it('generates non-empty unique idempotency keys', () => {
    const key1 = generateIdempotencyKey()
    const key2 = generateIdempotencyKey()
    expect(key1).toBeTruthy()
    expect(key2).toBeTruthy()
    expect(key1).not.toBe(key2)
  })
})
