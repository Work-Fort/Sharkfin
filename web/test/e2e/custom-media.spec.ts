// Custom emojis and stickers against the real daemon: picked in the message box, as reactions, in messages of others
// while they are renamed and retired, and managed in the settings.
import { test, expect, type Locator, type Page } from '@playwright/test';
import { fixture, request } from './files';
import { getConfig } from './scope-host';
import { installPreferences } from './host-bridges';

const browser = () => test.info().project.name;
const manager = () => getConfig().superAdminToken;
const user = () => getConfig().typistTokens[browser()]!;
/** Names are unique on the server, which both browsers' runs share. */
const run = Date.now().toString(36);
const named = (name: string) => `${name}-${browser().slice(0, 2)}${run}`;

type Kind = 'EMOJI' | 'STICKER';
async function upload(name: string, file: string, kind: Kind = 'EMOJI', altText = `The ${name}`): Promise<{ id: string; name: string }> {
  const form = new FormData();
  form.append('scope', 'CUSTOM_MEDIA_SCOPE_FORT');
  form.append('kind', `CUSTOM_MEDIA_KIND_${kind}`);
  form.append('name', named(name));
  form.append('alt_text', altText);
  form.append('file', new Blob([new Uint8Array(fixture(file))], { type: 'image/webp' }), file);
  return api('POST', '', form);
}
async function api(method: string, path: string, body?: FormData | object): Promise<any> {
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/custom-media${path}`, {
    method,
    headers: { Authorization: `Bearer ${manager()}`, ...(body && !(body instanceof FormData) ? { 'Content-Type': 'application/json' } : {}) },
    body: body instanceof FormData ? body : body && JSON.stringify(body),
  });
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${await res.text()}`);
  return res.json();
}
const retire = (id: string) => api('DELETE', `/${id}`);

let channel = '';
test.beforeAll(async () => {
  channel = `emoji-${browser()}-${run}`;
  await request('channel_create', { name: channel, public: true }, getConfig().adminToken);
  await request('channel_join', { channel }, user());
  await request('channel_join', { channel }, manager());
});
test.afterAll(async () => {
  await request('channel_archive', { channel }, getConfig().adminToken);
});

async function open(page: Page, token = user()) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(box(page)).toBeVisible();
}
const box = (page: Page) => page.locator('void-compose-input textarea');
const composePicker = (page: Page) => page.locator('.sf-compose-picker');
async function openComposePicker(page: Page) {
  const toggle = page.getByRole('button', { name: 'Toggle formatting toolbar' });
  if ((await toggle.getAttribute('aria-expanded')) !== 'true') await toggle.click();
  await page.locator('.sf-format-emoji').getByRole('button', { name: 'Emoji', exact: true }).click();
  await expect(composePicker(page)).toBeVisible();
}
const last = (page: Page) => page.locator('.sf-msg').last();
/** The picture itself has come, not only its element. */
const expectLoaded = (img: Locator) =>
  expect.poll(() => img.evaluate((el) => (el as HTMLImageElement).complete && (el as HTMLImageElement).naturalWidth)).toBeGreaterThan(0);
const search = (picker: Locator) => picker.locator('input[type="search"]');

test('sends a picked emoji and a sticker, and leaves a typed name as text', async ({ page }) => {
  await installPreferences(page);
  const star = await upload('star', 'emoji-star.webp');
  const rocket = await upload('rocket', 'sticker-rocket.webp', 'STICKER');
  await open(page);
  await box(page).fill(`🎉 **bold** :${star.name}: `);
  await openComposePicker(page);
  const emojis = composePicker(page).locator('void-emoji-picker');
  // By its description, which only the server's search knows.
  await search(emojis).fill(`The star`);
  await emojis.getByRole('button', { name: star.name }).or(emojis.getByRole('gridcell', { name: star.name })).first().click();
  await expect(box(page)).toHaveValue(`🎉 **bold** :${star.name}: :${star.name}:`);
  await expect(box(page)).toBeFocused();
  await page.keyboard.type(' ok');
  await page.keyboard.press('Enter');

  const text = last(page).locator('.sf-msg__text');
  await expect(text.locator('img')).toHaveCount(1);
  await expectLoaded(text.locator('img'));
  await expect(text).toHaveText(`🎉 bold :${star.name}:  ok`);

  await box(page).fill('not sent');
  await openComposePicker(page);
  await composePicker(page).getByRole('tab', { name: 'Stickers' }).click();
  const stickers = composePicker(page).locator('void-sticker-picker');
  await search(stickers).fill(rocket.name);
  await stickers.getByRole('button', { name: rocket.name }).or(stickers.getByRole('gridcell', { name: rocket.name })).first().click();
  const sticker = last(page).locator('.sf-custom-sticker img');
  await expectLoaded(sticker);
  await expect(sticker).toHaveAttribute('alt', 'The rocket');
  expect((await sticker.boundingBox())!.width).toBeLessThanOrEqual(192);
  await expect(box(page)).toHaveValue('not sent');

  // The same from history.
  await page.reload();
  await expectLoaded(last(page).locator('.sf-custom-sticker img'));
  await expect(page.locator('.sf-msg__text img')).toHaveCount(1);
  // The draft is what was typed in the message box, not in the picker's search.
  await expect(box(page)).toHaveValue('not sent');
});

test('reacts with a custom emoji, and takes it back after it was retired', async ({ page }) => {
  const star = await upload('react', 'emoji-star.webp');
  await request('send_message', { channel, body: 'React to this' }, manager());
  await open(page);
  const row = page.locator('.sf-msg', { hasText: 'React to this' });
  await row.hover();
  await row.locator('.sf-msg__actions').getByRole('button', { name: 'Add reaction' }).click();
  const picker = row.locator('void-emoji-picker');
  await expect(row.locator('void-sticker-picker')).toHaveCount(0);
  await search(picker).fill(star.name);
  await picker.getByRole('button', { name: star.name }).or(picker.getByRole('gridcell', { name: star.name })).first().click();

  const pill = row.locator('void-reaction');
  await expect(pill).toHaveCount(1);
  await expect(pill).toHaveAttribute('value', star.id);
  await expectLoaded(pill.locator('img'));
  await pill.click();
  await expect(pill).toHaveCount(0);

  const [message] = (await request('history', { channel, limit: 1 }, user())).messages;
  await request('reaction_add', { message_id: message.id, custom_emoji_id: star.id }, user());
  await expectLoaded(pill.locator('img'));
  await retire(star.id);
  await expect(pill.locator('img')).toHaveCount(0);
  await expect(pill).toContainText(`:${star.name}:`);
  await pill.click();
  await expect(pill).toHaveCount(0);
});

test('keeps an open mention card and the emoji in place when a reaction arrives', async ({ page }) => {
  const star = await upload('steady', 'emoji-star.webp');
  const body = `Steady @overseer :${star.name}:`;
  const start = body.indexOf(':');
  const span = { start, end: body.length, asset_id: star.id };
  const { id } = await request('send_message', { channel, body, custom_emoji_spans: [span] }, manager());
  await open(page);
  const row = page.locator('.sf-msg', { hasText: 'Steady' });
  const img = row.locator('.sf-msg__text img');
  await expectLoaded(img);
  await row.locator('.sf-mention').hover();
  const card = page.locator('void-hover-card-content:popover-open');
  await expect(card).toBeVisible();
  const drawn = [await row.locator('.sf-mention').elementHandle(), await img.elementHandle(), await card.elementHandle()];

  await request('reaction_add', { message_id: id, emoji: '🎉' }, manager());
  await expect(row.locator('void-reaction')).toHaveCount(1);
  for (const el of drawn) expect(await el!.evaluate((e) => e.isConnected)).toBe(true);
  await expect(card).toBeVisible();
});

test('shows the still frame under reduced motion', async ({ page }) => {
  const spin = await upload('spin', 'emoji-spin.webp');
  const body = `Look :${spin.name}:`;
  await request('send_message', { channel, body, custom_emoji_spans: [{ start: 5, end: body.length, asset_id: spin.id }] }, manager());
  await open(page);
  const img = page.locator('.sf-msg', { hasText: 'Look' }).locator('.sf-msg__text img');
  const shown = () => img.evaluate((el) => (el as HTMLImageElement).currentSrc.split('/').pop());
  await expectLoaded(img);
  expect(await shown()).toBe('content');
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await expect.poll(shown).toBe('still');
  await expectLoaded(img);
});

test('follows uploads, renames and retirements while the page is open', async ({ page }) => {
  const first = await upload('live', 'emoji-star.webp');
  const body = `Live :${first.name}:`;
  await request('send_message', { channel, body, custom_emoji_spans: [{ start: 5, end: body.length, asset_id: first.id }] }, manager());
  await open(page);
  const text = page.locator('.sf-msg', { hasText: 'Live' }).last().locator('.sf-msg__text');
  await expectLoaded(text.locator('img'));

  await openComposePicker(page);
  const picker = composePicker(page).locator('void-emoji-picker');
  const entry = (name: string) => picker.locator(`[aria-label="${name}"]`);
  await search(picker).fill(run);
  await expect(entry(first.name)).toHaveCount(1);
  const second = await upload('late', 'emoji-star.webp');
  await expect(entry(second.name)).toHaveCount(1);

  const renamed = named('renamed');
  await api('PATCH', `/${first.id}`, { name: renamed });
  await expect(entry(renamed)).toHaveCount(1);
  await expect(text.locator('img')).toHaveAttribute('title', `:${renamed}:`);

  await retire(first.id);
  await expect(entry(renamed)).toHaveCount(0);
  await expect(text.locator('img')).toHaveCount(0);
  await expect(text).toContainText(`:${renamed}:`);
});

test('manages the library, the limits and the history in the settings', async ({ page }) => {
  await open(page, manager());
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await page.locator('void-tabs-trigger[value="emojis"]').click();
  const panel = page.locator('void-tabs-content[value="emojis"]');
  const field = (name: string) => panel.locator(`void-input[name="${name}"] input`);

  // Refused by the server: what was filled in stays.
  const taken = await upload('taken', 'emoji-star.webp');
  await panel.locator('input[type="file"]').setInputFiles({ name: 'star.webp', mimeType: 'image/webp', buffer: fixture('emoji-star.webp') });
  await expectLoaded(panel.locator('.sf-custom-upload__preview'));
  await field('custom_media_name').fill(taken.name);
  await field('custom_media_alt').fill('A gold star');
  await panel.getByRole('button', { name: 'Upload emoji' }).click();
  await expect(panel.getByText('Another emoji or sticker has this name.')).toBeVisible();

  const name = named('settings');
  await field('custom_media_name').fill(name);
  await panel.getByRole('button', { name: 'Upload emoji' }).click();
  await expect(panel.getByText(`Uploaded :${name}:.`)).toBeVisible();
  await expect(panel.locator('.sf-custom-upload__preview')).toHaveCount(0);

  await field('custom_media_search').fill(run);
  const row = (n: string) => panel.locator('.sf-custom-media__row', { hasText: `:${n}:` });
  await expectLoaded(row(name).locator('img'));
  await panel.getByRole('button', { name: `Edit ${name}` }).click();
  const renamed = named('set-new');
  await field('edit_name').fill(renamed);
  await panel.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(row(renamed)).toBeVisible();

  await panel.getByRole('button', { name: `Retire ${renamed}` }).click();
  const confirm = page.locator('.sf-custom-retire');
  await expect(confirm.getByText("This can't be undone.", { exact: false })).toBeVisible();
  await confirm.getByRole('button', { name: 'Cancel' }).click();
  await expect(row(renamed)).toBeVisible();
  await panel.getByRole('button', { name: `Retire ${renamed}` }).click();
  await confirm.getByRole('button', { name: 'Retire for good' }).click();
  await expect(row(renamed)).toHaveCount(0);
  await expect(panel).toBeVisible();

  const views = panel.locator('[aria-label="Emoji settings"]');
  await views.getByText('Limits').click();
  const frames = panel.locator('void-number-input[name="maxFrames"] input');
  const before = await frames.inputValue();
  const next = before === '90' ? '91' : '90';
  await frames.fill(next);
  await frames.press('Tab');
  await panel.getByRole('button', { name: 'Save limits' }).click();
  await expect(panel.getByText('Saved the limits.')).toBeVisible();
  await views.getByText('History').click();
  const record = panel.locator('.sf-custom-media__row', { hasText: `:${renamed}:` });
  await expect(record).toContainText('Uploaded by overseer');
  await expect(record).toContainText('Retired by overseer');
  await views.getByText('Limits').click();
  await expect(frames).toHaveValue(next);
});

test('has no Emojis tab for those who may not upload any', async ({ page }) => {
  // In no team, so there is nobody to upload for.
  const { outsider } = getConfig().teamMediaTokens[browser()]!;
  await request('channel_join', { channel }, outsider);
  await open(page, outsider);
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await expect(page.locator('void-tabs-trigger[value="preferences"]')).toBeVisible();
  await expect(page.locator('void-tabs-trigger[value="emojis"]')).toHaveCount(0);
});

const SHOTS = process.env.CUSTOM_MEDIA_SHOTS_DIR;
test('pictures of it all, dark and light', async ({ page }) => {
  test.skip(!SHOTS, 'only when CUSTOM_MEDIA_SHOTS_DIR is set');
  const star = await upload('gold-star', 'emoji-star.webp', 'EMOJI', 'A gold star');
  const spin = await upload('spinner', 'emoji-spin.webp', 'EMOJI', 'A spinning star');
  const rocket = await upload('liftoff', 'sticker-rocket.webp', 'STICKER', 'A rocket taking off');
  const gone = await upload('old-logo', 'emoji-star.webp');
  const send = async (parts: Array<string | { id: string; name: string }>) => {
    let body = '';
    const spans: object[] = [];
    for (const p of parts) {
      const at = Array.from(body).length;
      const part = typeof p === 'string' ? p : `:${p.name}:`;
      body += part;
      if (typeof p !== 'string') spans.push({ start: at, end: at + part.length, asset_id: p.id });
    }
    return request('send_message', { channel, body, custom_emoji_spans: spans }, manager());
  };
  const { id } = await send(['The release is out ', star, ' and all checks passed ', spin]);
  await send(['Our ', gone, ' was retired, so it is only a name now.']);
  for (const token of [manager(), user()]) await request('reaction_add', { message_id: id, custom_emoji_id: star.id }, token);
  await request('reaction_add', { message_id: id, custom_emoji_id: gone.id }, user());
  await request('reaction_add', { message_id: id, emoji: '🚀' }, user());
  await request('send_message', { channel, body: `:${rocket.name}:`, sticker_id: rocket.id }, manager());
  await retire(gone.id);
  await page.setViewportSize({ width: 1200, height: 900 });
  for (const theme of ['dark', 'light'] as const) {
    const shot = async (name: string) => {
      await page.mouse.move(0, 0);
      await page.waitForTimeout(400); // Transitions.
      await page.screenshot({ path: `${SHOTS}/${browser()}-${name}-${theme}.png` });
    };
    await page.emulateMedia({ colorScheme: theme });
    await open(page, manager());
    await page.evaluate((t) => document.documentElement.setAttribute('data-theme', t), theme);
    await expectLoaded(page.locator('.sf-custom-sticker img').last());
    await shot('messages');
    await openComposePicker(page);
    const picker = composePicker(page);
    await search(picker.locator('void-emoji-picker')).fill('star');
    await expect(picker.locator('void-emoji-picker img').first()).toBeVisible();
    await shot('emoji-picker');
    await picker.getByRole('tab', { name: 'Stickers' }).click();
    await expectLoaded(picker.locator('void-sticker-picker img').first());
    await shot('sticker-picker');
    await page.keyboard.press('Escape');
    await page.getByRole('button', { name: 'Settings', exact: true }).click();
    await page.locator('void-tabs-trigger[value="emojis"]').click();
    const panel = page.locator('void-tabs-content[value="emojis"]');
    await panel.locator('input[type="file"]').setInputFiles({ name: 'star.webp', mimeType: 'image/webp', buffer: fixture('emoji-star.webp') });
    await expectLoaded(panel.locator('.sf-custom-upload__preview'));
    await shot('settings-library');
    for (const view of ['Limits', 'History']) {
      await panel.locator('[aria-label="Emoji settings"]').getByText(view).click();
      await expect(panel.locator('void-skeleton')).toHaveCount(0);
      await shot(`settings-${view.toLowerCase()}`);
    }
  }
});
