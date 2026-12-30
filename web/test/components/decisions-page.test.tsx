// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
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
    items: () => [], leaving: () => new Set(), openCount: () => 0, scope: () => 'for_me', setScope: vi.fn(), hasMore: () => false,
    loading: () => false, loadingMore: () => false, failed: () => false, refresh: vi.fn(), loadMore: vi.fn(),
    answerQuestion: vi.fn(), toggleChecklist: vi.fn(), applyAttachmentUrls: vi.fn(), ...over,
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
  });

  it('switches tabs, which only people with channels have', () => {
    const { container, store } = show();
    expect([...container.querySelectorAll('void-tabs-trigger')].map((t) => t.textContent)).toEqual(['For you', 'Open in your channels']);
    container.querySelector('void-tabs')!.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'untargeted' } }));
    expect(store.setScope).toHaveBeenCalledWith('untargeted');
    cleanup();
    expect(show({}, { currentUserType: 'agent' }).container.querySelector('void-tabs')).toBeNull();
    cleanup();
    expect(show({}, { channels: [] }).container.querySelector('void-tabs')).toBeNull();
  });

  it('offers to try again, and more', () => {
    const failed = show({ failed: () => true });
    expect(failed.container.textContent).toContain('Could not load decisions.');
    expect(failed.container.textContent).not.toContain('No open decisions');
    click(failed.button('Try again')!);
    expect(failed.store.refresh).toHaveBeenCalled();
    cleanup();
    const more = show({ items: () => [decision], hasMore: () => true });
    click(more.button('Show more')!);
    expect(more.store.loadMore).toHaveBeenCalled();
  });
});
