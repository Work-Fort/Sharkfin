// Questions in chat (A2UI cards), against a real daemon: answer, lock, read-only, live update, pictures.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync, readFileSync } from 'fs';
import { getConfig, openScopeHost } from './scope-host';
import { imageLoaded, png, request } from './files';

const tokens = () => getConfig().askTokens[test.info().project.name]!;
const SHOTS = process.env.QUESTION_SHOTS_DIR;

const created: string[] = [];
async function newChannel(): Promise<string> {
  const name = `ask-${Date.now().toString(36)}-${created.length}`;
  await request('channel_create', { name, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel: name }, t);
  created.push(name);
  return name;
}
test.afterAll(async () => {
  for (const channel of created.splice(0)) await request('channel_archive', { channel }, getConfig().adminToken);
});

const user = (role: 'asker' | 'answerer' | 'bystander') => `${role}-${test.info().project.name}`;

async function ask(channel: string, d: Record<string, unknown>, token = tokens().asker): Promise<{ id: number }> {
  return request('ask', { channel, ...d }, token);
}

async function open(page: Page, channel: string, token: string): Promise<void> {
  const { daemonAddr } = getConfig();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

const card = (page: Page) => page.locator('.sf-question').last();
const option = (page: Page, name: string) => card(page).getByRole('button', { name });
/** Sends a one-tap answer without waiting out its Undo time. */
const sendNow = (page: Page) => card(page).getByRole('button', { name: 'Send now' }).click();

/** The colour at the middle of a picture, as it is drawn on screen. */
async function centreColour(page: Page, img: Locator): Promise<number[]> {
  return page.evaluate(async (data) => {
    const bitmap = await createImageBitmap(await (await fetch(`data:image/png;base64,${data}`)).blob());
    const ctx = new OffscreenCanvas(bitmap.width, bitmap.height).getContext('2d')!;
    ctx.drawImage(bitmap, 0, 0);
    return [...ctx.getImageData(bitmap.width / 2, bitmap.height / 2, 1, 1).data].slice(0, 3);
  }, (await img.screenshot()).toString('base64'));
}

/** Waits until no transition is running (theme colours, a row's hover background fading out). */
async function settled(page: Page): Promise<void> {
  await page.evaluate(async () => {
    await new Promise(requestAnimationFrame);
    const finite = document.getAnimations().filter((a) => Number.isFinite(Number(a.effect?.getComputedTiming().endTime)));
    await Promise.all(finite.map((a) => a.finished.catch(() => undefined)));
  });
}

async function shot(page: Page, name: string, target?: Locator): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  const size = page.viewportSize()!;
  // The pointer off the card: no row in its hover colour.
  await page.mouse.move(0, 0);
  for (const theme of ['dark', 'light']) {
    await page.evaluate((t) => {
      document.documentElement.dataset.theme = t;
      document.documentElement.dataset.voidTheme = 'aurora';
    }, theme);
    for (const [label, width] of [['desktop', size.width], ['narrow', 390]] as const) {
      await page.setViewportSize({ width, height: size.height });
      await settled(page);
      if (target) {
        await target.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${theme}-${label}.png` });
        continue;
      }
      const row = card(page).locator('xpath=ancestor::*[contains(concat(" ", @class, " "), " sf-msg ")][1]');
      expect(await row.evaluate((el) => el.matches(':hover')), 'pointer off the row').toBe(false);
      await row.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${theme}-${label}.png` });
    }
  }
  await page.setViewportSize(size);
}

test('pick one: one click answers, a double click sends once, stays locked after reload and in another window', async ({ page, browser }) => {
  const channel = await newChannel();
  await ask(channel, {
    question: 'Which release cadence do you want?',
    options: [{ label: 'Ship first' }, { label: 'Bundle with 0.23' }, { label: 'Wait a week' }],
    for: [user('answerer')],
    other: true,
  });
  const sent: string[] = [];
  page.on('websocket', (ws) => ws.on('framesent', (f) => String(f.payload).includes('"a2ui_respond"') && sent.push(String(f.payload))));
  await open(page, channel, tokens().answerer);
  const other = await browser.newPage();
  await open(other, channel, tokens().answerer);
  await expect(option(page, 'A: Ship first')).toBeVisible();
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  await shot(page, 'open');

  await option(page, 'B: Bundle with 0.23').dblclick();
  await sendNow(page);
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  expect(sent).toHaveLength(1);
  await expect(card(page).getByRole('status')).toHaveText('You answered B: Bundle with 0.23');
  await expect(card(page).getByRole('button')).toHaveCount(1);
  await expect(card(page).getByRole('button', { name: 'Details' })).toHaveAttribute('aria-expanded', 'false');
  await shot(page, 'answered');

  await expect(card(other)).toHaveAttribute('data-question-state', 'answered');
  await page.reload();
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  await card(page).getByRole('button', { name: 'Details' }).click();
  await expect(card(page)).toContainText('B: Bundle with 0.23 (chosen)');
  await other.close();
});

/** Withdraws a question as its asker, like `sharkfin ask withdraw`. */
async function withdraw(id: number, reason?: string): Promise<number> {
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/messages/${id}/a2ui-resolve`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${tokens().asker}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ withdrawn: true, summary: reason }),
  });
  return res.status;
}

test('withdrawn: open cards lock live with who and why, also after a reload; answered ones cannot be withdrawn', async ({ page }) => {
  const channel = await newChannel();
  const q = { question: 'Start the planned downtime now?', options: [{ label: 'Start now' }, { label: 'Wait until tonight' }], for: [user('answerer')], other: true };
  const answered = await ask(channel, q);
  await request('a2ui_respond', { message_id: answered.id, choices: ['B'] }, tokens().answerer);
  expect(await withdraw(answered.id)).toBe(409);
  const { id } = await ask(channel, q);
  await open(page, channel, tokens().answerer);
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  await expect(option(page, 'A: Start now')).toBeVisible();

  expect(await withdraw(id, 'The downtime is **cancelled**')).toBe(200);
  for (const reload of [false, true]) {
    if (reload) await page.reload();
    await expect(card(page)).toHaveAttribute('data-question-state', 'withdrawn');
    await expect(card(page).getByRole('status')).toContainText(`Withdrawn by @${user('asker')}`);
    await expect(card(page).getByRole('status')).toContainText('The downtime is cancelled');
    await card(page).getByRole('button', { name: 'Details' }).click();
    await expect(card(page)).toContainText('A: Start now');
    await expect(card(page).getByRole('button')).toHaveCount(1);
    await expect(card(page)).not.toContainText('(chosen)');
  }
  await expect(page.locator('.sf-question').first()).toHaveAttribute('data-question-state', 'answered');
  await shot(page, 'withdrawn-beside-answered', page.locator('.sf-messages'));
});

test('withdrawn: a page that missed it gets the conflict on a late answer, then shows the withdrawal', async ({ page }) => {
  const channel = await newChannel();
  const { id } = await ask(channel, { question: 'Still needed?', options: [{ label: 'Yes' }, { label: 'No' }], for: [user('answerer')] });
  await page.routeWebSocket(/\/ws/, (ws) => {
    const server = ws.connectToServer();
    server.onMessage((raw) => {
      if (!String(raw).includes('"a2ui.withdrawn"')) ws.send(raw);
    });
  });
  await open(page, channel, tokens().answerer);
  await expect(option(page, 'A: Yes')).toBeVisible();
  expect(await withdraw(id)).toBe(200);
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  await option(page, 'A: Yes').click();
  await sendNow(page);
  await expect(card(page)).toHaveAttribute('data-question-state', 'withdrawn');
  await expect(card(page).getByRole('alert')).toContainText('This question was withdrawn');
});

test('people not in for see the card read-only, with who it is for', async ({ page }) => {
  const channel = await newChannel();
  await ask(channel, { question: 'Ready to ship?', options: [{ label: 'Yes' }, { label: 'No' }], for: [user('answerer')] });
  await open(page, channel, tokens().bystander);
  await expect(card(page)).toHaveAttribute('data-question-state', 'readonly');
  await expect(card(page)).toContainText(`For @${user('answerer')} to answer.`);
  await expect(card(page).getByRole('button')).toHaveCount(0);
  await shot(page, 'readonly');
});

test('several: checkboxes and Submit; other: its own send button', async ({ page }) => {
  const channel = await newChannel();
  await ask(channel, { question: 'Which platforms?', options: [{ label: 'Linux' }, { label: 'macOS' }, { label: 'Windows' }], multi: true, other: true, for: [user('answerer')] });
  await open(page, channel, tokens().answerer);
  await expect(card(page).getByRole('checkbox', { name: 'A: Linux' })).toBeVisible();
  await shot(page, 'multi');
  await card(page).getByRole('checkbox', { name: 'A: Linux' }).click();
  await card(page).getByRole('checkbox', { name: 'C: Windows' }).click();
  await card(page).getByRole('button', { name: 'Submit' }).click();
  await expect(card(page).getByRole('status')).toContainText('A: Linux, C: Windows');

  await ask(channel, { question: 'Anything else?', options: [{ label: 'No' }, { label: 'Maybe' }], other: true, for: [user('answerer')] });
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  await card(page).getByRole('textbox', { name: 'Or write your own answer' }).fill('Next week');
  await card(page).getByRole('button', { name: 'Send' }).click();
  await expect(card(page).getByRole('status')).toContainText('Other: Next week');
});

test('other: Enter in the field sends it; blank Enter asks for an answer; Shift+Enter does not send', async ({ page }) => {
  const channel = await newChannel();
  const sent: string[] = [];
  page.on('websocket', (ws) => ws.on('framesent', (f) => String(f.payload).includes('"a2ui_respond"') && sent.push(String(f.payload))));
  await ask(channel, { question: 'Anything else?', options: [{ label: 'No' }, { label: 'Maybe' }], other: true, for: [user('answerer')] });
  await open(page, channel, tokens().answerer);
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  const field = card(page).getByRole('textbox', { name: 'Or write your own answer' });

  // Blank: the card asks for an answer and stays open.
  await field.fill('   ');
  await field.press('Enter');
  await expect(card(page).getByRole('alert')).toHaveText('Write an answer first.');
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');

  // Shift+Enter: no answer.
  await field.fill('Next week');
  await field.press('Shift+Enter');
  await page.waitForTimeout(300);
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  expect(sent).toHaveLength(0);
  await shot(page, 'other-typed');

  // Enter: typed (not filled), so the field's live value is what is sent.
  await field.fill('');
  await field.pressSequentially('Next week');
  await field.press('Enter');
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  expect(sent).toHaveLength(1);
  await expect(card(page).getByRole('status')).toContainText('Other: Next week');
  await expect(card(page).getByRole('textbox', { name: 'Or write your own answer' })).toHaveCount(0);
  // The reply is posted to the channel.
  await expect(page.locator('.sf-msg').filter({ hasNotText: 'Anything else?' }).last()).toContainText('Next week');
  await shot(page, 'other-entered');
});

test('pictures: each option shows its image; opening it never chooses', async ({ page }) => {
  // The links the page presses to save a file, as Scope sees them.
  await page.addInitScript(() => {
    const saves: Array<{ download: string | null; target: string | null }> = [];
    Object.assign(window, { sfSaves: saves });
    document.addEventListener(
      'click',
      (e) => {
        const a = (e.composedPath()[0] as Element | undefined)?.closest?.('a[download]') as HTMLAnchorElement | null;
        if (a?.hidden) saves.push({ download: a.getAttribute('download'), target: a.getAttribute('target') });
      },
      true,
    );
  });
  const channel = await newChannel();
  await page.goto('about:blank');
  const { daemonAddr } = getConfig();
  const ids: string[] = [];
  const bytes: Record<string, Buffer> = {};
  const colours = { 'red.png': [0xef, 0x44, 0x44], 'blue.png': [0x3b, 0x82, 0xf6] } as const;
  for (const [i, name] of (['red.png', 'blue.png'] as const).entries()) {
    const f = await png(page, name, 640 + i * 10, 400, `rgb(${colours[name].join(',')})`);
    bytes[name] = f.buffer;
    const res = await fetch(`http://${daemonAddr}/api/v1/channels/${channel}/attachments?filename=${name}`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${tokens().asker}`, 'Content-Type': 'image/png' },
      body: new Uint8Array(f.buffer),
    });
    expect(res.ok).toBe(true);
    ids.push(((await res.json()) as { attachment: { id: string } }).attachment.id);
  }
  await ask(channel, {
    question: 'Which cover?',
    options: [{ label: 'Red', image: ids[0] }, { label: 'Blue', image: ids[1] }],
    attachment_ids: ids,
    for: [user('answerer')],
  });
  await open(page, channel, tokens().answerer);
  const pics = card(page).locator('.sf-question__picture img');
  await expect(pics).toHaveCount(2);
  await expect.poll(async () => (await pics.first().boundingBox())?.width ?? 0).toBeGreaterThan(100);
  // Each option shows its own picture: its file, in its colour, above its button.
  for (const [i, [label, file]] of ([['A: Red', 'red.png'], ['B: Blue', 'blue.png']] as const).entries()) {
    const rgb = colours[file];
    const picture = card(page).locator('void-image').filter({ hasText: label });
    await expect(picture.locator('img')).toHaveAttribute('alt', file);
    await expect(card(page).locator('void-image').nth(i).locator('img')).toHaveAttribute('alt', file);
    await imageLoaded(picture.locator('img'));
    const got = await centreColour(page, picture.locator('img'));
    for (const [c, want] of rgb.entries()) expect(Math.abs(got[c]! - want), `${label}: ${got}`).toBeLessThan(24);
    const [pic, button] = [await picture.boundingBox(), await option(page, label).boundingBox()];
    expect(Math.abs(pic!.x + pic!.width / 2 - (button!.x + button!.width / 2)), `${label} picture above its button`).toBeLessThan(pic!.width / 2);
  }
  await shot(page, 'pictures');
  await card(page).getByRole('button', { name: /View image/ }).first().click();
  const viewer = page.getByRole('dialog', { name: 'Image viewer' });
  await expect(viewer).toBeVisible();
  // Download in the viewer saves the original under its own name from a fresh link, in the same window.
  const save = viewer.getByRole('link', { name: 'Download image' });
  await expect(save).toHaveAttribute('href', /disp=attachment/);
  // As dark behind it as a message's gallery: the conversation doesn't read through.
  const scrim = await page.evaluate(() => {
    const el = document.querySelector('.sf-question__image dialog[open], .sf-question__image .void-lightbox-viewer');
    if (!el) return 0;
    const probe = el.appendChild(document.createElement('span'));
    probe.style.opacity = 'var(--void-scrim-alpha)';
    const alpha = Number(getComputedStyle(probe).opacity);
    probe.remove();
    return alpha;
  });
  expect(scrim).toBeGreaterThanOrEqual(0.94);
  await shot(page, 'picture-viewer', viewer);
  const tabs: Page[] = [];
  page.context().on('page', (p) => tabs.push(p));
  const url = page.url();
  const started = page.waitForEvent('download');
  await save.click();
  const download = await started;
  expect(download.url()).toContain('disp=attachment');
  expect(download.suggestedFilename()).toBe('red.png');
  expect(readFileSync((await download.path())!).equals(bytes['red.png']!)).toBe(true);
  // Next shows the second option's picture in the same viewer; its Download saves that one, not the first.
  await viewer.getByRole('button', { name: 'Next' }).click();
  await expect(viewer.locator('img[alt="blue.png"]').first()).toBeVisible();
  await expect(save).toHaveAttribute('href', /disp=attachment/);
  const second = page.waitForEvent('download');
  await save.click();
  const blue = await second;
  expect(blue.url()).toContain('disp=attachment');
  expect(blue.suggestedFilename()).toBe('blue.png');
  expect(readFileSync((await blue.path())!).equals(bytes['blue.png']!)).toBe(true);
  const pressed = await page.evaluate(() => (window as unknown as { sfSaves: Array<{ download: string; target: string | null }> }).sfSaves);
  expect(pressed).toEqual([
    { download: 'red.png', target: null },
    { download: 'blue.png', target: null },
  ]);
  expect(tabs).toEqual([]);
  expect(page.url()).toBe(url);
  await page.keyboard.press('Escape');
  await expect(viewer).toBeHidden();
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');
  await option(page, 'B: Blue').click();
  await sendNow(page);
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  // The pictures are in the card, not again in the file list.
  await expect(page.locator('.sf-msg').last().locator('void-attachment-list, .sf-attachments')).toHaveCount(0);
});

/** Uploads PNGs of these colours as the asker (or `token`'s user); returns their attachment ids. */
async function uploadPictures(page: Page, channel: string, files: Record<string, readonly number[]>, token = tokens().asker): Promise<string[]> {
  await page.goto('about:blank');
  const { daemonAddr } = getConfig();
  const ids: string[] = [];
  for (const [i, [name, rgb]] of Object.entries(files).entries()) {
    const f = await png(page, name, 640 + i * 10, 400, `rgb(${rgb.join(',')})`);
    const res = await fetch(`http://${daemonAddr}/api/v1/channels/${channel}/attachments?filename=${name}`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'image/png' },
      body: new Uint8Array(f.buffer),
    });
    expect(res.ok, `upload ${name}: ${res.status}`).toBe(true);
    ids.push(((await res.json()) as { attachment: { id: string } }).attachment.id);
  }
  return ids;
}

interface ViewerWatch {
  frames: number;
  /** Frames with no open viewer, or one below full opacity. */
  dim: number;
  minOpacity: number;
  /** Option pictures (with the viewer inside) taken out of the card. */
  removed: number;
}

/** Follows the open picture viewer on every frame, and the card's pictures, until read. */
async function watchViewer(page: Page): Promise<() => Promise<ViewerWatch>> {
  await card(page).evaluate((root) => {
    const log = { frames: 0, dim: 0, minOpacity: 1, removed: 0, stop: false };
    const observer = new MutationObserver((records) => {
      for (const r of records) {
        for (const n of r.removedNodes) {
          if (n instanceof Element && (n.matches('.sf-question__picture') || n.querySelector('.sf-question__picture'))) log.removed++;
        }
      }
    });
    observer.observe(root, { childList: true, subtree: true });
    const tick = () => {
      if (log.stop) return observer.disconnect();
      log.frames++;
      const dialog = document.querySelector('dialog.void-lightbox-viewer[open]');
      const opacity = dialog ? Number(getComputedStyle(dialog).opacity) : 0;
      log.minOpacity = Math.min(log.minOpacity, opacity);
      if (opacity < 0.999) log.dim++;
      requestAnimationFrame(tick);
    };
    requestAnimationFrame(tick);
    (window as unknown as { sfViewerWatch: typeof log }).sfViewerWatch = log;
  });
  return () =>
    page.evaluate(() => {
      const log = (window as unknown as { sfViewerWatch: ViewerWatch & { stop: boolean } }).sfViewerWatch;
      log.stop = true;
      return { frames: log.frames, dim: log.dim, minOpacity: log.minOpacity, removed: log.removed };
    });
}

test('pictures: an open viewer does not flash on live updates, nor when the question is answered', async ({ page }) => {
  const channel = await newChannel();
  const ids = await uploadPictures(page, channel, { 'red.png': [0xef, 0x44, 0x44], 'blue.png': [0x3b, 0x82, 0xf6] });
  const { id } = await ask(channel, {
    question: 'Which cover, live?',
    options: [{ label: 'Red', image: ids[0] }, { label: 'Blue', image: ids[1] }],
    attachment_ids: ids,
    for: [user('answerer')],
  });
  await open(page, channel, tokens().answerer);
  await expect(card(page).locator('.sf-question__picture img')).toHaveCount(2);
  await imageLoaded(card(page).locator('.sf-question__picture img').first());
  await card(page).getByRole('button', { name: /View image/ }).first().click();
  const viewer = page.getByRole('dialog', { name: 'Image viewer' });
  await expect(viewer).toBeVisible();
  await expect(page.locator('dialog.void-lightbox-viewer[open]')).toHaveCSS('opacity', '1');
  await settled(page);

  // A bystander's presence, a reaction to the question and a new message (#sharkfin#1507).
  let stop = await watchViewer(page);
  await request('set_state', { state: 'idle' }, tokens().bystander);
  await request('reaction_add', { message_id: id, emoji: '🎉' }, tokens().bystander);
  await request('send_message', { channel, body: 'a bystander speaks' }, tokens().bystander);
  await expect(page.locator('.sf-msg', { hasText: 'a bystander speaks' })).toHaveCount(1);
  await expect(page.locator('.sf-msg', { hasText: 'Which cover, live?' }).locator('void-reaction')).toHaveCount(1);
  await page.waitForTimeout(500);
  let log = await stop();
  expect(log.frames, 'frames watched').toBeGreaterThan(5);
  expect(log, 'the viewer stays fully shown and in place').toMatchObject({ dim: 0, minOpacity: 1, removed: 0 });

  // Answered from another window while the viewer is open: no flash; the card locks once it closes.
  stop = await watchViewer(page);
  await request('a2ui_respond', { message_id: id, choices: ['B'] }, tokens().answerer);
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  await page.waitForTimeout(500);
  log = await stop();
  expect(log, 'answered: the viewer stays fully shown and in place').toMatchObject({ dim: 0, minOpacity: 1, removed: 0 });
  await page.keyboard.press('Escape');
  await expect(viewer).toBeHidden();
  await expect(card(page)).toContainText('B: Blue (chosen)');
  await expect(option(page, 'A: Red')).toHaveCount(0);
  await expect(card(page).getByRole('status')).toContainText('You answered B: Blue');
});

// Voidable 0.36.1: moving an open overlay in the DOM must not replay its fade-in (#voidable#546).
test('pictures: an open viewer moved in the DOM stays fully shown and still closes', async ({ page }) => {
  const channel = await newChannel();
  const ids = await uploadPictures(page, channel, { 'red.png': [0xef, 0x44, 0x44], 'blue.png': [0x3b, 0x82, 0xf6] });
  await ask(channel, {
    question: 'Which cover, moved?',
    options: [{ label: 'Red', image: ids[0] }, { label: 'Blue', image: ids[1] }],
    attachment_ids: ids,
    for: [user('answerer')],
  });
  await open(page, channel, tokens().answerer);
  await expect(card(page).locator('.sf-question__picture img')).toHaveCount(2);
  await imageLoaded(card(page).locator('.sf-question__picture img').first());
  await card(page).getByRole('button', { name: /View image/ }).first().click();
  const viewer = page.getByRole('dialog', { name: 'Image viewer' });
  await expect(viewer).toBeVisible();
  await expect(page.locator('dialog.void-lightbox-viewer[open]')).toHaveCSS('opacity', '1');
  await settled(page);

  const stop = await watchViewer(page);
  // Reparent the open picture's host: out to a holder, then back to where it was.
  await page.evaluate(async () => {
    const host = document.querySelector('dialog.void-lightbox-viewer[open]')!.closest('void-image')!;
    const [parent, next] = [host.parentNode!, host.nextSibling];
    const holder = document.body.appendChild(document.createElement('div'));
    holder.append(host);
    for (let i = 0; i < 3; i++) await new Promise(requestAnimationFrame);
    parent.insertBefore(host, next);
    holder.remove();
  });
  await page.waitForTimeout(500);
  const log = await stop();
  expect(log.frames, 'frames watched').toBeGreaterThan(5);
  expect(log.dim, 'the moved viewer never fades in again').toBe(0);
  expect(log.minOpacity, 'the moved viewer never fades in again').toBe(1);
  await expect(viewer).toBeVisible();

  // It still closes as usual afterwards.
  await page.keyboard.press('Escape');
  await expect(viewer).toBeHidden();
  await expect(page.locator('dialog.void-lightbox-viewer[open]')).toHaveCount(0);
});

test('keyboard: Tab reaches an option and Enter answers; names for screen readers', async ({ page }) => {
  const channel = await newChannel();
  await ask(channel, { question: 'Keyboard?', options: [{ label: 'Yes' }, { label: 'No' }], for: [user('answerer')] });
  await open(page, channel, tokens().answerer);
  await expect(card(page).getByRole('group', { name: 'Question: Keyboard?' })).toBeVisible();
  await option(page, 'A: Yes').focus();
  await page.keyboard.press('Enter');
  await sendNow(page);
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  await expect(card(page).getByRole('status')).toContainText('A: Yes');
});

test('in the Scope mount: the card loads and answers', async ({ page }) => {
  const channel = await newChannel();
  await ask(channel, { question: 'From Scope?', options: [{ label: 'Yes' }, { label: 'No' }], for: [user('answerer')] });
  const errors = await openScopeHost(page, { token: tokens().answerer, channel });
  await expect(option(page, 'B: No')).toBeVisible();
  await option(page, 'B: No').click();
  await sendNow(page);
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  expect(errors).toEqual([]);
});

// Long option labels wrap inside the card instead of running past its border (#sharkfin#1460, #voidable#412).
const LONG =
  'Ship the release only after @workfort/very-long-package-name-for-overflow-check passes on every platform, then announce it in the release notes and tell Scope';

/** Every button and checkbox in the card's surface stays inside the card's box. */
async function staysInside(page: Page, what: string): Promise<void> {
  const surface = card(page).locator('void-a2ui-surface');
  const box = await card(page).boundingBox();
  expect(box, `${what}: card`).not.toBeNull();
  const controls = surface.locator('void-button, void-checkbox');
  expect(await controls.count(), `${what}: controls`).toBeGreaterThan(0);
  for (const control of await controls.all()) {
    const b = await control.boundingBox();
    if (!b) continue;
    const name = (await control.textContent())?.trim().slice(0, 40);
    expect(b.x + b.width, `${what}: "${name}" right edge inside the card`).toBeLessThanOrEqual(box!.x + box!.width + 1);
    expect(b.x, `${what}: "${name}" left edge inside the card`).toBeGreaterThanOrEqual(box!.x - 1);
  }
}

/** The long option button is taller than the short one (it wrapped) and hides no text past its edge. */
async function longWraps(page: Page): Promise<void> {
  const longBox = (await card(page).locator('void-button').filter({ hasText: LONG }).boundingBox())!;
  const shortBox = (await card(page).locator('void-button').filter({ hasText: 'B: Wait' }).boundingBox())!;
  expect(longBox.height, 'the long option wraps onto more lines').toBeGreaterThan(shortBox.height + 4);
  const [scroll, client] = await card(page)
    .locator('void-button')
    .filter({ hasText: LONG })
    .evaluate((el) => [el.scrollWidth, el.clientWidth]);
  expect(scroll, 'no text hidden past the button').toBeLessThanOrEqual(client + 1);
}

for (const width of [1280, 700, 375]) {
  test(`long options wrap inside the card at ${width}px: one, several and pictures`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const channel = await newChannel();
    await ask(channel, {
      question: 'Which release plan?',
      options: [{ label: LONG }, { label: 'Wait' }],
      other: true,
      for: [user('answerer')],
    });
    await open(page, channel, tokens().answerer);
    const long = option(page, `A: ${LONG}`);
    await expect(long).toBeVisible();
    await settled(page);
    await staysInside(page, 'one');
    await longWraps(page);
    await shot(page, `long-one-${width}`);

    await ask(channel, { question: 'Which plans?', options: [{ label: LONG }, { label: 'Wait' }], multi: true, for: [user('answerer')] });
    await expect(card(page).getByRole('checkbox', { name: `A: ${LONG}` })).toBeVisible();
    await settled(page);
    await staysInside(page, 'several');
    await shot(page, `long-multi-${width}`);

    await page.goto('about:blank');
    const { daemonAddr } = getConfig();
    const f = await png(page, 'cover.png', 640, 400, 'rgb(59,130,246)');
    const res = await fetch(`http://${daemonAddr}/api/v1/channels/${channel}/attachments?filename=cover.png`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${tokens().asker}`, 'Content-Type': 'image/png' },
      body: new Uint8Array(f.buffer),
    });
    expect(res.ok).toBe(true);
    const id = ((await res.json()) as { attachment: { id: string } }).attachment.id;
    await ask(channel, { question: 'Which cover?', options: [{ label: LONG, image: id }, { label: 'Wait' }], attachment_ids: [id], for: [user('answerer')] });
    await open(page, channel, tokens().answerer);
    await expect(option(page, `A: ${LONG}`)).toBeVisible();
    await imageLoaded(card(page).locator('.sf-question__picture img').first());
    await settled(page);
    await staysInside(page, 'pictures');
    await shot(page, `long-pictures-${width}`);
  });
}

// In Scope, the host's @voidable/theme loads before the remote's lazy @voidable/a2ui/styles.css: the wrapping
// rules must still win through the shared cascade layers (#voidable#412).
for (const width of [1280, 375]) {
  test(`in the Scope mount: long options wrap inside the card at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const channel = await newChannel();
    await ask(channel, {
      question: 'Which release plan?',
      options: [{ label: LONG }, { label: 'Wait' }],
      other: true,
      for: [user('answerer')],
    });
    const errors = await openScopeHost(page, { token: tokens().answerer, channel });
    await expect(option(page, `A: ${LONG}`)).toBeVisible();
    await settled(page);
    await staysInside(page, 'scope one');
    await longWraps(page);
    await shot(page, `scope-long-one-${width}`);

    await ask(channel, { question: 'Which plans?', options: [{ label: LONG }, { label: 'Wait' }], multi: true, for: [user('answerer')] });
    await expect(card(page).getByRole('checkbox', { name: `A: ${LONG}` })).toBeVisible();
    await settled(page);
    await staysInside(page, 'scope several');
    await shot(page, `scope-long-multi-${width}`);
    expect(errors).toEqual([]);
  });
}

// Picture options sit in shared grid tracks: A and C, B and D line up, each picture fills its column, and a narrow
// window shows one column (#voidable#506, #voidable#493).
const GRID_OPTIONS = [
  { label: 'Red', file: 'red.png', rgb: [0xef, 0x44, 0x44] },
  { label: 'Blue, the calmer cover with the long tagline under the title', file: 'blue.png', rgb: [0x3b, 0x82, 0xf6] },
  { label: 'Green with the logo moved to the corner', file: 'green.png', rgb: [0x22, 0xc5, 0x5e] },
  { label: 'Gold', file: 'gold.png', rgb: [0xea, 0xb3, 0x08] },
] as const;

async function askGrid(page: Page, channel: string, extra: Record<string, unknown>): Promise<{ id: number }> {
  const ids = await uploadPictures(page, channel, Object.fromEntries(GRID_OPTIONS.map((o) => [o.file, o.rgb])));
  return ask(channel, {
    question: 'Which cover goes on the release page?',
    options: GRID_OPTIONS.map((o, i) => ({ label: o.label, image: ids[i] })),
    attachment_ids: ids,
    for: [user('answerer')],
    ...extra,
  });
}

type Box = { x: number; y: number; width: number; height: number };

/** Each option's cell (the column holding its picture and its control) and its picture, in option order. */
async function optionCells(page: Page): Promise<Array<{ cell: Box; picture: Box }>> {
  const pics = card(page).locator('.sf-question__picture');
  await expect(pics).toHaveCount(GRID_OPTIONS.length);
  for (const img of await card(page).locator('.sf-question__picture img').all()) await imageLoaded(img);
  await settled(page);
  return pics.evaluateAll((els) =>
    els.map((el) => {
      const cell = el.closest('.void-a2ui-column')!.getBoundingClientRect();
      const picture = el.getBoundingClientRect();
      const box = (r: DOMRect) => ({ x: r.x, y: r.y, width: r.width, height: r.height });
      return { cell: box(cell), picture: box(picture) };
    }),
  );
}

/** Two aligned columns (wide) or one (narrow); pictures fill their column; nothing runs past the card. */
async function alignedGrid(page: Page, what: string, columns: 1 | 2): Promise<void> {
  const cells = await optionCells(page);
  const box = (await card(page).boundingBox())!;
  const near = (a: number, b: number) => Math.abs(a - b) <= 1;
  for (const [i, { cell, picture }] of cells.entries()) {
    const id = String.fromCharCode(65 + i);
    expect(near(picture.x, cell.x) && near(picture.width, cell.width), `${what}: ${id} picture fills its column (${JSON.stringify({ cell, picture })})`).toBe(true);
    expect(cell.x + cell.width, `${what}: ${id} inside the card`).toBeLessThanOrEqual(box.x + box.width + 1);
    expect(cell.x, `${what}: ${id} inside the card`).toBeGreaterThanOrEqual(box.x - 1);
  }
  const [a, b, c, d] = cells.map((x) => x.cell) as [Box, Box, Box, Box];
  if (columns === 2) {
    expect(near(a.y, b.y), `${what}: A and B on one row`).toBe(true);
    expect(near(c.y, d.y), `${what}: C and D on one row`).toBe(true);
    expect(c.y, `${what}: C below A`).toBeGreaterThan(a.y + a.height - 1);
    expect([c.x, c.width], `${what}: C lines up with A`).toEqual([expect.closeTo(a.x, 0), expect.closeTo(a.width, 0)]);
    expect([d.x, d.width], `${what}: D lines up with B`).toEqual([expect.closeTo(b.x, 0), expect.closeTo(b.width, 0)]);
    expect(near(a.width, b.width), `${what}: both columns as wide`).toBe(true);
  } else {
    for (const [i, cell] of [b, c, d].entries()) {
      expect([cell.x, cell.width], `${what}: ${String.fromCharCode(66 + i)} in the one column`).toEqual([
        expect.closeTo(a.x, 0),
        expect.closeTo(a.width, 0),
      ]);
    }
  }
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(overflow, `${what}: no sideways scroll`).toBeLessThanOrEqual(0);
}

/** The grid at desktop width (two columns) and at a phone's (one). */
async function bothWidths(page: Page, what: string): Promise<void> {
  const size = page.viewportSize()!;
  await page.setViewportSize({ width: 1280, height: 900 });
  await alignedGrid(page, `${what} 1280px`, 2);
  await page.setViewportSize({ width: 375, height: 900 });
  await alignedGrid(page, `${what} 375px`, 1);
  await page.setViewportSize(size);
}

test('pictures: options line up in shared columns, open, several and answered', async ({ page }) => {
  // Alerts not yet allowed (WebKit's default): the nav bar shows Enable alerts and must still fit a phone's width.
  await page.addInitScript(() => {
    if ('Notification' in window) Object.defineProperty(Notification, 'permission', { get: () => 'default' });
  });
  await page.setViewportSize({ width: 1280, height: 900 });
  const channel = await newChannel();
  await askGrid(page, channel, { other: true });
  await open(page, channel, tokens().answerer);
  await expect(option(page, 'A: Red')).toBeVisible();
  await bothWidths(page, 'open');
  await shot(page, 'grid-open');
  // The send arrow sits inside the field, at its end.
  const [field, send] = [await card(page).getByRole('textbox', { name: 'Or write your own answer' }).boundingBox(), await card(page).getByRole('button', { name: 'Send' }).boundingBox()];
  expect(send!.y, 'the arrow inside the field').toBeGreaterThan(field!.y);
  expect(send!.y + send!.height).toBeLessThan(field!.y + field!.height);
  expect(field!.x + field!.width - (send!.x + send!.width), 'at its end').toBeGreaterThan(0);
  expect(field!.x + field!.width - (send!.x + send!.width)).toBeLessThan(12);

  await option(page, 'C: Green with the logo moved to the corner').click();
  await sendNow(page);
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  await card(page).getByRole('button', { name: 'Details' }).click();
  await expect(card(page)).toContainText('C: Green with the logo moved to the corner (chosen)');
  await bothWidths(page, 'answered');
  await shot(page, 'grid-answered');

  await askGrid(page, channel, { multi: true });
  await open(page, channel, tokens().answerer);
  await expect(card(page).getByRole('checkbox', { name: 'A: Red' })).toBeVisible();
  await bothWidths(page, 'several');
  await shot(page, 'grid-multi');
  await card(page).getByRole('checkbox', { name: 'A: Red' }).click();
  await card(page).getByRole('checkbox', { name: 'D: Gold' }).click();
  await card(page).getByRole('button', { name: 'Submit' }).click();
  await expect(card(page).getByRole('status')).toContainText('A: Red, D: Gold');
});

test('in the Scope mount: picture options line up in shared columns', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  const channel = await newChannel();
  await askGrid(page, channel, {});
  const errors = await openScopeHost(page, { token: tokens().answerer, channel });
  await expect(option(page, 'A: Red')).toBeVisible();
  await bothWidths(page, 'scope');
  await shot(page, 'scope-grid-open');
  expect(errors).toEqual([]);
});

// Markdown in questions and options, formatted like messages instead of raw backticks (#sharkfin#1460).
const mdQuestion = (channel: string) =>
  `Ship \`@workfort/proto\` **now** or _later_? See [the notes](https://example.com/notes), #${channel}#1, #${channel}, @${user('answerer')} before 2026-12-20T09:00:00Z.`;
const mdOptions = (channel: string) => [
  { label: 'Ship `@workfort/proto` **first**' },
  { label: `Read [the notes](https://example.com/x) in #${channel}` },
  { label: `Ask @${user('bystander')} after 2026-12-20T09:00:00Z` },
];
const optA = 'A: Ship @workfort/proto first';

/** The card's text has no raw Markdown left in it. */
async function noRawMarkdown(page: Page): Promise<void> {
  const text = (await card(page).locator('.sf-question__surface').textContent()) ?? '';
  expect(text).not.toContain('`');
  expect(text).not.toContain('**');
  expect(text).not.toContain('](');
}

/** Option buttons and checkboxes hold no link or button of their own. */
async function noNestedControls(page: Page): Promise<void> {
  const nested = await card(page)
    .locator('void-button, void-checkbox')
    .evaluateAll((els) => els.flatMap((el) => [...el.querySelectorAll('a, button, [tabindex]:not([data-void-chrome])')].map((n) => n.outerHTML)));
  expect(nested).toEqual([]);
}

test('markdown: the question and options are formatted; links work; a formatted option still answers', async ({ page }) => {
  const channel = await newChannel();
  // A normal message with the same Markdown, for comparison (and the target of #channel#1).
  await request('send_message', { channel, body: mdQuestion(channel) }, tokens().asker);
  await ask(channel, { question: mdQuestion(channel), options: mdOptions(channel), other: true, for: [user('answerer')] });
  await open(page, channel, tokens().answerer);
  await expect(option(page, optA)).toBeVisible();

  const q = card(page).locator('.sf-question__surface p.void-a2ui-text').first();
  await expect(q.locator('code')).toHaveText('@workfort/proto');
  await expect(q.locator('strong')).toHaveText('now');
  await expect(q.locator('em')).toHaveText('later');
  await expect(q.locator('a[href="https://example.com/notes"]')).toHaveText('the notes');
  await expect(q.locator('.sf-channel-ref--link', { hasText: `#${channel}#1` })).toBeVisible();
  await expect(q.locator('.sf-channel-ref', { hasText: new RegExp(`^#${channel}$`) })).toBeVisible();
  await expect(q.locator('.sf-mention', { hasText: `@${user('answerer')}` })).toBeVisible();
  await expect(q.locator('time.sf-timestamp')).toHaveAttribute('datetime', '2026-12-20T09:00:00Z');
  await expect(option(page, optA).locator('code')).toHaveText('@workfort/proto');
  await expect(option(page, optA).locator('strong')).toHaveText('first');
  await expect(option(page, /^B: Read the notes in/).locator('.sf-channel-ref')).toHaveText(`#${channel}`);
  await expect(option(page, /^C: Ask/).locator('.sf-mention')).toHaveText(`@${user('bystander')}`);
  await expect(option(page, /^C: Ask/).locator('time.sf-timestamp')).toBeVisible();
  await noRawMarkdown(page);
  await noNestedControls(page);
  // The chip matches a message's inline code.
  const chip = (l: Locator) => l.evaluate((el) => { const s = getComputedStyle(el); return [s.fontFamily, s.borderTopStyle, s.backgroundColor]; });
  const msgCode = page.locator('.sf-msg__text code').first();
  expect(await chip(q.locator('code'))).toEqual(await chip(msgCode));
  await shot(page, 'markdown-open', page.locator('.sf-messages-wrap'));

  // A #channel#seq link in the question jumps to that message and does not answer.
  await q.locator('.sf-channel-ref--link', { hasText: `#${channel}#1` }).click();
  await expect(page.locator('.sf-msg--highlighted')).toHaveCount(1);
  await expect(card(page)).toHaveAttribute('data-question-state', 'open');

  // Clicking the formatted text inside an option button answers with that option.
  await option(page, optA).locator('code').click();
  await sendNow(page);
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  const status = card(page).getByRole('status');
  await expect(status).toContainText(optA);
  await expect(status.locator('code')).toHaveText('@workfort/proto');
  await expect(card(page).locator('.sf-question__surface code').first()).toBeVisible();
  await card(page).getByRole('button', { name: 'Details' }).click();
  await expect(card(page)).toContainText('(chosen)');
  await noRawMarkdown(page);
  await shot(page, 'markdown-answered', page.locator('.sf-messages-wrap'));
});

test('markdown: several (checkboxes) and read-only cards are formatted', async ({ page, browser }) => {
  const channel = await newChannel();
  await ask(channel, { question: mdQuestion(channel), options: mdOptions(channel), multi: true, for: [user('answerer')] });
  await open(page, channel, tokens().answerer);
  const box = card(page).getByRole('checkbox', { name: optA });
  await expect(box).toBeVisible();
  await expect(card(page).locator('void-checkbox code').first()).toHaveText('@workfort/proto');
  await noRawMarkdown(page);
  await noNestedControls(page);
  await shot(page, 'markdown-multi');
  await card(page).locator('void-checkbox code').first().click();
  await expect(box).toBeChecked();
  await card(page).getByRole('button', { name: 'Submit' }).click();
  await expect(card(page).getByRole('status')).toContainText(optA);

  const other = await browser.newPage();
  await ask(channel, { question: mdQuestion(channel), options: mdOptions(channel), for: [user('answerer')] });
  await open(other, channel, tokens().bystander);
  await expect(card(other)).toHaveAttribute('data-question-state', 'readonly');
  await expect(card(other).locator('.sf-question__surface code')).toHaveCount(2);
  await noRawMarkdown(other);
  await shot(other, 'markdown-readonly');
  await other.close();
});

test('markdown: unsafe links and raw HTML stay inert', async ({ page }) => {
  const dialogs: string[] = [];
  page.on('dialog', (d) => {
    dialogs.push(d.message());
    void d.dismiss();
  });
  const channel = await newChannel();
  await ask(channel, {
    question: 'Click [me](javascript:alert(1)) or [data](data:text/html,<script>alert(2)</script>) <img src=x onerror="window.__xss=1"> <script>window.__xss=2</script>',
    options: [{ label: '[go](javascript:alert(3)) <img src=x onerror="window.__xss=3">' }, { label: 'Fine' }],
    for: [user('answerer')],
  });
  await open(page, channel, tokens().answerer);
  await expect(option(page, 'B: Fine')).toBeVisible();
  const surface = card(page).locator('.sf-question__surface');
  await expect(surface.locator('img, script')).toHaveCount(0);
  for (const href of await surface.locator('a').evaluateAll((as) => as.map((a) => a.getAttribute('href') ?? ''))) {
    expect(href).not.toMatch(/^\s*(javascript|data):/i);
  }
  // Shown as text, not run: the raw HTML reads as written.
  await expect(surface.locator('p.void-a2ui-text').first()).toContainText('<img src=x');
  await surface.locator('p.void-a2ui-text').first().click();
  await option(page, /^A:/).click();
  await sendNow(page);
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  expect(await page.evaluate(() => (window as unknown as { __xss?: number }).__xss)).toBeUndefined();
  expect(dialogs).toEqual([]);
});

test('markdown: in the Scope mount the card is formatted and answers', async ({ page }) => {
  const channel = await newChannel();
  await ask(channel, { question: mdQuestion(channel), options: mdOptions(channel), for: [user('answerer')] });
  const errors = await openScopeHost(page, { token: tokens().answerer, channel });
  await expect(option(page, optA)).toBeVisible();
  await expect(card(page).locator('.sf-question__surface p.void-a2ui-text code').first()).toHaveText('@workfort/proto');
  await expect(option(page, optA).locator('code')).toHaveText('@workfort/proto');
  await noRawMarkdown(page);
  await noNestedControls(page);
  await option(page, optA).locator('code').click();
  await sendNow(page);
  await expect(card(page)).toHaveAttribute('data-question-state', 'answered');
  await expect(card(page).getByRole('status').locator('code')).toHaveText('@workfort/proto');
  expect(errors).toEqual([]);
});

// Option buttons fill their column, so a short option is as wide as a long one that wraps (#sharkfin#1593).
interface OptionBox {
  name: string;
  width: number;
  right: number;
  column: number;
  columnRight: number;
}

/** Each option button's box and the box of the column it sits in. */
async function optionBoxes(page: Page): Promise<OptionBox[]> {
  const buttons = card(page).locator('void-button').filter({ hasText: /^\s*[A-Z]: / });
  expect(await buttons.count(), 'option buttons').toBeGreaterThan(1);
  return Promise.all(
    (await buttons.all()).map((b) =>
      b.evaluate((el) => {
        const r = el.getBoundingClientRect();
        const c = el.closest('.void-a2ui-column')!.getBoundingClientRect();
        return { name: el.textContent!.trim().slice(0, 24), width: r.width, right: r.right, column: c.width, columnRight: c.right };
      }),
    ),
  );
}

function sameWidth(boxes: OptionBox[], what: string, columnsMatch = true): void {
  const [first] = boxes;
  for (const b of boxes) {
    expect(Math.abs(b.width - b.column), `${what}: "${b.name}" fills its column (${b.width} of ${b.column})`).toBeLessThanOrEqual(1);
    expect(Math.abs(b.right - b.columnRight), `${what}: "${b.name}" right edge on its column's`).toBeLessThanOrEqual(1);
    if (!columnsMatch) continue;
    expect(Math.abs(b.width - first!.width), `${what}: "${b.name}" as wide as "${first!.name}"`).toBeLessThanOrEqual(1);
    expect(Math.abs(b.right - first!.right), `${what}: "${b.name}" right edge lines up`).toBeLessThanOrEqual(1);
  }
}

const MIXED = [
  { label: 'Ship it' },
  { label: 'Bundle the A2UI work with the next Voidable release once Scope has picked it up and the lockstep check passes' },
  { label: 'Wait a week for the WebKit runners to come back, then ship both the web and desktop builds together' },
  { label: 'Hold the release until every Lead has confirmed the rollout plan in their own channel and on the board' },
];

for (const width of [1280, 375]) {
  test(`option buttons share one full width at ${width}px: mixed, short; Send and Submit keep theirs`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const channel = await newChannel();
    await ask(channel, { question: 'Which release plan, mixed?', options: MIXED, other: true, for: [user('answerer')] });
    await open(page, channel, tokens().answerer);
    await expect(option(page, 'A: Ship it')).toBeVisible();
    await settled(page);
    sameWidth(await optionBoxes(page), 'mixed');
    await staysInside(page, 'mixed');
    // Send keeps its own width inside the Other field.
    const send = card(page).getByRole('button', { name: 'Send', exact: true });
    const [sendBox, otherBox] = await send.evaluate((el) => {
      const field = el.closest('.sf-question__own')!;
      return [el.getBoundingClientRect().width, field.getBoundingClientRect().width];
    });
    expect(sendBox, 'Send narrower than the Other field').toBeLessThan(otherBox / 2);
    const optionWidth = (await optionBoxes(page))[0]!.width;
    expect(sendBox, 'Send not stretched like an option').toBeLessThan(optionWidth / 2);
    await shot(page, `uniform-mixed-${width}`);

    await ask(channel, { question: 'Ready, short?', options: [{ label: 'Yes' }, { label: 'No' }, { label: 'Later' }], for: [user('answerer')] });
    await expect(option(page, 'C: Later')).toBeVisible();
    await settled(page);
    const short = await optionBoxes(page);
    sameWidth(short, 'short');
    const cardBox = (await card(page).boundingBox())!;
    expect(short[0]!.width, 'short options fill the card, not their text').toBeGreaterThan(cardBox.width / 2);
    await shot(page, `uniform-short-${width}`);

    await ask(channel, { question: 'Which platforms, several?', options: [{ label: 'Linux' }, { label: 'macOS' }], multi: true, for: [user('answerer')] });
    await expect(card(page).getByRole('checkbox', { name: 'A: Linux' })).toBeVisible();
    await settled(page);
    const submit = card(page).locator('void-button').filter({ hasText: /^\s*Submit\s*$/ });
    const [submitWidth, bodyWidth] = await submit.evaluate((el) => [
      el.getBoundingClientRect().width,
      el.closest('.void-a2ui-column')!.getBoundingClientRect().width,
    ]);
    expect(submitWidth, 'Submit keeps its own width').toBeLessThan(bodyWidth / 2);
    await shot(page, `uniform-multi-${width}`);
  });
}

test('in the Scope mount: option buttons share one full width', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  const channel = await newChannel();
  await ask(channel, { question: 'Which release plan, in Scope?', options: MIXED, for: [user('answerer')] });
  const errors = await openScopeHost(page, { token: tokens().answerer, channel });
  await expect(option(page, 'A: Ship it')).toBeVisible();
  await settled(page);
  sameWidth(await optionBoxes(page), 'scope mixed');
  expect(errors).toEqual([]);
});

test('pictures: each option button fills its own column', async ({ page }) => {
  const channel = await newChannel();
  const ids = await uploadPictures(page, channel, { 'red.png': [0xef, 0x44, 0x44], 'blue.png': [0x3b, 0x82, 0xf6] });
  await ask(channel, {
    question: 'Which cover, wide?',
    options: [{ label: 'Red', image: ids[0] }, { label: 'Blue, the one from the second round of mock-ups', image: ids[1] }],
    attachment_ids: ids,
    for: [user('answerer')],
  });
  await open(page, channel, tokens().answerer);
  await imageLoaded(card(page).locator('.sf-question__picture img').first());
  await settled(page);
  sameWidth(await optionBoxes(page), 'pictures', false);
  await staysInside(page, 'pictures');
  await shot(page, 'uniform-pictures');
});

for (const view of ['channel', 'decisions'] as const) {
  test(`a new build does not reload Chat while the focus is in an empty notes field (${view})`, async ({ page }) => {
    const channel = await newChannel();
    const question = `Notes before the reload, ${view}?`;
    await ask(channel, { question, options: [{ label: 'Yes' }, { label: 'No' }], other: true, for: [user('answerer')] });
    let build = 'build-1';
    await page.route('**/ui/health', (route) => route.fulfill({ json: { version: 'v0.0.1', ui_hash: build } }));
    const probed = page.waitForResponse('**/ui/health');
    await open(page, channel, tokens().answerer);
    await probed;
    if (view === 'decisions') {
      await page.locator('.sf-sidebar__decisions-item:visible').click();
      await expect(page.locator('.sf-decisions')).toBeVisible();
    }

    const notes = page.locator('.sf-question', { hasText: question }).getByRole('textbox', { name: 'Or write your own answer' });
    await notes.click();
    await expect(notes).toBeFocused();
    build = 'build-2';
    await page.evaluate(() => {
      (window as unknown as { firstLoad: boolean }).firstLoad = true;
      // Past the time between two checks for a new build.
      const now = Date.now;
      Date.now = () => now() + 120_000;
      window.dispatchEvent(new Event('focus'));
    });
    await expect(page.getByText('A new version of Chat is ready.')).toBeVisible();
    // Longer than the 2 s between two attempts to reload.
    await page.waitForTimeout(2_500);
    expect(await page.evaluate(() => 'firstLoad' in window)).toBe(true);
    await expect(notes).toBeFocused();

    const reloaded = page.waitForEvent('load');
    await notes.blur();
    await reloaded;
    expect(await page.evaluate(() => 'firstLoad' in window)).toBe(false);
  });
}

interface ControlBox {
  top: number;
  bottom: number;
  left: number;
  /** Its label as drawn. */
  text: { top: number; bottom: number };
}

/** The boxes of a card's option controls (buttons, or checkboxes when it takes several), in option order. */
async function controlBoxes(page: Page, tag: 'void-button' | 'void-checkbox'): Promise<ControlBox[]> {
  for (const img of await card(page).locator('.sf-question__picture img').all()) await imageLoaded(img);
  await settled(page);
  return card(page)
    .locator(`.sf-question__options ${tag}`)
    .filter({ hasText: /^\s*[A-Z]: / })
    .evaluateAll((els) =>
      els.map((el) => {
        const r = el.getBoundingClientRect();
        // The lines of the label's text, without the control's own padding or box.
        const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
        const lines: DOMRect[] = [];
        for (let n = walker.nextNode(); n; n = walker.nextNode()) {
          if (!n.textContent!.trim()) continue;
          const range = document.createRange();
          range.selectNodeContents(n);
          lines.push(...range.getClientRects());
        }
        const text = { top: Math.min(...lines.map((l) => l.top)), bottom: Math.max(...lines.map((l) => l.bottom)) };
        return { top: r.top, bottom: r.bottom, left: r.left, text };
      }),
    );
}

// Only some options with a picture: the controls of a row still line up (#workfort-design#1121).
for (const [kind, tag, extra] of [
  ['one answer', 'void-button', {}],
  ['several', 'void-checkbox', { multi: true }],
  ['checklist', 'void-checkbox', { checklist: true }],
] as const) {
  test(`pictures on some options only: the controls share one line, ${kind}`, async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 900 });
    const channel = await newChannel();
    // Each row has one picture, on its first option and then on its second. Few uploads: they are rate limited.
    const ids = await uploadPictures(page, channel, { 'red.png': [0xef, 0x44, 0x44], 'gold.png': [0xea, 0xb3, 0x08] }, tokens().layoutAsker);
    await ask(channel, {
      question: 'Which cover, some without a picture?',
      options: [{ label: 'Red', image: ids[0] }, { label: 'None' }, { label: 'Later' }, { label: 'Gold', image: ids[1] }],
      attachment_ids: ids,
      for: [user('answerer')],
      ...extra,
    }, tokens().layoutAsker);
    await open(page, channel, tokens().answerer);
    await expect(card(page).locator('.sf-question__picture img')).toHaveCount(2);
    const boxes = await controlBoxes(page, tag);
    expect(boxes, 'one control per option').toHaveLength(4);
    const pictures = card(page).locator('.sf-question__picture');
    for (const row of [0, 1]) {
      const [left, right] = [boxes[row * 2]!, boxes[row * 2 + 1]!];
      expect(right.left, `row ${row}: side by side`).toBeGreaterThan(left.left);
      expect(Math.abs(left.top - right.top), `row ${row}: tops line up`).toBeLessThanOrEqual(1);
      expect(Math.abs(left.bottom - right.bottom), `row ${row}: bottoms line up`).toBeLessThanOrEqual(1);
      const picture = (await pictures.nth(row).boundingBox())!;
      expect(left.top, `row ${row}: controls below the picture`).toBeGreaterThanOrEqual(picture.y + picture.height - 1);
    }
    await shot(page, `some-pictures-${kind.replace(' ', '-')}`);
  });
}

// Both options with a picture, one label on two lines and the other on one (#workfort-design#1156).
for (const [kind, tag, extra] of [
  ['one answer', 'void-button', {}],
  ['several', 'void-checkbox', { multi: true }],
  ['checklist', 'void-checkbox', { checklist: true }],
] as const) {
  test(`pictures: a label on two lines beside one on one line lines up, ${kind}`, async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 900 });
    const channel = await newChannel();
    const ids = await uploadPictures(page, channel, { 'red.png': [0xef, 0x44, 0x44], 'blue.png': [0x3b, 0x82, 0xf6] }, tokens().layoutAsker);
    await ask(channel, {
      question: 'Which cover, one with a long label?',
      options: [{ label: 'Red', image: ids[0] }, { label: GRID_OPTIONS[1].label, image: ids[1] }],
      attachment_ids: ids,
      for: [user('answerer')],
      ...extra,
    }, tokens().layoutAsker);
    await open(page, channel, tokens().answerer);
    await expect(card(page).locator('.sf-question__picture img')).toHaveCount(2);
    const boxes = await controlBoxes(page, tag);
    expect(boxes, 'one control per option').toHaveLength(2);
    const [short, long] = [boxes[0]!, boxes[1]!];
    expect(long.left, 'side by side').toBeGreaterThan(short.left);
    // The options' grid starts above their pictures, over the end of the question: that stays clickable.
    const covered = await card(page)
      .locator('.sf-question__options')
      .evaluate((grid) => {
        const r = grid.getBoundingClientRect();
        const hit = document.elementFromPoint(r.left + 20, r.top + 2);
        return !hit || grid.contains(hit);
      });
    expect(covered, 'the grid takes no clicks over the question').toBe(false);
    expect(long.text.bottom - long.text.top, 'one label wraps').toBeGreaterThan((short.text.bottom - short.text.top) * 1.5);
    expect(Math.abs(short.top - long.top), 'tops line up').toBeLessThanOrEqual(1);
    const pictures = await card(page)
      .locator('.sf-question__picture')
      .evaluateAll((els) => els.map((el) => el.getBoundingClientRect().bottom));
    const gaps = [short.top - pictures[0]!, long.top - pictures[1]!] as const;
    expect(gaps[0], 'below the picture').toBeGreaterThan(0);
    expect(Math.abs(gaps[0] - gaps[1]), 'same gap below the pictures').toBeLessThanOrEqual(1);
    if (tag === 'void-button') {
      expect(Math.abs(short.bottom - long.bottom), 'bottoms line up').toBeLessThanOrEqual(1);
      const middle = (b: { top: number; bottom: number }) => (b.top + b.bottom) / 2;
      expect(Math.abs(middle(short.text) - middle(short)), 'short label in the middle of its button').toBeLessThanOrEqual(1.5);
    } else {
      const marks = await card(page)
        .locator('.sf-question__options .void-checkbox-box')
        .evaluateAll((els) => els.map((el) => el.getBoundingClientRect().top));
      expect(marks, 'one box per option').toHaveLength(2);
      expect(Math.abs(marks[0]! - marks[1]!), 'boxes line up').toBeLessThanOrEqual(1);
    }
    await shot(page, `two-line-label-${kind.replace(' ', '-')}`);
  });
}
