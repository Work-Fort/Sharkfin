// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createRoot, createSignal, flush } from 'solid-js';
import type { LiveDesignSession, SharkfinClient } from '@workfort/sharkfin-client';
import { createLiveDesignStore } from '../../src/stores/live-designs';

const design = (over: Partial<LiveDesignSession> = {}): LiveDesignSession => ({
  id: 'ld_1', channelId: 'c-1', channel: 'stand', ownerIdentityId: 'o', owner: 'cad-agent', ownerType: 'agent', title: 'Phone stand',
  kind: 'artifact', status: 'live', revision: 1, messageId: 1, startedAt: '2026-12-31T09:00:00Z', updatedAt: '2026-12-31T09:00:00Z',
  attachmentId: 'att_1', ...over,
});

let dispose = () => {};
afterEach(() => dispose());
beforeEach(() => sessionStorage.clear());

function setup(lists: Record<string, LiveDesignSession[]>) {
  const listeners = new Map<string, (data?: unknown) => void>();
  const client = {
    on: (name: string, fn: () => void) => listeners.set(name, fn),
    off: (name: string) => listeners.delete(name),
    listLiveDesigns: vi.fn(async (channel: string) => lists[channel] ?? []),
    getLiveDesign: vi.fn(async (id: string) => design({ id })),
    reportLiveDesignError: vi.fn(async () => true),
  };
  const [channel, setChannel] = createSignal('stand');
  const store = createRoot((d) => {
    dispose = d;
    return createLiveDesignStore(client as unknown as SharkfinClient, channel, () => true);
  });
  const settle = async () => {
    flush();
    await new Promise((r) => setTimeout(r));
    flush();
  };
  const emit = (name: string, data?: unknown) => {
    listeners.get(name)?.(data);
    flush();
  };
  return { client, store, setChannel, settle, emit, listeners, lists };
}

describe('live design store', () => {
  it('loads the channel on show, and again after a reconnect', async () => {
    const { client, store, settle, emit, lists } = setup({ stand: [design()] });
    await settle();
    expect(store.get('ld_1')?.revision).toBe(1);
    lists.stand = [design({ revision: 4 })];
    emit('reconnect');
    await settle();
    expect(client.listLiveDesigns).toHaveBeenCalledTimes(2);
    expect(store.get('ld_1')?.revision).toBe(4);
  });

  it('ignores a stale revision', async () => {
    const { store, settle, emit } = setup({ stand: [design({ revision: 3 })] });
    await settle();
    emit('live_design.changed', { session: design({ revision: 2, title: 'Old' }) });
    expect(store.get('ld_1')).toMatchObject({ revision: 3, title: 'Phone stand' });
  });

  it('opens only when asked, stays on that design, and keeps it per channel', async () => {
    const { store, settle, emit, setChannel } = setup({ stand: [design()] });
    await settle();
    expect(store.shown()).toBeUndefined();
    store.show(store.get('ld_1')!);
    flush();
    emit('live_design.changed', { session: design({ id: 'ld_2', startedAt: '2026-12-31T10:00:00Z' }) });
    expect(store.inChannel().map((d) => d.id)).toEqual(['ld_2', 'ld_1']);
    expect(store.shown()?.id).toBe('ld_1');
    setChannel('other');
    await settle();
    expect(store.shown()).toBeUndefined();
    setChannel('stand');
    await settle();
    expect(store.shown()?.id).toBe('ld_1');
    store.close(store.get('ld_1')!);
    flush();
    emit('live_design.changed', { session: design({ revision: 2 }) });
    expect(store.shown()).toBeUndefined();
  });

  it('gets an announced design once', async () => {
    const { client, store, settle } = setup({});
    await settle();
    store.ensure('ld_9');
    store.ensure('ld_9');
    await settle();
    expect(client.getLiveDesign).toHaveBeenCalledTimes(1);
    expect(store.get('ld_9')).toBeDefined();
  });

  it('stops listening when it is disposed', () => {
    const { listeners } = setup({});
    dispose();
    expect(listeners.size).toBe(0);
  });
});
