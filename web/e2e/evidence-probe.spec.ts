import fs from 'node:fs'
import path from 'node:path'
import { test, expect, maskedScreenshot } from './fixtures'
import { instance } from './instance.mjs'

// A separate invocation MUST exit nonzero. Never test.fail()/continue-on-error:
// the owner verifies precisely one failed assertion, a retained trace, a masked
// PNG and successful pixel-level canary masking before allowing the real gate.
test('controlled assertion failure exports a masked screenshot, never credentials', async ({ page }) => {
  const canary = process.env.CSP_EVIDENCE_CANARY
  expect(canary).toBeTruthy()
  await page.goto(instance.origin)
  const input = page.getByTestId('auth-gate-token-input')
  await expect(input).toBeVisible()
  await page.getByTestId('auth-gate-toggle-visibility').click()
  await expect(input).toHaveAttribute('type', 'text')
  await input.fill(canary!)
  await input.blur()
  // Compare only the credential rectangle so unrelated live health indicators
  // cannot create a false masking failure. Export still uses the full viewport.
  const clip = await input.boundingBox()
  expect(clip).not.toBeNull()
  const before = await maskedScreenshot(page, undefined, clip!)
  await input.fill('a-different-value-to-detect-missing-mask')
  await input.blur()
  const after = await maskedScreenshot(page, undefined, clip!)
  expect(before.equals(after), 'Masked field pixels must not depend on credential text').toBe(true)
  await input.fill(canary!)
  await input.blur()
  fs.writeFileSync(path.join(instance.privateDir, 'mask-canary.json'), JSON.stringify({ equalPixels: true }), { mode: 0o600 })
  // Include the synthetic canary in the raw failure; export must drop error text.
  expect('deliberate-failure', canary).toBe('intentional-evidence-probe')
})
