// Text the app puts into the message box while someone is typing in it goes in as one native edit, so undo gives
// back what they had. Assigning the textarea's value instead empties the undo history, and undoing afterwards can
// crash WebKitGTK when a screen reader or dictation tool runs (https://bugs.webkit.org/show_bug.cgi?id=279313).
import { test, expect, type Page } from '@playwright/test';
import { getConfig, openScopeHost } from './scope-host';
import { request } from './files';
import { installPreferences, savedDrafts } from './host-bridges';

const userToken = () => getConfig().typistTokens[test.info().project.name]!;

let channel = '';

test.beforeAll(async () => {
  channel = `native-${Date.now().toString(36)}`;
  await request('channel_create', { name: channel, public: true }, getConfig().adminToken);
  await request('channel_join', { channel }, userToken());
});

test.afterAll(async () => {
  await request('channel_archive', { channel }, getConfig().adminToken);
});

const box = (page: Page) => page.locator('void-compose-input textarea');

/** Records every native edit made by script, and every write to a focused textarea's `value`. */
async function recordEdits(page: Page) {
  await page.addInitScript(() => {
    const w = window as unknown as { __edits: string[]; __assigned: string[] };
    w.__edits = [];
    w.__assigned = [];
    const exec = Document.prototype.execCommand;
    Document.prototype.execCommand = function (command: string, ui?: boolean, text?: string) {
      w.__edits.push(`${command} ${text ?? ''}`);
      return exec.call(this, command, ui, text);
    };
    const value = Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!;
    Object.defineProperty(HTMLTextAreaElement.prototype, 'value', {
      ...value,
      set(this: HTMLTextAreaElement, next: string) {
        if (document.activeElement === this) w.__assigned.push(next);
        value.set!.call(this, next);
      },
    });
  });
}

const edits = (page: Page) =>
  page.evaluate(() => {
    const w = window as unknown as { __edits: string[]; __assigned: string[] };
    return { edits: w.__edits, assigned: w.__assigned };
  });

const forgetEdits = (page: Page) =>
  page.evaluate(() => {
    const w = window as unknown as { __edits: string[]; __assigned: string[] };
    w.__edits = [];
    w.__assigned = [];
  });

/**
 * Holds the page's next message; the returned function makes the server refuse it. Call it before opening the page:
 * the route has to be in place when the page connects, or the message goes past it to the server.
 */
async function holdSend(page: Page): Promise<() => Promise<void>> {
  let refuse!: () => void;
  let hold!: () => void;
  const held = new Promise<void>((resolve) => (hold = resolve));
  await page.routeWebSocket(/\/ws(\?|$)/, (ws) => {
    const server = ws.connectToServer();
    ws.onMessage((m) => {
      const j = JSON.parse(String(m));
      if (j.type !== 'send_message') return server.send(m);
      refuse = () => ws.send(JSON.stringify({ type: 'error', ref: j.ref, ok: false, d: { message: 'refused' } }));
      hold();
    });
    server.onMessage((m) => ws.send(m));
  });
  return async () => {
    await held;
    refuse();
  };
}

const mounts: Record<string, (page: Page) => Promise<unknown>> = {
  'on its own page': async (page) => {
    await page.setExtraHTTPHeaders({ Authorization: `Bearer ${userToken()}` });
    await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  },
  'in Scope': (page) => openScopeHost(page, { token: userToken(), channel }),
};

for (const [where, open] of Object.entries(mounts)) {
  test(`a draft put back while typing is one native edit that undo takes back, ${where}`, async ({ page }) => {
    await installPreferences(page);
    await recordEdits(page);
    const refuse = await holdSend(page);
    await open(page);
    await box(page).click();
    await page.keyboard.type('first’');
    await page.keyboard.press('Enter');
    await expect(box(page)).toHaveValue('');
    await page.keyboard.type('a’');
    await page.keyboard.press('Shift+Enter');
    await page.keyboard.type('b');
    await expect(box(page)).toHaveValue('a’\nb');
    await forgetEdits(page);

    // The send fails: its text goes back in, ahead of what was typed since.
    await refuse();
    await expect(box(page)).toHaveValue('first’\na’\nb');
    await expect(box(page)).toBeFocused();
    expect(await edits(page)).toEqual({ edits: ['insertText first’\na’\nb'], assigned: [] });

    // One undo takes all of it back.
    await page.keyboard.press('ControlOrMeta+z');
    await expect(box(page)).toHaveValue('a’\nb');
    // The draft follows the undo: it is what gets saved for this channel.
    await expect
      .poll(async () => (await savedDrafts(page))[channel])
      .toBe('a’\nb');
    expect((await edits(page)).assigned).toEqual([]);
  });

  test(`a pasted message link goes in once, without assigning the text, ${where}`, async ({ page }) => {
    await recordEdits(page);
    await open(page);
    await box(page).click();
    await page.keyboard.type('see’ ');
    await forgetEdits(page);

    await box(page).evaluate((el) => {
      const clipboardData = new DataTransfer();
      clipboardData.setData('text/plain', `${location.origin}/?channel=lounge&seq=1`);
      const paste = new Event('paste', { bubbles: true, cancelable: true, composed: true });
      Object.defineProperty(paste, 'clipboardData', { value: clipboardData });
      el.dispatchEvent(paste);
    });
    await expect(box(page)).toHaveValue('see’ #lounge#1 ');
    // The caret is put back once more a frame later.
    await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
    expect(await edits(page)).toEqual({ edits: ['insertText #lounge#1 '], assigned: [] });

    await page.keyboard.press('ControlOrMeta+z');
    await expect(box(page)).toHaveValue('see’ ');
  });
}
