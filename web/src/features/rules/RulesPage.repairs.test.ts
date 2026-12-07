// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import RulesPage from './RulesPage.vue'
import type { PolicyRuleView, RuleCategory } from './ruleModel'
import { button, deferred, failure, flushRouting, inputValue, json, mountRouting } from '../groups/routingTestSupport'
const base = '/api/v1/policies'
let cleanup: (() => void) | undefined
afterEach(() => { cleanup?.(); cleanup = undefined; vi.restoreAllMocks() })
const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]')!
const submit = (form: HTMLFormElement) => form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))

describe('RulesPage repair consumers with the real shared dialog', () => {
  it.each(['create', 'edit'] as const)('focuses the %s editor after a long category list and returns to its trigger without remounting the draft', async mode => {
    const categories: RuleCategory[] = Array.from({ length: 24 }, (_, index) => ({ id: `category-${index}`, name: `Synthetic category ${index}`, sort_order: index }))
    const rule: PolicyRuleView = { id: 'rule-1', revision_id: 'revision-1', name: 'Existing rule', expression: 'DOMAIN-SUFFIX,synthetic.example', builtin_target: 'DIRECT', enabled: true, position: 17, category_id: 'category-0' }
    const fixture = await mountRouting(RulesPage, request => json(request.path === `${base}/categories` ? categories : request.path === `${base}/groups` ? { items: [], total: 0 } : { revision_id: 'revision-1', policy_rules: [rule], total: 1 }))
    cleanup = fixture.dispose
    await vi.waitFor(() => expect(button(fixture.host, 'New rule').disabled).toBe(false))
    const categoryNodes = [...fixture.host.querySelectorAll('.category-entry')]
    const trigger = mode === 'create' ? button(fixture.host, 'New rule') : button(fixture.host.querySelector('.rule-actions')!, 'Edit')
    trigger.focus(); trigger.click(); await flushRouting()
    const heading = fixture.host.querySelector<HTMLElement>('.rule-editor h2')!
    expect(heading.tabIndex).toBe(-1); expect(document.activeElement).toBe(heading)
    expect(heading.textContent).toBe(mode === 'create' ? 'New rule' : 'Edit rule')
    expect([...fixture.host.querySelectorAll('.category-entry')]).toEqual(categoryNodes)
    const name = fixture.host.querySelector<HTMLInputElement>('.rule-fields input:not([type])')!
    const position = fixture.host.querySelector<HTMLInputElement>('.rule-fields input[type="number"]')!
    expect(position.value).toBe(mode === 'create' ? '18' : '17')
    inputValue(name, 'Exact unsaved rule'); name.focus(); await flushRouting()
    fixture.i18n.global.locale.value = 'zh-CN'; window.dispatchEvent(new Event('resize')); await flushRouting()
    expect(fixture.host.querySelector('.rule-fields input:not([type])')).toBe(name)
    expect(name.value).toBe('Exact unsaved rule'); expect(document.activeElement).toBe(name)
    fixture.i18n.global.locale.value = 'en-US'; await flushRouting()
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
    button(fixture.host, 'Close editor').click(); await flushRouting()
    expect(fixture.host.querySelector('.rule-editor')).not.toBeNull(); expect(name.value).toBe('Exact unsaved rule')
    confirm.mockReturnValue(true); button(fixture.host, 'Close editor').click(); await flushRouting()
    expect(fixture.host.querySelector('.rule-editor')).toBeNull(); expect(document.activeElement).toBe(trigger)
    expect(fixture.requests.every(request => request.method === 'GET')).toBe(true)
  })

  it.each(['category', 'search', 'still-visible'] as const)('returns to a usable workspace target after a saved edit is %s in canonical data', async visibility => {
    const categories: RuleCategory[] = [{ id: 'category-a', name: 'Category A', sort_order: 0 }, { id: 'category-b', name: 'Category B', sort_order: 1 }]
    let rule: PolicyRuleView = { id: 'rule-save', revision_id: 'revision-1', name: 'Original search needle', expression: 'DOMAIN-SUFFIX,synthetic.example', builtin_target: 'DIRECT', enabled: true, position: 17, category_id: 'category-a' }
    let accepted = false
    const canonical = deferred<Response>()
    const fixture = await mountRouting(RulesPage, request => {
      if (request.path === `${base}/rules/rule-save` && request.method === 'PUT') {
        rule = { ...rule, ...(request.body as Partial<PolicyRuleView>) }; accepted = true
        return json(rule)
      }
      if (request.path === `${base}/categories`) return json(categories)
      if (request.path === `${base}/groups`) return json({ items: [], total: 0 })
      if (request.path === `${base}/rules`) return accepted ? canonical.promise : json({ revision_id: 'revision-1', policy_rules: [rule], total: 1 })
      throw new Error('Unexpected synthetic endpoint')
    })
    cleanup = fixture.dispose
    await vi.waitFor(() => expect(button(fixture.host, 'New rule').disabled).toBe(false))
    const search = fixture.host.querySelector<HTMLInputElement>('.rules-toolbar input[type="search"]')!
    const categoryA = fixture.host.querySelector<HTMLButtonElement>('.category-entry .category-select')!
    if (visibility === 'category') categoryA.click()
    if (visibility === 'search') inputValue(search, 'Original search needle')
    await flushRouting()
    const trigger = button(fixture.host.querySelector('.rule-actions')!, 'Edit')
    const fallback = button(fixture.host, 'New rule')
    trigger.focus(); trigger.click(); await flushRouting()
    const form = fixture.host.querySelector<HTMLFormElement>('.rule-editor')!
    if (visibility === 'category') {
      const category = form.querySelector<HTMLSelectElement>('.rule-fields select')!
      category.value = 'category-b'; category.dispatchEvent(new Event('change', { bubbles: true }))
    } else inputValue(form.querySelector<HTMLInputElement>('.rule-fields input:not([type])')!, 'Saved renamed rule')
    await flushRouting()
    const save = button(form, 'Save')
    save.focus(); submit(form)
    await vi.waitFor(() => expect(fixture.requests.filter(request => request.path === `${base}/rules` && request.method === 'GET')).toHaveLength(2))
    expect(fixture.host.querySelector('.rule-editor')).toBe(form) // acknowledgement alone must not close it
    expect(fixture.requests.filter(request => request.method === 'PUT')).toHaveLength(1)
    canonical.resolve(json({ revision_id: 'revision-1', policy_rules: [rule], total: 1 }))
    await vi.waitFor(() => expect(fixture.host.querySelector('.rule-editor')).toBeNull())
    await flushRouting()
    const target = visibility === 'still-visible' ? trigger : fallback
    expect(trigger.isConnected).toBe(visibility === 'still-visible')
    expect(document.activeElement).toBe(target); expect(target.isConnected).toBe(true); expect(target.disabled).toBe(false)
    expect(document.activeElement).not.toBe(document.body)
    expect(fixture.host.querySelectorAll('.rule-row')).toHaveLength(visibility === 'still-visible' ? 1 : 0)
    if (visibility === 'category') expect(categoryA.getAttribute('aria-pressed')).toBe('true')
    if (visibility === 'search') expect(search.value).toBe('Original search needle')
    const writeIndex = fixture.requests.findIndex(request => request.method === 'PUT')
    expect(fixture.requests[writeIndex]?.body).toMatchObject(visibility === 'category' ? { category_id: 'category-b' } : { name: 'Saved renamed rule' })
    expect(fixture.requests.slice(writeIndex + 1).every(request => request.method === 'GET')).toBe(true)
  })

  it.each(['rule', 'category'] as const)('returns to New rule after %s DELETE and canonical row removal close the confirmation', async kind => {
    const category: RuleCategory = { id: 'delete-category', name: 'Delete category fixture', sort_order: 0 }
    const rule: PolicyRuleView = { id: 'delete-rule', revision_id: 'revision-1', name: 'Delete rule fixture', expression: 'DOMAIN-SUFFIX,synthetic.example', builtin_target: 'DIRECT', enabled: true, position: 0, category_id: category.id }
    const path = kind === 'rule' ? `${base}/rules/${rule.id}` : `${base}/categories/${category.id}`
    let deleted = false
    const canonical = deferred<Response>()
    const fixture = await mountRouting(RulesPage, request => {
      if (request.path === path && request.method === 'DELETE') { deleted = true; return json({}) }
      if (request.path === `${base}/categories`) return json(deleted && kind === 'category' ? [] : [category])
      if (request.path === `${base}/groups`) return json({ items: [], total: 0 })
      if (request.path === `${base}/rules`) return deleted ? canonical.promise : json({ revision_id: 'revision-1', policy_rules: [rule], total: 1 })
      throw new Error('Unexpected synthetic endpoint')
    })
    cleanup = fixture.dispose
    await vi.waitFor(() => expect(button(fixture.host, 'New rule').disabled).toBe(false))
    const origin = button(fixture.host.querySelector(kind === 'rule' ? '.rule-actions' : '.category-tools')!, 'Delete')
    const fallback = button(fixture.host, 'New rule')
    origin.click()
    await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).not.toBeNull())
    const modal = dialog()
    await vi.waitFor(() => expect(document.activeElement).toBe(button(modal, 'Cancel')))
    const confirm = button(modal, 'Confirm'); confirm.focus(); confirm.click()
    await vi.waitFor(() => expect(fixture.requests.filter(request => request.path === `${base}/rules` && request.method === 'GET')).toHaveLength(2))
    expect(dialog()).toBe(modal); expect(origin.isConnected).toBe(true)
    canonical.resolve(json({ revision_id: 'revision-1', policy_rules: kind === 'rule' ? [] : [{ ...rule, category_id: '', category: '' }], total: kind === 'rule' ? 0 : 1 }))
    await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).toBeNull())
    await vi.waitFor(() => expect(document.activeElement).toBe(fallback))
    expect(origin.isConnected).toBe(false); expect(fallback.isConnected).toBe(true); expect(fallback.disabled).toBe(false)
    expect(fixture.host.querySelectorAll('.rule-row')).toHaveLength(kind === 'rule' ? 0 : 1)
    const writes = fixture.requests.filter(request => request.method !== 'GET')
    expect(writes).toHaveLength(1); expect(writes[0]).toMatchObject({ method: 'DELETE', path })
    const writeIndex = fixture.requests.findIndex(request => request.method === 'DELETE')
    expect(fixture.requests.slice(writeIndex + 1).every(request => request.method === 'GET')).toBe(true)
  })

  const pendingDeletes = (['rule', 'category'] as const).flatMap(kind => (['accepted-read-failure', 'unknown-read-failure', 'unknown-read-success'] as const).map(outcome => ({ kind, outcome })))
  it.each(pendingDeletes)('focuses GET reconciliation for $kind deletion after $outcome with business actions still locked', async ({ kind, outcome }) => {
    const category: RuleCategory = { id: 'pending-category', name: 'Pending category', sort_order: 0 }
    const rule: PolicyRuleView = { id: 'pending-rule', revision_id: 'revision-1', name: 'Pending rule', expression: 'MATCH', builtin_target: 'DIRECT', enabled: true, position: 0, category_id: category.id }
    const path = kind === 'rule' ? `${base}/rules/${rule.id}` : `${base}/categories/${category.id}`
    const snapshot = () => json({ revision_id: 'revision-1', policy_rules: [rule], total: 1 })
    const canonical = deferred<Response>()
    let sent = false, postWriteReads = 0
    const readFails = outcome !== 'unknown-read-success'
    const fixture = await mountRouting(RulesPage, request => {
      if (request.path === path && request.method === 'DELETE') {
        sent = true
        if (outcome !== 'accepted-read-failure') throw new Error('Synthetic lost delete response')
        return json({})
      }
      if (request.path === `${base}/categories`) return json([category])
      if (request.path === `${base}/groups`) return json({ items: [], total: 0 })
      if (request.path === `${base}/rules`) {
        if (!sent) return snapshot()
        postWriteReads++
        return postWriteReads === 1 ? canonical.promise : readFails ? failure(503) : snapshot()
      }
      throw new Error('Unexpected synthetic endpoint')
    })
    cleanup = fixture.dispose
    await vi.waitFor(() => expect(button(fixture.host, 'New rule').disabled).toBe(false))
    const origin = button(fixture.host.querySelector(kind === 'rule' ? '.rule-actions' : '.category-tools')!, 'Delete')
    const newRule = button(fixture.host, 'New rule')
    origin.click()
    await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).not.toBeNull())
    const modal = dialog(), confirm = button(modal, 'Confirm')
    confirm.focus(); confirm.click()
    await vi.waitFor(() => expect(postWriteReads).toBe(1))
    expect(dialog()).toBe(modal)
    canonical.resolve(readFails ? failure(503) : snapshot())
    await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).toBeNull())
    const read = button(fixture.host.querySelector('.write-feedback')!, 'Read accepted result')
    await vi.waitFor(() => expect(document.activeElement).toBe(read))
    expect(read.isConnected).toBe(true); expect(read.disabled).toBe(false)
    expect(origin.isConnected).toBe(true); expect(origin.disabled).toBe(true); expect(newRule.disabled).toBe(true)
    expect(fixture.host.textContent).toContain(outcome === 'accepted-read-failure' ? 'The write was accepted, but reading the result failed.' : 'The response was lost; the write outcome is unknown.')
    expect(fixture.host.textContent).not.toContain('The write was accepted and current rules and categories were read back.')
    const retryStart = fixture.requests.length
    origin.click(); newRule.click(); read.click()
    await vi.waitFor(() => expect(postWriteReads).toBe(2)); await flushRouting()
    expect(fixture.requests.slice(retryStart).length).toBeGreaterThan(0)
    expect(fixture.requests.slice(retryStart).every(request => request.method === 'GET')).toBe(true)
    expect(fixture.requests.filter(request => request.method === 'DELETE')).toHaveLength(1)
    expect(fixture.requests.filter(request => request.method !== 'GET')).toHaveLength(1)
    expect(origin.disabled).toBe(true); expect(newRule.disabled).toBe(true)
  })

  it.each(['rule', 'category'] as const)('keeps the exact %s Delete origin after Cancel with no deletion', async kind => {
    const category: RuleCategory = { id: 'cancel-category', name: 'Retained category', sort_order: 0 }
    const rule: PolicyRuleView = { id: 'cancel-rule', revision_id: 'revision-1', name: 'Retained rule', expression: 'MATCH', builtin_target: 'DIRECT', enabled: true, position: 0, category_id: category.id }
    const fixture = await mountRouting(RulesPage, request => json(request.path === `${base}/categories` ? [category] : request.path === `${base}/groups` ? { items: [], total: 0 } : { revision_id: 'revision-1', policy_rules: [rule], total: 1 }))
    cleanup = fixture.dispose
    await vi.waitFor(() => expect(button(fixture.host, 'New rule').disabled).toBe(false))
    const origin = button(fixture.host.querySelector(kind === 'rule' ? '.rule-actions' : '.category-tools')!, 'Delete')
    origin.click()
    await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).not.toBeNull())
    await vi.waitFor(() => expect(document.activeElement).toBe(button(dialog(), 'Cancel')))
    button(dialog(), 'Cancel').click()
    await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).toBeNull())
    await vi.waitFor(() => expect(document.activeElement).toBe(origin))
    expect(origin.isConnected).toBe(true); expect(origin.disabled).toBe(false)
    expect(fixture.host.querySelectorAll('.rule-row')).toHaveLength(1)
    expect(fixture.requests.every(request => request.method === 'GET')).toBe(true)
  })

  it.each(['create', 'update'] as const)('keeps category %s error and GET-only reconciliation reachable inside the modal', async mode => {
    let categories: RuleCategory[] = mode === 'update' ? [{ id: 'category-1', name: 'Existing', sort_order: 0 }] : []
    let failRead = false
    const fixture = await mountRouting(RulesPage, request => {
      if (request.method !== 'GET') {
        const body = request.body as { name: string; sort_order: number }
        categories = [{ id: 'category-1', ...body }]; failRead = true; return json(categories[0], mode === 'create' ? 201 : 200)
      }
      if (request.path === `${base}/categories`) return failRead ? failure(503) : json(categories)
      if (request.path === `${base}/rules`) return json({ revision_id: 'revision-1', policy_rules: [], total: 0 })
      if (request.path === `${base}/groups`) return json({ items: [], total: 0 })
      throw new Error('Unexpected synthetic endpoint')
    })
    cleanup = fixture.dispose
    await vi.waitFor(() => expect(button(fixture.host, 'Add category').disabled).toBe(false))
    if (mode === 'create') button(fixture.host, 'Add category').click()
    else button(fixture.host.querySelector('.category-entry')!, 'Edit').click()
    await vi.waitFor(() => expect(dialog()).toBeTruthy())
    const name = dialog().querySelector<HTMLInputElement>('input:not([type="number"])')!
    inputValue(name, 'Exact category draft')
    await flushRouting()
    submit(dialog().querySelector('form')!)
    await vi.waitFor(() => expect(dialog().textContent).toContain('The write was accepted, but reading the result failed'))
    expect(name.value).toBe('Exact category draft')
    expect(button(dialog(), 'Save').disabled).toBe(true)
    const retry = button(dialog(), 'Read accepted result')
    expect(retry.disabled).toBe(false)
    retry.focus(); expect(document.activeElement).toBe(retry)
    dialog().querySelector<HTMLButtonElement>('[aria-label="Close"]')!.click()
    await flushRouting()
    expect(dialog()).toBeTruthy() // cannot dismiss and replay the consumed create
    submit(dialog().querySelector('form')!)
    expect(fixture.requests.filter(r => r.method !== 'GET')).toHaveLength(1)
    failRead = false
    const retryStart = fixture.requests.length
    button(dialog(), 'Read accepted result').click()
    await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).toBeNull())
    expect(fixture.requests.slice(retryStart).every(r => r.method === 'GET')).toBe(true)
    expect(fixture.host.textContent).toContain('Exact category draft')
    expect(fixture.requests.filter(r => r.method !== 'GET')).toHaveLength(1)
  })

  it('renders a rejected category validation error inside the still-editable modal without losing input', async () => {
    const fixture = await mountRouting(RulesPage, request => request.method === 'POST' ? failure(422) : json(request.path === `${base}/categories` ? [] : request.path === `${base}/groups` ? { items: [], total: 0 } : { revision_id: 'revision-1', policy_rules: [], total: 0 }))
    cleanup = fixture.dispose
    await vi.waitFor(() => expect(button(fixture.host, 'Add category').disabled).toBe(false))
    button(fixture.host, 'Add category').click()
    await vi.waitFor(() => expect(dialog()).toBeTruthy())
    const name = dialog().querySelector<HTMLInputElement>('input:not([type="number"])')!
    inputValue(name, 'Invalid but retained'); await flushRouting(); submit(dialog().querySelector('form')!)
    await vi.waitFor(() => expect(dialog().textContent).toContain('The server rejected'))
    expect(name.value).toBe('Invalid but retained')
    expect(button(dialog(), 'Save').disabled).toBe(false)
  })

  it.each([
    'DOMAIN-SUFFIX,no-resolve',
    'AND,((IP-CIDR,10.0.0.0/8,no-resolve),(DOMAIN-SUFFIX,example.com))',
  ])('preserves the complete %s expression through the actual editor and save request', async expression => {
    let rules: PolicyRuleView[] = []
    const fixture = await mountRouting(RulesPage, request => {
      if (request.method === 'POST') {
        rules = [{ ...(request.body as PolicyRuleView), id: 'rule-1' }]; return json(rules[0], 201)
      }
      return json(request.path === `${base}/categories` ? [] : request.path === `${base}/groups` ? { items: [], total: 0 } : { revision_id: 'revision-1', policy_rules: rules, total: rules.length })
    })
    cleanup = fixture.dispose
    await vi.waitFor(() => expect(button(fixture.host, 'New rule').disabled).toBe(false))
    button(fixture.host, 'New rule').click(); await flushRouting()
    const textarea = fixture.host.querySelector('textarea')!
    inputValue(textarea, expression); await flushRouting()
    const checkbox = fixture.host.querySelector<HTMLInputElement>('.rule-fields input[type="checkbox"]')!
    expect(checkbox.disabled).toBe(true)
    expect(checkbox.checked).toBe(false)
    submit(fixture.host.querySelector('.rule-editor') as HTMLFormElement)
    await vi.waitFor(() => expect(fixture.requests.filter(r => r.method === 'POST')).toHaveLength(1))
    expect(fixture.requests.find(r => r.method === 'POST')?.body).toMatchObject({ expression })
    await vi.waitFor(() => expect(fixture.host.querySelector('.rule-editor')).toBeNull())
  })

  it.each([0, 470])('requires confirmation and displays the actual backfill receipt %s through read recovery', async count => {
    let failRead = false
    const fixture = await mountRouting(RulesPage, request => {
      if (request.path === `${base}/rules/backfill`) { failRead = true; return json({ status: 'backfilled', count }) }
      if (request.path === `${base}/categories`) return failRead ? failure(503) : json([])
      return json(request.path === `${base}/groups` ? { items: [], total: 0 } : { revision_id: 'revision-1', policy_rules: [], total: 0 })
    })
    cleanup = fixture.dispose
    await vi.waitFor(() => expect(button(fixture.host, 'Restore rule dataset').disabled).toBe(false))
    expect(fixture.requests.filter(r => r.method === 'POST')).toHaveLength(0)
    button(fixture.host, 'Restore rule dataset').click()
    await vi.waitFor(() => expect(dialog()).toBeTruthy())
    expect(fixture.requests.filter(r => r.method === 'POST')).toHaveLength(0)
    button(dialog(), 'Confirm').click()
    await vi.waitFor(() => expect(fixture.host.querySelector('[data-testid="backfill-receipt"]')?.textContent).toContain(`Backfill receipt: ${count} rules. Reading the current data is not yet confirmed.`))
    await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).toBeNull())
    expect(button(fixture.host, 'Restore rule dataset').disabled).toBe(true)
    failRead = false
    const start = fixture.requests.length
    button(fixture.host, 'Read accepted result').click()
    await vi.waitFor(() => expect(fixture.host.querySelector('[data-testid="backfill-receipt"]')?.textContent).toContain(`Backfill receipt: ${count} rules. Current data has been read back.`))
    expect(fixture.requests.slice(start).every(r => r.method === 'GET')).toBe(true)
    expect(fixture.requests.filter(r => r.method === 'POST')).toHaveLength(1)
  })
})
