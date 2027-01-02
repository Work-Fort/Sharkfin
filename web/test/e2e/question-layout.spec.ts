// The four looks of a question card (one picture, pictures to compare, only text, answered), in Decisions and in Chat.
// With QUESTION_LAYOUT_SHOTS_DIR set, also screenshots, dark and light, desktop and phone.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { getConfig } from './scope-host';
import { imageLoaded, request } from './files';

const SHOTS = process.env.QUESTION_LAYOUT_SHOTS_DIR;
const tokens = () => getConfig().askTokens[test.info().project.name]!;
const answerer = () => `answerer-${test.info().project.name}`;
const HINT = 'Or write your own answer';
const DESKTOP = { width: 1280, height: 900 };
const PHONE = { width: 390, height: 844 };

const created: string[] = [];
test.afterAll(async () => {
  for (const channel of created.splice(0)) await request('channel_archive', { channel }, getConfig().adminToken);
});
async function newChannel(): Promise<string> {
  const channel = `look-${Date.now().toString(36)}-${created.length}`;
  await request('channel_create', { name: channel, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel }, t);
  created.push(channel);
  return channel;
}

/** A picture of a small form, as an attachment; `accent` is the colour of its button. */
async function picture(page: Page, channel: string, accent: string): Promise<string> {
  const data = await page.evaluate((colour) => {
    const c = Object.assign(document.createElement('canvas'), { width: 1200, height: 800 });
    const g = c.getContext('2d')!;
    const box = (x: number, y: number, w: number, h: number, fill: string) => {
      g.fillStyle = fill;
      g.fillRect(x, y, w, h);
    };
    box(0, 0, 1200, 800, '#1c1d1f');
    for (const x of [40, 430, 820]) {
      box(x, 90, 340, 660, '#000');
      g.fillStyle = '#fff';
      g.font = '600 32px sans-serif';
      g.fillText('Book a seat', x + 24, 150);
      for (const y of [200, 300, 400]) box(x + 24, y, 292, 52, '#2a2b2e');
      box(x + 24, 500, 160, 52, colour);
    }
    return c.toDataURL('image/png').split(',')[1]!;
  }, accent);
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/channels/${channel}/attachments?filename=form.png`, {
    method: 'POST',
    headers: { Authorization: `Bearer ${tokens().asker}`, 'Content-Type': 'image/png' },
    body: new Uint8Array(Buffer.from(data, 'base64')),
  });
  expect(res.ok, await res.clone().text()).toBe(true);
  return ((await res.json()) as { attachment: { id: string } }).attachment.id;
}

const ask = (channel: string, d: object): Promise<{ id: number }> => request('ask', { channel, for: [answerer()], other: true, ...d }, tokens().asker);
/** Scrolls to the picture first: WebKit does not load lazy pictures below the fold. */
const shown = async (img: Locator) => {
  await img.scrollIntoViewIfNeeded();
  await imageLoaded(img);
};
const box = async (l: Locator) => (await l.boundingBox())!;
const card = (page: Page, text: string) => page.locator('.sf-question', { hasText: text });

async function open(page: Page, view: string): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().answerer}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/${view}`);
}
const openDecisions = async (page: Page, channel: string) => {
  await open(page, `?channel=${channel}`);
  await page.locator('.sf-sidebar__decisions-item:visible').click();
};

async function shots(page: Page, name: string, target: Locator): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  for (const [vp, size] of Object.entries({ desktop: DESKTOP, phone: PHONE })) {
    await page.setViewportSize({ width: size.width, height: 1400 });
    for (const theme of ['dark', 'light']) {
      await page.evaluate((t) => Object.assign(document.documentElement.dataset, { theme: t, voidTheme: 'aurora' }), theme);
      await page.mouse.move(0, 0);
      await page.waitForTimeout(350);
      await target.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${vp}-${theme}.png` });
    }
  }
  await page.setViewportSize(DESKTOP);
}

/** The frame holds everything and nothing makes the page scroll sideways. */
async function fits(page: Page, c: Locator): Promise<void> {
  const frame = await box(c);
  for (const el of await c.locator('void-button:visible, textarea:visible, .sf-question__picture:visible').all()) {
    const b = await box(el);
    expect(b.x).toBeGreaterThanOrEqual(frame.x);
    expect(b.x + b.width).toBeLessThanOrEqual(frame.x + frame.width);
  }
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
}

test('one picture: sender, picture, question, own answer, then equal buttons in one row', async ({ page }) => {
  await page.setViewportSize(DESKTOP);
  const channel = await newChannel();
  const q = 'Should every wrong field in a form say below it what is wrong? The message goes away as soon as the field is right.';
  const media = await picture(page, channel, '#00f0a0');
  await ask(channel, { question: q, media, attachment_ids: [media], options: [{ label: 'Send back' }, { label: 'Approve' }] });
  await openDecisions(page, channel);
  const c = card(page, q);
  await shown(c.locator('.sf-question__picture img').first());
  await expect(c.locator('.sf-card-sender')).toContainText(`#${channel}`);
  for (const size of [DESKTOP, PHONE]) {
    await page.setViewportSize(size);
    const parts = [
      c.locator('.sf-card-sender'),
      c.locator('.sf-question__picture'),
      c.locator('p[data-a2ui-id="question"]'),
      c.getByRole('textbox', { name: HINT }),
      c.getByRole('button', { name: 'A: Send back' }),
    ];
    const ys = await Promise.all(parts.map(async (p) => (await box(p)).y));
    expect(ys).toEqual([...ys].sort((a, b) => a - b));
    const [a, b] = [await box(c.getByRole('button', { name: 'A: Send back' })), await box(c.getByRole('button', { name: 'B: Approve' }))];
    expect(a.y).toBeCloseTo(b.y, 0);
    expect(a.width).toBeCloseTo(b.width, 0);
    await fits(page, c);
  }
  await expect(c.locator('textarea')).toHaveAttribute('placeholder', HINT);
  await page.setViewportSize(DESKTOP);
  await shots(page, '1-one-picture', c);
  await c.getByRole('button', { name: 'View in channel' }).click();
  await expect(page.locator('void-compose-input')).toBeVisible();
  // In the channel the message says who sent it.
  await expect(card(page, q).locator('.sf-card-sender')).toHaveCount(0);
  await shots(page, '1-one-picture-chat', card(page, q).locator('xpath=ancestor::*[contains(concat(" ", @class, " "), " sf-msg ")][1]'));
});

test('two pictures to compare: side by side, each over its button; one over the other on a phone', async ({ page }) => {
  await page.setViewportSize(DESKTOP);
  const channel = await newChannel();
  const q = 'How should the three big buttons look? In A all three are light. In B, Stop sharing stays solid red. I recommend A.';
  const ids = [await picture(page, channel, '#0b4d3a'), await picture(page, channel, '#f87171')];
  await ask(channel, { question: q, attachment_ids: ids, options: [{ label: 'All three light', image: ids[0] }, { label: 'Solid red', image: ids[1] }] });
  await openDecisions(page, channel);
  const c = card(page, q);
  const pictures = c.locator('.sf-question__picture');
  for (const img of await c.locator('.sf-question__picture img').all()) await shown(img);
  const buttons = ['A: All three light', 'B: Solid red'].map((name) => c.getByRole('button', { name }));
  const at = async () => [await box(pictures.nth(0)), await box(pictures.nth(1)), await box(buttons[0]!), await box(buttons[1]!)] as const;
  const [p1, p2, b1, b2] = await at();
  expect(p1.y).toBeCloseTo(p2.y, 0);
  expect(b1.y).toBeCloseTo(b2.y, 0);
  for (const [p, b] of [[p1, b1], [p2, b2]] as const) {
    expect(b.x).toBeCloseTo(p.x, 0);
    expect(b.width).toBeCloseTo(p.width, 0);
  }
  await page.setViewportSize(PHONE);
  const [q1, q2, c1] = await at();
  expect(q2.x).toBeCloseTo(q1.x, 0);
  expect(q2.y).toBeGreaterThan(c1.y);
  await fits(page, c);
  await page.setViewportSize(DESKTOP);
  await shots(page, '2-compare', c);
});

test('only text: options one under the other; what was typed goes along; the answered card closes and opens', async ({ page }) => {
  await page.setViewportSize(DESKTOP);
  const channel = await newChannel();
  const q = 'With which account should a shared shell run?';
  const long = `${q} Agents use it to run commands on your computer. With your own account they can read and change all your files, and programs you have open can be changed too. A separate account keeps them apart from your files, but you have to install it once and give it the folders it may use. You can change this later in Settings.`;
  const { id } = await ask(channel, {
    question: long,
    options: [
      { id: 'A1', label: 'Your own account. Works right away. A note warns you where you can approve sudo.', allow_note: true },
      { id: 'A2', label: 'Your own account, but not where you approve sudo. Cannot be switched on there.', allow_note: true },
      { id: 'B', label: 'A separate account. The safest, but you have to set it up first.', allow_note: true },
    ],
  });
  await openDecisions(page, channel);
  const c = card(page, q);
  const options = c.locator('.sf-question__list void-button');
  await expect(options).toHaveCount(3);
  await expect(c.getByRole('button', { name: 'B: A separate account. The safest, but you have to set it up first.' })).toBeVisible();
  const boxes = await Promise.all([0, 1, 2].map((i) => box(options.nth(i))));
  expect(new Set(boxes.map((b) => Math.round(b.width))).size).toBe(1);
  expect(boxes[1]!.y).toBeGreaterThan(boxes[0]!.y + boxes[0]!.height);
  await page.setViewportSize(PHONE);
  await fits(page, c);
  await page.setViewportSize(DESKTOP);
  await shots(page, '3-only-text', c);

  await open(page, `?channel=${channel}`);
  const chat = card(page, q);
  await shots(page, '3-only-text-chat', chat.locator('xpath=ancestor::*[contains(concat(" ", @class, " "), " sf-msg ")][1]'));
  await chat.getByRole('textbox', { name: HINT }).fill('Say it on the page too');
  await chat.getByRole('button', { name: /^B: / }).click();
  await chat.getByRole('button', { name: 'Send now' }).click();
  await expect(chat.getByRole('status')).toHaveText('You answered B: A separate account');
  await expect(chat).toContainText('Say it on the page too');
  await expect(chat).not.toContainText('Your own account');
  const closed = (await box(chat)).height;
  await shots(page, '4-answered-chat', chat.locator('xpath=ancestor::*[contains(concat(" ", @class, " "), " sf-msg ")][1]'));
  await chat.getByRole('button', { name: 'Details' }).click();
  await expect(chat).toContainText('Your own account');
  expect((await box(chat)).height).toBeGreaterThan(closed);
  await shots(page, '5-answered-open-chat', chat.locator('xpath=ancestor::*[contains(concat(" ", @class, " "), " sf-msg ")][1]'));
  // The note is stored with the answer, and the channel's reply has it.
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/channels/${channel}/messages?limit=5`, { headers: { Authorization: `Bearer ${tokens().asker}` } });
  const all = JSON.stringify(await res.json());
  expect(all).toContain('Note: Say it on the page too');
  expect(id).toBeGreaterThan(0);
});

test('Send back and Approve: one note for both, above them, and how each ended', async ({ page }) => {
  await page.setViewportSize(DESKTOP);
  const channel = await newChannel();
  const NOTE = 'Write a note, if you want';
  const options = [{ label: 'Send back', requires_note: true }, { label: 'Approve', allow_note: true }];
  const q = 'Should every wrong field in a form say below it what is wrong?';
  const ids: string[] = [];
  for (const accent of ['#00f0a0', '#f87171', '#60a5fa', '#fbbf24', '#a78bfa', '#0b4d3a']) ids.push(await picture(page, channel, accent));
  const ends = [
    { verb: 'approved', choice: 'B', note: 'Just say "code" instead of "booking code".', said: 'You approved this' },
    { verb: 'sent back', choice: 'A', note: 'The message should be below the field, not above it.', said: 'You sent this back' },
  ];
  const asked: number[] = [];
  for (const e of ends) asked.push((await ask(channel, { question: `${q} (${e.verb})`, other: false, attachment_ids: [await picture(page, channel, '#00f0a0')], options })).id);
  await ask(channel, { question: `${q} (six)`, other: false, attachment_ids: ids, options });
  await openDecisions(page, channel);
  const six = card(page, '(six)');
  await expect(six.locator('.sf-decision__gallery img')).toHaveCount(6);
  for (const img of await six.locator('.sf-decision__gallery img').all()) await shown(img);
  // The small ones: four in a row as wide as the card, the fifth below.
  const small = await Promise.all((await six.locator('.sf-decision__thumbs > *').all()).map(box));
  expect(new Set(small.slice(0, 4).map((b) => Math.round(b.y))).size).toBe(1);
  expect(small[4]!.y).toBeGreaterThan(small[0]!.y);
  const large = await box(six.locator('.sf-decision__large'));
  expect(small[0]!.x).toBeCloseTo(large.x, 0);
  expect(small[3]!.x + small[3]!.width).toBeCloseTo(large.x + large.width, 0);
  await shots(page, '7-six-pictures', six);
  const one = card(page, '(approved)');
  const field = one.getByRole('textbox', { name: NOTE });
  await expect(one.getByRole('textbox')).toHaveCount(1);
  await expect(one.getByRole('button', { name: 'Send', exact: true })).toHaveCount(0);
  await expect(one.locator('.sf-card-sender')).toContainText(`#${channel}`);
  expect((await box(field)).y).toBeLessThan((await box(one.getByRole('button', { name: 'Approve' }))).y);
  await shown(one.locator('.sf-decision__gallery img').first());
  await shots(page, '6-note', one);
  // Send back without a note asks for one.
  await one.getByRole('button', { name: 'Send back' }).click();
  await expect(one).toHaveAttribute('data-question-state', 'open');
  await expect(one).toContainText('Say what should change');

  await open(page, `?channel=${channel}`);
  for (const [i, e] of ends.entries()) {
    const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/messages/${asked[i]}/a2ui-resolve`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${tokens().asker}`, 'Content-Type': 'application/json' },
      body: JSON.stringify({ resolved_by: answerer(), choices: [e.choice], note: e.note, outcome: { verb: e.verb } }),
    });
    expect(res.ok, await res.clone().text()).toBe(true);
    const c = page.locator('.sf-question').nth(i);
    await expect(c.getByRole('status')).toHaveText(e.said);
    await expect(c.getByRole('status')).toHaveAttribute('data-tone', e.choice === 'A' ? 'danger' : 'success');
    await expect(c).toContainText(e.note);
    await shots(page, `8-${e.verb.replace(' ', '-')}`, c);
  }
});
