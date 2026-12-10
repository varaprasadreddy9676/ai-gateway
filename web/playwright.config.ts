import { defineConfig, devices } from '@playwright/test'

export default defineConfig({
  testDir: './e2e',
  fullyParallel: false,
  reporter: 'list',
  use: { baseURL: 'http://127.0.0.1:4173', trace: 'retain-on-failure', ...devices['Desktop Chrome'] },
  webServer: { command: 'npm run dev -- --port 4173', url: 'http://127.0.0.1:4173/console/', reuseExistingServer: !process.env.CI, timeout: 30_000 },
})
