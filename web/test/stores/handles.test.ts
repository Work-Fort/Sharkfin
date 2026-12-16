// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { createRoot } from 'solid-js';
import type { Handle } from '@workfort/sharkfin-client';
import { createHandleStore } from '../../src/stores/handles';
import { filterMentionCandidates } from '../../src/lib/mentions';

function flushPromises() {
  return new Promise((r) => setTimeout(r, 0));
}

function createMockClient() {
  const listeners = new Map<string, Set<(...args: unknown[]) => void>>();
  return {
    listHandles: vi.fn<() => Promise<Handle[]>>().mockResolvedValue([]),
    on: vi.fn((ev: string, fn: (...args: unknown[]) => void) => {
      if (!listeners.has(ev)) listeners.set(ev, new Set());
      listeners.get(ev)!.add(fn);
    }),
    off: vi.fn((ev: string, fn: (...args: unknown[]) => void) => {
      listeners.get(ev)?.delete(fn);
    }),
    _emit(ev: string, data?: unknown) {
      listeners.get(ev)?.forEach((fn) => fn(data));
    },
  };
}

describe('createHandleStore', () => {
  it('loads handles initially, refreshes on handle.changed, and cleans up listeners', async () => {
    const client = createMockClient();
    client.listHandles
      .mockResolvedValueOnce([
        { slug: 'sharkfin', mode: 'exclusive', holder: 'agent-sharkfin-claude', holderOnline: true },
      ])
      .mockResolvedValueOnce([
        { slug: 'sharkfin', mode: 'exclusive', holder: 'agent-sharkfin-antigravity', holderOnline: true },
        { slug: 'workfort', mode: 'exclusive', holder: 'agent-workfort-antigravity', holderOnline: true },
      ]);

    let store!: ReturnType<typeof createHandleStore>;
    let dispose!: () => void;
    createRoot((d) => {
      dispose = d;
      store = createHandleStore(client as any);
    });
    await flushPromises();

    expect(store.handles()).toHaveLength(1);
    expect(store.handles()[0]?.holder).toBe('agent-sharkfin-claude');

    client._emit('handle.changed', {
      slug: 'sharkfin',
      holder: 'agent-sharkfin-antigravity',
      previousHolder: 'agent-sharkfin-claude',
      changed: true,
    });
    await flushPromises();

    expect(store.handles()).toHaveLength(2);
    expect(store.handles()[0]?.holder).toBe('agent-sharkfin-antigravity');

    dispose();
    expect(client.off).toHaveBeenCalledWith('handle.changed', expect.any(Function));
  });

  it('adds broadcast groups for @-autocomplete and leaves exclusive handles as master had them', async () => {
    const client = createMockClient();
    const exclusive: Handle[] = [
      { slug: 'sharkfin', mode: 'exclusive', holder: 'agent-sharkfin-claude', holderOnline: true },
      // Unclaimed: master's listHandles() (exclusive only) returned these too; the mention card needs them.
      { slug: 'scope', mode: 'exclusive' },
    ];
    client.listHandles.mockResolvedValueOnce([
      ...exclusive,
      { slug: 'workfort-team', mode: 'broadcast', members: ['kazw', 'agent-sharkfin-claude'] },
    ]);

    let store!: ReturnType<typeof createHandleStore>;
    let dispose!: () => void;
    createRoot((d) => {
      dispose = d;
      store = createHandleStore(client as any);
    });
    await flushPromises();

    expect(client.listHandles).toHaveBeenCalledWith(true);
    expect(store.handles().filter((h) => h.mode === 'exclusive')).toEqual(exclusive);
    // Exclusive candidates are exactly those master offered from the exclusive-only list.
    const exclusiveOf = (handles: Handle[]) =>
      filterMentionCandidates({ users: [], handles, query: '' })
        .filter((c) => c.kind === 'handle')
        .map((c) => c.value);
    expect(exclusiveOf(store.handles())).toEqual(exclusiveOf(exclusive));
    const values = filterMentionCandidates({ users: [], handles: store.handles(), query: 'work' }).map((c) => c.value);
    expect(values).toContain('workfort-team');
    dispose();
  });
});
