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
    // A removed upload is gone from the server too.
    // Store reads lag writes until Solid's next flush, so use the items add() returns.
    const removed = uploads.add('random', [new File(['x'], 'removed.txt')]).added[0]!;
    await until('first upload', () => removed.state() === 'ready');
    const removedId = removed.attachment()!.id;
    uploads.remove('random', removed.id);

    // One file per message, so the two files go in two messages.
    const { added, rejected } = uploads.add('random', [
      new File([new Uint8Array(media.maxUploadBytes()! + 1)], 'huge.bin'),
      new File([png], 'image.png', { type: 'image/png' }),
      new File([big], 'big.bin'),
    ]);
    const image = added[0]!;
    const preview = image.previewUrl!;
    await until('image', () => uploads.canSend('random', ''));
    await uploads.send('random', '');
    const file = uploads.add('random', [new File([big], 'big.bin')]).added[0]!;
    const seen = new Set<number>();
    await until('big file', () => {
      seen.add(file.progress());
      return uploads.canSend('random', '');
    });
    await uploads.send('random', '');
    const sentIds = [image, file].map((i) => i.attachment()!.id);
    const sent = () => messages.messages().filter((m) => sentIds.includes(m.attachments?.[0]?.id ?? ''));
    await until('own messages', () => sent().length === 2);
    const live = sent();

    channels.setActiveChannel('lounge');
    // Two switches in one tick would collapse into none: let the first one land.
    await until('lounge', () => channels.activeChannel() === 'lounge');
    channels.setActiveChannel('random');
    await until('history', () => sent().length === 2 && sent()[0] !== live[0]);
    const loaded = sent();
    const other = messages.messages()[0]!;
    const [img, bin] = loaded.map((m) => m.attachments![0]!);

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
    const refreshed = sent().map((m) => m.attachments![0]!);
    const imgRes = await fetch(inline!.url);
    const binRes = await fetch(download!.url);
    return {
      rejected: rejected.map((r) => r.message),
      progress: [...seen],
      bodies: live.map((m) => m.body),
      liveIds: live.map((m) => m.attachments![0]!.id),
      loadedIds: loaded.map((m) => m.attachments![0]!.id),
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
    rejected: ['This file is too large. The limit is 50 MB.', 'You can attach one file per message.'],
    bodies: ['', ''],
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
