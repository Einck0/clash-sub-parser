// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick, ref } from 'vue'
import { api, ApiError } from '../../api/client'
import { setLocale } from '../../locales'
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
const submit = () => document.querySelector<HTMLFormElement>('#manual-subscription-form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
const alertText = () => document.querySelector('[role="alert"]')?.textContent?.trim()
function addRow() {
  const add = [...document.querySelectorAll<HTMLButtonElement>('button')].find(button => /添加节点|Add node/.test(button.textContent || ''))!
  add.click()
}
afterEach(() => { app?.unmount(); root?.remove(); vi.restoreAllMocks(); setLocale('zh-CN') })

describe('Manual HTTP import draft', () => {
  it('masks credentials, keeps a rejected draft and focuses the safe row field', async () => {
    vi.spyOn(api, 'post').mockRejectedValue(new ApiError(422, 'invalid_manual_subscription', 'A single host or IP address without URL or authentication is required', undefined, { field: 'nodes.1.server' }))
    setLocale('zh-CN')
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
    expect(alertText()).toBe('节点 1 的主机必须是单一主机名或 IP 地址，不能包含 URL、认证信息或空白。')
  })
  it.each([new Error('network'), new ApiError(503, 'service_unavailable', 'synthetic_private_message')])('locks an uncertain outcome and reconciles by reading before replaying the same key (%s)', async failure => {
    const post = vi.spyOn(api, 'post').mockRejectedValueOnce(failure).mockResolvedValueOnce({ id: 'synthetic-id', source_kind: 'manual', imported_count: 1 })
    setLocale('zh-CN')
    const get = vi.spyOn(api, 'get').mockResolvedValue({ items: [], total: 0 })
    const open = mount()
    await flush(); fill(); await flush()
    document.querySelector<HTMLFormElement>('#manual-subscription-form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }))
    await flush()
    expect(document.querySelector<HTMLFieldSetElement>('#manual-subscription-form fieldset')!.disabled).toBe(true)
    setLocale('en-US'); await flush()
    expect(alertText()).toBe('Result unconfirmed. Read the subscription list first, then reconcile with the same request key; import will not be repeated.')
    expect(alertText()).not.toContain('synthetic_private_message')
    const reconcile = [...document.querySelectorAll<HTMLButtonElement>('button')].find(button => /核对|reconcile/.test(button.textContent || ''))!
    reconcile.click()
    await flush()
    expect(get).toHaveBeenCalledTimes(1)
    expect(post).toHaveBeenCalledTimes(2)
    expect(post.mock.calls[0][2]?.headers).toEqual(post.mock.calls[1][2]?.headers)
    expect(open.value).toBe(false)
    expect([...document.querySelectorAll<HTMLInputElement>('input')].some(target => target.value === 'synthetic-password')).toBe(false)
  })

  it.each([
    ['Invalid field type', ''],
    ['Invalid field type', '1.5'],
    ['Port must be an integer between 1 and 65535', '0'],
    ['Port must be an integer between 1 and 65535', '65536'],
  ])('explains empty/type and out-of-range ports without losing the draft (%s)', async (reason, port) => {
    setLocale('zh-CN')
    const post = vi.spyOn(api, 'post').mockRejectedValueOnce(new ApiError(422, 'invalid_manual_subscription', reason, undefined, { field: 'nodes.1.port' }))
      .mockResolvedValueOnce({ id: 'recovered', source_kind: 'manual', imported_count: 1 })
    const open = mount(); await flush(); fill(); await flush()
    const inputs = document.querySelector('[data-testid="manual-node-row"]')!.querySelectorAll<HTMLInputElement>('input')
    inputs[2]!.value = port; inputs[2]!.dispatchEvent(new Event('input', { bubbles: true })); await flush()
    submit(); await flush()
    expect(alertText()).toBe('节点 1 的端口必须是 1 到 65535 之间的整数。')
    expect(inputs[2]!.getAttribute('aria-invalid')).toBe('true')
    expect(document.activeElement).toBe(inputs[2])
    expect(inputs[4]!.value).toBe('synthetic-password')
    setLocale('en-US'); await flush()
    expect(alertText()).toBe("Node 1's port must be an integer between 1 and 65535.")
    expect(document.activeElement).toBe(inputs[2])
    inputs[2]!.value = '44445'; inputs[2]!.dispatchEvent(new Event('input', { bubbles: true })); await flush()
    expect(document.querySelector('[role="alert"]')).toBeNull()
    expect(inputs[2]!.getAttribute('aria-invalid')).toBe('false')
    submit(); await flush()
    expect(post).toHaveBeenCalledTimes(2)
    expect(open.value).toBe(false)
    expect([...document.querySelectorAll<HTMLInputElement>('input')].some(input => input.value === 'synthetic-password')).toBe(false)
  })

  it.each([
    ['name', 'A subscription name without control characters is required', '订阅名称不能为空，且不能包含控制字符。', 'Enter a subscription name without control characters.'],
    ['name', 'Invalid field type', '订阅名称必须是文本，不能为 null。', 'The subscription name must be text and cannot be null.'],
    ['nodes.2.username', 'Invalid field type', '节点 2 的用户名必须是文本，不能为 null。', 'Node 2: The username must be text and cannot be null.'],
    ['nodes.2.port', 'Field cannot be null', '节点 2 的端口必须是 1 到 65535 之间的整数。', "Node 2's port must be an integer between 1 and 65535."],
    ['nodes.2.name', 'A node name without control characters is required', '节点 2 的名称不能为空，且不能包含控制字符。', 'Node 2: Enter a node name without control characters.'],
    ['nodes.2.port', 'Port must be an integer between 1 and 65535', '节点 2 的端口必须是 1 到 65535 之间的整数。', "Node 2's port must be an integer between 1 and 65535."],
    ['nodes.2.server', 'A single host or IP address without URL or authentication is required', '节点 2 的主机必须是单一主机名或 IP 地址，不能包含 URL、认证信息或空白。', 'Node 2: Enter a single hostname or IP address without a URL, authentication information, or whitespace.'],
    ['nodes.2.server', 'Duplicate HTTP connection in this batch', '节点 2 的HTTP 连接与本批其他节点重复，请删除重复项或修正连接配置。', 'Node 2: This HTTP connection duplicates another node in this batch. Remove the duplicate or correct its connection settings.'],
    ['nodes.2.server', 'HTTP node could not be normalized', '节点 2 的HTTP 连接无法规范化，请检查主机、端口和认证配置。', 'Node 2: The HTTP connection could not be normalized. Check the host, port, and authentication settings.'],
    ['nodes.2.username', 'Username and password must be provided together', '节点 2 的用户名和密码必须同时填写或同时留空。', 'Node 2: Provide both username and password, or leave both empty.'],
    ['nodes.2.username', 'Username must not contain control characters or surrounding whitespace', '节点 2 的用户名不能包含控制字符或首尾空白。', 'Node 2: The username must not contain control characters or surrounding whitespace.'],
    ['nodes.2.password', 'Password must not contain control characters or surrounding whitespace', '节点 2 的密码不能包含控制字符或首尾空白。', 'Node 2: The password must not contain control characters or surrounding whitespace.'],
    ['body', 'Request body exceeds the limit or cannot be read', '导入内容超过大小限制或无法读取，请减少节点数量后重试。', 'The import input exceeds the size limit or could not be read. Reduce the number of nodes and retry.'],
    ['object', 'Unknown or duplicate field', '导入输入结构无效或包含未知、重复字段，请关闭面板后重新填写。', 'The import input structure is invalid or contains unknown or duplicate fields. Close the panel and enter the draft again.'],
    ['nodes', 'At least one HTTP node is required', '请至少添加一个 HTTP 节点。', 'Add at least one HTTP node.'],
    ['enabled', 'Invalid field type', '节点列表或启用选项格式无效，请关闭面板后重新填写。', 'The node list or enabled option has an invalid format. Close the panel and enter the draft again.'],
    ['idempotency_key', 'A valid Idempotency-Key is required', '导入请求标识无效，请关闭面板后重新填写并提交。', 'The import request identifier is invalid. Close the panel, enter the draft again, and submit.'],
  ])('interprets the exact producer error with live language and safe focus (%s / %s)', async (field, reason, zh, en) => {
    setLocale('zh-CN')
    vi.spyOn(api, 'post').mockRejectedValue(new ApiError(422, 'invalid_manual_subscription', reason, undefined, { field }))
    const open = mount(); await flush(); fill(); addRow(); await flush()
    submit(); await flush()
    expect(alertText()).toBe(zh)
    const marked = document.querySelector<HTMLInputElement>('#manual-subscription-form [aria-invalid="true"]')
    if (field === 'name' || field.startsWith('nodes.2.')) {
      const index = ['name', 'server', 'port', 'username', 'password'].indexOf(field.split('.').at(-1)!)
      const target = field === 'name' ? document.querySelector('[data-testid="manual-sub-name"]')
        : document.querySelectorAll('[data-testid="manual-node-row"]')[1]!.querySelectorAll('input')[index]
      expect(marked).toBe(target)
      expect(document.activeElement).toBe(target)
    } else expect(marked).toBeNull()
    setLocale('en-US'); await flush()
    expect(alertText()).toBe(en)
    expect(open.value).toBe(true)
    expect(document.querySelector<HTMLInputElement>('[data-testid="manual-sub-name"]')!.value).toBe('Synthetic manual')
    expect(document.querySelectorAll('[data-testid="manual-node-row"] input[type="password"]')).toHaveLength(4)
  })

  it.each(['nodes.0.port', 'nodes.3.port', 'nodes.1.5.port', 'nodes.01.port', 'nodes.1.credentials', 'nodes.1.server.secret', 'synthetic_private_path'])('rejects unsafe or invalid field references (%s)', async field => {
    setLocale('zh-CN')
    vi.spyOn(api, 'post').mockRejectedValue(new ApiError(422, 'invalid_manual_subscription', 'Port must be an integer between 1 and 65535', undefined, { field }))
    mount(); await flush(); fill(); await flush(); submit(); await flush()
    expect(alertText()).toBe('无法导入。请检查订阅名称和各节点输入后重试。')
    expect(document.querySelector('#manual-subscription-form [aria-invalid="true"]')).toBeNull()
    expect(alertText()).not.toContain(field)
    setLocale('en-US'); await flush()
    expect(alertText()).toBe('Import could not be completed. Check the subscription name and each node, then retry.')
  })

  it('never echoes unknown sensitive error content even with an allowed field', async () => {
    const privateMessage = 'https://synthetic-user:synthetic-password@private.invalid/body nodes.1.port'
    vi.spyOn(api, 'post').mockRejectedValue(new ApiError(422, 'invalid_manual_subscription', privateMessage, undefined, { field: 'nodes.1.port', body: privateMessage }))
    mount(); await flush(); fill(); await flush(); submit(); await flush()
    expect(alertText()).toBe('无法导入。请检查订阅名称和各节点输入后重试。')
    expect(document.querySelector('#manual-subscription-form [aria-invalid="true"]')).toBeNull()
    expect(document.body.textContent).not.toContain(privateMessage)
  })

  it.each([
    [401, '登录已失效，请重新登录后重试。', 'Your session has expired. Sign in again, then retry.'],
    [403, '没有导入权限或安全校验未通过，请确认管理员身份并重新登录后重试。', 'Import permission or security verification failed. Check your administrator access and sign in again before retrying.'],
    [409, '导入请求冲突。请先读取订阅列表核对已有结果，再决定是否重试。', 'The import request conflicts with an earlier request. Read the subscription list to check the existing result before deciding whether to retry.'],
  ])('offers safe recovery without retrying an authorization/conflict rejection (%i)', async (status, zh, en) => {
    setLocale('zh-CN')
    const post = vi.spyOn(api, 'post').mockRejectedValue(new ApiError(status, 'synthetic_code', 'synthetic_private_message', undefined, { field: 'nodes.1.port' }))
    mount(); await flush(); fill(); await flush(); submit(); await flush()
    expect(alertText()).toBe(zh)
    expect(document.querySelector<HTMLFieldSetElement>('fieldset')!.disabled).toBe(false)
    expect(post).toHaveBeenCalledTimes(1)
    expect(document.querySelector<HTMLInputElement>('[data-testid="manual-sub-name"]')!.value).toBe('Synthetic manual')
    setLocale('en-US'); await flush(); expect(alertText()).toBe(en)
    expect(document.body.textContent).not.toContain('synthetic_private_message')
  })

  it('clears positional errors when rows are deleted and clears drafts when closed', async () => {
    vi.spyOn(api, 'post').mockRejectedValue(new ApiError(422, 'invalid_manual_subscription', 'Port must be an integer between 1 and 65535', undefined, { field: 'nodes.2.port' }))
    const open = mount(); await flush(); fill(); addRow(); await flush(); submit(); await flush()
    expect(alertText()).toBe('节点 2 的端口必须是 1 到 65535 之间的整数。')
    document.querySelector('[data-testid="manual-node-row"]')!.querySelector<HTMLButtonElement>('button')!.click(); await flush()
    expect(document.querySelector('[role="alert"]')).toBeNull()
    expect(document.querySelector('#manual-subscription-form [aria-invalid="true"]')).toBeNull()
    open.value = false; await flush(); open.value = true; await flush()
    expect(document.querySelector<HTMLInputElement>('[data-testid="manual-sub-name"]')!.value).toBe('')
    expect(document.querySelector('[role="alert"]')).toBeNull()
    expect(document.querySelectorAll('[data-testid="manual-node-row"] input[type="password"]')).toHaveLength(2)
  })
})
