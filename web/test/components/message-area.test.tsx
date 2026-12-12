// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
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
});
