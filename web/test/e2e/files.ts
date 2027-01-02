// Posting files to the daemon, for the specs that look at them in messages.
import { expect, type Locator, type Page } from '@playwright/test';
import { readFileSync } from 'fs';
import { dirname, join } from 'path';
import { fileURLToPath } from 'url';
import WebSocket from 'ws';
import { getConfig } from './scope-host';

export const fixture = (name: string) =>
  readFileSync(join(dirname(fileURLToPath(import.meta.url)), 'fixtures', name));

/** With a size, the API gets it as a hint, like the ones the web UI sends. */
export type TestFile = { name: string; mimeType: string; buffer: Buffer; size?: readonly [number, number] };

export async function request(type: string, d: object, token: string): Promise<any> {
  const { daemonAddr } = getConfig();
  const ws = new WebSocket(`ws://${daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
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

/** Saves the order of the Decisions page for a user, as another device of theirs would. */
export async function saveNewestFirst(on: boolean, token: string): Promise<void> {
  const res = await fetch(`http://${getConfig().daemonAddr}/api/v1/me/preferences`, {
    method: 'PATCH',
    headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
    body: JSON.stringify({ decisions_newest_first: on }),
  });
  expect(res.ok, `saving the order: ${res.status}`).toBe(true);
}

/** Posts a message with files through the API. */
export async function post(channel: string, body: string, files: TestFile[], token: string): Promise<void> {
  const { daemonAddr } = getConfig();
  const ids: string[] = [];
  for (const f of files) {
    const upload = () =>
      fetch(
        `http://${daemonAddr}/api/v1/channels/${channel}/attachments?filename=${encodeURIComponent(f.name)}${f.size ? `&width=${f.size[0]}&height=${f.size[1]}` : ''}`,
        {
          method: 'POST',
          headers: { Authorization: `Bearer ${token}`, 'Content-Type': f.mimeType },
          body: new Uint8Array(f.buffer),
        },
      );
    let res = await upload();
    // A user may upload 30 files a minute. A spec's retries upload its files again, so after a failure the rest of
    // the suite could hit the limit and fail too: wait for it once instead.
    if (res.status === 429) {
      await new Promise((r) => setTimeout(r, (Number(res.headers.get('Retry-After')) || 60) * 1000 + 500));
      res = await upload();
    }
    expect(res.ok, `uploading ${f.name}: ${res.status} ${await res.clone().text()}`).toBe(true);
    ids.push(((await res.json()) as { attachment: { id: string } }).attachment.id);
  }
  await request('send_message', { channel, body, attachment_ids: ids }, token);
}

/** A picture drawn in the page, as a file, filled with one colour. */
export async function png(page: Page, name: string, width: number, height: number, color = '#3b82f6'): Promise<TestFile> {
  const data = await page.evaluate(
    ([w, h, c]) => {
      const canvas = document.createElement('canvas');
      canvas.width = w as number;
      canvas.height = h as number;
      const ctx = canvas.getContext('2d')!;
      ctx.fillStyle = c as string;
      ctx.fillRect(0, 0, w as number, h as number);
      return canvas.toDataURL('image/png').split(',')[1]!;
    },
    [width, height, color] as const,
  );
  return { name, mimeType: 'image/png', buffer: Buffer.from(data, 'base64') };
}

export const imageLoaded = (img: Locator) =>
  expect.poll(() => img.evaluate((el: HTMLImageElement) => el.complete && el.naturalWidth > 0)).toBe(true);
