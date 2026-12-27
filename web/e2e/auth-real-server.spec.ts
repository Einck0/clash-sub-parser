// Real Go server E2E: isolated temporary DBs and OS-assigned loopback ports only.
// This suite never accepts an external BASE_URL and never uses production ports.
import { test, expect, type Page } from '@playwright/test'
import { spawn, execFileSync } from 'node:child_process'
import http from 'node:http'
import net from 'node:net'
import fs from 'node:fs'
import path from 'node:path'
import os from 'node:os'
import { fileURLToPath } from 'node:url'

const __filename = fileURLToPath(import.meta.url)
const __dirname = path.dirname(__filename)
const repoRoot = path.resolve(__dirname, '../../')
const TEST_ADMIN_TOKEN = 'test-admin-token-2026-playwright'

function getFreePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const server = net.createServer()
    server.listen(0, '127.0.0.1', () => {
      const address = server.address()
      if (!address || typeof address === 'string') {
        server.close(() => reject(new Error('Could not allocate an ephemeral loopback port')))
        return
      }
      server.close(() => resolve(address.port))
    })
    server.on('error', reject)
  })
}

function waitForHealthy(baseUrl: string, timeoutMs = 15_000): Promise<void> {
  const deadline = Date.now() + timeoutMs
  return new Promise((resolve, reject) => {
    const poll = () => {
      if (Date.now() >= deadline) {
        reject(new Error(`Timed out waiting for isolated CSP server at ${baseUrl}`))
        return
      }
      let retryScheduled = false
      const retry = () => {
        if (retryScheduled) return
        retryScheduled = true
        setTimeout(poll, 100)
      }
      const request = http.get(`${baseUrl}/healthz`, response => {
        response.resume()
        if (response.statusCode === 200) resolve()
        else retry()
      })
      request.on('error', retry)
      request.setTimeout(1000, () => request.destroy())
    }
    poll()
  })
}

interface RunningServer {
  url: string
  port: number
  stop: () => Promise<void>
}

function ensureWebBundle(): string {
  const webDir = path.join(repoRoot, 'web', 'dist')
  const index = path.join(webDir, 'index.html')
  const assets = path.join(webDir, 'assets')
  if (!fs.existsSync(index) || !fs.statSync(assets, { throwIfNoEntry: false })?.isDirectory()) {
    throw new Error(`Playwright requires the prebuilt Vite bundle at ${webDir}; build it in the authorized CI job first`)
  }
  const files = fs.readdirSync(assets)
  if (!files.some(file => file.endsWith('.js')) || !files.some(file => file.endsWith('.css'))) {
    throw new Error(`Playwright requires JavaScript and CSS assets in ${assets}`)
  }
  return webDir
}

function sanitizedEnvironment(): NodeJS.ProcessEnv {
  return Object.fromEntries(Object.entries(process.env).filter(([name]) =>
    !name.startsWith('CSP_') && !['ADMIN_TOKEN', 'DB_PATH', 'FETCH_PROXY', 'WEBASSETS_DIST_DIR'].includes(name)))
}

function ensureCspBinary(tmpDir: string): string {
  const binaryPath = path.join(tmpDir, 'csp')
  execFileSync('go', ['build', '-o', binaryPath, './cmd/csp'], { cwd: repoRoot, env: sanitizedEnvironment(), stdio: 'pipe' })
  return binaryPath
}

function stopChild(child: ReturnType<typeof spawn>): Promise<void> {
  return new Promise(resolve => {
    if (child.exitCode !== null || child.signalCode !== null || child.pid === undefined) {
      resolve()
      return
    }
    let killTimer: ReturnType<typeof setTimeout> | undefined
    const closed = () => {
      if (killTimer) clearTimeout(killTimer)
      resolve()
    }
    child.once('close', closed)
    child.once('error', closed)
    child.kill('SIGTERM')
    killTimer = setTimeout(() => child.kill('SIGKILL'), 2000)
  })
}

async function startServer(adminToken?: string): Promise<RunningServer> {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'csp-playwright-'))
  let child: ReturnType<typeof spawn> | undefined
  try {
    const webDir = ensureWebBundle()
    const binary = ensureCspBinary(tmpDir)
    const port = await getFreePort()
    if (port === 17000 || port === 18080) throw new Error(`Unsafe production port allocated: ${port}`)
    const dbPath = path.join(tmpDir, 'isolated.db')
    const args = [
      'serve', '-addr', `127.0.0.1:${port}`, '-db', dbPath, '-web-dir', webDir,
      '-disable-subscription-scheduler', '-disable-probe-coordinator',
    ]
    if (adminToken) args.push('-admin-token', adminToken)
    child = spawn(binary, args, {
      cwd: repoRoot,
      env: { ...sanitizedEnvironment(), HOME: tmpDir, TMPDIR: tmpDir },
      stdio: ['ignore', 'ignore', 'ignore'],
    })
    child.on('error', () => { /* startup health check reports failure */ })
    const url = `http://127.0.0.1:${port}`
    await waitForHealthy(url)
    return {
      url,
      port,
      stop: async () => {
        await stopChild(child!)
        fs.rmSync(tmpDir, { recursive: true, force: true })
      },
    }
  } catch (error) {
    if (child) await stopChild(child)
    fs.rmSync(tmpDir, { recursive: true, force: true })
    throw error
  }
}

function record(value: unknown, label: string): Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) throw new Error(`Invalid ${label} response`)
  return value as Record<string, unknown>
}

function requiredString(value: Record<string, unknown>, key: string, label: string): string {
  const result = value[key]
  if (typeof result !== 'string' || !result) throw new Error(`Missing ${label} field ${key}`)
  return result
}

async function jsonRecord(response: Response, label: string): Promise<Record<string, unknown>> {
  return record(await response.json() as unknown, label)
}

function appUrl(server: RunningServer, route: string) {
  return `${server.url}/#/${route.replace(/^\//, '')}`
}

async function h1(page: Page, pattern: RegExp) {
  await expect(page.locator('main').getByRole('heading', { level: 1, name: pattern })).toBeVisible()
}

async function navigateMain(page: Page, name: RegExp) {
  const width = await page.evaluate(() => window.innerWidth)
  if (width < 1056) {
    await page.getByRole('button', { name: /^(打开导航|Open navigation)$/ }).click()
    const dialog = page.getByRole('dialog').last()
    const navigation = dialog.getByRole('navigation', { name: /^(主导航|Main navigation)$/ })
    await navigation.getByRole('link', { name, exact: true }).click()
    await expect(dialog).toBeHidden()
    return
  }
  const navigation = page.getByRole('navigation', { name: /^(主导航|Main navigation)$/ })
  await navigation.getByRole('link', { name, exact: true }).click()
}

async function clearBrowserState(page: Page) {
  await page.context().clearCookies()
  await page.goto(appUrl(openServer!, 'dashboard'))
  await page.evaluate(() => {
    localStorage.clear()
    sessionStorage.clear()
  })
}

let openServer: RunningServer
let protectedServer: RunningServer

test.beforeAll(async () => {
  openServer = await startServer()
  protectedServer = await startServer(TEST_ADMIN_TOKEN)
})

test.afterAll(async () => {
  await protectedServer?.stop()
  await openServer?.stop()
})

test.describe('real authentication and session safety', () => {
  test('open mode purges dirty legacy credentials and supports real authenticated navigation without errors', async ({ page }) => {
    const unauthorized: string[] = []
    const pageErrors: string[] = []
    page.on('response', response => {
      if (response.url().includes('/api/v1/') && response.status() === 401) unauthorized.push(response.url())
    })
    page.on('pageerror', error => pageErrors.push(error.message))

    await page.context().clearCookies()
    await page.goto(appUrl(openServer, 'dashboard'))
    await page.evaluate(() => {
      localStorage.setItem('csp_token', 'legacy-corrupted-bearer-token')
      sessionStorage.setItem('csp_csrf_token', 'legacy-csrf-token')
      sessionStorage.setItem('csp.session.csrf', 'stale-session-csrf-token')
    })
    await page.reload()

    await h1(page, /^(概览|Overview)$/)
    await expect(page.getByText(/开放模式|Open mode/)).toBeVisible()
    await expect(page.getByRole('heading', { name: /管理控制台|Management console/ })).toHaveCount(0)
    expect(await page.evaluate(() => localStorage.getItem('csp_token'))).toBeNull()
    expect(await page.evaluate(() => ({
      legacy: sessionStorage.getItem('csp_csrf_token'),
      current: sessionStorage.getItem('csp.session.csrf'),
      values: Array.from({ length: sessionStorage.length }, (_, index) => sessionStorage.getItem(sessionStorage.key(index) ?? '')).filter(Boolean),
    }))).toEqual({ legacy: null, current: null, values: [] })
    const visibleText = await page.locator('body').innerText()
    expect(visibleText).not.toContain('legacy-corrupted-bearer-token')
    expect(visibleText).not.toContain('legacy-csrf-token')
    expect(visibleText).not.toContain('stale-session-csrf-token')

    for (const [label, heading] of [
      [/^(节点|Nodes)$/, /^(节点|Nodes)$/],
      [/^(订阅|Subscriptions)$/, /^(订阅|Subscriptions)$/],
      [/^(设置|Settings)$/, /^(设置|Settings)$/],
    ] as const) {
      await navigateMain(page, label)
      await h1(page, heading)
    }
    expect(unauthorized).toEqual([])
    expect(pageErrors).toEqual([])
  })

  test('protected mode rejects invalid and blank input, recovers with a valid session, and logs out', async ({ page }) => {
    const unauthorized: string[] = []
    const pageErrors: string[] = []
    page.on('response', response => {
      if (response.url().includes('/api/v1/') && !response.url().endsWith('/api/v1/auth/login') && response.status() === 401) unauthorized.push(response.url())
    })
    page.on('pageerror', error => pageErrors.push(error.message))
    await page.context().clearCookies()
    await page.goto(appUrl(protectedServer, 'dashboard'))

    await expect(page.getByRole('heading', { name: /管理控制台|Management console/ })).toBeVisible()
    const token = page.getByLabel(/管理员令牌|Administrator token/)
    await expect(token).toHaveAttribute('type', 'password')
    const submit = page.getByRole('button', { name: /登录|Sign in/ })
    await expect(submit).toBeDisabled()
    await token.fill('invalid-token-guess')
    await submit.click()
    await expect(page.getByText(/令牌无效|Invalid token/)).toBeVisible()
    await expect(token).toHaveValue('')

    await token.fill(TEST_ADMIN_TOKEN)
    await submit.click()
    await h1(page, /^(概览|Overview)$/)
    await expect(page.getByRole('heading', { name: /管理控制台|Management console/ })).toHaveCount(0)
    expect(await page.evaluate(() => localStorage.getItem('csp_token'))).toBeNull()
    expect(await page.evaluate(() => sessionStorage.getItem('csp.session.csrf'))).toBeTruthy()
    await navigateMain(page, /^(节点|Nodes)$/)
    await h1(page, /^(节点|Nodes)$/)
    await navigateMain(page, /^(订阅|Subscriptions)$/)
    await h1(page, /^(订阅|Subscriptions)$/)
    await navigateMain(page, /^(设置|Settings)$/)
    await h1(page, /^(设置|Settings)$/)

    const logoutResponse = page.waitForResponse(response =>
      response.url().endsWith('/api/v1/auth/logout') && response.request().method() === 'POST')
    await page.getByRole('button', { name: /退出|Sign out/ }).click()
    expect((await logoutResponse).status()).toBe(200)
    await expect(page.getByRole('heading', { name: /管理控制台|Management console/ })).toBeVisible()
    await expect(page.getByLabel(/管理员令牌|Administrator token/)).toHaveValue('')
    expect(await page.evaluate(() => sessionStorage.getItem('csp.session.csrf'))).toBeNull()
    const status = await page.evaluate(async () => {
      const response = await fetch('/api/v1/auth/status', { credentials: 'same-origin' })
      const body: unknown = await response.json()
      return { status: response.status, body }
    })
    const statusBody = record(status.body, 'auth status')
    const statusData = record(statusBody.data, 'auth status data')
    expect(status.status).toBe(200)
    expect(statusData.authenticated).toBe(false)
    expect(unauthorized).toEqual([])
    expect(pageErrors).toEqual([])
  })


  test('protected API rejects an unauthenticated request while the real gate is shown', async ({ page }) => {
    await page.context().clearCookies()
    await page.goto(appUrl(protectedServer, 'dashboard'))
    const response = await page.evaluate(async () => {
      const result = await fetch('/api/v1/nodes', { credentials: 'same-origin' })
      const body: unknown = await result.json()
      return { status: result.status, body }
    })
    const body = record(response.body, 'unauthenticated nodes')
    expect(response.status).toBe(401)
    expect(typeof body.code).toBe('string')
    await expect(page.getByLabel(/管理员令牌|Administrator token/)).toBeVisible()
  })
})

test.describe('real navigation, layout, and interaction contracts', () => {
  test('dashboard and nodes navigation use current accessible names and do not overflow the viewport', async ({ page }) => {
    await clearBrowserState(page)
    await page.goto(appUrl(openServer, 'dashboard'))
    await h1(page, /^(概览|Overview)$/)

    const widthBefore = await page.evaluate(() => ({ inner: window.innerWidth, scroll: document.documentElement.scrollWidth }))
    expect(widthBefore.scroll).toBeLessThanOrEqual(widthBefore.inner + 1)
    await navigateMain(page, /^(节点|Nodes)$/)
    await h1(page, /^(节点|Nodes)$/)
    await expect(page.getByLabel(/节点搜索|Search nodes/)).toBeVisible()
    await expect(page.getByRole('button', { name: /^(健康|Health):/ }).first()).toBeVisible()

    const widthAfter = await page.evaluate(() => ({ inner: window.innerWidth, scroll: document.documentElement.scrollWidth }))
    expect(widthAfter.scroll).toBeLessThanOrEqual(widthAfter.inner + 1)
    await navigateMain(page, /^(概览|Overview)$/)
    await h1(page, /^(概览|Overview)$/)
  })

  test('multi-select overlays preserve geometry, close on Escape, and restore trigger focus', async ({ page }) => {
    await clearBrowserState(page)
    await page.goto(appUrl(openServer, 'nodes'))
    await h1(page, /^(节点|Nodes)$/)
    const health = page.getByRole('button', { name: /^(健康|Health):/ }).first()
    const measure = () => page.locator('main').evaluate(element => {
      const box = element.getBoundingClientRect()
      return { x: box.x, width: box.width, scroll: document.documentElement.scrollWidth }
    })
    const before = await measure()

    await health.click()
    const dialog = page.getByRole('dialog').last()
    await expect(dialog).toBeVisible()
    const whileOpen = await measure()
    const panel = await dialog.locator('.layer-panel').boundingBox()
    expect(panel).not.toBeNull()
    expect(panel!.x).toBeGreaterThanOrEqual(0)
    expect(panel!.x + panel!.width).toBeLessThanOrEqual(await page.evaluate(() => window.innerWidth) + 1)
    expect(panel!.y).toBeGreaterThanOrEqual(0)
    expect(panel!.y + panel!.height).toBeLessThanOrEqual(await page.evaluate(() => window.innerHeight) + 1)
    expect(whileOpen.x).toBe(before.x)
    expect(whileOpen.width).toBe(before.width)
    expect(whileOpen.scroll).toBeLessThanOrEqual(before.scroll + 1)
    const checkboxes = dialog.getByRole('checkbox')
    await checkboxes.nth(0).check()
    await checkboxes.nth(1).check()
    await expect(checkboxes.nth(0)).toBeChecked()
    await expect(checkboxes.nth(1)).toBeChecked()
    await expect.poll(() => page.evaluate(() => new URLSearchParams(location.hash.split('?')[1] ?? '').getAll('health_status')))
      .toEqual(['healthy', 'unhealthy'])
    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
    await expect(health).toBeFocused()

    const after = await measure()
    expect(after.x).toBe(before.x)
    expect(after.width).toBe(before.width)
    expect(after.scroll).toBeLessThanOrEqual(before.scroll + 1)
  })

  test('secondary filter drawer has a real close path and keeps focus contained', async ({ page }) => {
    await clearBrowserState(page)
    await page.goto(appUrl(openServer, 'nodes'))
    await h1(page, /^(节点|Nodes)$/)
    const filters = page.getByRole('button', { name: /^(筛选|Filters)$/ })
    await filters.click()
    const drawer = page.getByRole('dialog').last()
    await expect(drawer).toBeVisible()
    await expect(drawer.getByRole('heading', { name: /筛选|Filters/ })).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(drawer).toBeHidden()
    await expect(filters).toBeFocused()
  })

  test('theme preference persists without an auth credential and the mobile menu is usable', async ({ page }) => {
    await clearBrowserState(page)
    await page.goto(appUrl(openServer, 'dashboard'))
    await h1(page, /^(概览|Overview)$/)

    const themeButton = page.getByRole('button', { name: /暗色|dark theme|亮色|light theme/i }).first()
    await themeButton.click()
    const savedTheme = await page.evaluate(() => ({ theme: localStorage.getItem('csp.ui.theme'), html: document.documentElement.dataset.theme }))
    expect(savedTheme.theme).toBe(savedTheme.html)
    await page.reload()
    expect(await page.locator('html').getAttribute('data-theme')).toBe(savedTheme.theme)
    expect(await page.evaluate(() => localStorage.getItem('csp_token'))).toBeNull()

    if ((await page.evaluate(() => window.innerWidth)) < 1056) {
      await navigateMain(page, /^(节点|Nodes)$/)
      await h1(page, /^(节点|Nodes)$/)
    }
  })
})

test.describe('real HTTP regression contracts', () => {
  test('removed legacy endpoints remain explicit 410 responses rather than SPA fallbacks', async () => {
    for (const endpoint of ['/yaml', '/script']) {
      const response = await fetch(`${openServer.url}${endpoint}`)
      expect(response.status).toBe(410)
      const body = await response.text()
      expect(body).toContain('legacy_endpoint_removed')
      expect(body).not.toContain('<!DOCTYPE html>')
    }
  })

  test('a fresh policy can still create and delete a rule through the real API', async () => {
    const groupResponse = await fetch(`${openServer.url}/api/v1/policies/groups`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ name: 'IntegrationProxyGroup', group_type: 'select' }),
    })
    expect(groupResponse.status).toBe(201)
    const groupEnvelope = await jsonRecord(groupResponse, 'policy group create')
    const group = record(groupEnvelope.data, 'policy group')
    const groupId = requiredString(group, 'id', 'policy group')

    const ruleResponse = await fetch(`${openServer.url}/api/v1/policies/rules`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        kind: 'policy',
        target_group_id: groupId,
        expression: 'DOMAIN-SUFFIX,playwright-regression.example',
        position: 0,
      }),
    })
    expect(ruleResponse.status).toBe(201)
    const ruleEnvelope = await jsonRecord(ruleResponse, 'policy rule create')
    const rule = record(ruleEnvelope.data, 'policy rule')
    const ruleId = requiredString(rule, 'id', 'policy rule')
    expect(requiredString(rule, 'revision_id', 'policy rule')).toBeTruthy()

    const deletion = await fetch(`${openServer.url}/api/v1/policies/rules/${ruleId}`, { method: 'DELETE' })
    expect(deletion.status).toBe(204)
    const repeatedDeletion = await fetch(`${openServer.url}/api/v1/policies/rules/${ruleId}`, { method: 'DELETE' })
    expect(repeatedDeletion.status).toBe(404)
  })

  test('a blank subscription secret reference is rejected without mutating the real record', async () => {
    const createdResponse = await fetch(`${openServer.url}/api/v1/subscriptions`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        name: 'Isolated subscription',
        source_url_secret_ref: 'https://example.com/subscription',
        enabled: true,
        refresh_policy: { interval_seconds: 3600 },
      }),
    })
    expect(createdResponse.status).toBe(201)
    const createdEnvelope = await jsonRecord(createdResponse, 'subscription create')
    const created = record(createdEnvelope.data, 'subscription')
    const subscriptionId = requiredString(created, 'id', 'subscription')
    const revision = requiredString(created, 'revision', 'subscription')

    const patch = await fetch(`${openServer.url}/api/v1/subscriptions/${subscriptionId}`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json', 'If-Match': revision },
      body: JSON.stringify({ source_url_secret_ref: '   ' }),
    })
    expect(patch.status).toBe(422)
    const patchBody = await jsonRecord(patch, 'subscription validation')
    expect(patchBody.code).toBe('invalid_source_url_secret_ref')

    const reread = await fetch(`${openServer.url}/api/v1/subscriptions/${subscriptionId}`)
    expect(reread.status).toBe(200)
    const actualEnvelope = await jsonRecord(reread, 'subscription reread')
    const actual = record(actualEnvelope.data, 'subscription reread data')
    expect(actual.source_url_secret_ref).toBe(created.source_url_secret_ref)
    expect(actual.revision).toBe(revision)
  })

  test('isolated servers use ephemeral loopback ports only', () => {
    for (const server of [openServer, protectedServer]) {
      expect(server.port).toBeGreaterThan(0)
      expect(server.port).not.toBe(17000)
      expect(server.port).not.toBe(18080)
      expect(server.url).toMatch(/^http:\/\/127\.0\.0\.1:\d+$/)
    }
  })
})
