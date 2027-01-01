// Completing @people, @handles and #channels in the message box with real key presses, on its own
// page and mounted in Scope.
import { test, expect, type Page } from '@playwright/test';
import WebSocket from 'ws';
import { hideCameras } from './no-cameras';
import { getConfig, openScopeHost } from './scope-host';

// These tests pick files with the paperclip; camera.spec.ts has its menu.
test.beforeEach(({ page }) => hideCameras(page));

/** The user these tests run as. */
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

/** A role handle and its holder, whom the policy keeps out of the list (see setup.ts). */
const HANDLE = 'zebra-desk';
const HOLDER = 'zebra-desk-lead';
let channel = '';
let other = '';

test.beforeAll(async () => {
  const { adminToken, deskLeadToken } = getConfig();
  const stamp = Date.now().toString(36);
  channel = `typing-${stamp}`;
  other = `yonder-${stamp}`;
  for (const name of [channel, other]) {
    await request('channel_create', { name, public: true }, adminToken);
    await request('channel_join', { channel: name });
  }
  await request('handle_claim', { handle: HANDLE }, deskLeadToken);
});

// Other specs measure the sidebar and the name list.
test.afterAll(async () => {
  const { adminToken, deskLeadToken } = getConfig();
  await request('handle_release', { handle: HANDLE }, deskLeadToken);
  for (const name of [channel, other]) await request('channel_archive', { channel: name }, adminToken);
});

const box = (page: Page) => page.locator('void-compose-input textarea');
const list = (page: Page) => page.locator('void-compose-input-suggestions');
const marked = (page: Page) => list(page).locator('void-option[active]');
const attach = (page: Page) => page.getByRole('button', { name: 'Attach files' });

async function press(page: Page, key: string, times = 1) {
  for (let i = 0; i < times; i++) await page.keyboard.press(key);
}

/** The text of the box with | for the cursor, which must be in the box. */
async function expectBox(page: Page, text: string) {
  await expect(box(page)).toBeFocused();
  await expect
    .poll(() =>
      box(page).evaluate((el) => {
        const { value, selectionStart } = el as HTMLTextAreaElement;
        return `${value.slice(0, selectionStart)}|${value.slice(selectionStart)}`;
      }),
    )
    .toBe(text);
}

/** The list is there to see, and its marked entry is the given one. */
async function expectMarked(page: Page, label: string) {
  await expect(list(page)).toBeVisible();
  await expect(marked(page)).toHaveCount(1);
  await expect(marked(page)).toHaveAttribute('value', label.slice(1));
}

const mounts: Record<string, (page: Page) => Promise<unknown>> = {
  'on its own page': async (page) => {
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${userToken()}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  },
  'in Scope': (page) => openScopeHost(page, { token: userToken(), channel }),
};

for (const [where, open] of Object.entries(mounts)) {
  test.describe(`name completion ${where}`, () => {
    test.beforeEach(async ({ page }) => {
      await open(page);
      await expect(attach(page)).toBeVisible();
      await box(page).click();
      // The names have arrived.
      await page.keyboard.type('@alic');
      await expectMarked(page, '@alice');
      await press(page, 'Backspace', 5);
      await expect(list(page)).toBeHidden();
    });

    for (const key of ['Tab', 'Enter']) {
      test(`${key} completes the marked entry`, async ({ page }) => {
        const cases = [
          { typed: '@ali', label: '@alice' },
          { typed: '@zeb', label: `@${HANDLE}` },
          { typed: '#yond', label: `#${other}` },
        ];
        let text = '';
        for (const { typed, label } of cases) {
          await page.keyboard.type(typed);
          await expectMarked(page, label);
          await press(page, key);
          text += `${label} `;
          await expectBox(page, `${text}|`);
          await expect(list(page)).toBeHidden();
        }
        // Typed without waiting for the list to be drawn.
        await page.keyboard.type('@ali');
        await press(page, key);
        await expectBox(page, `${text}@alice |`);
      });
    }

    // The policy keeps the holder of a handle out of the list, but the whole name can still be completed.
    test("Tab completes a handle holder's name", async ({ page }) => {
      await page.keyboard.type('@zeb');
      await expectMarked(page, `@${HANDLE}`);
      await expect(list(page).locator('void-option')).toHaveCount(1);
      await page.keyboard.type('ra-desk-l');
      await press(page, 'Tab');
      await expectBox(page, `@${HOLDER} |`);
    });

    test("the list opens again in a handle holder's name", async ({ page }) => {
      await page.keyboard.type(`@${HOLDER} `);
      await expect(list(page)).toBeHidden();
      await press(page, 'Backspace', 2);
      await expectMarked(page, `@${HOLDER}`);
      await page.keyboard.type('d');
      await expectMarked(page, `@${HOLDER}`);
      await press(page, 'Enter');
      await expectBox(page, `@${HOLDER} |`);
    });

    test('arrow keys move the mark', async ({ page }) => {
      await page.keyboard.type('@a');
      await expect(marked(page)).toHaveCount(1);
      const labels = await list(page).locator('void-option').evaluateAll((els) => els.map((el) => `@${el.getAttribute('value')}`));
      expect(labels.length).toBeGreaterThan(1);
      await press(page, 'ArrowDown');
      await expectMarked(page, labels[1]!);
      await press(page, 'Tab');
      await expectBox(page, `${labels[1]} |`);
    });

    test('Tab moves on to the paperclip when no list is open', async ({ page }) => {
      await page.keyboard.type('hello');
      await press(page, 'Tab');
      await expect(attach(page)).toBeFocused();
      await press(page, 'Shift+Tab');
      await press(page, 'End');
      await page.keyboard.type(' @ali');
      await press(page, 'Tab');
      await expectBox(page, 'hello @alice |');
      await press(page, 'Tab');
      await expect(attach(page)).toBeFocused();
    });

    test('the list opens again when the text of a name changes', async ({ page }) => {
      // After a space.
      await page.keyboard.type('@alice ');
      await expect(list(page)).toBeHidden();
      await press(page, 'Backspace', 2);
      await expectMarked(page, '@alice');
      await press(page, 'Tab');
      await expectBox(page, '@alice |');

      // After completing.
      await press(page, 'Backspace', 3);
      await expectMarked(page, '@alice');
      await page.keyboard.type('c');
      await expectMarked(page, '@alice');
      await press(page, 'Tab');
      await expectBox(page, '@alice |');

      // In the middle of a longer message.
      await page.keyboard.type('and #yonde are here');
      await press(page, 'ArrowLeft', ' are here'.length);
      await page.keyboard.type('r');
      await expectMarked(page, `#${other}`);
      await press(page, 'Tab');
      await expectBox(page, `@alice and #${other} |are here`);
      await press(page, 'Home');
      await press(page, 'ArrowRight', '@alice'.length);
      await press(page, 'Backspace');
      await expectMarked(page, '@alice');
      await press(page, 'Tab');
      await expectBox(page, `@alice |and #${other} are here`);
    });

    test('the list opens again after clicking elsewhere and back', async ({ page }) => {
      for (const trigger of ['@ali', '#yon']) {
        await page.keyboard.type(trigger);
        await expect(marked(page)).toHaveCount(1);
        const label = `${trigger[0]}${await marked(page).getAttribute('value')}`;
        await page.locator('.sf-messages').click();
        await expect(list(page)).toBeHidden();
        await box(page).click();
        await press(page, 'End');
        await press(page, 'Backspace');
        await expectMarked(page, label);
        await press(page, 'Tab');
        await expectBox(page, `${label} |`);
        await press(page, 'ControlOrMeta+a');
        await press(page, 'Delete');
      }
    });

    test('the list opens again after something else closed it', async ({ page }) => {
      const returns: [string, () => Promise<void>][] = [
        ['a click outside, back without the mouse', async () => {
          await page.locator('.sf-messages').click();
          await expect(list(page)).toBeHidden();
          await box(page).focus();
        }],
        ['a dialog', async () => {
          await press(page, 'ControlOrMeta+k');
          await expect(page.locator('void-dialog[open]')).toHaveCount(1);
          await press(page, 'Escape');
          await expect(page.locator('void-dialog[open]')).toHaveCount(0);
          await box(page).focus();
        }],
      ];
      for (const [name, leaveAndReturn] of returns) {
        await test.step(name, async () => {
          await page.keyboard.type('@al');
          await expectMarked(page, '@alice');
          await leaveAndReturn();
          await page.keyboard.type('i');
          await expectMarked(page, '@alice');
          await press(page, 'Tab');
          await expectBox(page, '@alice |');
          await press(page, 'ControlOrMeta+a');
          await press(page, 'Delete');
        });
      }
    });

    test('Escape closes the list for that word only', async ({ page }) => {
      await page.keyboard.type('@al');
      await expectMarked(page, '@alice');
      await press(page, 'Escape');
      await expect(list(page)).toBeHidden();
      await page.keyboard.type('i');
      await expectBox(page, '@ali|');
      await expect(list(page)).toBeHidden();
      await page.keyboard.type(' @ali');
      await expectMarked(page, '@alice');
      await press(page, 'Tab');
      await expectBox(page, '@ali @alice |');
    });

    test('works after switching channels, attaching a file and sending', async ({ page }) => {
      const complete = async (before = '') => {
        await page.keyboard.type('@ali');
        await expectMarked(page, '@alice');
        await press(page, 'Tab');
        await expectBox(page, `${before}@alice |`);
        await press(page, 'Backspace', 2);
        await expectMarked(page, '@alice');
        await press(page, 'Enter');
        await expectBox(page, `${before}@alice |`);
      };

      // Leaving with the list open.
      await page.keyboard.type('@ali');
      await expectMarked(page, '@alice');
      await page.locator('void-list-item', { hasText: other }).first().click();
      await expect(box(page)).toHaveAttribute('placeholder', `Message #${other}`);
      await expect(list(page)).toBeHidden();
      await expect(box(page)).toBeFocused();
      await complete();
      await page.locator('void-list-item', { hasText: channel }).first().click();
      await expect(box(page)).toHaveAttribute('placeholder', `Message #${channel}`);
      await expectBox(page, '@ali|');
      await press(page, 'Backspace');
      await expectMarked(page, '@alice');
      await press(page, 'Tab');
      await expectBox(page, '@alice |');

      const chooser = page.waitForEvent('filechooser');
      await attach(page).click();
      await (await chooser).setFiles({ name: 'note.txt', mimeType: 'text/plain', buffer: Buffer.from('note') });
      await expect(page.getByRole('button', { name: 'Remove note.txt' })).toBeVisible();
      await expect(box(page)).toBeFocused();
      await complete('@alice ');
      // In WebKit the stand-in for Scope's server forwards uploads without their body, so this one fails there.
      await page.getByRole('button', { name: 'Remove note.txt' }).click();
      await box(page).focus();

      await press(page, 'Enter');
      await expect(page.locator('.sf-msg').last()).toContainText('@alice @alice');
      await expectBox(page, '|');
      await complete();
    });
  });
}
