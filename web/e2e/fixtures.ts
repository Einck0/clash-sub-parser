import fs from 'node:fs'
import path from 'node:path'
import { test as base, expect, type Page } from '@playwright/test'
import { instance } from './instance.mjs'

export async function maskedScreenshot(page: Page, output?: string, clip?: { x: number; y: number; width: number; height: number }) {
  const secrets = [instance.token, process.env.CSP_EVIDENCE_CANARY].filter((secret): secret is string => Boolean(secret))
  return page.screenshot({
    path: output, clip, fullPage: false, animations: 'disabled', caret: 'hide', timeout: 5000,
    mask: [page.locator('input, textarea, [contenteditable], pre, code'),
      ...secrets.map(secret => page.getByText(secret, { exact: false }))],
    maskColor: '#777777',
  })
}

export const test = base.extend<{}, { browserIdentity: void }>({
  browserIdentity: [async ({ browser }, use) => {
    const cdp = await browser.newBrowserCDPSession()
    const version = await cdp.send('Browser.getVersion')
    const command = await cdp.send('Browser.getBrowserCommandLine')
    const executable = command.arguments[0]
    expect(executable).not.toMatch(/headless[_-]shell/)
    expect(command.arguments.some(arg => arg === '--headless' || arg === '--headless=new')).toBe(true)
    fs.writeFileSync(path.join(instance.privateDir, `browser-${process.env.CSP_UI_MODE}.json`), JSON.stringify({
      executable, version: version.product, channel: 'chromium', unifiedHeadless: true,
    }), { mode: 0o600 })
    await cdp.detach()
    await use()
  }, { scope: 'worker', auto: true }],
})

test.afterEach(async ({ page }, testInfo) => {
  if (!page.isClosed()) {
    const screenshot = testInfo.outputPath('masked.png')
    await maskedScreenshot(page, screenshot)
    await testInfo.attach('redacted-screenshot', { path: screenshot, contentType: 'image/png' })
  }
})
export { expect }
