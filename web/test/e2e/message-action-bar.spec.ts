// The message action bar reads as one toolbar (#sharkfin#2935): every button in it is Voidable's `sm` size, with a mouse
// and on a touch screen, the Reply chevron is spaced like a menu button's, and the bar is drawn with Voidable's
// floating-surface tokens.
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
  test.use({ viewport: { width: 1000, height: 420 }, deviceScaleFactor: 2 });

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

for (const [name, width] of [['phone', 390], ['tablet', 900]] as const) {
  test.describe(`on a ${name}`, () => {
    test.use({ viewport: { width, height: 520 }, deviceScaleFactor: 2, hasTouch: true, isMobile: true });

    test('the tapped bar is the same toolbar', async ({ page, browserName }) => {
      const msg = await openWithMessage(page);
      if (browserName === 'chromium')
        expect(await page.evaluate(() => matchMedia('(pointer: coarse)').matches), 'the pointer is coarse').toBe(true);
      await msg.locator('.sf-msg__text').tap();
      await expectOneToolbar(msg.locator('.sf-msg__actions'));
      await shoot(page, name);
    });
  });
}
