import { defineConfig } from '@playwright/test';

// README のデモ GIF を録画する: `npm run demo`(ローカルスタックが必要。scripts/up.sh を参照)。
export default defineConfig({
  testDir: '.',
  workers: 1,
  timeout: 120_000,
  use: {
    baseURL: 'http://localhost:5173',
    locale: 'en-US',
    viewport: { width: 760, height: 800 },
    deviceScaleFactor: 1,
  },
  webServer: {
    command: 'bash ../scripts/dev.sh',
    url: 'http://localhost:5173',
    reuseExistingServer: true,
    timeout: 120_000,
  },
});
