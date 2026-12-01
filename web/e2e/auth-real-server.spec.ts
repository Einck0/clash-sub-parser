import { test, expect } from './fixtures'
import type { Page } from '@playwright/test'
import { instance } from './instance.mjs'

// Service preparation and API-only cases are owned by run_ui_acceptance.py, not
// by a browser fixture. These cases consume only its ready isolated instance.
const baseURL = instance.origin
const viewSelectors: Record<string, string> = {
  nodes: '[aria-labelledby="nodes-title"]', probes: '[aria-labelledby="nodes-title"]',
  policy: '[aria-labelledby="policy-title"]', publications: '[data-testid="client-subscriptions-page"]',
}
const viewSelector = (view: string) => viewSelectors[view] || `[data-testid="${view}-view"]`

function watchErrors(page: Page) {
  const errors: string[] = []
  const unauthorized: string[] = []
  page.on('console', msg => { if (msg.type() === 'error') errors.push(msg.text()) })
  page.on('pageerror', err => errors.push(err.message))
  page.on('response', res => { if (res.url().includes('/api/v1/') && res.status() === 401) unauthorized.push(res.url()) })
  return { errors, unauthorized }
}

// Mode selection is explicit in config; absent/invalid mode fails closed, not skip.
test.describe('Open authentication', () => {
  test('dirty legacy token is purged without a 401 or blocked business view', async ({ page }) => {
    const observed = watchErrors(page)
    await page.goto(baseURL)
    await page.evaluate(() => localStorage.setItem('csp_token', 'legacy-corrupted-dirty-bearer-token'))
    await page.reload()
    await expect(page.getByTestId('header-auth-badge')).toContainText(/Open Mode|开放模式/)
    expect(await page.evaluate(() => localStorage.getItem('csp_token'))).toBeNull()
    await expect(page.getByTestId('auth-gate')).not.toBeVisible()
    for (const view of ['subscriptions', 'nodes', 'settings']) {
      await page.goto(`${baseURL}/#${view}`)
      await expect(page.locator(viewSelector(view))).toBeVisible()
    }
    await expect(page.getByTestId('auth-mode-badge')).toContainText(/Open Mode|开放模式/)
    expect(observed.unauthorized).toEqual([])
    expect(observed.errors).toEqual([])
  })

  test('anonymous access, theme persistence and mobile controls work on the real server', async ({ page }) => {
    const observed = watchErrors(page)
    await page.goto(`${baseURL}/#subscriptions`)
    await expect(page.locator('#subscriptions-title')).toBeVisible()
    await expect(page.getByText(/No subscriptions yet|暂无订阅源/)).toBeVisible()
    const theme = page.locator('header [data-testid="theme-toggle"]')
    await theme.click()
    await page.getByRole('menuitemradio', { name: /cyberpunk|赛博朋克/i }).click()
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'cyberpunk')
    await page.reload()
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'cyberpunk')
    for (const width of [375, 390, 1440]) {
      await page.setViewportSize({ width, height: 900 })
      await expect(theme).toBeVisible()
      await expect(page.locator('header .header-health-indicator button, header button[aria-label="Refresh health"], header button[aria-label="刷新健康检测"]')).toBeVisible()
      await page.getByTestId('header-auth-badge').click()
      await expect(page.getByTestId('settings-view')).toBeVisible()
      for (const view of ['subscriptions', 'nodes', 'probes', 'policy', 'publications', 'settings']) {
        await page.goto(`${baseURL}/#${view}`)
        await expect(page.locator(viewSelector(view))).toBeVisible()
        const widths = await page.evaluate(() => [document.documentElement, document.body, document.querySelector('header')].map(el => [el!.scrollWidth, el!.clientWidth]))
        for (const [scrollWidth, clientWidth] of widths) expect(scrollWidth).toBeLessThanOrEqual(clientWidth)
      }
    }
    expect(observed.unauthorized).toEqual([])
    expect(observed.errors).toEqual([])
  })
})

test.describe('Protected authentication', () => {
  test('gate blocks business calls, validates empty/invalid tokens and authenticates a valid token', async ({ page }) => {
    const blind401: string[] = []
    page.on('response', res => {
      if (/\/api\/v1\/(subscriptions|nodes)/.test(res.url()) && res.status() === 401) blind401.push(res.url())
    })
    await page.goto(baseURL)
    await expect(page.getByTestId('header-auth-badge')).toContainText(/Protected|受保护/)
    const gate = page.getByTestId('auth-gate')
    const input = page.getByTestId('auth-gate-token-input')
    const submit = page.getByTestId('auth-gate-submit')
    await expect(gate).toBeVisible()
    await submit.click()
    await expect(page.getByTestId('auth-gate-error')).toContainText('令牌不能为空')
    await input.fill('invalid-token-guess')
    await submit.click()
    await expect(page.getByTestId('auth-gate-error')).toContainText('令牌无效或已过期，请检查后重试')
    await expect(input).toHaveAttribute('type', 'password')
    await page.getByTestId('auth-gate-toggle-visibility').click()
    await expect(input).toHaveAttribute('type', 'text')
    await page.getByTestId('auth-gate-toggle-visibility').click()
    await expect(input).toHaveAttribute('type', 'password')
    await input.fill(instance.token)
    await submit.click()
    await expect(gate).not.toBeVisible()
    expect(await page.evaluate(() => localStorage.getItem('csp_token'))).toBe(instance.token)
    for (const view of ['subscriptions', 'nodes']) {
      await page.goto(`${baseURL}/#${view}`)
      await expect(page.locator(`#${view}-title`)).toBeVisible()
      await expect(gate).not.toBeVisible()
    }
    expect(blind401).toEqual([])
  })

  test('escape hatch clears stale stored and staged credentials then accepts valid login', async ({ page }) => {
    await page.goto(baseURL)
    await page.evaluate(() => localStorage.setItem('csp_token', 'stale-corrupted-token'))
    await page.reload()
    await expect(page.getByTestId('auth-gate')).toBeVisible()
    const input = page.getByTestId('auth-gate-token-input')
    await input.fill('some-staged-input')
    await page.getByTestId('auth-gate-reset').click()
    expect(await page.evaluate(() => localStorage.getItem('csp_token'))).toBeNull()
    await expect(input).toHaveValue('')
    await input.fill(instance.token)
    await page.getByTestId('auth-gate-submit').click()
    await expect(page.getByTestId('auth-gate')).not.toBeVisible()
  })
})
