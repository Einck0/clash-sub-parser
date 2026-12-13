// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import RuleEditorModal from './RuleEditorModal.vue'
import RuleCategoryModal from './RuleCategoryModal.vue'
import RulesView from './RulesView.vue'
import { useRules } from './useRules'
import { api } from '../../api/client'
import { setLocale, t } from '../../locales'
import type { PolicyRuleView } from './rulesTypes'

describe('Rule draft persistence boundary', () => {
  let app: ReturnType<typeof createApp> | null = null
  let container: HTMLDivElement
  beforeEach(() => {
    setLocale('zh-CN')
    container = document.createElement('div')
    document.body.appendChild(container)
    HTMLDialogElement.prototype.showModal = function () { this.open = true }
    HTMLDialogElement.prototype.close = function () { this.open = false }
  })
  afterEach(() => {
    app?.unmount()
    app = null
    container.remove()
    vi.restoreAllMocks()
  })
  const categories = [{ id: 'cat-one', name: 'Custom', sort_order: 10 }]

  it.each([undefined, 'cat-one'])('keeps category membership (%s) when editing and supports explicit removal', async categoryId => {
    const save = vi.fn()
    const rule: PolicyRuleView = { id: 'existing', revision_id: 'one', position: 3, enabled: true,
      category_id: categoryId, category: 'Custom', expression: 'FINAL', builtin_target: 'DIRECT' }
    app = createApp({ render: () => h(RuleEditorModal, {
      modelValue: true, rule, categories, groups: [], saving: false, onSave: save,
    }) })
    app.mount(container)
    await nextTick()
    const category = container.querySelector<HTMLSelectElement>('#rule-category-select')!
    expect(category.value).toBe('cat-one')
    const submit = container.querySelector<HTMLButtonElement>('button[form="rule-editor-form"]')!
    submit.click()
    expect(save).toHaveBeenLastCalledWith(expect.objectContaining({ category_id: 'cat-one', category: 'Custom', expression: 'FINAL' }))
    category.value = ''
    category.dispatchEvent(new Event('change'))
    await nextTick()
    submit.click()
    expect(save).toHaveBeenLastCalledWith(expect.objectContaining({ category_id: '', category: '', expression: 'FINAL' }))
  })

  it('previews only the chosen target and submits that exact rule without the previous action', async () => {
    const save = vi.fn()
    const rule: PolicyRuleView = { id: 'existing', revision_id: 'one', position: 3, enabled: true,
      expression: 'PROCESS-PATH,/Applications/My App', builtin_target: 'REJECT-DROP' }
    app = createApp({ render: () => h(RuleEditorModal, {
      modelValue: true, rule, categories, groups: [{ id: 'group_a', name: 'Region A' }], saving: false, onSave: save,
    }) })
    app.mount(container)
    await nextTick()
    const preview = container.querySelector('[data-testid="rule-draft-preview"] code')!
    expect(preview.textContent).toBe('PROCESS-PATH,/Applications/My App → REJECT-DROP')
    const type = container.querySelector<HTMLSelectElement>('#rule-type-select')!
    for (const value of ['DOMAIN', 'PROCESS-PATH']) {
      type.value = value
      type.dispatchEvent(new Event('change'))
      await nextTick()
    }
    container.querySelector<HTMLInputElement>('input[value="group"]')!.click()
    await nextTick()
    expect(preview.textContent).toBe('PROCESS-PATH,/Applications/My App → Region A')
    expect(save).not.toHaveBeenCalled()
    container.querySelector<HTMLButtonElement>('button[form="rule-editor-form"]')!.click()
    expect(save).toHaveBeenCalledWith(expect.objectContaining({ expression: rule.expression, target_group_id: 'group_a', builtin_target: '' }))
  })

  it('protects weight-only category drafts and retains failed inline edits', async () => {
    const update = vi.fn()
    const close = vi.fn()
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
    app = createApp({ render: () => h(RuleCategoryModal, {
      modelValue: true, categories, saving: false, error: 'Category edit rejected',
      'onUpdate-category': update, 'onUpdate:modelValue': close,
    }) })
    app.mount(container)
    await nextTick()
    const weight = container.querySelector<HTMLInputElement>('#new-category-sort-order')!
    weight.value = '50'
    weight.dispatchEvent(new Event('input'))
    await nextTick()
    const unload = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(unload)
    expect(unload.defaultPrevented).toBe(true)
    container.querySelector<HTMLButtonElement>('[data-testid="modal-dialog-close"]')!.click()
    expect(confirm).toHaveBeenCalledOnce()
    expect(close).not.toHaveBeenCalled()
    container.querySelector<HTMLButtonElement>('[data-testid="category-edit"]')!.click()
    await nextTick()
    const name = container.querySelector<HTMLInputElement>('[data-testid="category-edit-name"]')!
    name.value = 'Retained name'
    name.dispatchEvent(new Event('input'))
    await nextTick()
    container.querySelector<HTMLButtonElement>('[data-testid="category-edit-save"]')!.click()
    expect(update).toHaveBeenCalledWith('cat-one', { name: 'Retained name', sort_order: 10 })
    expect(name.value).toBe('Retained name')
    expect(container.querySelector('[role="alert"]')?.textContent).toContain('Category edit rejected')
  })

  it('keeps the editor dirty after submitting without a successful persistence result', async () => {
    const save = vi.fn()
    const close = vi.fn()
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
    app = createApp({ render: () => h(RuleEditorModal, {
      modelValue: true, rule: null, categories, groups: [], saving: false,
      error: 'Server rejected this rule', onSave: save, 'onUpdate:modelValue': close,
    }) })
    app.mount(container)
    await nextTick()
    const name = container.querySelector('#rule-name-input') as HTMLInputElement
    name.value = 'My draft'
    name.dispatchEvent(new Event('input'))
    const value = container.querySelector('#rule-expression-input') as HTMLInputElement
    value.value = 'example.test'
    value.dispatchEvent(new Event('input'))
    await nextTick()
    container.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }))
    await nextTick()
    expect(save).toHaveBeenCalledOnce()
    expect(container.querySelector('[data-testid="rule-save-error"]')?.textContent).toContain('Server rejected')
    const cancel = Array.from(container.querySelectorAll('button')).find(button => button.textContent?.trim() === '取消')!
    cancel.click()
    expect(confirm).toHaveBeenCalledOnce()
    expect(close).not.toHaveBeenCalled()
    expect(name.value).toBe('My draft')
  })

  it.each(['footer', 'submit'] as const)('retains invalid rule drafts and focuses the field through the %s submission path', async mode => {
    const save = vi.fn()
    const close = vi.fn()
    app = createApp({ render: () => h(RuleEditorModal, {
      modelValue: true, rule: null, categories, groups: [], saving: false,
      onSave: save, 'onUpdate:modelValue': close,
    }) })
    app.mount(container)
    await nextTick()
    const form = container.querySelector('#rule-editor-form') as HTMLFormElement
    const button = Array.from(container.querySelectorAll('button')).find(button => button.textContent?.trim() === t('common.save'))!
    expect(button.type).toBe('submit')
    expect(button.form).toBe(form)
    expect(form.noValidate).toBe(true)
    const submit = () => mode === 'footer'
      ? button.click()
      : form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    const name = container.querySelector('#rule-name-input') as HTMLInputElement
    name.value = 'Retained rule draft'
    name.dispatchEvent(new Event('input'))
    const type = container.querySelector('#rule-type-select') as HTMLSelectElement
    const input = container.querySelector('#rule-expression-input') as HTMLInputElement
    for (const kind of ['DOMAIN', 'DOMAIN-SUFFIX']) {
      type.value = kind
      type.dispatchEvent(new Event('change'))
      for (const value of ['', '   ', '\t\u3000', '\u0085', 'example .test', '例子.\u3000测试']) {
        input.value = value
        input.dispatchEvent(new Event('input'))
        await nextTick()
        submit()
        await nextTick()
        expect(save).not.toHaveBeenCalled()
        expect(close).not.toHaveBeenCalled()
        expect(container.querySelector('dialog[open]')).not.toBeNull()
        expect(input.value).toBe(value)
        expect(name.value).toBe('Retained rule draft')
        expect(input.getAttribute('aria-invalid')).toBe('true')
        expect(container.querySelector('[data-testid="rule-expression-error"]')?.textContent).toBeTruthy()
        expect(document.activeElement).toBe(input)
      }
    }
    input.value = '例子.测试'
    input.dispatchEvent(new Event('input'))
    await nextTick()
    submit()
    await nextTick()
    expect(save).toHaveBeenCalledOnce()
    expect(save.mock.calls[0][0].expression).toBe('DOMAIN-SUFFIX,例子.测试')
    expect(container.querySelector('[data-testid="rule-expression-error"]')).toBeNull()
  })

  it.each([
    'MATCH', 'FINAL', 'DOMAIN-SUFFIX,bücher.example,extended-matching', 'DOMAIN-SUFFIX,no-resolve',
    'IP-CIDR,192.0.2.0/24,no-resolve', 'IP-CIDR6,2001:db8::/32,no-resolve', 'GEOIP,CN,no-resolve',
    'RULE-SET,provider,no-resolve',
    'PROCESS-NAME,My App', 'PROCESS-PATH,/Applications/My App.app/Contents/MacOS/App',
    'DOMAIN-REGEX,^foo, bar[0-9]{1,3}\\.example$',
    'AND,((DOMAIN-SUFFIX,example.org), (PROCESS-NAME,My App))',
  ])('does not replace an existing rule type or alter its matching value: %s', async expression => {
    const save = vi.fn()
    const rule: PolicyRuleView = { id: 'existing-rule', revision_id: 'revision-one', expression, builtin_target: 'DIRECT', position: 0, enabled: true }
    app = createApp({ render: () => h(RuleEditorModal, {
      modelValue: true, rule, categories, groups: [], saving: false, onSave: save,
    }) })
    app.mount(container)
    await nextTick()
    container.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }))
    await nextTick()
    expect(save).toHaveBeenCalledOnce()
    expect(save.mock.calls[0][0].expression).toBe(expression)
  })

  it('keeps an invalid edit in the real parent, then saves a correction and reopens the read-back value', async () => {
    let saved: PolicyRuleView = { id: 'editable-rule', name: 'Editable rule', category_id: categories[0]!.id, expression: 'DOMAIN-SUFFIX,original.test', enabled: true, position: 0, revision_id: 'revision-one', builtin_target: 'DIRECT' }
    vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path.endsWith('/categories')) return categories
      if (path.endsWith('/rules')) return { policy_rules: [{ ...saved }], revision_id: 'revision-one', total: 1 }
      return { items: [], total: 0 }
    })
    const put = vi.spyOn(api, 'put').mockImplementation(async (_path, payload) => {
      saved = { ...saved, ...(payload as Partial<PolicyRuleView>) }
      return { ...saved }
    })
    const settle = async () => {
      for (let i = 0; i < 12; i++) await Promise.resolve()
      await nextTick()
    }
    app = createApp(RulesView)
    app.mount(container)
    await settle()
    ;(container.querySelector('[data-testid="rule-edit"]') as HTMLButtonElement).click()
    await settle()
    const input = container.querySelector('#rule-expression-input') as HTMLInputElement
    input.value = ''
    input.dispatchEvent(new Event('input'))
    await nextTick()
    const save = Array.from(container.querySelectorAll('button')).find(button => button.textContent?.trim() === t('common.save'))!
    save.click()
    await settle()
    expect(put).not.toHaveBeenCalled()
    expect(saved.expression).toBe('DOMAIN-SUFFIX,original.test')
    expect(container.querySelector('dialog[open]')).not.toBeNull()
    expect(input.value).toBe('')
    expect(document.activeElement).toBe(input)

    input.value = '例子.测试'
    input.dispatchEvent(new Event('input'))
    await nextTick()
    input.closest('form')!.dispatchEvent(new Event('submit', { cancelable: true }))
    await settle()
    expect(put).toHaveBeenCalledOnce()
    expect(saved.expression).toBe('DOMAIN-SUFFIX,例子.测试')
    expect(container.querySelector('dialog[open]')).toBeNull()
    ;(container.querySelector('[data-testid="rule-edit"]') as HTMLButtonElement).click()
    await settle()
    expect((container.querySelector('#rule-expression-input') as HTMLInputElement).value).toBe('例子.测试')
    expect(container.querySelector('[data-testid="rule-expression-error"]')).toBeNull()
  })

  it('prevents adding no-resolve to a domain rule and preserves it on legal IP saves', async () => {
    const save = vi.fn()
    app = createApp({ render: () => h(RuleEditorModal, {
      modelValue: true, rule: null, categories, groups: [], saving: false, onSave: save,
    }) })
    app.mount(container)
    await nextTick()

    const noResolve = container.querySelector('#rule-no-resolve-field') as HTMLInputElement
    expect(noResolve.disabled).toBe(true)
    expect(container.querySelector('[data-testid="rule-no-resolve-help"]')?.textContent).toContain('当前类型不支持')
    const typeSelect = container.querySelector('#rule-type-select') as HTMLSelectElement
    typeSelect.value = 'IP-CIDR'
    typeSelect.dispatchEvent(new Event('change'))
    await nextTick()
    expect(noResolve.disabled).toBe(false)
    const value = container.querySelector('#rule-expression-input') as HTMLInputElement
    value.value = '192.0.2.0/24'
    value.dispatchEvent(new Event('input'))
    noResolve.click()
    await nextTick()
    container.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }))
    await nextTick()
    expect(save).toHaveBeenCalledOnce()
    expect(save.mock.calls[0][0].expression).toBe('IP-CIDR,192.0.2.0/24,no-resolve')
  })

  it('explains historical no-resolve misuse without rewriting it in the editor', async () => {
    const save = vi.fn()
    const rule: PolicyRuleView = {
      id: 'legacy-invalid-rule',
      revision_id: 'rev-test',
      builtin_target: 'DIRECT',
      expression: 'DOMAIN-SUFFIX,example.org,no-resolve',
      position: 0,
      enabled: true,
    }
    app = createApp({ render: () => h(RuleEditorModal, {
      modelValue: true, rule, categories, groups: [], saving: false, onSave: save,
    }) })
    app.mount(container)
    await nextTick()

    const noResolve = container.querySelector('#rule-no-resolve-field') as HTMLInputElement
    expect(noResolve).not.toBeNull()
    expect(noResolve.checked).toBe(true)
    expect(container.querySelector('[data-testid="rule-no-resolve-warning"]')?.textContent).toContain('请取消此选项')
    container.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }))
    await nextTick()
    expect(save).not.toHaveBeenCalled()
    noResolve.click()
    await nextTick()
    expect(noResolve.checked).toBe(false)
  })

  it('keeps a preserved no-resolve option visible and removable after switching to MATCH', async () => {
    const save = vi.fn()
    const rule: PolicyRuleView = {
      id: 'legacy-ip-rule',
      revision_id: 'rev-test',
      builtin_target: 'DIRECT',
      expression: 'IP-CIDR,192.0.2.0/24,no-resolve',
      position: 0,
      enabled: true,
    }
    app = createApp({ render: () => h(RuleEditorModal, {
      modelValue: true, rule, categories, groups: [], saving: false, onSave: save,
    }) })
    app.mount(container)
    await nextTick()

    const typeSelect = container.querySelector('#rule-type-select') as HTMLSelectElement
    typeSelect.value = 'MATCH'
    typeSelect.dispatchEvent(new Event('change'))
    await nextTick()

    const noResolve = container.querySelector('#rule-no-resolve-field') as HTMLInputElement
    expect(noResolve).not.toBeNull()
    expect(noResolve.checked).toBe(true)
    noResolve.click()
    await nextTick()
    expect(noResolve.checked).toBe(false)
    container.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }))
    await nextTick()
    expect(save).toHaveBeenCalledOnce()
    expect(save.mock.calls[0][0].expression).toBe('MATCH')
  })

  it('does not clear a category name before the parent acknowledges success', async () => {
    const create = vi.fn()
    app = createApp({ render: () => h(RuleCategoryModal, { modelValue: true, categories, saving: false, onCreateCategory: create }) })
    app.mount(container)
    await nextTick()
    const input = container.querySelector('#new-category-name') as HTMLInputElement
    input.value = 'Unsaved category'
    input.dispatchEvent(new Event('input'))
    await nextTick()
    const save = Array.from(container.querySelectorAll('button')).find(button => button.textContent?.trim() === '保存')!
    save.click()
    await nextTick()
    expect(input.value).toBe('Unsaved category')
    const unload = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(unload)
    expect(unload.defaultPrevented).toBe(true)
  })

  it('disables rule inputs and close while the accepted save is pending', async () => {
    const pending = ref(false)
    const close = vi.fn()
    app = createApp({ render: () => h(RuleEditorModal, {
      modelValue: true, rule: null, categories, groups: [], saving: pending.value,
      'onUpdate:modelValue': close,
    }) })
    app.mount(container)
    await nextTick()
    const name = container.querySelector('#rule-name-input') as HTMLInputElement
    name.value = 'Submitted draft'
    name.dispatchEvent(new Event('input'))
    pending.value = true
    await nextTick()
    expect(name.matches(':disabled')).toBe(true)
    const cancel = Array.from(container.querySelectorAll('button')).find(button => button.textContent?.trim() === '取消')!
    cancel.click()
    expect(close).not.toHaveBeenCalled()
    pending.value = false
    await nextTick()
    expect(name.matches(':disabled')).toBe(false)
    expect(name.value).toBe('Submitted draft')
  })

  it('freezes category inputs during save and shows persistent failure inside the modal', async () => {
    app = createApp({ render: () => h(RuleCategoryModal, {
      modelValue: true, categories, saving: true, error: 'Category write rejected',
    }) })
    app.mount(container)
    await nextTick()
    expect(container.querySelector('#new-category-name')?.matches(':disabled')).toBe(true)
    expect(container.querySelector('#new-category-sort-order')?.matches(':disabled')).toBe(true)
    expect(container.querySelector('[role="alert"]')?.textContent).toContain('Category write rejected')
  })

  it.each(['rule', 'category'] as const)('does not repeat an acknowledged %s create when refreshing fails', async kind => {
    const state = useRules()
    const created = kind === 'rule'
      ? { id: 'created-rule', expression: 'DOMAIN,example.test', enabled: true, position: 0, revision_id: 'revision-one' }
      : { id: 'created-category', name: 'Created category', sort_order: 10 }
    const post = vi.spyOn(api, 'post').mockResolvedValue(created)
    const get = vi.spyOn(api, 'get').mockRejectedValue(new Error('Read-back unavailable'))
    const create = () => kind === 'rule'
      ? state.createRule({ expression: 'DOMAIN,example.test', builtin_target: 'DIRECT' })
      : state.createCategory({ name: 'Created category', sort_order: 10 })

    expect(await create()).toEqual(created)
    expect(state.refreshRequired.value).toBe(true)
    expect(state.error.value).toContain('修改已保存')
    expect(state.error.value).toContain('Read-back unavailable')
    await expect(create()).rejects.toThrow('请先重新读取')
    expect(post).toHaveBeenCalledTimes(1)

    await expect(state.loadData()).rejects.toThrow('Read-back unavailable')
    expect(state.refreshRequired.value).toBe(true)
    expect(state.error.value).toContain('修改已保存')
    get.mockImplementation(async (path: string) => {
      if (path.endsWith('/categories')) return kind === 'category' ? [created] : []
      if (path.endsWith('/rules')) return { policy_rules: kind === 'rule' ? [created] : [], revision_id: 'revision-one', total: kind === 'rule' ? 1 : 0 }
      return { items: [], total: 0 }
    })
    await state.loadData()
    expect(state.refreshRequired.value).toBe(false)
    expect(state.error.value).toBeNull()
    expect(post).toHaveBeenCalledTimes(1)
    expect(kind === 'rule' ? state.rules.value : state.categories.value).toEqual([created])
  })

  it('closes the acknowledged rule create in the real parent and offers only a read retry', async () => {
    let failRulesRead = false
    const created: PolicyRuleView = { id: 'created-rule', expression: 'DOMAIN-SUFFIX,example.test', enabled: true, position: 0, revision_id: 'revision-one' }
    const get = vi.spyOn(api, 'get').mockImplementation(async (path: string) => {
      if (path.endsWith('/categories')) return categories
      if (path.endsWith('/rules')) {
        if (failRulesRead) throw new Error('Rules read-back unavailable')
        return { policy_rules: [], revision_id: 'revision-one', total: 0 }
      }
      return { items: [], total: 0 }
    })
    const post = vi.spyOn(api, 'post').mockImplementation(async () => {
      failRulesRead = true
      return created
    })
    const settle = async () => {
      for (let i = 0; i < 12; i++) await Promise.resolve()
      await nextTick()
    }
    app = createApp(RulesView)
    app.mount(container)
    await settle()
    const newRule = Array.from(container.querySelectorAll('button')).find(button => button.textContent?.trim() === t('rules.newRule'))!
    newRule.click()
    await settle()
    const input = container.querySelector('#rule-expression-input') as HTMLInputElement
    input.value = 'example.test'
    input.dispatchEvent(new Event('input'))
    input.closest('form')!.dispatchEvent(new Event('submit', { cancelable: true }))
    await settle()
    expect(post).toHaveBeenCalledTimes(1)
    expect(container.querySelector('dialog[open]')).toBeNull()
    expect(container.textContent).toContain('修改已保存')
    expect(newRule.disabled).toBe(true)
    newRule.click()
    expect(post).toHaveBeenCalledTimes(1)

    failRulesRead = false
    const reads = get.mock.calls.length
    const retry = Array.from(container.querySelectorAll('button')).find(button => button.textContent?.trim() === t('common.retry'))!
    retry.click()
    await settle()
    expect(get.mock.calls.length).toBeGreaterThan(reads)
    expect(post).toHaveBeenCalledTimes(1)
    expect(newRule.disabled).toBe(false)
  })

  it('retains an editable create after an actual write failure', async () => {
    const state = useRules()
    const post = vi.spyOn(api, 'post').mockRejectedValue(new Error('Write rejected'))
    const get = vi.spyOn(api, 'get')
    await expect(state.createCategory({ name: 'Unsaved category', sort_order: 10 })).rejects.toThrow('Write rejected')
    expect(state.refreshRequired.value).toBe(false)
    expect(state.saving.value).toBe(false)
    expect(post).toHaveBeenCalledOnce()
    expect(get).not.toHaveBeenCalled()
  })

  it('ignores a repeated toggle while the same rule is pending and retains state on failure', async () => {
    const state = useRules()
    const rule: PolicyRuleView = { id: 'rule-one', expression: 'DOMAIN,example.com', enabled: true, position: 0, revision_id: 'revision-one' }
    state.rules.value = [rule]
    let reject!: (reason: Error) => void
    const put = vi.spyOn(api, 'put').mockImplementationOnce(() => new Promise((_resolve, fail) => { reject = fail }))
    const pending = state.toggleRuleEnabled(rule).catch(error => error)
    await state.toggleRuleEnabled(rule)
    expect(put).toHaveBeenCalledOnce()
    expect(state.rules.value[0].enabled).toBe(true)
    reject(new Error('Save rejected'))
    expect((await pending).message).toBe('Save rejected')
    expect(state.rules.value[0].enabled).toBe(true)
    expect(state.busyRuleIds.value.size).toBe(0)
  })
})
