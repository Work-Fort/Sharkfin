// Browser-local read-aloud (TTS) was removed before GA: a message's header and its hover action bar carry
// no play button, and the action bar keeps its other actions.
import { test, expect } from '@playwright/test';
import { channelWith, archiveChannel, postFiles } from './image-viewer';
import { getConfig } from './scope-host';

const tokens = () => getConfig().docTokens[test.info().project.name]!;

const channels: string[] = [];
test.afterAll(async () => {
  for (const channel of channels.splice(0)) await archiveChannel(getConfig(), channel);
});

for (const theme of ['dark', 'light'] as const) {
  test(`a message has no read-aloud button in its header or action bar (${theme})`, async ({ page, browserName }) => {
    const { reader, poster } = tokens();
    const channel = await channelWith(getConfig(), 'notts', [reader, poster]);
    channels.push(channel);
    await postFiles(getConfig(), poster, channel, 'Hello **world**, nothing to read aloud here.', []);

    await page.setViewportSize({ width: 1100, height: 760 });
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${reader}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
    await expect(page.locator('void-compose-input')).toBeVisible();

    const msg = page.locator('.sf-msg').last();
    await expect(msg.locator('.sf-msg__header time')).toBeVisible();
    await msg.hover();
    const actions = msg.locator('.sf-msg__actions');
    await expect(actions).toBeVisible();
    await expect(actions.locator('void-button, button')).not.toHaveCount(0);

    await expect(page.locator('[class*="sf-msg__tts"]')).toHaveCount(0);
    await expect(page.getByRole('button', { name: /read message aloud|stop reading/i })).toHaveCount(0);
    await expect(page.getByRole('button', { name: /dictation/i })).toHaveCount(0);

    if (browserName === 'chromium') {
      await page.evaluate((t) => {
        document.documentElement.dataset.theme = t;
        document.documentElement.dataset.voidTheme = 'aurora';
      }, theme);
      await msg.hover();
      await page.waitForTimeout(400);
      const box = (await msg.boundingBox())!;
      const compose = (await page.locator('.sf-input').boundingBox())!;
      await page.screenshot({
        path: `/tmp/sf-no-tts-${theme}.png`,
        clip: { x: 0, y: Math.max(0, box.y - 40), width: 1100, height: compose.y + compose.height - box.y + 48 },
      });
    }
  });
}
