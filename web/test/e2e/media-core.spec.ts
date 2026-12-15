// Uploads, sending and link refresh against a real daemon, through the stores: there is no UI for them yet.
import { test, expect } from '@playwright/test';
import { readFileSync } from 'fs';
import { tmpdir } from 'os';
import { dirname, join } from 'path';
import { fileURLToPath } from 'url';
import { build } from 'vite';
import type { getStores } from '../../src/stores';

type Stores = ReturnType<typeof getStores>;
declare global {
  interface Window {
    sharkfinStores: () => Promise<Stores>;
  }
}

function getConfig(): { daemonAddr: string; adminToken: string } {
  const path = process.env.SHARKFIN_E2E_CONFIG || join(tmpdir(), 'sharkfin-e2e-config.json');
  return JSON.parse(readFileSync(path, 'utf-8'));
}

async function bundleHarness(): Promise<string> {
  const entry = join(dirname(fileURLToPath(import.meta.url)), 'media-harness.ts');
  const out = await build({
    configFile: false,
    logLevel: 'error',
    define: { 'process.env.NODE_ENV': '"production"' },
    build: { write: false, lib: { entry, formats: ['iife'], name: 'harness' } },
  });
  const [bundle] = out as { output: { type: string; code?: string }[] }[];
  return bundle!.output.find((o) => o.type === 'chunk')!.code!;
}

test('uploads with progress, sends, reloads history and refreshes links', async ({ page }) => {
  const { daemonAddr, adminToken } = getConfig();
  const code = await bundleHarness();
  await page.setExtraHTTPHeaders({ Authorization: `Bearer ${adminToken}` });
  // A same-origin page without the app, so only the harness is connected.
  await page.goto(`http://${daemonAddr}/ui/health`);
  await page.addScriptTag({ content: code });

  // Loopback is too fast to see progress: hold uploads to 10 MB/s.
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('Network.enable');
  await cdp.send('Network.emulateNetworkConditions', {
    offline: false,
    latency: 0,
    downloadThroughput: -1,
    uploadThroughput: 10 * 1024 * 1024,
  });

  const result = await page.evaluate(async () => {
    const until = async (what: string, ok: () => boolean) => {
      for (let i = 0; i < 200; i++) {
        if (ok()) return;
        await new Promise((r) => setTimeout(r, 25));
      }
      throw new Error(`timed out: ${what}`);
    };
    const { channels, messages, media, uploads, attachmentLinks } = await window.sharkfinStores();
    channels.setActiveChannel('random');
    await until('media settings', () => media.canUpload());

    const canvas = document.createElement('canvas');
    canvas.width = 3;
    canvas.height = 2;
    const png = await new Promise<Blob>((r) => canvas.toBlob((b) => r(b!), 'image/png'));
    const big = new Uint8Array(20 * 1024 * 1024);
    const { rejected } = uploads.add('random', [
      new File([png], 'image.png', { type: 'image/png' }),
      new File([big], 'big.bin'),
      new File([new Uint8Array(media.maxUploadBytes()! + 1)], 'huge.bin'),
    ]);
    const [image, file] = uploads.items('random');
    const seen = new Set<number>();
    await until('uploads', () => {
      seen.add(file!.progress());
      return uploads.canSend('random', '');
    });
    const preview = image!.previewUrl!;

    // A removed upload is gone from the server too.
    uploads.add('random', [new File(['x'], 'removed.txt')]);
    const removed = uploads.items('random')[2]!;
    await until('third upload', () => removed.state() === 'ready');
    const removedId = removed.attachment()!.id;
    uploads.remove('random', removed.id);

    await uploads.send('random', '');
    await until('own message', () => messages.messages().some((m) => m.attachments?.length === 2));
    const live = messages.messages().at(-1)!;

    channels.setActiveChannel('lounge');
    channels.setActiveChannel('random');
    await until('history', () => messages.messages().some((m) => m.id === live.id));
    const loaded = messages.messages().find((m) => m.id === live.id)!;
    const other = messages.messages()[0]!;
    const [img, bin] = loaded.attachments!;

    // The server reissues the same link within a time window, so plant an expired one.
    const [path] = img!.url!.split('?');
    const stale = `${path}?exp=1&disp=inline&sig=v1.x`;
    messages.applyAttachmentUrls({ [img!.id]: { url: stale, urlExpiresAt: '1970-01-01T00:00:01Z' } });
    const staleStatus = (await fetch(stale)).status;
    const [inline, download, gone] = await Promise.all([
      attachmentLinks.refresh(img!.id),
      attachmentLinks.refresh(bin!.id, 'attachment'),
      attachmentLinks.refresh(removedId),
    ]);
    const refreshed = messages.messages().find((m) => m.id === live.id)!.attachments!;
    const imgRes = await fetch(inline!.url);
    const binRes = await fetch(download!.url);
    return {
      rejected: rejected.map((r) => r.message),
      progress: [...seen],
      body: live.body,
      liveIds: live.attachments!.map((a) => a.id),
      loadedIds: loaded.attachments!.map((a) => a.id),
      name: img!.filename,
      size: [img!.width, img!.height],
      queue: uploads.items('random').length,
      previewRevoked: await fetch(preview).then(() => false, () => true),
      gone,
      staleStatus,
      stored: refreshed[0]!.url === inline!.url && refreshed[1]!.url === bin!.url,
      otherKept: messages.messages()[0] === other,
      imgType: [imgRes.status, imgRes.headers.get('content-type')],
      binSize: (await binRes.arrayBuffer()).byteLength,
      binDisposition: binRes.headers.get('content-disposition'),
    };
  });

  expect(result).toMatchObject({
    rejected: ['This file is too large. The limit is 50 MB.'],
    body: '',
    size: [3, 2],
    queue: 0,
    previewRevoked: true,
    gone: null,
    staleStatus: 403,
    stored: true,
    otherKept: true,
    imgType: [200, 'image/png'],
    binSize: 20 * 1024 * 1024,
  });
  expect(result.liveIds).toHaveLength(2);
  expect(result.loadedIds).toEqual(result.liveIds);
  expect(result.name).toMatch(/^image-\d{4}-\d{2}-\d{2}-\d{6}\.png$/);
  expect(result.binDisposition).toMatch(/^attachment/);
  expect(result.progress.length).toBeGreaterThan(3);
  expect(result.progress).toEqual([...result.progress].sort((a, b) => a - b));
});
