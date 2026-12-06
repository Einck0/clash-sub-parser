// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest'
import GroupsPage from './GroupsPage.vue'
import { button, flushRouting, inputValue, json, failure, mountRouting } from './routingTestSupport'
import type { Group } from './groupModel'
let cleanup: (() => void) | undefined
afterEach(() => { cleanup?.(); cleanup = undefined })

it('keeps pipeline row identity, candidate IDs and invalid child input in the actual page draft', async () => {
  const group: Group = { id: 'group-1', revision: 7, name: 'Pipeline fixture', group_type: 'select', position: 0, empty_fallback_pass: true, inherit_global_filter: true, sources: [
    { id: 'source-a', kind: 'manual_node', operation: 'add', position: 0, node_logical_id: 'saved-node-id' },
    { id: 'source-b', kind: 'filter', operation: 'add', position: 1, filter_spec: { conditions: [{ field: 'ip_risk_score', op: 'lte', value: '20', freshness_seconds: 100 }] } },
    { id: 'source-c', kind: 'regex', operation: 'remove', position: 2, pattern: '(?<=HK) edge' },
  ] }
  const fixture = await mountRouting(GroupsPage, request => {
    if (request.path === '/api/v1/nodes') return failure(503)
    if (request.path.endsWith('/preview')) return json({ revision: 7, selection_digest: 'fixture', members: [], member_count: 0, node_count: 0, candidate_count: 0, excluded_count: 0, diagnostics: null })
    if (request.path.endsWith('/groups')) return json({ items: [group], total: 1 })
    return json(group)
  })
  cleanup = fixture.dispose
  await vi.waitFor(() => expect(fixture.host.textContent).toContain('Pipeline fixture'))
  button(fixture.host.querySelector('.group-actions')!, 'Edit group').click()
  await vi.waitFor(() => expect(fixture.host.querySelectorAll('.source-row')).toHaveLength(3))
  await vi.waitFor(() => expect(fixture.host.textContent).toContain('Could not load candidates'))
  const rows = [...fixture.host.querySelectorAll<HTMLElement>('.source-row')]
  const keys = rows.map(row => row.dataset.sourceKey)
  const nodeSelection = rows[0]!.querySelectorAll('select')[1]!
  expect(nodeSelection.value).toBe('saved-node-id')
  expect(fixture.host.textContent).toContain('No pending changes')
  expect(fixture.host.textContent).toContain('It no longer affects results')
  const score = rows[1]!.querySelector<HTMLInputElement>('.condition input')!
  inputValue(score, ''); await flushRouting()
  expect(fixture.host.textContent).toContain('Unsaved changes')
  expect(button(fixture.host, 'Save group').disabled).toBe(true)
  expect(score.value).toBe('')
  inputValue(score, '35'); await flushRouting()
  rows[1]!.querySelector<HTMLButtonElement>('[aria-label="Move source 2 up"]')!.click()
  await flushRouting()
  expect([...fixture.host.querySelectorAll<HTMLElement>('.source-row')].map(row => row.dataset.sourceKey)).toEqual([keys[1], keys[0], keys[2]])
  expect(fixture.host.querySelector<HTMLInputElement>('.condition input')?.value).toBe('35')
  button(fixture.host, 'Preview now').click()
  await vi.waitFor(() => expect(fixture.requests.filter(r => r.path.endsWith('/preview')).at(-1)?.body).toMatchObject({ sources: [
    { kind: 'filter', position: 0, filter_spec: { conditions: [{ value: '35' }] } },
    { kind: 'manual_node', position: 1, node_logical_id: 'saved-node-id' },
    { kind: 'regex', position: 2, pattern: '(?<=HK) edge' },
  ] }))
  const body = fixture.requests.filter(r => r.path.endsWith('/preview')).at(-1)!.body as { sources: { filter_spec?: { conditions: object[] } }[] }
  expect(body.sources[0]!.filter_spec!.conditions[0]).not.toHaveProperty('freshness_seconds')
})
