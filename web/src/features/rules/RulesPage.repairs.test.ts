// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import RulesPage from './RulesPage.vue'
import type { PolicyRuleView, RuleCategory } from './ruleModel'
import { button, failure, flushRouting, inputValue, json, mountRouting } from '../groups/routingTestSupport'
const base = '/api/v1/policies'
let cleanup: (() => void) | undefined
afterEach(() => { cleanup?.(); cleanup = undefined; vi.restoreAllMocks() })
const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]')!
const submit = (form: HTMLFormElement) => form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))

describe('RulesPage repair consumers with the real shared dialog', () => {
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
