// SPDX-License-Identifier: Apache-2.0
// Cross-channel deep links against the REAL stores: the mocked store in
// chat.test.tsx cannot catch effect-ordering races between it and chat.tsx.
import { describe, it, expect, vi, afterEach } from 'vitest';
import { render } from 'solid-js/web';

const history = vi.hoisted(() =>
  vi.fn(async (
    channel: string,
    opts: { before?: number; after?: number; beforeSeq?: number; afterSeq?: number } = {},
  ) => {
    const msg = (id: number, seq: number, body: string) => ({
      id, seq, channel, from: 'kazw', body, sentAt: '2026-12-13T09:00:00Z',
    });
    if (channel === 'general') return [msg(5000, 1, 'see #sharkfin#3027')];
    // Seq 3027 in #sharkfin is global message id 9027.
    if (opts.beforeSeq != null) return [msg(9027, 3027, 'target message')];
    if (opts.before != null) return [msg(7001, 1001, 'legacy target')];
    if (opts.afterSeq != null || opts.after != null) return [];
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

const tick = () => new Promise((r) => setTimeout(r, 50));

describe('SharkfinChat cross-channel deep links (real stores)', () => {
  let dispose: (() => void) | undefined;
  afterEach(() => {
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
});
