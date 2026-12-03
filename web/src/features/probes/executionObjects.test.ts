// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { api } from '../../api/client'
import { setLocale } from '../../locales'
import { useNodes } from '../nodes/useNodes'
import { normalizeNode } from '../nodes/nodeView'
import type { ProbePoolStatus, ProbeRun } from './probeTypes'

const run: ProbeRun = { id: 'run-a', state: 'running', source: 'manual', progress_available: true, target_node_count: 2, kinds: ['baseline'], progress: { total: 2, pending: 0, queued: 1, running: 1, completed: 0, skipped: 0, failed: 0, cancelled: 0, expired: 0 }, idempotency_key: '', actor_scope: '', config_revision: '', created_at: '2026-11-29T00:00:00Z', updated_at: '', deadline_at: '' }
const pool = { probing_node_ids: ['node-a'], queued_node_ids: ['node-b'], active_task_count: 1, queued_task_count: 1, worker_limit: 1, per_run_limit: 1, queue_limit: 10, callback_count: 1, draining_run_ids: ['run-a'], unit: 'node_lifecycle', tasks: [{ item_id: 'run-a/node-a', run_id: 'run-a', node_logical_id: 'node-a', selected_kinds: ['baseline'], state: 'running' }] } as ProbePoolStatus
const idlePool: ProbePoolStatus = {
  ...pool, observed_at: '2026-12-02T00:00:00Z', probing_node_ids: [], queued_node_ids: [],
  active_task_count: 0, queued_task_count: 0, callback_count: 0, tasks: [], draining_run_ids: [],
}
beforeEach(() => setLocale('en-US'))
afterEach(() => { vi.restoreAllMocks(); setLocale('zh-CN') })

it('does not expand a running plan into running targets and does not clear draining resources on a terminal run', async () => {
  const nodes = useNodes()
  nodes.items.value = ['node-a', 'node-b', 'node-c'].map(logical_id => normalizeNode({ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id, display_name: logical_id, protocol: 'ss', active: true, health_status: 'healthy' }))
  vi.spyOn(api, 'post').mockResolvedValue({ run_id: run.id, state: 'running' })
  let terminal = false
  vi.spyOn(api, 'get').mockImplementation(async path => path === '/api/v1/probes/pool' ? pool : path.includes('/probes/runs/') ? { ...run, state: terminal ? 'cancelled' : 'running' } : { probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: path.split('/').at(-1), protocol: 'ss', active: true, health_status: 'healthy' })
  await nodes.probeNodesBatch(['node-a', 'node-b', 'node-c'], ['baseline'])
  expect(nodes.probingNodeIds.value.size).toBe(0)
  await nodes.syncPoolStatus()
  expect([...nodes.probingNodeIds.value]).toEqual(['node-a'])
  expect([...nodes.queuedNodeIds.value]).toEqual(['node-b'])
  expect(nodes.items.value[2]?.probeState).toBe('idle')
  expect(nodes.items.value[0]?.healthStatus).toBe('healthy')
  terminal = true
  await nodes.syncPoolStatus()
  expect(nodes.probeStates.value['node-a']).toBe('cancelled')
  expect(nodes.probingNodeIds.value.has('node-a')).toBe(true)
  expect([...nodes.queuedNodeIds.value]).toEqual(['node-b'])
  expect(nodes.trackedRunsActive.value).toBe(false)
  expect(nodes).not.toHaveProperty('poolSnapshot')
})

it('retains a failed same-query node snapshot but never labels old rows as a new query', async () => {
  const get = vi.spyOn(api, 'get').mockImplementation(async path => path === '/api/v1/probes/pool'
    ? { probing_node_ids: [], queued_node_ids: [] }
    : { items: [{ probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: 'node-a', protocol: 'ss', active: true }], page: 1, total: 1 })
  const nodes = useNodes()
  await nodes.load()
  const synced = nodes.lastSyncedAt.value
  get.mockRejectedValue(new Error('offline'))
  await nodes.load()
  expect(nodes.items.value).toHaveLength(1)
  expect(nodes.lastSyncedAt.value).toBe(synced)
  nodes.searchQuery.value = 'new query'
  await nodes.load()
  expect(nodes.items.value).toEqual([])
  expect(nodes.lastSyncedAt.value).toBe('')
  expect(nodes.failureMode.value).toBe('initial')
})

it('refreshes current results on external activity end without requesting discovered run progress, including on reopen', async () => {
  let terminal = false
  const get = vi.spyOn(api, 'get').mockImplementation(async path => {
    if (path === '/api/v1/probes/pool') return terminal ? idlePool : pool
    if (path.startsWith('/api/v1/nodes/')) return {
      probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id: path.split('/').at(-1),
      protocol: 'ss', active: true, health_status: 'unhealthy', latency_ms: null,
    }
    throw new Error(`Unexpected ${path}`)
  })
  const nodes = useNodes()
  nodes.items.value = ['node-a', 'node-b'].map(logical_id => normalizeNode({
    probe_eligibility: { eligible: true, reason: 'eligible' }, logical_id, display_name: logical_id, protocol: 'ss', active: true,
    health_status: 'healthy', latency_ms: 18,
  }))
  await nodes.syncPoolStatus()
  expect([...nodes.probingNodeIds.value]).toEqual(['node-a'])
  expect([...nodes.queuedNodeIds.value]).toEqual(['node-b'])
  expect(nodes.trackedRunsActive.value).toBe(false)
  terminal = true
  await nodes.syncPoolStatus()
  expect(nodes.items.value.every(node => node.healthStatus === 'unhealthy' && node.latencyMs === null)).toBe(true)
  await nodes.syncPoolStatus()
  expect(get.mock.calls.filter(([path]) => path.startsWith('/api/v1/nodes/'))).toHaveLength(2)
  terminal = false
  const reopened = useNodes()
  await reopened.syncPoolStatus()
  expect([...reopened.probingNodeIds.value]).toEqual(['node-a'])
  expect(get.mock.calls.some(([path]) => path.includes('/probes/runs'))).toBe(false)
  expect(get.mock.calls.filter(([path]) => path === '/api/v1/probes/pool').every(([, options]) => options?.params?.view === 'activity')).toBe(true)
  expect(nodes).not.toHaveProperty('currentWorkRuns')
})
