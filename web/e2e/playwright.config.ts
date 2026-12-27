import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: './',
  testMatch: /.*auth-real-server\.spec\.ts/,
  timeout: 30_000,
  expect: { timeout: 5000 },
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  retries: 0,
  workers: 1,
  reporter: 'list',
  // The spec starts its own loopback Go servers. Do not accept BASE_URL or
  // silently point this suite at a developer, staging, or production service.
  use: {
    browserName: 'chromium',
    trace: 'on-first-retry',
  },
  projects: [
    {
      name: 'Mobile-320',
      use: { viewport: { width: 320, height: 667 }, isMobile: true, hasTouch: true },
    },
    {
      name: 'Mobile-375',
      use: { viewport: { width: 375, height: 667 }, isMobile: true, hasTouch: true },
    },
    {
      name: 'Mobile-390',
      use: { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true },
    },
    {
      name: 'Mobile-Landscape-667x375',
      use: { viewport: { width: 667, height: 375 }, isMobile: true, hasTouch: true },
    },
    {
      name: 'Tablet-768',
      use: { viewport: { width: 768, height: 1024 }, isMobile: false, hasTouch: true },
    },
    {
      name: 'Desktop-1280',
      use: { viewport: { width: 1280, height: 800 }, isMobile: false, hasTouch: false },
    },
    {
      name: 'Desktop-1440',
      use: { viewport: { width: 1440, height: 900 }, isMobile: false, hasTouch: false },
    },
  ],
})
