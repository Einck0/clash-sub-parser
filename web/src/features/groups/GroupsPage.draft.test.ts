// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest'
import GroupsPage from './GroupsPage.vue'
import { button, deferred, flushRouting, inputValue, json, failure, mountRouting } from './routingTestSupport'
import type { Group } from './groupModel'
let cleanup: (() => void) | undefined
afterEach(() => { cleanup?.(); cleanup = undefined; vi.restoreAllMocks() })

const focusGroup: Group = { id: 'group-focus', revision: 1, name: 'Focus fixture', group_type: 'select', position: 4, empty_fallback_pass: true, inherit_global_filter: true, sources: [] }

it.each(['create', 'edit'] as const)('enters the %s inline group editor and returns to the same visible trigger after closing', async mode => {
  const read = deferred<Response>()
  const fixture = await mountRouting(GroupsPage, request => {
    if (request.path === '/api/v1/policies/groups/group-focus') return read.promise
    if (request.path.endsWith('/preview')) return json({ revision: 1, selection_digest: 'focus-fixture', members: [], member_count: 0, node_count: 0, candidate_count: 0, excluded_count: 0, diagnostics: [] })
    if (request.path.endsWith('/groups')) return json({ items: [focusGroup], total: 1 })
    throw new Error('Unexpected synthetic endpoint')
  })
  cleanup = fixture.dispose
  await vi.waitFor(() => expect(fixture.host.textContent).toContain('Focus fixture'))
  const trigger = mode === 'create' ? button(fixture.host, 'New group') : button(fixture.host.querySelector('.group-actions')!, 'Edit group')
  trigger.focus(); trigger.click(); await flushRouting()
  const heading = fixture.host.querySelector<HTMLElement>('.group-editor h2')!
  expect(document.activeElement).toBe(heading); expect(heading.tabIndex).toBe(-1)
  expect(heading.textContent).toBe(mode === 'create' ? 'New group' : 'Edit group')
  expect(trigger.isConnected).toBe(true)
  expect(fixture.host.querySelector<HTMLElement>('.group-workspace')!.style.display).toBe('none')
  if (mode === 'edit') {
    expect(fixture.host.querySelector('.group-editor [role="status"]')?.textContent).toBe('Reading group…')
    read.resolve(json(focusGroup)); await flushRouting()
    expect(document.activeElement).toBe(heading)
  }
  const name = fixture.host.querySelector<HTMLInputElement>('.definition input')!
  inputValue(name, 'Exact retained group draft'); name.focus(); await flushRouting()
  window.dispatchEvent(new Event('resize')); fixture.i18n.global.locale.value = 'zh-CN'; await flushRouting()
  expect(fixture.host.querySelector('.definition input')).toBe(name)
  expect(document.activeElement).toBe(name); expect(name.value).toBe('Exact retained group draft')
  fixture.i18n.global.locale.value = 'en-US'; await flushRouting()
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
  button(fixture.host, 'Back to groups').click(); await flushRouting()
  expect(fixture.host.querySelector('.group-editor')).not.toBeNull(); expect(name.value).toBe('Exact retained group draft')
  confirm.mockReturnValue(true); button(fixture.host, 'Back to groups').click(); await flushRouting()
  expect(fixture.host.querySelector('.group-editor')).toBeNull()
  expect(fixture.host.querySelector<HTMLElement>('.group-workspace')!.style.display).not.toBe('none')
  expect(document.activeElement).toBe(trigger)
  expect(fixture.requests.every(request => request.method === 'GET' || request.path.endsWith('/preview'))).toBe(true)
})

it('returns to New group after save/readback removes the edited group from the active search', async () => {
  let group = { ...focusGroup }
  let accepted = false
  const canonical = deferred<Response>()
  const fixture = await mountRouting(GroupsPage, request => {
    if (request.path === '/api/v1/policies/groups/group-focus') {
      if (request.method === 'PATCH') {
        group = { ...group, name: (request.body as { name: string }).name, revision: 2 }; accepted = true
        return json(group)
      }
      return accepted ? canonical.promise : json(group)
    }
    if (request.path.endsWith('/preview')) return json({ revision: group.revision, selection_digest: 'search-fixture', members: [], member_count: 0, node_count: 0, candidate_count: 0, excluded_count: 0, diagnostics: [] })
    if (request.path.endsWith('/groups')) return json({ items: accepted ? [] : [group], total: accepted ? 0 : 1 })
    throw new Error('Unexpected synthetic endpoint')
  })
  cleanup = fixture.dispose
  await vi.waitFor(() => expect(fixture.host.textContent).toContain('Focus fixture'))
  const search = fixture.host.querySelector<HTMLInputElement>('.group-toolbar input')!
  inputValue(search, 'Focus fixture'); await flushRouting()
  const trigger = button(fixture.host.querySelector('.group-actions')!, 'Edit group')
  const fallback = button(fixture.host, 'New group')
  trigger.focus(); trigger.click()
  await vi.waitFor(() => expect(fixture.host.querySelector('.definition input')).not.toBeNull())
  inputValue(fixture.host.querySelector<HTMLInputElement>('.definition input')!, 'Renamed outside search'); await flushRouting()
  const form = fixture.host.querySelector<HTMLFormElement>('.editor-form')!
  button(form, 'Save group').focus(); form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
  await vi.waitFor(() => expect(fixture.requests.filter(request => request.path.endsWith('/group-focus') && request.method === 'GET')).toHaveLength(2))
  expect(fixture.host.querySelector('.group-editor')).not.toBeNull()
  canonical.resolve(json(group))
  await vi.waitFor(() => expect(fixture.host.querySelector('.group-feedback')?.textContent).toContain('The server accepted the change and the canonical data was read back.'))
  expect(trigger.isConnected).toBe(false)
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
  button(fixture.host, 'Back to groups').click(); await flushRouting()
  expect(confirm).not.toHaveBeenCalled()
  expect(fixture.host.querySelector('.group-editor')).toBeNull()
  expect(document.activeElement).toBe(fallback); expect(fallback.disabled).toBe(false)
  expect(fixture.host.querySelector<HTMLElement>('.group-workspace')!.style.display).not.toBe('none')
  expect(search.value).toBe('Focus fixture')
  expect(fixture.host.querySelectorAll('.group-row')).toHaveLength(0)
  const writes = fixture.requests.filter(request => request.method !== 'GET' && !request.path.endsWith('/preview'))
  expect(writes).toHaveLength(1); expect(writes[0]).toMatchObject({ method: 'PATCH', body: { name: 'Renamed outside search', expected_revision: 1 } })
})

it('returns to New group after confirmed deletion and canonical absence remove the dialog origin', async () => {
  let deleted = false
  const canonical = deferred<Response>()
  const fixture = await mountRouting(GroupsPage, request => {
    if (request.path === '/api/v1/policies/groups/group-focus') {
      if (request.method === 'DELETE') { deleted = true; return json({}) }
      if (request.method === 'GET' && deleted) return canonical.promise
    }
    if (request.path.endsWith('/groups')) return json({ items: deleted ? [] : [focusGroup], total: deleted ? 0 : 1 })
    throw new Error('Unexpected synthetic endpoint')
  })
  cleanup = fixture.dispose
  await vi.waitFor(() => expect(fixture.host.textContent).toContain('Focus fixture'))
  const origin = button(fixture.host.querySelector('.group-actions')!, 'Delete')
  const fallback = button(fixture.host, 'New group')
  origin.click()
  await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).not.toBeNull())
  const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!
  await vi.waitFor(() => expect(document.activeElement).toBe(button(dialog, 'Cancel')))
  const confirm = button(dialog, 'Delete'); confirm.focus(); confirm.click()
  await vi.waitFor(() => expect(fixture.requests.filter(request => request.path.endsWith('/group-focus') && request.method === 'GET')).toHaveLength(1))
  expect(document.querySelector('[role="dialog"]')).toBe(dialog)
  expect(origin.isConnected).toBe(true) // acknowledgement is not canonical deletion confirmation
  canonical.resolve(failure(404))
  await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).toBeNull())
  await vi.waitFor(() => expect(document.activeElement).toBe(fallback))
  expect(origin.isConnected).toBe(false); expect(fallback.isConnected).toBe(true); expect(fallback.disabled).toBe(false)
  expect(fixture.host.querySelectorAll('.group-row')).toHaveLength(0)
  const writes = fixture.requests.filter(request => request.method !== 'GET')
  expect(writes).toHaveLength(1); expect(writes[0]).toMatchObject({ method: 'DELETE', path: '/api/v1/policies/groups/group-focus' })
  const writeIndex = fixture.requests.findIndex(request => request.method === 'DELETE')
  expect(fixture.requests.slice(writeIndex + 1).every(request => request.method === 'GET')).toBe(true)
})

it.each(['accepted-read-failure', 'unknown-read-failure', 'unknown-read-success'] as const)('focuses GET reconciliation rather than disabled group actions after %s deletion', async outcome => {
  const canonical = deferred<Response>()
  let sent = false, postWriteReads = 0
  const readFails = outcome !== 'unknown-read-success'
  const fixture = await mountRouting(GroupsPage, request => {
    if (request.path === '/api/v1/policies/groups/group-focus') {
      if (request.method === 'DELETE') {
        sent = true
        if (outcome !== 'accepted-read-failure') throw new Error('Synthetic lost delete response')
        return json({})
      }
      if (request.method === 'GET' && sent) {
        postWriteReads++
        return postWriteReads === 1 ? canonical.promise : readFails ? failure(503) : json(focusGroup)
      }
    }
    if (request.path.endsWith('/groups')) return json({ items: [focusGroup], total: 1 })
    throw new Error('Unexpected synthetic endpoint')
  })
  cleanup = fixture.dispose
  await vi.waitFor(() => expect(fixture.host.textContent).toContain('Focus fixture'))
  const origin = button(fixture.host.querySelector('.group-actions')!, 'Delete')
  const newGroup = button(fixture.host, 'New group')
  origin.click()
  await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).not.toBeNull())
  const modal = document.querySelector<HTMLElement>('[role="dialog"]')!
  const confirm = button(modal, 'Delete'); confirm.focus(); confirm.click()
  await vi.waitFor(() => expect(postWriteReads).toBe(1))
  expect(document.querySelector('[role="dialog"]')).toBe(modal)
  canonical.resolve(readFails ? failure(503) : json(focusGroup))
  await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).toBeNull())
  const read = button(fixture.host.querySelector('.group-feedback')!, 'Read accepted result')
  await vi.waitFor(() => expect(document.activeElement).toBe(read))
  expect(read.isConnected).toBe(true); expect(read.disabled).toBe(false)
  expect(origin.isConnected).toBe(true); expect(origin.disabled).toBe(true); expect(newGroup.disabled).toBe(true)
  expect(fixture.host.textContent).toContain(outcome === 'accepted-read-failure' ? 'The change was accepted, but reading it back failed.' : 'The response was lost; the write outcome is unknown.')
  expect(fixture.host.textContent).not.toContain('The server accepted the change and the canonical data was read back.')
  const retryStart = fixture.requests.length
  origin.click(); newGroup.click(); read.click()
  await vi.waitFor(() => expect(postWriteReads).toBe(2)); await flushRouting()
  expect(fixture.requests.slice(retryStart).length).toBeGreaterThan(0)
  expect(fixture.requests.slice(retryStart).every(request => request.method === 'GET')).toBe(true)
  expect(fixture.requests.filter(request => request.method === 'DELETE')).toHaveLength(1)
  expect(fixture.requests.filter(request => request.method !== 'GET')).toHaveLength(1)
  expect(origin.disabled).toBe(true); expect(newGroup.disabled).toBe(true)
})

it.each(['cancel', 'escape'] as const)('initially focuses Cancel and returns to Delete after %s without submitting deletion', async action => {
  const fixture = await mountRouting(GroupsPage, request => json({ items: [focusGroup], total: 1 }))
  cleanup = fixture.dispose
  await vi.waitFor(() => expect(fixture.host.textContent).toContain('Focus fixture'))
  const trigger = button(fixture.host.querySelector('.group-actions')!, 'Delete')
  trigger.focus(); trigger.click()
  await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).not.toBeNull())
  const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!
  const cancel = button(dialog, 'Cancel')
  await vi.waitFor(() => expect(document.activeElement).toBe(cancel))
  if (action === 'cancel') cancel.click()
  else cancel.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }))
  await vi.waitFor(() => expect(document.querySelector('[role="dialog"]')).toBeNull())
  await vi.waitFor(() => expect(document.activeElement).toBe(trigger))
  expect(fixture.host.textContent).toContain('Focus fixture')
  expect(fixture.requests.every(request => request.method === 'GET')).toBe(true)
})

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
