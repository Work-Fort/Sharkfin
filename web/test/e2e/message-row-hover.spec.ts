// The row under the pointer stands out across a wide screen, up to its action bar at the far right, also when the
// message mentions the reader or comes from a bot.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { installColorHelpers } from './color';
import { archiveChannel, channelWith, postFiles } from './image-viewer';
import { getConfig } from './scope-host';

const THEMES = ['dark', 'light'] as const;
type Theme = (typeof THEMES)[number];

let channel: string;

test.beforeAll(async () => {
  const project = test.info().project.name;
  const { reader, poster } = getConfig().docTokens[project]!;
  channel = await channelWith(getConfig(), 'rowhover', [reader, poster]);
  const post = (body: string) => postFiles(getConfig(), poster, channel, body, []);
  const postAsBot = async (body: string) => {
    const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/channels/${channel}/messages`, {
      method: 'POST',
      headers: { Authorization: 'ApiKey-v1 bridge-key', 'Content-Type': 'application/json' },
      body: JSON.stringify({ body }),
    });
    expect(res.ok, await res.text()).toBe(true);
  };
  const pills = `@doc-poster-${project} in #${channel}`;
  await post(`Normal: the build is green, see https://example.com, ${pills}`);
  await post('Continuation: tagging now');
  await post('Continuation two: the image is up');
  await post(`Mention: @doc-reader-${project} please look at https://example.com with ${pills}`);
  await post('After the mention');
  await postAsBot('Bot: deploy finished, see https://example.com and `v1.2`, ' + pills);
  await postAsBot('Bot again: all checks passed');
  await post('Last: thanks all');
});
test.afterAll(async () => {
  if (channel) await archiveChannel(getConfig(), channel);
});

const row = (page: Page, text: string) => page.locator('.sf-msg', { hasText: text });

const ROWS = [
  { name: 'normal', text: 'Normal:', cls: null },
  { name: 'continuation', text: 'Continuation: ', cls: /sf-msg--cont/ },
  { name: 'mentioned', text: 'Mention:', cls: /sf-msg--mentioned/ },
  { name: 'bot', text: 'Bot: ', cls: /sf-msg--bot/ },
];

async function open(page: Page, theme: Theme): Promise<void> {
  await page.setViewportSize({ width: 1600, height: 900 });
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${getConfig().docTokens[test.info().project.name]!.reader}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await page.evaluate((t) => {
    document.documentElement.dataset.theme = t;
    document.documentElement.dataset.voidTheme = 'aurora';
  }, theme);
  await expect(row(page, 'Last:')).toBeVisible();
  await installColorHelpers(page);
  await settle(page);
}

/** Waits out the transitions, so computed colors are final. */
const settle = (page: Page) => page.waitForTimeout(400);

const hover = async (page: Page, msg: Locator) => {
  await msg.locator('.sf-msg__text').hover({ position: { x: 20, y: 8 } });
  await settle(page);
};

/** How the row is drawn: its fill, its left bar and its boundary, as painted over the page. */
const look = (msg: Locator) =>
  msg.evaluate((el) => {
    const { rgba, over, parentOf, bgOf, ratio, hex } = window.__color;
    const page = bgOf(parentOf(el));
    const fill = bgOf(el);
    const inset = (shadow: RegExp) => {
      const color = getComputedStyle(el).boxShadow.split(/,(?![^(]*\))/).map((s) => s.trim()).find((s) => shadow.test(s));
      const css = color && /^(\w+\([^)]*\)|#\w+|\w+)/.exec(color)![0];
      return css ? rgba(css) : ([0, 0, 0, 0] as [number, number, number, number]);
    };
    const bar = inset(/ 3px 0px 0px 0px inset$/);
    const edge = inset(/ 0px 0px 0px 1px inset$/);
    const { x, y, width, height } = el.getBoundingClientRect();
    const text = el.querySelector('.sf-msg__text')!.getBoundingClientRect();
    return {
      fill: hex(fill),
      fillRatio: ratio(fill, page),
      bar: bar[3] === 0 ? null : hex(bar),
      edgeRatio: edge[3] === 0 ? 1 : ratio(over(edge, fill), page),
      box: [x, y, width, height, text.x, text.y, text.width, text.height],
    };
  });

/** Contrast between two fills given as hex. */
const between = (page: Page, a: string, b: string) =>
  page.evaluate(([x, y]) => window.__color.ratio(window.__color.rgba(x!), window.__color.rgba(y!)), [a, b]);

const expectHighlighted = async (page: Page, rest: Awaited<ReturnType<typeof look>>, now: Awaited<ReturnType<typeof look>>) => {
  expect(await between(page, rest.fill, now.fill), 'fill against the same row at rest').toBeGreaterThan(1.2);
  expect(now.edgeRatio, 'boundary against the page').toBeGreaterThan(1.7);
  expect(now.bar, 'left bar').toBe(rest.bar);
};

/** The texts on the row that miss WCAG AA (4.5:1), leaving out the action bar, which has a surface of its own. */
const textFailures = (msg: Locator) =>
  msg.evaluate((el) => {
    const { rgba, over, parentOf, bgOf, ratio } = window.__color;
    const failures: string[] = [];
    const seen: string[] = [];
    const walk = (node: Element | ShadowRoot) => {
      for (const child of node.childNodes) {
        if (child instanceof Element) {
          if (child.matches('.sf-msg__actions-col, void-hover-card-content, void-tooltip-content, style, .void-avatar, void-avatar')) continue;
          if (child.shadowRoot) walk(child.shadowRoot);
          walk(child);
        } else if (child.nodeType === Node.TEXT_NODE && child.textContent!.trim()) {
          const holder = child.parentElement ?? (node as ShadowRoot).host;
          if (!holder.checkVisibility({ visibilityProperty: true, opacityProperty: true })) continue;
          const ink = rgba(getComputedStyle(holder).color);
          for (let n: Element | null = holder; n; n = parentOf(n)) ink[3] *= Number(getComputedStyle(n).opacity);
          const bg = bgOf(holder);
          const got = ratio(over(ink, bg), bg);
          const text = child.textContent!.trim().slice(0, 30);
          seen.push(text);
          if (got < 4.5) failures.push(`"${text}" ${got.toFixed(2)}`);
        }
      }
    };
    walk(el);
    return { seen, failures };
  });

for (const theme of THEMES) {
  for (const { name, text, cls } of ROWS) {
    test(`a hovered ${name} message stands out in the ${theme} theme`, async ({ page }) => {
      await open(page, theme);
      const msg = row(page, text);
      if (cls) await expect(msg).toHaveClass(cls);
      const rest = await look(msg);
      expect(rest.edgeRatio).toBe(1);
      if (name === 'mentioned' || name === 'bot') expect(rest.bar).not.toBeNull();

      await hover(page, msg);
      const hovered = await look(msg);
      await expectHighlighted(page, rest, hovered);
      expect(hovered.box, 'nothing moves').toEqual(rest.box);
      await expect(msg.locator('.sf-msg__actions')).toHaveCSS('opacity', '1');

      const { seen, failures } = await textFailures(msg);
      expect(seen.length).toBeGreaterThan(1);
      expect(failures).toEqual([]);

      const dir = process.env.SF_SHOTS;
      if (dir) await page.screenshot({ path: `${dir}/row-hover-${name}-${theme}-${test.info().project.name}.png` });

      await page.mouse.move(1, 1);
      await settle(page);
      expect(await look(msg)).toEqual(rest);
    });
  }
}

const PILL_ROWS = [
  { name: 'normal', text: 'Normal:', state: null },
  { name: 'mentioned', text: 'Mention:', state: null },
  { name: 'bot', text: 'Bot: ', state: null },
  { name: 'jumped-to', text: 'Normal:', state: 'sf-msg--highlighted' },
  { name: 'info-active', text: 'Normal:', state: 'sf-msg--info-active' },
];
for (const theme of THEMES) {
  test(`pills stay readable on every kind of hovered message in the ${theme} theme`, async ({ page }) => {
    await open(page, theme);
    for (const { name, text, state } of PILL_ROWS) {
      const msg = row(page, text);
      // Entity pills need a Scope host, and the two states are brief or need a panel: only their styles matter here.
      await msg.evaluate((el, cls) => {
        if (cls) el.classList.add(cls);
        for (const tone of ['info', 'success', 'warning', 'danger']) {
          const pill = document.createElement('a');
          pill.className = `test-pill sf-entity-pill sf-entity-pill--${tone}`;
          pill.textContent = tone;
          el.querySelector('.sf-msg__text')!.append(pill);
        }
      }, state);
      await hover(page, msg);
      const pills = await msg.locator('.sf-msg__text :is(.sf-mention, .sf-channel-ref, .sf-entity-pill)').evaluateAll((els) =>
        els.map((el) => {
          const { rgba, bgOf, ratio } = window.__color;
          return { cls: el.className, ratio: ratio(rgba(getComputedStyle(el).color), bgOf(el)) };
        }),
      );
      // The mention, the channel and the four tones; the mentioned row also names its reader.
      expect(pills).toHaveLength(name === 'mentioned' ? 7 : 6);
      // The reader's own name is a solid pill, which the row does not show through.
      const low = pills.filter((p) => !p.cls.includes('sf-mention--self') && p.ratio < 4.5);
      expect(low, name).toEqual([]);
      await msg.evaluate((el, cls) => {
        if (cls) el.classList.remove(cls);
        el.querySelectorAll('.test-pill').forEach((pill) => pill.remove());
      }, state);
    }
  });
}

test('the highlight follows the pointer without a lag', async ({ page }) => {
  await open(page, 'dark');
  const seconds = await row(page, 'Continuation: ').evaluate((el) =>
    getComputedStyle(el).transitionDuration.split(',').map((s) => parseFloat(s)),
  );
  expect(Math.max(...seconds)).toBeLessThanOrEqual(0.1);
});

test('a message with its reply menu or reaction picker open stays the only highlighted one', async ({ page }) => {
  await open(page, 'dark');
  const msg = row(page, 'Continuation: ');
  const other = row(page, 'After the mention');
  const rest = await look(msg);
  const otherRest = await look(other);
  for (const trigger of ['.sf-msg__reply-popover', '.sf-msg__react-popover']) {
    await hover(page, msg);
    await msg.locator(`.sf-msg__actions ${trigger} void-button`).first().click();
    await expect(msg).toHaveClass(/sf-msg--picker-open/);
    await page.mouse.move(1, 1);
    await settle(page);
    await expectHighlighted(page, rest, await look(msg));

    const box = (await other.boundingBox())!;
    await page.mouse.move(box.x + 60, box.y + box.height / 2, { steps: 3 });
    await settle(page);
    await expectHighlighted(page, rest, await look(msg));
    expect(await look(other), 'the row under the pointer has no action bar').toEqual(otherRest);

    await page.keyboard.press('Escape');
    await expect(msg).not.toHaveClass(/sf-msg--picker-open/);
  }
});

test('keyboard focus highlights the row whose action bar it shows', async ({ page }) => {
  await open(page, 'dark');
  const msg = row(page, 'Continuation: ');
  const rest = await look(msg);
  await hover(page, msg);
  await msg.getByRole('button', { name: 'Copy message text' }).click();
  await page.mouse.move(1, 1);
  await page.keyboard.press('Tab');
  await expect(msg.getByRole('button', { name: 'Reply options' })).toBeFocused();
  await settle(page);
  await expectHighlighted(page, rest, await look(msg));
});

test('a finger leaves no highlight behind', async ({ page }) => {
  await open(page, 'dark');
  const msg = row(page, 'Continuation: ');
  const rest = await look(msg);
  await hover(page, msg);
  await expectHighlighted(page, rest, await look(msg));
  // The pointer stays where it is, as it does after a tap.
  await msg.dispatchEvent('pointerdown', { pointerType: 'touch', bubbles: true });
  await expect(page.locator('.sf-messages[data-touch]')).toBeVisible();
  await settle(page);
  expect(await msg.evaluate((el) => el.matches(':hover'))).toBe(true);
  expect(await look(msg)).toEqual(rest);
});
