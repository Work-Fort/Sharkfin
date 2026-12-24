// Undo in the message box stays within the open channel: it never brings back what was typed in, or saved for,
// the channel the reader came from.
import { test, expect, type Page } from '@playwright/test';
import { getConfig, openScopeHost } from './scope-host';
import { request } from './files';

const userToken = () => getConfig().typistTokens[test.info().project.name]!;

let from = '';
let to = '';

test.beforeEach(async () => {
  const run = Date.now().toString(36);
  from = `undo-from-${run}`;
  to = `undo-to-${run}`;
  for (const name of [from, to]) {
    await request('channel_create', { name, public: true }, getConfig().adminToken);
    await request('channel_join', { channel: name }, userToken());
  }
});

test.afterEach(async () => {
  for (const channel of [from, to]) await request('channel_archive', { channel }, getConfig().adminToken);
});

const box = (page: Page) => page.locator('void-compose-input textarea');

const drafts = (page: Page) =>
  page.evaluate(() => JSON.parse(sessionStorage.getItem('sharkfin:drafts') ?? '{}') as Record<string, string>);

/** Lets everything a channel switch or an undo queued run. */
const settle = (page: Page) =>
  page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));

/** How the reader changes channel: the click takes the focus off the box first, the keys leave it there. */
const switches: Record<string, (page: Page, channel: string) => Promise<void>> = {
  'a click': (page, channel) =>
    page.locator(`void-list-item[data-channel="${channel}"]`).filter({ visible: true }).first().click(),
  // The two channels are neighbours in the sidebar.
  'Alt+arrow': (page, channel) => page.keyboard.press(channel === to ? 'Alt+ArrowDown' : 'Alt+ArrowUp'),
};

async function switchTo(page: Page, how: string, channel: string): Promise<void> {
  await switches[how](page, channel);
  await expect(box(page)).toHaveAttribute('aria-label', `Message #${channel}`);
  // The composer takes the focus itself.
  await expect(box(page)).toBeFocused();
  await settle(page);
}

const UNDO = 'ControlOrMeta+z';
const REDO = 'ControlOrMeta+Shift+z';

/** Presses undo or redo more often than there are edits, and expects `text` in the box after each press. */
async function pressLeaves(page: Page, keys: string, text: string): Promise<void> {
  for (let i = 0; i < 4; i++) {
    await page.keyboard.press(keys);
    await settle(page);
    expect(await box(page).inputValue(), `after ${keys} ${i + 1}`).toBe(text);
  }
}

const mounts: Record<string, (page: Page) => Promise<unknown>> = {
  'on its own page': async (page) => {
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${userToken()}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${from}`);
  },
  'in Scope': (page) => openScopeHost(page, { token: userToken(), channel: from }),
};

for (const [where, open] of Object.entries(mounts)) {
  for (const how of Object.keys(switches)) {
    test(`undo and redo after ${how} to another channel keep its text, ${where}`, async ({ page }) => {
      await open(page);
      await box(page).click();
      await page.keyboard.type('for the first channel');

      // Into an empty channel.
      await switchTo(page, how, to);
      await expect(box(page)).toHaveValue('');
      await pressLeaves(page, UNDO, '');
      await pressLeaves(page, REDO, '');

      // What is typed here can still be undone.
      await page.keyboard.type('second');
      await page.keyboard.press(UNDO);
      await expect(box(page)).not.toHaveValue('second');
      await pressLeaves(page, UNDO, '');
      await page.keyboard.type('second');

      // Into a channel with a saved draft.
      await switchTo(page, how, from);
      await expect(box(page)).toHaveValue('for the first channel');
      await pressLeaves(page, UNDO, 'for the first channel');
      await pressLeaves(page, REDO, 'for the first channel');

      expect(await drafts(page)).toEqual({ [from]: 'for the first channel', [to]: 'second' });
    });
  }

  // One undo only: in WebKit a further one goes on to the text typed in the dialog and takes the focus there.
  test(`after Ctrl+K to another channel its box has the focus, and undo takes back what was typed, ${where}`, async ({ page }) => {
    await open(page);
    await box(page).click();
    await page.keyboard.type('for the first channel');

    // The dialog gives the focus back as it closes, but the box it came from is gone by then.
    await page.keyboard.press('ControlOrMeta+k');
    await expect(page.getByRole('searchbox', { name: 'Jump to channel or DM' })).toBeFocused();
    await page.keyboard.type(to);
    await page.keyboard.press('Enter');
    await expect(page.locator('void-dialog[open]')).toHaveCount(0);
    await expect(box(page)).toHaveAttribute('aria-label', `Message #${to}`);
    await expect(box(page)).toBeFocused();
    await settle(page);

    await page.keyboard.type('second');
    await expect(box(page)).toHaveValue('second');
    await page.keyboard.press(UNDO);
    await settle(page);
    expect('second'.startsWith(await box(page).inputValue())).toBe(true);
    await expect(box(page)).not.toHaveValue('second');
    await expect(box(page)).toBeFocused();
  });
}
