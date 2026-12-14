import { defineConfig } from '@playwright/test';

// Records the landing page's hero video from the real dashboard against the
// demo lab (server/internal/e2e/demolab_lab_test.go). Run it with
// `npm run web:record-hero`, not as part of the test suite.
const lab = process.env.LYK_DEMO_LAB_ADDR || '127.0.0.1:18090';
const rendererPort = process.env.LYK_DEMO_RENDERER_PORT || '1441';
export const DEMO_LAB = `http://${lab}`;

export default defineConfig({
  testDir: './tests/demo',
  testMatch: '*.record.ts',
  workers: 1,
  retries: 0,
  timeout: 180_000,
  expect: { timeout: 15_000 },
  reporter: 'list',
  outputDir: 'test-results/demo',
  use: {
    baseURL: `http://127.0.0.1:${rendererPort}`,
    browserName: 'chromium',
    // Full Chromium in new headless mode: its screencast keeps the 2x device scale.
    channel: 'chromium',
    viewport: { width: 1440, height: 900 },
    colorScheme: 'light',
  },
  webServer: [
    {
      command:
        'mkdir -p ../../../test-results/demo && go test -p 1 -c -o ../../../test-results/demo/e2e.test . && exec ../../../test-results/demo/e2e.test -test.run "^TestDemoLab$" -test.timeout 0 -test.v',
      cwd: 'server/internal/e2e',
      env: { LYK_DEMO_LAB: lab, GOMAXPROCS: '2', GOFLAGS: '-p=1' },
      url: `http://${lab}/health`,
      timeout: 300_000,
      reuseExistingServer: false,
      gracefulShutdown: { signal: 'SIGTERM', timeout: 30_000 },
    },
    {
      command: `npx vite --config apps/dashboard/vite.config.ts --host 127.0.0.1 --port ${rendererPort} --strictPort`,
      env: { LYK_API_URL: `http://${lab}` },
      url: `http://127.0.0.1:${rendererPort}`,
      timeout: 60_000,
      reuseExistingServer: false,
      gracefulShutdown: { signal: 'SIGTERM', timeout: 5_000 },
    },
  ],
});
