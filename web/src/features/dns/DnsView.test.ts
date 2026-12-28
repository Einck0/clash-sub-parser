// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, type App } from 'vue'
import { RouterView, createMemoryHistory, createRouter, type Router } from 'vue-router'
import { api } from '@/api/client'
import { locale } from '@/locale'
import DnsView from './DnsView.vue'
import { parse } from './document'

vi.mock('@/api/client', () => {
  class ApiError extends Error {
    status: number
    code: string
    constructor(status: number, code = 'error', message = code) {
      super(message)
      this.status = status
      this.code = code
    }
  }
  return { api: { get: vi.fn(), post: vi.fn(), put: vi.fn() }, ApiError, errorText: () => '错误' }
})

const initialLocale = locale.value
const original = 'nameserver: [1.1.1.1, 8.8.8.8]\nunknown:\n  nested: [keep]\nfallback: [9.9.9.9]\n'
const defaultProbe = { state: 'unsupported', source: 'saved', settings_revision: 1, generation: null, node_source: 'auto', bootstrap_source: 'auto', diagnostics: [{ code: 'unsupported_option', field: 'listen' }], active_fields: ['fallback'], export_only_fields: ['listen'], target_resolution: 'auto' }
const settings = (revision = 1, raw = original, enabled = true, probe = defaultProbe) => ({
  enabled, raw_yaml: raw, revision, updated_at: null, source: 'saved', config: {}, probe,
})
const validated = (raw: string, probe = { ...defaultProbe, state: 'ready', source: 'draft' }) => ({ raw_yaml: raw, config: {}, probe })
const deferred = <T>() => {
  let resolve!: (value: T) => void
  const promise = new Promise<T>(r => { resolve = r })
  return { promise, resolve }
}
let app: App | undefined
let host: HTMLElement | undefined
let router: Router | undefined

async function flush() {
  await nextTick()
  await Promise.resolve()
  await nextTick()
}
async function mount() {
  host = document.createElement('div')
  document.body.append(host)
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/dns', name: 'dns', component: DnsView }],
  })
  await router.push('/dns')
  await router.isReady()
  app = createApp({ render: () => h(RouterView) })
  app.use(router)
  app.mount(host)
  await vi.waitFor(() => expect(host!.querySelector('input[role="switch"]')).not.toBeNull())
  await flush()
  return host
}
async function click(element: HTMLElement) {
  element.click()
  await flush()
}
async function input(element: HTMLInputElement | HTMLTextAreaElement, value: string) {
  element.value = value
  element.dispatchEvent(new Event('input', { bubbles: true }))
  await flush()
}
function button(label: string, root: ParentNode = host!) {
  const found = [...root.querySelectorAll<HTMLButtonElement>('button')].find(element => element.textContent?.trim().includes(label))
  if (!found) throw new Error(`Missing button: ${label}`)
  return found
}
function byLabel<T extends HTMLElement = HTMLElement>(label: string, root: ParentNode = host!) {
  const found = root.querySelector<T>(`[aria-label="${label}"]`)
  if (!found) throw new Error(`Missing control: ${label}`)
  return found
}

beforeEach(() => {
  vi.resetAllMocks()
  locale.value = 'zh-CN'
  vi.mocked(api.get).mockResolvedValue(settings())
  vi.mocked(api.post).mockImplementation((_path, body) => Promise.resolve(validated(String((body as { raw_yaml?: string } | undefined)?.raw_yaml ?? original))))
  vi.mocked(api.put).mockResolvedValue(settings(2))
})

afterEach(() => {
  app?.unmount()
  app = undefined
  host?.remove()
  host = undefined
  router = undefined
  locale.value = initialLocale
  vi.restoreAllMocks()
})

describe('DNS view interactions', () => {
  it('edits fake-ip rule rows in place and persists ordered rules with unknown YAML intact', async () => {
    const raw = [
      'enhanced-mode: fake-ip',
      'fake-ip-filter-mode: rule',
      'fake-ip-filter:',
      '  - DOMAIN-SUFFIX,lan,real-ip',
      '  - DOMAIN-SUFFIX,extra,extension,keep',
      '  - MATCH,fake-ip',
      'unknown:',
      '  nested: [keep, order]',
      '',
    ].join('\n')
    vi.mocked(api.get).mockResolvedValueOnce(settings(1, raw))
    vi.mocked(api.put).mockImplementationOnce((_path, body) => {
      const receipt = settings(2, (body as { raw_yaml: string }).raw_yaml)
      vi.mocked(api.get).mockResolvedValueOnce(receipt)
      return Promise.resolve(receipt)
    })
    await mount()

    expect(host!.querySelector<HTMLButtonElement>('button[data-mode="rule"]')?.getAttribute('aria-pressed')).toBe('true')
    const first = byLabel<HTMLInputElement>('规则值 1')
    expect(first.value).toBe('lan')
    await input(first, 'corp')
    expect(byLabel<HTMLInputElement>('规则值 1')).toBe(first)
    await click(button('添加规则'))
    const added = byLabel<HTMLInputElement>('规则值 4')
    expect(added.value).toBe('')
    await input(added, 'lan')
    await click(byLabel('上移 规则 4'))
    expect(byLabel<HTMLInputElement>('规则值 3')).toBe(added)
    expect(byLabel<HTMLInputElement>('规则值 1')).toBe(first)
    await click(button('保存 DNS'))

    await vi.waitFor(() => expect(host!.textContent).toContain('已保存并读回'))
    expect(api.post).toHaveBeenCalledTimes(1)
    expect(api.put).toHaveBeenCalledTimes(1)
    expect(api.get).toHaveBeenCalledTimes(2)
    const body = vi.mocked(api.put).mock.calls[0][1] as { raw_yaml: string; expected_revision: number }
    expect(body.expected_revision).toBe(1)
    const document = parse(body.raw_yaml)
    expect(document.get('enhanced-mode')).toBe('fake-ip')
    expect(document.get('fake-ip-filter-mode')).toBe('rule')
    expect(document.get('fake-ip-filter')).toEqual([
      'DOMAIN-SUFFIX,corp,real-ip',
      'DOMAIN-SUFFIX,extra,extension,keep',
      'DOMAIN,lan,real-ip',
      'MATCH,fake-ip',
    ])
    expect(document.get('unknown')).toEqual(new Map([['nested', ['keep', 'order']]]))
    expect(byLabel<HTMLInputElement>('规则值 1').value).toBe('corp')
    expect(byLabel<HTMLTextAreaElement>('规则原文 2').value).toBe('DOMAIN-SUFFIX,extra,extension,keep')
    expect(byLabel<HTMLInputElement>('规则值 3').value).toBe('lan')
  })

  it('switches filter modes without injecting defaults or changing the ordered list', async () => {
    const raw = 'fake-ip-filter:\n  - DOMAIN-SUFFIX,lan,real-ip\n  - MATCH,fake-ip\nunknown: keep\n'
    vi.mocked(api.get).mockResolvedValueOnce(settings(1, raw, false))
    await mount()
    for (const mode of ['blacklist', 'whitelist', 'rule', 'blacklist']) {
      const control = host!.querySelector<HTMLButtonElement>(`button[data-mode="${mode}"]`)!
      await click(control)
      expect(control.getAttribute('aria-pressed')).toBe('true')
    }
    await click(button('高级 YAML'))
    const document = parse(host!.querySelector<HTMLTextAreaElement>('#dns-yaml')!.value)
    expect(document.get('fake-ip-filter-mode')).toBe('blacklist')
    expect(document.get('fake-ip-filter')).toEqual(['DOMAIN-SUFFIX,lan,real-ip', 'MATCH,fake-ip'])
    expect(document.has('enhanced-mode')).toBe(false)
    expect(document.has('enable')).toBe(false)
    expect(document.get('unknown')).toBe('keep')
  })

  it('preserves pasted rules and blocks invalid edited rows until corrected', async () => {
    const raw = 'enhanced-mode: fake-ip\nfake-ip-filter-mode: rule\nfake-ip-filter:\n  - DOMAIN-SUFFIX,lan,real-ip\n  - MATCH,fake-ip\n'
    vi.mocked(api.get).mockResolvedValueOnce(settings(1, raw))
    await mount()
    await click(byLabel<HTMLButtonElement>('原文 1'))
    const value = byLabel<HTMLTextAreaElement>('规则原文 1')
    const original = value.value
    const event = new Event('paste', { cancelable: true, bubbles: true })
    Object.defineProperty(event, 'clipboardData', {
      value: { getData: () => 'DOMAIN,one,real-ip\n\nDOMAIN,two,fake-ip\n' },
    })
    value.dispatchEvent(event)
    await flush()
    expect(event.defaultPrevented).toBe(true)
    expect(value.value).toBe(original)
    expect(byLabel<HTMLInputElement>('规则值 2').value).toBe('one')
    expect(byLabel<HTMLInputElement>('规则值 3').value).toBe('two')

    const whitespace = new Event('paste', { cancelable: true, bubbles: true })
    Object.defineProperty(whitespace, 'clipboardData', { value: { getData: () => ' \n\n \t\n' } })
    value.dispatchEvent(whitespace)
    await flush()
    expect(value.value).toBe(original)
    expect(byLabel<HTMLInputElement>('规则值 2').value).toBe('one')
    expect(byLabel<HTMLInputElement>('规则值 3').value).toBe('two')

    await input(byLabel<HTMLInputElement>('规则值 2'), '')
    expect(button('保存 DNS').disabled).toBe(true)
    await input(byLabel<HTMLInputElement>('规则值 2'), 'one')
    expect(button('保存 DNS').disabled).toBe(false)
    await click(byLabel<HTMLButtonElement>('原文 3'))
    await input(byLabel<HTMLTextAreaElement>('规则原文 3'), 'DOMAIN,two,bad')
    expect(host!.textContent).toContain('第 3 行')
    expect(button('保存 DNS').disabled).toBe(true)
    expect(api.put).not.toHaveBeenCalled()
    await click(button('高级 YAML'))
    expect(host!.querySelector<HTMLTextAreaElement>('#dns-yaml')!.value).toContain('DOMAIN,two,bad')
  })

  it('keeps an uncertain PUT locked when readback returns the unchanged baseline, then resumes explicitly', async () => {
    const draft = 'listen: 127.0.0.1:5353\n'
    vi.mocked(api.get)
      .mockResolvedValueOnce(settings(1))
      .mockRejectedValueOnce(new Error('read unavailable'))
      .mockResolvedValueOnce(settings(1))
      .mockResolvedValueOnce(settings(2, draft))
    vi.mocked(api.put)
      .mockRejectedValueOnce(new Error('receipt lost'))
      .mockResolvedValueOnce(settings(2, draft))
    await mount()
    await click(button('高级 YAML'))
    const source = host!.querySelector<HTMLTextAreaElement>('#dns-yaml')!
    await input(source, draft)
    await click(button('保存 DNS'))

    expect(host!.textContent).toContain('保存结果待核实')
    expect(button('重新读取')).toBeTruthy()
    expect(host!.querySelector<HTMLInputElement>('input[role="switch"]')!.disabled).toBe(true)
    expect(host!.querySelector('fieldset')?.hasAttribute('disabled')).toBe(true)
    expect(button('保存 DNS').disabled).toBe(true)
    const leave = new Event('beforeunload', { cancelable: true })
    const preventDefault = vi.fn()
    leave.preventDefault = preventDefault
    window.dispatchEvent(leave)
    expect(preventDefault).toHaveBeenCalled()

    await click(button('重新读取'))
    await flush()
    expect(host!.textContent).toContain('尚未观察到修改')
    expect(host!.textContent).toContain('保留草稿继续编辑')
    expect(button('保存 DNS').disabled).toBe(true)
    expect(api.put).toHaveBeenCalledTimes(1)
    await click(button('保留草稿继续编辑'))
    expect(host!.querySelector<HTMLTextAreaElement>('#dns-yaml')!.value).toBe(draft)
    await click(button('保存 DNS'))
    await vi.waitFor(() => expect(host!.textContent).toContain('已保存并读回'))
    expect(host!.textContent).not.toContain('已核实远端配置与修改一致')
    expect(api.put).toHaveBeenCalledTimes(2)
  })

  it('matches the remote draft after an uncertain PUT without claiming authorship', async () => {
    const draft = 'listen: 127.0.0.1:5353\n'
    vi.mocked(api.get)
      .mockResolvedValueOnce(settings(1))
      .mockResolvedValueOnce(settings(2, draft))
    vi.mocked(api.put).mockRejectedValueOnce(new Error('receipt lost'))
    await mount()
    await click(button('高级 YAML'))
    const source = host!.querySelector<HTMLTextAreaElement>('#dns-yaml')!
    await input(source, draft)
    await click(button('保存 DNS'))

    await vi.waitFor(() => expect(host!.textContent).toContain('已核实远端配置与修改一致'))
    expect(host!.textContent).toContain('无法确认写入者')
    expect(host!.textContent).not.toContain('已保存并读回')
    expect(api.put).toHaveBeenCalledTimes(1)
  })

  it('edits ordered upstream entries, retains multiline paste and switches to YAML without losing unknown data', async () => {
    await mount()
    expect(api.get).toHaveBeenCalledWith('/api/v1/settings/dns')
    await click(button('上游服务器'))
    const main = host!.querySelector<HTMLElement>('#dns-nameserver')!
    expect(byLabel<HTMLInputElement>('主解析 1', main).value).toBe('1.1.1.1')
    await click(byLabel('添加 主解析'))
    const entries = () => [...main.querySelectorAll<HTMLElement>('.entry')]
    expect(entries()).toHaveLength(3)
    await input(entries()[2].querySelector<HTMLInputElement>('input')!, '9.9.9.9')
    await click(byLabel('上移 主解析 3', main))
    await click(byLabel('删除 主解析 3', main))
    expect(entries().map(entry => entry.querySelector<HTMLInputElement>('input')!.value)).toEqual(['1.1.1.1', '9.9.9.9'])
    const paste = new Event('paste', { bubbles: true, cancelable: true })
    Object.defineProperty(paste, 'clipboardData', { value: { getData: () => '4.4.4.4\n\n8.8.4.4\n' } })
    entries()[0].querySelector<HTMLInputElement>('input')!.dispatchEvent(paste)
    await flush()
    expect(paste.defaultPrevented).toBe(true)
    expect(entries().map(entry => entry.querySelector<HTMLInputElement>('input')!.value)).toEqual(['1.1.1.1', '4.4.4.4', '8.8.4.4', '9.9.9.9'])
    const leave = new Event('beforeunload', { cancelable: true })
    const preventDefault = vi.fn()
    leave.preventDefault = preventDefault
    window.dispatchEvent(leave)
    expect(preventDefault).toHaveBeenCalled()
    await click(button('高级 YAML'))
    const source = host!.querySelector<HTMLTextAreaElement>('#dns-yaml')!
    const doc = parse(source.value)
    expect(doc.get('nameserver')).toEqual(['1.1.1.1', '4.4.4.4', '8.8.4.4', '9.9.9.9'])
    expect(doc.get('unknown')).toEqual(new Map([['nested', ['keep']]]))
    expect(doc.get('fallback')).toEqual(['9.9.9.9'])
  })

  it('selects Rule from the top-level control across DNS sections without rewriting the raw list', async () => {
    const rules = ['DOMAIN-SUFFIX,zeta,real-ip', 'DOMAIN,alpha,fake-ip', 'DOMAIN-KEYWORD,beta,real-ip']
    const raw = [
      'enhanced-mode: redir-host',
      'fake-ip-filter-mode: blacklist',
      'fake-ip-filter:',
      ...rules.map(rule => `  - ${rule}`),
      '',
    ].join('\n')
    vi.mocked(api.get).mockResolvedValueOnce(settings(1, raw))
    await mount()

    await click(button('基础解析'))
    expect(button('基础解析').getAttribute('aria-pressed')).toBe('true')
    const rule = host!.querySelector<HTMLButtonElement>('button[data-mode="rule"]')!
    expect(rule.getAttribute('aria-pressed')).toBe('false')
    expect(host!.querySelector('[aria-label="规则值 1"]')).toBeNull()
    await click(rule)

    expect(rule.getAttribute('aria-pressed')).toBe('true')
    expect(host!.querySelector<HTMLButtonElement>('button[data-mode="redir-host"]')?.getAttribute('aria-pressed')).toBe('true')
    expect([...host!.querySelectorAll<HTMLInputElement>('[aria-label^="规则值 "]')].map(item => item.value)).toEqual(['zeta', 'alpha', 'beta'])
    await click(button('高级 YAML'))
    const document = parse(host!.querySelector<HTMLTextAreaElement>('#dns-yaml')!.value)
    expect(document.get('fake-ip-filter-mode')).toBe('rule')
    expect(document.get('enhanced-mode')).toBe('redir-host')
    expect(document.get('fake-ip-filter')).toEqual(rules)
    expect(api.put).not.toHaveBeenCalled()
  })

  it('keeps invalid YAML editable and unsubmittable, and only switches to forms after validation', async () => {
    await mount()
    await click(button('高级 YAML'))
    const source = host!.querySelector<HTMLTextAreaElement>('#dns-yaml')!
    const invalid = 'nameserver: [\n'
    await input(source, invalid)
    expect(source.value).toBe(invalid)
    expect(button('校验并预览').disabled).toBe(true)
    expect(button('保存 DNS').disabled).toBe(true)
    await click(button('保存 DNS'))
    await click(button('基础解析'))
    expect(source.value).toBe(invalid)
    expect(button('高级 YAML').getAttribute('aria-pressed')).toBe('true')
    expect(api.put).not.toHaveBeenCalled()
    const valid = 'nameserver: [9.9.9.9]\n'
    await input(source, valid)
    expect(button('校验并预览').disabled).toBe(false)
    expect(button('保存 DNS').disabled).toBe(false)
    vi.mocked(api.post).mockResolvedValueOnce(validated(valid))
    await click(button('校验并预览'))
    await click(button('基础解析'))
    expect(host!.querySelector<HTMLTextAreaElement>('#dns-yaml')).toBeNull()
    expect(button('基础解析').getAttribute('aria-pressed')).toBe('true')
  })

  it('keeps disabled configuration and exposes unsupported, unconfirmed and inspection states', async () => {
    vi.mocked(api.get).mockResolvedValue(settings())
    await mount()
    expect(host!.textContent).toContain('探针 · 不适用')
    expect(host!.textContent).toContain('unsupported_option')
    const toggle = host!.querySelector<HTMLInputElement>('input[role="switch"]')!
    await click(toggle)
    expect(toggle.checked).toBe(false)
    expect(host!.textContent).toContain('关闭后探针使用自动解析，保留文档。')
    await click(button('高级 YAML'))
    expect(host!.querySelector<HTMLTextAreaElement>('#dns-yaml')!.value).toContain('fallback:')
    const check = deferred<ReturnType<typeof validated>>()
    vi.mocked(api.post).mockReturnValueOnce(check.promise)
    await click(button('校验并预览'))
    expect(host!.textContent).toContain('校验中…')
    check.resolve(validated(original, { ...defaultProbe, state: 'ready', source: 'saved' }))
    await flush()
    await flush()
    expect(host!.textContent).toContain('未确认就绪')
    await click(button('查看作用范围与验证'))
    await vi.waitFor(() => expect(router!.currentRoute.value.query.inspect).toBe('1'))
    expect(host!.querySelector('#dns-inspection')?.textContent).toContain('未确认就绪')
    await click(button('返回编辑'))
    await vi.waitFor(() => expect(router!.currentRoute.value.query.inspect).toBeUndefined())
  })
})
