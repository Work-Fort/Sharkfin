// The message action bar reads as one toolbar (#sharkfin#2935): every button in it is Voidable's `sm` size, the Reply chevron is spaced like a menu button's, and the bar is drawn with Voidable's
// floating-surface tokens. A finger gets a drawer instead (message-drawer.spec.ts).
import { test, expect, type Locator, type Page } from '@playwright/test';
import { channelWith, archiveChannel, postFiles } from './image-viewer';
import { getConfig, openScopeHost, type HostOptions } from './scope-host';

const tokens = () => getConfig().docTokens[test.info().project.name]!;

const channels: string[] = [];
test.afterAll(async () => {
  for (const channel of channels.splice(0)) await archiveChannel(getConfig(), channel);
});

const TEXT = 'Look at the bar on this one';

/** The channel in the standalone page, or in a Scope host when given its options. */
async function openWithMessage(page: Page, scope?: HostOptions): Promise<Locator> {
  const { reader, poster } = tokens();
  const channel = await channelWith(getConfig(), 'actionbar', [reader, poster]);
  channels.push(channel);
  for (const body of ['An earlier message', TEXT, 'A later message']) await postFiles(getConfig(), poster, channel, body, []);
  if (scope) {
    await openScopeHost(page, { ...scope, token: reader, channel });
  } else {
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${reader}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  }
  await expect(page.locator('void-compose-input')).toBeVisible();
  return page.locator('.sf-msg', { hasText: TEXT });
}

/** What the bar draws, beside what Voidable's tokens and an `sm` button of its own come to in the same place. */
const measure = (bar: Locator) =>
  bar.evaluate((el) => {
    const surface = (node: Element) => {
      const s = getComputedStyle(node);
      return { background: s.backgroundColor, border: s.border, radius: s.borderRadius, shadow: s.boxShadow };
    };
    const probe = document.createElement('div');
    probe.style.cssText =
      'position:absolute;visibility:hidden;width:var(--void-space-1);background:var(--void-float-surface);' +
      'border:var(--void-float-border-width) solid var(--void-float-border);border-radius:var(--void-float-radius);' +
      'box-shadow:var(--void-float-shadow);box-sizing:content-box';
    const small = document.createElement('void-button');
    small.setAttribute('size', 'sm');
    small.setAttribute('variant', 'ghost');
    small.textContent = 'Reply';
    probe.append(small);
    el.parentElement!.append(probe);

    const reply = el.querySelector('void-button[aria-label="Reply options"]')!;
    const text = document.createRange();
    text.selectNodeContents([...reply.childNodes].find((n) => n.textContent?.trim() === 'Reply')!);
    const { paddingLeft } = getComputedStyle(small);
    const label = text.getBoundingClientRect();
    const chevron = reply.querySelector('.sf-msg__chevron')!.getBoundingClientRect();
    const box = reply.getBoundingClientRect();
    const out = {
      bar: surface(el),
      float: surface(probe),
      heights: [...el.querySelectorAll('void-button')].map((b) => b.getBoundingClientRect().height),
      small: small.getBoundingClientRect().height,
      space: parseFloat(getComputedStyle(probe).width),
      chevronGap: chevron.left - label.right,
      padding: parseFloat(paddingLeft),
      rowHeight: el.closest('.sf-msg')!.getBoundingClientRect().height,
      padBefore: label.left - box.left,
      padAfter: box.right - chevron.right,
      overflows: el.scrollWidth > el.clientWidth,
      barWidth: el.getBoundingClientRect().width,
      columnWidth: el.parentElement!.getBoundingClientRect().width,
    };
    probe.remove();
    return out;
  });

async function expectOneToolbar(bar: Locator): Promise<void> {
  await expect(bar).toBeVisible();
  await expect(bar).toHaveCSS('opacity', '1');
  await expect(bar.locator('void-button')).toHaveCount(3);
  const m = await measure(bar);
  if (process.env.SF_SHOTS) console.log(test.info().project.name, test.info().title, JSON.stringify(m));
  for (const [i, h] of m.heights.entries())
    expect.soft(h, `button ${i} is as tall as Voidable's sm button`).toBeCloseTo(m.small, 1);
  expect.soft(m.chevronGap, 'the chevron has a gap from "Reply"').toBeGreaterThanOrEqual(m.space - 0.5);
  expect.soft(Math.abs(m.padBefore - m.padAfter), '"Reply" and its chevron sit centred in the button').toBeLessThanOrEqual(1);
  expect.soft(m.padBefore, '"Reply" keeps the padding of a button with text').toBeGreaterThanOrEqual(m.padding - 0.5);
  expect.soft(m.bar, 'the bar is drawn with the --void-float-* tokens').toEqual(m.float);
  expect.soft(m.overflows, 'the bar does not overflow').toBe(false);
  expect.soft(m.barWidth, 'the bar fits the column kept for it').toBeLessThanOrEqual(m.columnWidth + 0.5);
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

test.describe('with a mouse', () => {
  // Wide enough for the column beside the text, which the bar has to fit.
  test.use({ viewport: { width: 1280, height: 420 }, deviceScaleFactor: 2 });

  test('the hover bar is one toolbar', async ({ page }) => {
    const msg = await openWithMessage(page);
    await msg.hover();
    await expectOneToolbar(msg.locator('.sf-msg__actions'));
    await shoot(page, 'mouse');
  });

  // Hosts bring their own Voidable; older themes style some buttons differently.
  for (const [name, scope] of [
    ['this Voidable', {}],
    ['Voidable 0.48', { scopeVoidable: true }],
    ['Voidable 0.28', { oldVoidable: true }],
  ] as const) {
    test(`the hover bar is one toolbar in a Scope with ${name}`, async ({ page }) => {
      const msg = await openWithMessage(page, scope);
      await msg.hover();
      await expectOneToolbar(msg.locator('.sf-msg__actions'));
      await shoot(page, `scope-${name.replace(/\W+/g, '-')}`);
    });
  }

  test('showing "Copied" does not squeeze the other buttons', async ({ page }) => {
    const msg = await openWithMessage(page);
    await msg.hover();
    const reply = msg.getByRole('button', { name: 'Reply options' });
    const before = (await reply.boundingBox())!.width;
    const copy = msg.getByRole('button', { name: 'Copy message text' });
    await copy.click();
    await expect(copy).toHaveText('Copied');
    expect((await reply.boundingBox())!.width).toBeCloseTo(before, 1);
  });
});

test.describe('on a wide desktop', () => {
  test.use({ viewport: { width: 1440, height: 700 }, deviceScaleFactor: 2 });

  // Halfway over the hovered row's top border and clear of its right one (#sharkfin#4993).
  test('MessageActionBarStraddlesTopBorder', async ({ page }) => {
    const { reader, poster } = tokens();
    const channel = await channelWith(getConfig(), 'straddle', [reader, poster]);
    channels.push(channel);
    const long = 'goes on for long enough to wrap onto more than one line at this width, '.repeat(6);
    for (let i = 1; i <= 24; i++) {
      const body = i === 16 ? `@doc-reader-${test.info().project.name} this one ${long}` : i % 5 === 0 ? long : 'Short.';
      // Two in a row from each, so every other message continues the one before.
      await postFiles(getConfig(), i % 4 < 2 ? poster : reader, channel, `Message number ${i}: ${body}`, []);
    }
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${reader}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
    const message = (n: number) => page.locator('.sf-msg', { hasText: `Message number ${n}:` });
    await expect(message(24)).toBeVisible();
    await expect(page.locator('.sf-messages[data-compact-actions]')).toHaveCount(0);
    const list = page.locator('.sf-messages');
    await expect.poll(() => list.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true);

    /** Hovers the message; returns the boxes of its row, its bar and the lines of its text. */
    const hover = async (n: number) => {
      const msg = message(n);
      await page.mouse.move(1, 1);
      const before = (await msg.boundingBox())!;
      // Beside the author's name, which would open a card over the next row.
      await page.mouse.move(before.x + 500, before.y + 16, { steps: 3 });
      const bar = msg.locator('.sf-msg__actions');
      await expect(bar).toHaveCSS('opacity', '1');
      const msgBox = (await msg.boundingBox())!;
      expect(msgBox, `message ${n} does not move or grow`).toEqual(before);
      const barBox = (await bar.boundingBox())!;
      const textRight = await msg.locator('.sf-msg__text').evaluate((el) => {
        const range = document.createRange();
        range.selectNodeContents(el);
        return Math.max(...[...range.getClientRects()].map((r) => r.right));
      });
      expect.soft(msgBox.x + msgBox.width - (barBox.x + barBox.width), `message ${n}: room beside the bar`).toBeGreaterThanOrEqual(6);
      expect.soft(textRight, `message ${n}: the text ends before the bar`).toBeLessThanOrEqual(barBox.x);
      expect.soft(msgBox.x + msgBox.width - textRight, `message ${n}: room beside the text`).toBeGreaterThanOrEqual(12);
      return { msgBox, barBox };
    };

    // A mention, a message of its own and one that continues it: all with room above.
    await expect(message(16)).toHaveClass(/sf-msg--mentioned/);
    await expect(message(12)).not.toHaveClass(/sf-msg--cont/);
    await expect(message(13)).toHaveClass(/sf-msg--cont/);
    for (const n of [12, 13, 16]) {
      await message(n).evaluate((el) => el.scrollIntoView({ block: 'center' }));
      const { msgBox, barBox } = await hover(n);
      expect.soft(barBox.y, `message ${n}: the bar starts above the row`).toBeLessThan(msgBox.y - 4);
      expect.soft(barBox.y + barBox.height, `message ${n}: the bar reaches into the row`).toBeGreaterThan(msgBox.y + 4);
      const off = barBox.y + barBox.height / 2 - msgBox.y;
      expect.soft(Math.abs(off), `message ${n}: the bar is halfway over the border`).toBeLessThanOrEqual(1);
    }
    await shoot(page, 'straddle-middle');

    // No room above: the bar moves down into the message and is not cut off.
    const expectInView = async (n: number) => {
      const { msgBox, barBox } = await hover(n);
      const view = (await list.boundingBox())!;
      expect.soft(barBox.y, `message ${n}: the bar is not cut off`).toBeGreaterThanOrEqual(view.y - 0.5);
      expect.soft(barBox.y, `message ${n}: the bar is at the message's top`).toBeLessThanOrEqual(msgBox.y + 8);
    };
    for (const n of [12, 13]) {
      await message(n).evaluate((el) => {
        const scroller = el.closest('.sf-messages')!;
        scroller.scrollTop += el.getBoundingClientRect().top - scroller.getBoundingClientRect().top;
      });
      await expectInView(n);
    }
    await shoot(page, 'straddle-first-visible');
    await list.evaluate((el) => el.scrollTo(0, 0));
    await expectInView(1);
    await shoot(page, 'straddle-top');
  });
});
