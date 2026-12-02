// @vitest-environment jsdom
import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import {
  probeKindLabel,
  probeStateLabel,
  probeStateTone,
  probeVerdictLabel,
  probeVerdictTone,
  probeBatchStateTone,
  formatLatency,
  formatAttemptCategory,
  formatAttemptReason,
  generateIdempotencyKey,
  parseRedactedSummary,
  intervalLabel,
  latencyTone,
  type ProbeRun,
  type ProbeObservation,
  type ProbeBatch,
} from './probeTypes'
import { useProbes } from './useProbes'
import { normalizeNode } from '../nodes/nodeView'
import { api, ApiError } from '../../api/client'
import { getLocale, setLocale } from '../../locales'

describe('probes types and helpers', () => {
  it('maps probe run states to accurate badge tones and Chinese labels', () => {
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

  it('formats latency cleanly and parses machine redacted_summary into human-readable Chinese labels', () => {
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

describe('useProbes composable', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
  })

  it('loads runs from API and updates state', async () => {
    const mockRuns: ProbeRun[] = [
      {
        id: 'run-1',
        idempotency_key: 'idem-1',
        actor_scope: 'default',
        config_revision: 'rev-1',
        state: 'succeeded',
        deadline_at: '2026-09-16T12:00:00Z',
        created_at: '2026-09-16T10:00:00Z',
        updated_at: '2026-09-16T10:05:00Z',
      },
    ]

    vi.spyOn(api, 'get').mockResolvedValueOnce({
      items: mockRuns,
      page: 1,
      page_size: 50,
      total: 1,
    })

    const { runs, loadingRuns, loadRuns } = useProbes()
    await loadRuns()

    expect(loadingRuns.value).toBe(false)
    expect(runs.value).toHaveLength(1)
    expect(runs.value[0].id).toBe('run-1')
  })

  it('creates a new probe run with generated idempotency key and handles API response', async () => {
    const mockCreated = {
      run_id: 'run-new-123',
      state: 'queued',
      deadline_at: '2026-09-16T12:10:00Z',
    }

    const postSpy = vi.spyOn(api, 'post').mockResolvedValueOnce(mockCreated)
    vi.spyOn(api, 'get').mockResolvedValueOnce({
      items: [
        {
          id: 'run-new-123',
          idempotency_key: 'idem-auto',
          actor_scope: 'default',
          config_revision: '',
          state: 'queued',
          deadline_at: '2026-09-16T12:10:00Z',
          created_at: '2026-09-16T10:00:00Z',
          updated_at: '2026-09-16T10:00:00Z',
        },
      ],
      page: 1,
      page_size: 50,
      total: 1,
    })

    const { createRun } = useProbes()
    const result = await createRun({ kinds: ['baseline', 'streaming'] })

    expect(postSpy).toHaveBeenCalledWith(
      '/api/v1/probes/runs',
      expect.objectContaining({
        kinds: ['baseline', 'streaming'],
      }),
      expect.objectContaining({
        headers: expect.objectContaining({
          'Idempotency-Key': expect.any(String),
        }),
      })
    )
    expect(result.run_id).toBe('run-new-123')
  })

  it('cancels an active run via POST /api/v1/probes/runs/{id}/cancel', async () => {
    const postSpy = vi.spyOn(api, 'post').mockResolvedValueOnce({
      run_id: 'run-to-cancel',
      state: 'cancelled',
    })

    const { cancelRun, runs } = useProbes()
    runs.value = [
      {
        id: 'run-to-cancel',
        idempotency_key: 'key-1',
        actor_scope: 'default',
        config_revision: '',
        state: 'running',
        deadline_at: '2026-09-16T12:00:00Z',
        created_at: '2026-09-16T10:00:00Z',
        updated_at: '2026-09-16T10:00:00Z',
      },
    ]

    await cancelRun('run-to-cancel')
    expect(postSpy).toHaveBeenCalledWith('/api/v1/probes/runs/run-to-cancel/cancel')
    expect(runs.value[0].state).toBe('cancelled')
  })

  it('loads run observations via GET /api/v1/probes/runs/{id}/observations', async () => {
    const mockObservations: ProbeObservation[] = [
      {
        id: 'obs-1',
        probe_run_id: 'run-1',
        node_logical_id: 'node-tokyo-1',
        kind: 'streaming',
        verdict: 'available',
        evidence_digest: 'sha256:abc1234',
        observed_at: '2026-09-16T10:01:00Z',
        latency_ms: 56,
        redacted_summary: 'Netflix: available; YouTube: available',
      },
    ]

    vi.spyOn(api, 'get').mockResolvedValueOnce({
      items: mockObservations,
      page: 1,
      page_size: 50,
      total: 1,
    })

    const { observations, loadObservations } = useProbes()
    await loadObservations('run-1')

    expect(observations.value).toHaveLength(1)
    expect(observations.value[0].verdict).toBe('available')
    expect(observations.value[0].latency_ms).toBe(56)
  })

  it('renders ProbeEvidenceSheet with fluid responsive max-height and Chinese labels', async () => {
    const { default: ProbeEvidenceSheet } = await import('./ProbeEvidenceSheet.vue')
    const { createApp, h, nextTick } = await import('vue')

    const mountEl = document.createElement('div')
    document.body.appendChild(mountEl)
    const testApp = createApp({
      render() {
        return h(ProbeEvidenceSheet, {
          open: true,
          run: {
            id: 'run-1',
            idempotency_key: 'key-1',
            actor_scope: 'default',
            config_revision: '',
            state: 'succeeded',
            deadline_at: '2026-09-16T12:00:00Z',
            created_at: '2026-09-16T10:00:00Z',
            updated_at: '2026-09-16T10:00:00Z',
          },
          observations: [],
          loading: false,
        })
      },
    })
    testApp.mount(mountEl)
    await nextTick()

    const sheetDialog = document.body.querySelector('[role="dialog"]')
    expect(sheetDialog).not.toBeNull()
    expect(sheetDialog?.className).toContain('adaptive-surface-sheet')
    expect(sheetDialog?.className).toContain('md:max-h-full')
    expect(sheetDialog?.textContent).toContain('检测证据')
    expect(sheetDialog?.textContent).toContain('已完成')
    expect(sheetDialog?.textContent).toContain('暂无观测记录')

    testApp.unmount()
    mountEl.remove()
  })

  it('pairs current unknown with the exact historical observation revision in both languages', async () => {
    const { default: ProbeEvidenceSheet } = await import('./ProbeEvidenceSheet.vue')
    const observation: ProbeObservation = {
      id: 'historical-error', probe_run_id: 'old-run', node_logical_id: 'changed',
      kind: 'baseline', verdict: 'error', connection_revision: 1,
      observed_at: '2026-11-30T01:24:29Z', latency_ms: 0, evidence_digest: 'sha256:synthetic',
      redacted_summary: 'reason=transport_error',
    }
    const node = normalizeNode({
      probe_eligibility: { eligible: true, reason: 'eligible' },
      logical_id: 'changed', display_name: 'Changed endpoint', protocol: 'ss', active: true,
      connection_revision: 2, health_status: 'unknown', probe_stale: true,
      capabilities: { baseline: { verdict: 'error', stale: true, summary: observation.redacted_summary } },
    })
    const locale = getLocale()
    const host = document.createElement('div')
    document.body.appendChild(host)
    const testApp = createApp({ render: () => h(ProbeEvidenceSheet, { open: true, node, observations: [observation], loading: false }) })
    try {
      setLocale('en-US')
      testApp.mount(host)
      await nextTick()
      const sheet = document.body.querySelector('[data-testid="probe-evidence-sheet"]')!
      expect(sheet.querySelector('[data-testid="evidence-node-health-badge"]')?.textContent?.trim()).toBe('Unknown')
      expect(sheet.querySelector('[data-testid="evidence-current-connection-revision"]')?.textContent).toContain('Current connection revision: 2')
      expect(sheet.querySelector('[data-testid="evidence-node-diagnostic-banner"]')?.textContent).toContain('Baseline record does not establish current connectivity')
      expect(sheet.querySelector('[data-testid="observation-card"]')?.textContent).toContain('Observed connection revision 1')
      expect(sheet.textContent).toContain('Different from the current connection; historical evidence only.')
      setLocale('zh-CN')
      await nextTick()
      expect(sheet.querySelector('[data-testid="evidence-node-health-badge"]')?.textContent?.trim()).toBe('未知')
      expect(sheet.querySelector('[data-testid="evidence-current-connection-revision"]')?.textContent).toContain('当前连接版本: 2')
      expect(sheet.textContent).toContain('观测连接修订 1')
      expect(sheet.textContent).toContain('与当前连接不同，仅作历史证据。')
      expect(observation).toMatchObject({ verdict: 'error', connection_revision: 1, redacted_summary: 'reason=transport_error' })
    } finally {
      testApp.unmount()
      host.remove()
      setLocale(locale)
    }
  })

  it('loads, enables and updates periodic probe schedule', async () => {
    const mockSchedule = {
      enabled: false,
      kind_intervals_seconds: { baseline: 86400, geo: 86400, streaming: 86400, ai: 86400, speed: 86400, ip_risk: 86400 },
      kinds: ['baseline' as const],
      next_due_at: '2026-09-25T11:00:00Z',
      generation: 1,
      updated_at: '2026-09-25T10:00:00Z',
    }

    vi.spyOn(api, 'get').mockResolvedValueOnce(mockSchedule)
    const putSpy = vi.spyOn(api, 'put').mockResolvedValueOnce({
      ...mockSchedule,
      enabled: true,
      kind_intervals_seconds: { ...mockSchedule.kind_intervals_seconds, baseline: 172800 },
    })

    const { schedule, loadSchedule, updateSchedule } = useProbes()
    await loadSchedule()

    expect(schedule.value?.enabled).toBe(false)
    expect(schedule.value?.kind_intervals_seconds.baseline).toBe(86400)

    const updated = await updateSchedule({ enabled: true, kind_intervals_seconds: { baseline: 172800 } })
    expect(putSpy).toHaveBeenCalledWith('/api/v1/probes/schedule', {
      enabled: true,
      kind_intervals_seconds: { baseline: 172800 },
    })
    expect(updated.enabled).toBe(true)
    expect(updated.kind_intervals_seconds.baseline).toBe(172800)
    expect(updated.kind_intervals_seconds.ip_risk).toBe(86400)
  })

  it('loads periodic batches and cancels active batch', async () => {
    const mockBatches = [
      {
        id: 'batch-1',
        window_at: '2026-09-25T10:00:00Z',
        generation: 1,
        owner: 'test-runner',
        state: 'running' as const,
        run_ids: ['run-1', 'run-2'],
        counts: {
          total_nodes: 50,
          dispatched_runs: 50,
          completed_runs: 25,
          skipped_nodes: 0,
        },
        created_at: '2026-09-25T10:00:00Z',
        updated_at: '2026-09-25T10:00:00Z',
      },
    ]

    vi.spyOn(api, 'get').mockResolvedValueOnce({
      items: mockBatches,
      total: 1,
      page: 1,
      page_size: 20,
    })

    const postSpy = vi.spyOn(api, 'post').mockResolvedValueOnce({
      ...mockBatches[0],
      state: 'cancelled',
    })

    const { batches, loadBatches, cancelBatch } = useProbes()
    await loadBatches()

    expect(batches.value).toHaveLength(1)
    expect(batches.value[0].state).toBe('running')

    await cancelBatch('batch-1')
    expect(postSpy).toHaveBeenCalledWith('/api/v1/probes/batches/batch-1/cancel')
    expect(batches.value[0].state).toBe('cancelled')
  })

  it('surfaces errors visibly when loadSchedule or loadBatches fails with 5xx or network error', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/probes/schedule') {
        throw new ApiError(500, 'internal_error', 'Database connection refused')
      }
      if (path === '/api/v1/probes/batches') {
        throw new Error('Network timeout loading batches')
      }
      return { items: [], total: 0 }
    })

    const { error, loadSchedule, loadBatches } = useProbes()

    const schedRes = await loadSchedule()
    expect(schedRes).toBeNull()
    expect(error.value).toBe('Database connection refused')

    const batchRes = await loadBatches()
    expect(batchRes).toBeNull()
    expect(error.value).toBe('Network timeout loading batches')
  })

  it('fetches single batch detail and handles cancel error cleanly', async () => {
    const mockBatch: ProbeBatch = {
      id: 'batch-detail-1',
      window_at: '2026-09-25T11:00:00Z',
      generation: 2,
      owner: 'csp-runner',
      state: 'running',
      run_ids: ['run-x'],
      counts: { total_nodes: 10, dispatched_runs: 10, completed_runs: 5, skipped_nodes: 0 },
      created_at: '2026-09-25T11:00:00Z',
      updated_at: '2026-09-25T11:00:00Z',
    }

    vi.spyOn(api, 'get').mockResolvedValueOnce(mockBatch)
    vi.spyOn(api, 'post').mockRejectedValueOnce(new ApiError(409, 'batch_conflict', 'Batch is already finalized'))

    const { getBatch, cancelBatch, error } = useProbes()

    const fetched = await getBatch('batch-detail-1')
    expect(fetched?.id).toBe('batch-detail-1')

    await expect(cancelBatch('batch-detail-1')).rejects.toThrow('Batch is already finalized')
    expect(error.value).toBe('Batch is already finalized')
  })

  it('loads ProbePoolStatus from GET /api/v1/probes/pool, falls back to local nodes when offline, and triggers POST /api/v1/probes/schedule/trigger', async () => {
    const serverPool = {
      queue_nodes_count: 5,
      probing_count: 2,
      queued_waiting_count: 3,
      untested_count: 3,
      total_count: 10,
      unavailable_count: 2,
      available_count: 5,
      healthy_count: 4,
      degraded_count: 1,
      probing_node_ids: ['node-hk-01', 'node-jp-02'],
      queued_node_ids: ['node-sg-03', 'node-us-04', 'node-kr-05'],
      updated_at: '2026-09-27T03:00:00Z',
    }

    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/probes/pool') {
        return serverPool
      }
      if (path === '/api/v1/probes/batches') {
        return { items: [], total: 0 }
      }
      if (path === '/api/v1/nodes') {
        return { items: [], total: 0 }
      }
      return {}
    })

    const postSpy = vi.spyOn(api, 'post').mockResolvedValueOnce({
      ...serverPool,
      queue_nodes_count: 7,
      queued_waiting_count: 5,
    })

    const { poolStatus, probingNodeIds, queuedNodeIds, loadPoolStatus, triggerPeriodicPoolEnqueue } = useProbes()
    const loaded = await loadPoolStatus()

    expect(loaded.queue_nodes_count).toBe(5)
    expect(loaded.probing_count).toBe(2)
    expect(loaded.queued_waiting_count).toBe(3)
    expect(loaded.untested_count).toBe(3)
    expect(loaded.total_count).toBe(10)
    expect(loaded.unavailable_count).toBe(2)
    expect(loaded.available_count).toBe(5)
    expect(probingNodeIds.value.has('node-hk-01')).toBe(true)
    expect(queuedNodeIds.value.has('node-sg-03')).toBe(true)

    const triggered = await triggerPeriodicPoolEnqueue()
    expect(postSpy).toHaveBeenCalledWith('/api/v1/probes/schedule/trigger')
    expect(triggered?.queue_nodes_count).toBe(7)
    expect(poolStatus.value.queue_nodes_count).toBe(7)
  })

  it('derives pool status locally using 3-state health with unknown nodes in undetermined_count and untested_count=0', () => {
    const { poolStatus, probeNodes } = useProbes()
    probeNodes.value = [
      { logicalId: 'n1', active: true, healthStatus: 'healthy', capabilities: { baseline: 'available' } } as any,
      { logicalId: 'n2', active: true, healthStatus: 'degraded' } as any, // legacy degraded maps to healthy
      { logicalId: 'n3', active: true, healthStatus: 'unhealthy' } as any,
      { logicalId: 'n4', active: true, healthStatus: 'untested' } as any, // unknown health
      { logicalId: 'n5', active: true, probeState: 'probing', healthStatus: 'healthy' } as any,
      { logicalId: 'n6', active: true, probeState: 'queued', healthStatus: 'untested' } as any, // unknown health
      ...(['error', 'available'] as const).map((verdict) => normalizeNode({
        probe_eligibility: { eligible: true, reason: 'eligible' },
        logical_id: `changed-${verdict}`, display_name: `Changed ${verdict}`, protocol: 'ss', active: true,
        connection_revision: 2, health_status: 'unknown', probe_stale: true,
        capabilities: { baseline: { verdict, stale: true } },
      })),
    ]

    const status = poolStatus.value
    expect(status.healthy_count).toBe(3) // n1, n2, n5
    expect(status.available_count).toBe(3)
    expect(status.unavailable_count).toBe(1) // n3
    expect(status.untested_count).toBe(0) // canonical untested_count stays 0
    expect(status.undetermined_count).toBe(4) // n4, n6 and both changed connections
    expect(status.degraded_count).toBe(0) // legacy count 0
    expect(status.total_count).toBe(8)
    expect(status.probing_count).toBe(1) // n5
    expect(status.queued_waiting_count).toBe(1) // n6
  })
})
