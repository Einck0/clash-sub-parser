// @vitest-environment jsdom
import { afterEach, describe, expect, it } from 'vitest'
import { useGroupDesk } from './useGroupDesk'
import { newSource, type Group } from './groupModel'
import { failure, json, mountSetup } from './routingTestSupport'
const base = '/api/v1/policies/groups'
const savedGroup = (): Group => ({ id: 'group-1', revision: 1, name: 'Saved', group_type: 'select', position: 0, inherit_global_filter: true, empty_fallback_pass: true, sources: [] })
let cleanup: (() => void) | undefined
afterEach(() => { cleanup?.(); cleanup = undefined })

describe('group mutations use actual transport acknowledgement', () => {
  it.each([409, 422])('retains the exact PATCH draft after a definitive %s rejection', async status => {
    const group = savedGroup()
    const fixture = await mountSetup(useGroupDesk, request => request.method === 'PATCH' ? failure(status, status === 409 ? 'revision_conflict' : 'cycle_detected') : json(request.path === base ? { items: [group], total: 1 } : group))
    cleanup = fixture.dispose
    await fixture.value.list.refetch(); await fixture.value.edit(group.id)
    fixture.value.draft.value.name = 'Unsaved input'
    fixture.value.draft.value.sources = [{ ...newSource('regex'), pattern: '(?<=US) edge' }]
    const before = JSON.stringify(fixture.value.draft.value)
    await fixture.value.save()
    expect(JSON.stringify(fixture.value.draft.value)).toBe(before)
    expect(fixture.value.dirty.value).toBe(true)
    expect(fixture.value.pending.value).toBe(false)
    expect(fixture.value.confirmed.value).toBe(false)
    expect(fixture.value.error.value).toBe(status === 409 ? 'conflict' : 'cycle')
    expect(fixture.requests.find(r => r.method === 'PATCH')?.body).toMatchObject({ expected_revision: 1 })
  })

  it.each(['create', 'patch'] as const)('%s acceptance survives failed canonical GET and retries only reads', async mode => {
    let group = savedGroup()
    let failRead = false
    const fixture = await mountSetup(useGroupDesk, request => {
      if (request.method === 'POST' || request.method === 'PATCH') {
        group = { ...group, ...(request.body as Partial<Group>), revision: 2 }; failRead = true; return json(group, mode === 'create' ? 201 : 200)
      }
      if (failRead) return failure(503)
      return json(request.path === base ? { items: [group], total: 1 } : group)
    })
    cleanup = fixture.dispose
    await fixture.value.list.refetch(); await fixture.value.edit(mode === 'patch' ? group.id : undefined)
    fixture.value.draft.value.name = 'New name'
    await fixture.value.save()
    expect(fixture.value.accepted.value).toBe(true)
    expect(fixture.value.error.value).toBe('accepted')
    await fixture.value.save()
    expect(fixture.requests.filter(r => ['POST', 'PATCH'].includes(r.method))).toHaveLength(1)
    failRead = false
    const beforeRetry = fixture.requests.length
    await fixture.value.reconcile()
    expect(fixture.requests.slice(beforeRetry).every(r => r.method === 'GET')).toBe(true)
    expect(fixture.value.identity.value).toEqual({ id: group.id, revision: 2 })
    expect(fixture.value.pending.value).toBe(false)
    expect(fixture.value.confirmed.value).toBe(true)
    expect(fixture.value.dirty.value).toBe(false)
  })

  it.each(['create', 'patch'] as const)('treats a 2xx non-JSON %s response as accepted, never retryable creation failure', async mode => {
    const group = savedGroup()
    let lost = false
    let failRead = false
    const fixture = await mountSetup(useGroupDesk, request => {
      if (request.method !== 'GET') { lost = true; failRead = true; return new Response('not JSON', { status: mode === 'create' ? 201 : 200 }) }
      if (failRead) return failure(503)
      return json(request.path === base ? { items: lost || mode === 'patch' ? [group] : [], total: lost || mode === 'patch' ? 1 : 0 } : group)
    })
    cleanup = fixture.dispose
    await fixture.value.list.refetch(); await fixture.value.edit(mode === 'patch' ? group.id : undefined)
    fixture.value.draft.value.name = 'Attempted write'
    await fixture.value.save(); await fixture.value.save()
    expect(fixture.value.accepted.value).toBe(true)
    expect(fixture.value.pending.value).toBe(true)
    expect(fixture.requests.filter(r => r.method !== 'GET')).toHaveLength(1)
    failRead = false
    const readsStart = fixture.requests.length
    await fixture.value.reconcile()
    expect(fixture.requests.slice(readsStart).every(r => r.method === 'GET')).toBe(true)
    if (mode === 'patch') {
      expect(fixture.value.confirmed.value).toBe(true)
      expect(fixture.value.pending.value).toBe(false)
    } else {
      expect(fixture.value.manualRequired.value).toBe(true)
      expect(fixture.value.pending.value).toBe(true)
      expect(fixture.value.verification.value?.[0]?.id).toBe(group.id)
      fixture.value.finishReconciliation()
      expect(fixture.value.open.value).toBe(false)
      expect(fixture.value.confirmed.value).toBe(false)
    }
  })

  it.each(['network', 'body-loss', 408, 499] as const)('locks an unknown create after %s; GET cannot silently prove success', async loss => {
    let failRead = false
    const fixture = await mountSetup(useGroupDesk, request => {
      if (request.method === 'POST') {
        failRead = true
        if (loss === 'network') throw new TypeError('Synthetic response loss after send')
        if (typeof loss === 'number') return failure(loss, 'request_timeout')
        const response = new Response('{}', { status: 201 })
        response.text = async () => { throw new TypeError('Synthetic body loss') }
        return response
      }
      return failRead ? failure(503) : json({ items: [savedGroup()], total: 1 })
    })
    cleanup = fixture.dispose
    await fixture.value.list.refetch(); await fixture.value.edit()
    fixture.value.draft.value.name = 'Unknown create'
    await fixture.value.save(); await fixture.value.save()
    expect(fixture.value.accepted.value).toBe(false)
    expect(fixture.value.pending.value).toBe(true)
    expect(fixture.value.error.value).toBe('unknown')
    fixture.value.finishReconciliation()
    expect(fixture.value.pending.value).toBe(true) // read is required first
    failRead = false; await fixture.value.reconcile(); await fixture.value.save()
    expect(fixture.value.pending.value).toBe(true)
    expect(fixture.value.draft.value.name).toBe('Unknown create')
    expect(fixture.requests.filter(r => r.method === 'POST')).toHaveLength(1)
    fixture.value.finishReconciliation()
    expect(fixture.value.pending.value).toBe(false)
    expect(fixture.value.open.value).toBe(false)
    expect(fixture.value.confirmed.value).toBe(false)
  })
})
