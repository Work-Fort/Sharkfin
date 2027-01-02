// A toast that shows while a picture, a dialog or a drawer of Chat is open can be pressed, and the modal stays open.
// The toasts come from the page around Chat, such as Scope's.
import { test, expect, type Page } from '@playwright/test';
import { png } from './files';
import { archiveChannel, channelWith, postFiles } from './image-viewer';
import { getConfig } from './scope-host';

const tokens = () => getConfig().docTokens[test.info().project.name]!;

let channel: string;
test.beforeAll(async ({ browser }) => {
  const { reader, poster } = tokens();
  channel = await channelWith(getConfig(), 'toasts', [reader, poster]);
  const page = await browser.newPage();
  const picture = await png(page, 'picture.png', 600, 400);
  await page.close();
  await postFiles(getConfig(), poster, channel, 'A picture', [picture]);
});
test.afterAll(() => archiveChannel(getConfig(), channel));

async function open(page: Page): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().reader}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('.sf-msg void-image')).toBeVisible();
}

async function pressToastOver(page: Page): Promise<void> {
  const modal = page.locator('dialog:modal');
  await expect(modal).toBeVisible();
  await page.evaluate(() => {
    // The container first and then the toast, as Voidable's toast() does.
    const container = document.createElement('void-toast-container');
    document.body.append(container);
    container.innerHTML = `<void-toast duration="0"><void-toast-description>A new message</void-toast-description>
      <void-toast-actions><void-button size="sm">Open</void-button></void-toast-actions>
      <void-toast-close><button type="button" aria-label="Dismiss"></button></void-toast-close></void-toast>`;
    container.querySelector('void-button')!.addEventListener('click', () => void (document.body.dataset.pressed = 'yes'));
  });
  const toast = page.locator('void-toast');
  // A click fails when something else would get it, such as the modal's backdrop.
  await toast.getByRole('button', { name: 'Open', exact: true }).click({ timeout: 5000 });
  await expect(page.locator('body')).toHaveAttribute('data-pressed', 'yes');
  await toast.getByRole('button', { name: 'Dismiss' }).click({ timeout: 5000 });
  await expect(toast).toHaveCount(0);
  await expect(modal).toBeVisible();
}

test('a toast over an open picture can be pressed', async ({ page }) => {
  await open(page);
  await page.locator('.sf-msg void-image .void-image-open').click();
  await pressToastOver(page);
});

test('a toast over an open dialog can be pressed', async ({ page }) => {
  await open(page);
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await pressToastOver(page);
});

test('a toast over an open drawer can be pressed', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page);
  await page.getByRole('button', { name: 'Toggle conversations' }).click();
  await pressToastOver(page);
});
