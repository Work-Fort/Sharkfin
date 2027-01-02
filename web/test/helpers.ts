import { vi } from 'vitest';
import { flush } from 'solid-js';
import type { SharkfinClient } from '@workfort/sharkfin-client';

type Listener = (...args: unknown[]) => void;

export function createMockClient() {
  const listeners = new Map<string, Set<Listener>>();

  const mock = {
    on: vi.fn((event: string, fn: Listener) => {
      if (!listeners.has(event)) listeners.set(event, new Set());
      listeners.get(event)!.add(fn);
      return mock;
    }),
    off: vi.fn((event: string, fn: Listener) => {
      listeners.get(event)?.delete(fn);
      return mock;
    }),
    channels: vi.fn().mockResolvedValue([]),
    users: vi.fn().mockResolvedValue([]),
    history: vi.fn().mockResolvedValue([]),
    unreadCounts: vi.fn().mockResolvedValue([]),
    sendMessage: vi.fn().mockResolvedValue(1),
    /** Answers with sendMessage's id, so tests can set and check either one. */
    sendMessageResult: vi.fn(
      async (...args: unknown[]): Promise<{ id: number; seq?: number; unreadableMentions?: string[] }> => ({
        id: await mock.sendMessage(...args),
      }),
    ),
    markRead: vi.fn().mockResolvedValue(undefined),
    readCursors: vi.fn().mockResolvedValue({ channel: '', latestMessageId: 0, cursors: [] }),
    renameChannel: vi.fn().mockResolvedValue(undefined),
    setChannelDisplayName: vi.fn().mockResolvedValue(undefined),
    setChannelPublic: vi.fn().mockResolvedValue(undefined),
    setChannelDefault: vi.fn().mockResolvedValue(undefined),
    setChannelNotify: vi.fn().mockResolvedValue({ channel: '', notifyLevel: 'all' }),
    dmList: vi.fn().mockResolvedValue([]),
    dmOpen: vi.fn().mockResolvedValue({ channel: 'dm-1', participant: 'user', created: false }),
    capabilities: vi.fn().mockResolvedValue([]),
    addReaction: vi.fn().mockResolvedValue({ messageId: 0, channel: '', emoji: '', added: true, changed: true, reactions: [] }),
    removeReaction: vi.fn().mockResolvedValue({ messageId: 0, channel: '', emoji: '', added: false, changed: true, reactions: [] }),
    toggleReaction: vi.fn().mockResolvedValue({ messageId: 0, channel: '', emoji: '', added: true, changed: true, reactions: [] }),
    a2uiChecklistToggle: vi.fn().mockResolvedValue({ messageId: 0, seq: 0, channel: '', itemId: '', checked: true, done: 0, total: 0, completed: false, checklistState: [] }),
    myPreferences: vi.fn().mockResolvedValue({ decisionsNewestFirst: true }),
    updateMyPreferences: vi.fn(async (patch: object) => ({ decisionsNewestFirst: true, ...patch })),
    removeLinkPreviews: vi.fn().mockResolvedValue(undefined),
    listReactions: vi.fn().mockResolvedValue([]),
    shareConfig: vi.fn().mockResolvedValue({ configured: false, canConfigure: false }),
    mediaConfig: vi.fn().mockResolvedValue({ enabled: false }),
    uploadAttachment: vi.fn(),
    deletePendingAttachment: vi.fn().mockResolvedValue(undefined),
    setAttachmentPoster: vi.fn().mockResolvedValue(undefined),
    attachmentUrls: vi.fn().mockResolvedValue({}),
    agentHold: vi.fn().mockResolvedValue(undefined),
    holdAgent: vi.fn(),
    releaseAgent: vi.fn(),
    connect: vi.fn().mockResolvedValue(undefined),
    close: vi.fn(),
    /** Emit an event to all registered listeners (test-only). */
    _emit(event: string, ...args: unknown[]) {
      listeners.get(event)?.forEach((fn) => fn(...args));
      // Solid 2 applies writes on the next microtask; apply them now, as the
      // browser would before anything else reads them.
      flush();
    },
  };

  return mock as typeof mock & SharkfinClient;
}

/** Flush microtask queue so resolved promises run, then apply pending Solid writes. */
export function flushPromises(): Promise<void> {
  return new Promise((resolve) =>
    setTimeout(() => {
      flush();
      resolve();
    }, 0),
  );
}

/** RFC 7396, as Scope merges preferences. */
function mergePatch(target: unknown, patch: Record<string, unknown>): Record<string, unknown> {
  const out = { ...(target as Record<string, unknown> | undefined) };
  for (const [key, value] of Object.entries(patch)) {
    if (value === null) delete out[key];
    else out[key] = typeof value === 'object' && !Array.isArray(value) ? mergePatch(out[key], value as Record<string, unknown>) : value;
  }
  return out;
}

/**
 * A stand-in for Scope's window.__WORKFORT_PREFERENCES__ holding the "sharkfin" namespace. Like Scope's, it refuses a
 * change that would make it larger than 16 KiB.
 */
export function fakePreferences(initial: Record<string, unknown>) {
  let value = initial;
  const callbacks = new Set<(value: Record<string, unknown>) => void>();
  const patches: unknown[][] = [];
  /** Changes keys as another session would. */
  const set = (partial: Record<string, unknown>) => {
    const next = mergePatch(value, partial);
    if (new TextEncoder().encode(JSON.stringify(next)).length > 16 * 1024) throw new RangeError('over 16 KiB');
    value = next;
    for (const cb of [...callbacks]) cb({ ...value });
  };
  const bridge = {
    get: <T = Record<string, unknown>>(ns: string) => (ns === 'sharkfin' ? { ...value } : {}) as T,
    patch: async (ns: string, partial: Record<string, unknown>, options?: { immediate?: boolean }) => {
      patches.push([ns, partial, options]);
      set(partial);
    },
    reset: async () => {},
    subscribe: (_ns: string, cb: (value: Record<string, unknown>) => void) => {
      callbacks.add(cb);
      return () => void callbacks.delete(cb);
    },
  };
  return { bridge, patches, set, value: () => value };
}

/** A stand-in for window.__WORKFORT_OUTBOX__ of the WorkFort apps. What it holds survives a new page (`createOutbox`). */
export function fakeOutboxHost() {
  let rows: { id: string; payload: unknown; created_at: string }[] = [];
  let controller = new AbortController();
  const refusals: string[] = [];
  const problem = (code: string) => Object.assign(new Error(`outbox: ${code}`), { name: 'OutboxError', code });
  const calls: string[] = [];
  let failing = 0;
  const bridge = {
    version: 1 as const,
    open: async (service: string) => {
      calls.push(`open ${service}`);
      if (refusals[0] === 'signed_out') throw problem(refusals.shift()!);
      const { signal } = controller;
      const turn = async (call: string) => {
        calls.push(call);
        await Promise.resolve();
        signal.throwIfAborted();
      };
      return {
        signal,
        items: async () => {
          await turn('items');
          return structuredClone(rows);
        },
        put: async (id: string, payload: unknown) => {
          await turn(`put ${id}`);
          if (refusals.length > 0) throw problem(refusals.shift()!);
          const old = rows.find((r) => r.id === id);
          if (old && JSON.stringify(old.payload) !== JSON.stringify(payload)) throw problem('conflict');
          if (!old) rows.push({ id, payload: structuredClone(payload), created_at: '2026-01-01T00:00:00Z' });
        },
        remove: async (id: string) => {
          await turn(`remove ${id}`);
          if (failing-- > 0) throw new Error('the disk is busy');
          rows = rows.filter((r) => r.id !== id);
        },
      };
    },
  };
  return {
    bridge,
    calls,
    rows: () => rows,
    failRemovals: (count: number) => void (failing = count),
    /** The next change is refused with this code. */
    refuse: (code: string) => void refusals.push(code),
    /** The user deleted the items, or signed in as somebody else. */
    wipe: () => {
      rows = [];
      const old = controller;
      controller = new AbortController();
      old.abort(problem('stale'));
    },
  };
}

/**
 * Scope's sound bridge with the per-app mute (`isMuted`, `setMuted`, `onMutedChange`). Like Scope's, it reports a
 * change only when the value changes, never the current value, and `play` is silent for a muted app.
 */
export function fakeSoundBridge(mutedApps: string[] = []) {
  const muted = new Set(mutedApps);
  const subscribers = new Set<{ service: string; cb: (muted: boolean) => void }>();
  const setCalls: [string, boolean][] = [];
  const played: string[] = [];
  /** Changes an app's mute, as Scope's Settings does. */
  const change = (service: string, value: boolean) => {
    if (muted.has(service) === value) return;
    if (value) muted.add(service);
    else muted.delete(service);
    for (const sub of [...subscribers]) if (sub.service === service) sub.cb(value);
  };
  const bridge = Object.freeze({
    handlesBackground: true,
    play: (service: string, key: string) => {
      if (!muted.has(service)) played.push(`${service}:${key}`);
      return Promise.resolve(true);
    },
    isMuted: (service: string) => muted.has(service),
    setMuted: (service: string, value: boolean) => {
      setCalls.push([service, value]);
      change(service, value);
    },
    onMutedChange: (service: string, cb: (muted: boolean) => void) => {
      const sub = { service, cb };
      subscribers.add(sub);
      return () => void subscribers.delete(sub);
    },
  });
  return { bridge, change, setCalls, played, subscribers };
}

/** Opens the channel header's "Channel actions" menu. Null when it has none. */
export function openChannelActions(root: HTMLElement): HTMLElement | null {
  root.querySelector('.sf-main__actions')?.dispatchEvent(new CustomEvent('void-open'));
  flush();
  return root.querySelector('.sf-main__actions void-menu');
}

/** The labels in the "Channel actions" menu, opening it. */
export function channelActions(root: HTMLElement): (string | undefined)[] {
  const menu = openChannelActions(root);
  return Array.from(menu?.querySelectorAll('void-menu-item') ?? []).map((i) => i.textContent?.trim());
}

/** Chooses an action by its label in the "Channel actions" menu. */
export function chooseChannelAction(root: HTMLElement, label: string): void {
  const menu = openChannelActions(root);
  const item = Array.from(menu?.querySelectorAll('void-menu-item') ?? []).find((i) => i.textContent?.trim() === label);
  if (!item) throw new Error(`no channel action "${label}"`);
  menu!.dispatchEvent(new CustomEvent('void-select', { detail: { value: item.getAttribute('value') } }));
  flush();
}

/** Makes `@workfort/ui/time` read the host's settings from the page again, as an event without details does. */
export function syncHostTime(): void {
  for (const name of ['workfort:hour-cycle', 'workfort:time-zone']) window.dispatchEvent(new CustomEvent(name, { detail: {} }));
}
