// SPDX-License-Identifier: Apache-2.0
import { isDecisionsPath, isStatsPath, isStoragePath, parseDeepLink, scopeChatBasePath } from './deeplink';

/**
 * One place in Chat that browser Back/Forward can return to: a conversation (optionally a message
 * in it), the Latest feed, the Stats page, the Storage page or Decisions. `seq` is the per-channel message number; `messageId` the legacy
 * global id, used only when there is no seq.
 */
export type NavEntry =
  | { view: 'feed' }
  | { view: 'stats' }
  | { view: 'storage' }
  | { view: 'decisions' }
  | { view: 'channel'; channel: string; seq?: number; messageId?: number };

/** Key under which Chat keeps its entry in `window.history.state`, beside the host's own state. */
export const NAV_STATE_KEY = '__sharkfinNav';

/** One-shot message params that never stay in a Scope URL (#scope#924, #sharkfin#1564). */
const MESSAGE_PARAMS = ['seq', 'message_id', 'messageId'];
/** Params Chat owns in the page URL. */
const NAV_PARAMS = ['channel', 'view', ...MESSAGE_PARAMS];

function isPlainObject(value: unknown): value is Record<string, unknown> {
  if (value == null || typeof value !== 'object' || Array.isArray(value)) return false;
  const proto = Object.getPrototypeOf(value);
  return proto === Object.prototype || proto === null;
}

function positiveInt(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isSafeInteger(value) && value > 0 ? value : undefined;
}

/** Validates an entry read back from history state (it may come from an older build or a host). */
function normalizeEntry(raw: unknown): NavEntry | null {
  if (!isPlainObject(raw)) return null;
  if (raw.view === 'feed' || raw.view === 'stats' || raw.view === 'storage' || raw.view === 'decisions') return { view: raw.view };
  if (raw.view !== 'channel' || typeof raw.channel !== 'string' || !raw.channel) return null;
  const seq = positiveInt(raw.seq);
  const messageId = seq == null ? positiveInt(raw.messageId) : undefined;
  return {
    view: 'channel',
    channel: raw.channel,
    ...(seq != null ? { seq } : {}),
    ...(messageId != null ? { messageId } : {}),
  };
}

/** The entry Chat stored in a history state object, if any. */
export function navEntryFromState(state: unknown): NavEntry | null {
  return isPlainObject(state) ? normalizeEntry(state[NAV_STATE_KEY]) : null;
}

/** The entry a page URL names: `?view=feed`, `/stats` (or `?view=stats`), `/chat/storage` (or `?view=storage`), `/chat/decisions` (or `?view=decisions`), or a channel (with an optional message) deep link. */
export function navEntryFromUrl(loc: Pick<Location, 'pathname' | 'search' | 'hash'>): NavEntry | null {
  const params = new URLSearchParams(loc.search);
  if (!params.has('channel')) {
    if (params.get('view') === 'feed') return { view: 'feed' };
    if (params.get('view') === 'stats' || isStatsPath(loc.pathname)) return { view: 'stats' };
    if (params.get('view') === 'storage' || isStoragePath(loc.pathname)) return { view: 'storage' };
    if (params.get('view') === 'decisions' || isDecisionsPath(loc.pathname)) return { view: 'decisions' };
  }
  const target = parseDeepLink(`${loc.pathname}${loc.search}${loc.hash}`);
  if (!target?.channel) return null;
  return normalizeEntry({ view: 'channel', ...target });
}

export function sameNavEntry(a: NavEntry | null, b: NavEntry | null): boolean {
  if (!a || !b) return a === b;
  if (a.view !== b.view) return false;
  if (a.view !== 'channel' || b.view !== 'channel') return true;
  return a.channel === b.channel && a.seq === b.seq && a.messageId === b.messageId;
}

/**
 * The page URL for an entry. Under Scope's chat mount (`/forts/<fort>/chat`) only `?channel=` or
 * `?view=feed` is kept (other host params survive): a message link there would be replayed by a
 * reload, so the message lives only in history state. Standalone uses its canonical
 * `/?channel=<ch>[&seq=<n>]` or `/?view=feed` (under `/ui/` when served there). The Stats page is
 * `/stats` under either, the Storage page `/storage` under Scope's mount and `/chat/storage` standalone, and
 * Decisions likewise; `/ui/` serves
 * files only, so there they are `?view=<page>`.
 */
export function navUrl(entry: NavEntry, loc: Pick<Location, 'pathname' | 'search' | 'hash'>): string {
  const scopeBase = scopeChatBasePath(loc.pathname);
  if (scopeBase) {
    const params = new URLSearchParams(loc.search);
    for (const key of NAV_PARAMS) params.delete(key);
    if (entry.view === 'feed') params.set('view', 'feed');
    else if (entry.view === 'channel') params.set('channel', entry.channel);
    const hash = /^#(?:msg-|message-)?\d+$/i.test(loc.hash) ? '' : loc.hash;
    const search = params.toString();
    return `${scopeBase}${entry.view === 'stats' || entry.view === 'storage' || entry.view === 'decisions' ? `/${entry.view}` : ''}${search ? `?${search}` : ''}${hash}`;
  }
  const base = loc.pathname.startsWith('/ui/') || loc.pathname === '/ui' ? '/ui/' : '/';
  if (entry.view === 'stats' && base === '/') return '/stats';
  if ((entry.view === 'storage' || entry.view === 'decisions') && base === '/') return `/chat/${entry.view}`;
  const params = new URLSearchParams();
  if (entry.view !== 'channel') {
    params.set('view', entry.view);
  } else {
    params.set('channel', entry.channel);
    if (entry.seq != null) params.set('seq', String(entry.seq));
    else if (entry.messageId != null) params.set('message_id', String(entry.messageId));
  }
  return `${base}?${params.toString()}`;
}

/** History state for an entry, keeping whatever plain-object state the host already put there. */
export function navState(entry: NavEntry, current: unknown): Record<string, unknown> {
  return { ...(isPlainObject(current) ? current : {}), [NAV_STATE_KEY]: { ...entry } };
}

/**
 * Records an entry in browser history. `push` adds an entry (a reader's navigation) unless the
 * current one already is this place, which is updated in place instead so Back never lands on a
 * duplicate; `replace` rewrites the current entry (initial load, corrections).
 */
export function writeNavEntry(entry: NavEntry, mode: 'push' | 'replace'): void {
  if (typeof window === 'undefined') return;
  const h = window.history;
  if (typeof h?.replaceState !== 'function') return;
  const url = navUrl(entry, window.location);
  const here = `${window.location.pathname}${window.location.search}${window.location.hash}`;
  const duplicate = sameNavEntry(navEntryFromState(h.state), entry) && here === url;
  if (mode === 'push' && !duplicate && typeof h.pushState === 'function') {
    h.pushState(navState(entry, h.state), '', url);
  } else {
    h.replaceState(navState(entry, h.state), '', url);
  }
}

/**
 * Whether a page path still belongs to this Chat mount: under Scope, the same `/forts/<fort>/chat`
 * it was mounted at; standalone, any path outside Scope's fort routes and the auth endpoints.
 */
export function isOwnNavPath(pathname: string, scopeBase: string | null): boolean {
  if (scopeBase) return scopeChatBasePath(pathname) === scopeBase;
  return scopeChatBasePath(pathname) == null && !pathname.startsWith('/forts/') && !pathname.startsWith('/auth/');
}

/**
 * Listens to browser Back/Forward while Chat is mounted. The handler gets the entry to restore
 * (from history state, else from the URL), and is not called once the page has left Chat (Back out
 * of `/forts/<fort>/chat` to another Scope service, which unmounts Chat). Returns the remover.
 */
export function listenNavPopState(handler: (entry: NavEntry) => void): () => void {
  if (typeof window === 'undefined') return () => {};
  const scopeBase = scopeChatBasePath(window.location.pathname);
  const onPopState = (e: PopStateEvent) => {
    if (!isOwnNavPath(window.location.pathname, scopeBase)) return;
    const entry = navEntryFromState(e.state ?? window.history.state) ?? navEntryFromUrl(window.location);
    if (entry) handler(entry);
  };
  window.addEventListener('popstate', onPopState);
  return () => window.removeEventListener('popstate', onPopState);
}
