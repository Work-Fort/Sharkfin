// SPDX-License-Identifier: Apache-2.0
// Mount-counted viewActive against the REAL stores: the stores outlive the
// Chat view, so read/unread handling must stop while Chat is unmounted.
import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest';
import { render } from 'solid-js/web';

const h = vi.hoisted(() => {
  const handlers = new Map<string, Set<(m: unknown) => void>>();
  return {
    handlers,
    markRead: vi.fn(async () => {}),
    emit(event: string, payload: unknown) {
      handlers.get(event)?.forEach((fn) => fn(payload));
    },
  };
});

vi.mock('../../src/client', () => {
  const channels = [
    { uuid: 'uuid-a', name: 'chan-a', public: true, member: true },
    { uuid: 'uuid-b', name: 'chan-b', public: true, member: true },
  ];
  const client: Record<string, unknown> = {
    history: async () => [],
    channels: async () => channels,
    connect: async () => {},
    capabilities: async () => ['send_message', 'history', 'unread_messages', 'join_channel'],
    unreadCounts: async () => [],
    feed: async () => ({ messages: [], hasMore: false }),
    markRead: h.markRead,
    on: (ev: string, fn: (m: unknown) => void) => {
      if (!h.handlers.has(ev)) h.handlers.set(ev, new Set());
      h.handlers.get(ev)!.add(fn);
    },
    off: (ev: string, fn: (m: unknown) => void) => {
      h.handlers.get(ev)?.delete(fn);
    },
  };
  const fallback = vi.fn(async () => []);
  const proxy = new Proxy(client, {
    get: (t, p: string) => (p in t ? t[p] : p === 'then' ? undefined : fallback),
  });
  return { getClient: () => proxy };
});

import { SharkfinChat } from '../../src/components/chat';
import { getStores, resetStores, viewActive } from '../../src/stores';

const tick = () => new Promise((r) => setTimeout(r, 50));
const markedChannels = () => h.markRead.mock.calls.map((c) => (c as unknown[])[0]);

describe('SharkfinChat viewActive (real stores)', () => {
  let dispose: (() => void) | undefined;
  let el: HTMLDivElement;

  beforeEach(() => {
    h.markRead.mockClear();
    el = document.createElement('div');
    document.body.appendChild(el);
  });
  afterEach(() => {
    dispose?.();
    dispose = undefined;
    resetStores();
    document.body.innerHTML = '';
  });

  async function mount(route?: string) {
    dispose = render(() => <SharkfinChat connected={true} route={route} />, el);
    await tick();
  }

  async function mountOnAThenUnmount() {
    await mount();
    getStores().channels.setActiveChannel('chan-a');
    await tick();
    dispose!();
    dispose = undefined;
    await tick();
    expect(viewActive()).toBe(false);
    h.markRead.mockClear();
  }

  it('remount marks the active channel read', async () => {
    await mountOnAThenUnmount();
    await mount();
    expect(viewActive()).toBe(true);
    expect(markedChannels()).toContain('chan-a');
  });

  it('counts incoming messages while unmounted without calling markRead', async () => {
    await mountOnAThenUnmount();
    h.emit('message', { id: 10, channel: 'chan-a', channelType: 'channel', from: 'bob', body: 'hi @me', mentions: ['me'], sentAt: '' });
    await tick();
    expect(h.markRead).not.toHaveBeenCalled();
    const entry = getStores().unread.unreads().find((u) => u.channel === 'chan-a');
    expect(entry?.unreadCount).toBe(1);
  });

  it('does not mark read on visibility/focus while unmounted', async () => {
    await mountOnAThenUnmount();
    await new Promise((r) => setTimeout(r, 550)); // past refreshAll debounce
    document.dispatchEvent(new Event('visibilitychange'));
    window.dispatchEvent(new Event('focus'));
    await tick();
    expect(h.markRead).not.toHaveBeenCalled();
  });

  it('remounting with a deep-link route for B switches to B and never marks A read', async () => {
    await mountOnAThenUnmount();
    await mount('/chat?channel=uuid-b&message_id=42');
    expect(getStores().channels.activeChannel()).toBe('chan-b');
    expect(markedChannels()).toContain('chan-b');
    expect(markedChannels()).not.toContain('chan-a');
  });

  it('never marks the remembered channel read while the Latest feed is shown', async () => {
    await mount();
    getStores().channels.setActiveChannel('chan-a');
    getStores().channels.openLatestFeed();
    await tick();
    h.markRead.mockClear();

    h.emit('message', { id: 11, channel: 'chan-a', channelType: 'channel', from: 'bob', body: 'hi', sentAt: '' });
    await new Promise((r) => setTimeout(r, 550)); // past refreshAll debounce
    window.dispatchEvent(new Event('focus'));
    await tick();

    // Leaving Chat and coming back to the feed must not read it either.
    dispose!();
    await mount();
    expect(viewActive()).toBe(true);
    expect(getStores().channels.activeView()).toBe('feed');
    expect(h.markRead).not.toHaveBeenCalled();

    getStores().channels.setActiveChannel('chan-a');
    await tick();
    expect(markedChannels()).toEqual(['chan-a']);
  });

  it('overlapping mounts keep the view active until the last unmounts', async () => {
    await mount();
    const el2 = document.createElement('div');
    document.body.appendChild(el2);
    const dispose2 = render(() => <SharkfinChat connected={true} />, el2);
    await tick();
    dispose2();
    expect(viewActive()).toBe(true);
  });
});
