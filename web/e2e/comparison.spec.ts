import fs from 'node:fs'
import path from 'node:path'
import { test, expect } from './fixtures'
import { instance } from './instance.mjs'
import { runDnsScenario } from './dns-scenario'

// Real browser is already alive via the worker fixture. Only the early arm
// waits here for actual API work; late starts this browser after that same work.
// No controlled sleep, fake preparation or mocked network/page.
test('paired lifecycle DNS click save reload and negative validation', async ({ page }) => {
  await expect.poll(() => fs.existsSync(path.join(instance.privateDir, 'preparation-complete.json')), { timeout: 30_000 }).toBe(true)
  const mark = (name: string) => fs.writeFileSync(path.join(instance.privateDir, name), JSON.stringify({
    monotonic: Number(process.hrtime.bigint()) / 1e9,
    viewport: page.viewportSize(),
  }), { mode: 0o600 })
  mark('ui-started.json')
  await runDnsScenario(page)
  mark('ui-ended.json')
})
