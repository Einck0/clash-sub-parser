// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref, type Component } from 'vue'
import { api, ApiError } from '../../api/client'
import { setLocale } from '../../locales'
import PolicyEditorSheet from './PolicyEditorSheet.vue'
import PolicyView from './PolicyView.vue'
import SourcePipelineEditor from './SourcePipelineEditor.vue'
import type { MemberSource, PolicyGroup } from './policyTypes'

const group: PolicyGroup = {
  id: 'grp-safety', name: 'Original group', group_type: 'select', revision: 2, sources: [],
}
const mounted: Array<{ app: ReturnType<typeof createApp>; host: HTMLDivElement }> = []

async function flush() {
  for (let i = 0; i < 12; i++) await Promise.resolve()
  await nextTick()
}

async function mount(component: Component, props: Record<string, unknown> = {}) {
  const host = document.createElement('div')
  document.body.appendChild(host)
  const app = createApp({ render: () => h(component, props) })
  mounted.push({ app, host })
  app.mount(host)
  await flush()
  return host
}

function dialog() {
  return document.body.querySelector<HTMLElement>('[data-drawer-panel]')!
}

function button(text: string) {
  return Array.from(dialog().querySelectorAll<HTMLButtonElement>('button')).find(b => b.textContent?.trim() === text)!
}

function editName(value: string) {
  const input = dialog().querySelector<HTMLInputElement>('input[type="text"]')!
  input.value = value
  input.dispatchEvent(new Event('input', { bubbles: true }))
  return input
}

async function openGroup() {
  const host = await mount(PolicyView)
  host.querySelector<HTMLButtonElement>('[data-testid="group-open-btn"]')!.click()
  await flush()
}

beforeEach(() => {
  vi.spyOn(api, 'get').mockImplementation(async path => {
    if (path === '/api/v1/policies/groups') return { items: [group], total: 1 }
    if (path === '/api/v1/policies/global-node-filter') return { spec: { conditions: [] } }
    return { items: [], total: 0 }
  })
  vi.spyOn(api, 'post').mockResolvedValue({ valid: true })
  if (!HTMLDialogElement.prototype.close) HTMLDialogElement.prototype.close = function () { this.open = false }
  if (!HTMLDialogElement.prototype.showModal) HTMLDialogElement.prototype.showModal = function () { this.open = true }
})

afterEach(() => {
  mounted.splice(0).forEach(({ app, host }) => { app.unmount(); host.remove() })
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe('Policy editor draft and recovery safety', () => {
  it('handles a Drawer close request once, retaining a declined dirty draft', async () => {
    const open = ref(true)
    const onClose = vi.fn(() => { open.value = false })
    const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true)
    await mount({ render: () => h(PolicyEditorSheet, { open: open.value, group, allGroups: [group], onClose }) })
    editName('Local draft')
    await flush()

    dialog().querySelector<HTMLButtonElement>('[data-testid="drawer-close"]')!.click()
    await flush()
    expect(confirm).toHaveBeenCalledTimes(1)
    expect(onClose).not.toHaveBeenCalled()
    expect(dialog().querySelector<HTMLInputElement>('input[type="text"]')!.value).toBe('Local draft')

    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }))
    await flush()
    expect(confirm).toHaveBeenCalledTimes(2)
    expect(onClose).toHaveBeenCalledTimes(1)
    expect(dialog()).toBeNull()
    const unload = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(unload)
    expect(unload.defaultPrevented).toBe(false)
  })

  it('retries failed parent topology in place and never offers a partial page to the draft', async () => {
    let offline = true
    const child = { ...group, id: 'last', name: 'Last child' }
    vi.mocked(api.get).mockImplementation(async (path, options) => {
      if (path.endsWith('/global-node-filter')) return { spec: { conditions: [] } }
      if (!path.endsWith('/groups')) return { items: [], total: 0 }
      if (options?.params?.page_size !== 100) return { items: [group], total: 1 }
      if (options.params.page === 1) return { items: [group, { ...child, id: 'partial' }], total: 3 }
      if (offline) throw new Error('Second page unavailable')
      return { items: [child], total: 3 }
    })
    await openGroup()
    editName('Local draft')
    dialog().querySelector<HTMLInputElement>('input[type="radio"][value="group"]')!.click()
    await flush()
    const select = dialog().querySelector<HTMLSelectElement>('[data-testid="edge-group-select"]')!
    const save = dialog().querySelector<HTMLButtonElement>('[data-testid="policy-sheet-save-btn"]')!
    expect(select.disabled).toBe(true)
    expect(select.options).toHaveLength(1)
    expect(save.disabled).toBe(true)
    offline = false
    dialog().querySelector<HTMLButtonElement>('[data-testid="candidate-group-retry"]')!.click()
    await flush()
    expect(select.disabled).toBe(false)
    expect(select.querySelector('option[value="last"]')).not.toBeNull()
    expect(save.disabled).toBe(false)
    expect(dialog().querySelector<HTMLInputElement>('input[type="text"]')!.value).toBe('Local draft')
  })

  it('keeps the global filter shortcut on the shared draft-safe settings path', async () => {
    const host = await mount(PolicyView)
    host.querySelector<HTMLButtonElement>('[data-testid="global-filter-btn"]')!.click()
    await flush()
    const modal = host.querySelector<HTMLDialogElement>('dialog[open]')!
    const emptyPass = modal.querySelector<HTMLInputElement>('[data-testid="global-empty-pass"]')!
    emptyPass.click()
    await flush()
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
    modal.querySelector<HTMLButtonElement>('[data-testid="modal-dialog-close"]')!.click()
    await flush()
    expect(confirm).toHaveBeenCalledOnce()
    expect(modal.open).toBe(true)
    expect(emptyPass.checked).toBe(false)

    const put = vi.spyOn(api, 'put').mockRejectedValueOnce(new Error('Global filter rejected'))
    modal.querySelector<HTMLButtonElement>('[data-testid="filter-save"]')!.click()
    await flush()
    expect(put).toHaveBeenCalledWith('/api/v1/policies/global-node-filter', {
      spec: { conditions: [] }, empty_fallback_pass: false,
    })
    expect(modal.textContent).toContain('Global filter rejected')
    expect(emptyPass.checked).toBe(false)
    const unload = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(unload)
    expect(unload.defaultPrevented).toBe(true)
  })

  it('keeps dirty state while save is pending or rejected, and clears it only after success', async () => {
    let rejectSave!: (error: Error) => void
    const put = vi.spyOn(api, 'put').mockImplementationOnce(() => new Promise((_resolve, reject) => { rejectSave = reject }))
    await openGroup()
    editName('Local draft')
    await flush()
    dialog().querySelector<HTMLButtonElement>('[data-testid="policy-sheet-save-btn"]')!.click()
    await flush()
    expect(put).toHaveBeenCalledTimes(1)
    expect(dialog().textContent).toContain('草稿已修改')
    const pendingUnload = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(pendingUnload)
    expect(pendingUnload.defaultPrevented).toBe(true)

    rejectSave(new ApiError(500, 'write_failed', 'Save failed; draft must remain'))
    await flush()
    expect(dialog().textContent).toContain('Save failed; draft must remain')
    expect(dialog().querySelector<HTMLInputElement>('input[type="text"]')!.value).toBe('Local draft')
    expect(dialog().textContent).toContain('草稿已修改')

    put.mockResolvedValueOnce({ ...group, name: 'Local draft', revision: 3 })
    dialog().querySelector<HTMLButtonElement>('[data-testid="policy-sheet-save-btn"]')!.click()
    await flush()
    expect(dialog()).toBeNull()
    const savedUnload = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(savedUnload)
    expect(savedUnload.defaultPrevented).toBe(false)
  })

  it('fetches a real missing conflict revision, preserving the draft if that read fails', async () => {
    const put = vi.spyOn(api, 'put').mockRejectedValue(new ApiError(409, 'revision_conflict', 'Version changed'))
    await openGroup()
    editName('Local draft')
    await flush()
    dialog().querySelector<HTMLButtonElement>('[data-testid="policy-sheet-save-btn"]')!.click()
    await flush()
    expect(put).toHaveBeenCalledWith('/api/v1/policies/groups/grp-safety', expect.objectContaining({ expected_revision: 2 }))

    vi.mocked(api.get).mockRejectedValueOnce(new Error('Latest revision read failed'))
    button('保留本地草稿').click()
    await flush()
    expect(dialog().textContent).toContain('Latest revision read failed')
    expect(dialog().textContent).toContain('配置已被修改')
    expect(dialog().textContent).not.toContain('版本 2')
    expect(dialog().querySelector<HTMLInputElement>('input[type="text"]')!.value).toBe('Local draft')

    vi.mocked(api.get).mockResolvedValueOnce({ ...group, revision: 9 })
    button('保留本地草稿').click()
    await flush()
    expect(api.get).toHaveBeenLastCalledWith('/api/v1/policies/groups/grp-safety')
    expect(dialog().textContent).not.toContain('版本 9')
    dialog().querySelector<HTMLButtonElement>('[data-testid="policy-sheet-save-btn"]')!.click()
    await flush()
    expect(put).toHaveBeenLastCalledWith('/api/v1/policies/groups/grp-safety', expect.objectContaining({ name: 'Local draft', expected_revision: 9 }))
  })

  it('confirms reload and preserves content and conflict after a failed read', async () => {
    vi.spyOn(api, 'put').mockRejectedValue(new ApiError(409, 'revision_conflict', 'Version changed', undefined, { current_revision: 5 }))
    const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValue(true)
    await openGroup()
    editName('Local draft')
    await flush()
    dialog().querySelector<HTMLButtonElement>('[data-testid="policy-sheet-save-btn"]')!.click()
    await flush()

    const get = vi.mocked(api.get)
    const reads = get.mock.calls.length
    button('重新拉取服务端版本').click()
    await flush()
    expect(get.mock.calls).toHaveLength(reads)

    get.mockRejectedValueOnce(new Error('Reload failed'))
    button('重新拉取服务端版本').click()
    await flush()
    expect(confirm).toHaveBeenCalledTimes(2)
    expect(dialog().textContent).toContain('Reload failed')
    expect(dialog().textContent).toContain('配置已被修改')
    expect(dialog().querySelector<HTMLInputElement>('input[type="text"]')!.value).toBe('Local draft')
    expect(dialog().textContent).toContain('草稿已修改')

    get.mockResolvedValueOnce({ ...group, name: 'Server version', revision: 5 })
    button('重新拉取服务端版本').click()
    await flush()
    expect(dialog().querySelector<HTMLInputElement>('input[type="text"]')!.value).toBe('Server version')
    expect(dialog().textContent).toContain('无未保存改动')
    expect(dialog().textContent).not.toContain('配置已被修改')
  })

  it('only drags sources by their handle and blocks reordering while saving', async () => {
    const saving = ref(true)
    const onMove = vi.fn()
    // Keep the same source objects as useGroupDraft does during saving-state changes.
    const sources: MemberSource[] = [
      { operation: 'add', kind: 'typed_builtin', position: 0, builtin_name: 'DIRECT' },
      { operation: 'add', kind: 'typed_builtin', position: 1, builtin_name: 'REJECT' },
    ]
    const host = await mount({ render: () => h(SourcePipelineEditor, {
      name: 'Source order', groupType: 'select', position: 0, inheritGlobalFilter: true,
      disabled: saving.value,
      sources,
      'onMove-source': onMove,
    }) })
    const rows = host.querySelectorAll('[data-testid="source-row"]')
    expect(rows[0].hasAttribute('draggable')).toBe(false)
    const handle = rows[0].querySelector<HTMLElement>('[draggable]')!
    expect(handle.getAttribute('draggable')).toBe('false')
    const blockedDrag = new Event('dragstart', { cancelable: true, bubbles: true })
    handle.dispatchEvent(blockedDrag)
    rows[1].dispatchEvent(new Event('drop', { cancelable: true, bubbles: true }))
    expect(blockedDrag.defaultPrevented).toBe(true)
    expect(onMove).not.toHaveBeenCalled()

    saving.value = false
    await flush()
    expect(handle.getAttribute('draggable')).toBe('true')
    rows[0].dispatchEvent(new Event('dragstart', { cancelable: true, bubbles: true }))
    rows[1].dispatchEvent(new Event('drop', { cancelable: true, bubbles: true }))
    expect(onMove).not.toHaveBeenCalled()

    handle.dispatchEvent(new Event('dragstart', { cancelable: true, bubbles: true }))
    saving.value = true
    await flush()
    rows[1].dispatchEvent(new Event('drop', { cancelable: true, bubbles: true }))
    expect(onMove).not.toHaveBeenCalled()

    saving.value = false
    await flush()
    handle.dispatchEvent(new Event('dragstart', { cancelable: true, bubbles: true }))
    rows[1].dispatchEvent(new Event('drop', { cancelable: true, bubbles: true }))
    expect(onMove).toHaveBeenCalledTimes(1)
    expect(onMove).toHaveBeenCalledWith(0, 1)
  })

  it('provides keyboard-operated narrow editor controls and wrapping body errors', async () => {
    await mount(PolicyEditorSheet, {
      open: true, group, allGroups: [group], topologyStatus: 'error',
      topologyError: 'Full topology failed: '.repeat(30), serverError: 'Save failure: '.repeat(30),
    })
    const sourceButton = dialog().querySelector<HTMLButtonElement>('#policy-source-tab')!
    const previewButton = dialog().querySelector<HTMLButtonElement>('#policy-preview-tab')!
    expect(sourceButton).not.toBeNull()
    expect(previewButton).not.toBeNull()
    const controls = sourceButton.closest('[role="group"]')!
    expect(controls).not.toBeNull()
    expect(controls.getAttribute('aria-label')).toBeTruthy()
    expect(previewButton.closest('[role="group"]')).toBe(controls)
    expect(sourceButton.getAttribute('aria-controls')).toBe('policy-source-panel')
    expect(previewButton.getAttribute('aria-controls')).toBe('policy-preview-panel')
    const sourcePanel = dialog().querySelector('#policy-source-panel')!
    const previewPanel = dialog().querySelector('#policy-preview-panel')!
    expect(sourcePanel).not.toBeNull()
    expect(previewPanel).not.toBeNull()
    expect(sourceButton.getAttribute('aria-pressed')).toBe('true')
    expect(previewButton.getAttribute('aria-pressed')).toBe('false')
    expect(sourcePanel.classList.contains('hidden')).toBe(false)
    expect(previewPanel.classList.contains('hidden')).toBe(true)

    sourceButton.focus()
    sourceButton.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true, cancelable: true }))
    await flush()
    expect(document.activeElement).toBe(previewButton)
    expect(previewButton.getAttribute('aria-pressed')).toBe('true')
    expect(sourceButton.getAttribute('aria-pressed')).toBe('false')
    expect(sourcePanel.classList.contains('hidden')).toBe(true)
    expect(previewPanel.classList.contains('hidden')).toBe(false)

    previewButton.dispatchEvent(new KeyboardEvent('keydown', { key: 'Home', bubbles: true, cancelable: true }))
    await flush()
    expect(document.activeElement).toBe(sourceButton)
    expect(sourceButton.getAttribute('aria-pressed')).toBe('true')
    expect(previewButton.getAttribute('aria-pressed')).toBe('false')
    expect(sourcePanel.classList.contains('hidden')).toBe(false)
    expect(previewPanel.classList.contains('hidden')).toBe(true)
    expect(dialog().querySelector('[data-testid="sheet-topology-error"] span')?.className).not.toContain('truncate')
    expect(dialog().textContent).toContain('Full topology failed: ')
    expect(dialog().textContent).toContain('Save failure: ')
  })
})

describe('Remote policy source candidates', () => {
  async function mountNodes(onAdd = vi.fn(), allGroups: PolicyGroup[] = []) {
    const host = await mount(SourcePipelineEditor, {
      allGroups,
      name: 'Sources', groupType: 'select', position: 0, inheritGlobalFilter: true, sources: [],
      availableNodes: [{ logicalId: 'old-fallback', displayName: 'Old fallback', active: true }],
      'onAdd-source': onAdd,
    })
    host.querySelector<HTMLInputElement>('input[type="radio"][value="node"]')!.click()
    await flush()
    return host
  }

  function candidateControls(host: HTMLElement) {
    const control = (id: string) => host.querySelector<HTMLInputElement | HTMLSelectElement>(`[data-testid="${id}"]`)!
    const click = (id: string) => host.querySelector<HTMLButtonElement>(`[data-testid="${id}"]`)!.click()
    const set = (id: string, value: string) => {
      const field = control(id)
      field.value = value
      field.dispatchEvent(new Event(field instanceof HTMLSelectElement ? 'change' : 'input', { bubbles: true }))
    }
    return { control, click, set }
  }

  it('uses the same applied values for paging and bulk selection, including named enabled subscriptions and numeric zeros', async () => {
    const calls: Record<string, unknown>[] = []
    const candidates = Array.from({ length: 101 }, (_, i) => ({ logical_id: `n${i}`, display_name: `Paris ${i}`, active: true }))
    vi.mocked(api.get).mockImplementation(async (path, options) => {
      const { page = 1, page_size = 50 } = options?.params ?? {}
      if (path === '/api/v1/subscriptions') {
        const items = page === 1
          ? Array.from({ length: 100 }, (_, i) => ({ id: `s${i}`, name: i ? `Plan ${i}` : 'https://example.invalid/private' }))
          : [{ id: 'sub-1', name: 'Western Europe', url: 'https://example.invalid/feed' }]
        return { items, total: 101 }
      }
      if (path !== '/api/v1/nodes') return { items: [], total: 0 }
      calls.push({ ...options?.params })
      const start = (Number(page) - 1) * Number(page_size)
      return { items: candidates.slice(start, start + Number(page_size)), page, total: 101 }
    })
    const add = vi.fn()
    const host = await mountNodes(add)
    const { control, click, set } = candidateControls(host)
    expect(api.get).toHaveBeenCalledWith('/api/v1/subscriptions', expect.objectContaining({ params: { page: 2, page_size: 100, enabled_only: 'true' } }))
    expect(control('candidate-filter-subscription').textContent).toContain('Western Europe')
    expect(host.textContent).not.toMatch(/example\.invalid|sub-1/)
    set('candidate-node-search-input', ' Paris ')
    set('candidate-filter-protocol', ' ss,vmess ')
    set('candidate-filter-health', 'healthy')
    set('candidate-filter-latency', '0')
    set('candidate-filter-risk', 'low')
    set('candidate-filter-risk-score', '0')
    set('candidate-filter-speed', '0')
    set('candidate-filter-speed-status', 'measured')
    set('candidate-filter-subscription', 'sub-1')
    click('candidate-filter-apply')
    await flush()
    const expected = {
      scope: 'enabled_subscriptions', active_only: 'true', search: 'Paris', protocol: 'ss,vmess',
      health_status: 'healthy', latency_max_ms: 0, ip_risk_band: 'low', ip_risk_score_max: 0,
      speed_min_kib_s: 0, speed_status: 'measured', subscription_id: 'sub-1',
    }
    expect(calls.at(-1)).toEqual({ ...expected, page: 1, page_size: 50 })
    const chips = host.querySelector('[data-testid="candidate-applied-filters"]')!
    expect(chips.textContent).toContain('Western Europe')
    expect(chips.textContent).not.toContain('sub-1')
    expect(chips.textContent).toContain('≤ 0 ms')
    set('candidate-filter-latency', '90') // Not applied.
    click('candidate-next-page')
    await flush()
    expect(calls.at(-1)).toEqual({ ...expected, page: 2, page_size: 50 })
    expect(add).not.toHaveBeenCalled()
    click('candidate-select-all')
    await flush()
    expect(calls.slice(-2)).toEqual([{ ...expected, page: 1, page_size: 100 }, { ...expected, page: 2, page_size: 100 }])
    expect(add).toHaveBeenCalledTimes(101)
    expect(add).toHaveBeenLastCalledWith(expect.objectContaining({ kind: 'manual_node', node_logical_id: 'n100' }))
  })

  it('shares one complete subscription scan across filter rows but keeps enabled-only node choices separate', async () => {
    const reads = vi.mocked(api.get).mockImplementation(async (path, options) => {
      if (!path.endsWith('/subscriptions')) return { items: [], total: 0 }
      if (options?.params?.enabled_only) return { items: [{ id: 'yes', name: 'Active plan' }], total: 1 }
      return options?.params?.page === 1
        ? { items: [{ id: 'yes', name: 'Active plan' }], total: 2 }
        : { items: [{ id: 'off', name: 'Inactive plan', enabled: false }], total: 2 }
    })
    const sources: MemberSource[] = ['yes', 'off'].map((value, position) => ({
      operation: 'add', kind: 'filter', position,
      filter_spec: { conditions: [{ field: 'source_subscription_ids', op: 'contains', value }] },
    }))
    const host = await mount(SourcePipelineEditor, {
      name: 'Sources', groupType: 'select', position: 0, inheritGlobalFilter: true, sources,
    })
    const calls = () => reads.mock.calls.filter(([path]) => path.endsWith('/subscriptions'))
    expect(calls().map(([, options]) => options?.params?.page)).toEqual([1, 2])
    const selects = host.querySelectorAll<HTMLSelectElement>('[data-testid="condition-value"]')
    expect(selects).toHaveLength(2)
    for (const select of selects) expect(select.textContent).toContain('Inactive plan')
    host.querySelector<HTMLInputElement>('input[type="radio"][value="node"]')!.click()
    await flush()
    expect(calls()).toHaveLength(3)
    expect(calls()[2][1]?.params?.enabled_only).toBe('true')
    expect(candidateControls(host).control('candidate-filter-subscription').textContent).not.toContain('Inactive plan')
  })

  it('keeps subscription errors private and retries with enabled names only', async () => {
    let retries = 0
    vi.mocked(api.get).mockImplementation(async path => {
      if (path !== '/api/v1/subscriptions') return { items: [], total: 0 }
      if (retries++ === 0) throw new Error('Failed to load https://example.invalid/private')
      return { items: [
        { id: 'sub-off', name: 'Disabled plan', enabled: false },
        { id: 'sub-on', name: 'Active plan', enabled: true },
      ], total: 2 }
    })
    const host = await mountNodes()
    const { control } = candidateControls(host)
    expect(control('candidate-filter-subscription').disabled).toBe(true)
    expect(host.textContent).not.toContain('example.invalid')
    host.querySelector<HTMLButtonElement>('[data-testid="candidate-subscription-error"] button')!.click()
    await flush()
    expect(control('candidate-filter-subscription').disabled).toBe(false)
    expect(control('candidate-filter-subscription').textContent).toContain('Active plan')
    expect(host.textContent).not.toContain('Disabled plan')
    expect(host.querySelector('[data-testid="candidate-subscription-error"]')).toBeNull()
  })

  it('validates number controls before submitting and excludes a speed threshold for no current speed', async () => {
    const host = await mountNodes()
    const { control, click, set } = candidateControls(host)
    const reads = vi.mocked(api.get)
    reads.mockClear()
    for (const [id, invalid] of [['latency', '1.5'], ['risk-score', '101'], ['speed', '-1']]) {
      set(`candidate-filter-${id}`, invalid)
      click('candidate-filter-apply')
      await flush()
      expect(host.querySelector('[data-testid="candidate-filter-error"]')).not.toBeNull()
      expect(reads).not.toHaveBeenCalled()
      set(`candidate-filter-${id}`, '')
    }
    set('candidate-filter-speed', '0.5')
    click('candidate-filter-apply')
    await flush()
    expect(reads.mock.calls.at(-1)?.[1]?.params?.speed_min_kib_s).toBe(0.5)
    set('candidate-filter-speed-status', 'unmeasured')
    click('candidate-filter-apply')
    await flush()
    expect(control('candidate-filter-speed').disabled).toBe(true)
    expect(control('candidate-filter-speed').value).toBe('')
    expect(reads.mock.calls.at(-1)?.[1]?.params).toEqual({ page: 1, page_size: 50, scope: 'enabled_subscriptions', active_only: 'true', speed_status: 'unmeasured' })
    expect(host.querySelector('[data-testid="candidate-applied-filters"]')?.textContent).toContain('无当前有效测速')
    try {
      setLocale('en-US')
      await flush()
      expect(control('candidate-filter-health').textContent).toContain('Healthy')
      expect(control('candidate-filter-risk').textContent).toContain('Low risk')
      expect(host.querySelector('[data-testid="candidate-applied-filters"]')?.textContent).toContain('No current valid speed')
    } finally {
      setLocale('zh-CN')
    }
  })

  it('removes applied chips while collapsed, drops stale picks and ignores an old bulk result after clearing', async () => {
    let finish!: (value: unknown) => void
    const result = { items: [{ logical_id: 'paris', display_name: 'Paris', active: true }], total: 1 }
    vi.mocked(api.get).mockImplementation(async (path, options) => {
      if (path !== '/api/v1/nodes') return { items: [], total: 0 }
      if (options?.params?.page_size === 100) return new Promise(resolve => { finish = resolve })
      return result
    })
    const add = vi.fn()
    const host = await mountNodes(add)
    const { control, click, set } = candidateControls(host)
    const details = host.querySelector<HTMLDetailsElement>('[data-testid="candidate-node-filters"]')!
    details.open = true
    set('edge-node-select', 'paris')
    set('candidate-filter-health', 'healthy')
    set('candidate-filter-latency', '100')
    click('candidate-filter-apply')
    await flush()
    expect(control('edge-node-select').value).toBe('')
    set('candidate-filter-latency', '200')
    details.open = false
    expect(details.contains(host.querySelector('[data-testid="candidate-applied-filters"]'))).toBe(false)
    click('candidate-remove-health_status')
    await flush()
    const base = { page: 1, page_size: 50, scope: 'enabled_subscriptions', active_only: 'true' }
    expect(vi.mocked(api.get).mock.calls.at(-1)?.[1]?.params).toEqual({ ...base, latency_max_ms: 100 })
    expect(control('candidate-filter-health').value).toBe('')
    set('edge-node-select', 'paris')
    click('candidate-select-all')
    await flush()
    const bulk = vi.mocked(api.get).mock.calls.at(-1)?.[1]?.signal
    expect(bulk?.aborted).toBe(false)
    click('candidate-filter-clear-all')
    expect(bulk?.aborted).toBe(true)
    await flush()
    finish(result)
    await flush()
    expect(vi.mocked(api.get).mock.calls.at(-1)?.[1]?.params).toEqual(base)
    expect(control('candidate-filter-latency').value).toBe('')
    expect(control('edge-node-select').value).toBe('')
    expect(host.querySelector('[data-testid="candidate-applied-filters"]')).toBeNull()
    expect(add).not.toHaveBeenCalled()
  })

  it('does not apply a pending bulk selection after switching source kind', async () => {
    let complete!: (result: unknown) => void
    vi.mocked(api.get).mockImplementation(async (path, options) => {
      if (path !== '/api/v1/nodes') return { items: [], total: 0 }
      if (options?.params?.page_size === 100) return new Promise(resolve => { complete = resolve })
      return { items: [{ logical_id: 'candidate-one', display_name: 'Candidate', active: true }], total: 1 }
    })
    const add = vi.fn()
    const host = await mountNodes(add)
    host.querySelector<HTMLButtonElement>('[data-testid="candidate-select-all"]')!.click()
    await flush()
    host.querySelector<HTMLInputElement>('input[type="radio"][value="regex"]')!.click()
    await flush()
    complete({ items: [{ logical_id: 'candidate-one', display_name: 'Candidate' }], total: 1 })
    await flush()
    expect(add).not.toHaveBeenCalled()
  })

  it('keeps a selected node independent from the filtered child-group selection', async () => {
    vi.mocked(api.get).mockImplementation(async path => path === '/api/v1/nodes'
      ? { items: [{ logical_id: 'candidate-one', display_name: 'Selected node', active: true }], total: 1 }
      : { items: [], total: 0 })
    const add = vi.fn()
    const host = await mountNodes(add, [group, { ...group, id: 'another', name: 'Another child' }])
    const change = async (control: HTMLSelectElement | HTMLInputElement, value: string) => {
      control.value = value
      control.dispatchEvent(new Event(control instanceof HTMLInputElement ? 'input' : 'change'))
      await flush()
    }
    await change(host.querySelector<HTMLSelectElement>('[data-testid="edge-node-select"]')!, 'candidate-one')
    host.querySelector<HTMLInputElement>('input[type="radio"][value="group"]')!.click()
    await flush()
    const submit = host.querySelector<HTMLButtonElement>('[data-testid="add-edge-btn"]')!
    expect(submit.disabled).toBe(true)
    const children = host.querySelector<HTMLSelectElement>('[data-testid="edge-group-select"]')!
    await change(children, group.id)
    await change(host.querySelector<HTMLInputElement>('[data-testid="child-group-search"]')!, 'ANOTHER')
    expect(children.options).toHaveLength(2)
    expect(submit.disabled).toBe(true)
    await change(children, 'another')
    submit.click()
    expect(add).toHaveBeenCalledWith(expect.objectContaining({ kind: 'group_ref', target_group_id: 'another' }))
    host.querySelector<HTMLInputElement>('input[type="radio"][value="node"]')!.click()
    await flush()
    expect(host.querySelector<HTMLSelectElement>('[data-testid="edge-node-select"]')!.value).toBe('candidate-one')
  })

  it('distinguishes empty search from failed read, does not restore unrelated fallback nodes, and retries', async () => {
    vi.useFakeTimers()
    vi.mocked(api.get).mockImplementation(async (path, options) => {
      if (path !== '/api/v1/nodes') return { items: [], total: 0 }
      if (options?.params?.search === 'failure') throw new Error('Remote search unavailable')
      return { items: [], page: 1, total: 0 }
    })
    const host = await mountNodes()
    const select = host.querySelector<HTMLSelectElement>('[data-testid="edge-node-select"]')!
    expect(select.textContent).toContain('暂无匹配候选节点')
    expect(select.textContent).not.toContain('Old fallback')
    expect(host.querySelector('[data-testid="candidate-node-error"]')).toBeNull()

    const search = host.querySelector<HTMLInputElement>('[data-testid="candidate-node-search-input"]')!
    search.value = 'failure'
    search.dispatchEvent(new Event('input'))
    await vi.advanceTimersByTimeAsync(301)
    await flush()
    expect(host.querySelector('[data-testid="candidate-node-error"]')?.textContent).toContain('Remote search unavailable')
    expect(select.textContent).toContain('候选节点读取失败')
    expect(select.disabled).toBe(true)

    vi.mocked(api.get).mockResolvedValueOnce({ items: [{ logical_id: 'node-recovered', display_name: 'Recovered', active: true }], page: 1, total: 1 })
    host.querySelector<HTMLButtonElement>('[data-testid="candidate-node-retry"]')!.click()
    await flush()
    expect(host.querySelector('[data-testid="candidate-node-error"]')).toBeNull()
    expect(select.disabled).toBe(false)
    expect(select.querySelector('option[value="node-recovered"]')).not.toBeNull()
    expect(api.get).toHaveBeenLastCalledWith('/api/v1/nodes', expect.objectContaining({ params: expect.objectContaining({ page: 1, search: 'failure' }) }))
  })

  it('uses the validated full topology for child selection without issuing a duplicate group read', async () => {
    const children = Array.from({ length: 150 }, (_, i) => ({ ...group, id: `child-${i}`, name: `Child ${i}` }))
    vi.mocked(api.get).mockResolvedValue({ items: [], total: 0 })
    const add = vi.fn()
    const host = await mount(SourcePipelineEditor, {
      name: 'Sources', groupType: 'select', position: 0, inheritGlobalFilter: true, sources: [],
      groupId: group.id, allGroups: [group, ...children], topologyStatus: 'ready',
      'onAdd-source': add,
    })
    host.querySelector<HTMLInputElement>('input[type="radio"][value="group"]')!.click()
    await flush()
    const select = host.querySelector<HTMLSelectElement>('[data-testid="edge-group-select"]')!
    expect(select.options).toHaveLength(151)
    expect(select.querySelector(`option[value="${group.id}"]`)).toBeNull()
    expect(select.querySelector('option[value="child-149"]')?.textContent).toContain('Child 149')
    select.value = 'child-149'
    select.dispatchEvent(new Event('change', { bubbles: true }))
    await flush()
    host.querySelector<HTMLButtonElement>('[data-testid="add-edge-btn"]')!.click()
    expect(add).toHaveBeenCalledWith(expect.objectContaining({ kind: 'group_ref', target_group_id: 'child-149' }))
    expect(api.get).not.toHaveBeenCalledWith('/api/v1/policies/groups', expect.anything())
  })

  it.each(['duplicate', 'changed total'])('rejects a %s on the last page before emitting any sources', async issue => {
    const nodes = Array.from({ length: 100 }, (_, i) => ({ logical_id: `node-${i}`, display_name: `Node ${i}` }))
    vi.mocked(api.get).mockImplementation(async (path, options) => {
      if (path !== '/api/v1/nodes') return { items: [], total: 0 }
      if (options?.params?.page === 2) return issue === 'duplicate'
        ? { items: [nodes[0]], total: 101 }
        : { items: [{ logical_id: 'last', display_name: 'Last' }], total: 102 }
      return { items: nodes.slice(0, Number(options?.params?.page_size)), total: 101 }
    })
    const add = vi.fn()
    const host = await mountNodes(add)
    candidateControls(host).click('candidate-select-all')
    await flush()
    expect(host.querySelector('[data-testid="candidate-bulk-error"]')).not.toBeNull()
    expect(add).not.toHaveBeenCalled()
  })

  it('reports a later-page bulk read failure without partially adding sources', async () => {
    const nodes = Array.from({ length: 100 }, (_, i) => ({ logical_id: `node-${i}`, display_name: `Node ${i}`, active: true }))
    vi.mocked(api.get).mockImplementation(async (path, options) => {
      if (path !== '/api/v1/nodes') return { items: [], total: 0 }
      if (options?.params?.page === 2) throw new Error('Second page unavailable')
      const size = Number(options?.params?.page_size || 50)
      return { items: nodes.slice(0, size), page: 1, total: 150 }
    })
    const onAdd = vi.fn()
    const host = await mountNodes(onAdd)
    host.querySelector<HTMLButtonElement>('[data-testid="candidate-select-all"]')!.click()
    await flush()
    expect(host.querySelector('[data-testid="candidate-bulk-error"]')?.textContent).toContain('Second page unavailable')
    expect(onAdd).not.toHaveBeenCalled()
  })
})
