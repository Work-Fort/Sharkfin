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
    markRead: vi.fn().mockResolvedValue(undefined),
    readCursors: vi.fn().mockResolvedValue({ channel: '', latestMessageId: 0, cursors: [] }),
    renameChannel: vi.fn().mockResolvedValue(undefined),
    setChannelPublic: vi.fn().mockResolvedValue(undefined),
    setChannelNotify: vi.fn().mockResolvedValue({ channel: '', notifyLevel: 'all' }),
    dmList: vi.fn().mockResolvedValue([]),
    dmOpen: vi.fn().mockResolvedValue({ channel: 'dm-1', participant: 'user', created: false }),
    capabilities: vi.fn().mockResolvedValue([]),
    addReaction: vi.fn().mockResolvedValue({ messageId: 0, channel: '', emoji: '', added: true, changed: true, reactions: [] }),
    removeReaction: vi.fn().mockResolvedValue({ messageId: 0, channel: '', emoji: '', added: false, changed: true, reactions: [] }),
    toggleReaction: vi.fn().mockResolvedValue({ messageId: 0, channel: '', emoji: '', added: true, changed: true, reactions: [] }),
    a2uiChecklistToggle: vi.fn().mockResolvedValue({ messageId: 0, seq: 0, channel: '', itemId: '', checked: true, done: 0, total: 0, completed: false, checklistState: [] }),
    listReactions: vi.fn().mockResolvedValue([]),
    mediaConfig: vi.fn().mockResolvedValue({ enabled: false }),
    uploadAttachment: vi.fn(),
    deletePendingAttachment: vi.fn().mockResolvedValue(undefined),
    attachmentUrls: vi.fn().mockResolvedValue({}),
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
