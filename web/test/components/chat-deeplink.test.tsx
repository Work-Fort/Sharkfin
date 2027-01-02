// SPDX-License-Identifier: Apache-2.0
// Cross-channel deep links against the REAL stores: the mocked store in
// chat.test.tsx cannot catch effect-ordering races between it and chat.tsx.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render } from '@solidjs/web';

// `gate.tail`, when set, holds the newest-page (tail) fetch for #sharkfin until
// the test resolves it; `gate.generalSeqCollision` gives #general a row whose
// per-channel seq equals the #sharkfin target's; `gate.targetIsNewest` makes the
// target the newest message of #sharkfin, as it is for a fresh notification.
const gate = vi.hoisted(() => ({
  tail: null as Promise<void> | null,
  generalSeqCollision: false,
  aliasBody: false,
  targetIsNewest: false,
}));

const history = vi.hoisted(() =>
  vi.fn(async (
    channel: string,
    opts: { before?: number; after?: number; beforeSeq?: number; afterSeq?: number } = {},
  ) => {
    const msg = (id: number, seq: number, body: string) => ({
      id, seq, channel, from: 'kazw', body, sentAt: '2026-12-13T09:00:00Z',
    });
    if (channel === 'general') {
      if (gate.aliasBody) return [msg(5000, 1, 'see #agent-sharkfin#3027')];
      return gate.generalSeqCollision
        ? [msg(4000, 3027, 'general row with seq 3027'), msg(5000, 3028, 'see #sharkfin#3027')]
        : [msg(5000, 1, 'see #sharkfin#3027')];
    }
    // Seq 3027 in #sharkfin is global message id 9027.
    if (opts.beforeSeq != null) return [msg(9027, 3027, 'target message')];
    if (opts.before != null) return [msg(7001, 1001, 'legacy target')];
    if (opts.afterSeq != null || opts.after != null) return [];
    if (gate.tail) await gate.tail;
    return [gate.targetIsNewest ? msg(9027, 3027, 'target message') : msg(9999, 4000, 'latest message')];
  }),
);

vi.mock('../../src/client', () => {
  const channels = [
    { uuid: 'uuid-gen', name: 'general', public: true, member: true },
    { uuid: 'uuid-sf', name: 'sharkfin', public: true, member: true, aliases: ['agent-sharkfin'] },
  ];
  const client: Record<string, unknown> = {
    history,
    channels: async () => channels,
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
import { resetPagePreferences } from '../../src/lib/preferences';

const tick = () => new Promise((r) => setTimeout(r, 50));

describe('SharkfinChat cross-channel deep links (real stores)', () => {
  let dispose: (() => void) | undefined;
  afterEach(() => {
    gate.tail = null;
    gate.generalSeqCollision = false;
    gate.aliasBody = false;
    gate.targetIsNewest = false;
    history.mockClear();
    dispose?.();
    resetStores();
    document.body.innerHTML = '';
  });

  async function mount() {
    const el = document.createElement('div');
    document.body.appendChild(el);
    dispose = render(() => <SharkfinChat connected={true} />, el);
    await tick();
    getStores().channels.setActiveChannel('general');
    await tick();
    return el;
  }

  const highlighted = (el: Element) =>
    el.querySelector('.sf-msg--highlighted')?.getAttribute('data-message-id') ?? null;
  const highlightedSeq = (el: Element) =>
    el.querySelector('.sf-msg--highlighted')?.getAttribute('data-message-seq') ?? null;

  it('loads and highlights the target on the first #channel#seq click (#sharkfin#3294)', async () => {
    const el = await mount();
    (el.querySelector('button.sf-channel-ref--link') as HTMLButtonElement).click();
    await tick();
    expect(getStores().channels.activeChannel()).toBe('sharkfin');
    expect(history).toHaveBeenCalledWith('sharkfin', { beforeSeq: 3028, limit: 25 });
    expect(history).toHaveBeenCalledWith('sharkfin', { afterSeq: 3027, limit: 25 });
    expect(highlightedSeq(el)).toBe('3027');
    expect(highlighted(el)).toBe('9027');
  });

  it('a #old-name#seq link of a renamed channel opens the canonical channel at that message', async () => {
    gate.aliasBody = true;
    const el = await mount();
    const btn = el.querySelector('button.sf-channel-ref--link') as HTMLButtonElement;
    expect(btn.textContent).toBe('#agent-sharkfin#3027');
    expect(btn.title).toBe('Renamed to #sharkfin');
    btn.click();
    await tick();
    expect(getStores().channels.activeChannel()).toBe('sharkfin');
    expect(history).not.toHaveBeenCalledWith('agent-sharkfin', expect.anything());
    expect(highlightedSeq(el)).toBe('3027');
  });

  it('a /c/<old-name>/<seq> deep link of a renamed channel resolves to the canonical channel', async () => {
    const el = await mount();
    window.dispatchEvent(
      new CustomEvent('workfort:deep-link', {
        detail: { rawRoute: '/c/agent-sharkfin/3027' },
      }),
    );
    await tick();
    expect(getStores().channels.activeChannel()).toBe('sharkfin');
    expect(history).toHaveBeenCalledWith('sharkfin', { beforeSeq: 3028, limit: 25 });
    expect(highlightedSeq(el)).toBe('3027');
  });

  it('still resolves legacy message_id deep links by global id', async () => {
    const el = await mount();
    window.dispatchEvent(
      new CustomEvent('workfort:deep-link', {
        detail: { rawRoute: '/?channel=sharkfin&message_id=7001' },
      }),
    );
    await tick();
    expect(getStores().channels.activeChannel()).toBe('sharkfin');
    expect(history).toHaveBeenCalledWith('sharkfin', { before: 7002, limit: 25 });
    expect(highlighted(el)).toBe('7001');
  });

  it('jumps to the Scope bell notification route /chat?channel=<uuid>&seq=<seq>', async () => {
    const el = await mount();
    window.dispatchEvent(
      new CustomEvent('workfort:deep-link', {
        detail: { serviceRoute: '/chat?channel=uuid-sf&seq=3027' },
      }),
    );
    await tick();
    expect(getStores().channels.activeChannel()).toBe('sharkfin');
    expect(history).toHaveBeenCalledWith('sharkfin', { beforeSeq: 3028, limit: 25 });
    expect(highlightedSeq(el)).toBe('3027');
    expect(highlighted(el)).toBe('9027');
  });

  it('honors a seq notification route passed as the initial route on remount', async () => {
    const first = await mount();
    dispose?.();
    first.remove();
    const el = document.createElement('div');
    document.body.appendChild(el);
    dispose = render(() => <SharkfinChat connected={true} route="/chat?channel=uuid-sf&seq=3027" />, el);
    await tick();
    await tick();
    expect(getStores().channels.activeChannel()).toBe('sharkfin');
    expect(highlightedSeq(el)).toBe('3027');
  });

  it('a cross-channel jump is not cancelled by the channel-switch tail fetch (#sharkfin#3294)', async () => {
    const el = await mount();
    let releaseTail!: () => void;
    gate.tail = new Promise<void>((r) => (releaseTail = r));
    (el.querySelector('button.sf-channel-ref--link') as HTMLButtonElement).click();
    await tick();
    expect(getStores().channels.activeChannel()).toBe('sharkfin');
    expect(highlightedSeq(el)).toBe('3027');

    // The newest page requested by the channel switch lands after the jump.
    releaseTail();
    await tick();
    const ids = getStores().messages.messages().map((m) => m.id);
    expect(ids).toEqual([9027]);
    expect(el.querySelector('[data-message-id="9999"]')).toBeNull();
    expect(highlighted(el)).toBe('9027');
  });

  it('a cross-channel jump never treats the previous channel\'s rows as the target', async () => {
    gate.generalSeqCollision = true;
    const el = await mount();
    expect(getStores().messages.messages().some((m) => m.seq === 3027)).toBe(true);
    (el.querySelector('button.sf-channel-ref--link') as HTMLButtonElement).click();
    await tick();
    expect(getStores().channels.activeChannel()).toBe('sharkfin');
    expect(history).toHaveBeenCalledWith('sharkfin', { beforeSeq: 3028, limit: 25 });
    expect(highlightedSeq(el)).toBe('3027');
    expect(highlighted(el)).toBe('9027');
  });

  it('a cross-channel jump while another channel\'s highlight is showing highlights the new target', async () => {
    const el = await mount();
    (el.querySelector('button.sf-channel-ref--link') as HTMLButtonElement).click();
    await tick();
    expect(highlighted(el)).toBe('9027');
    window.dispatchEvent(
      new CustomEvent('workfort:deep-link', { detail: { rawRoute: '/?channel=general&seq=1' } }),
    );
    await tick();
    expect(getStores().channels.activeChannel()).toBe('general');
    expect(highlightedSeq(el)).toBe('1');
    expect(highlighted(el)).toBe('5000');
  });

  it('drops the highlight on a plain channel switch', async () => {
    const el = await mount();
    (el.querySelector('button.sf-channel-ref--link') as HTMLButtonElement).click();
    await tick();
    getStores().channels.setActiveChannel('general');
    await tick();
    getStores().channels.setActiveChannel('sharkfin');
    await tick();
    expect(highlighted(el)).toBeNull();
  });

  describe('a notification clicked while the tab is in the background (#sharkfin#605)', () => {
    let hidden = false;
    const setHidden = (value: boolean) => {
      hidden = value;
      document.dispatchEvent(new Event('visibilitychange'));
    };
    beforeEach(() => {
      gate.targetIsNewest = true;
      Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });
    });
    afterEach(() => {
      hidden = false;
      delete (document as unknown as { hidden?: boolean }).hidden;
      vi.useRealTimers();
    });
    const click = (seq: number, channel = 'sharkfin') =>
      window.dispatchEvent(new CustomEvent('workfort:deep-link', { detail: { channel, seq } }));
    const fakeTimers = () => vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });

    it('keeps the highlight until the tab is visible, then clears it after 3.5s', async () => {
      const el = await mount();
      fakeTimers();
      setHidden(true);
      click(3027);
      await vi.advanceTimersByTimeAsync(60_000);
      expect(highlighted(el)).toBe('9027');

      setHidden(false);
      await vi.advanceTimersByTimeAsync(3400);
      expect(highlighted(el)).toBe('9027');
      await vi.advanceTimersByTimeAsync(200);
      expect(highlighted(el)).toBeNull();
    });

    it('scrolls to the target again once the tab is visible', async () => {
      const el = await mount();
      setHidden(true);
      click(3027);
      await tick();
      const row = el.querySelector('[data-message-id="9027"]') as HTMLElement;
      // jsdom has no layout, so a jump shows as this scroll request.
      const scrollIntoView = vi.fn();
      row.scrollIntoView = scrollIntoView;
      setHidden(false);
      await tick();
      expect(scrollIntoView).toHaveBeenCalled();
    });

    it('a second click while hidden leaves only its own highlight and countdown', async () => {
      const el = await mount();
      fakeTimers();
      setHidden(true);
      click(3027);
      await vi.advanceTimersByTimeAsync(50);
      click(1, 'general');
      await vi.advanceTimersByTimeAsync(50);
      expect(highlighted(el)).toBe('5000');
      setHidden(false);
      await vi.advanceTimersByTimeAsync(3400);
      expect(highlighted(el)).toBe('5000');
      await vi.advanceTimersByTimeAsync(200);
      expect(highlighted(el)).toBeNull();
    });
  });

  describe('stale deep-link replay across remounts (#sharkfin#1564, #sharkfin#1565)', () => {
    afterEach(() => {
      window.history.replaceState(null, '', '/');
      resetPagePreferences();
    });

    async function mountAt(route?: string) {
      const el = document.createElement('div');
      document.body.appendChild(el);
      dispose = render(() => <SharkfinChat connected={true} route={route} />, el);
      await tick();
      await tick();
      return el;
    }

    async function remount(prev: Element, route?: string) {
      dispose?.();
      dispose = undefined;
      prev.remove();
      return mountAt(route);
    }

    it('a remount with the same page URL keeps the current channel and highlights nothing', async () => {
      window.history.replaceState(null, '', '/?channel=sharkfin&seq=3027');
      const first = await mountAt();
      expect(getStores().channels.activeChannel()).toBe('sharkfin');
      expect(highlightedSeq(first)).toBe('3027');

      getStores().channels.setActiveChannel('general');
      await tick();
      history.mockClear();

      const el = await remount(first);
      expect(getStores().channels.activeChannel()).toBe('general');
      expect(el.querySelector('.sf-msg--highlighted')).toBeNull();
      expect(history).not.toHaveBeenCalledWith('sharkfin', { beforeSeq: 3028, limit: 25 });
    });

    it('a remount with the same host route keeps the current channel', async () => {
      const first = await mountAt('/chat?channel=uuid-sf&seq=3027');
      expect(getStores().channels.activeChannel()).toBe('sharkfin');
      getStores().channels.setActiveChannel('general');
      await tick();

      const el = await remount(first, '/chat?channel=uuid-sf&seq=3027');
      expect(getStores().channels.activeChannel()).toBe('general');
      expect(el.querySelector('.sf-msg--highlighted')).toBeNull();
    });

    it('a remount in the same channel does not re-highlight the already-seen message', async () => {
      const first = await mountAt('/chat?channel=uuid-sf&seq=3027');
      expect(highlightedSeq(first)).toBe('3027');
      await new Promise((r) => setTimeout(r, 3600));
      expect(highlighted(first)).toBeNull();

      const el = await remount(first, '/chat?channel=uuid-sf&seq=3027');
      expect(getStores().channels.activeChannel()).toBe('sharkfin');
      expect(el.querySelector('.sf-msg--highlighted')).toBeNull();
    }, 10_000);

    it('a remount with a new route still navigates and highlights', async () => {
      const first = await mountAt('/chat?channel=uuid-sf&seq=3027');
      getStores().channels.setActiveChannel('general');
      await tick();
      const el = await remount(first, '/chat?channel=uuid-gen&seq=1');
      expect(getStores().channels.activeChannel()).toBe('general');
      expect(highlighted(el)).toBe('5000');
    });

    it('a workfort:deep-link event still applies to an already-seen message, and is not replayed on remount', async () => {
      const first = await mountAt('/chat?channel=uuid-sf&seq=3027');
      getStores().channels.setActiveChannel('general');
      await tick();
      window.dispatchEvent(
        new CustomEvent('workfort:deep-link', { detail: { serviceRoute: '/chat?channel=uuid-sf&seq=3027' } }),
      );
      await tick();
      expect(getStores().channels.activeChannel()).toBe('sharkfin');
      expect(highlightedSeq(first)).toBe('3027');

      getStores().channels.setActiveChannel('general');
      await tick();
      const el = await remount(first, '/chat?channel=uuid-sf&seq=3027');
      expect(getStores().channels.activeChannel()).toBe('general');
      expect(el.querySelector('.sf-msg--highlighted')).toBeNull();
    });

    it('an in-app link click is not replayed on remount after switching away', async () => {
      const first = await mountAt();
      getStores().channels.setActiveChannel('general');
      await tick();
      (first.querySelector('button.sf-channel-ref--link') as HTMLButtonElement).click();
      await tick();
      expect(getStores().channels.activeChannel()).toBe('sharkfin');

      getStores().channels.setActiveChannel('general');
      await tick();
      const el = await remount(first);
      expect(getStores().channels.activeChannel()).toBe('general');
      expect(el.querySelector('.sf-msg--highlighted')).toBeNull();
    });

    it('resetStores() clears the guard', async () => {
      const first = await mountAt('/chat?channel=uuid-sf&seq=3027');
      getStores().channels.setActiveChannel('general');
      await tick();
      dispose?.();
      dispose = undefined;
      first.remove();
      resetStores();
      await tick();
      const el = await mountAt('/chat?channel=uuid-sf&seq=3027');
      expect(getStores().channels.activeChannel()).toBe('sharkfin');
      expect(highlightedSeq(el)).toBe('3027');
    });

    it('a manual channel switch drops a deep link still waiting for its channel', async () => {
      const first = await mountAt();
      getStores().channels.setActiveChannel('general');
      await tick();
      window.dispatchEvent(
        new CustomEvent('workfort:deep-link', { detail: { serviceRoute: '/chat?channel=later&seq=7' } }),
      );
      await tick();
      expect(getStores().channels.activeChannel()).toBe('general');

      getStores().channels.setActiveChannel('sharkfin');
      await tick();
      getStores().channels.setChannels?.([
        { uuid: 'uuid-gen', name: 'general', public: true, member: true },
        { uuid: 'uuid-sf', name: 'sharkfin', public: true, member: true },
        { uuid: 'uuid-later', name: 'later', public: true, member: true },
      ] as never);
      await tick();
      expect(getStores().channels.activeChannel()).toBe('sharkfin');
      expect(first.querySelector('.sf-msg--highlighted')).toBeNull();
    });

    describe("under Scope's chat mount, the page URL keeps no consumed message link (#scope#924)", () => {
      const here = () => `${window.location.pathname}${window.location.search}${window.location.hash}`;

      it('strips the initial deep link from the page URL once applied, so a full reload does not replay it', async () => {
        window.history.replaceState(null, '', '/forts/home/chat?channel=sharkfin&seq=3027&tab=1');
        const first = await mountAt('/chat');
        expect(getStores().channels.activeChannel()).toBe('sharkfin');
        expect(highlightedSeq(first)).toBe('3027');
        // ?channel= stays (a reload reopens the conversation), the message does not (#sharkfin#1686).
        expect(here()).toBe('/forts/home/chat?tab=1&channel=sharkfin');

        // A full page reload (Force Refresh, a rollout): module state is gone, the URL is what is left.
        dispose?.();
        dispose = undefined;
        first.remove();
        resetStores();
        await tick();
        history.mockClear();
        const el = await mountAt('/chat');
        // The channel they were on opens again (remembered for the tab, not in the URL), without the old highlight.
        expect(getStores().channels.activeChannel()).toBe('sharkfin');
        expect(el.querySelector('.sf-msg--highlighted')).toBeNull();
        expect(history).not.toHaveBeenCalledWith('sharkfin', { beforeSeq: 3028, limit: 25 });
      });

      it('a full reload reopens the channel last open, not the one the old deep link named', async () => {
        window.history.replaceState(null, '', '/forts/home/chat?channel=sharkfin&seq=3027');
        const first = await mountAt('/chat');
        getStores().channels.setActiveChannel('general');
        await tick();
        dispose?.();
        dispose = undefined;
        first.remove();
        resetStores();
        await tick();
        const el = await mountAt('/chat');
        expect(getStores().channels.activeChannel()).toBe('general');
        expect(el.querySelector('.sf-msg--highlighted')).toBeNull();
      });

      it('strips a path deep link (/c/<channel>/<seq>) too', async () => {
        window.history.replaceState(null, '', '/forts/home/chat/c/sharkfin/3027');
        const first = await mountAt('/chat');
        expect(getStores().channels.activeChannel()).toBe('sharkfin');
        expect(highlightedSeq(first)).toBe('3027');
        expect(here()).toBe('/forts/home/chat?channel=sharkfin');
      });

      it('a remount after the strip keeps the current channel', async () => {
        window.history.replaceState(null, '', '/forts/home/chat?channel=sharkfin&seq=3027');
        const first = await mountAt('/chat');
        getStores().channels.setActiveChannel('general');
        await tick();
        const el = await remount(first, '/chat');
        expect(getStores().channels.activeChannel()).toBe('general');
        expect(el.querySelector('.sf-msg--highlighted')).toBeNull();
      });

      it('an in-app link click writes ?channel= but no &seq= into the page URL', async () => {
        window.history.replaceState(null, '', '/forts/home/chat');
        const first = await mountAt('/chat');
        expect(getStores().channels.activeChannel()).toBe('general');
        (first.querySelector('button.sf-channel-ref--link') as HTMLButtonElement).click();
        await tick();
        expect(getStores().channels.activeChannel()).toBe('sharkfin');
        expect(here()).toBe('/forts/home/chat?channel=sharkfin');
      });

      it('a host deep-link event is applied and leaves no deep link in the page URL', async () => {
        window.history.replaceState(null, '', '/forts/home/chat');
        const first = await mountAt('/chat');
        window.history.replaceState(null, '', '/forts/home/chat?channel=sharkfin&seq=3027');
        window.dispatchEvent(
          new CustomEvent('workfort:deep-link', { detail: { channel: 'sharkfin', seq: 3027 } }),
        );
        await tick();
        expect(getStores().channels.activeChannel()).toBe('sharkfin');
        expect(highlightedSeq(first)).toBe('3027');
        expect(here()).toBe('/forts/home/chat?channel=sharkfin');
      });

      it('a manual channel switch strips a stale deep link left in the page URL', async () => {
        window.history.replaceState(null, '', '/forts/home/chat');
        await mountAt('/chat');
        window.history.replaceState(null, '', '/forts/home/chat?channel=general&message_id=5000#msg-5000');
        getStores().channels.setActiveChannel('sharkfin');
        await tick();
        expect(here()).toBe('/forts/home/chat?channel=sharkfin');
      });
    });

    describe('standalone keeps its page URL deep links', () => {
      it('leaves ?channel=&seq= in place and an in-app link click still writes its canonical URL', async () => {
        window.history.replaceState(null, '', '/?channel=general');
        const first = await mountAt();
        (first.querySelector('button.sf-channel-ref--link') as HTMLButtonElement).click();
        await tick();
        expect(getStores().channels.activeChannel()).toBe('sharkfin');
        expect(`${window.location.pathname}${window.location.search}`).toBe('/?channel=sharkfin&seq=3027');
      });
    });
  });
});
