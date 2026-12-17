// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { createRoot, createSignal, flush } from 'solid-js';
import type { BroadcastMessage, FeedMessage } from '@workfort/sharkfin-client';
import { hasExplicitMentions } from '../../src/lib/mentions';
import { createFeedStore } from '../../src/stores/feed';
import { createChannelStore } from '../../src/stores/channels';
import { createUnreadStore } from '../../src/stores/unread';
import { createMockClient, flushPromises } from '../helpers';

function fm(id: number, channel: string, body = `m${id}`, extra: Partial<FeedMessage> = {}): FeedMessage {
  return { id, seq: id, channel, from: 'alice', body, sentAt: '2026-12-14T10:00:00Z', ...extra };
}

function bm(id: number, channel: string, body = `m${id}`, extra: Partial<BroadcastMessage> = {}): BroadcastMessage {
  return { id, seq: id, channel, channelType: 'channel', from: 'alice', body, sentAt: '2026-12-14T10:00:00Z', ...extra };
}

function setup(joined = ['dev', 'ops']) {
  const client = createMockClient() as ReturnType<typeof createMockClient> & { feed: ReturnType<typeof vi.fn> };
  client.feed = vi.fn().mockResolvedValue({ messages: [fm(5, 'dev'), fm(6, 'ops')], hasMore: true });
  const [active, setActive] = createSignal(false);
  let store!: ReturnType<typeof createFeedStore>;
  createRoot(() => {
    store = createFeedStore(client, {
      active,
      isFeedChannel: (ch) => joined.includes(ch),
      currentUsername: () => 'bob',
    });
  });
  return { client, store, setActive };
}

describe('createFeedStore', () => {
  it('loads the newest page only once the feed is shown', async () => {
    const { client, store, setActive } = setup();
    await flushPromises();
    expect(client.feed).not.toHaveBeenCalled();

    setActive(true);
    await flushPromises();
    expect(client.feed).toHaveBeenCalledWith({ limit: 50, mentionsOnly: false });
    expect(store.messages().map((m) => m.id)).toEqual([5, 6]);
    expect(store.hasMore()).toBe(true);
    expect(store.loading()).toBe(false);
  });

  it('restyles loaded messages when an admin changes the sender type', async () => {
    const { client, store, setActive } = setup();
    setActive(true);
    await flushPromises();
    client._emit('presence', { username: 'alice', status: 'offline', type: 'service' });
    expect(store.messages().map((m) => m.fromType)).toEqual(['service', 'service']);
  });

  it('reloads with mentionsOnly when the filter changes', async () => {
    const { client, store, setActive } = setup();
    setActive(true);
    await flushPromises();
    client.feed.mockResolvedValueOnce({ messages: [fm(6, 'ops', '@bob hi')], hasMore: false });

    store.setFilter('mentions');
    await flushPromises();
    expect(client.feed).toHaveBeenLastCalledWith({ limit: 50, mentionsOnly: true });
    expect(store.filter()).toBe('mentions');
    expect(store.messages().map((m) => m.id)).toEqual([6]);
    expect(store.hasMore()).toBe(false);
  });

  it('pages older messages with before_id and prepends them', async () => {
    const { client, store, setActive } = setup();
    setActive(true);
    await flushPromises();
    client.feed.mockResolvedValueOnce({ messages: [fm(2, 'dev'), fm(3, 'ops')], hasMore: false });

    await expect(store.loadOlder()).resolves.toBe(true);
    expect(client.feed).toHaveBeenLastCalledWith({ beforeId: 5, limit: 50, mentionsOnly: false });
    expect(store.messages().map((m) => m.id)).toEqual([2, 3, 5, 6]);
    expect(store.hasMore()).toBe(false);
    await expect(store.loadOlder()).resolves.toBe(false);
  });

  it('appends live messages only from joined non-DM channels, deduplicated', async () => {
    const { client, store, setActive } = setup();
    setActive(true);
    await flushPromises();

    client._emit('message', bm(7, 'dev'));
    client._emit('message', bm(7, 'dev'));
    client._emit('message', bm(8, 'unjoined'));
    client._emit('message', bm(9, 'dm-alice-bob', 'psst', { channelType: 'dm' }));
    expect(store.messages().map((m) => m.id)).toEqual([5, 6, 7]);
    expect(store.messages()[2].channel).toBe('dev');
  });

  it('appends only mentions of the current user in Mentions only mode', async () => {
    const { client, store, setActive } = setup();
    setActive(true);
    await flushPromises();
    client.feed.mockResolvedValueOnce({ messages: [], hasMore: false });
    store.setFilter('mentions');
    await flushPromises();

    client._emit('message', bm(10, 'dev', 'no mention'));
    client._emit('message', bm(11, 'dev', 'hey @bob'));
    client._emit('message', bm(12, 'ops', 'structured', { mentions: ['bob'] }));
    expect(store.messages().map((m) => m.id)).toEqual([11, 12]);
  });

  it('carries the explicit-mentions flag on loaded and live messages', async () => {
    const { client, store, setActive } = setup();
    const explicit = { mentionsExplicit: true };
    client.feed.mockResolvedValueOnce({ messages: [fm(5, 'dev', 'loaded @bob', explicit)], hasMore: false });
    setActive(true);
    await flushPromises();

    client._emit('message', bm(6, 'dev', 'live @bob', explicit));
    client._emit('message', bm(7, 'dev', 'parsed @bob', { mentions: ['bob'] }));
    expect(store.messages().map(hasExplicitMentions)).toEqual([true, true, false]);
  });

  it('keeps body text outside an explicit mention list out of Mentions only', async () => {
    const { client, store, setActive } = setup();
    client.feed.mockResolvedValue({ messages: [], hasMore: false });
    setActive(true);
    store.setFilter('mentions');
    await flushPromises();

    const explicit = { mentionsExplicit: true };
    client._emit('message', bm(10, 'dev', 'literal @bob', explicit));
    client._emit('message', bm(11, 'dev', 'literal @bob', { mentions: ['carol'], ...explicit }));
    client._emit('message', bm(12, 'dev', 'listed', { mentions: ['bob'], ...explicit }));
    expect(store.messages().map((m) => m.id)).toEqual([12]);
  });

  it('keeps reactions and channel renames in sync', async () => {
    const { client, store, setActive } = setup();
    setActive(true);
    await flushPromises();

    client._emit('reaction.added', { messageId: 5, channel: 'dev', emoji: '👍', reactions: [{ emoji: '👍', count: 1, users: ['bob'] }] });
    expect(store.messages()[0].reactions).toEqual([{ emoji: '👍', count: 1, users: ['bob'] }]);

    client._emit('channel.renamed', { oldName: 'ops', newName: 'operations' });
    expect(store.messages()[1].channel).toBe('operations');
  });
});

describe('Latest feed view state and unread safety', () => {
  function setupChannels() {
    const client = createMockClient();
    client.channels.mockResolvedValue([
      { name: 'dev', public: true, member: true },
      { name: 'ops', public: true, member: true },
    ]);
    client.unreadCounts.mockResolvedValue([
      { channel: 'dev', type: 'channel', unreadCount: 2, mentionCount: 1 },
      { channel: 'ops', type: 'channel', unreadCount: 0, mentionCount: 0 },
    ]);
    let channels!: ReturnType<typeof createChannelStore>;
    let unread!: ReturnType<typeof createUnreadStore>;
    createRoot(() => {
      channels = createChannelStore(client);
      unread = createUnreadStore(client, channels.readableChannel, undefined, () => 'bob');
    });
    return { client, channels, unread };
  }

  it('opening the feed keeps the user there across channel list refreshes; selecting a channel leaves it', async () => {
    const { channels } = setupChannels();
    await flushPromises();
    channels.setActiveChannel('ops');
    channels.openLatestFeed();
    flush();
    expect(channels.activeView()).toBe('feed');
    expect(channels.readableChannel()).toBe('');

    channels.setChannels([{ name: 'ops', public: true, member: true }]);
    flush();
    expect(channels.activeView()).toBe('feed');

    channels.setActiveChannel('ops');
    flush();
    expect(channels.activeView()).toBe('channel');
    expect(channels.readableChannel()).toBe('ops');

    channels.openLatestFeed();
    channels.openArchivedChannel({ name: 'old', public: true, member: true });
    flush();
    expect(channels.activeView()).toBe('channel');
  });

  it('never marks read while in the feed and still counts new messages', async () => {
    const { client, channels, unread } = setupChannels();
    channels.openLatestFeed();
    await flushPromises();
    client.markRead.mockClear();

    // Unread counts arrive untouched (nothing zeroed for a hidden channel).
    expect(unread.unreads().find((u) => u.channel === 'dev')?.unreadCount).toBe(2);
    expect(unread.entryUnread()).toBeNull();

    client._emit('message', { id: 1, seq: 3, channel: 'dev', channelType: 'channel', from: 'alice', body: '@bob hi', sentAt: '2026-12-14T10:00:00Z' });
    expect(client.markRead).not.toHaveBeenCalled();
    const dev = unread.unreads().find((u) => u.channel === 'dev');
    expect(dev?.unreadCount).toBe(3);
    expect(dev?.mentionCount).toBe(2);

    // Clicking into the channel clears it as usual.
    channels.setActiveChannel('dev');
    flush();
    expect(client.markRead).toHaveBeenCalledWith('dev');
    expect(unread.unreads().find((u) => u.channel === 'dev')?.unreadCount).toBe(0);
  });

  it('does not mark the previously active channel read when switching to the feed', async () => {
    const { client, channels } = setupChannels();
    channels.setActiveChannel('ops');
    await flushPromises();
    client.markRead.mockClear();

    channels.openLatestFeed();
    flush();
    client._emit('message', { id: 2, seq: 1, channel: 'ops', channelType: 'channel', from: 'alice', body: 'x', sentAt: '2026-12-14T10:00:00Z' });
    expect(client.markRead).not.toHaveBeenCalled();
  });

  it('keeps message metadata on loaded and live messages', async () => {
    const { client, store, setActive } = setup();
    const metadata = { sender_metadata: { model: 'm1' } };
    client.feed.mockResolvedValueOnce({ messages: [fm(5, 'dev', 'a', { metadata })], hasMore: false });
    setActive(true);
    await flushPromises();
    client._emit('message', bm(7, 'ops', 'b', { metadata }));
    client._emit('message', bm(8, 'ops'));
    expect(store.messages().map((m) => m.metadata)).toEqual([metadata, metadata, undefined]);
  });
});
