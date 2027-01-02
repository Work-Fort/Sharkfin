// The icon a service uploaded as its avatar, in a rounded square beside its name: in a channel and in Decisions.
// With SERVICE_AVATAR_SHOTS_DIR set, also screenshots, dark and light, desktop and phone, and in the Slab skin.
import { test, expect, type Page } from '@playwright/test';
import { mkdirSync, readFileSync } from 'fs';
import { createRequire } from 'module';
import { request } from './files';
import { getConfig } from './scope-host';

const SHOTS = process.env.SERVICE_AVATAR_SHOTS_DIR;
const VIEWPORTS = { desktop: { width: 1280, height: 720 }, phone: { width: 390, height: 780 } };
const slab = () => readFileSync(createRequire(import.meta.url).resolve('@voidable/theme/skins/slab.css'), 'utf-8');
const tokens = () => getConfig().serviceTokens[test.info().project.name]!;

/** An icon with a transparent background, drawn in the page. */
async function icon(page: Page): Promise<Buffer> {
  const data = await page.evaluate(() => {
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 128;
    const ctx = canvas.getContext('2d')!;
    ctx.strokeStyle = ctx.fillStyle = '#8b5cf6';
    ctx.lineWidth = 12;
    ctx.strokeRect(10, 10, 40, 40);
    ctx.strokeRect(78, 78, 40, 40);
    ctx.beginPath();
    ctx.moveTo(30, 50);
    ctx.lineTo(30, 98);
    ctx.lineTo(78, 98);
    ctx.stroke();
    return canvas.toDataURL('image/png').split(',')[1]!;
  });
  return Buffer.from(data, 'base64');
}

async function avatar(method: 'PUT' | 'DELETE', png?: Buffer): Promise<void> {
  const body = new FormData();
  if (png) body.append('file', new Blob([new Uint8Array(png)], { type: 'image/png' }), 'icon.png');
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/me/avatar`, {
    method,
    headers: { Authorization: `Bearer ${tokens().icon}` },
    ...(png ? { body } : {}),
  });
  expect(res.ok, `${method} avatar: ${res.status}`).toBe(true);
}

async function theme(page: Page, name: 'dark' | 'light', skin = ''): Promise<void> {
  await page.evaluate(([t, s]) => {
    document.documentElement.dataset.theme = t;
    if (s) document.documentElement.dataset.voidSkin = s;
    else delete document.documentElement.dataset.voidSkin;
  }, [name, skin] as const);
}

async function shots(page: Page, name: string): Promise<void> {
  if (!SHOTS) return;
  mkdirSync(SHOTS, { recursive: true });
  const before = page.viewportSize()!;
  for (const [vp, size] of Object.entries(VIEWPORTS)) {
    await page.setViewportSize(size);
    for (const skin of ['', 'slab']) {
      for (const t of ['dark', 'light'] as const) {
        await theme(page, t, skin);
        await page.mouse.move(0, 0);
        await page.waitForTimeout(400);
        await page.screenshot({ path: `${SHOTS}/${test.info().project.name}-${name}-${vp}-${t}${skin && `-${skin}`}.png` });
      }
    }
  }
  await theme(page, 'dark');
  await page.setViewportSize(before);
}

test('a service shows its own icon in a rounded square', async ({ page }) => {
  const project = test.info().project.name;
  const channel = `icons-${project}-${Date.now().toString(36)}`;
  await request('channel_create', { name: channel, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel }, t);
  await request('send_message', { channel, body: 'A person says hello' }, tokens().reader);
  await request('send_message', { channel, body: 'The print has finished' }, tokens().plain);
  await request('send_message', { channel, body: 'The review is ready' }, tokens().icon);
  await request('ask', {
    channel, question: 'Publish the release?', options: [{ label: 'Approve' }, { label: 'Reject' }], for: [`icons-${project}`],
  }, tokens().icon);

  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().reader}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await page.addStyleTag({ content: slab() });
  const row = (text: string) => page.locator('.sf-msg', { hasText: text });
  const sender = row('The review is ready').locator('.sf-msg__avatar');
  await expect(sender.locator('.void-avatar-initials')).toBeVisible();
  const circle = await sender.evaluate((el) => getComputedStyle(el).borderRadius);

  // The icon arrives without a reload.
  await avatar('PUT', await icon(page));
  const img = sender.locator('img');
  await expect(img).toBeVisible();
  await expect.poll(() => img.evaluate((el: HTMLImageElement) => el.naturalWidth)).toBeGreaterThan(0);
  const radius = () => sender.evaluate((el) => parseFloat(getComputedStyle(el).borderRadius));
  expect(await radius()).toBeGreaterThanOrEqual(4);
  expect(await radius()).toBeLessThanOrEqual(10);
  await expect(row('The review is ready').locator('.sf-msg__author')).toHaveText('Workflows');
  await expect(row('The review is ready').locator('.sf-msg__header void-badge')).toHaveText('bot');

  // Others keep the circle.
  for (const text of ['A person says hello', 'The print has finished']) {
    const other = row(text).locator('.sf-msg__avatar');
    await expect(other.locator('.void-avatar-initials')).toBeVisible();
    await expect(other).toHaveCSS('border-radius', circle);
  }

  await expect(row('The print has finished').locator('.void-avatar-initials')).toHaveText('3P');

  await theme(page, 'dark', 'slab');
  await expect.poll(radius).toBe(0);
  await theme(page, 'dark');
  await shots(page, 'chat');

  await page.locator('.sf-sidebar__decisions-item:visible').click();
  const card = page.locator('.sf-decisions__item', { hasText: 'Publish the release?' });
  await expect(card.locator('.sf-decisions__sender-name')).toHaveText('Workflows');
  await expect(card.locator('.sf-decisions__sender img')).toBeVisible();
  await shots(page, 'decisions');

  // Without the icon, it has its initials again.
  await avatar('DELETE');
  await expect(card.locator('.sf-decisions__sender .void-avatar-initials')).toBeVisible();
});
