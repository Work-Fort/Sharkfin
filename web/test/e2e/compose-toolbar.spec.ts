// The formatting toolbar of the message box (Aa): Markdown buttons and shortcuts that keep undo, the emoji
// picker, keyboard moves inside the bar, the dictation guard and a narrow window, on its own page and in Scope.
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

test.beforeAll(async () => {
  channel = `format-${Date.now().toString(36)}`;
  await request('channel_create', { name: channel, public: true }, getConfig().adminToken);
  await request('channel_join', { channel });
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
      // One frame: the popover adds no border, padding, fill or shadow of its own around the picker's.
      const frame = await page.locator('.sf-format-emoji > void-popover-content').evaluate((el) => {
        const cs = getComputedStyle(el);
        return [cs.borderTopWidth, cs.paddingTop, cs.backgroundColor, cs.boxShadow].join(' ');
      });
      expect(frame).toBe('0px 0px rgba(0, 0, 0, 0) none');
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

/** A WorkFortVoice bridge that is already listening, as Scope gives it. */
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

/** A WorkFortVoice bridge that is ready and idle, as Scope gives it. */
const idleVoice = () => {
  const status = {
    state: 'idle', model: 'tiny.en', models: ['tiny.en'], modelReady: true, progress: 0,
    elapsedMs: 0, level: 0, error: null, permissionGranted: true,
  };
  (window as any).WorkFortVoice = {
    available: () => true,
    getStatus: () => status,
    subscribe: () => () => {},
    toggle: () => {},
    cancel: () => {},
  };
};

test('an idle mic is tucked into the bar, lines up with the tools and is reached by End', async ({ page }) => {
  await page.addInitScript(idleVoice);
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${userToken()}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(box(page)).toBeVisible();
  const actions = page.locator('void-compose-input-actions');
  await expect(actions.getByRole('button', { name: 'Start voice dictation' })).toHaveCount(0);
  await aa(page).click();
  const mic = bar(page).getByRole('button', { name: 'Start voice dictation' });
  await expect(mic).toBeVisible();
  // Same height and centre line as the formatting tools next to it.
  const micBox = (await mic.boundingBox())!;
  const emojiBox = (await tool(page, 'Emoji').boundingBox())!;
  expect(Math.abs(micBox.height - emojiBox.height)).toBeLessThanOrEqual(1);
  expect(Math.abs(micBox.y + micBox.height / 2 - (emojiBox.y + emojiBox.height / 2))).toBeLessThanOrEqual(1);
  expect(micBox.x).toBeGreaterThan(emojiBox.x);
  // Roving focus: End and ArrowRight from Emoji reach the mic, ArrowRight wraps back to Bold, Home goes home.
  await tool(page, 'Bold').focus();
  await page.keyboard.press('End');
  await expect(mic).toBeFocused();
  await page.keyboard.press('ArrowRight');
  await expect(tool(page, 'Bold')).toBeFocused();
  await page.keyboard.press('ArrowLeft');
  await expect(mic).toBeFocused();
  await page.keyboard.press('ArrowLeft');
  await expect(tool(page, 'Emoji')).toBeFocused();
  await page.keyboard.press('ArrowRight');
  await expect(mic).toBeFocused();
  await page.keyboard.press('Home');
  await expect(tool(page, 'Bold')).toBeFocused();
});

test('a running dictation shows its stop button beside Aa while the bar is closed', async ({ page }) => {
  await page.addInitScript(listeningVoice);
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${userToken()}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  const actions = page.locator('void-compose-input-actions');
  await expect(actions.getByRole('button', { name: 'Stop dictation' })).toBeVisible();
  await aa(page).click();
  await expect(actions.getByRole('button', { name: 'Stop dictation' })).toHaveCount(0);
  await expect(bar(page).getByRole('button', { name: 'Stop dictation' })).toBeVisible();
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
    // An idle WorkFortVoice, so the open bar shows the mic at its end (version 1 of the mock-up).
    await page.addInitScript(idleVoice);
    await page.setViewportSize({ width: 1100, height: 760 });
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${userToken()}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
    await expect(box(page)).toBeVisible();
    await shoot('closed');
    await aa(page).click();
    await expect(bar(page)).toBeVisible();
    await expect(bar(page).getByRole('button', { name: 'Start voice dictation' })).toBeVisible();
    await shoot('open');
    await tool(page, 'Emoji').click();
    await expect(picker(page)).toBeVisible();
    await shoot('emoji', true);
    await page.keyboard.press('Escape');

    const voice = await page.context().newPage();
    await voice.addInitScript(listeningVoice);
    await voice.setExtraHTTPHeaders({ Authorization: `Bearer ${userToken()}` });
    await voice.setViewportSize({ width: 1100, height: 760 });
    await voice.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
    await expect(voice.locator('void-compose-input-actions').getByRole('button', { name: 'Stop dictation' })).toBeVisible();
    await voice.evaluate((t) => {
      document.documentElement.dataset.theme = t;
      document.documentElement.dataset.voidTheme = 'aurora';
    }, theme);
    await voice.mouse.move(0, 0);
    await voice.waitForTimeout(400);
    const compose = (await voice.locator('.sf-input').boundingBox())!;
    await voice.screenshot({
      path: `/tmp/sf-compose-dictation-${theme}.png`,
      clip: { x: 0, y: compose.y - 8, width: 1100, height: compose.height + 16 },
    });
  });
}
