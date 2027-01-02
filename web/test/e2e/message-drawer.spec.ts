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
  await expect(d.getByRole('button', { name: 'Message info' })).toBeVisible();
  // The slide-in, so that taps land where they are aimed.
  await expect
    .poll(() => d.evaluate((el) => Math.round(el.shadowRoot!.querySelector('dialog')!.getBoundingClientRect().bottom - innerHeight)))
    .toBe(0);
  return d;
}

const heightOf = (d: Locator) =>
  d.evaluate((el) => el.shadowRoot!.querySelector('dialog')!.getBoundingClientRect().height);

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
    await expect(d.getByRole('tab')).toHaveCount(0);
    // Only as high as what is in it: nothing to scroll, and no empty space under the last row.
    const room = await d.evaluate((el) => {
      const body = el.querySelector('void-drawer-body')!;
      const last = [...el.querySelectorAll('.sf-msg-drawer__action')].at(-1)!;
      return { scrolls: body.scrollHeight > body.clientHeight, under: innerHeight - last.getBoundingClientRect().bottom };
    });
    expect(room.scrolls).toBe(false);
    expect(room.under).toBeLessThan(24);
    const line = d.locator('.sf-msg-drawer__line');
    await expect(line).toContainText(TEXT);
    expect(await line.evaluate((el) => el.scrollWidth > el.clientWidth && el.clientHeight < 30), 'one line, cut off').toBe(true);
  });

  test('a quick reaction from it lands on the message', async ({ page }) => {
    const { msg } = await openChannel(page);
    const d = await openDrawer(page, msg);
    await d.getByRole('group', { name: 'Quick reactions' }).getByRole('button').first().tap();
    await expect(d).not.toHaveAttribute('open');
    await expect(msg.locator('.sf-msg__reactions void-reaction')).toHaveCount(1);
    await expect(msg.locator('.sf-msg__reactions void-reaction')).toHaveAttribute('pressed', '');
  });

  test('its full picker reacts too, in a view with a way back', async ({ page }) => {
    const { msg } = await openChannel(page);
    const d = await openDrawer(page, msg);
    const panelHeight = await heightOf(d);
    await d.getByRole('button', { name: 'Add reaction' }).tap();
    await expect(d.getByRole('heading', { name: 'Add a reaction' })).toBeVisible();
    await expect.poll(() => heightOf(d), 'almost the whole screen').toBeCloseTo(844 * 0.9, 0);
    await shoot(page, 'drawer-add-reaction');
    await d.getByRole('button', { name: 'Back', exact: true }).tap();
    await expect(d.getByRole('button', { name: 'Reply', exact: true })).toBeVisible();
    await expect(d.locator('void-emoji-picker')).toHaveCount(0);
    await expect.poll(() => heightOf(d)).toBeCloseTo(panelHeight, 0);
    await d.getByRole('button', { name: 'Add reaction' }).tap();
    await d.locator('.void-emoji-picker-cell').nth(3).tap();
    await expect(d).not.toHaveAttribute('open');
    await expect(msg.locator('.sf-msg__reactions void-reaction')).toHaveCount(1);
  });

  test('a quick reaction of the reader is marked, and another tap takes it back', async ({ page }) => {
    const { msg } = await openChannel(page);
    let d = await openDrawer(page, msg);
    const first = () => d.getByRole('group', { name: 'Quick reactions' }).getByRole('button').first();
    await expect(first()).toHaveAttribute('aria-pressed', 'false');
    await first().tap();
    await expect(msg.locator('.sf-msg__reactions void-reaction')).toHaveCount(1);
    await expect(d.locator('dialog')).toBeHidden();
    d = await openDrawer(page, msg);
    await expect(first()).toHaveAttribute('aria-pressed', 'true');
    const ring = await first().evaluate((el) => {
      const probe = document.createElement('i');
      probe.style.color = 'var(--void-color-accent)';
      el.parentElement!.append(probe);
      const accent = getComputedStyle(probe).color;
      probe.remove();
      return { accent, border: getComputedStyle(el).borderTopColor };
    });
    expect(ring.border).toBe(ring.accent);
    await first().tap();
    await expect(d).not.toHaveAttribute('open');
    await expect(msg.locator('.sf-msg__reactions void-reaction')).toHaveCount(0);
  });

  for (const width of [390, 360]) {
    test(`all seven round buttons fit on one row at ${width}px`, async ({ page }) => {
      await page.setViewportSize({ width, height: width === 360 ? 740 : 844 });
      const { msg } = await openChannel(page);
      await (await openDrawer(page, msg)).getByRole('group', { name: 'Quick reactions' }).getByRole('button').first().tap();
      await expect(msg.locator('.sf-msg__reactions void-reaction')).toHaveCount(1);
      await expect(drawer(page).locator('dialog')).toBeHidden();
      const d = await openDrawer(page, msg);
      const boxes = await d.locator('.sf-msg-drawer__quick > *').evaluateAll((els) =>
        els.map((el) => { const r = el.getBoundingClientRect(); return { x: r.x, y: r.y, w: r.width, h: r.height, right: r.right }; }),
      );
      expect(boxes).toHaveLength(7);
      for (const [i, b] of boxes.entries()) {
        expect(b.y, 'on one row').toBeCloseTo(boxes[0]!.y, 0);
        expect(b.h, 'round').toBeCloseTo(b.w, 0);
        if (width === 390) expect(b.w).toBeCloseTo(46, 0);
        else expect(b.w).toBeGreaterThanOrEqual(44);
        if (i) expect(b.x - boxes[i - 1]!.right, 'apart').toBeGreaterThanOrEqual(3.9);
      }
      expect(boxes[0]!.x).toBeGreaterThanOrEqual(11.9);
      expect(boxes[6]!.right).toBeLessThanOrEqual(width - 11.9);
      expect(await d.locator('void-drawer-body').evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
      await shoot(page, `drawer-panel-${width}`);
    });
  }

  test('a swipe down closes it, a short drag does not', async ({ page }) => {
    test.skip(test.info().project.name !== 'chromium', 'needs real touches');
    const { msg } = await openChannel(page);
    const d = await openDrawer(page, msg);
    const preview = d.locator('.sf-msg-drawer__preview');
    // Held at the end, so it is no flick.
    await finger(page, preview, { dy: 40, hold: 250 });
    await page.waitForTimeout(300);
    await expect(d).toHaveAttribute('open', '');
    // From the handle, just above the message.
    await finger(page, preview, { dy: 300, hold: 50, at: { x: 170, y: -12 } });
    await expect(d).not.toHaveAttribute('open');
  });

  test('a tap outside closes it', async ({ page }) => {
    const { msg } = await openChannel(page);
    const d = await openDrawer(page, msg);
    await page.touchscreen.tap(195, 60);
    await expect(d).not.toHaveAttribute('open');
  });

  test('its actions reply and copy, with thumb-sized buttons', async ({ page, context, browserName }) => {
    const { channel, msg } = await openChannel(page);
    if (browserName === 'chromium') await context.grantPermissions(['clipboard-read', 'clipboard-write']);
    let d = await openDrawer(page, msg);
    const buttons = d.locator('.sf-msg-drawer__actions void-button');
    for (const b of await buttons.all()) expect((await b.boundingBox())!.height).toBeGreaterThanOrEqual(50);
    if (browserName === 'chromium') {
      await d.getByRole('button', { name: 'Copy text' }).tap();
      await expect(d.getByRole('button', { name: 'Copied' })).toBeVisible();
      await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toContain(TEXT);
      await expect(d).not.toHaveAttribute('open');
      await expect(d.locator('dialog')).toBeHidden();
      d = await openDrawer(page, msg);
    }
    await d.getByRole('button', { name: 'Reply', exact: true }).tap();
    await expect(d).not.toHaveAttribute('open');
    await expect(page.locator('void-compose-input textarea')).toHaveValue(new RegExp(`^@\\S+ #${channel}#\\d+ $`));
    await expect(page.locator('void-compose-input textarea')).toBeFocused();
  });

  test('its info view has what Message Info has, and a way back', async ({ page }) => {
    const { channel, msg } = await openChannel(page);
    const d = await openDrawer(page, msg);
    await d.getByRole('button', { name: 'Message info' }).tap();
    await expect(d.getByRole('heading', { name: 'Message info' })).toBeVisible();
    for (const name of ['Sender', 'Sent', 'Reference', 'Reactions']) await expect(d.getByRole('region', { name })).toBeVisible();
    await expect(d.getByRole('region', { name: 'Reference' })).toContainText(`#${channel}#`);
    await page.waitForTimeout(250);
    await shoot(page, 'drawer-info');
    await d.getByRole('button', { name: 'Back', exact: true }).tap();
    await expect(d.getByRole('button', { name: 'Message info' })).toBeFocused();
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
