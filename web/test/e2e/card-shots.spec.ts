// Screenshots of a question card and a checklist card, dark and light, desktop and phone, saved when
// AGENT_CARD_SHOTS_DIR is set (to compare before and after a Voidable upgrade).
import { test, expect, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { getConfig } from './scope-host';
import { request } from './files';

const SHOTS = process.env.AGENT_CARD_SHOTS_DIR;
const tokens = () => getConfig().askTokens[test.info().project.name]!;
const user = () => `answerer-${test.info().project.name}`;

test.skip(!SHOTS, 'screenshots only when AGENT_CARD_SHOTS_DIR is set');

const VIEWPORTS = { desktop: { width: 1280, height: 800 }, phone: { width: 390, height: 780 } };

async function shots(page: Page, name: string): Promise<void> {
  mkdirSync(SHOTS!, { recursive: true });
  for (const [vp, size] of Object.entries(VIEWPORTS)) {
    await page.setViewportSize(size);
    for (const theme of ['dark', 'light']) {
      await page.evaluate((t) => {
        document.documentElement.dataset.theme = t;
        document.documentElement.dataset.voidTheme = 'aurora';
      }, theme);
      await page.mouse.move(0, 0);
      await page.waitForTimeout(400);
      await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${vp}-${theme}.png` });
    }
  }
}

test('question and checklist card screenshots', async ({ page }) => {
  const channel = `shot-${Date.now().toString(36)}`;
  await request('channel_create', { name: channel, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel }, t);
  await request('ask', {
    channel,
    question: 'Which release cadence do you want for **v0.50**? See #sharkfin#1 for the plan.',
    options: [{ label: 'Ship Voidable first' }, { label: 'Bundle A2UI with it' }, { label: 'Wait a week' }],
    for: [user()],
    other: true,
  }, tokens().asker);
  await request('ask', {
    channel,
    question: 'Release steps',
    options: [{ label: 'Tag the release' }, { label: 'Build the image' }, { label: 'Deploy' }],
    checklist: true,
    for: [user()],
    other: true,
    other_label: 'Notes',
  }, tokens().asker);
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().answerer}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
  await expect(page.locator('.sf-question--checklist')).toBeVisible();
  await shots(page, 'question-checklist');
});
