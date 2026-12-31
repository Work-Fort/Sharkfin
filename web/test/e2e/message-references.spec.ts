// References: the later messages that link to one with #channel#N, from the Reply menu and, on a touch screen, from the
// drawer of a long press; paging, no references, a failure, and the jump to a message in its channel. With
// REFERENCES_SHOTS_DIR set, also screenshots, dark and light, desktop and phone.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { request } from './files';
import { getConfig } from './scope-host';

const SHOTS = process.env.REFERENCES_SHOTS_DIR;
const me = () => getConfig().superAdminToken;
const other = () => getConfig().aliceToken;

const created: string[] = [];
async function newChannel(kind: string): Promise<string> {
  const name = `refs-${kind}-${test.info().project.name}-${Date.now().toString(36)}`;
  await request('channel_create', { name, public: true }, me());
  await request('channel_join', { channel: name }, other());
  created.push(name);
  return name;
}
test.afterAll(async () => {
  for (const channel of created.splice(0)) await request('channel_archive', { channel }, me());
});
const send = (channel: string, body: string, token = other()): Promise<{ id: number; seq: number }> =>
  request('send_message', { channel, body }, token);

async function open(page: Page, channel: string): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${me()}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

const message = (page: Page, text: string) => page.locator('.sf-messages .sf-msg').filter({ hasText: text });
const dialog = (page: Page) => page.getByRole('dialog', { name: 'References' });
/** Its contents: they are slotted, so not inside the element with the role. */
const panel = (page: Page) => page.locator('void-dialog.sf-refs[open]');
const rows = (page: Page) => page.locator('.sf-refs__item');

async function openReferences(page: Page, msg: Locator): Promise<void> {
  await msg.hover();
  await msg.getByRole('toolbar', { name: 'Message actions' }).getByRole('button', { name: 'Reply options' }).click();
  await page.getByRole('menuitem', { name: 'References' }).click();
  await expect(dialog(page)).toBeVisible();
}

async function longPress(target: Locator): Promise<void> {
  await target.evaluate(async (el) => {
    const { x, y } = el.getBoundingClientRect();
    const fire = (type: string) =>
      el.dispatchEvent(
        new PointerEvent(type, {
          bubbles: true, cancelable: true, composed: true, pointerId: 7, pointerType: 'touch', isPrimary: true, clientX: x + 12, clientY: y + 8,
        }),
      );
    fire('pointerdown');
    await new Promise((r) => setTimeout(r, 800));
    fire('pointerup');
  });
}

async function shoot(page: Page, name: string): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  for (const theme of ['dark', 'light'] as const) {
    await page.emulateMedia({ colorScheme: theme });
    await page.evaluate((t) => {
      document.documentElement.dataset.theme = t;
    }, theme);
    await page.waitForTimeout(400);
    await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${theme}.png` });
  }
}

/** A message in one channel and those that link to it, there and in another. */
async function linked(): Promise<{ channel: string; elsewhere: string; last: { seq: number } }> {
  const channel = await newChannel('a');
  const elsewhere = await newChannel('b');
  const target = await send(channel, 'We ship the new sidebar on Thursday.', me());
  await send(channel, 'Nothing to do with it');
  await send(channel, `As decided in #${channel}#${target.seq}, the notes are ready.`);
  await send(elsewhere, `Only code: \`#${channel}#${target.seq}\``);
  const last = await send(elsewhere, `**Testers:** please read #${channel}/${target.seq} first.\n\n- Check the sidebar\n- Report by Wednesday`);
  return { channel, elsewhere, last };
}

test('lists the later messages that link to a message, and opens one in its channel', async ({ page }) => {
  const { channel, elsewhere, last } = await linked();
  await open(page, channel);
  await openReferences(page, message(page, 'We ship the new sidebar'));
  await expect(panel(page).getByRole('heading', { name: 'Referenced by' })).toBeVisible();
  await expect(rows(page)).toHaveCount(2);
  await expect(rows(page).nth(0)).toContainText('the notes are ready.');
  await expect(rows(page).nth(0).locator('.sf-refs__channel')).toHaveText(`#${channel}`);
  await expect(rows(page).nth(1)).toContainText('Report by Wednesday');
  await expect(rows(page).nth(1).locator('.sf-refs__channel')).toHaveText(`#${elsewhere}`);
  await expect(page.getByRole('button', { name: 'Load more' })).toHaveCount(0);
  await shoot(page, 'desktop-list');

  await rows(page).nth(1).getByRole('button', { name: 'View in channel' }).click();
  await expect(dialog(page)).toHaveCount(0);
  await expect(page.locator('.sf-main__channel-name')).toHaveText(elsewhere);
  await expect(page.locator('.sf-messages .sf-msg--highlighted')).toContainText('Report by Wednesday');
  expect(last.seq).toBe(2);

  // Escape closes the dialog and nothing else.
  await openReferences(page, message(page, 'Report by Wednesday'));
  await expect(panel(page).getByText('No later messages link here.')).toBeVisible();
  await shoot(page, 'desktop-empty');
  await page.keyboard.press('Escape');
  await expect(dialog(page)).toHaveCount(0);
  await expect(message(page, 'Report by Wednesday')).toBeVisible();
});

test('loads more, and says when it could not', async ({ page }) => {
  const channel = await newChannel('p');
  const target = await send(channel, 'The one that everyone links to', me());
  // One page is 50.
  for (let n = 1; n <= 53; n++) await send(channel, `Link ${n}: #${channel}#${target.seq}`);
  await open(page, `${channel}&seq=${target.seq}`);

  const api = '**/messages/*/references*';
  await page.route(api, (route) => route.fulfill({ status: 404, body: 'message not found' }));
  await openReferences(page, message(page, 'The one that everyone links to'));
  await expect(panel(page).getByRole('alert')).toHaveText('Could not load references.');
  await shoot(page, 'desktop-failed');
  await page.unroute(api);
  await page.keyboard.press('Escape');
  await expect(dialog(page)).toHaveCount(0);

  await openReferences(page, message(page, 'The one that everyone links to'));
  await expect(rows(page)).toHaveCount(50);
  await expect(rows(page).first()).toContainText('Link 1:');
  let release!: () => void;
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route(api, async (route) => {
    await held;
    await route.fallback();
  });
  await panel(page).getByRole('button', { name: 'Load more' }).click();
  await expect(panel(page).getByRole('button', { name: 'Loading…' })).toBeVisible();
  await shoot(page, 'desktop-more');
  release();
  await expect(rows(page)).toHaveCount(53);
  await expect(rows(page).last()).toContainText('Link 53:');
  await expect(panel(page).getByRole('button', { name: /Load/ })).toHaveCount(0);
  await page.unroute(api);
});

test.describe('on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, hasTouch: true, isMobile: true });

  test('opens from the drawer of a long press', async ({ page }) => {
    const { channel, elsewhere } = await linked();
    await open(page, channel);
    await longPress(message(page, 'We ship the new sidebar').locator('.sf-msg__text'));
    const drawer = page.locator('void-drawer.sf-msg-drawer');
    await expect(drawer).toHaveAttribute('open', '');
    await drawer.getByRole('tab', { name: 'Actions' }).click();
    await expect(drawer.getByRole('button', { name: 'References' })).toBeVisible();
    await shoot(page, 'phone-drawer');
    await drawer.getByRole('button', { name: 'References' }).click();
    await expect(dialog(page)).toBeVisible();
    await expect(rows(page)).toHaveCount(2);
    const view = rows(page).nth(1).getByRole('button', { name: 'View in channel' });
    // Once the dialog is in place: it grows a little as it opens.
    await expect.poll(async () => (await view.boundingBox())!.height).toBeGreaterThanOrEqual(43.5);
    // Nothing is wider than the screen.
    expect(await dialog(page).evaluate((el) => el.scrollWidth <= el.clientWidth && el.getBoundingClientRect().right <= innerWidth)).toBe(true);
    await shoot(page, 'phone-list');
    await view.click();
    await expect(page.locator('.sf-messages .sf-msg--highlighted')).toContainText('Report by Wednesday');
    await expect(page.locator('.sf-main__channel-name')).toHaveText(elsewhere);
  });
});
