// CommonMark list continuation (#sharkfin#2154): indented fences, soft-break and lazy lines stay inside <li>.
import { test, expect, type Page } from '@playwright/test';
import { request } from './files';
import { getConfig } from './scope-host';

// Unique per run and browser: a retry restarts the worker and seeds again.
const run = Date.now().toString(36);
let channel = '';

const BODY = [
  'Staging reboot checklist:',
  '',
  '1. Reboot the box at the console:',
  '   ```sh',
  '   sudo reboot',
  '',
  '     # indented inside the fence',
  '   ```',
  '2. Enter the LUKS passphrase at boot.',
  '   *(Expected: `nexus.service` fails until the cert is minted.)*',
  '3. Check the kernel.',
  '',
  '   Then verify the RDMA modules.',
  '4. Reply "up" once booted;',
  'this lazy line stays in item 4.',
  '',
  'Later steps:',
  '',
  '10. Run the tests:',
  '    ```sh',
  '    mise run e2e',
  '    ```',
  '11. Done.',
].join('\n');

test.beforeAll(async ({}, info) => {
  const { adminToken } = getConfig();
  channel = `md-lists-${info.project.name}-${run}`;
  await request('channel_create', { name: channel, public: true }, adminToken);
  await request('send_message', { channel, body: BODY }, adminToken);
});

async function open(page: Page, errors: string[]) {
  const { daemonAddr, adminToken } = getConfig();
  page.on('pageerror', (err) => errors.push(err.message));
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);
}

/** Screenshots for the visual review, in both colour schemes, when SF_SHOTS names a directory. */
async function shoot(page: Page, name: string): Promise<void> {
  const dir = process.env.SF_SHOTS;
  if (!dir) return;
  const project = test.info().project.name;
  for (const colorScheme of ['dark', 'light'] as const) {
    await page.emulateMedia({ colorScheme });
    await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), colorScheme);
    await page.waitForTimeout(400);
    await page.screenshot({ path: `${dir}/${name}-${project}-${colorScheme}.png` });
  }
}

test('indented fences, soft breaks and lazy lines stay inside their list items', async ({ page }) => {
  const errors: string[] = [];
  await open(page, errors);
  const msg = page.locator('.sf-msg').filter({ hasText: 'Staging reboot checklist:' });
  await expect(msg.locator('ol').first()).toBeVisible();

  // Two lists (1-4 and 10-11), no stray top-level paragraphs or code blocks between items.
  const lists = msg.locator('ol:not(li ol)');
  await expect(lists).toHaveCount(2);
  await expect(lists.nth(0).locator(':scope > li')).toHaveCount(4);
  await expect(lists.nth(1)).toHaveAttribute('start', '10');
  await expect(lists.nth(1).locator(':scope > li')).toHaveCount(2);

  // Fenced code sits inside item 1 with only the fence's own inner indentation.
  const items = lists.nth(0).locator(':scope > li');
  await expect(items.nth(0).locator('.void-code-block code')).toHaveText('sudo reboot\n\n  # indented inside the fence');
  await expect(lists.nth(1).locator(':scope > li').nth(0).locator('.void-code-block code')).toHaveText('mise run e2e');

  // Item 2: soft break + em in the same paragraph, no nested <p>.
  await expect(items.nth(1).locator('br')).toHaveCount(1);
  await expect(items.nth(1).locator('em')).toContainText('Expected:');
  await expect(items.nth(1).locator('p')).toHaveCount(0);

  // Item 3: blank-line-separated continuation is a nested paragraph.
  await expect(items.nth(2).locator('p')).toHaveText('Then verify the RDMA modules.');
  // Item 4: lazy column-0 line continues the item.
  await expect(items.nth(3)).toContainText('this lazy line stays in item 4.');

  // The code card stays within the list's indent.
  const liBox = (await items.nth(0).boundingBox())!;
  const codeBox = (await items.nth(0).locator('.void-code-block').boundingBox())!;
  expect(codeBox.x).toBeGreaterThanOrEqual(liBox.x - 1);

  await msg.scrollIntoViewIfNeeded();
  await shoot(page, 'markdown-lists');
  expect(errors).toEqual([]);
});
