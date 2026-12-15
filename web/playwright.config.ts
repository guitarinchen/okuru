import { defineConfig, devices } from '@playwright/test';

// E2E テストは、実際のローカルスタック(Floci + `scripts/up.sh`)に対して実際の UI を操作する。
// `webServer` は scripts/dev.sh 経由で Vite 開発サーバーを起動し、/api を Floci に中継する。
export default defineConfig({
  testDir: './e2e',
  fullyParallel: false, // 1 つのスタックでロックアウトのテストを他のテストと並行させてはならない
  workers: 1,
  retries: process.env.CI ? 1 : 0,
  reporter: process.env.CI ? [['github'], ['html', { open: 'never' }]] : 'list',
  use: {
    baseURL: 'http://localhost:5173',
    locale: 'ja-JP',
    trace: 'retain-on-failure',
    video: 'retain-on-failure',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: {
    command: 'bash ../scripts/dev.sh',
    url: 'http://localhost:5173',
    reuseExistingServer: !process.env.CI,
    timeout: 120_000,
  },
});
