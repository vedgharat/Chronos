import { defineConfig } from '@playwright/test'

export default defineConfig({
  testDir: './e2e',
  workers: 1,
  timeout: 45_000,
  expect: { timeout: 9_000 },
  use: {
    baseURL: process.env.CHRONOS_BROWSER_URL ?? 'http://127.0.0.1:8080',
    viewport: { width: 1440, height: 1000 },
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
    launchOptions: {
      executablePath: process.env.CHRONOS_BROWSER_EXECUTABLE,
    },
  },
})
