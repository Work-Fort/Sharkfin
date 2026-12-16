// SPDX-License-Identifier: Apache-2.0
import { onCleanup } from 'solid-js';
import type { AttachmentDisposition, AttachmentUrl, SharkfinClient } from '@workfort/sharkfin-client';
import { isLinkExpired, type AttachmentUrls } from '../lib/attachments';

/** Server limit on IDs per request. */
const MAX_BATCH = 100;
const BATCH_WINDOW_MS = 20;
/** A link this new is handed out again: if it fails to load, asking for another won't help. */
const MIN_REFRESH_INTERVAL_MS = 10_000;

/**
 * Gets fresh signed links for attachments. `onInlineUrls` receives each batch of
 * inline links so stores can update their messages; "attachment" (download)
 * links only go to the caller, as they must not replace what a message displays.
 */
export function createAttachmentLinks(client: SharkfinClient, onInlineUrls: (urls: AttachmentUrls) => void) {
  type Waiter = (link: AttachmentUrl | null) => void;
  const queued: Record<AttachmentDisposition, Map<string, Waiter>> = { inline: new Map(), attachment: new Map() };
  const requests = new Map<string, Promise<AttachmentUrl | null>>();
  const recent = new Map<string, { link: AttachmentUrl; at: number }>();
  // IDs the server left out: gone or not readable. Asked again only after a reconnect.
  const omitted = new Set<string>();
  let timer: ReturnType<typeof setTimeout> | undefined;
  let generation = 0;
  let disposed = false;

  async function fetchBatch(disposition: AttachmentDisposition, batch: [string, Waiter][]): Promise<void> {
    const gen = generation;
    let urls: AttachmentUrls | null = null;
    try {
      urls = await client.attachmentUrls(batch.map(([id]) => id), disposition);
    } catch {
      // Not an omission: a later refresh may ask again.
    }
    if (disposed) urls = null;
    if (urls && disposition === 'inline' && Object.keys(urls).length > 0) onInlineUrls(urls);
    for (const [id, resolve] of batch) {
      const key = `${disposition}:${id}`;
      const link = urls && Object.hasOwn(urls, id) ? urls[id]! : null;
      requests.delete(key);
      if (link) recent.set(key, { link, at: Date.now() });
      else if (urls && gen === generation) omitted.add(id);
      resolve(link);
    }
  }

  function flush(): void {
    timer = undefined;
    for (const disposition of ['inline', 'attachment'] as const) {
      const all = [...queued[disposition]];
      queued[disposition].clear();
      for (let i = 0; i < all.length; i += MAX_BATCH) void fetchBatch(disposition, all.slice(i, i + MAX_BATCH));
    }
  }

  /** Resolves to a fresh link, or null if there is none to be had. Never rejects. */
  function refresh(id: string, disposition: AttachmentDisposition = 'inline'): Promise<AttachmentUrl | null> {
    if (disposed || !id || omitted.has(id)) return Promise.resolve(null);
    const key = `${disposition}:${id}`;
    const running = requests.get(key);
    if (running) return running;
    const last = recent.get(key);
    if (last && Date.now() - last.at < MIN_REFRESH_INTERVAL_MS && !isLinkExpired(last.link)) return Promise.resolve(last.link);
    const request = new Promise<AttachmentUrl | null>((resolve) => queued[disposition].set(id, resolve));
    requests.set(key, request);
    timer ??= setTimeout(flush, BATCH_WINDOW_MS);
    return request;
  }

  const onReconnect = () => {
    generation++;
    omitted.clear();
  };
  client.on?.('reconnect', onReconnect);
  onCleanup(() => {
    disposed = true;
    client.off?.('reconnect', onReconnect);
    clearTimeout(timer);
    for (const map of Object.values(queued)) {
      for (const resolve of map.values()) resolve(null);
      map.clear();
    }
  });

  return { refresh };
}
