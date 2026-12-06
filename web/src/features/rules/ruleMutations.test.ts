// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useRuleDesk } from './useRuleDesk'
import type { PolicyRuleView, RuleCategory } from './ruleModel'
import { failure, json, mountSetup } from '../groups/routingTestSupport'
const base = '/api/v1/policies'
const rule: PolicyRuleView = { id: 'rule-1', revision_id: 'revision-1', expression: 'MATCH', builtin_target: 'DIRECT', position: 0, enabled: true }
const category: RuleCategory = { id: 'category-1', name: 'Saved category', sort_order: 1 }
let cleanup: (() => void) | undefined
afterEach(() => { cleanup?.(); cleanup = undefined })

describe('new rule desk receipt state', () => {
  it.each(['rules', 'categories'] as const)('%s create with lost 2xx JSON locks until explicit review; all retries are GET', async kind => {
    let failRead = false
    const done = vi.fn()
    const fixture = await mountSetup(useRuleDesk, request => {
      if (request.method === 'POST') { failRead = true; return new Response('invalid JSON', { status: 201 }) }
      if (failRead) return failure(503)
      return json(request.path.endsWith('/categories') ? [category] : { revision_id: 'revision-1', policy_rules: [rule], total: 1 })
    })
    cleanup = fixture.dispose
    await fixture.value.snapshot.refetch()
    const create = () => kind === 'rules' ? fixture.value.createRule({ expression: 'MATCH' }, done) : fixture.value.createCategory({ name: 'Draft' }, done)
    await create(); await create()
    expect(fixture.value.accepted.value).toBe(true)
    expect(fixture.value.pending.value).toBe(true)
    expect(done).not.toHaveBeenCalled()
    expect(fixture.requests.filter(r => r.method === 'POST')).toHaveLength(1)
    failRead = false
    const start = fixture.requests.length
    await fixture.value.reconcile(); await create()
    expect(fixture.requests.slice(start).every(r => r.method === 'GET')).toBe(true)
    expect(fixture.value.pending.value).toBe(true)
    expect(fixture.value.confirmed.value).toBe(false)
    fixture.value.finishReconciliation()
    expect(done).toHaveBeenCalledOnce()
    expect(fixture.value.pending.value).toBe(false)
    expect(fixture.value.confirmed.value).toBe(false)
  })

  it.each(['rules', 'categories'] as const)('%s update retains the lock on transport loss even after a successful read', async kind => {
    const done = vi.fn()
    const fixture = await mountSetup(useRuleDesk, request => {
      if (request.method === 'PUT') throw new TypeError('Synthetic lost response')
      return json(request.path.endsWith('/categories') ? [category] : { revision_id: 'revision-1', policy_rules: [rule], total: 1 })
    })
    cleanup = fixture.dispose
    await fixture.value.snapshot.refetch()
    const update = () => kind === 'rules' ? fixture.value.updateRule(rule.id, { enabled: false }, done) : fixture.value.updateCategory(category.id, { name: 'Changed' }, done)
    await update(); await update()
    expect(fixture.value.accepted.value).toBe(false)
    expect(fixture.value.pending.value).toBe(true)
    expect(fixture.value.error.value).toBe('unknown')
    expect(fixture.value.readReady.value).toBe(true)
    expect(done).not.toHaveBeenCalled()
    expect(fixture.requests.filter(r => r.method === 'PUT')).toHaveLength(1)
    fixture.value.finishReconciliation()
    expect(done).toHaveBeenCalledOnce()
    expect(fixture.value.confirmed.value).toBe(false)
  })

  it.each([409, 422])('keeps a definitively rejected %s rule edit available without claiming acceptance', async status => {
    const fixture = await mountSetup(useRuleDesk, request => request.method === 'PUT' ? failure(status) : json(request.path.endsWith('/categories') ? [category] : { revision_id: 'revision-1', policy_rules: [rule], total: 1 }))
    cleanup = fixture.dispose
    await fixture.value.snapshot.refetch()
    const body = { expression: 'DOMAIN-SUFFIX,no-resolve', enabled: false }
    const done = vi.fn()
    await fixture.value.updateRule(rule.id, body, done)
    expect(body).toEqual({ expression: 'DOMAIN-SUFFIX,no-resolve', enabled: false })
    expect(fixture.value.pending.value).toBe(false)
    expect(fixture.value.confirmed.value).toBe(false)
    expect(fixture.value.error.value).toBe(status === 409 ? 'conflict' : 'validation')
    expect(done).not.toHaveBeenCalled()
  })

  it.each([0, 470])('retains a real backfill count of %s across failed readback without replay', async count => {
    let failRead = false
    const fixture = await mountSetup(useRuleDesk, request => {
      if (request.path === `${base}/rules/backfill`) { failRead = true; return json({ status: 'backfilled', count }) }
      if (failRead) return failure(503)
      return json(request.path.endsWith('/categories') ? [category] : { revision_id: 'revision-1', policy_rules: [rule], total: 1 })
    })
    cleanup = fixture.dispose
    await fixture.value.snapshot.refetch()
    expect(fixture.requests.every(r => r.method === 'GET')).toBe(true)
    await fixture.value.backfill()
    expect(fixture.value.backfillReceipt.value).toEqual({ status: 'backfilled', count })
    expect(fixture.value.confirmed.value).toBe(false)
    await fixture.value.backfill()
    expect(fixture.requests.filter(r => r.method === 'POST')).toHaveLength(1)
    failRead = false
    const start = fixture.requests.length
    await fixture.value.reconcile()
    expect(fixture.requests.slice(start).every(r => r.method === 'GET')).toBe(true)
    expect(fixture.value.backfillReceipt.value?.count).toBe(count)
    expect(fixture.value.confirmed.value).toBe(true)
  })

  it('does not invent a zero backfill count for a malformed receipt', async () => {
    const fixture = await mountSetup(useRuleDesk, request => request.method === 'POST' ? json({ status: 'backfilled' }) : json(request.path.endsWith('/categories') ? [] : { revision_id: 'revision-1', policy_rules: [], total: 0 }))
    cleanup = fixture.dispose
    await fixture.value.snapshot.refetch(); await fixture.value.backfill(); await fixture.value.backfill()
    expect(fixture.value.backfillReceipt.value).toBeNull()
    expect(fixture.value.pending.value).toBe(true)
    expect(fixture.value.manualRequired.value).toBe(true)
    expect(fixture.value.confirmed.value).toBe(false)
    expect(fixture.requests.filter(r => r.method === 'POST')).toHaveLength(1)
  })
})
