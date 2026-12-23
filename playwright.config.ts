import { defineConfig, devices } from '@playwright/test';

export default defineConfig({
  testDir: './web/test/e2e',
  fullyParallel: false,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 2 : 0,
  workers: 1,
  reporter: process.env.CI ? 'github' : 'html',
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
      // Scope Desktop on Linux renders remotes in WebKitGTK; cover the Scope mount, sidebar hover and starred section, files, the document viewer, narrow-window message actions, no read-aloud button, user cards, holding and releasing agents from them, image sizes, the Settings dialog and its notification preferences, sidebar tooltips, sidebar widths, long sidebar lists, sub-channel order, moved and renamed channels, channels grouped by team, making a channel public or private or default, entity pills, Back/Forward history, videos in the gallery, videos in questions, answering questions from their gallery, accidental taps on questions, checklist cards and their live sync across sessions, typing, the message box's formatting toolbar, text the app puts into the message box, its one focus border, everyday actions there, the Mark all as read button and its sync to other sessions, touch-sized message actions, the message action bar and the mobile drawer's swipe and overlay stack, Mermaid diagrams in messages, reply_to routing in the Reply menu, cards agents send with a2ui, updates of those cards, and notification clicks that jump to their message.
      name: 'webkit',
      testMatch: /(agent-hold|compose-toolbar|composer-native-edit|composer-focus-ring|message-action-bar|channel-aliases|channel-visibility|channel-default|sidebar-subchannel-order|sidebar-channel-move|history-nav|entity-pills|question|sidebar-hover|scroll-lock|scope-mfe|media-ui|user-card|sidebar-tooltip|sidebar-width|sidebar-scroll|mention-completion|team-group|team-sections|everyday|image-size|settings-dialog|notification-preferences|document-viewer|narrow-action-bar|no-tts|latest-view-in-channel|mixed-gallery|video-gallery|question-video|question-gallery|question-taps|question-checklist|slash-commands|mark-all-read|multi-device-unread|touch-targets|mobile-drawer-overlay|mermaid|reply-to|notification-click|agent-card|agent-card-actions|agent-card-updates|agent-card-errors|scope-a2ui)\.spec\.ts/,
      use: { ...devices['Desktop Safari'] },
    },
  ],
  globalSetup: './web/test/e2e/setup.ts',
});
