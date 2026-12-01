import { defineConfig } from '@playwright/test'
import path from 'node:path'
import { instance } from './instance.mjs'

const mode = process.env.CSP_UI_MODE || (instance.token ? 'protected' : 'open')
const comparison = ['compare-early', 'compare-late'].includes(mode)
if (!['open', 'protected', 'evidence-probe', 'compare-early', 'compare-late'].includes(mode)) throw new Error('Invalid UI acceptance mode')
if ((mode !== 'open' && !comparison) !== Boolean(instance.token)) throw new Error('UI mode does not match prepared service authentication')

export default defineConfig({
  testDir: './',
  testMatch: comparison ? 'comparison.spec.ts' : mode === 'evidence-probe' ? 'evidence-probe.spec.ts' : ['auth-real-server.spec.ts', 'business-real-server.spec.ts'],
  grep: mode === 'open' ? /Open authentication|Business/ : mode === 'protected' ? /Protected authentication/ : undefined,
  timeout: 45_000,
  globalTimeout: 240_000,
  expect: { timeout: 7000 },
  fullyParallel: false,
  forbidOnly: true,
  retries: 0,
  workers: 1,
  outputDir: path.join(instance.privateDir, `results-${mode}`),
  reporter: [['json', { outputFile: path.join(instance.privateDir, `report-${mode}.json`) }]],
  use: {
    baseURL: instance.origin,
    browserName: 'chromium',
    channel: 'chromium', // Full Chromium's unified headless, never the default Shell.
    headless: true,
    viewport: { width: 1440, height: 900 },
    locale: 'zh-CN',
    actionTimeout: 10_000,
    navigationTimeout: 15_000,
    trace: 'retain-on-failure', // Private only; zero retries still leaves evidence.
    screenshot: 'off', // Only the masked fixture is eligible for export.
    video: 'off',
  },
})
