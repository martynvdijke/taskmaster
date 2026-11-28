import { defineConfig } from '@playwright/test';

// The suite drives a real Go binary against one throwaway SQLite database.
// Keep the port configurable so the suite can run next to a dev server.
const port = process.env.E2E_PORT || '6271';
const baseURL = process.env.E2E_BASE_URL || `http://127.0.0.1:${port}`;

export default defineConfig({
  testDir: './e2e',
  // Every test shares one SQLite database, so nothing can safely run in
  // parallel. Tests within a file are ordered; one worker keeps files ordered
  // too.
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [['list']],
  timeout: 60_000,
  expect: { timeout: 10_000 },
  use: {
    baseURL,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  projects: [
    {
      name: 'chromium',
      use: { browserName: 'chromium', viewport: { width: 1280, height: 900 } },
    },
  ],
  webServer: {
    command: 'bash e2e/start-server.sh',
    url: `${baseURL}/healthz`,
    reuseExistingServer: false,
    timeout: 180_000,
    env: { ...process.env } as Record<string, string>,
  },
});
