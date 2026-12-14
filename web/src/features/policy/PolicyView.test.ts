// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import PolicyView from './PolicyView.vue'
import { api, ApiError } from '../../api/client'
import { setLocale } from '../../locales'
import type { PolicyGroup } from './policyTypes'

describe('PolicyView Topology & Drawer Linkage', () => {
  let container: HTMLDivElement
  let app: ReturnType<typeof createApp> | null = null

  const mockGroups: PolicyGroup[] = [
    {
      id: 'grp-1',
      name: 'Proxy Group 1',
      group_type: 'select',
      edges: [{ id: 'edge-1', parent_group_id: 'grp-1', node_logical_id: 'node-hk-01', position: 0 }],
    },
    {
      id: 'grp-2',
      name: 'Auto Select Group',
      group_type: 'urltest',
      edges: [],
    },
  ]

  beforeEach(() => {
    setLocale('zh-CN')
    container = document.createElement('div')
    document.body.appendChild(container)

    if (!HTMLDialogElement.prototype.showModal) {
      HTMLDialogElement.prototype.showModal = function (this: HTMLDialogElement) {
        this.open = true
      }
    }
    if (!HTMLDialogElement.prototype.close) {
      HTMLDialogElement.prototype.close = function (this: HTMLDialogElement) {
        this.open = false
      }
    }

    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/policies/groups') {
        return { items: [...mockGroups], total: 2 }
      }
      if (path === '/api/v1/policies/global-node-filter') {
        return { spec: { conditions: [] }, empty_fallback_pass: true, updated_at: 'now' }
      }
      if (path === '/api/v1/policies/rules') {
        return { items: [], total: 0 }
      }
      if (path === '/api/v1/nodes') {
        return { items: [{ logical_id: 'node-hk-01', display_name: 'HK Node 1', active: true, protocol: 'ss' }], total: 1 }
      }
      return { items: [], total: 0 }
    })
  })

  afterEach(() => {
    if (app) {
      app.unmount()
      app = null
    }
    container.remove()
    setLocale('zh-CN')
    vi.restoreAllMocks()
  })

  async function mountPolicyView() {
    app = createApp({
      render() {
        return h(PolicyView)
      },
    })
    app.mount(container)
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))
  }

  it('keeps a confirmed empty inventory visible while the same group query reloads', async () => {
    const initial = vi.mocked(api.get).getMockImplementation()!
    vi.mocked(api.get).mockImplementation(async (path, options) => path === '/api/v1/policies/groups'
      ? { items: [], total: 0 } : initial(path, options))
    vi.spyOn(api, 'post').mockResolvedValue({ valid: true, issues: [] })
    await mountPolicyView()
    const empty = container.querySelector('[data-testid="empty-state"]')
    expect(empty).not.toBeNull()
    const pending: Array<(value: unknown) => void> = []
    vi.mocked(api.get).mockImplementation((path, options) => path === '/api/v1/policies/groups'
      ? new Promise(resolve => { pending.push(resolve) }) : initial(path, options))
    const search = container.querySelector<HTMLInputElement>('[data-testid="policy-group-search-input"]')!
    vi.useFakeTimers()
    try {
      search.value = ''
      search.dispatchEvent(new Event('input', { bubbles: true }))
      await vi.advanceTimersByTimeAsync(300)
      expect(pending).toHaveLength(1)
      expect(container.querySelector('[data-testid="empty-state"]')).toBe(empty)
      expect(container.querySelector('.skeleton')).toBeNull()
      pending.forEach(resolve => resolve({ items: [], total: 0 }))
      await vi.advanceTimersByTimeAsync(0)
    } finally {
      vi.useRealTimers()
    }
  })

  it('warns about a partial move, disables stale writes and retries only the read before using fresh revisions', async () => {
    const first = { ...mockGroups[0], position: 10, revision: 3 }
    const second = { ...mockGroups[1], position: 20, revision: 5 }
    const read = vi.mocked(api.get).getMockImplementation()!
    const get = vi.mocked(api.get).mockImplementation(async (path, options) => {
      if (path.endsWith('/groups')) return { items: [first, second], total: 2 }
      return read(path, options)
    })
    vi.spyOn(api, 'post').mockResolvedValue({ valid: true, issues: [] })
    const patch = vi.spyOn(api, 'patch').mockResolvedValueOnce({ ...first, position: 20, revision: 4 })
      .mockRejectedValueOnce(new ApiError(409, 'revision_conflict', 'Version changed'))
      .mockResolvedValue({})
    await mountPolicyView()
    const button = (id: string) => container.querySelector<HTMLButtonElement>(`[data-testid="${id}"]`)!
    const warning = () => container.querySelector('[data-testid="group-order-warning"]')?.textContent
    get.mockClear()
    get.mockRejectedValueOnce(new Error('Order unavailable'))
      .mockResolvedValueOnce({ items: [{ ...second, position: 5, revision: 8 }, { ...first, position: 20, revision: 4 }], total: 2 })
      .mockResolvedValueOnce({ items: [{ ...first, position: 5, revision: 5 }, { ...second, position: 20, revision: 9 }], total: 2 })
    button('group-move-down-btn').click()
    button('group-move-down-btn').click()
    await vi.waitFor(() => expect(warning()).toContain('Order unavailable'))
    expect(warning()).toContain('仅部分生效')
    expect(warning()).toContain('Version changed')
    for (const id of ['group-open-btn', 'group-sources-btn', 'group-delete-btn', 'group-move-down-btn', 'add-group-btn']) {
      expect(button(id).disabled).toBe(true)
    }
    expect(patch).toHaveBeenCalledTimes(2)
    expect(get).toHaveBeenCalledOnce()
    button('group-order-retry').click()
    button('group-order-retry').click()
    await vi.waitFor(() => expect(warning()).toContain('已读取服务端当前排序和版本'))
    expect(get).toHaveBeenCalledTimes(2)
    expect(patch).toHaveBeenCalledTimes(2)
    expect(button('group-open-btn').textContent).toBe(second.name)
    expect(button('group-move-down-btn').disabled).toBe(false)
    button('group-move-down-btn').click()
    await vi.waitFor(() => expect(button('group-open-btn').textContent).toBe(first.name))
    expect(patch).toHaveBeenNthCalledWith(3, '/api/v1/policies/groups/grp-2', { position: 20, expected_revision: 8 })
    expect(patch).toHaveBeenNthCalledWith(4, '/api/v1/policies/groups/grp-1', { position: 5, expected_revision: 4 })
    expect(warning()).toBeUndefined()
  })

  it('preserves a failed deletion target in the confirmation and retries the same group', async () => {
    vi.spyOn(api, 'post').mockResolvedValue({ valid: true, issues: [] })
    const remove = vi.spyOn(api, 'delete').mockRejectedValueOnce(new Error('Group deletion rejected')).mockResolvedValueOnce({})
    await mountPolicyView()
    container.querySelector<HTMLButtonElement>('[data-testid="group-delete-btn"]')!.click()
    await nextTick()
    await nextTick()
    const confirm = container.querySelector<HTMLButtonElement>('dialog[open] [data-testid="confirm-modal-confirm"]')!
    expect(confirm).not.toBeNull()
    confirm.click()
    await vi.waitFor(() => expect(container.querySelector('dialog[open] [role="alert"]')?.textContent).toContain('Group deletion rejected'))
    expect(container.querySelector('dialog[open]')?.textContent).toContain('Proxy Group 1')
    confirm.click()
    await vi.waitFor(() => expect(container.querySelector('dialog[open]')).toBeNull())
    expect(remove.mock.calls.map(([path]) => path)).toEqual(['/api/v1/policies/groups/grp-1', '/api/v1/policies/groups/grp-1'])
  })

  it('renders policy groups and supports selecting a node to open drawer', async () => {
    await mountPolicyView()

    const cards = container.querySelectorAll('[data-testid="group-card"]')
    expect(cards.length).toBe(2)

    // The named business action opens editing; disclosure only reviews source order.
    const firstCardHeader = cards[0].querySelector('[data-testid="group-open-btn"]') as HTMLButtonElement | null
    expect(firstCardHeader).not.toBeNull()
    firstCardHeader?.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    // Drawer should open and document should contain Policy Editor dialog
    const dialog = document.body.querySelector('[role="dialog"]')
    expect(dialog).not.toBeNull()
    expect(dialog?.textContent).toContain('编辑策略组')
    expect(dialog?.querySelector('input')?.value).toBe('Proxy Group 1')

    expect(cards[0].getAttribute('aria-current')).toBe('true')
  })

  it('cancels drawer and resets selected group without persisting changes', async () => {
    const put = vi.spyOn(api, 'put')
    const patch = vi.spyOn(api, 'patch')
    await mountPolicyView()

    const cards = container.querySelectorAll('[data-testid="group-card"]')
    const firstCardHeader = cards[0].querySelector('[data-testid="group-open-btn"]') as HTMLButtonElement | null
    firstCardHeader?.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    const dialog = document.body.querySelector('[role="dialog"]')
    const cancelBtn = Array.from(dialog?.querySelectorAll('button') || []).find((b) => b.textContent?.includes('取消'))
    expect(cancelBtn).toBeDefined()
    cancelBtn?.click()
    await nextTick()
    // Trigger transition completion event in jsdom environment if transition hook is waiting
    dialog?.dispatchEvent(new Event('transitionend'))
    await nextTick()

    expect(document.body.querySelector('[role="dialog"]')).toBeNull()
    expect(cards[0].getAttribute('aria-current')).toBe('false')
    expect(put).not.toHaveBeenCalled()
    expect(patch).not.toHaveBeenCalled()
  })

  it('saves group updates and updates topology state reactively', async () => {
    let saved = false
    vi.spyOn(api, 'get').mockImplementation(async (path) => {
      if (path.endsWith('/groups')) return { items: saved ? [{ ...mockGroups[0], name: 'Proxy Group Renamed' }, mockGroups[1]] : [...mockGroups], total: 2 }
      if (path.endsWith('/rules')) return { policy_rules: [], admission_rules: [] }
      return { items: [], spec: { conditions: [] } }
    })
    const putSpy = vi.spyOn(api, 'put').mockImplementationOnce(async () => {
      saved = true
      return { id: 'grp-1', name: 'Proxy Group Renamed', group_type: 'select', edges: [], empty_fallback_pass: false }
    })

    await mountPolicyView()

    const cards = container.querySelectorAll('[data-testid="group-card"]')
    const firstCardHeader = cards[0].querySelector('[data-testid="group-open-btn"]') as HTMLButtonElement | null
    firstCardHeader?.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    const dialog = document.body.querySelector('[role="dialog"]')
    const input = dialog?.querySelector('input') as HTMLInputElement | null
    expect(input).not.toBeNull()
    if (input) {
      input.value = 'Proxy Group Renamed'
      input.dispatchEvent(new Event('input'))
    }

    const submitBtn = dialog?.querySelector('button[type="submit"]') as HTMLButtonElement | null
    submitBtn?.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    expect(putSpy).toHaveBeenCalledWith('/api/v1/policies/groups/grp-1', expect.objectContaining({
      name: 'Proxy Group Renamed',
      group_type: 'select',
    }))

    // UI card updates to new name
    expect(container.textContent).toContain('Proxy Group Renamed')
  })

  it('reports an acknowledged save separately when the follow-up topology read fails and clears it after a successful read', async () => {
    let saved = false
    let failTopologyRead = false
    vi.spyOn(api, 'get').mockImplementation(async (path, options) => {
      if (path.endsWith('/groups')) {
        if (options?.params?.page_size === 100 && failTopologyRead) throw new Error('topology refresh unavailable')
        const groups = saved ? [{ ...mockGroups[0], name: 'Saved Group Name' }, mockGroups[1]] : [...mockGroups]
        return { items: groups, total: groups.length }
      }
      if (path.endsWith('/rules')) return { policy_rules: [], admission_rules: [] }
      return { items: [], spec: { conditions: [] } }
    })
    vi.spyOn(api, 'post').mockResolvedValue({ valid: true, revision_id: 'fixture' })
    const put = vi.spyOn(api, 'put').mockImplementation(async () => {
      saved = true
      failTopologyRead = true
      return { id: 'grp-1', name: 'Saved Group Name', group_type: 'select', sources: [] }
    })

    await mountPolicyView()
    container.querySelector<HTMLButtonElement>('[data-testid="group-open-btn"]')!.click()
    await nextTick()
    const dialog = document.body.querySelector('[role="dialog"]')!
    const name = dialog.querySelector<HTMLInputElement>('[data-testid="stage-candidate-scope"] input[type="text"]')!
    name.value = 'Saved Group Name'
    name.dispatchEvent(new Event('input', { bubbles: true }))
    await nextTick()
    dialog.querySelector<HTMLButtonElement>('[data-testid="policy-sheet-save-btn"]')!.click()
    await vi.waitFor(() => expect(container.querySelector('[data-testid="group-write-sync-notice"]')).not.toBeNull())

    const notice = container.querySelector('[data-testid="group-write-sync-notice"]')!
    expect(notice.textContent).toContain('策略组已保存')
    expect(notice.textContent).toContain('topology refresh unavailable')
    expect(container.querySelector('[data-testid="topology-error-banner"]')).toBeNull()
    expect(container.querySelector('[data-testid="error-state-card"]')).toBeNull()
    expect(container.querySelector('[data-testid="group-open-btn"]')?.textContent).toContain('Saved Group Name')
    expect(container.querySelector<HTMLButtonElement>('[data-testid="add-group-btn"]')!.disabled).toBe(true)
    expect(document.body.querySelector('[role="dialog"]')).toBeNull()
    setLocale('en-US')
    await nextTick()
    expect(notice.textContent).toContain('The group was saved')

    failTopologyRead = false
    container.querySelector<HTMLButtonElement>('[data-testid="group-write-sync-retry"]')!.click()
    await vi.waitFor(() => expect(container.querySelector('[data-testid="group-write-sync-notice"]')).toBeNull())
    expect(container.querySelector<HTMLButtonElement>('[data-testid="add-group-btn"]')!.disabled).toBe(false)
    expect(put).toHaveBeenCalledOnce()
    expect(put).toHaveBeenCalledWith('/api/v1/policies/groups/grp-1', expect.objectContaining({ name: 'Saved Group Name' }))
  })

  it('verifies PolicyEditorSheet responsive max-height dynamic viewport styling', async () => {
    await mountPolicyView()

    const cards = container.querySelectorAll('[data-testid="group-card"]')
    const firstCardHeader = cards[0].querySelector('[data-testid="group-open-btn"]') as HTMLButtonElement | null
    firstCardHeader?.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    const dialog = document.body.querySelector('[role="dialog"]')
    expect(dialog).not.toBeNull()
    // Drawer owns the overlay surface and keeps a bounded, scrollable body.
    expect(dialog?.className).toContain('adaptive-surface-sheet')
    expect(dialog?.className).toContain('md:max-w-4xl')
    expect(dialog?.className).toContain('lg:max-w-6xl')
  })

  it('renders ErrorStateCard degraded card on fetch failure and provides retry', async () => {
    vi.spyOn(api, 'get').mockRejectedValueOnce(new Error('加载策略组失败'))
    await mountPolicyView()

    const errorCard = container.querySelector('[data-testid="error-state-card"]')
    expect(errorCard).not.toBeNull()
    expect(errorCard?.textContent).toContain('加载策略组失败')
  })

  it('does not render admission or routing tabs, and provides a direct link to /#/rules', async () => {
    await mountPolicyView()

    // No admission tab or cards
    expect(container.querySelector('[data-testid="admission-rule-card"]')).toBeNull()
    const tabs = Array.from(container.querySelectorAll('button'))
    expect(tabs.some((b) => b.textContent?.includes('准入规则'))).toBe(false)

    // Direct link to rules
    const rulesLink = container.querySelector('[data-testid="rules-nav-link"]') as HTMLAnchorElement | null
    expect(rulesLink).not.toBeNull()
    expect(rulesLink?.getAttribute('href')).toBe('#/rules')
    expect(rulesLink?.textContent).toContain('分流规则')
  })

  it('opens Global Filter modal, displays precedence info, and saves updated conditions', async () => {
    const putSpy = vi.spyOn(api, 'put').mockResolvedValueOnce({
      spec: {
        conditions: [
          { field: 'protocol', op: 'equals', value: 'ss' },
          { field: 'display_name', op: 'contains', value: 'premium' },
        ],
      },
      updated_at: '2026-09-25T12:00:00Z',
    })

    await mountPolicyView()

    // Find and click Global Filter button
    const globalFilterBtn = container.querySelector('[data-testid="global-filter-btn"]') as HTMLButtonElement | null
    expect(globalFilterBtn).not.toBeNull()
    globalFilterBtn?.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    // Verify modal opened
    const allDialogs = Array.from(document.body.querySelectorAll('dialog'))
    const modal = allDialogs.find((d) => d.textContent?.includes('全局节点筛选'))
    expect(modal).toBeDefined()
    expect(modal?.textContent).toContain('按 AND（全部满足）筛选')
    const scope = modal?.querySelector<HTMLDetailsElement>('[data-testid="global-filter-settings"] details')!
    expect(scope.open).toBe(false)
    scope.querySelector('summary')!.click()
    await nextTick()
    expect(scope.open).toBe(true)
    expect(scope.textContent).toContain('当前连接版本最新有效检测')
    expect(scope.textContent).toContain('专用线路组可在策略组中关闭继承')
    expect(scope.textContent).toContain('节点停用、来源禁用和安全限制仍然生效')
    expect(modal?.textContent).not.toContain('硬性准入规则')
    expect(modal?.textContent).not.toContain('全量准入节点')
    expect(modal?.textContent).not.toContain('通过准入的节点')
    expect(modal?.textContent).toContain('全局节点筛选')

    // The Policy shortcut uses the same validated settings editor.
    const emptyPass = modal?.querySelector('[data-testid="global-empty-pass"]') as HTMLInputElement
    expect(emptyPass).toBeTruthy()
    emptyPass.click()
    await nextTick()

    const saveBtn = modal?.querySelector('[data-testid="filter-save"]') as HTMLButtonElement
    expect(saveBtn).toBeTruthy()
    saveBtn.click()
    await nextTick()

    expect(putSpy).toHaveBeenCalledWith('/api/v1/policies/global-node-filter', {
      spec: { conditions: [] }, empty_fallback_pass: false,
    })
  })

  it('renders GroupCard with custom filter conditions and dynamic pool indicator when expanded', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/policies/groups') {
        return {
          items: [
            {
              id: 'grp-dynamic',
              name: 'Dynamic Fast Nodes',
              group_type: 'urltest',
              edges: [],
              node_filter: {
                conditions: [
                  { field: 'probe_latency_ms', op: 'lte', probe_kind: 'baseline', value: '150' },
                ],
              },
            },
          ],
          total: 1,
        }
      }
      return { items: [], total: 0 }
    })

    await mountPolicyView()

    const cards = container.querySelectorAll('[data-testid="group-card"]')
    expect(cards.length).toBe(1)
    expect(cards[0].textContent).toContain('来源 1')

    const header = cards[0].querySelector('[data-testid="group-disclosure-btn"]') as HTMLButtonElement | null
    expect(header?.getAttribute('aria-expanded')).toBe('false')
    header?.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    // Legacy input becomes one independent matching source, never a group wrapper.
    expect(header?.getAttribute('aria-expanded')).toBe('true')
    expect(cards[0].querySelectorAll('ol > li')).toHaveLength(1)
    expect(cards[0].querySelector('ol > li')?.textContent).toContain('加入')
    expect(cards[0].querySelector('ol > li')?.textContent).toContain('属性筛选')
    expect(cards[0].querySelector('ol > li')?.textContent).toContain('1 项条件')
    expect(cards[0].textContent).not.toContain('策略组筛选条件')
  })

  it('confirms single-entry navigation link to /#/rules without duplicate routing rules cards', async () => {
    await mountPolicyView()

    // No policy rule cards
    expect(container.querySelector('[data-testid^="policy-rule-card-"]')).toBeNull()

    // Rules navigation link is present and points to #/rules
    const rulesLink = container.querySelector('[data-testid="rules-nav-link"]') as HTMLAnchorElement | null
    expect(rulesLink).not.toBeNull()
    expect(rulesLink?.tagName.toLowerCase()).toBe('a')
    expect(rulesLink?.getAttribute('href')).toBe('#/rules')
  })

  it('editor has no PASS toggle and preserves archived regex/not_regex through edit and save', async () => {
    const expression = '去掉x(?:[0-5](?:\\\\.[0-9]+)?)(?![\\\\d.])|Eeox|einck'
    vi.spyOn(api, 'get').mockImplementation(async (path) => {
      if (path.endsWith('/groups')) return { items: [{ ...mockGroups[0], empty_fallback_pass: true, node_filter: { conditions: [{ field: 'display_name', op: 'not_regex', value: expression }] } }], total: 1 }
      if (path.endsWith('/rules')) return { revision_id: 'fixture', policy_rules: [], admission_rules: [] }
      return { spec: { conditions: [] }, items: [] }
    })
    vi.spyOn(api, 'post').mockResolvedValue({ valid: true, revision_id: 'fixture' })
    const put = vi.spyOn(api, 'put').mockResolvedValue({ ...mockGroups[0], empty_fallback_pass: true })
    await mountPolicyView()
    ;(container.querySelector('[data-testid="group-open-btn"]') as HTMLButtonElement).click()
    await nextTick()
    const dialog = document.body.querySelector('[role="dialog"]')!
    expect(dialog.querySelector('[data-testid="empty-fallback-pass"]')).toBeNull()
    expect(dialog.querySelector('[data-testid="source-pipeline-editor"]')).not.toBeNull()
    const op = Array.from(dialog.querySelectorAll('select')).find((s) => s.value === 'not_regex')!
    expect(op).toBeDefined()
    const value = Array.from(dialog.querySelectorAll('input')).find((i) => i.value === expression)
    expect(value).toBeDefined()
    dialog.querySelector('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))
    expect(put).toHaveBeenCalledWith('/api/v1/policies/groups/grp-1', expect.objectContaining({ sources: [
      { operation: 'add', kind: 'manual_node', position: 0, node_logical_id: 'node-hk-01' },
      { operation: 'add', kind: 'filter', position: 1, filter_spec: { conditions: [{ field: 'display_name', op: 'not_regex', value: expression }] } },
    ] }))
    expect(put.mock.calls[0][1]).not.toHaveProperty('empty_fallback_pass')
    expect(put.mock.calls[0][1]).not.toHaveProperty('node_filter')
    expect(put.mock.calls[0][1]).not.toHaveProperty('edges')
  })

  it.each([
    { status: 409, code: 'revision_conflict', message: 'revision changed', details: { current_revision: 4 }, visible: '配置已被修改' },
    { status: 422, code: 'invalid_filter_value', message: 'invalid regex pattern', details: {}, visible: 'invalid regex pattern' },
  ])('preserves filter source and editor text after server rejection $status', async ({ status, code, message, details, visible }) => {
    const source = { operation: 'remove' as const, kind: 'filter' as const, position: 0, filter_spec: { conditions: [{ field: 'display_name' as const, op: 'regex' as const, value: 'HK' }] } }
    vi.spyOn(api, 'get').mockImplementation(async path => {
      if (path.endsWith('/groups')) return { items: [{ ...mockGroups[0], revision: 2, sources: [source] }], total: 1 }
      if (path.endsWith('/rules')) return { revision_id: 'fixture', policy_rules: [], admission_rules: [] }
      return { items: [], spec: { conditions: [] } }
    })
    vi.spyOn(api, 'post').mockResolvedValue({ valid: true })
    const put = vi.spyOn(api, 'put').mockRejectedValue(new ApiError(status, code, message, undefined, details))
    const patch = vi.spyOn(api, 'patch').mockResolvedValue({})
    await mountPolicyView()
    const manage = container.querySelector('[data-testid="group-sources-btn"]') as HTMLButtonElement
    manage.click()
    await nextTick()
    const dialog = document.body.querySelector('[role="dialog"]')!
    const input = dialog.querySelector('[data-testid="condition-value"]') as HTMLInputElement
    input.value = '['
    input.dispatchEvent(new Event('input'))
    await nextTick()
    const save = Array.from(dialog.querySelectorAll('button')).find(b => b.textContent?.trim() === '保存来源')!
    save.click()
    await nextTick()
    await new Promise(r => setTimeout(r, 20))
    expect(dialog.textContent).toContain(visible)
    expect(dialog.querySelector<HTMLInputElement>('[data-testid="condition-value"]')?.value).toBe('[')
    expect(put).toHaveBeenCalledWith('/api/v1/policies/groups/grp-1', expect.objectContaining({ sources: [expect.objectContaining({ operation: 'remove', kind: 'filter' })] }))
    expect(put.mock.calls[0][1]).not.toHaveProperty('edges')
    expect(put.mock.calls[0][1]).not.toHaveProperty('node_filter')
    expect(patch).not.toHaveBeenCalled()
    if (status === 409) {
      Array.from(dialog.querySelectorAll('button')).find(b => b.textContent?.trim() === '保留本地草稿')!.click()
      await nextTick()
      save.click()
      await nextTick()
      expect(put).toHaveBeenLastCalledWith('/api/v1/policies/groups/grp-1', expect.objectContaining({ expected_revision: 4 }))
    }
  })

  it('renders validation-result headings and severity in the active locale', async () => {
    vi.spyOn(api, 'post').mockResolvedValue({
      valid: true,
      issues: [{ code: 'policy-warning', severity: 'warning', message: 'fixture warning' }],
    })
    setLocale('en-US')

    await mountPolicyView()

    const status = container.querySelector('[data-testid="validation-status-region"]')!
    expect(status.textContent).toContain('Topology validation passed with configuration warnings')
    expect(status.textContent).toContain('Warning')
    expect(status.textContent).not.toContain('拓扑校验通过（存在配置警告）')
    expect(status.textContent).not.toContain('警告')

    setLocale('zh-CN')
    await nextTick()
    expect(status.textContent).toContain('拓扑校验通过（存在配置警告）')
    expect(status.textContent).toContain('警告')
  })

  it('renders validation incomplete alert banner and allows user retry', async () => {
    vi.spyOn(api, 'post').mockRejectedValueOnce(new Error('校验超时'))

    await mountPolicyView()

    // Validation incomplete alert should be visible
    const incompleteBanner = container.querySelector('[role="alert"]')
    expect(incompleteBanner).not.toBeNull()
    expect(incompleteBanner?.textContent).toContain('校验未完成')
    expect(incompleteBanner?.textContent).toContain('重试校验')
  })

  it('displays membership mode badges for explicit edges vs dynamic full-pool filter', async () => {
    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path === '/api/v1/policies/groups') {
        return {
          items: [
            {
              id: 'grp-explicit',
              name: 'Explicit Edge Group',
              group_type: 'select',
              edges: [{ id: 'e-1', node_logical_id: 'node-hk-01', position: 0 }],
              node_filter: {
                conditions: [{ field: 'display_name', op: 'contains', value: 'hk' }],
              },
            },
            {
              id: 'grp-dynamic',
              name: 'Dynamic Pool Group',
              group_type: 'urltest',
              edges: [],
              node_filter: {
                conditions: [{ field: 'display_name', op: 'contains', value: 'tw' }],
              },
            },
          ],
          total: 2,
        }
      }
      return { items: [], total: 0 }
    })

    await mountPolicyView()

    const cards = container.querySelectorAll('[data-testid="group-card"]')
    expect(cards.length).toBe(2)

    // Source review is progressive disclosure, not an editor-open side effect.
    for (const card of cards) {
      const disclosure = card.querySelector<HTMLButtonElement>('[data-testid="group-disclosure-btn"]')!
      expect(disclosure.getAttribute('aria-expanded')).toBe('false')
      disclosure.click()
    }
    await nextTick()
    expect(document.body.querySelector('[role="dialog"]')).toBeNull()
    const explicit = cards[0].querySelectorAll('ol > li')
    expect(explicit).toHaveLength(2)
    expect(explicit[0].textContent).toContain('加入 · 手工节点')
    expect(explicit[1].textContent).toContain('加入 · 属性筛选')
    expect(explicit[1].textContent).toContain('1 项条件')
    expect(cards[0].textContent).not.toContain('二次过滤')
    const dynamic = cards[1].querySelectorAll('ol > li')
    expect(dynamic).toHaveLength(1)
    expect(dynamic[0].textContent).toContain('加入 · 属性筛选')
    expect(dynamic[0].textContent).toContain('1 项条件')
  })

  it('searches and paginates candidate nodes up to 250th item and preserves selection across pages', async () => {
    // Generate 250 mock nodes where Canada is at index 249 (250th)
    const all250Nodes = Array.from({ length: 250 }, (_, i) => ({
      logical_id: `node-${i + 1}`,
      display_name: i === 249 ? 'Canada Highspeed 250' : (i === 70 ? 'Taiwan Premium 71' : `Node ${i + 1}`),
      protocol: 'ss',
      active: true,
    }))

    vi.spyOn(api, 'get').mockImplementation(async (path: string, options?: any) => {
      if (path === '/api/v1/policies/groups') {
        return { items: [...mockGroups], total: 2 }
      }
      if (path === '/api/v1/nodes') {
        const page = Number(options?.params?.page || 1)
        const pageSize = Number(options?.params?.page_size || 50)
        const search = options?.params?.search?.toLowerCase() || ''
        let filtered = all250Nodes
        if (search) {
          filtered = filtered.filter((n) => n.display_name.toLowerCase().includes(search) || n.logical_id.includes(search))
        }
        const start = (page - 1) * pageSize
        const items = filtered.slice(start, start + pageSize)
        return {
          items,
          page,
          page_size: pageSize,
          total: filtered.length,
        }
      }
      return { items: [], total: 0 }
    })

    await mountPolicyView()

    // Open manage edges for first group
    const cards = container.querySelectorAll('[data-testid="group-card"]')
    const manageEdgesBtn = cards[0].querySelector<HTMLButtonElement>('[data-testid="group-sources-btn"]')
    expect(manageEdgesBtn).toBeDefined()
    manageEdgesBtn?.click()
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    const dialog = document.body.querySelector('[role="dialog"]')
    expect(dialog).not.toBeNull()

    const details = dialog?.querySelector<HTMLDetailsElement>('[data-testid="member-source-picker"]')!
    expect(details.open).toBe(false)
    details.querySelector('summary')!.click()
    await nextTick()
    expect(details.open).toBe(true)

    // Switch to active node edge radio only after opening the member source controls.
    const radios = dialog?.querySelectorAll('input[type="radio"]') as NodeListOf<HTMLInputElement>
    const nodeRadio = Array.from(radios).find((r) => r.value === 'node')
    expect(nodeRadio).toBeDefined()
    if (nodeRadio) {
      nodeRadio.checked = true
      nodeRadio.dispatchEvent(new Event('change'))
    }
    await nextTick()
    await new Promise((r) => setTimeout(r, 20))

    // Verify search input is present
    const searchInput = dialog?.querySelector('[data-testid="candidate-node-search-input"]') as HTMLInputElement
    expect(searchInput).not.toBeNull()

    // Search for Canada (250th item)
    searchInput.value = 'Canada'
    searchInput.dispatchEvent(new Event('input'))
    await nextTick()
    // Wait for 300ms debounce
    await new Promise((r) => setTimeout(r, 350))

    // Select should contain Canada node
    const select = dialog?.querySelector('[data-testid="edge-node-select"]') as HTMLSelectElement
    expect(select).not.toBeNull()
    const canadaOption = Array.from(select.options).find((opt) => opt.textContent?.includes('Canada Highspeed 250'))
    expect(canadaOption).toBeDefined()
    expect(canadaOption?.value).toBe('node-250')

    // Select Canada node
    select.value = 'node-250'
    select.dispatchEvent(new Event('change'))
    await nextTick()

    // Locked selection confirmation tag should display Canada
    expect(dialog?.textContent).toContain('Canada Highspeed 250')
    expect(dialog?.textContent).toContain('跨页保留')

    // Now clear search and navigate to another page; selection must be preserved!
    searchInput.value = ''
    searchInput.dispatchEvent(new Event('input'))
    await new Promise((r) => setTimeout(r, 350))

    const nextPage = dialog?.querySelector<HTMLButtonElement>('[data-testid="candidate-next-page"]')!
    expect(nextPage.disabled).toBe(false)
    nextPage.click()
    await new Promise((r) => setTimeout(r, 20))
    expect(api.get).toHaveBeenCalledWith('/api/v1/nodes', expect.objectContaining({ params: expect.objectContaining({ page: 2 }) }))
    expect(select.value).toBe('node-250')
    expect(Array.from(select.options).some(option => option.value === 'node-250')).toBe(true)
    expect(dialog?.textContent).toContain('Canada Highspeed 250')
  })
})
