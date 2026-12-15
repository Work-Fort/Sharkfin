// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach } from 'vitest';
import { render } from 'solid-js/web';

const h = vi.hoisted(() => ({ client: null as any, stores: null as any }));

vi.mock('../../src/client', () => ({ getClient: () => h.client }));

vi.mock('../../src/stores', async () => {
  const { createRoot, createSignal } = await import('solid-js');
  const { createMockClient } = await import('../helpers');
  const { createChannelStore } = await import('../../src/stores/channels');
  const { createFeedStore } = await import('../../src/stores/feed');
  const { createUnreadStore } = await import('../../src/stores/unread');

  const client = createMockClient() as any;
  client.listHandles = vi.fn().mockResolvedValue([]);
  client.setState = vi.fn().mockResolvedValue(undefined);
  client.channels.mockResolvedValue([
    { uuid: 'u-dev', name: 'dev', public: true, member: true },
    { uuid: 'u-ops', name: 'ops', public: true, member: true },
  ]);
  client.unreadCounts.mockResolvedValue([{ channel: 'dev', type: 'channel', unreadCount: 4, mentionCount: 0 }]);
  client.feed = vi.fn().mockResolvedValue({
    messages: [
      { id: 10, seq: 3, channel: 'dev', from: 'alice', body: 'from dev', sentAt: '2026-12-14T10:00:00Z' },
      { id: 11, seq: 7, channel: 'ops', from: 'alice', body: 'from ops', sentAt: '2026-12-14T10:00:10Z' },
    ],
    hasMore: false,
  });
  h.client = client;

  createRoot(() => {
    const channels = createChannelStore(client);
    const feed = createFeedStore(client, {
      active: () => channels.activeView() === 'feed',
      isFeedChannel: (n) => channels.channels().some((c) => c.name === n && c.member),
      currentUsername: () => 'bob',
    });
    const unread = createUnreadStore(client, channels.readableChannel, undefined, () => 'bob');
    const [messages] = createSignal([]);
    const [users] = createSignal([]);
    h.stores = {
      channels,
      feed,
      unread,
      messages: { messages, sendMessage: vi.fn(), loadAroundMessage: vi.fn().mockResolvedValue(true) },
      users: { users, setUsers: () => {} },
      permissions: { can: () => true, permissions: () => [] },
    };
  });

  const [connectionState] = createSignal('connected');
  const [disconnected] = createSignal(false);
  const [loading] = createSignal(false);
  return {
    initApp: async () => {},
    getStores: () => h.stores,
    connectionState,
    disconnected,
    loading,
    currentUsername: () => 'bob',
    setCurrentUsername: () => {},
    resetStores: () => {},
    enterChatView: () => {},
    leaveChatView: () => {},
  };
});

import { SharkfinChat } from '../../src/components/chat';

const wait = (ms = 50) => new Promise((r) => setTimeout(r, ms));
let dispose: (() => void) | undefined;

afterEach(() => {
  dispose?.();
  dispose = undefined;
});

describe('Latest feed view', () => {
  it('renders a read-only feed with a filter, never marks read, and jumps to a source channel', async () => {
    const container = document.createElement('div');
    dispose = render(() => <SharkfinChat connected={true} username="bob" />, container);
    await wait();
    const { channels } = h.stores;
    expect(channels.activeChannel()).toBe('dev');
    h.client.markRead.mockClear();

    channels.openLatestFeed();
    await wait();

    const header = container.querySelector('.sf-main__header')!;
    expect(header.textContent).toContain('Latest feed');
    const select = header.querySelector('void-select[aria-label="Feed filter"]')!;
    expect(select).toBeTruthy();
    expect([...select.querySelectorAll('option')].map((o) => o.value)).toEqual(['all', 'mentions']);

    expect(h.client.feed).toHaveBeenCalledWith({ limit: 50, mentionsOnly: false });
    expect([...container.querySelectorAll('.sf-msg__channel-tag')].map((t) => t.textContent)).toEqual(['#dev#3', '#ops#7']);
    expect(container.querySelector('.sf-input')).toBeNull();
    expect(container.querySelector('.sf-join-bar')).toBeNull();

    // Escape in the feed must not mark the hidden channel read.
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    h.client._emit('message', { id: 12, seq: 4, channel: 'dev', channelType: 'channel', from: 'alice', body: 'live', sentAt: '2026-12-14T10:00:20Z' });
    await wait(10);
    expect(h.client.markRead).not.toHaveBeenCalled();
    expect(container.textContent).toContain('live');
    expect(h.stores.unread.unreads().find((u: any) => u.channel === 'dev')?.unreadCount).toBe(1);

    select.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'mentions' } }));
    await wait();
    expect(h.client.feed).toHaveBeenLastCalledWith({ limit: 50, mentionsOnly: true });

    const tag = container.querySelector<HTMLButtonElement>('.sf-msg__channel-tag');
    tag!.click();
    await wait();
    expect(channels.activeView()).toBe('channel');
    expect(channels.activeChannel()).toBe('dev');
    expect(h.client.markRead).toHaveBeenCalledWith('dev');
  });

  it('does not highlight body text outside an explicit mention list, loaded or live', async () => {
    const base = { channel: 'dev', channelType: 'channel', from: 'alice', sentAt: '2026-12-14T11:00:00Z' };
    h.client.feed.mockResolvedValue({
      messages: [
        { ...base, id: 20, seq: 20, body: 'loaded literal @bob', mentionsExplicit: true },
        { ...base, id: 21, seq: 21, body: 'loaded parsed @bob', mentions: ['bob'] },
      ],
      hasMore: false,
    });
    const container = document.createElement('div');
    dispose = render(() => <SharkfinChat connected={true} username="bob" />, container);
    h.stores.feed.setFilter('all');
    h.stores.channels.openLatestFeed();
    await wait();
    h.client._emit('message', { ...base, id: 22, seq: 22, body: 'live literal @bob', mentionsExplicit: true });
    h.client._emit('message', { ...base, id: 23, seq: 23, body: 'live parsed @bob', mentions: ['bob'] });
    await wait(10);

    expect(container.querySelectorAll('.sf-msg').length).toBe(4);
    const highlighted = [...container.querySelectorAll('.sf-msg--mentioned')].map((e) => e.textContent);
    expect(highlighted.length).toBe(2);
    expect(highlighted[0]).toContain('loaded parsed');
    expect(highlighted[1]).toContain('live parsed');
    expect(container.querySelectorAll('.sf-mention--self').length).toBe(2);
  });
});
