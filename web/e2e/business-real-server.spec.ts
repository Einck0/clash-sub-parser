import { test, expect } from './fixtures'
import { instance } from './instance.mjs'
import { runDnsScenario } from './dns-scenario'

// No network mocks: every save, validation and read-back reaches the downloaded
// same-SHA binary. Sources stay disabled and are never fetched.
test.describe('Business', () => {
  test('create a disabled synthetic subscription, edit it, save and reload its persisted value', async ({ page }) => {
    await page.goto(`${instance.origin}/#/subscriptions`)
    await page.getByRole('button', { name: /添加订阅源|Add subscription/i }).first().click()
    await page.getByTestId('subscription-name-input').fill('Acceptance synthetic source')
    await page.getByTestId('subscription-url-input').fill('https://example.invalid/acceptance')
    await page.locator('form:visible input[type="checkbox"]').uncheck()
    const createdResponse = page.waitForResponse(res => res.url().endsWith('/api/v1/subscriptions') && res.request().method() === 'POST')
    await page.getByTestId('subscription-drawer-save-btn').click()
    const created = await createdResponse
    expect(created.status()).toBe(201)
    const record = (await created.json()).data
    expect(record.enabled).toBe(false)
    const card = page.getByTestId('subscription-card').filter({ hasText: 'Acceptance synthetic source' })
    await expect(card).toBeVisible()
    await card.getByTestId('subscription-actions-trigger').click()
    await page.getByTestId('sub-action-edit').click()
    await page.getByTestId('subscription-name-input').fill('Acceptance saved and reloaded')
    const updatedResponse = page.waitForResponse(res => res.url().endsWith(`/api/v1/subscriptions/${record.id}`) && res.request().method() === 'PATCH')
    await page.getByTestId('subscription-drawer-save-btn').click()
    expect((await updatedResponse).status()).toBe(200)
    await expect(page.getByTestId('subscription-drawer-save-btn')).not.toBeVisible()
    await page.reload()
    await expect(page.getByTestId('subscription-card').filter({ hasText: 'Acceptance saved and reloaded' })).toBeVisible()
    const readback = await page.request.get(`${instance.origin}/api/v1/subscriptions/${record.id}`)
    expect(readback.status()).toBe(200)
    expect((await readback.json()).data).toMatchObject({ name: 'Acceptance saved and reloaded', enabled: false })
  })

  test('DNS visual draft saves and survives reload; invalid raw YAML cannot mutate the saved revision', async ({ page }) => {
    await runDnsScenario(page)
  })
})
