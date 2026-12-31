// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import type { DecisionItem } from '@workfort/sharkfin-client';
import { DecisionsPage } from '../../src/components/decisions-page';
import type { DecisionsStore } from '../../src/stores/decisions';

const metadata = {
  a2ui: [{}],
  a2ui_prompt: { kind: 'question', mode: 'single', question: 'Ship it?', options: [{ id: 'A', label: 'Yes' }], for: ['alice'] },
};
const decision: DecisionItem = {
  channelUuid: 'u',
  message: { id: 9, seq: 4, channel: 'dev', from: 'bot', body: 'Ship it?', sentAt: '2026-12-14T10:00:00Z', metadata },
};

let dispose: (() => void) | undefined;
let container: HTMLElement;
function cleanup() {
  dispose?.();
  dispose = undefined;
  container?.remove();
}

function show(over: Partial<Record<keyof DecisionsStore, unknown>> = {}, props: Partial<Parameters<typeof DecisionsPage>[0]> = {}) {
  const store = {
    items: () => [], leaving: () => new Set(), openCount: () => 0, scope: () => 'for_me', setScope: vi.fn(), newestFirst: () => true, setNewestFirst: vi.fn(), hasMore: () => false,
    loading: () => false, loadingMore: () => false, failed: () => false, refresh: vi.fn(), loadMore: vi.fn(),
    answerQuestion: vi.fn(), toggleChecklist: vi.fn(), withdraw: vi.fn(), applyAttachmentUrls: vi.fn(), ...over,
  } as unknown as DecisionsStore;
  const onNavigateDeepLink = vi.fn();
  container = document.createElement('div');
  document.body.append(container);
  dispose = render(() => (
    <DecisionsPage
      store={store}
      channels={[{ name: 'dev', public: true, member: true }]}
      dms={[]}
      currentUsername="alice"
      currentUserType="user"
      onNavigateDeepLink={onNavigateDeepLink}
      {...props}
    />
  ), container);
  const button = (text: string) => [...container.querySelectorAll('void-button')].find((b) => b.textContent?.trim() === text);
  return { container, store, onNavigateDeepLink, button };
}
const click = (el: Element) => el.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));

describe('DecisionsPage', () => {
  afterEach(cleanup);

  it('shows where a card is, and jumps to it', () => {
    const { container, button, onNavigateDeepLink } = show({ items: () => [decision] });
    expect(container.querySelector('h2')!.textContent).toBe('Decisions');
    const link = container.querySelector<HTMLAnchorElement>('.sf-decisions__channel')!;
    expect(link.textContent).toBe('#dev');
    link.click();
    expect(onNavigateDeepLink).toHaveBeenLastCalledWith({ channel: 'dev' });
    click(button('View in channel')!);
    expect(onNavigateDeepLink).toHaveBeenLastCalledWith({ channel: 'dev', seq: 4 });
    expect(container.querySelector('.sf-question')).not.toBeNull();
  });

  it('has a text for no cards in each tab', () => {
    expect(show().container.textContent).toContain('No open decisions waiting on you.');
    cleanup();
    expect(show({ scope: () => 'untargeted' }).container.textContent).toContain('No open decisions in your channels.');
    cleanup();
    expect(show({ scope: () => 'sent' }).container.textContent).toContain('No open decisions sent by you.');
  });

  it('switches tabs; only people with channels have that of their channels', () => {
    const tabs = (c: HTMLElement) => [...c.querySelectorAll('void-tabs-trigger')].map((t) => t.textContent);
    const { container, store } = show();
    expect(tabs(container)).toEqual(['For you', 'Open in your channels', 'Sent by you']);
    container.querySelector('void-tabs')!.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'untargeted' } }));
    expect(store.setScope).toHaveBeenCalledWith('untargeted');
    container.querySelector('void-tabs')!.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'sent' } }));
    expect(store.setScope).toHaveBeenLastCalledWith('sent');
    cleanup();
    expect(tabs(show({}, { currentUserType: 'agent' }).container)).toEqual(['For you', 'Sent by you']);
    cleanup();
    expect(tabs(show({}, { channels: [] }).container)).toEqual(['For you', 'Sent by you']);
  });

  it('withdraws a card that the reader sent, and says when that failed', async () => {
    expect(show({ items: () => [decision] }).button('Withdraw')).toBeUndefined();
    cleanup();
    const withdraw = vi.fn().mockRejectedValueOnce(new Error('forbidden')).mockResolvedValue(undefined);
    const { container, button } = show({ items: () => [decision], scope: () => 'sent', withdraw });
    const settle = async () => {
      for (let i = 0; i < 5; i++) await Promise.resolve();
      flush();
    };
    click(button('Withdraw')!);
    await settle();
    expect(withdraw).toHaveBeenCalledWith(9);
    expect(container.querySelector('[role="alert"]')!.textContent).toBe('Could not withdraw decision.');
    click(button('Withdraw')!);
    await settle();
    expect(withdraw).toHaveBeenCalledTimes(2);
    expect(container.querySelector('[role="alert"]')).toBeNull();
  });

  it('shows the newest card last, below the button for older ones and outside the tab bar', () => {
    const older = { ...decision, message: { ...decision.message, id: 8 } };
    const { container, button } = show({ items: () => [older, decision], hasMore: () => true });
    const scroller = container.querySelector('.sf-decisions__scroll')!;
    expect([...scroller.querySelectorAll('.sf-decisions__item')].map((el) => el.getAttribute('data-message-id'))).toEqual(['8', '9']);
    expect(button('Load older')!.compareDocumentPosition(scroller.querySelector('.sf-decisions__list')!)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    expect(scroller.querySelector('void-tabs-list, h2')).toBeNull();
  });

  it('has a Newest first switch, and offers newer cards when it is off', () => {
    const on = show({ items: () => [decision], hasMore: () => true });
    const sw = on.container.querySelector<HTMLElement & { checked: boolean }>('.sf-main__header void-switch')!;
    expect(sw.textContent!.trim()).toBe('Newest first');
    expect(sw.checked || sw.hasAttribute('checked')).toBe(true);
    sw.dispatchEvent(new CustomEvent('void-change', { detail: { checked: false } }));
    expect(on.store.setNewestFirst).toHaveBeenCalledWith(false);
    cleanup();
    const off = show({ items: () => [decision], hasMore: () => true, newestFirst: () => false });
    expect(off.button('Load newer')).toBeDefined();
    expect(off.button('Load older')).toBeUndefined();
  });

  it('offers to try again, and more', () => {
    const failed = show({ failed: () => true });
    expect(failed.container.textContent).toContain('Could not load decisions.');
    expect(failed.container.textContent).not.toContain('No open decisions');
    click(failed.button('Try again')!);
    expect(failed.store.refresh).toHaveBeenCalled();
    cleanup();
    const more = show({ items: () => [decision], hasMore: () => true });
    click(more.button('Load older')!);
    expect(more.store.loadMore).toHaveBeenCalled();
    cleanup();
    const loading = show({ items: () => [decision], hasMore: () => true, loadingMore: () => true });
    expect(loading.button('Loading older…')).toBeDefined();
  });
});
