import { defineConfig, devices } from '@playwright/test';

// Specs that run in Chromium only. media-core can't run in WebKit (it throttles the network
// over CDP); the others have not been tried there. Remove a line to run that spec in WebKit.
const webkitIgnore = [
  '**/a11y-contrast.spec.ts',
  '**/bot-messages.spec.ts',
  '**/camera.spec.ts',
  '**/card-shots.spec.ts',
  '**/chat.spec.ts',
  '**/deeplink.spec.ts',
  '**/markdown-lists.spec.ts',
  '**/media-core.spec.ts',
  '**/timestamps.spec.ts',
  '**/unreadable-mentions.spec.ts',
];

export default defineConfig({
  testDir: './web/test/e2e',
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 2 : 0,
  workers: 1,
  // Below the time limits of the web-e2e step and job in ci.yaml, so a hung run still reports and
  // uploads its results. CI runs each project in a job of its own: normally about
  // 20 minutes for chromium and 25 to 31 for webkit.
  globalTimeout: process.env.CI ? 45 * 60_000 : undefined,
  // 'list' logs each test as it ends, which shows where a hung run stopped.
  reporter: process.env.CI ? [['list'], ['github']] : 'html',
  use: {
    trace: 'on-first-retry',
  },
  projects: [
    {
      name: 'chromium',
      use: {
        ...devices['Desktop Chrome'],
        // Set to use an installed Chromium instead of Playwright's download.
        launchOptions: {
          executablePath: process.env.PLAYWRIGHT_CHROMIUM_PATH || undefined,
          // Pages served through page.route (the Scope host in scope-mfe.spec.ts) count as
          // public, so Local Network Access would block their WebSocket to the 127.0.0.1 daemon.
          args: ['--disable-features=LocalNetworkAccessChecks'],
        },
      },
    },
    {
      // Scope Desktop on Linux renders remotes in WebKitGTK, so every spec outside
      // webkitIgnore also runs here. A new spec needs no edit to this file.
      name: 'webkit',
      testIgnore: webkitIgnore,
      use: { ...devices['Desktop Safari'] },
    },
  ],
  globalSetup: './web/test/e2e/setup.ts',
});
