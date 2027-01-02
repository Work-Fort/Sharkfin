// The signed-in person's menu, their profile picture and their status, and what others see of them.
// With PROFILE_SHOTS_DIR set, also screenshots: 1440x900 dark and light, and a 390x844 phone.
import { test, expect, type Browser, type BrowserContext, type Page } from '@playwright/test';
import { mkdirSync } from 'fs';
import { request } from './files';
import { chooseFromProfileMenu, profileMenuButton } from './profile-menu';
import { getConfig, openScopeHost } from './scope-host';

const SHOTS = process.env.PROFILE_SHOTS_DIR;
const PHONE = { width: 390, height: 844 };
const tokens = () => getConfig().profileTokens[test.info().project.name]!;
const url = (path: string) => `http://${getConfig().daemonAddr}${path}`;

async function api(method: string, path: string, token: string, body?: object): Promise<any> {
  const res = await fetch(url(path), {
    method,
    headers: { Authorization: `Bearer ${token}`, ...(body ? { 'Content-Type': 'application/json' } : {}) },
    ...(body ? { body: JSON.stringify(body) } : {}),
  });
  const text = await res.text();
  expect(res.ok, `${method} ${path}: ${res.status} ${text}`).toBe(true);
  return text ? JSON.parse(text) : undefined;
}

/** A landscape picture, drawn in the page: orange at the left, blue at the right. */
async function drawing(page: Page): Promise<Buffer> {
  const data = await page.evaluate(() => {
    const c = document.createElement('canvas');
    c.width = 900;
    c.height = 600;
    const g = c.getContext('2d')!;
    g.fillStyle = '#fdba74';
    g.fillRect(0, 0, 450, 600);
    g.fillStyle = '#2563eb';
    g.fillRect(450, 0, 450, 600);
    g.fillStyle = '#7c3aed';
    g.beginPath();
    g.moveTo(150, 600);
    g.lineTo(450, 180);
    g.lineTo(750, 600);
    g.fill();
    return c.toDataURL('image/png').split(',')[1]!;
  });
  return Buffer.from(data, 'base64');
}

/** The color in the middle of the avatar that the server has now. */
async function avatarColor(page: Page, username: string): Promise<number[] | null> {
  const users = (await request('user_list', {}, tokens().me)).users as Array<{ username: string; avatar_ref?: string }>;
  const ref = users.find((u) => u.username === username)?.avatar_ref;
  if (!ref) return null;
  return page.evaluate(async (src) => {
    const blob = await (await fetch(src)).blob();
    const bitmap = await createImageBitmap(blob);
    const c = document.createElement('canvas');
    c.width = bitmap.width;
    c.height = bitmap.height;
    const g = c.getContext('2d')!;
    g.drawImage(bitmap, 0, 0);
    return [...g.getImageData(Math.round(c.width * 0.5), Math.round(c.height * 0.12), 1, 1).data].slice(0, 3);
  }, `/api/v1/avatars/${ref}`);
}

const shot = async (page: Page, name: string) => {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  const phone = page.viewportSize()!.width < 600;
  for (const theme of phone ? ['dark'] : ['dark', 'light']) {
    await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
    await page.waitForTimeout(400);
    await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${phone ? 'phone' : `desktop-${theme}`}.png` });
  }
  await page.evaluate(() => (document.documentElement.dataset.theme = 'dark'));
};

async function open(page: Page, token: string, dm: string) {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${token}` });
  await page.goto(url(`/ui/?channel=${dm}`));
  await expect(page.locator('.sf-main__who')).toBeVisible();
}

const dialog = (page: Page, title: string) => page.locator('void-dialog[open]', { hasText: title });

test('ProfileAvatarAndCustomStatusFlow', async ({ page, browser }) => {
  test.setTimeout(120_000);
  const project = test.info().project.name;
  const { me, peer } = tokens();
  const maya = `maya-${project}`;
  const sam = `profile-me-${project}`;
  await request('ping', {}, peer).catch(() => {});
  const dm = (await request('dm_open', { username: maya }, me)).channel as string;
  await request('send_message', { channel: dm, body: 'The release notes are ready' }, peer);
  await request('send_message', { channel: dm, body: 'Thank you' }, me);
  await api('DELETE', '/api/v1/me/avatar', me);
  await api('PUT', '/api/v1/me/status', me, { appear_offline: false });
  await api('PUT', '/api/v1/me/status', peer, {});

  await page.setViewportSize({ width: 1440, height: 900 });
  await open(page, me, dm);

  // --- The menu ---
  const head = page.locator('.sf-standalone__sidebar .sf-profile');
  await expect(head.locator('.sf-profile__name')).toHaveText('Sam Rivera');
  await expect(head.locator('.void-avatar-initials')).toHaveText('SR');
  // Away until the first click or key.
  await expect(head.locator('void-avatar')).toHaveAttribute('status', /^(online|away)$/);
  await profileMenuButton(page).click();
  await expect(head.getByRole('menuitem')).toHaveText([/Set a status/, /Profile picture/, /Mute notifications/, /Mark all as read\s*Shift\+Esc/, /Settings/]);
  await page.keyboard.press('Escape');
  const gap = async () => {
    const avatar = (await head.locator('void-avatar').boundingBox())!;
    const filter = (await page.locator('.sf-standalone__sidebar .sf-sidebar__top > void-input').boundingBox())!;
    return filter.y - avatar.y - avatar.height;
  };
  expect(await gap()).toBeGreaterThanOrEqual(15);
  expect(await gap()).toBeLessThanOrEqual(20);
  // The color is of the username, not of the name shown.
  await expect(head.locator('void-avatar')).toHaveAttribute('color-key', sam);

  // --- Someone else's status arrives without a reload ---
  const tomorrow = new Date();
  tomorrow.setDate(tomorrow.getDate() + 1);
  tomorrow.setHours(9, 0, 0, 0);
  await api('PUT', '/api/v1/me/status', peer, { text: 'Out sick', emoji: '🤒', expires_at: tomorrow.toISOString() });
  const row = page.locator('.sf-standalone__sidebar .sf-dm-item', { hasText: maya });
  await expect(row.locator('.sf-status-emoji')).toHaveText('🤒');
  await expect(page.locator('.sf-main__status')).toHaveText(/🤒\s*Out sick/);
  // Only the phrase is muted: see-through text would fade the emoji.
  const [emojiColor, nameColor] = await page.evaluate(() =>
    ['.sf-main__status .sf-status-emoji', '.sf-main__who .sf-main__channel-name'].map((s) => getComputedStyle(document.querySelector(s)!).color),
  );
  expect(emojiColor).toBe(nameColor);
  await shot(page, 'header');
  const message = page.locator('.sf-msg', { hasText: 'The release notes are ready' });
  await expect(message.locator('.sf-msg__header .sf-status-emoji')).toHaveText('🤒');

  const tip = page.locator('void-tooltip-content').filter({ hasText: 'Out sick', visible: true });
  await row.locator('.sf-status-emoji').hover();
  await expect(tip).toContainText(/Until tomorrow at 9:00/);
  await page.mouse.move(700, 450);
  await expect(tip).toHaveCount(0);
  // Also from the keyboard.
  await row.locator('.sf-status-emoji').focus();
  await page.keyboard.press('Shift+Tab');
  await expect(row.locator('.sf-status-emoji')).not.toBeFocused();
  await page.keyboard.press('Tab');
  await expect(row.locator('.sf-status-emoji')).toBeFocused();
  await expect(tip).toBeVisible();
  await shot(page, 'emoji-tooltip');
  await page.keyboard.press('Escape');

  const card = page.locator('.sf-user-card').filter({ visible: true });
  await message.locator('.sf-msg__author').hover();
  await expect(card.locator('.sf-user-card__status')).toContainText('Offline');
  await expect(card.locator('.sf-user-card__phrase')).toHaveText(/🤒\s*Out sick/);
  expect((await card.locator('void-avatar').boundingBox())!.width).toBe(56);
  await shot(page, 'hover-card');
  await page.mouse.move(700, 450);
  await expect(card).toHaveCount(0);

  // --- The profile picture ---
  await chooseFromProfileMenu(page, 'Profile picture');
  const picture = dialog(page, 'Profile picture');
  const button = (name: string) => picture.getByRole('button', { name, exact: true });
  await expect(button('Choose a picture')).toBeVisible();
  await expect(button('Remove')).toHaveCount(0);
  await shot(page, 'picture-empty');
  const file = picture.locator('input[type="file"]');
  const stage = picture.locator('.sf-picture__stage');

  await file.setInputFiles({ name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('no picture') });
  await expect(picture.getByRole('alert')).toHaveText('Choose a PNG, JPEG, WebP or GIF picture of up to 10 MB.');
  await file.setInputFiles({ name: 'broken.png', mimeType: 'image/png', buffer: Buffer.from('no picture') });
  await expect(picture.getByRole('alert')).toBeVisible();
  await file.setInputFiles({ name: 'huge.png', mimeType: 'image/png', buffer: Buffer.alloc(10 * 1024 * 1024 + 1) });
  await expect(picture.getByRole('alert')).toBeVisible();
  await shot(page, 'picture-error');
  await expect(stage).toHaveCount(0);

  await file.setInputFiles({ name: 'hills.png', mimeType: 'image/png', buffer: await drawing(page) });
  await expect(stage).toBeVisible();
  await expect(picture.getByRole('alert')).toHaveCount(0);
  await expect(picture.getByText('Drag the picture to move it.')).toBeVisible();
  const at = () => stage.locator('img').evaluate((el) => ({ x: el.offsetLeft, w: el.offsetWidth }));
  const start = await at();
  const box = (await stage.boundingBox())!;
  // To the right, as far as it goes: the left of the picture comes under the circle.
  await page.mouse.move(box.x + 100, box.y + 150);
  await page.mouse.down();
  await page.mouse.move(box.x + 300, box.y + 150, { steps: 5 });
  await page.mouse.up();
  const dragged = await at();
  expect(dragged.x).toBeGreaterThan(start.x + 30);
  await stage.focus();
  await page.keyboard.press('ArrowLeft');
  await expect.poll(async () => (await at()).x).toBeLessThan(dragged.x);
  await page.keyboard.press('ArrowRight');
  await picture.getByRole('slider', { name: 'Zoom' }).focus();
  for (let i = 0; i < 20; i++) await page.keyboard.press('ArrowRight');
  await expect.poll(async () => (await at()).w).toBeGreaterThan(start.w * 1.1);
  await shot(page, 'picture');
  await button('Save').click();
  await expect(picture).toHaveCount(0);
  await expect(head.locator('void-avatar img')).toBeVisible();
  // What was under the circle was saved: the orange left part.
  const [r, , b] = (await avatarColor(page, sam))!;
  expect(r).toBeGreaterThan(200);
  expect(b).toBeLessThan(180);

  // Remove shows the initials; Cancel brings the picture back.
  await chooseFromProfileMenu(page, 'Profile picture');
  await expect(button('Choose another picture')).toBeVisible();
  await expect(stage).toBeVisible();
  await button('Remove').click();
  await expect(picture.locator('.sf-picture__avatar .void-avatar-initials')).toHaveText('SR');
  await expect(button('Choose a picture')).toBeVisible();
  await button('Cancel').click();
  await expect(picture).toHaveCount(0);
  await expect(head.locator('void-avatar img')).toBeVisible();
  expect(await avatarColor(page, sam)).not.toBeNull();
  await chooseFromProfileMenu(page, 'Profile picture');
  await button('Remove').click();
  await button('Save').click();
  await expect(head.locator('.void-avatar-initials')).toHaveText('SR');
  expect(await avatarColor(page, sam)).toBeNull();

  // --- The status ---
  const status = dialog(page, 'Set a status');
  const mine = () => api('GET', '/api/v1/me/status', me);
  const field = status.getByRole('combobox', { name: 'Status' });
  const clearAfter = status.getByRole('combobox', { name: 'Clear after' });
  const save = status.getByRole('button', { name: 'Save', exact: true });
  await chooseFromProfileMenu(page, 'Set a status');
  await expect(save).toBeEnabled();
  await expect(status.getByRole('button', { name: 'Clear status' })).toHaveCount(0);
  await shot(page, 'status');
  await field.click();
  await page.keyboard.press('ArrowDown');
  await expect(status.getByRole('option', { name: /Out sick/ })).toContainText('24 hours');
  await shot(page, 'status-suggestions');
  await status.getByRole('option', { name: /In a meeting/ }).click();
  await expect(status.locator('.sf-status__glyph')).toHaveText('📅');
  await expect(clearAfter).toContainText('1 hour');
  // The times of suggestions are not offered.
  await clearAfter.click();
  await expect(status.locator('.sf-status__clear-after').getByRole('option').filter({ visible: true })).toHaveText([
    'Today', /^Tomorrow at 9:00/, /^This week/, /^This month/, 'Pick a date and time',
  ]);
  await shot(page, 'status-clear-after');
  await status.getByRole('option', { name: 'Pick a date and time' }).click();

  // A time today that has passed is refused.
  const time = status.getByRole('textbox', { name: 'Time' });
  await time.fill('12:00 AM');
  const today = new Date();
  const iso = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  const day = status.locator('void-date-picker input');
  await day.fill(iso(today));
  await day.press('Tab');
  await save.click();
  await expect(status.getByRole('alert')).toHaveText("Pick a time that hasn't passed yet.");
  await day.fill(iso(tomorrow));
  await day.press('Tab');
  await time.fill('8:47 am');
  await time.press('Tab');
  await expect(status.getByRole('alert')).toHaveCount(0);
  await shot(page, 'status-date');

  // An emoji of one's own, a text of one's own, and appearing offline.
  await status.getByRole('button', { name: 'Choose an emoji' }).click();
  await status.locator('void-emoji-picker input[type="search"]').fill('rocket');
  await status.locator('void-emoji-picker').getByRole('button', { name: /^rocket/i }).or(status.locator('void-emoji-picker').getByRole('gridcell', { name: /^rocket/i })).first().click();
  await expect(status.locator('.sf-status__glyph')).toHaveText('🚀');
  await field.fill('Launching');
  await status.getByRole('switch', { name: 'Show me as offline' }).click();
  await save.click();
  await expect(status).toHaveCount(0);
  const expected = new Date(tomorrow);
  expected.setHours(8, 47, 0, 0);
  const saved = await mine();
  expect(saved).toMatchObject({ status: { text: 'Launching', emoji: '🚀' }, appear_offline: true });
  expect(new Date(saved.status.expires_at).getTime()).toBe(expected.getTime());
  await expect(head.locator('.sf-status-emoji')).toHaveText('🚀');

  // Maya sees the status, and Sam offline.
  const other = await openPhone(browser, peer, dm);
  await expect(other.page.locator('.sf-main__status')).toHaveText(/🚀\s*Launching/);
  const samsMessage = other.page.locator('.sf-msg', { hasText: 'Thank you' });
  const samsCard = other.page.locator('.sf-user-card').filter({ visible: true });
  for (const part of ['.sf-msg__author', '.sf-msg__avatar']) {
    await samsMessage.locator(part).tap();
    await expect(samsCard.locator('.sf-user-card__status')).toContainText('Offline');
    await expect(samsCard.locator('.sf-user-card__phrase')).toHaveText(/🚀\s*Launching/);
    await expect(samsCard).not.toContainText('Last seen');
    await other.page.waitForTimeout(500);
    await expect(samsCard).toBeVisible();
    if (part === '.sf-msg__author') await shot(other.page, 'hover-card');
    await other.page.locator('.sf-main__header').tap({ position: { x: 200, y: 4 } });
    await expect(samsCard).toHaveCount(0);
  }

  // In the list on the phone the long name is cut off, and the emoji stays.
  await other.page.getByRole('button', { name: 'Toggle conversations' }).tap();
  const samsRow = other.page.locator('void-drawer .sf-dm-item', { hasText: sam });
  await expect(samsRow.locator('.sf-status-emoji')).toHaveText('🚀');
  const fits = await samsRow.evaluate((el) => {
    const label = el.querySelector('.sf-dm__label')!;
    const name = el.querySelector('.sf-dm__name')!.getBoundingClientRect();
    const emoji = el.querySelector('.sf-status-emoji')!.getBoundingClientRect();
    return { cut: label.scrollWidth > label.clientWidth, shown: emoji.width > 0 && emoji.right <= name.right + 0.5 };
  });
  expect(fits).toEqual({ cut: true, shown: true });
  await shot(other.page, 'sidebar');
  await profileMenuButton(other.page).tap();
  await expect(other.page.getByRole('menuitem', { name: 'Mark all as read' })).toBeVisible();
  await expect(other.page.locator('.sf-profile__keys').filter({ visible: true })).toHaveCount(0);
  await shot(other.page, 'menu');
  await other.page.keyboard.press('Escape');
  await other.page.getByRole('button', { name: 'Close' }).filter({ visible: true }).first().tap();

  // Clear status keeps appearing offline.
  await chooseFromProfileMenu(page, 'Set a status');
  await expect(field).toHaveValue('Launching');
  await expect(status.getByRole('switch', { name: 'Show me as offline' })).toBeChecked();
  await status.getByRole('button', { name: 'Clear status' }).click();
  await expect(status).toHaveCount(0);
  expect(await mine()).toEqual({ appear_offline: true });
  await expect(head.locator('.sf-status-emoji')).toHaveCount(0);
  await expect(other.page.locator('.sf-main__status')).toHaveCount(0);

  // --- The dialogs and the menu on a phone ---
  const phone = other.page;
  const fromDrawer = async (item?: string) => {
    await phone.getByRole('button', { name: 'Toggle conversations' }).tap();
    await expect(profileMenuButton(phone)).toBeVisible();
    if (item) await chooseFromProfileMenu(phone, item);
  };
  await fromDrawer('Profile picture');
  await phone.locator('void-dialog[open] input[type="file"]').setInputFiles({ name: 'hills.png', mimeType: 'image/png', buffer: await drawing(phone) });
  await expect(phone.locator('.sf-picture__stage')).toBeVisible();
  await shot(phone, 'picture');
  /** The dialog's buttons from top to bottom. */
  const stacked = (title: string) =>
    dialog(phone, title).locator('void-dialog-actions > void-button').evaluateAll((els) =>
      els.sort((a, b) => a.getBoundingClientRect().top - b.getBoundingClientRect().top).map((el) => el.textContent!.trim()),
    );
  expect(await stacked('Profile picture')).toEqual(['Save', 'Cancel', 'Choose another picture', 'Remove']);
  await dialog(phone, 'Profile picture').getByRole('button', { name: 'Cancel' }).tap();
  await fromDrawer('Set a status');
  await expect(dialog(phone, 'Set a status').getByRole('button', { name: 'Clear status' })).toBeVisible();
  expect(await stacked('Set a status')).toEqual(['Save', 'Cancel', 'Clear status']);
  await shot(phone, 'status');
  // Nothing to type in: a phone must not open its keyboard for the choices.
  const choices = dialog(phone, 'Set a status').getByRole('combobox', { name: 'Clear after' });
  await choices.tap();
  await expect(dialog(phone, 'Set a status').getByRole('option', { name: 'Today' })).toBeVisible();
  expect(await phone.evaluate(() => {
    let el = document.activeElement;
    while (el?.shadowRoot?.activeElement) el = el.shadowRoot.activeElement;
    return el instanceof HTMLTextAreaElement || (el as HTMLElement | null)?.isContentEditable || (el instanceof HTMLInputElement && !el.readOnly && el.inputMode !== 'none');
  })).toBe(false);
  await shot(phone, 'status-clear-after');
  await phone.keyboard.press('Escape');
  expect(await phone.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(PHONE.width);
  await dialog(phone, 'Set a status').getByRole('button', { name: 'Cancel' }).tap();
  await other.context.close();

  await api('PUT', '/api/v1/me/status', me, { text: 'In a meeting', emoji: '📅', appear_offline: false });
  await expect(head.locator('.sf-status-emoji')).toHaveText('📅');
  await profileMenuButton(page).click();
  await shot(page, 'menu');
});

test('the profile line is the top of the sidebar in Scope', async ({ page }) => {
  const { me, peer } = tokens();
  const dm = (await request('dm_open', { username: `maya-${test.info().project.name}` }, me)).channel as string;
  await api('PUT', '/api/v1/me/status', me, { text: 'In a meeting', emoji: '📅', appear_offline: false });
  await api('PUT', '/api/v1/me/status', peer, { text: 'Out sick', emoji: '🤒' });
  await page.setViewportSize({ width: 1440, height: 900 });
  await openScopeHost(page, { token: me, channel: dm });
  const head = page.locator('#sidebar .sf-profile');
  await expect(head.locator('.sf-profile__name')).toHaveText('Sam Rivera');
  await expect(head.locator('.sf-status-emoji')).toHaveText('📅');
  await expect(page.locator('#sidebar .sf-sidebar__title')).toHaveCount(0);
  await shot(page, 'scope-sidebar');
});

async function openPhone(browser: Browser, token: string, dm: string): Promise<{ context: BrowserContext; page: Page }> {
  const context = await browser.newContext({ viewport: PHONE, hasTouch: true });
  const page = await context.newPage();
  await open(page, token, dm);
  return { context, page };
}
