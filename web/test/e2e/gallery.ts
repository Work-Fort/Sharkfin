// The open gallery of a message's or a question's pictures: what the specs about it share.
import { expect, test, type Locator, type Page } from '@playwright/test';
import { getConfig } from './scope-host';
import { request, type TestFile } from './files';

/** The users of the running spec, in this browser. */
const who = () => test.info().project.name + (test.info().file.endsWith('gallery-zoom.spec.ts') ? '-zoom' : '');
export const tokens = () => getConfig().askGalleryTokens[who()]!;
export const PHONE = { width: 390, height: 780 };
export const QUESTION =
  'New sticker picker: is this look OK to publish? Dark is on the left and light on the right. The first row shows the ' +
  'recent stickers, the second the ones of the pack, and one of them failed to load, so it shows its name. The state ' +
  'without any stickers is at the end. This replaces the card from this morning. I recommend approving.';

const created: string[] = [];
export async function newChannel(): Promise<string> {
  const name = `pics-${Date.now().toString(36)}-${created.length}`;
  await request('channel_create', { name, public: true }, getConfig().adminToken);
  for (const t of Object.values(tokens())) await request('channel_join', { channel: name }, t);
  created.push(name);
  return name;
}
/** For a spec's afterAll: the channels its tests made. */
export async function archiveChannels(): Promise<void> {
  for (const channel of created.splice(0)) await request('channel_archive', { channel }, getConfig().adminToken);
}

export async function upload(channel: string, f: TestFile): Promise<string> {
  const size = f.size ? `&width=${f.size[0]}&height=${f.size[1]}` : '';
  const res = await fetch(
    `http://${getConfig().daemonAddr}/api/v1/channels/${channel}/attachments?filename=${encodeURIComponent(f.name)}${size}`,
    { method: 'POST', headers: { Authorization: `Bearer ${tokens().asker}`, 'Content-Type': f.mimeType }, body: new Uint8Array(f.buffer) },
  );
  expect(res.ok, `upload ${f.name}: ${res.status}`).toBe(true);
  return ((await res.json()) as { attachment: { id: string } }).attachment.id;
}

/** A picture like a phone's screenshot: a grid of tiles, so a crushed or cropped one is easy to see. */
export async function screenshotLike(page: Page, name: string, width: number, height: number): Promise<TestFile> {
  await page.goto('about:blank');
  const data = await page.evaluate(
    ([w, h]) => {
      const canvas = document.createElement('canvas');
      canvas.width = w!;
      canvas.height = h!;
      const ctx = canvas.getContext('2d')!;
      ctx.fillStyle = '#1e293b';
      ctx.fillRect(0, 0, w!, h!);
      const tile = w! / 6;
      for (let y = 0, i = 0; y < h!; y += tile)
        for (let x = 0; x < w!; x += tile, i++) {
          ctx.fillStyle = `hsl(${(i * 37) % 360} 60% 60%)`;
          ctx.fillRect(x + 8, y + 8, tile - 16, tile - 16);
        }
      return canvas.toDataURL('image/png').split(',')[1]!;
    },
    [width, height],
  );
  return { name, mimeType: 'image/png', buffer: Buffer.from(data, 'base64'), size: [width, height] };
}

export async function open(page: Page, channel: string): Promise<void> {
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${tokens().answerer}` });
  await page.goto(`http://${getConfig().daemonAddr}/ui/?channel=${channel}`);
  await expect(page.locator('void-compose-input')).toBeVisible();
}

export const answerer = () => `askg-answerer-${who()}`;
/** A question about one file, answered with Approve or a note, as #voidable#1907 was. */
export async function ask(channel: string, f: TestFile, question = QUESTION): Promise<void> {
  const id = await upload(channel, f);
  await request('ask', {
    channel,
    question,
    options: [{ id: 'A', label: 'Approve' }],
    other: true,
    other_label: 'Notes',
    media: id,
    attachment_ids: [id],
    for: [answerer()],
  }, tokens().asker);
}

export const card = (page: Page) => page.locator('.sf-question').last();
export const lightbox = (page: Page) => page.locator('dialog.void-lightbox-viewer[open]');
export const caption = (page: Page) => lightbox(page).locator('.void-lightbox-viewer-caption');
export const large = (page: Page) => lightbox(page).locator('.void-lightbox-viewer-stage > img');
export const button = (page: Page, name: string) => lightbox(page).getByRole('button', { name, exact: true });
export const box = async (l: Locator) => (await l.boundingBox())!;
export async function settled(page: Page): Promise<void> {
  await page.evaluate(async () => {
    await new Promise(requestAnimationFrame);
    const finite = document.getAnimations().filter((a) => Number.isFinite(Number(a.effect?.getComputedTiming().endTime)));
    await Promise.all(finite.map((a) => a.finished.catch(() => undefined)));
  });
}
