// SPDX-License-Identifier: Apache-2.0
// Browser Back/Forward across channels, message links and the Latest feed (#sharkfin#1684),
// against the real stores, standalone and under Scope's /forts/<fort>/chat (#sharkfin#1686).
import { describe, it, expect, vi, afterEach } from 'vitest';
import { render } from '@solidjs/web';

const history = vi.hoisted(() =>
  vi.fn(async (
    channel: string,
    opts: { before?: number; after?: number; beforeSeq?: number; afterSeq?: number } = {},
  ) => {
    const msg = (id: number, seq: number, body: string) => ({
      id, seq, channel, from: 'kazw', body, sentAt: '2026-12-13T09:00:00Z',
    });
    if (channel === 'general') return [msg(5000, 1, 'see #sharkfin#3027')];
    // Seq 3027 in #sharkfin is global message id 9027; a full page follows it, so a jump there
    // leaves the live tail (seq 4000).
    if (opts.beforeSeq != null) return [msg(9027, 3027, 'target message')];
    if (opts.afterSeq != null) {
      return Array.from({ length: 25 }, (_, i) => msg(9028 + i, 3028 + i, `after ${i}`));
    }
    if (opts.after != null || opts.before != null) return [];
    return [msg(9999, 4000, 'latest message')];
  }),
);

vi.mock('../../src/client', () => {
  const channels = [
    { uuid: 'uuid-gen', name: 'general', public: true, member: true },
    { uuid: 'uuid-sf', name: 'sharkfin', public: true, member: true },
  ];
  const client: Record<string, unknown> = {
    history,
    channels: async () => channels,
    feed: async () => ({
      messages: [
        { id: 6000, seq: 2, channel: 'general', channelType: 'channel', from: 'kazw', body: 'feed says #sharkfin#3027', sentAt: '2026-12-13T09:00:00Z' },
      ],
      hasMore: false,
    }),
    messageStats: async () => ({
      days: 30, timeZone: 'UTC', daily: [], hourly: [], channels: [{ uuid: 'uuid-sf', name: 'sharkfin', count: 3 }],
      totals: { today: { count: 0, previous: 0 }, week: { count: 0, previous: 0 }, allTime: { count: 0, previous: 0 } },
      senders: { people: 0, agents: 0, services: 0 },
    }),
    connect: async () => {},
    capabilities: async () => ['send_message', 'history', 'unread_messages', 'join_channel'],
    on: () => {},
    off: () => {},
  };
  const fallback = vi.fn(async () => []);
  const proxy = new Proxy(client, {
    get: (t, p: string) => (p in t ? t[p] : p === 'then' ? undefined : fallback),
  });
  return { getClient: () => proxy };
});

import { SharkfinChat } from '../../src/components/chat';
import { getStores, resetStores } from '../../src/stores';
import { NAV_STATE_KEY } from '../../src/lib/nav-history';
import { resetPagePreferences } from '../../src/lib/preferences';

const tick = () => new Promise((r) => setTimeout(r, 50));
const here = () => `${window.location.pathname}${window.location.search}${window.location.hash}`;
const navState = () => (window.history.state as Record<string, unknown> | null)?.[NAV_STATE_KEY];

async function back() {
  window.history.back();
  await tick();
  await tick();
}
async function forward() {
  window.history.forward();
  await tick();
  await tick();
}

describe('SharkfinChat browser Back/Forward (#sharkfin#1684)', () => {
  let dispose: (() => void) | undefined;
  let el: HTMLElement | undefined;

  afterEach(() => {
    history.mockClear();
    dispose?.();
    dispose = undefined;
    el?.remove();
    resetStores();
    document.body.innerHTML = '';
    window.history.replaceState(null, '', '/');
    resetPagePreferences();
  });

  async function mountAt(url: string, route?: string, state: unknown = null) {
    window.history.replaceState(state, '', url);
    el = document.createElement('div');
    document.body.appendChild(el);
    dispose = render(() => <SharkfinChat connected={true} route={route} />, el);
    await tick();
    await tick();
    return el;
  }

  const highlightedSeq = () =>
    el?.querySelector('.sf-msg--highlighted')?.getAttribute('data-message-seq') ?? null;
  const linkTo = (text: string) =>
    [...el!.querySelectorAll<HTMLButtonElement>('button.sf-channel-ref--link')].find((b) => b.textContent?.includes(text))!;
  const active = () => getStores().channels.activeChannel();
  const view = () => getStores().channels.activeView();

  describe('standalone', () => {
    it('Back after a #channel#seq link to another channel returns to the original channel, Forward to the message', async () => {
      await mountAt('/?channel=general');
      expect(active()).toBe('general');
      linkTo('#sharkfin#3027').click();
      await tick();
      expect(active()).toBe('sharkfin');
      expect(here()).toBe('/?channel=sharkfin&seq=3027');

      await back();
      expect(active()).toBe('general');
      expect(here()).toBe('/?channel=general');
      expect(highlightedSeq()).toBeNull();

      await forward();
      expect(active()).toBe('sharkfin');
      expect(highlightedSeq()).toBe('3027');
      expect(here()).toBe('/?channel=sharkfin&seq=3027');
    });

    it('a channel switch pushes an entry, and Back/Forward replay it without pushing duplicates', async () => {
      await mountAt('/?channel=general');
      const start = window.history.length;
      getStores().channels.setActiveChannel('sharkfin');
      await tick();
      expect(here()).toBe('/?channel=sharkfin');
      expect(window.history.length).toBe(start + 1);

      await back();
      expect(active()).toBe('general');
      await forward();
      expect(active()).toBe('sharkfin');
      await back();
      expect(active()).toBe('general');
      // Replays never add entries.
      expect(window.history.length).toBe(start + 1);
    });

    it('Back from a same-channel message jump returns to the live tail', async () => {
      await mountAt('/?channel=sharkfin');
      expect(el!.textContent).toContain('latest message');
      window.dispatchEvent(new CustomEvent('workfort:deep-link', { detail: { channel: 'sharkfin', seq: 3027 } }));
      await tick();
      expect(highlightedSeq()).toBe('3027');
      expect(getStores().messages.detachedFromTail()).toBe(true);
      expect(el!.textContent).not.toContain('latest message');

      history.mockClear();
      await back();
      expect(active()).toBe('sharkfin');
      expect(here()).toBe('/?channel=sharkfin');
      expect(highlightedSeq()).toBeNull();
      expect(history).toHaveBeenCalledWith('sharkfin', { limit: 50 });
      expect(getStores().messages.detachedFromTail()).toBe(false);
      expect(el!.textContent).toContain('latest message');

      await forward();
      expect(highlightedSeq()).toBe('3027');
    });

    it('Back from a message opened from the Latest feed returns to the Latest feed', async () => {
      await mountAt('/?channel=general');
      getStores().channels.openLatestFeed();
      await tick();
      expect(here()).toBe('/?view=feed');
      linkTo('#sharkfin#3027').click();
      await tick();
      expect(view()).toBe('channel');
      expect(active()).toBe('sharkfin');

      await back();
      expect(view()).toBe('feed');
      expect(here()).toBe('/?view=feed');

      await back();
      expect(view()).toBe('channel');
      expect(active()).toBe('general');
    });

    it("Back from the Latest feed to the same channel's tail leaves a detached message jump", async () => {
      await mountAt('/?channel=sharkfin');
      expect(el!.textContent).toContain('latest message');
      getStores().channels.openLatestFeed();
      await tick();
      expect(here()).toBe('/?view=feed');
      linkTo('#sharkfin#3027').click();
      await tick();
      expect(active()).toBe('sharkfin');
      expect(highlightedSeq()).toBe('3027');
      expect(getStores().messages.detachedFromTail()).toBe(true);

      await back();
      expect(view()).toBe('feed');
      expect(active()).toBe('sharkfin');

      history.mockClear();
      await back();
      expect(view()).toBe('channel');
      expect(active()).toBe('sharkfin');
      expect(here()).toBe('/?channel=sharkfin');
      expect(highlightedSeq()).toBeNull();
      expect(history).toHaveBeenCalledWith('sharkfin', { limit: 50 });
      expect(getStores().messages.detachedFromTail()).toBe(false);
      expect(el!.textContent).toContain('latest message');
    });

    it('opens the Latest feed from a ?view=feed URL', async () => {
      await mountAt('/?view=feed');
      expect(view()).toBe('feed');
    });
  });

  describe("under Scope's /forts/<fort>/chat", () => {
    it("pushes with Scope's own history state kept, ?channel= in the URL and the message only in state", async () => {
      await mountAt('/forts/home/chat?channel=general&tab=1', '/chat', { scopeKey: 'k1' });
      expect(here()).toBe('/forts/home/chat?tab=1&channel=general');
      expect(window.history.state).toMatchObject({ scopeKey: 'k1' });
      expect(navState()).toEqual({ view: 'channel', channel: 'general' });

      linkTo('#sharkfin#3027').click();
      await tick();
      expect(active()).toBe('sharkfin');
      expect(here()).toBe('/forts/home/chat?tab=1&channel=sharkfin');
      expect(window.history.state).toMatchObject({ scopeKey: 'k1' });
      expect(navState()).toEqual({ view: 'channel', channel: 'sharkfin', seq: 3027 });

      await back();
      expect(active()).toBe('general');
      expect(here()).toBe('/forts/home/chat?tab=1&channel=general');
      await forward();
      expect(active()).toBe('sharkfin');
      expect(highlightedSeq()).toBe('3027');
      expect(here()).not.toMatch(/seq=|message_id=/);
    });

    it('ignores popstate once the page has left /forts/<fort>/chat', async () => {
      await mountAt('/forts/home/chat?channel=general', '/chat');
      getStores().channels.setActiveChannel('sharkfin');
      await tick();
      // Scope navigates to another service; Back there must not move Chat.
      window.history.pushState({}, '', '/forts/home/files');
      window.dispatchEvent(
        new PopStateEvent('popstate', { state: { [NAV_STATE_KEY]: { view: 'channel', channel: 'general' } } }),
      );
      await tick();
      expect(active()).toBe('sharkfin');
    });

    it('removes its popstate listener on unmount', async () => {
      await mountAt('/forts/home/chat?channel=general', '/chat');
      getStores().channels.setActiveChannel('sharkfin');
      await tick();
      dispose?.();
      dispose = undefined;
      window.dispatchEvent(
        new PopStateEvent('popstate', { state: { [NAV_STATE_KEY]: { view: 'channel', channel: 'general' } } }),
      );
      await tick();
      expect(active()).toBe('sharkfin');
    });
  });

  describe('the Stats page', () => {
    for (const [url, route, base] of [
      ['/stats', undefined, '/'],
      ['/forts/home/chat/stats', '/chat/stats', '/forts/home/chat'],
    ] as const) {
      it(`opens from ${url}, links to a channel, and Back returns to it`, async () => {
        await mountAt(url, route);
        expect(view()).toBe('stats');
        expect(here()).toBe(url);
        expect(el!.querySelector('.sf-stats')).toBeTruthy();
        // Nothing is read behind the page.
        expect(getStores().channels.readableChannel()).toBe('');

        el!.querySelector<HTMLAnchorElement>('.sf-stats__channels a')!.click();
        await tick();
        expect(view()).toBe('channel');
        expect(active()).toBe('sharkfin');
        expect(here()).toBe(`${base}?channel=sharkfin`);

        await back();
        expect(view()).toBe('stats');
        expect(here()).toBe(url);
        await forward();
        expect(active()).toBe('sharkfin');
        expect(view()).toBe('channel');
      });
    }

    it('opens over a conversation and returns to it, also when that conversation is picked again', async () => {
      await mountAt('/?channel=general');
      getStores().channels.openStats();
      await tick();
      expect(here()).toBe('/stats');
      getStores().channels.setActiveChannel('general');
      await tick();
      expect(here()).toBe('/?channel=general');
      expect(el!.querySelector('.sf-stats')).toBeNull();
    });
  });
});
