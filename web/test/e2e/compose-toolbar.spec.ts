// The formatting toolbar of the message box (Aa): Markdown buttons and shortcuts that keep undo, the emoji
// picker, keyboard moves inside the bar, no built-in dictation and a narrow window, on its own page and in Scope.
import { test, expect, type Page } from '@playwright/test';
import WebSocket from 'ws';
import { getConfig, openScopeHost } from './scope-host';

const userToken = () => getConfig().typistTokens[test.info().project.name]!;

async function request(type: string, d: object, token = userToken()): Promise<any> {
  const ws = new WebSocket(`ws://${getConfig().daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
  try {
    return await new Promise((resolve, reject) => {
      ws.once('error', reject);
      ws.once('open', () => ws.send(JSON.stringify({ type, d, ref: '1' })));
      ws.on('message', (raw) => {
        const msg = JSON.parse(String(raw));
        if (msg.ref !== '1') return;
        if (msg.ok) resolve(msg.d);
        else reject(new Error(`${type}: ${JSON.stringify(msg.d)}`));
      });
    });
  } finally {
    ws.close();
  }
}

let channel = '';
/** Messages that lie behind the open emoji picker. */
const SEEDED = [
  'The release build finished, and the images are on the registry now.',
  'Thanks! I will read the changelog and check the upgrade steps before lunch.',
  'Two people asked about the new search. Should we add a short note about it to the docs?',
  'Yes, a paragraph with one example is enough. I can write it this afternoon.',
  'The tests pass on both browsers, so nothing else is holding this back.',
  'Good. Then we ship it today and look at the feedback tomorrow morning.',
  'One more thing: the settings page still shows the old description of the notification levels, so I will correct that text too.',
  'Thank you. Please also check that the examples in the docs match the names on that page, because people copy them as they are.',
  'I compared them all just now, and two were out of date. Both are corrected, and the preview of the docs shows the new names.',
  'Great, that was the last open point on my list. I will start the rollout after the meeting and keep an eye on the error rate.',
  'I will post the summary here when the rollout is done, with the numbers from the first hour and anything that looked unusual.',
];

test.beforeAll(async () => {
  channel = `format-${Date.now().toString(36)}`;
  await request('channel_create', { name: channel, public: true }, getConfig().adminToken);
  await request('channel_join', { channel });
  for (const body of SEEDED) await request('send_message', { channel, body });
});

test.afterAll(async () => {
  await request('channel_archive', { channel }, getConfig().adminToken);
});

const box = (page: Page) => page.locator('void-compose-input textarea');
const aa = (page: Page) => page.getByRole('button', { name: 'Toggle formatting toolbar' });
const bar = (page: Page) => page.getByRole('toolbar', { name: 'Formatting' });
const band = (page: Page) => page.locator('void-compose-input-toolbar');
const tool = (page: Page, name: string) => bar(page).getByRole('button', { name, exact: true });
const picker = (page: Page) => page.locator('void-emoji-picker');

/** The text of the box with [ ] around the selection, or | for the caret. */
async function boxState(page: Page) {
  return box(page).evaluate((el) => {
    const { value, selectionStart: s, selectionEnd: e } = el as HTMLTextAreaElement;
    return s === e ? `${value.slice(0, s)}|${value.slice(s)}` : `${value.slice(0, s)}[${value.slice(s, e)}]${value.slice(e)}`;
  });
}

async function expectBox(page: Page, text: string) {
  await expect(box(page)).toBeFocused();
  await expect.poll(() => boxState(page)).toBe(text);
}

async function selectRange(page: Page, start: number, end: number) {
  await box(page).evaluate((el, [s, e]) => (el as HTMLTextAreaElement).setSelectionRange(s!, e!), [start, end]);
}

const mounts: Record<string, (page: Page) => Promise<unknown>> = {
  'on its own page': async (page) => {
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${userToken()}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  },
  'in Scope': (page) => openScopeHost(page, { token: userToken(), channel }),
};

for (const [where, open] of Object.entries(mounts)) {
  test.describe(`formatting toolbar ${where}`, () => {
    test.beforeEach(async ({ page }) => {
      await open(page);
      await expect(box(page)).toBeVisible();
      await box(page).click();
    });

    test('Aa sits between the paperclip and Send, and opens one band inside the border', async ({ page }) => {
      await expect(aa(page)).toHaveAttribute('aria-expanded', 'false');
      await expect(band(page)).toBeHidden();
      const x = async (name: string) => (await page.getByRole('button', { name }).boundingBox())!.x;
      expect(await x('Attach files')).toBeLessThan(await x('Toggle formatting toolbar'));
      expect(await x('Toggle formatting toolbar')).toBeLessThan(await x('Send message'));

      await aa(page).click();
      await expect(aa(page)).toHaveAttribute('aria-expanded', 'true');
      await expect(aa(page)).toHaveAttribute('aria-pressed', 'true');
      await expect(bar(page)).toBeVisible();
      // The text keeps focus through the click.
      await expect(box(page)).toBeFocused();
      const compose = (await page.locator('void-compose-input').boundingBox())!;
      const bandBox = (await band(page).boundingBox())!;
      const boxRect = (await box(page).boundingBox())!;
      expect(bandBox.y).toBeGreaterThanOrEqual(compose.y);
      expect(bandBox.y + bandBox.height).toBeLessThanOrEqual(boxRect.y + 1);
      expect(bandBox.x - compose.x).toBeLessThan(4);
      expect(compose.x + compose.width - (bandBox.x + bandBox.width)).toBeLessThan(4);

      await aa(page).click();
      await expect(band(page)).toBeHidden();
    });

    test('buttons format the selection and Ctrl/Cmd+Z takes each back', async ({ page }) => {
      await page.keyboard.type('say hello now');
      await aa(page).click();
      await selectRange(page, 4, 9);
      await tool(page, 'Bold').click();
      await expectBox(page, 'say **[hello]** now');
      await tool(page, 'Italic').click();
      await expectBox(page, 'say ***[hello]*** now');
      await tool(page, 'Italic').click();
      await expectBox(page, 'say **[hello]** now');
      await tool(page, 'Strikethrough').click();
      await expectBox(page, 'say **~~[hello]~~** now');
      await tool(page, 'Link').click();
      await expectBox(page, 'say **~~[hello]([url])~~** now');
      await page.keyboard.press('ControlOrMeta+z');
      await expect.poll(() => box(page).inputValue()).toBe('say **~~hello~~** now');
      await page.keyboard.press('ControlOrMeta+z');
      await expect.poll(() => box(page).inputValue()).toBe('say **hello** now');

      await page.keyboard.press('ControlOrMeta+a');
      await page.keyboard.type('one');
      await page.keyboard.press('Shift+Enter');
      await page.keyboard.type('two');
      await tool(page, 'Bulleted list').click();
      await expectBox(page, 'one\n- two|');
      await page.keyboard.press('ControlOrMeta+a');
      await tool(page, 'Bulleted list').click();
      await expectBox(page, '[- one\n- two]');
      await tool(page, 'Code').click();
      await expectBox(page, '```\n[- one\n- two]\n```');
      await page.keyboard.press('ControlOrMeta+z');
      await expect.poll(() => box(page).inputValue()).toBe('- one\n- two');
    });

    test('shortcuts format the selection, and Ctrl/Cmd+K still opens the quick switcher', async ({ page }) => {
      await page.keyboard.type('hi there');
      await selectRange(page, 3, 8);
      await page.keyboard.press('ControlOrMeta+b');
      await expectBox(page, 'hi **[there]**');
      await page.keyboard.press('ControlOrMeta+i');
      await expectBox(page, 'hi ***[there]***');
      await page.keyboard.press('ControlOrMeta+Shift+x');
      await expectBox(page, 'hi ***~~[there]~~***');
      await page.keyboard.press('ControlOrMeta+z');
      await page.keyboard.press('ControlOrMeta+z');
      await page.keyboard.press('ControlOrMeta+z');
      await expect.poll(() => box(page).inputValue()).toBe('hi there');
      await selectRange(page, 3, 8);
      await page.keyboard.press('ControlOrMeta+Shift+u');
      await expectBox(page, 'hi [there]([url])');

      await page.keyboard.press('ControlOrMeta+k');
      await expect(page.getByRole('searchbox', { name: 'Jump to channel or DM' })).toBeFocused();
      await page.keyboard.press('Escape');
      await expect(box(page)).toHaveValue('hi [there](url)');
    });

    test('arrow keys, Home and End move inside the bar, which is one tab stop', async ({ page }) => {
      await aa(page).click();
      await tool(page, 'Bold').focus();
      await page.keyboard.press('ArrowRight');
      await expect(tool(page, 'Italic')).toBeFocused();
      await page.keyboard.press('End');
      await expect(tool(page, 'Emoji')).toBeFocused();
      await page.keyboard.press('Home');
      await expect(tool(page, 'Bold')).toBeFocused();
      await page.keyboard.press('ArrowLeft');
      await expect(tool(page, 'Emoji')).toBeFocused();
      const tabStops = await bar(page).evaluate((el) =>
        Array.from(el.querySelectorAll('void-button, button')).filter((b) => b.getAttribute('tabindex') !== '-1').length,
      );
      expect(tabStops).toBe(1);
    });

    test('the emoji picker inserts at the caret, and Escape keeps the draft', async ({ page }) => {
      await page.keyboard.type('ab');
      await page.keyboard.press('ArrowLeft');
      await aa(page).click();
      await tool(page, 'Emoji').click();
      await expect(picker(page)).toBeVisible();
      await page.keyboard.press('Escape');
      await expect(picker(page)).toBeHidden();
      await expect(box(page)).toHaveValue('ab');

      await tool(page, 'Emoji').click();
      await expect(picker(page)).toBeVisible();
      await picker(page).getByRole('searchbox').fill('tada');
      await picker(page).locator('[role="gridcell"], button').filter({ hasText: '🎉' }).first().click();
      await expect(picker(page)).toBeHidden();
      await expectBox(page, 'a🎉|b');
      await page.keyboard.press('ControlOrMeta+z');
      await expect.poll(() => box(page).inputValue()).toBe('ab');
    });

    test('closing Aa while the emoji picker is open closes the picker too', async ({ page }) => {
      await page.keyboard.type('ab');
      await aa(page).click();
      await tool(page, 'Emoji').click();
      await expect(picker(page)).toBeVisible();
      await aa(page).click();
      await expect(band(page)).toBeHidden();
      await expect(picker(page)).toHaveCount(0);
      await expect(page.locator('void-popover.sf-format-emoji')).not.toHaveAttribute('open', /.*/);
      // Opening the bar again does not bring the picker back with it.
      await aa(page).click();
      await expect(bar(page)).toBeVisible();
      await expect(picker(page)).toHaveCount(0);
      await expect(box(page)).toHaveValue('ab');
    });
  });
}

/** What the popover around an open emoji picker draws, and where the focus is. */
const popoverFrame = (page: Page) =>
  page.locator('void-popover-content:popover-open').evaluate((el) => {
    const cs = getComputedStyle(el);
    // A canvas pixel gives the alpha of any color syntax.
    const ctx = document.createElement('canvas').getContext('2d')!;
    ctx.fillStyle = cs.backgroundColor;
    ctx.fillRect(0, 0, 1, 1);
    const pickerStyle = getComputedStyle(el.querySelector('void-emoji-picker')!);
    return {
      alpha: ctx.getImageData(0, 0, 1, 1).data[3]! / 255,
      borders: [cs.borderTopWidth, cs.borderRightWidth, cs.borderBottomWidth, cs.borderLeftWidth],
      borderStyle: cs.borderTopStyle,
      pickerBorder: pickerStyle.borderTopWidth,
      hasShadow: cs.boxShadow !== 'none',
      outline: cs.outlineStyle,
      popoverFocused: document.activeElement === el,
    };
  });

/** One opaque frame with no focus ring, and the focus in the search field, so typing filters. */
async function expectFramedAndSearchable(page: Page) {
  const search = picker(page).getByRole('searchbox');
  await expect.soft(search).toBeFocused();
  expect.soft(await popoverFrame(page)).toEqual({
    alpha: 1,
    borders: ['1px', '1px', '1px', '1px'],
    borderStyle: 'solid',
    pickerBorder: '0px',
    hasShadow: true,
    outline: 'none',
    popoverFocused: false,
  });
  await page.keyboard.type('tada');
  await expect(search).toHaveValue('tada');
  await expect(picker(page).getByRole('gridcell').filter({ hasText: '🎉' }).first()).toBeVisible();
  await expect(picker(page).getByRole('gridcell').filter({ hasText: '😀' })).toHaveCount(0);
}

const pickerMounts: Record<string, (page: Page) => Promise<unknown>> = {
  'on its own page': mounts['on its own page']!,
  "in Scope on Scope's Voidable": (page) => openScopeHost(page, { token: userToken(), channel, scopeVoidable: true }),
};

for (const [where, open] of Object.entries(pickerMounts)) {
  test.describe(`emoji pickers ${where}`, () => {
    test.beforeEach(async ({ page }) => {
      await open(page);
      await expect(box(page)).toBeVisible();
    });

    test('the message box picker has an opaque frame and takes typing at once', async ({ page }) => {
      await box(page).click();
      await page.keyboard.type('ab');
      await aa(page).click();
      await tool(page, 'Emoji').click();
      await expect(picker(page)).toBeVisible();
      await expectFramedAndSearchable(page);
      await expect(box(page)).toHaveValue('ab');
      await page.keyboard.press('Escape');
      await expect(picker(page)).toHaveCount(0);
    });

    test('the reaction picker has an opaque frame and takes typing at once', async ({ page }) => {
      const message = page.locator('.sf-msg').filter({ hasText: SEEDED[SEEDED.length - 1]! }).last();
      await message.hover();
      await message.getByRole('button', { name: 'Add reaction' }).first().click();
      await expect(picker(page)).toBeVisible();
      await expectFramedAndSearchable(page);
      await page.keyboard.press('Escape');
      await expect(picker(page)).toHaveCount(0);
    });
  });
}

test('the bar fits a 375px window without scrolling sideways', async ({ page }) => {
  await page.setViewportSize({ width: 375, height: 700 });
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${userToken()}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(box(page)).toBeVisible();
  await aa(page).click();
  await expect(bar(page)).toBeVisible();
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(overflow).toBeLessThanOrEqual(0);
  const right = await page.locator('void-compose-input').evaluate((el) => el.getBoundingClientRect().right);
  expect(right).toBeLessThanOrEqual(375);
});

test('a Scope host on an older Voidable mounts the message box without errors', async ({ page }) => {
  const errors = await openScopeHost(page, { token: userToken(), channel, oldVoidable: true });
  await expect(box(page)).toBeVisible();
  await box(page).click();
  await page.keyboard.type('hello');
  await page.keyboard.press('ControlOrMeta+b');
  await expect.poll(() => box(page).inputValue()).toContain('**');
  expect(errors).toEqual([]);
});

/** A WorkFortVoice bridge that is already listening, as Scope gives it. Chat no longer offers dictation. */
const listeningVoice = () => {
  const status = {
    state: 'listening', model: 'tiny.en', models: ['tiny.en'], modelReady: true, progress: 0,
    elapsedMs: 4200, level: 0.6, error: null, permissionGranted: true,
  };
  (window as any).WorkFortVoice = {
    available: () => true,
    getStatus: () => status,
    subscribe: () => () => {},
    toggle: () => {},
    cancel: () => {},
  };
};

test('the message box has no dictation button, even when Scope offers a voice bridge', async ({ page }) => {
  await page.addInitScript(listeningVoice);
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${userToken()}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(box(page)).toBeVisible();
  const input = page.locator('.sf-input');
  await expect(input.getByRole('button', { name: /dictation/i })).toHaveCount(0);
  await expect(page.locator('.sf-voice-btn, .sf-voice-status')).toHaveCount(0);
  await aa(page).click();
  await expect(bar(page)).toBeVisible();
  await expect(bar(page).getByRole('button', { name: /dictation/i })).toHaveCount(0);
  // The last tool in the bar is Emoji now.
  await tool(page, 'Bold').focus();
  await page.keyboard.press('End');
  await expect(tool(page, 'Emoji')).toBeFocused();
});

for (const theme of ['dark', 'light'] as const) {
  test(`screenshots of the message box in the ${theme} theme`, async ({ page, browserName }) => {
    test.skip(browserName !== 'chromium', 'screenshots once');
    const shoot = async (name: string, withPicker = false) => {
      await page.evaluate((t) => {
        document.documentElement.dataset.theme = t;
        document.documentElement.dataset.voidTheme = 'aurora';
      }, theme);
      await page.mouse.move(0, 0);
      await page.waitForTimeout(400);
      const compose = (await page.locator('.sf-input').boundingBox())!;
      const top = withPicker ? Math.max(0, compose.y - 420) : compose.y - 8;
      await page.screenshot({
        path: `/tmp/sf-compose-${name}-${theme}.png`,
        clip: { x: 0, y: top, width: page.viewportSize()!.width, height: compose.y + compose.height - top + 8 },
      });
    };
    await page.setViewportSize({ width: 1100, height: 760 });
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${userToken()}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
    await expect(box(page)).toBeVisible();
    await shoot('closed');
    await aa(page).click();
    await expect(bar(page)).toBeVisible();
    await shoot('open');
    await tool(page, 'Emoji').click();
    await expect(picker(page)).toBeVisible();
    await shoot('emoji', true);
    await page.keyboard.press('Escape');

    await openScopeHost(page, { token: userToken(), channel, scopeVoidable: true });
    await expect(box(page)).toBeVisible();
    await aa(page).click();
    await tool(page, 'Emoji').click();
    await expect(picker(page)).toBeVisible();
    await shoot('emoji-scope', true);
  });
}
