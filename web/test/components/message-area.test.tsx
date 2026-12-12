// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { createSignal } from 'solid-js';
import { render } from 'solid-js/web';
import { MessageArea } from '../../src/components/message-area';
import type { Message as Msg } from '@workfort/sharkfin-client';

function renderInto(component: () => any) {
  const container = document.createElement('div');
  render(component, container);
  return container;
}

describe('MessageArea', () => {
  it('renders messages', () => {
    const msgs: Msg[] = [
      { id: 1, from: 'alice', body: 'hello', sentAt: '2026-03-15T09:00:00Z' },
      { id: 2, from: 'bob', body: 'hi', sentAt: '2026-03-15T09:01:00Z' },
    ];
    const el = renderInto(() => <MessageArea messages={msgs} />);
    const msgEls = el.querySelectorAll('.sf-msg');
    expect(msgEls.length).toBe(2);
  });

  it('groups consecutive messages from same author as continuations', () => {
    const msgs: Msg[] = [
      { id: 1, from: 'alice', body: 'first', sentAt: '2026-03-15T09:00:00Z' },
      { id: 2, from: 'alice', body: 'second', sentAt: '2026-03-15T09:00:30Z' },
    ];
    const el = renderInto(() => <MessageArea messages={msgs} />);
    const contMsgs = el.querySelectorAll('.sf-msg--cont');
    expect(contMsgs.length).toBe(1);
  });

  it('does not group messages from different authors', () => {
    const msgs: Msg[] = [
      { id: 1, from: 'alice', body: 'hi', sentAt: '2026-03-15T09:00:00Z' },
      { id: 2, from: 'bob', body: 'hey', sentAt: '2026-03-15T09:01:00Z' },
    ];
    const el = renderInto(() => <MessageArea messages={msgs} />);
    const contMsgs = el.querySelectorAll('.sf-msg--cont');
    expect(contMsgs.length).toBe(0);
  });

  it('renders date divider between messages on different days', () => {
    const msgs: Msg[] = [
      { id: 1, from: 'alice', body: 'older', sentAt: '2026-03-13T12:00:00Z' },
      { id: 2, from: 'bob', body: 'newer', sentAt: '2026-03-15T12:00:00Z' },
    ];
    const el = renderInto(() => <MessageArea messages={msgs} />);
    const dividers = el.querySelectorAll('void-divider');
    expect(dividers.length).toBeGreaterThanOrEqual(1);
  });

  it('does not render divider between same-day messages', () => {
    const msgs: Msg[] = [
      { id: 1, from: 'alice', body: 'first', sentAt: '2026-03-15T09:00:00Z' },
      { id: 2, from: 'bob', body: 'second', sentAt: '2026-03-15T10:00:00Z' },
    ];
    const el = renderInto(() => <MessageArea messages={msgs} />);
    const dividers = el.querySelectorAll('void-divider');
    expect(dividers.length).toBe(0);
  });

  it('does not group as continuation across day boundaries', () => {
    const msgs: Msg[] = [
      { id: 1, from: 'alice', body: 'day1', sentAt: '2026-03-13T23:00:00Z' },
      { id: 2, from: 'alice', body: 'day2', sentAt: '2026-03-15T01:00:00Z' },
    ];
    const el = renderInto(() => <MessageArea messages={msgs} />);
    const continuations = el.querySelectorAll('.sf-msg--cont');
    expect(continuations.length).toBe(0);
  });

  it('does not group messages more than 5 minutes apart or from alertmanager', () => {
    const farMsgs: Msg[] = [
      { id: 1, from: 'alice', body: 'morning', sentAt: '2026-03-15T09:00:00Z' },
      { id: 2, from: 'alice', body: 'later', sentAt: '2026-03-15T09:10:00Z' },
    ];
    const farEl = renderInto(() => <MessageArea messages={farMsgs} />);
    expect(farEl.querySelectorAll('.sf-msg--cont').length).toBe(0);

    const alertMsgs: Msg[] = [
      { id: 3, from: 'alertmanager', fromType: 'service', body: '[FIRING] A', sentAt: '2026-03-15T09:00:00Z' },
      { id: 4, from: 'alertmanager', fromType: 'service', body: '[RESOLVED] A', sentAt: '2026-03-15T09:00:10Z' },
    ];
    const alertEl = renderInto(() => <MessageArea messages={alertMsgs} />);
    expect(alertEl.querySelectorAll('.sf-msg--cont').length).toBe(0);
  });

  it('renders Seen by receipts under highest non-author read message', () => {
    const msgs: Msg[] = [
      { id: 1, from: 'kazw', body: 'first', sentAt: '2026-12-12T00:00:00Z' },
      { id: 2, from: 'agent-sharkfin', body: 'second', sentAt: '2026-12-12T00:01:00Z' },
      { id: 3, from: 'agent-sharkfin', body: 'third', sentAt: '2026-12-12T00:02:00Z' },
    ];
    const el = renderInto(() => (
      <MessageArea
        messages={msgs}
        readCursors={[
          { username: 'kazw', type: 'user', lastReadMessageId: 2 },
          { username: 'agent-sharkfin', type: 'agent', lastReadMessageId: 3 },
        ]}
      />
    ));

    const receipts = el.querySelectorAll('.sf-read-receipts');
    // kazw saw up to id=2 (message index 1), agent-sharkfin's own messages 2 & 3 leave id=1 for non-author receipt.
    expect(Array.from(receipts).map((r) => r.textContent)).toContain('Seen by kazw');
    const seenKazw = Array.from(receipts).filter((r) => r.textContent?.includes('kazw'));
    expect(seenKazw).toHaveLength(1);
  });

  it('scrolls to bottom on equal-length channel switch and preserves user scroll-up', async () => {
    const { createSignal } = await import('solid-js');
    const makeBatch = (prefix: string): Msg[] =>
      Array.from({ length: 50 }, (_, idx) => ({
        id: idx + 1,
        from: 'alice',
        body: `${prefix}-${idx + 1}`,
        sentAt: '2026-12-12T00:00:00Z',
      }));

    const [channel, setChannel] = createSignal('general');
    const [msgs, setMsgs] = createSignal<Msg[]>(makeBatch('gen'));

    const el = renderInto(() => <MessageArea channel={channel()} messages={msgs()} />);
    const scroller = el.querySelector('.sf-messages') as HTMLDivElement;

    Object.defineProperty(scroller, 'clientHeight', { value: 400, configurable: true });
    let scrollHeightVal = 1200;
    Object.defineProperty(scroller, 'scrollHeight', {
      get: () => scrollHeightVal,
      configurable: true,
    });
    let scrollTopVal = 0;
    Object.defineProperty(scroller, 'scrollTop', {
      get: () => scrollTopVal,
      set: (v: number) => {
        scrollTopVal = v;
      },
      configurable: true,
    });

    // Simulate user scrolling up away from bottom.
    scrollTopVal = 150;
    scroller.dispatchEvent(new Event('scroll'));

    // New message while user is scrolled up should NOT yank them back to bottom.
    scrollHeightVal = 1300;
    setMsgs((prev) => [
      ...prev,
      { id: 51, from: 'alice', body: 'new-msg', sentAt: '2026-12-12T00:01:00Z' },
    ]);
    await Promise.resolve();
    expect(scrollTopVal).toBe(150);

    // Switching to another channel with exact same 50 message count resets pin & scrolls to bottom.
    scrollHeightVal = 1400;
    setChannel('devops');
    setMsgs(makeBatch('dev'));
    await Promise.resolve();
    expect(scrollTopVal).toBe(1400);
  });

  it('highlights and scrolls deep-linked message into view', async () => {
    const msgs: Msg[] = [
      { id: 10, from: 'alice', body: 'before', sentAt: '2026-12-12T00:00:00Z' },
      { id: 42, from: 'bob', body: 'target', sentAt: '2026-12-12T00:01:00Z' },
    ];
    const scrollIntoView = vi.fn();
    const origScrollIntoView = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = scrollIntoView;
    try {
      const el = renderInto(() => (
        <MessageArea channel="devops" messages={msgs} highlightMessageId={42} />
      ));
      await Promise.resolve();
      const target = el.querySelector('[data-message-id="42"]') as HTMLElement;
      expect(target).toBeTruthy();
      expect(target.classList.contains('sf-msg--highlighted')).toBe(true);
      expect(scrollIntoView).toHaveBeenCalledWith({ block: 'center', behavior: 'smooth' });
    } finally {
      Element.prototype.scrollIntoView = origScrollIntoView;
    }
  });

  it('renders Load older messages button and preserves scroll position when older messages prepend', async () => {
    const [msgs, setMsgs] = createSignal<Msg[]>([
      { id: 10, from: 'alice', body: 'latest 10', sentAt: '2026-12-12T00:05:00Z' },
    ]);
    let scrollTopVal = 40;
    let scrollHeightVal = 300;
    const onLoadOlder = vi.fn(async () => {
      setMsgs([
        { id: 8, from: 'alice', body: 'older 8', sentAt: '2026-12-12T00:03:00Z' },
        { id: 9, from: 'alice', body: 'older 9', sentAt: '2026-12-12T00:04:00Z' },
        { id: 10, from: 'alice', body: 'latest 10', sentAt: '2026-12-12T00:05:00Z' },
      ]);
      scrollHeightVal = 540;
      return true;
    });

    const el = renderInto(() => (
      <MessageArea channel="general" messages={msgs()} hasMore={true} onLoadOlder={onLoadOlder} />
    ));
    const list = el.querySelector('.sf-messages') as HTMLDivElement;
    Object.defineProperty(list, 'clientHeight', { configurable: true, value: 200 });
    Object.defineProperty(list, 'scrollHeight', { configurable: true, get: () => scrollHeightVal });
    Object.defineProperty(list, 'scrollTop', {
      configurable: true,
      get: () => scrollTopVal,
      set: (v: number) => {
        scrollTopVal = v;
      },
    });

    const loadBtn = Array.from(el.querySelectorAll('.sf-messages__top void-button')).find((b) =>
      b.textContent?.includes('Load older messages'),
    ) as HTMLElement;
    expect(loadBtn).toBeTruthy();

    loadBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await Promise.resolve();
    await Promise.resolve();

    expect(onLoadOlder).toHaveBeenCalledOnce();
    expect(scrollTopVal).toBe(280);
  });

  it('renders New unread divider and Jump to latest button when scrolled up', async () => {
    const [msgs, setMsgs] = createSignal<Msg[]>([
      { id: 1, from: 'alice', body: 'read', sentAt: '2026-12-12T00:00:00Z' },
      { id: 2, from: 'bob', body: 'unread 1', sentAt: '2026-12-12T00:01:00Z' },
      { id: 3, from: 'bob', body: 'unread 2', sentAt: '2026-12-12T00:02:00Z' },
    ]);
    const onJumpToLatest = vi.fn();

    const el = renderInto(() => (
      <MessageArea
        channel="sharkfin"
        messages={msgs()}
        unreadCountOnEntry={2}
        onJumpToLatest={onJumpToLatest}
      />
    ));

    const newDivider = el.querySelector('void-divider.sf-unread-divider');
    expect(newDivider?.getAttribute('label')).toBe('New');

    const list = el.querySelector('.sf-messages') as HTMLDivElement;
    let scrollTopVal = 100;
    Object.defineProperty(list, 'clientHeight', { configurable: true, value: 300 });
    Object.defineProperty(list, 'scrollHeight', { configurable: true, value: 1000 });
    Object.defineProperty(list, 'scrollTop', {
      configurable: true,
      get: () => scrollTopVal,
      set: (v: number) => {
        scrollTopVal = v;
      },
    });

    list.dispatchEvent(new Event('scroll'));
    await Promise.resolve();

    setMsgs([
      ...msgs(),
      { id: 4, from: 'bob', body: 'newest', sentAt: '2026-12-12T00:03:00Z' },
    ]);
    await Promise.resolve();

    const jumpBtn = el.querySelector('.sf-jump-latest void-button') as HTMLElement;
    expect(jumpBtn).toBeTruthy();
    expect(jumpBtn.textContent).toContain('1 new');

    jumpBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await Promise.resolve();
    expect(scrollTopVal).toBe(1000);
    expect(onJumpToLatest).toHaveBeenCalledOnce();
    expect(el.querySelector('.sf-jump-latest')).toBeFalsy();
  });

  it('stays pinned when layout growth triggers a scroll event and force-pins on self-send', async () => {
    const [msgs, setMsgs] = createSignal<Msg[]>([
      { id: 1, from: 'alice', body: 'msg 1', sentAt: '2026-12-12T00:00:00Z' },
      { id: 2, from: 'alice', body: 'msg 2', sentAt: '2026-12-12T00:01:00Z' },
    ]);
    const [sendTrigger, setSendTrigger] = createSignal(0);

    const el = renderInto(() => (
      <MessageArea
        channel="sharkfin"
        messages={msgs()}
        currentUsername="kazw"
        scrollToBottomTrigger={sendTrigger()}
      />
    ));
    const list = el.querySelector('.sf-messages') as HTMLDivElement;
    let clientHeightVal = 400;
    let scrollHeightVal = 1000;
    let scrollTopVal = 1000;
    Object.defineProperty(list, 'clientHeight', { configurable: true, get: () => clientHeightVal });
    Object.defineProperty(list, 'scrollHeight', { configurable: true, get: () => scrollHeightVal });
    Object.defineProperty(list, 'scrollTop', {
      configurable: true,
      get: () => scrollTopVal,
      set: (v: number) => {
        scrollTopVal = v;
      },
    });

    // Establish initial pinned scroll metrics at bottom (600 + 400 = 1000).
    scrollTopVal = 600;
    list.dispatchEvent(new Event('scroll'));

    // Composer grows or new message grows scrollHeight (now 1120) BEFORE rAF/ResizeObserver,
    // firing an interim scroll event where scrollTop is still 600 -> must stay pinned and jump to 1120!
    scrollHeightVal = 1120;
    clientHeightVal = 360;
    list.dispatchEvent(new Event('scroll'));
    expect(scrollTopVal).toBe(1120);
    expect(el.querySelector('.sf-jump-latest')).toBeFalsy();

    // User genuinely scrolls way up away from bottom -> unpinned.
    scrollTopVal = 100;
    list.dispatchEvent(new Event('scroll'));
    expect(el.querySelector('.sf-jump-latest')).toBeTruthy();

    // Self-sent message / scrollToBottomTrigger ALWAYS force-scrolls back to bottom.
    scrollHeightVal = 1250;
    setSendTrigger((n) => n + 1);
    setMsgs([
      ...msgs(),
      { id: 3, from: 'kazw', body: 'my message', sentAt: '2026-12-12T00:02:00Z' },
    ]);
    await Promise.resolve();
    expect(scrollTopVal).toBe(1250);
    expect(el.querySelector('.sf-jump-latest')).toBeFalsy();
  });

  it('forwards reactions, canReact, and onToggleReaction to Message rows', () => {
    const onToggleReaction = vi.fn();
    const msgs: Msg[] = [
      {
        id: 12,
        from: 'alice',
        body: 'hello',
        sentAt: '2026-12-12T00:00:00Z',
        reactions: [{ emoji: '🚀', count: 1, users: ['kazw'] }],
      },
    ];
    const el = renderInto(() => (
      <MessageArea
        channel="sharkfin"
        messages={msgs}
        currentUsername="kazw"
        canReact
        onToggleReaction={onToggleReaction}
      />
    ));
    const pill = el.querySelector('void-reaction') as any;
    expect(pill).toBeTruthy();
    expect(pill.value ?? pill.getAttribute('value')).toBe('🚀');
    pill.dispatchEvent(new CustomEvent('void-change', { bubbles: true, cancelable: true }));
    expect(onToggleReaction).toHaveBeenCalledWith(12, '🚀');
  });
});
