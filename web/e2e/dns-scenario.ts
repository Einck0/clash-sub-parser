import { expect, type Page } from '@playwright/test'
import { instance } from './instance.mjs'

// Shared unchanged business work for regression and both lifecycle comparison
// arms. Every response comes from the downloaded real service, never a mock.
export async function runDnsScenario(page: Page) {
  await page.goto(`${instance.origin}/#/dns`)
  await expect(page.getByTestId('dns-workspace-status')).toBeVisible()
  const pending = page.getByTestId('dns-list-new-fake-ip-filter')
  await pending.fill('acceptance.example.invalid')
  await expect(page.getByTestId('dns-pending-entries')).toBeVisible()
  await page.getByTestId('dns-list-add-fake-ip-filter').click()
  await expect(pending).toHaveValue('')
  await expect(page.getByTestId('dns-dirty-badge')).toBeVisible()
  const savedResponse = page.waitForResponse(res => res.url().endsWith('/api/v1/settings/dns') && res.request().method() === 'PUT')
  await page.getByTestId('dns-save').click()
  const saved = await savedResponse
  expect(saved.status()).toBe(200)
  const baseline = (await saved.json()).data
  expect(baseline.config['fake-ip-filter']).toContain('acceptance.example.invalid')
  await expect(page.getByTestId('dns-clean-badge')).toBeVisible()
  await page.reload()
  await expect(page.getByTestId('dns-workspace-status')).toBeVisible()
  await expect(page.getByText('acceptance.example.invalid', { exact: true })).toBeVisible()
  await page.getByTestId('dns-raw-tab').click()
  await page.getByTestId('dns-raw-editor').fill('dns: [unterminated')
  await page.getByTestId('dns-save').click()
  await expect(page.getByTestId('dns-error')).toBeVisible()
  await expect(page.getByTestId('dns-dirty-badge')).toBeVisible()
  const readback = await page.request.get(`${instance.origin}/api/v1/settings/dns`)
  expect(readback.status()).toBe(200)
  const actual = (await readback.json()).data
  expect(actual.revision).toBe(baseline.revision)
  expect(actual.config).toEqual(baseline.config)
}
