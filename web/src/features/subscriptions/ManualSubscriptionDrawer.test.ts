// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { api, ApiError } from '../../api/client'
import ManualSubscriptionDrawer from './ManualSubscriptionDrawer.vue'

vi.mock('../auth/useAuth', () => ({ useAuth: () => ({ state: ref('open'), status: ref({ subject: '' }) }) }))
let app: ReturnType<typeof createApp> | undefined
let root: HTMLDivElement
const flush = async () => { for (let i = 0; i < 5; i++) { await Promise.resolve(); await nextTick() } }
function mount() {
  const open = ref(true)
  root = document.createElement('div')
  document.body.append(root)
  app = createApp({ render: () => h(ManualSubscriptionDrawer, { modelValue: open.value, 'onUpdate:modelValue': (value: boolean) => { open.value = value } }) })
  app.mount(root)
  return open
}
function input(selector: string, value: string) {
  const target = document.querySelector<HTMLInputElement>(selector)!
  target.value = value
  target.dispatchEvent(new Event('input', { bubbles: true }))
}
function fill() {
  input('[data-testid="manual-sub-name"]', 'Synthetic manual')
  const row = document.querySelector('[data-testid="manual-node-row"]')!
  const values = ['美国·梅萨', 'proxy.synthetic.invalid', '44445', 'synthetic-user', 'synthetic-password']
  row.querySelectorAll<HTMLInputElement>('input').forEach((target, i) => { target.value = values[i]; target.dispatchEvent(new Event('input', { bubbles: true })) })
}
afterEach(() => { app?.unmount(); root?.remove(); vi.restoreAllMocks() })

describe('Manual HTTP import draft', () => {
  it('masks credentials, keeps a rejected draft and focuses the safe row field', async () => {
    vi.spyOn(api, 'post').mockRejectedValue(new ApiError(422, 'invalid_manual_subscription', 'Invalid host', undefined, { field: 'nodes.1.server' }))
    const open = mount()
    await flush()
    fill()
    await flush()
    expect(document.querySelectorAll('[data-testid="manual-node-row"] input[type="password"]')).toHaveLength(2)
    const server = document.querySelector('[data-testid="manual-node-row"]')!.querySelectorAll<HTMLInputElement>('input')[1]!
    document.querySelector<HTMLFormElement>('#manual-subscription-form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await flush()
    expect(open.value).toBe(true)
    expect(document.querySelector<HTMLInputElement>('[data-testid="manual-sub-name"]')!.value).toBe('Synthetic manual')
    expect(document.querySelector<HTMLFieldSetElement>('#manual-subscription-form fieldset')!.disabled).toBe(false)
    expect(server.getAttribute('aria-invalid')).toBe('true')
    expect(document.activeElement).toBe(server)
    expect(document.querySelector('[role="alert"]')?.textContent).toContain('nodes.1.server')
  })
  it('locks an uncertain outcome and reconciles by reading before replaying the same key', async () => {
    const post = vi.spyOn(api, 'post').mockRejectedValueOnce(new Error('network')).mockResolvedValueOnce({ id: 'synthetic-id', source_kind: 'manual', imported_count: 1 })
    const get = vi.spyOn(api, 'get').mockResolvedValue({ items: [], total: 0 })
    const open = mount()
    await flush(); fill(); await flush()
    document.querySelector<HTMLFormElement>('#manual-subscription-form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await flush()
    expect(document.querySelector<HTMLFieldSetElement>('#manual-subscription-form fieldset')!.disabled).toBe(true)
    const reconcile = [...document.querySelectorAll<HTMLButtonElement>('button')].find(button => /核对|reconcile/.test(button.textContent || ''))!
    reconcile.click()
    await flush()
    expect(get).toHaveBeenCalledTimes(1)
    expect(post).toHaveBeenCalledTimes(2)
    expect(post.mock.calls[0][2]?.headers).toEqual(post.mock.calls[1][2]?.headers)
    expect(open.value).toBe(false)
    expect([...document.querySelectorAll<HTMLInputElement>('input')].some(target => target.value === 'synthetic-password')).toBe(false)
  })
})
