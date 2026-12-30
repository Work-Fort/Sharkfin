// The large view of a message's images: what both the standalone and the Scope specs check in it.
import { expect, type Locator, type Page } from '@playwright/test';
import { readFileSync } from 'fs';
import WebSocket from 'ws';
import { routeUntilClosed } from './route';

export interface ViewerFile {
  name: string;
  mimeType: string;
  buffer: Buffer;
}

interface Daemon {
  daemonAddr: string;
  adminToken: string;
}

export async function request(daemon: Daemon, token: string, type: string, d: object): Promise<any> {
  const ws = new WebSocket(`ws://${daemon.daemonAddr}/ws`, { headers: { Authorization: `Bearer ${token}` } });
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

/** A public channel the given users are in. */
export async function channelWith(daemon: Daemon, prefix: string, tokens: string[]): Promise<string> {
  const name = `${prefix}-${Date.now().toString(36)}${Math.floor(Math.random() * 1e4)}`;
  await request(daemon, daemon.adminToken, 'channel_create', { name, public: true });
  for (const token of tokens) await request(daemon, token, 'channel_join', { channel: name });
  return name;
}

export async function archiveChannel(daemon: Daemon, channel: string): Promise<void> {
  await request(daemon, daemon.adminToken, 'channel_archive', { channel });
}

/** Posts a message with files through the API. */
export async function postFiles(daemon: Daemon, token: string, channel: string, body: string, files: ViewerFile[]) {
  const ids: string[] = [];
  for (const f of files) {
    const res = await fetch(
      `http://${daemon.daemonAddr}/api/v1/channels/${channel}/attachments?filename=${encodeURIComponent(f.name)}`,
      {
        method: 'POST',
        headers: { Authorization: `Bearer ${token}`, 'Content-Type': f.mimeType },
        body: new Uint8Array(f.buffer),
      },
    );
    expect(res.ok).toBe(true);
    ids.push(((await res.json()) as { attachment: { id: string } }).attachment.id);
  }
  await request(daemon, token, 'send_message', { channel, body, attachment_ids: ids });
}

/** A picture drawn in the page, with a gradient so that a wrong file can't pass for it. */
export async function drawnPng(page: Page, name: string, width: number, height: number, hue: number): Promise<ViewerFile> {
  const data = await page.evaluate(
    ([w, h, hue]) => {
      const canvas = document.createElement('canvas');
      canvas.width = w!;
      canvas.height = h!;
      const ctx = canvas.getContext('2d')!;
      const g = ctx.createLinearGradient(0, 0, w!, h!);
      g.addColorStop(0, `hsl(${hue} 70% 35%)`);
      g.addColorStop(1, `hsl(${hue! + 60} 70% 65%)`);
      ctx.fillStyle = g;
      ctx.fillRect(0, 0, w!, h!);
      return canvas.toDataURL('image/png').split(',')[1]!;
    },
    [width, height, hue],
  );
  return { name, mimeType: 'image/png', buffer: Buffer.from(data, 'base64') };
}

/**
 * The first download link the page gets for each file is about to expire, and stops working: the page
 * has to replace it. Must run before the page opens its WebSocket.
 */
export async function expireFirstDownloadLinks(page: Page): Promise<void> {
  await page.routeWebSocket(/\/ws$/, (ws) => {
    const server = ws.connectToServer();
    const asked = new Set<string>();
    const given = new Set<string>();
    ws.onMessage((m) => {
      try {
        const msg = JSON.parse(String(m));
        if (msg.type === 'attachment_urls' && msg.d?.disposition === 'attachment') asked.add(String(msg.ref));
      } catch {
        // Not ours to read.
      }
      server.send(m);
    });
    server.onMessage((m) => {
      let msg: any;
      try {
        msg = JSON.parse(String(m));
      } catch {
        return ws.send(m);
      }
      if (!asked.delete(String(msg.ref)) || !msg.ok || !msg.d?.urls) return ws.send(m);
      for (const [id, link] of Object.entries<any>(msg.d.urls)) {
        if (given.has(id)) continue;
        given.add(id);
        link.url += '&expired=1';
        link.url_expires_at = new Date(Date.now() + 31_000).toISOString();
      }
      ws.send(JSON.stringify(msg));
    });
  });
  await routeUntilClosed(page, /[?&]expired=1/, (route) => route.fulfill({ status: 403, body: 'expired' }));
}

/** The download link of the viewer: one that saves the file, and not the first, expired one. */
const SAVES = /disp=attachment&sig=[^&]+$/;

/**
 * Opens the first image of the message large, and saves each of the files from the viewer, moving on with
 * its arrow. Each must arrive unchanged under its own name, without the page navigating or a tab opening.
 */
export async function expectViewerSaves(page: Page, msg: Locator, files: ViewerFile[]): Promise<void> {
  const url = page.url();
  const tabs: Page[] = [];
  const onPage = (p: Page) => tabs.push(p);
  page.context().on('page', onPage);
  let navigations = 0;
  page.on('framenavigated', (frame) => {
    if (frame === page.mainFrame()) navigations++;
  });
  try {
    await msg.getByRole('button', { name: `View image: ${files[0]!.name}` }).click();
    const viewer = page.getByRole('dialog', { name: 'Image viewer' });
    for (const [i, file] of files.entries()) {
      if (i > 0) await viewer.getByRole('button', { name: 'Next image' }).click();
      await expect(viewer.locator('.void-lightbox-viewer-stage img')).toHaveAttribute('alt', file.name);
      const save = viewer.getByRole('link', { name: 'Download image' });
      // The first link expires a second after it came; the page replaces it while the viewer stays open.
      await expect(save).toHaveAttribute('href', SAVES, { timeout: 25_000 });
      const started = page.waitForEvent('download');
      await save.click();
      const download = await started;
      expect(download.url()).not.toContain('expired=1');
      expect(download.suggestedFilename()).toBe(file.name);
      expect(readFileSync((await download.path())!).equals(file.buffer)).toBe(true);
    }
    await page.keyboard.press('Escape');
    await expect(viewer).toBeHidden();
  } finally {
    page.context().off('page', onPage);
  }
  expect(tabs.map((t) => t.url())).toEqual([]);
  expect(page.url()).toBe(url);
  expect(navigations).toBe(0);
}
