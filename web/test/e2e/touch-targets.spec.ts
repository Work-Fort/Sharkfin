// On a phone the message action bar and the reaction pills are easy to hit with a thumb (#sharkfin#2003): every bar
// button takes taps over at least 44×44 px while drawn as small as with a mouse (#sharkfin#2935), reaction pills and
// their + button are at least 36 px tall, nothing overlaps or overflows a 360px screen.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { channelWith, archiveChannel, request } from './image-viewer';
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

/** The bar's buttons. On a touch screen their tap area is Voidable's ::after, larger than the box they are drawn in. */
const barButtons = (msg: Locator) => msg.locator('.sf-msg__actions void-button');

test.describe('on a phone', () => {
  test.use({ viewport: { width: 360, height: 780 }, hasTouch: true, isMobile: true });

  test('the tapped message bar, its reaction picker and the reaction pills are easy to hit with a thumb', async ({ page, browserName }) => {
    await openStandalone(page, await seededChannel());
    const coarse = await isCoarse(page);
    if (browserName === 'chromium') expect(coarse, 'Chromium emulates a coarse pointer').toBe(true);

    const msg = page.locator('.sf-msg', { hasText: CONTINUED });
    await msg.locator('.sf-msg__text').tap();
    const bar = msg.locator('.sf-msg__actions');
    await expect(bar).toBeVisible();

    // Add reaction + Copy + Reply.
    const buttons = barButtons(msg);
    await expect(buttons).toHaveCount(3);
    const list = await boxes(buttons);
    if (coarse) {
      const areas = await buttons.evaluateAll((els) =>
        els.map((el) => {
          const { width, height } = getComputedStyle(el, '::after');
          const r = el.getBoundingClientRect();
          const hit = (dy: number) => el.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2 + dy));
          return { width: parseFloat(width), height: parseFloat(height), above: hit(-21), below: hit(21) };
        }),
      );
      for (const [i, a] of areas.entries()) {
        expect(list[i]!.height, `bar button ${i} is drawn compact`).toBeLessThanOrEqual(30);
        expect(a.width, `bar button ${i} takes taps at least 44px wide`).toBeGreaterThanOrEqual(44);
        expect(a.height, `bar button ${i} takes taps at least 44px tall`).toBeGreaterThanOrEqual(44);
        expect(a.above && a.below, `bar button ${i} is hit above and below its drawn box`).toBe(true);
      }
    }
    expectNoOverlap(list, 'bar buttons');
    expectInsideViewport(page, (await bar.boundingBox())!, 'the bar');
    expect(await bar.evaluate((el) => el.scrollWidth <= el.clientWidth), 'the bar does not overflow').toBe(true);
    expect(
      await page.locator('.sf-messages').evaluate((el) => el.scrollWidth <= el.clientWidth),
      'no horizontal scrollbar',
    ).toBe(true);
    // The Reply chevron is drawn, not a font glyph that may be missing.
    const reply = msg.locator('.sf-msg__actions void-button[aria-label="Reply options"]');
    await expect(reply.locator('svg.sf-msg__chevron')).toBeVisible();
    await expect(reply).not.toContainText('▾');

    // Reaction pills and their + button.
    const pills = msg.locator('.sf-msg__reactions void-reaction');
    await expect(pills).toHaveCount(2);
    const reactionBoxes = [...(await boxes(pills)), (await msg.locator('.sf-msg__react-add').boundingBox())!];
    if (coarse) {
      for (const [i, b] of reactionBoxes.entries())
        expect(b.height, `reaction target ${i} is at least 36px tall`).toBeGreaterThanOrEqual(36);
    }
    expectNoOverlap(reactionBoxes, 'reaction targets');
    await shoot(page, 'mobile');

    // The Add reaction button opens the picker, inside the screen.
    await msg.locator('.sf-msg__actions').getByRole('button', { name: 'Add reaction' }).tap();
    const picker = page.getByRole('group', { name: 'Quick reactions' });
    await expect(picker).toBeVisible();
    const pickerBox = (await page.locator('void-emoji-picker').boundingBox())!;
    expectInsideViewport(page, pickerBox, 'the reaction picker');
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
    await shoot(page, 'desktop');
  });
});
