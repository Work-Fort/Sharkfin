import { describe, it, expect, vi } from 'vitest';
import { createRoot, createSignal, flush } from 'solid-js';
import { createMessageStore } from '../../src/stores/messages';
import { createMockClient, flushPromises } from '../helpers';
import type { BroadcastMessage, Message } from '@workfort/sharkfin-client';

describe('createMessageStore', () => {
  it('fetches history when active channel is set', async () => {
    const client = createMockClient();
    const msgs: Message[] = [
      { id: 1, from: 'alice', body: 'hello', sentAt: '2026-03-15T09:00:00Z' },
    ];
    client.history.mockResolvedValue(msgs);

    let store!: ReturnType<typeof createMessageStore>;
    const [active, setActive] = createSignal('general');

    createRoot(() => {
      store = createMessageStore(client, active);
    });

    await flushPromises();
    expect(client.history).toHaveBeenCalledWith('general', { limit: 50 });
    expect(store.messages()).toEqual(msgs);
  });

  it('refetches history on channel switch', async () => {
    const client = createMockClient();
    client.history.mockResolvedValue([]);

    let store!: ReturnType<typeof createMessageStore>;
    const [active, setActive] = createSignal('general');

    createRoot(() => {
      store = createMessageStore(client, active);
    });
    setActive('random');
    flush();

    await flushPromises();
    expect(client.history).toHaveBeenCalledWith('random', { limit: 50 });
  });

  it('appends broadcast messages for active channel', async () => {
    const client = createMockClient();
    client.history.mockResolvedValue([]);

    let store!: ReturnType<typeof createMessageStore>;
    const [active] = createSignal('general');

    createRoot(() => {
      store = createMessageStore(client, active);
    });

    await flushPromises();

    const broadcast: BroadcastMessage = {
      id: 2,
      channel: 'general',
      channelType: 'public',
      from: 'bob',
      body: 'hey',
      sentAt: '2026-03-15T09:01:00Z',
    };
    client._emit('message', broadcast);

    expect(store.messages()).toHaveLength(1);
    expect(store.messages()[0].body).toBe('hey');
  });

  it('restyles loaded messages when an admin changes the sender type', async () => {
    const client = createMockClient();
    client.history.mockResolvedValue([
      { id: 1, from: 'flow', fromType: 'agent', body: 'a', sentAt: '2026-03-15T09:00:00Z' },
      { id: 2, from: 'bob', fromType: 'agent', body: 'b', sentAt: '2026-03-15T09:00:00Z' },
    ]);
    let store!: ReturnType<typeof createMessageStore>;
    createRoot(() => {
      store = createMessageStore(client, () => 'general');
    });
    await flushPromises();

    client._emit('presence', { username: 'bob', status: 'online', state: 'idle' });
    client._emit('presence', { username: 'flow', status: 'offline', type: 'service' });
    expect(store.messages().map((m) => m.fromType)).toEqual(['service', 'agent']);
  });

  it('does not append messages for other channels', async () => {
    const client = createMockClient();
    client.history.mockResolvedValue([]);

    let store!: ReturnType<typeof createMessageStore>;
    const [active] = createSignal('general');

    createRoot(() => {
      store = createMessageStore(client, active);
    });

    await flushPromises();

    client._emit('message', {
      id: 3, channel: 'random', channelType: 'public',
      from: 'bob', body: 'hey', sentAt: '2026-03-15T09:01:00Z',
    } as BroadcastMessage);

    expect(store.messages()).toHaveLength(0);
  });

  it('deduplicates incoming broadcast messages by id', async () => {
    const client = createMockClient();
    client.history.mockResolvedValue([
      { id: 10, from: 'alice', body: 'initial', sentAt: '2026-03-15T09:00:00Z' },
    ]);

    let store!: ReturnType<typeof createMessageStore>;
    const [active] = createSignal('general');

    createRoot(() => {
      store = createMessageStore(client, active);
    });
    await flushPromises();

    client._emit('message', {
      id: 10, channel: 'general', channelType: 'public',
      from: 'alice', body: 'initial', sentAt: '2026-03-15T09:00:00Z',
    } as BroadcastMessage);
    client._emit('message', {
      id: 11, channel: 'general', channelType: 'public',
      from: 'bob', body: 'new one', sentAt: '2026-03-15T09:01:00Z',
    } as BroadcastMessage);
    client._emit('message', {
      id: 11, channel: 'general', channelType: 'public',
      from: 'bob', body: 'new one', sentAt: '2026-03-15T09:01:00Z',
    } as BroadcastMessage);

    expect(store.messages().map((m) => m.id)).toEqual([10, 11]);
  });

  it('refresh re-fetches history and preserves newer live messages without duplicates', async () => {
    const client = createMockClient();
    client.history.mockResolvedValueOnce([
      { id: 1, from: 'alice', body: 'first', sentAt: '2026-03-15T09:00:00Z' },
    ]);

    let store!: ReturnType<typeof createMessageStore>;
    const [active] = createSignal('general');

    createRoot(() => {
      store = createMessageStore(client, active);
    });
    await flushPromises();

    // Deferred history fetch so we can simulate a live broadcast arriving mid-flight.
    let resolveHistory!: (msgs: Message[]) => void;
    client.history.mockImplementationOnce(
      () => new Promise<Message[]>((resolve) => { resolveHistory = resolve; }),
    );

    const refreshPromise = store.refresh();
    client._emit('message', {
      id: 4, channel: 'general', channelType: 'public',
      from: 'carol', body: 'live-4', sentAt: '2026-03-15T09:03:00Z',
    } as BroadcastMessage);

    resolveHistory([
      { id: 1, from: 'alice', body: 'first', sentAt: '2026-03-15T09:00:00Z' },
      { id: 2, from: 'bob', body: 'missed-2', sentAt: '2026-03-15T09:01:00Z' },
      { id: 3, from: 'bob', body: 'missed-3', sentAt: '2026-03-15T09:02:00Z' },
    ]);
    await refreshPromise;

    expect(store.messages().map((m) => m.id)).toEqual([1, 2, 3, 4]);
    expect(store.messages()[1].body).toBe('missed-2');
    expect(store.messages()[3].body).toBe('live-4');
  });

  it('refresh ignores stale response if active channel changes while in flight', async () => {
    const client = createMockClient();
    client.history.mockResolvedValueOnce([]);

    let store!: ReturnType<typeof createMessageStore>;
    const [active, setActive] = createSignal('general');

    createRoot(() => {
      store = createMessageStore(client, active);
    });
    await flushPromises();

    let resolveStale!: (msgs: Message[]) => void;
    client.history.mockImplementationOnce(
      () => new Promise<Message[]>((resolve) => { resolveStale = resolve; }),
    );
    const staleRefresh = store.refresh();

    client.history.mockResolvedValueOnce([
      { id: 99, from: 'bob', body: 'in random', sentAt: '2026-03-15T09:05:00Z' },
    ]);
    setActive('random');
    await flushPromises();

    resolveStale([
      { id: 10, from: 'alice', body: 'stale general', sentAt: '2026-03-15T09:04:00Z' },
    ]);
    await staleRefresh;

    expect(store.messages()).toEqual([
      { id: 99, from: 'bob', body: 'in random', sentAt: '2026-03-15T09:05:00Z' },
    ]);
  });

  it('sendMessage refreshes history after 150ms if broadcast does not arrive, and skips refresh if broadcast arrives', async () => {
    vi.useFakeTimers();
    try {
      const client = createMockClient();
      client.history.mockResolvedValue([]);

      let store!: ReturnType<typeof createMessageStore>;
      let dispose!: () => void;
      const [active] = createSignal('general');
      createRoot((d) => {
        dispose = d;
        store = createMessageStore(client, active);
      });
      await vi.advanceTimersByTimeAsync(10);

      // Case 1: broadcast missing -> fallback refresh brings message in
      client.history.mockClear();
      client.sendMessage.mockResolvedValueOnce(50);
      client.history.mockResolvedValueOnce([
        { id: 50, from: 'me', body: 'missed broadcast', sentAt: '2026-03-15T09:06:00Z' },
      ]);
      await store.sendMessage('missed broadcast');
      await vi.advanceTimersByTimeAsync(160);
      expect(client.history).toHaveBeenCalledWith('general', { limit: 50 });
      expect(store.messages().map((m) => m.id)).toEqual([50]);

      // Case 2: broadcast arrives immediately -> fallback timer skips redundant history call
      client.history.mockClear();
      client.sendMessage.mockResolvedValueOnce(51);
      await store.sendMessage('normal broadcast');
      client._emit('message', {
        id: 51, channel: 'general', channelType: 'public',
        from: 'me', body: 'normal broadcast', sentAt: '2026-03-15T09:07:00Z',
      } as BroadcastMessage);
      await vi.advanceTimersByTimeAsync(200);
      expect(client.history).not.toHaveBeenCalled();
      expect(store.messages().map((m) => m.id)).toEqual([50, 51]);

      dispose();
    } finally {
      vi.useRealTimers();
    }
  });

  it('keeps the unreadable mentions of a sent message across channel switches', async () => {
    const client = createMockClient();
    let store!: ReturnType<typeof createMessageStore>;
    const [active, setActive] = createSignal('alerts');
    createRoot(() => {
      store = createMessageStore(client, active);
    });
    await flushPromises();

    client.sendMessageResult.mockResolvedValueOnce({ id: 60, unreadableMentions: ['sharkfin'] });
    await store.sendMessage('@sharkfin look');
    client.sendMessageResult.mockResolvedValueOnce({ id: 61 });
    await store.sendMessage('nobody mentioned');
    setActive('general');
    await flushPromises();

    expect([...store.unreadableMentions()]).toEqual([[60, ['sharkfin']]]);
  });

  it('updates cached message channels on channel.renamed event', async () => {
    const client = createMockClient();
    client.history.mockResolvedValue([
      { id: 1, channel: 'agent-ops', from: 'alice', body: 'hi', sentAt: '2026-03-15T09:00:00Z' },
    ]);

    let store!: ReturnType<typeof createMessageStore>;
    const [active] = createSignal('agent-ops');
    createRoot(() => {
      store = createMessageStore(client, active);
    });
    await flushPromises();

    client._emit('channel.renamed', {
      id: 1,
      uuid: 'uuid-1',
      oldName: 'agent-ops',
      newName: 'ops',
    });

    expect(store.messages()[0]?.channel).toBe('ops');
  });

  it('paginates older history via loadOlder, updates hasMore, and ignores stale responses after channel switch', async () => {
    const client = createMockClient();
    const firstPage = Array.from({ length: 50 }, (_, idx) => ({
      id: 101 + idx,
      channel: 'general',
      from: 'alice',
      body: `msg-${101 + idx}`,
      sentAt: '2026-12-12T00:00:00Z',
    }));
    const olderPage = [
      { id: 99, channel: 'general', from: 'bob', body: 'older-99', sentAt: '2026-12-11T23:58:00Z' },
      { id: 100, channel: 'general', from: 'bob', body: 'older-100', sentAt: '2026-12-11T23:59:00Z' },
    ];
    client.history.mockResolvedValueOnce(firstPage);

    let store!: ReturnType<typeof createMessageStore>;
    const [active, setActive] = createSignal('general');
    createRoot(() => {
      store = createMessageStore(client, active);
    });
    await flushPromises();

    expect(store.hasMore()).toBe(true);
    expect(store.loadingOlder()).toBe(false);

    client.history.mockResolvedValueOnce(olderPage);
    const loaded = await store.loadOlder();
    expect(loaded).toBe(true);
    expect(client.history).toHaveBeenLastCalledWith('general', { before: 101, limit: 50 });
    expect(store.messages()[0]?.id).toBe(99);
    expect(store.messages()).toHaveLength(52);
    expect(store.hasMore()).toBe(false); // < 50 returned
    expect(store.loadingOlder()).toBe(false);

    // Channel switch with 50 messages starts a fresh page, and stale loadOlder from previous channel is ignored.
    const randomPage = Array.from({ length: 50 }, (_, idx) => ({
      id: 500 + idx,
      channel: 'random',
      from: 'carol',
      body: `r-${500 + idx}`,
      sentAt: '2026-12-12T01:00:00Z',
    }));
    client.history.mockResolvedValueOnce(randomPage);
    setActive('random');
    await flushPromises();
    expect(store.hasMore()).toBe(true);

    let resolveOlder!: (msgs: any[]) => void;
    client.history.mockReturnValueOnce(new Promise((r) => { resolveOlder = r; }));
    const staleLoad = store.loadOlder();

    client.history.mockResolvedValueOnce([
      { id: 700, channel: 'devops', from: 'dave', body: 'latest', sentAt: '2026-12-12T02:00:00Z' },
    ]);
    setActive('devops');
    await flushPromises();

    resolveOlder([{ id: 499, channel: 'random', from: 'carol', body: 'stale', sentAt: '2026-12-12T00:59:00Z' }]);
    expect(await staleLoad).toBe(false);
    expect(store.messages().map((m) => m.id)).toEqual([700]);
  });

  it('marks detachedFromTail when loadAroundMessage fetches an older window and re-attaches on refresh', async () => {
    const client = createMockClient();
    client.history.mockResolvedValueOnce([
      { id: 200, channel: 'general', from: 'alice', body: 'tail', sentAt: '2026-12-12T03:00:00Z' },
    ]);

    let store!: ReturnType<typeof createMessageStore>;
    const [active] = createSignal('general');
    createRoot(() => {
      store = createMessageStore(client, active);
    });
    await flushPromises();
    expect(store.detachedFromTail()).toBe(false);

    const beforeMsgs = [{ id: 10, channel: 'general', from: 'alice', body: 'target', sentAt: '2026-12-12T00:00:00Z' }];
    const afterMsgs = Array.from({ length: 25 }, (_, i) => ({
      id: 11 + i,
      channel: 'general',
      from: 'bob',
      body: `after-${11 + i}`,
      sentAt: '2026-12-12T00:01:00Z',
    }));
    client.history.mockResolvedValueOnce(beforeMsgs).mockResolvedValueOnce(afterMsgs);

    await store.loadAroundMessage(10);
    expect(store.detachedFromTail()).toBe(true);

    // Live tail broadcasts should not create gaps while viewing a detached historical window.
    client._emit('message', {
      id: 201,
      channel: 'general',
      channelType: 'public',
      from: 'bob',
      body: 'live-tail',
      sentAt: '2026-12-12T03:01:00Z',
    } as BroadcastMessage);
    expect(store.messages().some((m) => m.id === 201)).toBe(false);

    client.history.mockResolvedValueOnce([
      { id: 200, channel: 'general', from: 'alice', body: 'tail', sentAt: '2026-12-12T03:00:00Z' },
      { id: 201, channel: 'general', from: 'bob', body: 'live-tail', sentAt: '2026-12-12T03:01:00Z' },
    ]);
    await store.refresh();
    expect(store.detachedFromTail()).toBe(false);
    expect(store.messages().map((m) => m.id)).toEqual([200, 201]);
  });

  it('applies live reaction.added / reaction.removed broadcasts for active channel and ignores others', async () => {
    const client = createMockClient();
    client.history.mockResolvedValueOnce([
      { id: 10, channel: 'general', from: 'alice', body: 'hi', sentAt: '2026-12-12T00:00:00Z' },
    ]);

    let store!: ReturnType<typeof createMessageStore>;
    const [active] = createSignal('general');
    createRoot(() => {
      store = createMessageStore(client, active);
    });
    await flushPromises();

    client._emit('reaction.added', {
      channel: 'random',
      channelType: 'public',
      messageId: 10,
      emoji: '👍',
      username: 'bob',
      reactions: [{ emoji: '👍', count: 1, users: ['bob'] }],
    });
    expect(store.messages()[0].reactions).toBeUndefined();

    client._emit('reaction.added', {
      channel: 'general',
      channelType: 'public',
      messageId: 10,
      emoji: '👍',
      username: 'bob',
      reactions: [{ emoji: '👍', count: 1, users: ['bob'] }],
    });
    expect(store.messages()[0].reactions).toEqual([{ emoji: '👍', count: 1, users: ['bob'] }]);

    client._emit('reaction.removed', {
      channel: 'general',
      channelType: 'public',
      messageId: 10,
      emoji: '👍',
      username: 'bob',
      reactions: [],
    });
    expect(store.messages()[0].reactions).toEqual([]);
  });

  it('toggleReaction invokes RPC, deduplicates in-flight calls on same emoji, and handles errors safely', async () => {
    const client = createMockClient();
    client.history.mockResolvedValueOnce([
      { id: 42, channel: 'general', from: 'alice', body: 'ship it', sentAt: '2026-12-12T00:00:00Z' },
    ]);

    let store!: ReturnType<typeof createMessageStore>;
    const [active] = createSignal('general');
    createRoot(() => {
      store = createMessageStore(client, active);
    });
    await flushPromises();

    let resolveToggle!: (res: any) => void;
    client.toggleReaction.mockImplementationOnce(
      () => new Promise((r) => { resolveToggle = r; }),
    );

    const p1 = store.toggleReaction(42, '🎉');
    const p2 = store.toggleReaction(42, '🎉');
    expect(client.toggleReaction).toHaveBeenCalledTimes(1);
    expect(client.toggleReaction).toHaveBeenCalledWith(42, '🎉');

    resolveToggle({
      messageId: 42,
      channel: 'general',
      emoji: '🎉',
      added: true,
      changed: true,
      reactions: [{ emoji: '🎉', count: 1, users: ['kazw'] }],
    });
    await Promise.all([p1, p2]);
    expect(store.messages()[0].reactions).toEqual([{ emoji: '🎉', count: 1, users: ['kazw'] }]);

    // Errors should be swallowed without leaving the key locked in-flight.
    client.toggleReaction.mockRejectedValueOnce(new Error('network error'));
    await expect(store.toggleReaction(42, '🎉')).resolves.toBeUndefined();

    client.toggleReaction.mockResolvedValueOnce({
      messageId: 42,
      channel: 'general',
      emoji: '🎉',
      added: false,
      changed: true,
      reactions: [],
    });
    await store.toggleReaction(42, '🎉');
    expect(client.toggleReaction).toHaveBeenCalledTimes(3);
    expect(store.messages()[0].reactions).toEqual([]);
  });

  it('refresh preserves paginated older history, unchanged object identity, and hasMore=false', async () => {
    const client = createMockClient();
    const initialTail = Array.from({ length: 50 }, (_, idx) => ({
      id: 101 + idx,
      channel: 'general',
      from: 'alice',
      body: `msg-${101 + idx}`,
      sentAt: '2026-12-12T00:00:00Z',
    }));
    const olderPage = [
      { id: 99, channel: 'general', from: 'bob', body: 'older-99', sentAt: '2026-12-11T23:58:00Z' },
      { id: 100, channel: 'general', from: 'bob', body: 'older-100', sentAt: '2026-12-11T23:59:00Z' },
    ];
    client.history.mockResolvedValueOnce(initialTail);

    let store!: ReturnType<typeof createMessageStore>;
    const [active] = createSignal('general');
    createRoot(() => {
      store = createMessageStore(client, active);
    });
    await flushPromises();

    client.history.mockResolvedValueOnce(olderPage);
    await store.loadOlder();
    expect(store.hasMore()).toBe(false);
    expect(store.messages()).toHaveLength(52);
    const snapshotBefore = store.messages();
    const olderRef = snapshotBefore[0];
    const tailRef = snapshotBefore[2];

    // Window focus refresh returns fresh JSON clones of the latest 50 -> must preserve older 99..100,
    // keep array/object identity when unchanged, and keep hasMore=false.
    client.history.mockResolvedValueOnce(initialTail.map((m) => ({ ...m })));
    await store.refresh({ preserveDetached: true });
    expect(store.messages()).toBe(snapshotBefore);
    expect(store.messages()[0]).toBe(olderRef);
    expect(store.messages()[2]).toBe(tailRef);
    expect(store.hasMore()).toBe(false);

    // If a new message arrives on focus refresh, older 99..100 and unchanged tail objects stay ===.
    client.history.mockResolvedValueOnce([
      ...initialTail.slice(1).map((m) => ({ ...m })),
      { id: 151, channel: 'general', from: 'carol', body: 'new-151', sentAt: '2026-12-12T00:05:00Z' },
    ]);
    await store.refresh({ preserveDetached: true });
    expect(store.messages().map((m) => m.id)).toEqual([99, 100, ...Array.from({ length: 51 }, (_, i) => 101 + i)]);
    expect(store.messages()[0]).toBe(olderRef);
    expect(store.messages()[2]).toBe(tailRef);
    expect(store.hasMore()).toBe(false);
  });

  it('refresh with preserveDetached keeps deep-linked historical window intact', async () => {
    const client = createMockClient();
    client.history.mockResolvedValueOnce([
      { id: 200, channel: 'general', from: 'alice', body: 'tail', sentAt: '2026-12-12T03:00:00Z' },
    ]);

    let store!: ReturnType<typeof createMessageStore>;
    const [active] = createSignal('general');
    createRoot(() => {
      store = createMessageStore(client, active);
    });
    await flushPromises();

    const beforeMsgs = [{ id: 10, channel: 'general', from: 'alice', body: 'target', sentAt: '2026-12-12T00:00:00Z' }];
    const afterMsgs = Array.from({ length: 25 }, (_, i) => ({
      id: 11 + i,
      channel: 'general',
      from: 'bob',
      body: `after-${11 + i}`,
      sentAt: '2026-12-12T00:01:00Z',
    }));
    client.history.mockResolvedValueOnce(beforeMsgs).mockResolvedValueOnce(afterMsgs);
    await store.loadAroundMessage(10);
    expect(store.detachedFromTail()).toBe(true);

    client.history.mockClear();
    await store.refresh({ preserveDetached: true });
    expect(client.history).not.toHaveBeenCalled();
    expect(store.detachedFromTail()).toBe(true);
    expect(store.messages()[0]?.id).toBe(10);
  });

  describe('refresh racing a jump (#sharkfin#605)', () => {
    const msg = (id: number): Message => ({ id, channel: 'general', from: 'a', body: `m${id}`, sentAt: '2026-12-13T00:00:00Z' });
    const ids = (store: ReturnType<typeof createMessageStore>) => store.messages().map((m) => m.id);

    /** Every history request waits until the test answers it. */
    async function setup() {
      const client = createMockClient();
      const requests: { opts: { before?: number; after?: number }; resolve: (m: Message[]) => void; reject: (e: Error) => void }[] = [];
      vi.mocked(client.history).mockImplementation(((_ch: string, opts = {}) =>
        new Promise<Message[]>((resolve, reject) => requests.push({ opts, resolve, reject }))) as typeof client.history);
      let store!: ReturnType<typeof createMessageStore>;
      createRoot(() => {
        store = createMessageStore(client, () => 'general');
      });
      await flushPromises();
      requests.shift()!.resolve([msg(200)]);
      await flushPromises();
      expect(ids(store)).toEqual([200]);
      return { store, requests };
    }

    it('a focus refresh during a jump waits for it and leaves its window alone', async () => {
      const { store, requests } = await setup();
      const jump = store.loadAroundMessage(10);
      const refreshed = store.refresh({ preserveDetached: true });
      await flushPromises();
      // Only the two requests of the jump: the refresh would paint the tail under it.
      expect(requests).toHaveLength(2);
      requests[0]!.resolve([msg(10)]);
      requests[1]!.resolve(Array.from({ length: 25 }, (_, i) => msg(11 + i)));
      await expect(jump).resolves.toBe(true);
      await refreshed;
      await flushPromises();
      expect(requests).toHaveLength(2);
      expect(ids(store)[0]).toBe(10);
      expect(store.detachedFromTail()).toBe(true);
    });

    it('a refresh started before a jump does not replace its window', async () => {
      const { store, requests } = await setup();
      const refreshed = store.refresh();
      const jump = store.loadAroundMessage(10);
      requests[1]!.resolve([msg(10)]);
      requests[2]!.resolve(Array.from({ length: 25 }, (_, i) => msg(11 + i)));
      await jump;
      requests[0]!.resolve([msg(201)]);
      await refreshed;
      await flushPromises();
      expect(ids(store)[0]).toBe(10);
      expect(store.detachedFromTail()).toBe(true);
    });

    it('a focus refresh still runs after a jump that failed', async () => {
      const { store, requests } = await setup();
      const jump = store.loadAroundMessage(10);
      const refreshed = store.refresh({ preserveDetached: true });
      requests[0]!.reject(new Error('boom'));
      requests[1]!.resolve([]);
      await expect(jump).resolves.toBe(false);
      await flushPromises();
      expect(requests).toHaveLength(3);
      requests[2]!.resolve([msg(200), msg(201)]);
      await refreshed;
      await flushPromises();
      expect(ids(store)).toEqual([200, 201]);
    });
  });

  it('clears loadingOlder when loadAroundMessage supersedes an in-flight older page', async () => {
    const page = Array.from({ length: 50 }, (_, i) => ({ id: 100 + i, channel: 'general', from: 'a', body: 'x', sentAt: '2026-12-13T00:00:00Z' }));
    const client = createMockClient();
    let finishOlder!: (v: Message[]) => void;
    vi.mocked(client.history).mockImplementation(((_ch: string, opts?: { before?: number; after?: number }) => {
      if (opts?.before === 100) return new Promise<Message[]>((r) => (finishOlder = r));
      return Promise.resolve(opts?.before != null || opts?.after != null ? [] : page);
    }) as typeof client.history);

    await createRoot(async (dispose) => {
      const store = createMessageStore(client, () => 'general');
      await flushPromises();
      const older = store.loadOlder();
      flush();
      expect(store.loadingOlder()).toBe(true);
      await store.loadAroundMessage(10);
      finishOlder([]);
      await older;
      expect(store.loadingOlder()).toBe(false);
      dispose();
    });
  });
});

describe('createMessageStore deep-link fallbacks (#sharkfin#4072)', () => {
  const tail: Message[] = [{ id: 9, from: 'alice', body: 'newest', sentAt: '2026-03-15T09:00:00Z' }];

  function setup(client: ReturnType<typeof createMockClient>) {
    let store!: ReturnType<typeof createMessageStore>;
    const [active, setActive] = createSignal('general');
    createRoot(() => {
      store = createMessageStore(client, active);
    });
    return { store, setActive };
  }

  it('shows a tail target when nothing follows it', async () => {
    const client = createMockClient();
    client.history.mockImplementation((_ch: string, opts?: { after?: number; before?: number }) => {
      if (opts?.after != null) return Promise.resolve([]);
      if (opts?.before != null) return Promise.resolve(tail);
      return new Promise<Message[]>(() => {});
    });
    const { store } = setup(client);

    await expect(store.loadAroundMessage(9)).resolves.toBe(true);
    expect(store.messages()).toEqual(tail);
  });

  it('falls back to the channel tail when a window request fails', async () => {
    const client = createMockClient();
    client.history.mockImplementation((_ch: string, opts?: { after?: number; before?: number }) => {
      if (opts?.after != null) return Promise.reject(new Error('boom'));
      return Promise.resolve(tail);
    });
    const { store } = setup(client);

    await expect(store.loadAroundMessage(9)).resolves.toBe(true);
    expect(store.messages()).toEqual(tail);
  });

  it('does not write the fallback into a channel switched to meanwhile', async () => {
    const client = createMockClient();
    let resolveFallback!: (m: Message[]) => void;
    let jumped = false;
    client.history.mockImplementation((ch: string, opts?: { after?: number; before?: number }) => {
      if (ch !== 'general') return Promise.resolve([]);
      if (opts?.after != null) return Promise.reject(new Error('boom'));
      if (opts?.before != null || !jumped) return new Promise<Message[]>(() => {});
      return new Promise<Message[]>((resolve) => {
        resolveFallback = resolve;
      });
    });
    const { store, setActive } = setup(client);
    jumped = true;

    const pending = store.loadAroundMessage(9);
    await flushPromises();
    setActive('random');
    resolveFallback(tail);

    await expect(pending).resolves.toBe(false);
    expect(store.messages()).toEqual([]);
  });
});

describe('createMessageStore per-channel seq', () => {
  function setup(client: ReturnType<typeof createMockClient>) {
    let store!: ReturnType<typeof createMessageStore>;
    const [active] = createSignal('general');
    createRoot(() => {
      store = createMessageStore(client, active);
    });
    return store;
  }

  it('loadAroundMessage({ seq }) queries beforeSeq/afterSeq and matches by seq', async () => {
    const client = createMockClient();
    client.history.mockResolvedValueOnce([]);
    const store = setup(client);
    await flushPromises();

    const target = { id: 9010, seq: 10, channel: 'general', from: 'alice', body: 'target', sentAt: '2026-12-12T00:00:00Z' };
    const next = { id: 9011, seq: 11, channel: 'general', from: 'bob', body: 'next', sentAt: '2026-12-12T00:01:00Z' };
    client.history.mockResolvedValueOnce([target]).mockResolvedValueOnce([next]);

    await expect(store.loadAroundMessage({ seq: 10 })).resolves.toBe(true);
    expect(client.history).toHaveBeenCalledWith('general', { beforeSeq: 11, limit: 25 });
    expect(client.history).toHaveBeenCalledWith('general', { afterSeq: 10, limit: 25 });
    expect(store.messages().map((m) => m.seq)).toEqual([10, 11]);

    // Already loaded: no further fetches.
    const calls = client.history.mock.calls.length;
    await expect(store.loadAroundMessage({ seq: 11 })).resolves.toBe(true);
    expect(client.history.mock.calls.length).toBe(calls);
  });

  it('loadAroundMessage({ messageId }) keeps legacy global-id before/after queries', async () => {
    const client = createMockClient();
    client.history.mockResolvedValueOnce([]);
    const store = setup(client);
    await flushPromises();

    client.history
      .mockResolvedValueOnce([{ id: 77, seq: 3, channel: 'general', from: 'a', body: 'x', sentAt: '2026-12-12T00:00:00Z' }])
      .mockResolvedValueOnce([]);
    await expect(store.loadAroundMessage({ messageId: 77 })).resolves.toBe(true);
    expect(client.history).toHaveBeenCalledWith('general', { before: 78, limit: 25 });
    expect(client.history).toHaveBeenCalledWith('general', { after: 77, limit: 25 });
  });

  it('rejects invalid targets without fetching', async () => {
    const client = createMockClient();
    client.history.mockResolvedValueOnce([]);
    const store = setup(client);
    await flushPromises();
    const calls = client.history.mock.calls.length;
    await expect(store.loadAroundMessage({})).resolves.toBe(false);
    await expect(store.loadAroundMessage({ seq: 0 })).resolves.toBe(false);
    expect(client.history.mock.calls.length).toBe(calls);
  });

  it('keeps seq on live broadcast messages', async () => {
    const client = createMockClient();
    client.history.mockResolvedValue([]);
    const store = setup(client);
    await flushPromises();
    client._emit('message', {
      id: 300,
      seq: 42,
      channel: 'general',
      channelType: 'channel',
      from: 'bob',
      body: 'live',
      sentAt: '2026-12-12T03:01:00Z',
    } as BroadcastMessage);
    expect(store.messages()).toEqual([
      expect.objectContaining({ id: 300, seq: 42, body: 'live' }),
    ]);
  });

  it('keeps the explicit mention flag on live broadcast messages', async () => {
    const client = createMockClient();
    client.history.mockResolvedValue([]);
    const store = setup(client);
    await flushPromises();
    client._emit('message', {
      id: 301,
      channel: 'general',
      channelType: 'channel',
      from: 'flow',
      body: '@all',
      sentAt: '2026-12-15T03:01:00Z',
      mentionsExplicit: true,
    });
    expect(store.messages()[0]).toMatchObject({ id: 301, mentionsExplicit: true });
  });

  it('keeps message metadata on loaded and live messages', async () => {
    const client = createMockClient();
    const metadata = { sender_metadata: { model: 'm1' } };
    client.history.mockResolvedValue([{ id: 1, from: 'a', body: 'x', sentAt: '2026-12-14T10:00:00Z', metadata }]);
    const [active] = createSignal('general');
    let store!: ReturnType<typeof createMessageStore>;
    createRoot(() => {
      store = createMessageStore(client, active);
    });
    await flushPromises();
    client._emit('message', {
      id: 2, channel: 'general', channelType: 'channel', from: 'a', body: 'y', sentAt: '2026-12-14T10:00:01Z', metadata,
    } as BroadcastMessage);
    expect(store.messages().map((m) => m.metadata)).toEqual([metadata, metadata]);
  });

  it('applies a2ui.checklist_updated live and toggleChecklist stores the state and the lock', async () => {
    const client = createMockClient();
    client.history.mockResolvedValue([
      { id: 5, from: 'asker', body: 'Steps', sentAt: '2026-12-19T10:00:00Z' },
      { id: 6, from: 'bob', body: 'other', sentAt: '2026-12-19T10:00:00Z' },
    ]);
    let store!: ReturnType<typeof createMessageStore>;
    createRoot(() => {
      store = createMessageStore(client, () => 'release');
    });
    await flushPromises();

    const st = (itemId: string) => ({ itemId, checked: true, checkedBy: 'kazw', checkedAt: '2026-12-19T10:01:00Z' });
    client._emit('a2ui.checklist_updated', {
      messageId: 5, seq: 1, channel: 'release', itemId: 'A', checked: true, by: 'kazw', done: 1, total: 2,
      completed: false, checklistState: [st('A')],
    });
    expect(store.messages()[0].checklistState).toEqual([st('A')]);
    expect(store.messages()[1].checklistState).toBeUndefined();

    const response = { messageId: 5, responder: 'kazw', choices: ['A', 'B'], respondedAt: '2026-12-19T10:02:00Z' };
    client.a2uiChecklistToggle.mockResolvedValueOnce({
      messageId: 5, seq: 1, channel: 'release', itemId: 'B', checked: true, changed: true, done: 2, total: 2,
      completed: true, checklistState: [st('A'), st('B')], response,
    });
    await store.toggleChecklist(5, 'B', true);
    expect(client.a2uiChecklistToggle).toHaveBeenCalledWith(5, 'B', true);
    expect(store.messages()[0].checklistState).toEqual([st('A'), st('B')]);
    expect(store.messages()[0].promptResponses).toEqual([response]);
  });
});

describe('createMessageStore paging a detached list', () => {
  const at = '2026-12-28T10:00:00Z';
  const msg = (id: number): Message => ({ id, channel: 'general', from: 'bob', body: `m${id}`, sentAt: at });
  const live = (id: number) => ({ ...msg(id), channelType: 'public' }) as BroadcastMessage;
  const range = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, i) => msg(from + i));
  const ids = (store: ReturnType<typeof createMessageStore>) => store.messages().map((m) => m.id);

  /** A channel with messages 1 to `last`, whose history the client serves like the daemon does. */
  async function open(last: number) {
    const client = createMockClient();
    const server = { last, gate: null as Promise<void> | null };
    client.history.mockImplementation(async (_ch: string, o: { before?: number; after?: number; limit: number }) => {
      const all = range(1, server.last);
      const page =
        o.after != null
          ? all.filter((m) => m.id! > o.after!).slice(0, o.limit)
          : all.filter((m) => o.before == null || m.id! < o.before).slice(-o.limit);
      if (server.gate) await server.gate;
      return page;
    });
    const [active, setActive] = createSignal('general');
    let store!: ReturnType<typeof createMessageStore>;
    createRoot(() => {
      store = createMessageStore(client, active);
    });
    await flushPromises();
    /** Holds the answers to requests made from now on until the returned function is called. */
    const hold = () => {
      let release!: () => void;
      server.gate = new Promise((r) => (release = r));
      return () => {
        server.gate = null;
        release();
      };
    };
    return { client, server, store, setActive, hold };
  }

  it('loads newer pages in order until the list is live again', async () => {
    const { client, store } = await open(200);
    await store.loadAroundMessage(100);
    expect(ids(store)).toEqual(range(76, 125).map((m) => m.id));
    const kept = store.messages()[10];

    const loading = store.loadNewer();
    flush();
    expect(store.loadingNewer()).toBe(true);
    expect(await store.loadNewer()).toBe(false);
    expect(await loading).toBe(true);
    flush();
    expect(client.history).toHaveBeenLastCalledWith('general', { after: 125, limit: 50 });
    expect(ids(store)).toEqual(range(76, 175).map((m) => m.id));
    expect(store.messages()[10]).toBe(kept);
    expect(store.detachedFromTail()).toBe(true);
    expect(store.loadingNewer()).toBe(false);

    await store.loadNewer();
    flush();
    expect(ids(store)).toEqual(range(76, 200).map((m) => m.id));
    expect(store.detachedFromTail()).toBe(false);
    client._emit('message', live(201));
    flush();
    expect(ids(store).at(-1)).toBe(201);
    expect(await store.loadNewer()).toBe(false);
  });

  it('is live again after an empty page', async () => {
    const { store } = await open(175);
    await store.loadAroundMessage(100);
    await store.loadNewer();
    flush();
    expect(store.detachedFromTail()).toBe(true);
    expect(await store.loadNewer()).toBe(false);
    flush();
    expect(store.detachedFromTail()).toBe(false);
    expect(ids(store).at(-1)).toBe(175);
  });

  it('misses no live message that arrives while the last page loads', async () => {
    const { client, server, store, hold } = await open(160);
    await store.loadAroundMessage(100);
    const release = hold();
    const loading = store.loadNewer();
    server.last = 162;
    client._emit('message', live(161));
    client._emit('message', live(162));
    client.history.mockClear();
    release();
    await loading;
    flush();
    expect(client.history).toHaveBeenCalledTimes(1);
    expect(store.detachedFromTail()).toBe(false);
    client._emit('message', live(163));
    flush();
    expect(ids(store)).toEqual(range(76, 163).map((m) => m.id));
  });

  it('goes live even when a missed message is gone from the server', async () => {
    const { client, store, hold } = await open(160);
    await store.loadAroundMessage(100);
    const release = hold();
    const loading = store.loadNewer();
    client._emit('message', live(161));
    release();
    await loading;
    flush();
    expect(store.detachedFromTail()).toBe(false);
    expect(store.loadingNewer()).toBe(false);
  });

  it('stays detached when a page fails, and loads it the next time', async () => {
    const { client, store } = await open(160);
    await store.loadAroundMessage(100);
    client.history.mockRejectedValueOnce(new Error('offline'));
    expect(await store.loadNewer()).toBe(false);
    flush();
    expect(store.detachedFromTail()).toBe(true);
    expect(store.loadingNewer()).toBe(false);
    await store.loadNewer();
    flush();
    expect(ids(store).at(-1)).toBe(160);
  });

  it('keeps at most 200 messages, dropping the end away from the reader', async () => {
    const { store } = await open(400);
    for (let i = 0; i < 3; i++) {
      await store.loadOlder();
      flush();
    }
    expect(ids(store)).toEqual(range(201, 400).map((m) => m.id));
    expect(store.detachedFromTail()).toBe(false);
    await store.loadOlder();
    flush();
    expect(ids(store)).toEqual(range(151, 350).map((m) => m.id));
    expect(store.detachedFromTail()).toBe(true);

    for (let i = 0; i < 3; i++) {
      await store.loadOlder();
      flush();
    }
    expect(ids(store)).toEqual(range(1, 200).map((m) => m.id));
    await store.loadOlder();
    flush();
    expect(store.hasMore()).toBe(false);

    await store.loadNewer();
    flush();
    expect(ids(store)).toEqual(range(51, 250).map((m) => m.id));
    expect(store.hasMore()).toBe(true);
  });

  it.each(['loadOlder', 'loadNewer'] as const)('jumpToLatest gives up a %s in flight', async (load) => {
    const { client, server, store, hold } = await open(300);
    await store.loadAroundMessage(100);
    const snaps = store.latestSnapSeq();
    const release = hold();
    const loading = store[load]();
    const jumping = store.jumpToLatest();
    flush();
    expect(store.loadingOlder()).toBe(false);
    expect(store.loadingNewer()).toBe(false);
    // No page starts for the list about to go, and what arrives meanwhile is kept.
    expect(await store.loadNewer()).toBe(false);
    client._emit('message', live(301));
    release();
    expect(await loading).toBe(false);
    await jumping;
    flush();
    expect(ids(store)).toEqual(range(251, 301).map((m) => m.id));
    expect(store.detachedFromTail()).toBe(false);
    expect(store.hasMore()).toBe(true);
    expect(store.latestSnapSeq()).toBe(snaps + 1);
    server.last = 301;
    expect(await store.loadOlder()).toBe(true);
  });

  it('jumpToLatest that fails leaves the list detached and able to load', async () => {
    const { client, store } = await open(300);
    await store.loadAroundMessage(100);
    client.history.mockRejectedValueOnce(new Error('offline'));
    await store.jumpToLatest();
    flush();
    expect(store.detachedFromTail()).toBe(true);
    expect(await store.loadNewer()).toBe(true);
  });

  it('ignores a newer page after a channel switch', async () => {
    const { store, setActive, hold } = await open(300);
    await store.loadAroundMessage(100);
    const release = hold();
    const loading = store.loadNewer();
    setActive('random');
    flush();
    expect(store.loadingNewer()).toBe(false);
    release();
    expect(await loading).toBe(false);
    await flushPromises();
    expect(ids(store)).toEqual(range(251, 300).map((m) => m.id));
  });
});
