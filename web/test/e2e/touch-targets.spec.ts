// On a phone the reaction pills are easy to hit with a thumb (#sharkfin#2003): they and their add button are at least
// 36 px tall, nothing overlaps or overflows a 360px screen. A touch laptop used with a mouse gets the same sizes
// (#workfort-design#341). The message's actions are in message-drawer.spec.ts.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { channelWith, archiveChannel, request } from './image-viewer';
import { routeUntilClosed } from './route';
import { getConfig } from './scope-host';

const tokens = () => getConfig().docTokens[test.info().project.name]!;

const channels: string[] = [];
test.afterAll(async () => {
  for (const channel of channels.splice(0)) await archiveChannel(getConfig(), channel);
});

async function post(token: string, channel: string, body: string): Promise<number> {
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/channels/${channel}/messages`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ body }),
  });
  expect(res.ok).toBe(true);
  return (await res.json()).seq;
}

const FIRST = 'Thumb test opener';
const CONTINUED = 'Thumb test follow-up with reactions';

/** Two messages from one poster, so the second is a continuation, carrying reactions. */
async function seededChannel(): Promise<string> {
  const { reader, poster } = tokens();
  const channel = await channelWith(getConfig(), 'thumbs', [reader, poster]);
  channels.push(channel);
  await post(poster, channel, FIRST);
  const seq = await post(poster, channel, CONTINUED);
  await request(getConfig(), poster, 'reaction_add', { channel, seq, emoji: '👍' });
  await request(getConfig(), poster, 'reaction_add', { channel, seq, emoji: '🎉' });
  return channel;
}

async function openStandalone(page: Page, channel: string): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().reader}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

type Box = { x: number; y: number; width: number; height: number };

function overlaps(a: Box, b: Box): boolean {
  // Sub-pixel rounding may make neighbours share an edge.
  const e = 0.5;
  return a.x + a.width - e > b.x && b.x + b.width - e > a.x && a.y + a.height - e > b.y && b.y + b.height - e > a.y;
}

async function boxes(items: Locator): Promise<Box[]> {
  const out: Box[] = [];
  for (const item of await items.all()) out.push((await item.boundingBox())!);
  return out;
}

function expectNoOverlap(list: Box[], what: string): void {
  for (let i = 0; i < list.length; i++)
    for (let j = i + 1; j < list.length; j++)
      expect(overlaps(list[i]!, list[j]!), `${what} ${i} and ${j} do not overlap`).toBe(false);
}

function expectInsideViewport(page: Page, box: Box, what: string): void {
  const vp = page.viewportSize()!;
  expect(box.x, `${what} not clipped at the left`).toBeGreaterThanOrEqual(0);
  expect(box.y, `${what} not clipped at the top`).toBeGreaterThanOrEqual(0);
  expect(box.x + box.width, `${what} not clipped at the right`).toBeLessThanOrEqual(vp.width);
  expect(box.y + box.height, `${what} not clipped at the bottom`).toBeLessThanOrEqual(vp.height);
}

/** Screenshots for the visual review, in both colour schemes, when SF_SHOTS names a directory. */
async function shoot(page: Page, name: string): Promise<void> {
  const dir = process.env.SF_SHOTS;
  if (!dir) return;
  const project = test.info().project.name;
  for (const colorScheme of ['dark', 'light'] as const) {
    await page.emulateMedia({ colorScheme });
    await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), colorScheme);
    await page.waitForTimeout(150);
    await page.screenshot({ path: `${dir}/${name}-${project}-${colorScheme}.png` });
  }
}

const isCoarse = (page: Page) => page.evaluate(() => matchMedia('(pointer: coarse)').matches);

/** The bar's buttons. */
const barButtons = (msg: Locator) => msg.locator('.sf-msg__actions void-button');

test.describe('on a phone', () => {
  test.use({ viewport: { width: 360, height: 780 }, hasTouch: true, isMobile: true });

  test('the reaction pills and their picker are easy to hit with a thumb', async ({ page, browserName }) => {
    await openStandalone(page, await seededChannel());
    const coarse = await isCoarse(page);
    if (browserName === 'chromium') expect(coarse, 'Chromium emulates a coarse pointer').toBe(true);

    const msg = page.locator('.sf-msg', { hasText: CONTINUED });
    expect(
      await page.locator('.sf-messages').evaluate((el) => el.scrollWidth <= el.clientWidth),
      'no horizontal scrollbar',
    ).toBe(true);

    // Reaction pills and their add button.
    const pills = msg.locator('.sf-msg__reactions void-reaction');
    await expect(pills).toHaveCount(2);
    const reactionBoxes = [...(await boxes(pills)), (await msg.locator('.sf-msg__react-add').boundingBox())!];
    if (coarse) {
      for (const [i, b] of reactionBoxes.entries())
        expect(b.height, `reaction target ${i} is at least 36px tall`).toBeGreaterThanOrEqual(36);
    }
    expectNoOverlap(reactionBoxes, 'reaction targets');
    await shoot(page, 'mobile');

    // The add button opens the picker, inside the screen.
    await msg.locator('.sf-msg__react-add').tap();
    const picker = page.getByRole('group', { name: 'Quick reactions' });
    await expect(picker).toBeVisible();
    const pickerBox = (await page.locator('void-emoji-picker').boundingBox())!;
    expectInsideViewport(page, pickerBox, 'the reaction picker');
  });
});

test.describe('the message box on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true, deviceScaleFactor: 2 });

  test('its buttons are drawn 44px high (#workfort-design#946)', async ({ page }) => {
    await openStandalone(page, await seededChannel());
    const actions = page.locator('void-compose-input-actions');
    const buttons = [
      actions.locator('.sf-attach-btn:not(.sf-format-btn)'),
      actions.getByRole('button', { name: 'Toggle formatting toolbar' }),
      actions.getByRole('button', { name: 'Send message' }),
    ];
    const drawn: Box[] = [];
    for (const button of buttons) {
      await expect(button).toBeVisible();
      drawn.push((await button.boundingBox())!);
    }
    if (await isCoarse(page)) {
      for (const [i, b] of drawn.entries()) {
        expect(b.height, `button ${i} is 44px high`).toBeCloseTo(44, 0);
        expect(b.width, `button ${i} is at least 44px wide`).toBeGreaterThanOrEqual(43.5);
      }
    }
    expectNoOverlap(drawn, 'message box buttons');
    for (const b of drawn) expectInsideViewport(page, b, 'a message box button');
    await shoot(page, 'composer-phone');
  });

  test('its placeholder is only "Message", and its name is still the whole one (#workfort-design#1202)', async ({ page }) => {
    const channel = await seededChannel();
    await openStandalone(page, channel);
    const box = page.locator('void-compose-input textarea');
    await expect(box).toHaveAttribute('placeholder', 'Message');
    await expect(box).toHaveAccessibleName(`Message #${channel}`);
    await page.setViewportSize({ width: 1280, height: 844 });
    await expect(box).toHaveAttribute('placeholder', `Message #${channel}`);
    await expect(box).toHaveAccessibleName(`Message #${channel}`);
  });
});

test.describe('with a mouse on a desktop', () => {
  test.use({ viewport: { width: 1280, height: 720 }, hasTouch: false });

  test('the hover bar stays compact', async ({ page }) => {
    await openStandalone(page, await seededChannel());
    expect(await isCoarse(page)).toBe(false);
    const msg = page.locator('.sf-msg', { hasText: CONTINUED });
    await msg.hover();
    await expect(msg.locator('.sf-msg__actions')).toBeVisible();
    for (const [i, b] of (await boxes(barButtons(msg))).entries())
      expect(b.height, `bar button ${i} stays compact`).toBeLessThanOrEqual(30);
    const reactions = msg.locator('.sf-msg__reactions :is(void-reaction, .sf-msg__react-add)');
    await expect(reactions).toHaveCount(3);
    for (const [i, b] of (await boxes(reactions)).entries())
      expect(b.height, `reaction target ${i} stays compact`).toBeLessThan(36);
    await shoot(page, 'desktop');
  });

  // Playwright cannot emulate a mouse and a touch screen together, so the style sheets' any-pointer query is rewritten
  // to always match, while the mouse stays the main pointer. A rule for (pointer: coarse) would not apply here.
  test('TouchTargetsApplyOnAnyPointerCoarse', async ({ page }) => {
    const channel = await seededChannel();
    await routeUntilClosed(page, '**/*.css*', async (route) => {
      const response = await route.fetch();
      const css = await response.text();
      await route.fulfill({ response, body: css.replace(/\(\s*any-pointer\s*:\s*coarse\s*\)/g, 'all') });
    });
    await openStandalone(page, channel);
    expect(await isCoarse(page), 'the mouse is the main pointer').toBe(false);

    const reactions = page
      .locator('.sf-msg', { hasText: CONTINUED })
      .locator('.sf-msg__reactions :is(void-reaction, .sf-msg__react-add)');
    await expect(reactions).toHaveCount(3);
    const list = await boxes(reactions);
    for (const [i, b] of list.entries())
      expect(b.height, `reaction target ${i} is at least 36px tall`).toBeGreaterThanOrEqual(36);
    expectNoOverlap(list, 'reaction targets');

    // The buttons of the list of references, without opening one.
    const heights = await page.evaluate(() =>
      ['sf-refs__view', 'sf-refs__more'].map((name) => {
        const el = document.createElement('div');
        el.className = name;
        document.querySelector('.sf-messages')!.append(el);
        const height = parseFloat(getComputedStyle(el).minHeight);
        el.remove();
        return height;
      }),
    );
    for (const height of heights) expect(height, 'reference buttons are at least 44px tall').toBeGreaterThanOrEqual(44);
    await shoot(page, 'touch-laptop');
  });
});

/** Enough to wrap on a laptop too. */
const MANY = [
  ...['👍', '🎉', '❤️', '😂', '🚀', '👀', '🔥', '✅', '🙏', '💯', '😮', '🤔', '👏', '🥳', '😎', '🤖'],
  ...['🌟', '💡', '🐛', '📌', '🍕', '🎯', '🏆', '🎁', '🌈', '🌍', '🍀', '🎵', '📚', '🔔', '🧠', '🦄'],
];

/** What makes a pill look like one. */
const look = (pill: Locator) =>
  pill.evaluate((el) => {
    const s = getComputedStyle(el);
    return {
      height: el.getBoundingClientRect().height,
      border: [s.borderTopWidth, s.borderTopStyle, s.borderTopColor],
      radius: s.borderTopLeftRadius,
      background: s.backgroundColor,
      color: s.color,
      padding: [s.paddingLeft, s.paddingRight],
      outline: [s.outlineWidth, s.outlineStyle, s.outlineColor, s.outlineOffset],
    };
  });

for (const { name, use } of [
  { name: 'laptop', use: { viewport: { width: 1440, height: 900 }, hasTouch: false } },
  { name: 'phone', use: { viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true } },
]) {
  test.describe(`the add-reaction button on a ${name}`, () => {
    test.use(use);

    test('is a pill like the reactions beside it', async ({ page }) => {
      const channel = await seededChannel();
      const { poster } = tokens();
      const seq = await post(poster, channel, 'Many reactions');
      for (const emoji of MANY) await request(getConfig(), poster, 'reaction_add', { channel, seq, emoji });
      await openStandalone(page, channel);
      const coarse = await page.evaluate(() => matchMedia('(any-pointer: coarse)').matches);

      const msg = page.locator('.sf-msg', { hasText: 'Many reactions' });
      const pills = msg.locator('.sf-msg__reactions void-reaction');
      const add = msg.locator('.sf-msg__react-add');
      await expect(pills).toHaveCount(MANY.length);
      await expect(add).toHaveAccessibleName('Add reaction');
      await expect(add).toHaveText('');
      const icon = (await add.locator('svg').boundingBox())!;
      expect([icon.width, icon.height]).toEqual([20, 20]);
      await shoot(page, `add-reaction-${name}`);

      for (const theme of ['dark', 'light'] as const) {
        await page.emulateMedia({ colorScheme: theme, reducedMotion: 'reduce' });
        await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme);
        // Colours fade for a moment after each change.
        await expect.poll(async () => await look(add), `${theme}, at rest`).toEqual(await look(pills.last()));
        if (name === 'laptop') {
          await pills.last().hover();
          await page.waitForTimeout(300);
          const hovered = await look(pills.last());
          await add.hover();
          await expect.poll(() => look(add), `${theme}, hovered`).toEqual(hovered);
          await page.mouse.move(0, 0);
        }
        await page.keyboard.press('Shift');
        await pills.last().focus();
        await page.waitForTimeout(300);
        const focused = await look(pills.last());
        expect(focused.outline[1], 'the focus ring shows').toBe('solid');
        await add.focus();
        await expect.poll(() => look(add), `${theme}, focused`).toEqual(focused);
        await add.blur();
      }

      // In line with the pills of its row, also after they wrap.
      const list = await boxes(pills);
      const own = (await add.boundingBox())!;
      if (coarse) expect(own.height, 'easy to hit with a thumb').toBeGreaterThanOrEqual(36);
      expect(new Set(list.map((b) => Math.round(b.y))).size, 'the pills wrap').toBeGreaterThan(1);
      const last = list.at(-1)!;
      if (own.x > last.x) expect(own.y, 'level with its row').toBeCloseTo(last.y, 0);
      else expect(own.x, 'at the start of a new row').toBeCloseTo(list[0]!.x, 0);
      expectNoOverlap([...list, own], 'reaction targets');

      await add.click();
      await expect(page.getByRole('group', { name: 'Quick reactions' })).toBeVisible();
    });
  });
}
