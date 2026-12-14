// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import RulesView from './RulesView.vue'
import { api } from '../../api/client'
import { getLocale, setLocale } from '../../locales'
import type { RuleCategory, PolicyRuleView } from './rulesTypes'

describe('RulesView Component', () => {
  let container: HTMLDivElement
  let app: ReturnType<typeof createApp> | null = null

  const mockCategories: RuleCategory[] = [
    { id: 'cat-lan', name: '局域网直连', sort_order: 10 },
    { id: 'cat-ai', name: '人工智能', sort_order: 20 },
    { id: 'cat-match', name: '兜底终结', sort_order: 1000 },
  ]

  const mockRules: PolicyRuleView[] = [
    {
      id: 'r-1',
      revision_id: 'rev-test',
      category_id: 'cat-lan',
      category: '局域网直连',
      name: 'Local Private IPs',
      builtin_target: 'DIRECT',
      expression: 'IP-CIDR,10.0.0.0/8,no-resolve',
      position: 1,
      enabled: true,
    },
    {
      id: 'r-2',
      revision_id: 'rev-test',
      category_id: 'cat-ai',
      category: '人工智能',
      name: 'OpenAI Domain',
      target_group_id: 'grp-ai',
      expression: 'DOMAIN-SUFFIX,openai.com',
      position: 2,
      enabled: true,
    },
    {
      id: 'r-3',
      revision_id: 'rev-test',
      category_id: 'cat-match',
      category: '兜底终结',
      name: 'Final Match',
      builtin_target: 'DIRECT',
      expression: 'MATCH',
      position: 3,
      enabled: true,
    },
  ]

  const mockGroups = [{ id: 'grp-ai', name: 'AI Services', group_type: 'select' }]

  beforeEach(() => {
    window.history.replaceState({}, '', '/')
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
      if (path === '/api/v1/policies/categories') {
        return [...mockCategories]
      }
      if (path === '/api/v1/policies/rules') {
        return {
          revision_id: 'rev-test',
          policy_rules: [...mockRules],
          total: mockRules.length,
        }
      }
      if (path === '/api/v1/policies/groups') {
        return { items: [...mockGroups], total: mockGroups.length }
      }
      if (path === '/api/v1/policies/validate') {
        return { valid: true, revision_id: 'rev-test', issues: [] }
      }
      return []
    })

    vi.spyOn(api, 'post').mockImplementation(async (_path: string, body?: any) => {
      return body || {}
    })
    vi.spyOn(api, 'put').mockImplementation(async (_path: string, body?: any) => {
      return body || {}
    })
    vi.spyOn(api, 'delete').mockImplementation(async () => {
      return {}
    })
  })

  afterEach(() => {
    if (app) {
      app.unmount()
      app = null
    }
    container.remove()
    window.history.replaceState({}, '', '/')
    vi.restoreAllMocks()
  })

  async function mountRulesView() {
    app = createApp({
      render() {
        return h(RulesView)
      },
    })
    app.mount(container)
    await nextTick()
    await new Promise((resolve) => setTimeout(resolve, 50))
    await nextTick()
  }

  it('renders Rules Desk header, stats counters, and category list', async () => {
    await mountRulesView()

    expect(container.textContent).toContain('局域网直连')
    expect(container.textContent).toContain('人工智能')
    expect(container.textContent).toContain('兜底终结')

    // Check stats counters (3 categories and 3 rules)
    expect(container.textContent).toContain('3')
  })

  it.each(['zh-CN', 'en-US'] as const)('shows rules without routine synchronization clutter in %s', async locale => {
    const previousLocale = getLocale()
    setLocale(locale)
    try {
      await mountRulesView()
      expect(container.textContent).toContain('openai.com')
      expect(container.querySelector('[data-testid="rule-sync-receipts"]')).toBeNull()
      expect(container.querySelector('[data-testid="rule-target-read-error"]')).toBeNull()
      expect(container.textContent).not.toMatch(/重新读取规则与分类|Reload rules and categories|同步于|Synced at/)
    } finally {
      setLocale(previousLocale)
    }
  })

  it.each(['zh-CN', 'en-US'] as const)('keeps target-read failures actionable without a second normal receipt in %s', async locale => {
    const previousLocale = getLocale()
    setLocale(locale)
    try {
      const read = vi.mocked(api.get).getMockImplementation()!
      let failed = true
      vi.mocked(api.get).mockImplementation(async (path, options) => {
        if (path === '/api/v1/policies/groups' && failed) throw new Error('Target names unavailable')
        return read(path, options)
      })
      await mountRulesView()
      const warning = container.querySelector('[data-testid="rule-target-read-error"]')!
      expect(warning.textContent).toContain('Target names unavailable')
      expect(warning.textContent).toContain(locale === 'en-US' ? 'existing rules remain readable' : '现有规则仍可查看')
      expect(container.textContent).toContain('openai.com')
      expect(container.querySelectorAll('[role="alert"]')).toHaveLength(1)
      failed = false
      warning.querySelector<HTMLButtonElement>('button')!.click()
      await new Promise(resolve => setTimeout(resolve, 50))
      await nextTick()
      expect(container.querySelector('[data-testid="rule-target-read-error"]')).toBeNull()
      expect(container.textContent).toContain('AI Services')
    } finally {
      setLocale(previousLocale)
    }
  })

  it('uses one retry notice for a partial read and retains readable rules', async () => {
    const read = vi.mocked(api.get).getMockImplementation()!
    let failed = true
    vi.mocked(api.get).mockImplementation(async (path, options) => {
      if (path === '/api/v1/policies/categories' && failed) throw new Error('Categories unavailable')
      if (path === '/api/v1/policies/groups' && failed) throw new Error('Target names unavailable')
      return read(path, options)
    })
    await mountRulesView()
    // Closed native dialogs retain slot DOM but do not present their alerts to the user.
    const visibleAlerts = () => Array.from(container.querySelectorAll('[role="alert"]'))
      .filter(alert => !alert.closest('dialog:not([open])'))
    const alerts = visibleAlerts()
    expect(alerts).toHaveLength(1)
    const [notice] = alerts
    expect(notice.textContent).toContain('Categories unavailable')
    expect(notice.textContent).toContain('Target names unavailable')
    expect(container.textContent).toContain('openai.com')
    const retryButtons = notice.querySelectorAll<HTMLButtonElement>('button')
    expect(retryButtons).toHaveLength(1)
    expect(retryButtons[0].disabled).toBe(false)
    failed = false
    const get = vi.mocked(api.get)
    get.mockClear()
    retryButtons[0].click()
    await vi.waitFor(() => {
      expect(visibleAlerts()).toHaveLength(0)
      expect(get.mock.calls.map(([path]) => path)).toEqual(expect.arrayContaining([
        '/api/v1/policies/categories', '/api/v1/policies/groups',
      ]))
      expect(container.textContent).toContain('人工智能')
      expect(container.textContent).toContain('AI Services')
      expect(container.textContent).toContain('openai.com')
    })
  })

  it('displays DIRECT builtin badge and Policy Group badge', async () => {
    await mountRulesView()

    // DIRECT badge
    expect(container.textContent).toContain('DIRECT')
    // Policy Group name
    expect(container.textContent).toContain('AI Services')
    // Expressions
    expect(container.textContent).toContain('10.0.0.0/8')
    expect(container.textContent).toContain('openai.com')
    expect(container.textContent).toContain('MATCH')
  })

  it('opens new rule modal upon clicking new rule button', async () => {
    await mountRulesView()

    const newRuleBtn = Array.from(container.querySelectorAll('button')).find((btn) =>
      btn.textContent?.includes('新建规则') || btn.textContent?.includes('New Rule')
    )
    expect(newRuleBtn).toBeDefined()
    newRuleBtn?.click()
    await nextTick()

    const dialogs = container.querySelectorAll('dialog')
    expect(dialogs.length).toBeGreaterThan(0)
  })

  it('filters rules dynamically when typing in search input', async () => {
    await mountRulesView()

    const searchInput = container.querySelector('input[type="text"]') as HTMLInputElement
    expect(searchInput).not.toBeNull()

    searchInput.value = 'openai'
    searchInput.dispatchEvent(new Event('input'))
    await nextTick()

    expect(container.textContent).toContain('openai.com')
    expect(container.textContent).not.toContain('10.0.0.0/8')
  })

  it.each(['zh-CN', 'en-US'] as const)('keeps the rules toolbar flowable with %s counts', async (locale) => {
    const previousLocale = getLocale()
    setLocale(locale)
    try {
      await mountRulesView()

      const toolbarControls = container.querySelector('[data-testid="toolbar-controls"]') as HTMLElement
      expect(toolbarControls).not.toBeNull()
      expect(toolbarControls.classList.contains('min-w-0')).toBe(true)

      const searchRow = toolbarControls.firstElementChild as HTMLElement
      expect(searchRow).not.toBeNull()
      expect(searchRow.classList.contains('flex-wrap')).toBe(true)
      expect(searchRow.classList.contains('min-w-0')).toBe(true)

      const searchInput = container.querySelector('#rules-search-input') as HTMLInputElement
      expect(searchInput).not.toBeNull()
      expect(searchInput.classList.contains('w-full')).toBe(true)
      expect(searchInput.parentElement?.classList.contains('min-w-0')).toBe(true)
      expect(searchInput.parentElement?.classList.contains('min-w-[200px]')).toBe(false)

      const countRegion = toolbarControls.querySelector<HTMLElement>('[role="status"]')!
      expect(countRegion).not.toBeNull()
      expect(countRegion.textContent).toContain(locale === 'en-US' ? '3 categories' : '3 分类')
      expect(countRegion.classList.contains('flex-wrap')).toBe(true)
      expect(countRegion.classList.contains('min-w-0')).toBe(true)
      expect(toolbarControls.querySelector('#rules-category-filter')?.classList.contains('min-w-0')).toBe(true)
    } finally {
      setLocale(previousLocale)
    }
  })

  it('validates rules topology when clicking validate button', async () => {
    await mountRulesView()

    // Validate rules button is inside toolbar or more dropdown
    const validateBtn = Array.from(container.querySelectorAll('button')).find((btn) =>
      btn.textContent?.includes('校验规则拓扑') || btn.textContent?.includes('Validate Rules')
    )
    expect(validateBtn).toBeDefined()
    validateBtn?.click()
    await nextTick()
    await new Promise((resolve) => setTimeout(resolve, 50))
    await nextTick()

    expect(api.get).toHaveBeenCalledWith('/api/v1/policies/validate')
  })

  it('uses the shared workspace and responsive non-truncated category card headers', async () => {
    await mountRulesView()

    // App supplies measured mobile-dock clearance through useContentInset;
    // the routed view uses that shared workspace rather than a fixed extra pad.
    const rootEl = container.querySelector<HTMLElement>('[data-testid="rules-root"]')!
    expect(rootEl).not.toBeNull()
    expect(rootEl.classList.contains('csp-workspace')).toBe(true)

    // One shared responsive ledger: headers wrap around a shrinkable native disclosure.
    const categoryHeader = container.querySelector<HTMLElement>('[data-testid="category-header"]')!
    expect(categoryHeader.classList.contains('flex-wrap')).toBe(true)
    const disclosure = categoryHeader.querySelector<HTMLButtonElement>('[data-testid="category-header-left"]')!
    expect(disclosure.tagName).toBe('BUTTON')
    expect(disclosure.tabIndex).toBe(0)
    expect(disclosure.classList.contains('min-w-0')).toBe(true)
    const categoryTitle = disclosure.querySelector<HTMLElement>('[data-testid="category-title"]')!
    expect(categoryTitle.classList.contains('break-words')).toBe(true)
    expect(categoryTitle.classList.contains('truncate')).toBe(false)
    const body = document.getElementById(disclosure.getAttribute('aria-controls')!)!
    expect(disclosure.getAttribute('aria-expanded')).toBe('true')
    disclosure.click()
    await nextTick()
    expect(disclosure.getAttribute('aria-expanded')).toBe('false')
    expect(body.style.display).toBe('none')
    disclosure.click()
    await nextTick()
    expect(body.style.display).not.toBe('none')
  })

  it('keeps type, expression and actions readable in one shared responsive row per rule', async () => {
    await mountRulesView()

    const rows = Array.from(container.querySelectorAll<HTMLElement>('[data-testid="rule-ledger-row"]'))
    expect(rows).toHaveLength(3)
    for (const [index, type] of ['IP-CIDR', 'DOMAIN-SUFFIX', 'MATCH'].entries()) {
      const row = rows[index]!
      expect(row.classList.contains('csp-rule-row')).toBe(true)
      expect(row.closest('.hidden')).toBeNull()
      const edit = row.querySelector<HTMLButtonElement>('[data-testid="rule-edit"]')!
      expect(edit.tagName).toBe('BUTTON')
      expect(edit.tabIndex).toBe(0)
      expect(edit.classList.contains('break-words')).toBe(true)
      expect(edit.parentElement?.classList.contains('min-w-0')).toBe(true)
      const description = edit.nextElementSibling!
      expect(description.textContent).toContain(type)
      expect(description.classList.contains('break-words')).toBe(true)
      expect(description.classList.contains('truncate')).toBe(false)
      expect(row.querySelectorAll('[data-testid="rule-delete"]')).toHaveLength(1)
      expect(row.querySelector('[data-testid="rule-delete"]')?.getAttribute('aria-label')).toContain(mockRules[index]!.name)
    }
  })

  it('switches categories and updates visible rules using category navigation', async () => {
    await mountRulesView()

    const category = container.querySelector<HTMLSelectElement>('#rules-category-filter')!
    category.value = 'cat-ai'
    category.dispatchEvent(new Event('change'))
    await nextTick()

    expect(container.textContent).toContain('openai.com')
    // LAN category rule should not be rendered in single category view
    expect(container.textContent).not.toContain('10.0.0.0/8')
    expect(new URLSearchParams(location.search).get('category')).toBe('cat-ai')

    const status = container.querySelector<HTMLSelectElement>('[data-testid="rule-status"]')!
    status.value = 'disabled'
    status.dispatchEvent(new Event('change'))
    await nextTick()
    expect(container.querySelector('[data-testid="rule-ledger-row"]')).toBeNull()
    container.querySelector<HTMLButtonElement>('[data-testid="rules-reset-filters"]')!.click()
    await nextTick()
    expect(status.value).toBe('all')
    expect(category.selectedIndex).toBe(0)
    expect(container.querySelectorAll('[data-testid="rule-ledger-row"]')).toHaveLength(3)
    expect(api.put).not.toHaveBeenCalled()
  })

  it('keeps combined criteria visible and removes them one by one or together', async () => {
    await mountRulesView()
    const choose = async (selector: string, value: string) => {
      const select = container.querySelector<HTMLSelectElement>(selector)!
      select.value = value
      select.dispatchEvent(new Event('change'))
      await nextTick()
    }
    const more = container.querySelector<HTMLButtonElement>('[data-testid="rule-more-filters"]')!
    more.click()
    await nextTick()
    await choose('#rules-category-filter', 'cat-ai')
    const search = container.querySelector<HTMLInputElement>('#rules-search-input')!
    search.value = 'openai'
    search.dispatchEvent(new Event('input'))
    await choose('[data-testid="rule-status"]', 'enabled')
    await choose('[data-testid="rule-type-filter"]', 'DOMAIN-SUFFIX')
    await choose('[data-testid="rule-target-filter"]', 'group:grp-ai')
    expect(new URLSearchParams(location.search).get('q')).toBe('openai')
    expect(new URLSearchParams(location.search).get('category')).toBe('cat-ai')
    expect(container.querySelectorAll('[data-testid="rule-ledger-row"]')).toHaveLength(1)
    container.querySelector<HTMLInputElement>('[data-testid="rule-no-resolve-only"]')!.click()
    more.click()
    await nextTick()
    expect(container.querySelector('[data-testid="rule-ledger-row"]')).toBeNull()
    const chips = container.querySelectorAll<HTMLButtonElement>('[data-testid="rule-active-filters"] button')
    expect(chips).toHaveLength(3)
    expect(chips[1]!.textContent).toContain('AI Services')
    chips[2]!.click()
    await nextTick()
    expect(container.querySelector('[data-testid="rule-search-results"]')?.textContent).toContain('openai.com')
    container.querySelector<HTMLButtonElement>('[data-testid="rules-reset-filters"]')!.click()
    await nextTick()
    expect(container.querySelector('[data-testid="rule-active-filters"]')).toBeNull()
    expect(container.querySelectorAll('[data-testid="rule-ledger-row"]')).toHaveLength(3)
    expect(api.put).not.toHaveBeenCalled()
  })

  it('uses the actual match for an unnamed seeded rule and preserves the stored title when editing', async () => {
    const read = vi.mocked(api.get).getMockImplementation()!
    vi.mocked(api.get).mockImplementation(async (path, options) => {
      if (path.endsWith('/rules')) return {
        revision_id: 'rev-test', total: 2,
        policy_rules: [{ ...mockRules[0]!, name: 'rules' }, { ...mockRules[1]!, name: 'rules:Applications' }],
      }
      return read(path, options)
    })
    await mountRulesView()
    const titles = container.querySelectorAll<HTMLButtonElement>('[data-testid="rule-edit"]')
    expect(titles[0]!.textContent).toBe('10.0.0.0/8')
    expect(titles[1]!.textContent).toBe('Applications')
    titles[1]!.click()
    await nextTick()
    expect(container.querySelector<HTMLInputElement>('#rule-name-input')!.value).toBe('rules:Applications')
  })

  it('performs cross-category search and displays category attribution badge', async () => {
    await mountRulesView()

    const searchInput = container.querySelector('input[type="text"]') as HTMLInputElement
    expect(searchInput).not.toBeNull()

    searchInput.value = 'openai'
    searchInput.dispatchEvent(new Event('input'))
    await nextTick()

    expect(container.textContent).toContain('openai.com')
    // Displays category attribution in search results
    expect(container.querySelector('[data-testid="rule-search-results"]')?.textContent).toContain('人工智能')
    expect(container.querySelector('[data-testid="rule-move-up"]')).toBeNull()

    // Clear search button restores full view
    const clearBtn = container.querySelector('[data-testid="rules-clear-query"]') as HTMLButtonElement
    expect(clearBtn).not.toBeNull()
    clearBtn.click()
    await nextTick()

    expect(container.textContent).toContain('10.0.0.0/8')
  })

  it('shows saved order across equal-weight categories, including a non-terminal MATCH', async () => {
    const read = vi.mocked(api.get).getMockImplementation()!
    vi.mocked(api.get).mockImplementation(async (path, options) => {
      if (path.endsWith('/categories')) return mockCategories.map(category => ({ ...category, sort_order: 10 }))
      if (path.endsWith('/rules')) return { revision_id: 'rev-test', total: 3, policy_rules: [
        { ...mockRules[1], position: 0 }, { ...mockRules[2], position: 1 }, { ...mockRules[0], position: 2 },
      ] }
      return read(path, options)
    })
    await mountRulesView()
    container.querySelector<HTMLButtonElement>('[data-testid="rules-ordered"]')!.click()
    await nextTick()
    const list = container.querySelector('[data-testid="rule-saved-order"]')!
    expect(Array.from(list.querySelectorAll('[data-testid="rule-edit"]'), button => button.textContent)).toEqual([
      'OpenAI Domain', 'Final Match', 'Local Private IPs',
    ])
    expect(list.querySelector('[data-testid="rule-move-up"]')).toBeNull()
    expect(container.querySelector('[data-testid="rule-validation-warnings"]')).toBeNull()
    container.querySelector<HTMLButtonElement>('[data-testid="rules-grouped"]')!.click()
    await nextTick()
    expect(container.querySelector('[data-testid="rule-move-up"]')).not.toBeNull()
    expect(api.put).not.toHaveBeenCalled()
  })

  it('allows moving MATCH and shows warnings only after validation', async () => {
    const get = vi.mocked(api.get)
    const defaultGet = get.getMockImplementation()!
    get.mockImplementation(async (path, config) => {
      if (path === '/api/v1/policies/rules') return {
        revision_id: 'rev-test', total: 2,
        policy_rules: [
          { ...mockRules[0], category_id: 'cat-match', position: 0 },
          { ...mockRules[2], position: 1 },
        ],
      }
      if (path === '/api/v1/policies/validate') return {
        valid: true, issues: [{ code: 'match_not_last', severity: 'warning', message: 'MATCH 后仍有规则；保存和导出仍保留当前顺序。' }],
      }
      return defaultGet(path, config)
    })
    await mountRulesView()
    const rows = Array.from(container.querySelectorAll('[data-testid="rule-ledger-row"]'))
    const matchRow = rows.find(row => row.textContent?.includes('Final Match'))!
    expect(rows).toHaveLength(2)
    expect(container.querySelector('[data-testid="terminal-tail-notice"]')).toBeNull()
    expect(container.querySelector('[data-testid="rule-validation-warnings"]')).toBeNull()
    const moveUp = matchRow.querySelector<HTMLButtonElement>('[data-testid="rule-move-up"]')!
    expect(moveUp.disabled).toBe(false)
    moveUp.click()
    await vi.waitFor(() => expect(api.put).toHaveBeenCalledWith('/api/v1/policies/rules/reorder', {
      category_id: 'cat-match', revision_id: 'rev-test', order: ['r-3', 'r-1'],
    }))
    // The reorder request is only admission. Wait for its readback and the
    // saving guard to settle before starting an independent validation.
    await vi.waitFor(() => {
      const currentMatch = Array.from(container.querySelectorAll('[data-testid="rule-ledger-row"]')).find(row => row.textContent?.includes('Final Match'))!
      const fieldset = currentMatch.closest('fieldset') as HTMLFieldSetElement | null
      expect(fieldset).not.toBeNull()
      expect(fieldset!.disabled).toBe(false)
    })
    await nextTick()
    const validate = Array.from(container.querySelectorAll<HTMLButtonElement>('button')).find(button => button.textContent?.includes('校验') || button.textContent?.includes('Validate'))!
    expect(validate).toBeDefined()
    await vi.waitFor(() => expect(validate.disabled).toBe(false))
    validate.click()
    await vi.waitFor(() => expect(api.get).toHaveBeenCalledWith('/api/v1/policies/validate'))
    await vi.waitFor(() => expect(container.querySelector('[data-testid="rule-validation-warnings"]')?.textContent).toContain('MATCH 后仍有规则'))
    expect(container.textContent).toContain('校验通过，有警告')
    expect(container.textContent).toContain('警告不会阻止保存或导出')
    expect(moveUp.disabled).toBe(false)
  })

  it('guards unsaved changes in rule editor modal before discarding', async () => {
    const confirmSpy = vi.spyOn(window, 'confirm').mockReturnValue(false)
    await mountRulesView()

    // Open new rule modal
    const newRuleBtn = Array.from(container.querySelectorAll('button')).find((btn) =>
      btn.textContent?.includes('新建规则') || btn.textContent?.includes('New Rule')
    )
    newRuleBtn?.click()
    await nextTick()

    // Find input inside modal and modify it
    const inputs = container.querySelectorAll('input[type="text"]')
    const exprInput = Array.from(inputs).find((inp) =>
      (inp as HTMLInputElement).placeholder?.includes('google.com')
    ) as HTMLInputElement
    expect(exprInput).toBeDefined()

    exprInput.value = 'custom-rule.example.com'
    exprInput.dispatchEvent(new Event('input'))
    await nextTick()

    // Click cancel button
    const cancelBtn = Array.from(container.querySelectorAll('button')).find(
      (btn) => btn.textContent?.trim() === '取消' || btn.textContent?.trim() === 'Cancel'
    )
    cancelBtn?.click()
    await nextTick()

    expect(confirmSpy).toHaveBeenCalled()
    confirmSpy.mockRestore()
  })

  it('applies modern DaisyUI 5 form controls with associated labels and without legacy bordered or label-text classes', async () => {
    await mountRulesView()

    // Shared desktop and mobile toolbar
    const searchInput = container.querySelector('#rules-search-input') as HTMLInputElement
    expect(searchInput).not.toBeNull()
    const searchLabel = container.querySelector('label[for="rules-search-input"]')
    expect(searchLabel).not.toBeNull()

    expect(container.querySelector('#rules-category-filter')).not.toBeNull()
    expect(container.querySelector('label[for="rules-category-filter"]')).not.toBeNull()

    // 2. Open new rule modal
    const newRuleBtn = Array.from(container.querySelectorAll('button')).find((btn) =>
      btn.textContent?.includes('新建规则') || btn.textContent?.includes('New Rule')
    )
    newRuleBtn?.click()
    await nextTick()

    // Verify label-input associations in RuleEditorModal
    expect(container.querySelector('label[for="rule-category-select"]')).not.toBeNull()
    expect(container.querySelector('#rule-category-select')).not.toBeNull()
    expect(container.querySelector('label[for="rule-name-input"]')).not.toBeNull()
    expect(container.querySelector('#rule-name-input')).not.toBeNull()
    expect(container.querySelector('label[for="rule-type-select"]')).not.toBeNull()
    expect(container.querySelector('#rule-type-select')).not.toBeNull()
    expect(container.querySelector('label[for="rule-expression-input"]')).not.toBeNull()
    expect(container.querySelector('#rule-expression-input')).not.toBeNull()
    expect(container.querySelector('label[for="rule-no-resolve-field"]')).not.toBeNull()
    expect(container.querySelector('#rule-no-resolve-field')).not.toBeNull()

    // Check absence of legacy classes across all rendered DOM
    expect(container.querySelectorAll('.label-text').length).toBe(0)
    expect(container.querySelectorAll('.input-bordered').length).toBe(0)
    expect(container.querySelectorAll('.select-bordered').length).toBe(0)
    expect(container.querySelectorAll('.form-control').length).toBe(0)
  })

  it('renders category modal with DaisyUI 5 layout and associated labels', async () => {
    await mountRulesView()

    // Open manage categories modal
    const manageCatBtn = Array.from(container.querySelectorAll('button')).find((btn) =>
      btn.textContent?.includes('管理分类') || btn.textContent?.includes('Manage Categories')
    )
    manageCatBtn?.click()
    await nextTick()

    // Verify new category form label-input associations
    expect(container.querySelector('label[for="new-category-name"]')).not.toBeNull()
    expect(container.querySelector('#new-category-name')).not.toBeNull()
    expect(container.querySelector('label[for="new-category-sort-order"]')).not.toBeNull()
    expect(container.querySelector('#new-category-sort-order')).not.toBeNull()

    // Verify absence of legacy classes in category modal
    expect(container.querySelectorAll('.label-text').length).toBe(0)
    expect(container.querySelectorAll('.input-bordered').length).toBe(0)
    expect(container.querySelectorAll('.select-bordered').length).toBe(0)
    expect(container.querySelectorAll('.form-control').length).toBe(0)
  })
})
