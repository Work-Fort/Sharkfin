// The structured decision card in Chat and in Decisions: notes, the outcome that the asker adds, who may answer, and
// the gallery. With DECISIONS_SHOTS_DIR set, also screenshots, dark and light, at 1440x900 and on a phone.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { imageLoaded, png, request, type TestFile } from './files';
import { getConfig } from './scope-host';

const SHOTS = process.env.DECISIONS_SHOTS_DIR;
const VIEWPORTS = { desktop: { width: 1440, height: 900 }, phone: { width: 390, height: 844 } };

const me = () => getConfig().superAdminToken;
const asker = () => getConfig().aliceToken;
const api = (path: string, token: string, init: RequestInit = {}) =>
  fetch(`http://${getConfig().daemonAddr}/api/v1/${path}`, { ...init, headers: { Authorization: `Bearer ${token}`, ...init.headers } });

async function shots(page: Page, name: string, card: Locator): Promise<void> {
  const before = page.viewportSize()!;
  for (const [vp, size] of Object.entries(VIEWPORTS)) {
    await page.setViewportSize(size);
    await card.evaluate((el) => el.scrollIntoView({ block: 'center' }));
    const box = await card.evaluate((el) => ({ inner: el.scrollWidth, outer: el.clientWidth }));
    expect(box.inner, `${name} ${vp} overflows`).toBeLessThanOrEqual(box.outer);
    // The steps stay in one row, also on a phone.
    const rows = await card.locator('.sf-decision__step').evaluateAll((els) => new Set(els.map((el) => Math.round(el.getBoundingClientRect().top))).size);
    expect(rows, `${name} ${vp} steps`).toBe(1);
    if (!SHOTS) continue;
    mkdirSync(SHOTS, { recursive: true });
    for (const theme of ['dark', 'light']) {
      await page.evaluate((t) => {
        document.documentElement.dataset.theme = t;
      }, theme);
      await page.mouse.move(0, 0);
      await page.waitForTimeout(300);
      await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${vp}-${theme}.png` });
    }
  }
  await page.setViewportSize(before);
}

async function upload(channel: string, f: TestFile): Promise<string> {
  const res = await api(`channels/${channel}/attachments?filename=${f.name}`, asker(), {
    method: 'POST',
    headers: { 'Content-Type': f.mimeType },
    body: new Uint8Array(f.buffer),
  });
  expect(res.ok).toBe(true);
  return ((await res.json()) as { attachment: { id: string } }).attachment.id;
}

/** A drawing of a form, wide like the ones in real reviews. */
async function formPicture(page: Page): Promise<TestFile> {
  const data = await page.evaluate(() => {
    const canvas = Object.assign(document.createElement('canvas'), { width: 1200, height: 480 });
    const ctx = canvas.getContext('2d')!;
    ctx.fillStyle = '#1c1d1f';
    ctx.fillRect(0, 0, 1200, 480);
    ['The form', 'With mistakes', 'On a phone'].forEach((name, i) => {
      const x = 30 + i * 390;
      ctx.fillStyle = '#000';
      ctx.fillRect(x, 60, 360, 390);
      ctx.fillStyle = '#fff';
      ctx.font = 'bold 20px sans-serif';
      ctx.fillText(name, x, 40);
      ctx.fillText('Book a seat', x + 20, 100);
      ctx.font = '16px sans-serif';
      ['Name', 'Contact address', 'Booking code'].forEach((label, j) => {
        ctx.fillText(label, x + 20, 140 + j * 90);
        ctx.strokeStyle = i ? '#ef4444' : '#666';
        ctx.strokeRect(x + 20, 152 + j * 90, 320, 36);
      });
    });
    return canvas.toDataURL('image/png').split(',')[1]!;
  });
  return { name: 'form.png', mimeType: 'image/png', buffer: Buffer.from(data, 'base64') };
}

const TITLE = 'Show what is wrong below each field';
const QUESTION = 'Should every wrong field in a form say below it what is wrong?';
const card = (page: Page, text: string) => page.locator('.sf-decision', { hasText: text });
const button = (c: Locator, label: string) => c.locator('void-button', { hasText: label });

/** A channel with the asker in it, and a way to ask there. */
async function setup(name: string) {
  const channel = `${name}-${Date.now().toString(36)}`;
  await request('channel_create', { name: channel, public: true }, me());
  await request('channel_join', { channel }, asker());
  const ask = (more: { title?: string; for?: string[]; attachment_ids?: string[] } = {}): Promise<{ id: number }> =>
    request(
      'ask',
      {
        channel,
        question: QUESTION,
        for: more.for ?? ['overseer'],
        attachment_ids: more.attachment_ids,
        options: [
          { label: 'Approve', allow_note: true },
          { label: 'Send back', requires_note: true },
        ],
        header: { title: more.title ?? TITLE, subtitle: 'Workflows · Design review · wi_40069c56', icon: 'workflow', action_url: '/chat/decisions' },
        steps: [
          { label: 'Drawing', state: 'done' },
          { label: 'Your decision', state: 'current' },
          { label: 'Build', state: 'upcoming' },
        ],
      },
      asker(),
    );
  return { channel, ask };
}
async function open(page: Page, path: string): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${me()}` });
  await page.goto(`http://${getConfig().daemonAddr}${path}`);
}
const answerOf = async (channel: string, id: number) => {
  const body = await (await api(`channels/${channel}/messages`, me())).json();
  const messages = (Array.isArray(body) ? body : body.messages) as { id: number; prompt_responses?: { id: number; choices: string[]; note?: string }[] }[];
  return messages.find((m) => Number(m.id) === Number(id))?.prompt_responses?.[0];
};
const outcome = (id: number, responseId: number) =>
  api(`messages/${id}/a2ui-outcome`, asker(), {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      response_id: Number(responseId),
      outcome: {
        verb: 'approved',
        detail: 'The work moved to Build.',
        steps: [
          { label: 'Drawing', state: 'done' },
          { label: 'Your decision', state: 'done' },
          { label: 'Build', state: 'current' },
        ],
      },
    }),
  });

test('approves with a note in Chat, and folds to what it led to', async ({ page }) => {
  const { channel, ask } = await setup('card-chat');
  await open(page, `/?channel=${channel}`);
  const form = await upload(channel, await formPicture(page));
  const q = await ask({ attachment_ids: [form] });
  const c = card(page, TITLE);
  await expect(c).toHaveAttribute('data-question-state', 'open');
  await imageLoaded(c.locator('.sf-decision__large img'));
  await expect(c.locator('.sf-decision__open a')).toHaveText('Open');
  const [back, approve] = [await button(c, 'Send back').boundingBox(), await button(c, 'Approve').boundingBox()];
  expect(Math.abs(back!.width - approve!.width)).toBeLessThan(1);
  expect(back!.x).toBeLessThan(approve!.x);
  await shots(page, 'chat-1-open', c);

  await c.locator('textarea').fill('Nice');
  await button(c, 'Approve').click();
  await c.getByRole('button', { name: 'Send now' }).click();
  await expect(c).toHaveAttribute('data-question-state', 'answered');
  const answer = (await answerOf(channel, q.id))!;
  expect(answer).toMatchObject({ choices: ['A'], note: 'Nice' });
  await expect(c.locator('.sf-decision__outcome')).toContainText(': Approve');

  // The service moves its work, and says so: the card changes while it is on screen.
  expect((await outcome(q.id, answer.id)).ok).toBe(true);
  await expect(c.locator('.sf-decision__outcome')).toHaveText('You approved this. The work moved to Build.');
  await expect(c.locator('.sf-decision__step[data-state="current"]')).toContainText('Build');
  await expect(c.getByText(QUESTION)).toHaveCount(0);
  await expect(c.locator('textarea')).toHaveCount(0);
  await shots(page, 'chat-3-answered', c);

  await c.getByRole('button', { name: TITLE }).click();
  await expect(c.getByText(QUESTION)).toBeVisible();
  await imageLoaded(c.locator('.sf-decision__large img'));
  await shots(page, 'chat-4-expanded', c);
  await page.reload();
  await expect(c.locator('.sf-decision__outcome')).toHaveText('You approved this. The work moved to Build.');
});

test('sends back only with a note, in Chat and in Decisions', async ({ page }) => {
  const { channel, ask } = await setup('card-back');
  for (const where of ['chat', 'decisions']) {
    const title = `Send back from ${where} ${channel}`;
    const q = await ask({ title });
    await open(page, where === 'chat' ? `/?channel=${channel}` : '/chat/decisions');
    const c = card(page, title);
    await button(c, 'Send back').click();
    await expect(c.getByText('Say what should change')).toBeVisible();
    await expect(c.locator('textarea')).toBeFocused();
    await expect(c).toHaveAttribute('data-question-state', 'open');
    expect(await answerOf(channel, q.id)).toBeUndefined();
    await shots(page, `${where}-2-note-missing`, c);
    await c.locator('textarea').fill('Name the field');
    await expect(c.getByText('Say what should change')).toHaveCount(0);
    await button(c, 'Send back').click();
    await c.getByRole('button', { name: 'Send now' }).click();
    await expect.poll(() => answerOf(channel, q.id)).toMatchObject({ choices: ['B'], note: 'Name the field' });
  }
});

test('shows a gallery and a long title in Decisions, and who a card waits for', async ({ page }) => {
  const { channel, ask } = await setup('card-more');
  await open(page, `/?channel=${channel}`);
  const files = [
    await upload(channel, await formPicture(page)),
    await upload(channel, await png(page, 'two.png', 800, 600, '#3b82f6')),
    await upload(channel, await png(page, 'three.png', 400, 900, '#a855f7')),
    await upload(channel, await png(page, 'four.png', 1200, 500, '#f59e0b')),
  ];
  const long = `Show what is wrong below each field of every form, and take the message away as soon as the field is right ${channel}`;
  await ask({ attachment_ids: files, title: long });
  await ask({ for: ['alice'], title: 'Somebody else decides' });
  const other = card(page, 'Somebody else decides');
  await expect(other).toHaveAttribute('data-question-state', 'readonly');
  await expect(other.getByText(/^Waiting for /)).toBeVisible();
  await expect(other.locator('textarea, [data-option]')).toHaveCount(0);
  await shots(page, 'chat-5-waiting-for', other);

  await open(page, '/chat/decisions');
  const c = card(page, long);
  await expect(c.locator('.sf-decision__thumbs img')).toHaveCount(3);
  for (const img of await c.locator('.sf-decision__gallery img').all()) await imageLoaded(img);
  await shots(page, 'decisions-6-gallery-long-title', c);
  await c.getByRole('button', { name: 'View image: three.png' }).click();
  await expect(page.locator('dialog[open]')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.locator('dialog[open]')).toHaveCount(0);
  await expect(c).toHaveAttribute('data-question-state', 'open');
});
