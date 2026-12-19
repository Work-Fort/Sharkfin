import { describe, it, expect, vi, afterEach } from 'vitest';
import { createRoot, createSignal, flush } from 'solid-js';
import { createUnreadStore, isMentioningUser, READ_SYNC_DEBOUNCE_MS } from '../../src/stores/unread';
import { createMockClient, flushPromises } from '../helpers';
import type { BroadcastMessage, UnreadCount } from '@workfort/sharkfin-client';

describe('createUnreadStore', () => {
  it('fetches unread counts on creation', async () => {
    const client = createMockClient();
    const counts: UnreadCount[] = [
      { channel: 'general', type: 'public', unreadCount: 3, mentionCount: 1 },
    ];
    client.unreadCounts.mockResolvedValue(counts);

    let store!: ReturnType<typeof createUnreadStore>;
    const [active] = createSignal('');

    createRoot(() => {
      store = createUnreadStore(client, active);
    });

    await flushPromises();
    expect(store.unreads()).toEqual(counts);
    expect(store.totalUnread()).toBe(3);
  });

  it('increments unread on message in non-active channel', async () => {
    const client = createMockClient();
    client.unreadCounts.mockResolvedValue([
      { channel: 'general', type: 'public', unreadCount: 0, mentionCount: 0 },
      { channel: 'random', type: 'public', unreadCount: 0, mentionCount: 0 },
    ]);

    let store!: ReturnType<typeof createUnreadStore>;
    const [active] = createSignal('general');

    createRoot(() => {
      store = createUnreadStore(client, active);
    });

    await flushPromises();

    client._emit('message', {
      id: 1, channel: 'random', channelType: 'public',
      from: 'alice', body: 'hey', sentAt: '2026-03-15T09:00:00Z',
    } as BroadcastMessage);

    const random = store.unreads().find((u) => u.channel === 'random');
    expect(random?.unreadCount).toBe(1);
    expect(store.totalUnread()).toBe(1);
  });

  it('does not increment unread for active channel', async () => {
    const client = createMockClient();
    client.unreadCounts.mockResolvedValue([
      { channel: 'general', type: 'public', unreadCount: 0, mentionCount: 0 },
    ]);

    let store!: ReturnType<typeof createUnreadStore>;
    const [active] = createSignal('general');

    createRoot(() => {
      store = createUnreadStore(client, active);
    });

    await flushPromises();

    client._emit('message', {
      id: 1, channel: 'general', channelType: 'public',
      from: 'alice', body: 'hey', sentAt: '2026-03-15T09:00:00Z',
    } as BroadcastMessage);

    expect(store.totalUnread()).toBe(0);
  });

  it('resets unread and marks read on channel switch', async () => {
    const client = createMockClient();
    client.unreadCounts.mockResolvedValue([
      { channel: 'general', type: 'public', unreadCount: 5, mentionCount: 2 },
      { channel: 'random', type: 'public', unreadCount: 3, mentionCount: 0 },
    ]);

    let store!: ReturnType<typeof createUnreadStore>;
    const [active, setActive] = createSignal('');

    createRoot(() => {
      store = createUnreadStore(client, active);
    });
    setActive('general');
    flush();

    await flushPromises();

    const general = store.unreads().find((u) => u.channel === 'general');
    expect(general?.unreadCount).toBe(0);
    expect(general?.mentionCount).toBe(0);
    expect(client.markRead).toHaveBeenCalledWith('general');
  });

  it('skips markRead for non-member channels and catches rejections', async () => {
    const client = createMockClient();
    client.unreadCounts.mockResolvedValue([]);
    client.markRead.mockRejectedValue(new Error('you are not a participant of this channel'));

    const [active, setActive] = createSignal('');
    createRoot(() => {
      createUnreadStore(client, active, (ch) => ch === 'joined');
    });
    setActive('preview-only');
    flush();

    await flushPromises();
    expect(client.markRead).not.toHaveBeenCalled();

    // Even when a member call rejects asynchronously, it is caught cleanly.
    const [a2, setA2] = createSignal('');
    createRoot(() => {
      createUnreadStore(client, a2, () => true);
    });
    setA2('joined');
    flush();

    await flushPromises();
    expect(client.markRead).toHaveBeenCalledWith('joined');
  });

  it('renames matching unread channel on channel.renamed event', async () => {
    const client = createMockClient();
    client.unreadCounts.mockResolvedValue([
      { channel: 'agent-ops', type: 'channel', unreadCount: 4, mentionCount: 1 },
    ]);

    let store!: ReturnType<typeof createUnreadStore>;
    const [active] = createSignal('general');
    createRoot(() => {
      store = createUnreadStore(client, active);
    });
    await flushPromises();

    client._emit('channel.renamed', {
      id: 2,
      uuid: 'uuid-ops',
      oldName: 'agent-ops',
      newName: 'ops',
    });

    expect(store.unreads()).toEqual([
      { channel: 'ops', type: 'channel', unreadCount: 4, mentionCount: 1 },
    ]);
  });

  it('marks live active-channel messages read when visible, and skips markRead while hidden', async () => {
    const client = createMockClient();
    client.unreadCounts.mockResolvedValue([]);

    let hidden = false;
    const origDesc = Object.getOwnPropertyDescriptor(document, 'hidden');
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });

    try {
      let store!: ReturnType<typeof createUnreadStore>;
      const [active] = createSignal('sharkfin');
      createRoot(() => {
        store = createUnreadStore(client, active);
      });
      await flushPromises();
      client.markRead.mockClear();

      // Visible active channel -> live message advances read cursor.
      client._emit('message', {
        id: 25,
        channel: 'sharkfin',
        channelType: 'channel',
        from: 'agent-ops',
        body: 'new ping',
        sentAt: '2026-12-12T00:00:00Z',
      } as BroadcastMessage);
      expect(client.markRead).toHaveBeenCalledWith('sharkfin', 25);

      // Hidden/backgrounded -> must NOT markRead; increments unread count instead.
      client.markRead.mockClear();
      hidden = true;
      client._emit('message', {
        id: 26,
        channel: 'sharkfin',
        channelType: 'channel',
        from: 'agent-ops',
        body: 'while hidden',
        sentAt: '2026-12-12T00:01:00Z',
      } as BroadcastMessage);
      expect(client.markRead).not.toHaveBeenCalled();
      expect(store.unreads().find((u) => u.channel === 'sharkfin')?.unreadCount).toBe(1);
    } finally {
      if (origDesc) {
        Object.defineProperty(document, 'hidden', origDesc);
      } else {
        delete (document as { hidden?: boolean }).hidden;
      }
    }
  });

  it('tracks live @mention counts for currentUsername and exposes totalMentions', async () => {
    const client = createMockClient();
    client.unreadCounts.mockResolvedValue([]);

    let store!: ReturnType<typeof createUnreadStore>;
    const [active] = createSignal('general');
    const [me] = createSignal('kazw');

    createRoot(() => {
      store = createUnreadStore(client, active, undefined, me);
    });
    await flushPromises();

    // Non-mention on another channel -> unreadCount=1, mentionCount=0
    client._emit('message', {
      id: 1, channel: 'sharkfin', channelType: 'channel',
      from: 'alice', body: 'hello all', sentAt: '2026-12-12T00:00:00Z',
    } as BroadcastMessage);
    // Explicit mention -> unreadCount=2, mentionCount=1
    client._emit('message', {
      id: 2, channel: 'sharkfin', channelType: 'channel',
      from: 'alice', body: 'hey @kazw', mentions: ['kazw'], sentAt: '2026-12-12T00:01:00Z',
    } as BroadcastMessage);
    // Self-sent message -> ignored
    client._emit('message', {
      id: 3, channel: 'sharkfin', channelType: 'channel',
      from: 'kazw', body: 'test @kazw', sentAt: '2026-12-12T00:02:00Z',
    } as BroadcastMessage);

    const sf = store.unreads().find((u) => u.channel === 'sharkfin');
    expect(sf?.unreadCount).toBe(2);
    expect(sf?.mentionCount).toBe(1);
    expect(store.totalMentions()).toBe(1);
  });

  it('captures entryUnread on channel switch and clears it via markChannelRead', async () => {
    const client = createMockClient();
    client.unreadCounts.mockResolvedValue([
      { channel: 'general', type: 'channel', unreadCount: 0, mentionCount: 0 },
      { channel: 'sharkfin', type: 'channel', unreadCount: 4, mentionCount: 1 },
    ]);

    let store!: ReturnType<typeof createUnreadStore>;
    const [active, setActive] = createSignal('general');
    createRoot(() => {
      store = createUnreadStore(client, active);
    });
    await flushPromises();
    expect(store.entryUnread()).toBeNull();

    setActive('sharkfin');
    await flushPromises();
    expect(store.entryUnread()).toEqual({ channel: 'sharkfin', count: 4 });

    client.markRead.mockClear();
    store.markChannelRead('sharkfin');
    flush();
    expect(client.markRead).toHaveBeenCalledWith('sharkfin');
    expect(store.entryUnread()).toBeNull();
  });

  it('ignores body mentions when the sender supplied an explicit list', async () => {
    const client = createMockClient();
    client.unreadCounts.mockResolvedValue([]);
    let store!: ReturnType<typeof createUnreadStore>;
    createRoot(() => {
      store = createUnreadStore(client, () => 'general', undefined, () => 'kazw');
    });
    await flushPromises();

    const base = {
      channel: 'random', channelType: 'channel', from: 'flow',
      sentAt: '2026-12-15T09:00:00Z', mentionsExplicit: true,
    };
    client._emit('message', { ...base, id: 1, body: 'hey @kazw' });
    expect(store.unreads()[0]).toMatchObject({ unreadCount: 1, mentionCount: 0 });
    client._emit('message', { ...base, id: 2, body: 'hey', mentions: ['kazw'] });
    expect(store.unreads()[0]).toMatchObject({ unreadCount: 2, mentionCount: 1 });
  });

  describe('markAllRead', () => {
    it('zeroes unread member channels and marks only those read', async () => {
      const client = createMockClient();
      client.unreadCounts.mockResolvedValue([
        { channel: 'general', type: 'public', unreadCount: 4, mentionCount: 1 },
        { channel: 'random', type: 'public', unreadCount: 0, mentionCount: 0 },
        { channel: 'dm-1', type: 'dm', unreadCount: 2, mentionCount: 0 },
        { channel: 'lurk', type: 'public', unreadCount: 3, mentionCount: 0 },
      ]);
      let store!: ReturnType<typeof createUnreadStore>;
      const [active] = createSignal('');
      createRoot(() => {
        store = createUnreadStore(client, active, (ch) => ch !== 'lurk');
      });
      await flushPromises();

      await store.markAllRead();

      expect(client.markRead.mock.calls.map((c) => c[0]).sort()).toEqual(['dm-1', 'general']);
      expect(store.unreads().find((u) => u.channel === 'general')?.unreadCount).toBe(0);
      expect(store.unreads().find((u) => u.channel === 'dm-1')?.unreadCount).toBe(0);
      expect(store.unreads().find((u) => u.channel === 'lurk')?.unreadCount).toBe(3);
      expect(store.totalMentions()).toBe(0);
    });

    it('sends mark_read in batches of 8', async () => {
      const client = createMockClient();
      const counts = Array.from({ length: 20 }, (_, i) => ({
        channel: `ch-${i}`, type: 'public', unreadCount: 1, mentionCount: 0,
      }));
      client.unreadCounts.mockResolvedValue(counts);
      let inFlight = 0;
      let peak = 0;
      client.markRead.mockImplementation(async () => {
        inFlight++;
        peak = Math.max(peak, inFlight);
        await new Promise((r) => setTimeout(r, 1));
        inFlight--;
      });
      let store!: ReturnType<typeof createUnreadStore>;
      const [active] = createSignal('');
      createRoot(() => {
        store = createUnreadStore(client, active);
      });
      await flushPromises();
      client.markRead.mockClear();

      await store.markAllRead();

      expect(client.markRead).toHaveBeenCalledTimes(20);
      expect(peak).toBeLessThanOrEqual(8);
      expect(store.totalUnread()).toBe(0);
    });

    it('survives a rejected mark_read and keeps going', async () => {
      const client = createMockClient();
      client.unreadCounts.mockResolvedValue([
        { channel: 'a', type: 'public', unreadCount: 1, mentionCount: 0 },
        { channel: 'b', type: 'public', unreadCount: 1, mentionCount: 0 },
      ]);
      client.markRead.mockImplementation(async (ch: string) => {
        if (ch === 'a') throw new Error('boom');
      });
      let store!: ReturnType<typeof createUnreadStore>;
      const [active] = createSignal('');
      createRoot(() => {
        store = createUnreadStore(client, active);
      });
      await flushPromises();

      await expect(store.markAllRead()).resolves.toBeUndefined();
      expect(client.markRead).toHaveBeenCalledWith('b');
      expect(store.totalUnread()).toBe(0);
    });

    it('does nothing when nothing is unread', async () => {
      const client = createMockClient();
      client.unreadCounts.mockResolvedValue([
        { channel: 'a', type: 'public', unreadCount: 0, mentionCount: 0 },
      ]);
      let store!: ReturnType<typeof createUnreadStore>;
      const [active] = createSignal('');
      createRoot(() => {
        store = createUnreadStore(client, active);
      });
      await flushPromises();
      client.markRead.mockClear();

      await store.markAllRead();
      expect(client.markRead).not.toHaveBeenCalled();
    });
  });
});

describe('isMentioningUser scoped packages', () => {
  const msg = (body: string) => ({ from: 'alice', body, channel: 'general' }) as unknown as BroadcastMessage;
  it('does not count scoped package paths as mentions', () => {
    expect(isMentioningUser(msg('update @workfort/auth'), 'workfort')).toBe(false);
    expect(isMentioningUser(msg('bump @workfort/auth@0.23.0'), 'workfort')).toBe(false);
  });
  it('still counts real and mixed mentions', () => {
    expect(isMentioningUser(msg('hey @workfort.'), 'workfort')).toBe(true);
    expect(isMentioningUser(msg('update @workfort/auth, @workfort'), 'workfort')).toBe(true);
  });
});

// Other sessions of the same identity read channels (#sharkfin#2181).
describe('createUnreadStore cross-session read sync', () => {
  const seeded = (): UnreadCount[] => [
    { channel: 'a', type: 'public', unreadCount: 3, mentionCount: 1 },
    { channel: 'b', type: 'public', unreadCount: 2, mentionCount: 0 },
  ];
  const cursor = (channel: string, username = 'me') => ({
    channel, username, type: 'user', lastReadMessageId: 10, updatedAt: '2026-12-19T00:00:00Z',
  });

  function setup(active = '') {
    vi.useFakeTimers();
    const client = createMockClient();
    client.unreadCounts.mockResolvedValue(seeded());
    const [activeCh] = createSignal(active);
    const [me] = createSignal('me');
    let store!: ReturnType<typeof createUnreadStore>;
    let dispose!: () => void;
    createRoot((d) => {
      dispose = d;
      store = createUnreadStore(client, activeCh, undefined, me);
    });
    return { client, store, dispose: () => dispose() };
  }

  // flushPromises() waits on a real timer; under fake timers advance instead.
  const flushFake = async () => {
    await vi.advanceTimersByTimeAsync(0);
    flush();
  };
  const settle = async (ms = READ_SYNC_DEBOUNCE_MS) => {
    await vi.advanceTimersByTimeAsync(ms);
    await flushFake();
  };

  afterEach(() => {
    vi.useRealTimers();
  });

  it('refetches once after a self read_cursor.updated and clears that channel', async () => {
    const { client, store, dispose } = setup();
    await settle(0);
    expect(store.totalUnread()).toBe(5);
    client.unreadCounts.mockClear();
    client.unreadCounts.mockResolvedValue([
      { channel: 'a', type: 'public', unreadCount: 0, mentionCount: 0 },
      { channel: 'b', type: 'public', unreadCount: 2, mentionCount: 0 },
    ]);

    client._emit('read_cursor.updated', cursor('a'));
    await settle(READ_SYNC_DEBOUNCE_MS - 1);
    expect(client.unreadCounts).not.toHaveBeenCalled();
    await settle(1);

    expect(client.unreadCounts).toHaveBeenCalledTimes(1);
    expect(store.unreads().find((u) => u.channel === 'a')?.unreadCount).toBe(0);
    expect(store.unreads().find((u) => u.channel === 'b')?.unreadCount).toBe(2);
    dispose();
  });

  it('ignores read_cursor.updated from other users', async () => {
    const { client, dispose } = setup();
    await settle(0);
    client.unreadCounts.mockClear();
    client._emit('read_cursor.updated', cursor('a', 'alice'));
    client._emit('read_cursor.updated', cursor('a', 'Me'));
    await settle(1000);
    expect(client.unreadCounts).not.toHaveBeenCalled();
    dispose();
  });

  it('collapses a burst of self events into one refetch', async () => {
    const { client, dispose } = setup();
    await settle(0);
    client.unreadCounts.mockClear();
    for (let i = 0; i < 10; i++) {
      client._emit('read_cursor.updated', cursor(i % 2 ? 'a' : 'b'));
      await vi.advanceTimersByTimeAsync(20);
    }
    await settle(1000);
    expect(client.unreadCounts).toHaveBeenCalledTimes(1);
    dispose();
  });

  it('keeps the active visible channel zeroed after a refetch', async () => {
    const { client, store, dispose } = setup('a');
    await settle(0);
    expect(store.unreads().find((u) => u.channel === 'a')?.unreadCount).toBe(0);
    client.unreadCounts.mockResolvedValue(seeded());
    client._emit('read_cursor.updated', cursor('b'));
    await settle();
    expect(store.unreads().find((u) => u.channel === 'a')?.unreadCount).toBe(0);
    expect(store.unreads().find((u) => u.channel === 'b')?.unreadCount).toBe(2);
    dispose();
  });

  it('drops an in-flight refetch overtaken by a newer local message', async () => {
    const { client, store, dispose } = setup();
    await settle(0);
    let resolveStale!: (c: UnreadCount[]) => void;
    client.unreadCounts.mockImplementationOnce(
      () => new Promise<UnreadCount[]>((r) => { resolveStale = r; }),
    );
    client._emit('read_cursor.updated', cursor('a'));
    await settle();
    expect(resolveStale).toBeTypeOf('function');

    // A message for b arrives while the refetch is in flight.
    client._emit('message', {
      id: 11, channel: 'b', channelType: 'public', from: 'alice', body: 'hi', sentAt: '2026-12-19T00:00:00Z',
    } as BroadcastMessage);
    expect(store.unreads().find((u) => u.channel === 'b')?.unreadCount).toBe(3);

    // The stale response (taken before the message) must not roll b back.
    client.unreadCounts.mockResolvedValue([
      { channel: 'a', type: 'public', unreadCount: 0, mentionCount: 0 },
      { channel: 'b', type: 'public', unreadCount: 3, mentionCount: 0 },
    ]);
    resolveStale([
      { channel: 'a', type: 'public', unreadCount: 0, mentionCount: 0 },
      { channel: 'b', type: 'public', unreadCount: 2, mentionCount: 0 },
    ]);
    await flushFake();
    expect(store.unreads().find((u) => u.channel === 'b')?.unreadCount).toBe(3);

    // A retry picks up the newer server state.
    await settle();
    expect(store.unreads().find((u) => u.channel === 'a')?.unreadCount).toBe(0);
    expect(store.unreads().find((u) => u.channel === 'b')?.unreadCount).toBe(3);
    dispose();
  });

  it('drops an in-flight refetch overtaken by markAllRead', async () => {
    const { client, store, dispose } = setup();
    await settle(0);
    let resolveStale!: (c: UnreadCount[]) => void;
    client.unreadCounts.mockImplementationOnce(
      () => new Promise<UnreadCount[]>((r) => { resolveStale = r; }),
    );
    client._emit('read_cursor.updated', cursor('a'));
    await settle();
    await store.markAllRead();
    expect(store.totalUnread()).toBe(0);
    client.unreadCounts.mockResolvedValue([]);
    resolveStale(seeded());
    await flushFake();
    expect(store.totalUnread()).toBe(0);
    dispose();
  });

  it('cleans up the timer and listener on disposal', async () => {
    const { client, dispose } = setup();
    await settle(0);
    client.unreadCounts.mockClear();
    client._emit('read_cursor.updated', cursor('a'));
    dispose();
    expect(client.off).toHaveBeenCalledWith('read_cursor.updated', expect.any(Function));
    client._emit('read_cursor.updated', cursor('b'));
    await settle(1000);
    expect(client.unreadCounts).not.toHaveBeenCalled();
    expect(vi.getTimerCount()).toBe(0);
  });
});
