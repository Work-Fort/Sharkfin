// SPDX-License-Identifier: Apache-2.0
import { createSignal } from 'solid-js';
import { SharkfinError } from '@workfort/sharkfin-client';
import { customMediaMessage, type CustomSend } from '../lib/custom-media';
import { jsonBytes } from '../lib/preferences';
import { setKeptInPage } from '../lib/rollout';

/** Wait before trying again after a send failed on a connection that still looks alive. */
const RETRY_MS = 5000;
/** How long a delivered row stays when the real message doesn't show up in the list. */
const DELIVERED_MS = 2000;

/** Why the host refused: see docs/frontend/service-contract.md in Scope. */
type OutboxProblem = 'signed_out' | 'stale' | 'full' | 'too_large' | 'conflict';

interface HostItem {
  id: string;
  payload: unknown;
  created_at: string;
}

/** Unsent items of one user on one server. */
interface WorkFortOutbox {
  /** Aborts when the items were deleted or another account signed in. */
  readonly signal: AbortSignal;
  /** The waiting items, oldest first. Ask right before sending. */
  items(): Promise<HostItem[]>;
  /** Resolves once the item is kept. An item can't be changed: another payload for its ID is a conflict. */
  put(id: string, payload: unknown): Promise<void>;
  /** The server has the item, or nobody wants it sent anymore. */
  remove(id: string): Promise<void>;
}

declare global {
  interface Window {
    /** Set by the WorkFort desktop and Android apps, which keep unsent items in their own database. Absent in browsers. */
    __WORKFORT_OUTBOX__?: { readonly version: 1; open(service: string): Promise<WorkFortOutbox> };
  }
}

const hostBridge = () => (typeof window === 'undefined' ? undefined : window.__WORKFORT_OUTBOX__);

/** Whether unsent messages outlive the page. */
export const hasHostOutbox = (): boolean => Boolean(hostBridge());

export const OUTBOX_FULL = "Too many messages are waiting. Send this one when you're back online.";

/** There is no room for another unsent message. Nothing was kept, and nothing else was dropped for it. */
export class OutboxFullError extends Error {
  /** `tooLarge`: it is too long to wait by itself, however few others do. */
  constructor(readonly tooLarge = false) {
    super(OUTBOX_FULL);
  }
}

const problemOf = (err: unknown) => (err as { code?: OutboxProblem } | null)?.code;

/** The same limits as the host's. */
const MAX_ITEM_BYTES = 64 * 1024;
const MAX_ITEMS = 500;
const MAX_TOTAL_BYTES = 4 * 1024 * 1024;

/** Takes the place of the host's outbox in a browser: the items last as long as the page. */
function pageOutbox(): WorkFortOutbox {
  const kept = new Map<string, { item: HostItem; bytes: number }>();
  const refuse = (code: OutboxProblem) => Object.assign(new Error(`outbox: ${code}`), { code });
  return {
    signal: new AbortController().signal,
    items: async () => [...kept.values()].map((k) => k.item),
    async put(id, payload) {
      const bytes = jsonBytes(payload);
      if (bytes > MAX_ITEM_BYTES) throw refuse('too_large');
      const total = [...kept.values()].reduce((sum, k) => sum + k.bytes, bytes);
      if (kept.size >= MAX_ITEMS || total > MAX_TOTAL_BYTES) throw refuse('full');
      kept.set(id, { item: { id, payload, created_at: new Date().toISOString() }, bytes });
    },
    remove: async (id) => void kept.delete(id),
  };
}

/** What is kept of a message. Never a token or another secret. */
interface Payload extends CustomSend {
  /** Who wrote it: it is never sent as somebody else. */
  user: string;
  channel: string;
  body: string;
}

interface StoredItem extends Payload {
  /** Also the idempotency key, so a message whose confirmation was lost isn't sent twice. */
  id: string;
  createdAt: string;
  status: 'queued' | 'failed';
  /** Why the server refused it. */
  error?: string;
  /** It was sent at least once, so the server may already have it. */
  attempted?: boolean;
}

export interface OutboxItem extends Omit<StoredItem, 'status' | 'user'> {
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

function parsePayload(v: unknown): Payload | null {
  const p = v as Payload | null;
  if (typeof p !== 'object' || p === null) return null;
  return [p.user, p.channel, p.body].every((s) => typeof s === 'string' && s !== '') ? p : null;
}

/** Rejects as soon as the signal aborts, whether or not `work` is done. */
function untilAborted<T>(work: Promise<T>, signal: AbortSignal): Promise<T> {
  return new Promise((resolve, reject) => {
    const onAbort = () => reject(signal.reason);
    if (signal.aborted) onAbort();
    signal.addEventListener('abort', onAbort, { once: true });
    work.then(resolve, reject).finally(() => signal.removeEventListener('abort', onAbort));
  });
}

/**
 * Text messages waiting for a connection. The WorkFort apps keep them in their database, per account and server; in a
 * browser they last as long as the page. `base` names the server. It lives outside the other stores, which only exist
 * once connected.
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
  let disposed = false;
  let connection = 0;
  /** The connection whose user was checked. */
  let checked = -1;
  let deliver: Deliver | undefined;
  let whoami: ((signal?: AbortSignal) => Promise<string>) | undefined;
  /** The channels being sent now. */
  const running = new Map<string, Promise<void>>();
  const timers = new Set<ReturnType<typeof setTimeout>>();
  let retryTimer: ReturnType<typeof setTimeout> | undefined;

  /** What is known of kept items, which can't be changed themselves. */
  const marks = new Map<string, Pick<StoredItem, 'status' | 'error' | 'attempted'>>();
  /** Delivered or cancelled, but not yet removed. */
  const finished = new Set<string>();

  // ---- Where they are kept ----------------------------------------------------

  let opened: { where: string; box: WorkFortOutbox } | undefined;
  /** In a browser, by server and user. */
  const pages = new Map<string, WorkFortOutbox>();
  /** In a browser: whose messages to show until we know who is signed in, by server. */
  const lastUsers = new Map<string, string>();

  /** The app knows by itself whose items they are. */
  const place = () => {
    const base = opts.base();
    return hasHostOutbox() ? base : `${base}:${user || (lastUsers.get(base) ?? '')}`;
  };

  function forget(): void {
    opened = undefined;
    list = [];
    delivered = [];
    marks.clear();
    finished.clear();
    sending.clear();
    publish();
  }

  async function openBox(): Promise<WorkFortOutbox> {
    const where = place();
    if (opened?.where === where && !opened.box.signal.aborted) return opened.box;
    if (opened) forget();
    const host = hostBridge();
    let box: WorkFortOutbox;
    if (host) {
      box = await host.open('sharkfin');
    } else {
      box = pages.get(where) ?? pageOutbox();
      pages.set(where, box);
    }
    opened = { where, box };
    box.signal.addEventListener(
      'abort',
      () => {
        if (opened?.box !== box) return;
        // Deleted by the user, or not theirs: none of it may be shown or sent now.
        forget();
        if (!disposed) void flush();
      },
      { once: true },
    );
    return box;
  }

  let last: Promise<unknown> = Promise.resolve();
  /** Runs changes one after the other, so that none works with a list read before another. */
  function inTurn<T>(work: () => Promise<T>): Promise<T> {
    const turn = last.then(work);
    last = turn.catch(() => {});
    return turn;
  }

  /** Reads what is kept, which other windows also change. Resolves to where it is, or nothing when it can't be read. */
  function refresh(): Promise<WorkFortOutbox | undefined> {
    return inTurn(async () => {
      const box = await openBox();
      const kept = await box.items();
      if (opened?.box !== box) return undefined;
      const ids = new Set(kept.map((k) => k.id));
      // `kept` still has these, also once they are removed.
      const gone = new Set(finished);
      for (const id of gone) {
        if (ids.has(id)) await box.remove(id);
        finished.delete(id);
      }
      if (opened?.box !== box) return undefined;
      for (const id of marks.keys()) if (!ids.has(id)) marks.delete(id);
      list = kept.flatMap((k) => {
        const payload = parsePayload(k.payload);
        if (!payload || gone.has(k.id) || finished.has(k.id) || (user && payload.user !== user)) return [];
        // One from an earlier page may have been sent from there.
        const mark = marks.get(k.id) ?? { status: 'queued' as const, attempted: true };
        return [{ ...payload, id: k.id, createdAt: k.created_at, ...mark }];
      });
      publish();
      return box;
    }).catch((err: unknown) => {
      // The next connection or sign-in tries again; so does this, if it was nothing that those change.
      if (!problemOf(err)) retryLater();
      return undefined;
    });
  }

  /** Takes an item off the list now, and out of where it is kept as soon as that works. */
  async function finish(id: string, box = opened?.box): Promise<void> {
    // Otherwise the list is another user's by now.
    if (opened?.box === box) {
      finished.add(id);
      list = list.filter((i) => i.id !== id);
    }
    publish();
    await inTurn(async () => {
      await box?.remove(id);
      if (opened?.box !== box) return;
      finished.delete(id);
      marks.delete(id);
    }).catch(() => {
      // Still in `finished`: the next read removes it.
    });
  }

  function publish(): void {
    if (!hasHostOutbox()) setKeptInPage('messages', !disposed && list.length > 0);
    setItems([...delivered, ...list.map((i) => (sending.has(i.id) ? { ...i, status: 'sending' as const } : i))]);
  }

  function mark(id: string, change: Partial<StoredItem>): void {
    list = list.map((i) => (i.id === id ? { ...i, ...change } : i));
    const item = list.find((i) => i.id === id);
    if (item) marks.set(id, { status: item.status, error: item.error, attempted: item.attempted });
    publish();
  }

  function later(fn: () => void, ms: number): ReturnType<typeof setTimeout> {
    const timer = setTimeout(() => {
      timers.delete(timer);
      fn();
    }, ms);
    timers.add(timer);
    return timer;
  }

  function retryLater(): void {
    if (disposed) return;
    clearTimeout(retryTimer);
    retryTimer = later(() => void flush(), RETRY_MS);
  }

  // ---- Sending ----------------------------------------------------------------

  const online = () => connected && Boolean(deliver) && !browserOffline();
  /** Queued messages go out only once we know whose they are. */
  const canSend = () => online() && user !== '';

  function flushChannel(channel: string): Promise<void> {
    let run = running.get(channel);
    if (!run) {
      run = sendChannel(channel).finally(() => running.delete(channel));
      running.set(channel, run);
    }
    return run;
  }

  async function sendChannel(channel: string): Promise<void> {
    while (canSend()) {
      const box = await refresh();
      if (!box || !canSend() || checked !== connection) return;
      const item = list.find((i) => i.channel === channel && i.status === 'queued' && !sending.has(i.id));
      if (!item) return;
      sending.add(item.id);
      mark(item.id, { attempted: true });
      try {
        const sentId = await untilAborted(deliver!(channel, item.body, item.id, ...customOf(item)), box.signal);
        sending.delete(item.id);
        const row: OutboxItem = { ...item, status: 'sending', sentId };
        delivered = [...delivered, row];
        later(() => {
          delivered = delivered.filter((d) => d !== row);
          publish();
        }, DELIVERED_MS);
        await finish(item.id, box);
      } catch (err) {
        sending.delete(item.id);
        if (box.signal.aborted) return;
        if (err instanceof SharkfinError) {
          // The server's answer: it won't change by itself.
          mark(item.id, { status: 'failed', error: customMediaMessage(err) ?? err.serverMessage });
          continue;
        }
        publish();
        if (connected) retryLater();
        return;
      }
    }
  }

  /** Sends what is queued, in order within each channel. Resolves when there is nothing more to do now. */
  async function flush(): Promise<void> {
    const box = await refresh();
    if (!box || !canSend() || !list.some((i) => i.status === 'queued')) return;
    if (checked !== connection) {
      // Someone else may have signed in, in another tab, while this one was disconnected.
      const current = connection;
      const name = await whoami?.(box.signal).catch(() => '');
      if (current !== connection || box.signal.aborted || !canSend() || (name && name !== user)) return;
      checked = current;
    }
    const channels = new Set(list.filter((i) => i.status === 'queued').map((i) => i.channel));
    await Promise.all([...channels].map(flushChannel));
  }

  /** Resolves once the message is kept. Rejects when it isn't. */
  async function enqueue(item: StoredItem): Promise<void> {
    if (!user) throw new Error('client: not connected');
    await inTurn(async () => {
      const box = await openBox();
      const payload: Payload = { user: item.user, channel: item.channel, body: item.body, ...customOf(item)[0] };
      await box.put(item.id, payload);
      if (opened?.box !== box) throw new Error('outbox: stale');
      list = [...list, item];
      mark(item.id, {});
    }).catch((err: unknown) => {
      const problem = problemOf(err);
      throw problem === 'full' || problem === 'too_large' ? new OutboxFullError(problem === 'too_large') : err;
    });
    void flush();
  }

  /** Sends text, or queues it while there is no connection. Rejects when the server refuses it, or it can't be kept. */
  async function send(channel: string, body: string, custom?: CustomSend): Promise<void> {
    const item: StoredItem = { id: newId(), user, channel, body, createdAt: new Date().toISOString(), status: 'queued', ...customOf(custom)[0] };
    const behind = user !== '' && list.some((i) => i.channel === channel && i.status === 'queued');
    if (!online() || behind) return enqueue(item);
    try {
      await deliver!(channel, body, item.id, ...customOf(custom));
    } catch (err) {
      if (err instanceof SharkfinError) throw err;
      await enqueue({ ...item, attempted: true });
    }
  }

  function cancel(id: string): void {
    if (!sending.has(id)) void finish(id);
  }

  function retry(id: string): void {
    if (sending.has(id)) return;
    mark(id, { status: 'queued', error: undefined });
    void flush();
  }

  function setUser(name: string): void {
    if (name === user) return;
    user = name;
    if (name) lastUsers.set(opts.base(), name);
    delivered = [];
    checked = -1;
    // Another user's are not shown while this one's are read.
    if (name) list = list.filter((i) => i.user === name);
    publish();
    void flush();
  }

  function setConnected(value: boolean): void {
    if (value && !connected) connection++;
    connected = value;
  }

  const onOnline = () => void flush();
  window.addEventListener('online', onOnline);
  void refresh();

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
    setWhoami: (fn: (signal?: AbortSignal) => Promise<string>) => (whoami = fn),
    /** The server may already have a queued message, whose confirmation was lost. */
    hasUnconfirmed: () => list.some((i) => i.status === 'queued' && i.attempted),
    dispose() {
      disposed = true;
      timers.forEach(clearTimeout);
      timers.clear();
      connected = false;
      publish();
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
