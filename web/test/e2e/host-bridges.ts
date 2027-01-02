// Stand-ins for what the WorkFort shell gives Chat to keep things with: preferences (all shells) and unsent messages (the
// desktop and Android apps). Chat itself keeps nothing in the browser. These do, to survive a reload, as the shell would.
import type { BrowserContext, Page } from '@playwright/test';

const PREFERENCES = 'test-host:preferences';
const OUTBOX = 'test-host:outbox';

/** Call before opening the page. `initial` counts until something is stored. Windows of one context share them. */
export async function installPreferences(target: Page | BrowserContext, initial: Record<string, unknown> = {}): Promise<void> {
  await target.addInitScript(
    ({ key, initial }) => {
      type Values = Record<string, unknown>;
      const isObject = (v: unknown): v is Values => typeof v === 'object' && v !== null && !Array.isArray(v);
      const merge = (target: unknown, patch: Values): Values => {
        const out: Values = isObject(target) ? { ...target } : {};
        for (const [k, v] of Object.entries(patch)) {
          if (v === null) delete out[k];
          else out[k] = isObject(v) ? merge(out[k], v) : v;
        }
        return out;
      };
      // An isolated frame has no storage, and no Chat either.
      let store: Storage;
      try {
        store = localStorage;
      } catch {
        return;
      }
      const read = (): Values => JSON.parse(store.getItem(key) ?? JSON.stringify(initial)) as Values;
      const listeners = new Set<(value: Values) => void>();
      const tell = () => listeners.forEach((cb) => cb(read()));
      window.addEventListener('storage', (e) => e.key === key && tell());
      (window as unknown as Values).__WORKFORT_PREFERENCES__ = {
        get: read,
        patch: async (_namespace: string, partial: Values) => {
          const next = JSON.stringify(merge(read(), partial));
          if (new TextEncoder().encode(next).length > 16 * 1024) throw new RangeError('over 16 KiB');
          store.setItem(key, next);
          tell();
        },
        reset: async () => {},
        subscribe: (_namespace: string, cb: (value: Values) => void) => {
          listeners.add(cb);
          return () => listeners.delete(cb);
        },
      };
    },
    { key: PREFERENCES, initial },
  );
}

export const preferences = (page: Page): Promise<Record<string, unknown>> =>
  page.evaluate((key) => JSON.parse(localStorage.getItem(key) ?? '{}') as Record<string, unknown>, PREFERENCES);

/** The saved drafts: text by channel, or by `question-note:` and a message. */
export async function savedDrafts(page: Page): Promise<Record<string, string>> {
  const drafts = ((await preferences(page)).drafts ?? {}) as Record<string, { text: string }>;
  return Object.fromEntries(Object.entries(drafts).map(([key, d]) => [key, d.text]));
}

/** Call before opening the page. */
export async function installOutbox(page: Page): Promise<void> {
  await page.addInitScript((key) => {
    type Row = { id: string; payload: unknown; created_at: string };
    const read = () => JSON.parse(localStorage.getItem(key) ?? '[]') as Row[];
    const write = (rows: Row[]) => localStorage.setItem(key, JSON.stringify(rows));
    const box = {
      signal: new AbortController().signal,
      items: async () => read(),
      put: async (id: string, payload: unknown) => {
        if (!read().some((r) => r.id === id)) write([...read(), { id, payload, created_at: new Date().toISOString() }]);
      },
      remove: async (id: string) => write(read().filter((r) => r.id !== id)),
    };
    (window as unknown as Record<string, unknown>).__WORKFORT_OUTBOX__ = { version: 1, open: async () => box };
  }, OUTBOX);
}

/** What Chat put in browser storage: always nothing. */
export const chatStorage = (page: Page): Promise<string[]> =>
  page.evaluate(() => [...Object.keys({ ...localStorage }), ...Object.keys({ ...sessionStorage })].filter((k) => !k.startsWith('test-host:')));
