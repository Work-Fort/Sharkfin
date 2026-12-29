// SPDX-License-Identifier: Apache-2.0
import { createSignal } from 'solid-js';
import { SharkfinError } from '@workfort/sharkfin-client';
import { customMediaMessage, type CustomSend } from '../lib/custom-media';

const KEY_PREFIX = 'sharkfin:outbox:';
const LAST_USER_PREFIX = 'sharkfin:outbox-user:';
/** Wait before trying again after a send failed on a connection that still looks alive. */
const RETRY_MS = 5000;
/** How long a delivered row stays when the real message doesn't show up in the list. */
const DELIVERED_MS = 2000;

interface StoredItem extends CustomSend {
  /** Also the idempotency key, so a message whose confirmation was lost isn't sent twice. */
  id: string;
  channel: string;
  body: string;
  createdAt: string;
  status: 'queued' | 'failed';
  /** Why the server refused it. */
  error?: string;
  /** It was sent at least once, so the server may already have it. */
  attempted?: boolean;
}

export interface OutboxItem extends Omit<StoredItem, 'status'> {
  status: 'queued' | 'sending' | 'failed';
  /** The server's message ID, once delivered: the row stays until the real message is shown. */
  sentId?: number;
}

type Deliver = (channel: string, body: string, idempotencyKey: string, custom?: CustomSend) => Promise<number | undefined>;

/** The custom media of a message, or nothing when it has none. */
function customOf({ customEmojiSpans, stickerId }: CustomSend = {}): [CustomSend] | [] {
  if (stickerId) return [{ stickerId }];
  return customEmojiSpans?.length ? [{ customEmojiSpans }] : [];
}

/** Not crypto.randomUUID: plain-HTTP pages don't have it. */
export function newId(): string {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, '0')).join('');
}

/** The browser reports no network. That says nothing about a daemon on this same machine. */
function browserOffline(): boolean {
  if (navigator.onLine !== false) return false;
  const local = /^https?:$/.test(location.protocol) && /^(localhost|127\.0\.0\.1|\[::1\])$/.test(location.hostname);
  return !local;
}

function isStoredItem(v: unknown): v is StoredItem {
  const i = v as StoredItem | null;
  return (
    typeof i === 'object' && i !== null &&
    [i.id, i.channel, i.body, i.createdAt].every((s) => typeof s === 'string' && s !== '') &&
    (i.status === 'queued' || i.status === 'failed')
  );
}

/**
 * Text messages waiting for a connection, kept in localStorage per user and server. `base` names the
 * server. It lives outside the other stores, which only exist once connected.
 */
export function createOutbox(opts: { base: () => string }) {
  // Signal reads lag writes until the next flush, so the plain values are the truth and `items` shows them.
  let list: StoredItem[] = [];
  let delivered: OutboxItem[] = [];
  const sending = new Set<string>();
  const [items, setItems] = createSignal<readonly OutboxItem[]>([], {
    // The stores that first ask for the outbox are created inside a root.
    ownedWrite: true,
  });

  let user = '';
  let connected = false;
  let connection = 0;
  /** The connection whose user was checked. */
  let checked = -1;
  let storageWorks = true;
  let deliver: Deliver | undefined;
  let whoami: (() => Promise<string>) | undefined;
  const running = new Set<string>();
  const timers = new Set<ReturnType<typeof setTimeout>>();
  let retryTimer: ReturnType<typeof setTimeout> | undefined;

  function lastUser(): string {
    try {
      return localStorage.getItem(LAST_USER_PREFIX + opts.base()) ?? '';
    } catch {
      return '';
    }
  }
  const storageKey = () => `${KEY_PREFIX}${opts.base()}:${user || lastUser()}`;

  /** Reads what is stored, which other tabs also change. */
  function load(): void {
    if (!storageWorks) return;
    try {
      const parsed: unknown = JSON.parse(localStorage.getItem(storageKey()) ?? '[]');
      list = Array.isArray(parsed) ? parsed.filter(isStoredItem) : [];
    } catch {
      list = [];
    }
  }

  function publish(): void {
    setItems([...delivered, ...list.map((i) => (sending.has(i.id) ? { ...i, status: 'sending' as const } : i))]);
  }

  function update(change: (prev: StoredItem[]) => StoredItem[]): void {
    load();
    list = change(list);
    try {
      if (list.length > 0) localStorage.setItem(storageKey(), JSON.stringify(list));
      else localStorage.removeItem(storageKey());
      if (user) localStorage.setItem(LAST_USER_PREFIX + opts.base(), user);
    } catch {
      // Storage is full or blocked: keep them in memory for this page.
      storageWorks = false;
    }
    publish();
  }

  const patch = (id: string, change: Partial<StoredItem>) =>
    update((prev) => prev.map((i) => (i.id === id ? { ...i, ...change } : i)));

  function later(fn: () => void, ms: number): ReturnType<typeof setTimeout> {
    const timer = setTimeout(() => {
      timers.delete(timer);
      fn();
    }, ms);
    timers.add(timer);
    return timer;
  }

  const online = () => connected && Boolean(deliver) && !browserOffline();
  /** Queued messages go out only once we know whose they are. */
  const canSend = () => online() && user !== '';

  async function flushChannel(channel: string): Promise<void> {
    if (running.has(channel)) return;
    running.add(channel);
    try {
      while (canSend()) {
        load();
        const item = list.find((i) => i.channel === channel && i.status === 'queued');
        if (!item) return;
        sending.add(item.id);
        patch(item.id, { attempted: true });
        try {
          const sentId = await deliver!(channel, item.body, item.id, ...customOf(item));
          sending.delete(item.id);
          const row: OutboxItem = { ...item, status: 'sending', sentId };
          delivered = [...delivered, row];
          later(() => {
            delivered = delivered.filter((d) => d !== row);
            publish();
          }, DELIVERED_MS);
          update((prev) => prev.filter((i) => i.id !== item.id));
        } catch (err) {
          sending.delete(item.id);
          if (err instanceof SharkfinError) {
            // The server's answer: it won't change by itself.
            patch(item.id, { status: 'failed', error: customMediaMessage(err) ?? err.serverMessage });
            continue;
          }
          publish();
          if (connected) {
            clearTimeout(retryTimer);
            retryTimer = later(() => void flush(), RETRY_MS);
          }
          return;
        }
      }
    } finally {
      running.delete(channel);
    }
  }

  /** Sends what is queued, in order within each channel. Resolves when there is nothing more to do now. */
  async function flush(): Promise<void> {
    if (!canSend()) return;
    load();
    publish();
    if (!list.some((i) => i.status === 'queued')) return;
    if (checked !== connection) {
      // Someone else may have signed in, in another tab, while this one was disconnected.
      const current = connection;
      const name = await whoami?.().catch(() => '');
      if (current !== connection || !canSend() || (name && name !== user)) return;
      checked = current;
    }
    const channels = new Set(list.filter((i) => i.status === 'queued').map((i) => i.channel));
    await Promise.all([...channels].map(flushChannel));
  }

  function enqueue(item: StoredItem): void {
    if (!user) throw new Error('client: not connected');
    update((prev) => [...prev, item]);
    void flush();
  }

  /** Sends text, or queues it while there is no connection. Rejects only when the server refuses it. */
  async function send(channel: string, body: string, custom?: CustomSend): Promise<void> {
    const item: StoredItem = { id: newId(), channel, body, createdAt: new Date().toISOString(), status: 'queued', ...customOf(custom)[0] };
    load();
    const behind = user !== '' && list.some((i) => i.channel === channel && i.status === 'queued');
    if (!online() || behind) {
      enqueue(item);
      return;
    }
    try {
      await deliver!(channel, body, item.id, ...customOf(custom));
    } catch (err) {
      if (err instanceof SharkfinError) throw err;
      enqueue({ ...item, attempted: true });
    }
  }

  function cancel(id: string): void {
    if (!sending.has(id)) update((prev) => prev.filter((i) => i.id !== id));
  }

  function retry(id: string): void {
    if (sending.has(id)) return;
    patch(id, { status: 'queued', error: undefined });
    void flush();
  }

  function setUser(name: string): void {
    if (name === user) return;
    user = name;
    delivered = [];
    checked = -1;
    storageWorks = true;
    load();
    publish();
    void flush();
  }

  function setConnected(value: boolean): void {
    if (value && !connected) connection++;
    connected = value;
  }

  const onStorage = (e: StorageEvent) => {
    if (e.key !== null && e.key !== storageKey()) return;
    load();
    publish();
  };
  const onOnline = () => void flush();
  window.addEventListener('storage', onStorage);
  window.addEventListener('online', onOnline);
  load();
  publish();

  return {
    items,
    send,
    flush,
    cancel,
    retry,
    setUser,
    setConnected,
    setDeliver: (fn: Deliver | undefined) => (deliver = fn),
    /** Who the server says is signed in, or '' if it can't tell. */
    setWhoami: (fn: () => Promise<string>) => (whoami = fn),
    /** The server may already have a queued message, whose confirmation was lost. */
    hasUnconfirmed: () => list.some((i) => i.status === 'queued' && i.attempted),
    dispose() {
      timers.forEach(clearTimeout);
      timers.clear();
      connected = false;
      window.removeEventListener('storage', onStorage);
      window.removeEventListener('online', onOnline);
    },
  };
}

export type Outbox = ReturnType<typeof createOutbox>;

let shared: Outbox | null = null;

/** The page's outbox. Under Scope each fort is a server of its own. */
export function getOutbox(): Outbox {
  return (shared ??= createOutbox({ base: () => location.pathname.match(/^\/forts\/[^/]+/)?.[0] ?? '/' }));
}

export function resetOutbox(): void {
  shared?.dispose();
  shared = null;
}
