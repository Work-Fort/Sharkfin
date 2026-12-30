// On a touch screen a message has no action bar; a long press opens a drawer from the bottom with its reactions,
// actions and info (#sharkfin#2513). A mouse keeps the bar, whatever the screen's size.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { channelWith, archiveChannel, postFiles } from './image-viewer';
import { routeUntilClosed } from './route';
import { getConfig, openScopeHost, type HostOptions } from './scope-host';

const tokens = () => getConfig().docTokens[test.info().project.name]!;

const channels: string[] = [];
test.afterAll(async () => {
  for (const channel of channels.splice(0)) await archiveChannel(getConfig(), channel);
});

const TEXT = 'Press and hold this one';
const LINK = 'https://example.com/release-notes';

/** A channel with the message, in the standalone page or in a Scope host when given its options. */
async function openChannel(page: Page, scope?: HostOptions): Promise<{ channel: string; msg: Locator }> {
  const { reader, poster } = tokens();
  const channel = await channelWith(getConfig(), 'msgdrawer', [reader, poster]);
  channels.push(channel);
  for (let i = 1; i <= 14; i++) await postFiles(getConfig(), poster, channel, `Earlier message ${i}\nwith a second line`, []);
  await postFiles(getConfig(), poster, channel, `${TEXT}, notes at ${LINK}`, []);
  await postFiles(getConfig(), poster, channel, 'A later message', []);
  if (scope) {
    await openScopeHost(page, { ...scope, token: reader, channel });
  } else {
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${reader}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  }
  await expect(page.locator('void-compose-input')).toBeVisible();
  const msg = page.locator('.sf-msg', { hasText: TEXT });
  await expect(msg).toBeInViewport();
  return { channel, msg };
}

const drawer = (page: Page) => page.locator('void-drawer.sf-msg-drawer');
const anyBar = (page: Page) => page.locator('.sf-msg__actions').filter({ visible: true });

/** The bars that can be seen; a transparent one still counts as visible to Playwright. */
const shownBars = (page: Page) =>
  anyBar(page).evaluateAll((els) => els.filter((el) => getComputedStyle(el).opacity !== '0').length);

/**
 * One finger: down at a point of `target`, moved by `dy` in steps, held, and up. Real touches in Chromium (the browser
 * scrolls, selects and opens its context menu as on a phone); elsewhere the pointer events they come with.
 */
async function finger(page: Page, target: Locator, { hold = 0, dy = 0, at = { x: 12, y: 8 } } = {}): Promise<void> {
  const box = (await target.boundingBox())!;
  const x = box.x + at.x;
  const y = box.y + at.y;
  const steps = dy ? 8 : 0;
  if (test.info().project.name === 'chromium') {
    const cdp = await page.context().newCDPSession(page);
    const touch = (type: string, points: { x: number; y: number }[]) =>
      cdp.send('Input.dispatchTouchEvent', { type: type as 'touchStart', touchPoints: points });
    await touch('touchStart', [{ x, y }]);
    for (let i = 1; i <= steps; i++) {
      await touch('touchMove', [{ x, y: y + (dy * i) / steps }]);
      await page.waitForTimeout(16);
    }
    if (hold) await page.waitForTimeout(hold);
    await touch('touchEnd', []);
    await cdp.detach();
    return;
  }
  await page.evaluate(
    async ({ x, y, dy, steps, hold }) => {
      const el = document.elementFromPoint(x, y)!;
      const fire = (type: string, cy: number) =>
        el.dispatchEvent(
          new PointerEvent(type, {
            bubbles: true, cancelable: true, composed: true, pointerId: 7, pointerType: 'touch', isPrimary: true, clientX: x, clientY: cy,
          }),
        );
      const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));
      fire('pointerdown', y);
      for (let i = 1; i <= steps; i++) {
        fire('pointermove', y + (dy * i) / steps);
        el.closest('.sf-messages')!.scrollTop -= dy / steps;
        await wait(16);
      }
      if (hold) await wait(hold);
      fire(steps ? 'pointercancel' : 'pointerup', y + dy);
    },
    { x, y, dy, steps, hold },
  );
}

const longPress = (page: Page, target: Locator, at?: { x: number; y: number }) => finger(page, target, { hold: 800, at });

async function openDrawer(page: Page, msg: Locator): Promise<Locator> {
  await longPress(page, msg.locator('.sf-msg__text'));
  const d = drawer(page);
  await expect(d).toHaveAttribute('open', '');
  await expect(d.getByRole('tab', { name: 'React' })).toBeVisible();
  // The slide-in, so that taps land where they are aimed.
  await expect
    .poll(() => d.evaluate((el) => Math.round(el.shadowRoot!.querySelector('dialog')!.getBoundingClientRect().bottom - innerHeight)))
    .toBe(0);
  return d;
}

/** Screenshots for the visual review, in both colour schemes, when SF_SHOTS names a directory. */
async function shoot(page: Page, name: string): Promise<void> {
  const dir = process.env.SF_SHOTS;
  if (!dir) return;
  for (const colorScheme of ['dark', 'light'] as const) {
    await page.emulateMedia({ colorScheme });
    await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), colorScheme);
    await page.waitForTimeout(250);
    await page.screenshot({ path: `${dir}/${name}-${test.info().project.name}-${colorScheme}.png` });
  }
}

for (const [name, viewport] of [
  ['phone', { width: 390, height: 844 }],
  ['tablet', { width: 900, height: 700 }],
] as const) {
  test.describe(`touch on a ${name}`, () => {
    test.use({ viewport, deviceScaleFactor: 2, hasTouch: true, isMobile: true });

    test('scrolling and tapping show no action bar and open nothing', async ({ page }) => {
      const { msg } = await openChannel(page);
      const list = page.locator('.sf-messages');
      const before = await list.evaluate((el) => el.scrollTop);
      // Held after the drag too: a finger resting at the end of a scroll is not a long press.
      await finger(page, msg.locator('.sf-msg__text'), { dy: 160, hold: 700 });
      expect(await list.evaluate((el) => el.scrollTop), 'the list scrolled').toBeLessThan(before);
      expect(await shownBars(page), 'bars after scrolling').toBe(0);
      await expect(drawer(page)).not.toHaveAttribute('open');

      await page.locator('.sf-msg__text').filter({ visible: true }).nth(6).tap();
      await page.waitForTimeout(300);
      expect(await shownBars(page), 'bars after a tap').toBe(0);
      await expect(drawer(page)).not.toHaveAttribute('open');
    });
  });
}

test.describe('the message drawer', () => {
  test.use({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, hasTouch: true, isMobile: true });

  test('a long press opens it at the bottom, without selecting text or the browser menu', async ({ page }) => {
    const { msg } = await openChannel(page);
    await page.evaluate(() => {
      const w = window as unknown as { nativeMenus: number };
      w.nativeMenus = 0;
      window.addEventListener('contextmenu', (e) => { if (!e.defaultPrevented) w.nativeMenus++; });
    });
    const d = await openDrawer(page, msg);
    const box = await d.evaluate((el) => {
      const r = el.shadowRoot!.querySelector('dialog')!.getBoundingClientRect();
      return { left: r.left, right: r.right, bottom: r.bottom, top: r.top };
    });
    expect(box.bottom).toBeCloseTo(844, 0);
    expect(box.left).toBeCloseTo(0, 0);
    expect(box.right).toBeCloseTo(390, 0);
    expect(box.top, 'the message list stays in sight above it').toBeGreaterThan(80);
    expect(await page.evaluate(() => getSelection()?.toString() ?? '')).toBe('');
    expect(await page.evaluate(() => (window as unknown as { nativeMenus: number }).nativeMenus)).toBe(0);
    for (const tab of ['React', 'Actions', 'Info']) await expect(d.getByRole('tab', { name: tab })).toBeVisible();
    await shoot(page, 'drawer-react');
  });

  test('a quick reaction from it lands on the message', async ({ page }) => {
    const { msg } = await openChannel(page);
    const d = await openDrawer(page, msg);
    await d.getByRole('group', { name: 'Quick reactions' }).getByRole('button').first().tap();
    await expect(d).not.toHaveAttribute('open');
    await expect(msg.locator('.sf-msg__reactions void-reaction')).toHaveCount(1);
    await expect(msg.locator('.sf-msg__reactions void-reaction')).toHaveAttribute('pressed', '');
  });

  test('its full picker reacts too', async ({ page }) => {
    const { msg } = await openChannel(page);
    const d = await openDrawer(page, msg);
    await d.locator('.void-emoji-picker-cell').nth(3).tap();
    await expect(msg.locator('.sf-msg__reactions void-reaction')).toHaveCount(1);
  });

  test('its actions reply and copy, with thumb-sized buttons', async ({ page, context, browserName }) => {
    const { channel, msg } = await openChannel(page);
    if (browserName === 'chromium') await context.grantPermissions(['clipboard-read', 'clipboard-write']);
    let d = await openDrawer(page, msg);
    await d.getByRole('tab', { name: 'Actions' }).tap();
    const buttons = d.locator('.sf-msg-drawer__actions void-button');
    await expect(buttons.first()).toBeVisible();
    for (const b of await buttons.all()) expect((await b.boundingBox())!.height).toBeGreaterThanOrEqual(44);
    await shoot(page, 'drawer-actions');
    if (browserName === 'chromium') {
      await d.getByRole('button', { name: 'Copy text' }).tap();
      await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toContain(TEXT);
      await expect(d).not.toHaveAttribute('open');
      d = await openDrawer(page, msg);
      await d.getByRole('tab', { name: 'Actions' }).tap();
    }
    await d.getByRole('button', { name: 'Reply', exact: true }).tap();
    await expect(d).not.toHaveAttribute('open');
    await expect(page.locator('void-compose-input textarea')).toHaveValue(new RegExp(`^@\\S+ #${channel}#\\d+ $`));
    await expect(page.locator('void-compose-input textarea')).toBeFocused();
  });

  test('its info tab has what Message Info has', async ({ page }) => {
    const { channel, msg } = await openChannel(page);
    const d = await openDrawer(page, msg);
    await d.getByRole('tab', { name: 'Info' }).tap();
    for (const name of ['Sender', 'Sent', 'Reference', 'Reactions']) await expect(d.getByRole('region', { name })).toBeVisible();
    await expect(d.getByRole('region', { name: 'Reference' })).toContainText(`#${channel}#`);
    await shoot(page, 'drawer-info');
  });

  test('a long press on a link opens the drawer and not the link; a tap still opens the link', async ({ page, context }) => {
    await routeUntilClosed(context, 'https://example.com/**', (r) => r.fulfill({ body: 'notes' }));
    const { msg } = await openChannel(page);
    const link = msg.locator('.sf-msg__text a');
    await longPress(page, link, { x: 20, y: 6 });
    await expect(drawer(page)).toHaveAttribute('open', '');
    await page.waitForTimeout(300);
    expect(context.pages()).toHaveLength(1);
    expect(page.url()).toContain('/ui/');
    await page.keyboard.press('Escape');
    await expect(drawer(page)).not.toHaveAttribute('open');
    const popup = context.waitForEvent('page');
    await link.tap();
    await (await popup).waitForURL(LINK);
    await expect(drawer(page)).not.toHaveAttribute('open');
  });

  test('messages arriving while it is open do not move the list', async ({ page }) => {
    const { channel, msg } = await openChannel(page);
    const d = await openDrawer(page, msg);
    const before = (await msg.boundingBox())!.y;
    await postFiles(getConfig(), tokens().poster, channel, 'Posted while the drawer is open', []);
    await expect(page.locator('.sf-msg', { hasText: 'Posted while the drawer is open' })).toBeAttached();
    await page.waitForTimeout(200);
    expect((await msg.boundingBox())!.y).toBeCloseTo(before, 0);
    await page.keyboard.press('Escape');
    await expect(d).not.toHaveAttribute('open');
    await expect(page.locator('.sf-msg', { hasText: 'Posted while the drawer is open' })).toBeInViewport();
  });

  test('a mouse on the same small touch screen gets the bar back', async ({ page }) => {
    const { msg } = await openChannel(page);
    await msg.locator('.sf-msg__text').tap();
    expect(await shownBars(page)).toBe(0);
    await page.mouse.move(5, 5);
    await msg.locator('.sf-msg__text').hover();
    await expect.poll(() => shownBars(page)).toBe(1);
    // A held mouse button is a text selection, not a long press.
    await page.mouse.down();
    await page.waitForTimeout(700);
    await page.mouse.up();
    await expect(drawer(page)).not.toHaveAttribute('open');
    await shoot(page, 'mouse-bar');
  });
});

test.describe('in a Scope host', () => {
  // Not isMobile: the host page has no viewport meta tag, so a phone would zoom it out.
  test.use({ viewport: { width: 900, height: 700 }, hasTouch: true });

  // Hosts bring their own Voidable, with its own drawer, tabs and picker.
  for (const [name, scope] of [
    ['Voidable 0.48', { scopeVoidable: true }],
    ['Voidable 0.28', { oldVoidable: true }],
  ] as const) {
    test(`it opens and reacts in a Scope with ${name}`, async ({ page }) => {
      const { msg } = await openChannel(page, scope);
      const d = await openDrawer(page, msg);
      await shoot(page, `scope-${name.replace(/\W+/g, '-')}`);
      await d.getByRole('group', { name: 'Quick reactions' }).getByRole('button').first().tap();
      await expect(d).not.toHaveAttribute('open');
      await expect(msg.locator('.sf-msg__reactions void-reaction')).toHaveCount(1);
    });
  }
});
