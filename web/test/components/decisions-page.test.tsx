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
    // Inside the card, at its top.
    const sender = container.querySelector('.sf-question > .sf-card-sender')!;
    expect(sender.querySelector('.sf-card-sender__name')!.textContent).toBe('bot');
    expect(sender.querySelector('.sf-card-sender__place')!.textContent).toBe('#dev');
    expect(sender.querySelector('time')!.getAttribute('datetime')).toBe('2026-12-14T10:00:00Z');
    click(button('View in channel')!);
    expect(onNavigateDeepLink).toHaveBeenLastCalledWith({ channel: 'dev', seq: 4 });
    expect(container.querySelector('.sf-question')).not.toBeNull();
  });

  it('shows a service by its name and icon with a badge, and others without one', () => {
    const from = (fromType: string) => ({ items: () => [{ ...decision, message: { ...decision.message, from: 'service-x', fromType } }] });
    const user = { username: 'service-x', displayName: 'App X', online: true, type: 'service', avatarUrl: '/a/x' };
    const { container } = show(from('service'), { usersByName: new Map([['service-x', user]]) });
    const sender = container.querySelector('.sf-card-sender')!;
    expect(sender.querySelector('.sf-card-sender__name')!.textContent).toBe('App X');
    expect(sender.querySelector('void-badge')!.textContent).toBe('bot');
    const avatar = sender.querySelector('void-avatar') as HTMLElement & { src?: string };
    expect(avatar.src ?? avatar.getAttribute('src')).toBe('/a/x');
    cleanup();
    const agent = show(from('agent')).container.querySelector('.sf-card-sender')!;
    expect(agent.querySelector('.sf-card-sender__name')!.textContent).toBe('service-x');
    expect(agent.querySelector('void-badge')).toBeNull();
  });

  it('stands above a card that has a header of its own', () => {
    const own = { ...metadata, a2ui_prompt: { ...metadata.a2ui_prompt, header: { title: 'The work' } } };
    const { container } = show({ items: () => [{ ...decision, message: { ...decision.message, metadata: own } }] });
    expect(container.querySelectorAll('.sf-card-sender')).toHaveLength(1);
    expect(container.querySelector('.sf-decisions__body > .sf-card-sender')).not.toBeNull();
  });

  it('has a text for no cards in each tab', () => {
    expect(show().container.textContent).toContain('No open decisions waiting on you.');
    cleanup();
    expect(show({ scope: () => 'untargeted' }).container.textContent).toContain('No open decisions in your channels.');
    cleanup();
    expect(show({ scope: () => 'sent' }).container.textContent).toContain('No open decisions sent by you.');
  });

  it('switches tabs; only people with channels have that of their channels', () => {
    // Without the short names for phones, which screen readers skip.
    const tabs = (c: HTMLElement) =>
      [...c.querySelectorAll('void-tabs-trigger')].map((t) => (t.querySelector('span:not([aria-hidden])') ?? t).textContent);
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

  describe('files', () => {
    const file = (id: string, filename: string, contentType: string) => ({
      id, filename, contentType, sizeBytes: 1000, inline: !contentType.startsWith('application'), url: `/files/${id}`, urlExpiresAt: '2099-01-01T00:00:00Z',
    });
    const withFiles = (attachments: ReturnType<typeof file>[], prompt: object = {}): DecisionItem => ({
      ...decision,
      message: { ...decision.message, attachments, metadata: { ...metadata, a2ui_prompt: { ...metadata.a2ui_prompt, ...prompt } } },
    });
    const listed = (c: HTMLElement) => c.querySelector('.sf-decisions__body > .sf-msg__files-box');

    it('shows the pictures in the card, and only the other files below it', async () => {
      const d = withFiles([file('pic', 'drawing.png', 'image/png'), file('doc', 'spec.pdf', 'application/pdf')]);
      const { container } = show({ items: () => [d] });
      const box = listed(container)!;
      expect(container.querySelector('.sf-question')!.compareDocumentPosition(box)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
      expect(box.querySelector('void-image')).toBeNull();
      // The first card loads Voidable's A2UI, which takes more than the usual second on a busy machine.
      await vi.waitFor(() => expect(container.querySelector('.sf-question void-image img')!.getAttribute('alt')).toBe('drawing.png'), {
        timeout: 4000,
      });
      expect(container.querySelector('.sf-question void-image')!.getAttribute('lightbox-group')).toBe('decision-9');
      expect(box.querySelector('void-file-chip')!.getAttribute('name')).toBe('spec.pdf');
    });

    it("does not repeat the card's own media, and adds the other pictures to the card", async () => {
      const own = [file('pic', 'own.png', 'image/png'), file('opt', 'option.png', 'image/png')];
      const prompt = { media: 'pic', options: [{ id: 'A', label: 'Yes', image: 'opt' }] };
      expect(listed(show({ items: () => [withFiles(own, prompt)] }).container)).toBeNull();
      cleanup();
      const { container } = show({ items: () => [withFiles([...own, file('more', 'more.png', 'image/png')], prompt)] });
      expect(listed(container)).toBeNull();
      await vi.waitFor(() =>
        expect([...container.querySelectorAll('.sf-question__strip void-image img')].map((i) => i.getAttribute('alt'))).toEqual(['more.png']),
      );
    });

    it('keeps the four drawings of one card inside it', async () => {
      const drawings = ['one', 'two', 'three', 'four'].map((n) => file(n, `${n}.png`, 'image/png'));
      const { container } = show({ items: () => [withFiles(drawings, { media: 'one' })] });
      await vi.waitFor(() => expect(container.querySelectorAll('.sf-question void-image')).toHaveLength(4));
      expect(container.querySelectorAll('.sf-question__strip void-image')).toHaveLength(3);
      expect(container.querySelectorAll('.sf-msg__files')).toHaveLength(0);
    });

    it('adds nothing to a card without files', () => {
      expect(listed(show({ items: () => [decision] }).container)).toBeNull();
    });
  });
});
