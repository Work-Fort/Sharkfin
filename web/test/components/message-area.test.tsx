// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';
import { MessageArea } from '../../src/components/message-area';
import type { Message as Msg } from '@workfort/sharkfin-client';
import { ensureSessionIdentity, resetSessionIdentity, sessionUsername } from '../../src/lib/session-identity';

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

  it("notes under a sent message who can't read the channel", () => {
    const msgs: Msg[] = [
      { id: 1, from: 'alice', body: '@sharkfin @bob look', sentAt: '2026-03-15T09:00:00Z' },
      { id: 2, from: 'alice', body: 'hi', sentAt: '2026-03-15T09:01:00Z' },
    ];
    const notes = (channel: string, names: string[], isDM = false) =>
      [
        ...renderInto(() => (
          <MessageArea channel={channel} isDM={isDM} messages={msgs} unreadableMentions={new Map([[1, names]])} />
        )).querySelectorAll('.sf-msg__unreadable'),
      ].map((n) => `${n.closest('.sf-msg')?.getAttribute('data-message-id')}: ${n.textContent}`);

    expect(notes('alerts', ['sharkfin'])).toEqual(["1: @sharkfin can't read #alerts and wasn't notified."]);
    expect(notes('alerts', ['sharkfin', 'bob'])).toEqual([
      "1: @sharkfin and @bob can't read #alerts and weren't notified.",
    ]);
    expect(notes('dm-1', ['sharkfin'], true)).toEqual(["1: @sharkfin can't read this conversation and wasn't notified."]);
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

  describe('Seen by with Sharkfin session identity (MFE mode)', () => {
    afterEach(() => {
      vi.unstubAllGlobals();
      resetSessionIdentity();
    });

    it('hides own username from Seen by when currentUsername comes from the session', async () => {
      vi.stubGlobal(
        'fetch',
        vi.fn().mockResolvedValue(
          new Response(JSON.stringify({ identity: { username: 'kazw' } }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        ),
      );
      await ensureSessionIdentity();
      expect(sessionUsername()).toBe('kazw');

      const msgs: Msg[] = [
        { id: 1, from: 'alice', body: 'first', sentAt: '2026-12-12T00:00:00Z' },
        { id: 2, from: 'alice', body: 'second', sentAt: '2026-12-12T00:01:00Z' },
      ];
      const el = renderInto(() => (
        <MessageArea
          messages={msgs}
          currentUsername={sessionUsername()}
          readCursors={[
            { username: 'kazw', type: 'user', lastReadMessageId: 2 },
            { username: 'bob', type: 'user', lastReadMessageId: 2 },
          ]}
        />
      ));

      const texts = Array.from(el.querySelectorAll('.sf-read-receipts')).map((r) => r.textContent ?? '');
      expect(texts).toContain('Seen by bob');
      expect(texts.some((t) => t.includes('kazw'))).toBe(false);
    });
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
    flush();
    await Promise.resolve();
    expect(scrollTopVal).toBe(150);

    // Switching to another channel with exact same 50 message count resets pin & scrolls to bottom.
    scrollHeightVal = 1400;
    setChannel('devops');
    flush();
    setMsgs(makeBatch('dev'));
    flush();
    await Promise.resolve();
    expect(scrollTopVal).toBe(1400);
  });

  it('mounts action bars only where the keyboard can get next: both ends, and around the focused message', () => {
    const msgs = [1, 2, 3, 4, 5, 6, 7, 8].map((id): Msg => ({ id, seq: id, from: 'alice', body: `m${id}`, sentAt: '2026-12-12T00:00:00Z' }));
    const el = renderInto(() => <MessageArea channel="general" messages={msgs} currentUsername="me" />);
    flush();
    const bars = () =>
      [...el.querySelectorAll<HTMLElement>('.sf-msg')].filter((m) => m.querySelector('.sf-msg__actions')).map((m) => Number(m.dataset.messageId));
    expect(bars()).toEqual([1, 8]);
    el.querySelector('[data-message-id="5"] time')!.dispatchEvent(new FocusEvent('focusin', { bubbles: true }));
    expect(bars()).toEqual([1, 4, 5, 6, 8]);
  });

  describe('while a message\'s emoji picker or menu is open (#sharkfin#2496)', () => {
    function setup() {
      const msg = (id: number, from = 'alice'): Msg => ({ id, seq: id, from, body: `m${id}`, sentAt: '2026-12-12T00:00:00Z' });
      const [msgs, setMsgs] = createSignal<Msg[]>([1, 2, 3].map((id) => msg(id)));
      const el = renderInto(() => (
        <MessageArea channel="general" messages={msgs()} currentUsername="me" canReact onToggleReaction={() => {}} />
      ));
      flush();
      const scroller = el.querySelector('.sf-messages') as HTMLDivElement;
      let height = 1200;
      let top = 800;
      Object.defineProperty(scroller, 'clientHeight', { value: 400 });
      Object.defineProperty(scroller, 'scrollHeight', { get: () => height });
      Object.defineProperty(scroller, 'scrollTop', { get: () => top, set: (v: number) => { top = Math.min(v, height - 400); } });
      // The pointer is on the message whose picker or menu is opened.
      el.querySelector('[data-message-id="2"]')!.dispatchEvent(new Event('pointerenter'));
      const popover = (kind: string) => el.querySelector(`[data-message-id="2"] .sf-msg__actions .sf-msg__${kind}-popover`)!;
      return {
        top: () => top,
        scrollTo: (v: number) => { top = v; scroller.dispatchEvent(new Event('scroll')); flush(); },
        set: (kind: string, open: boolean) => { popover(kind).dispatchEvent(new CustomEvent(open ? 'void-open' : 'void-close')); flush(); },
        add: (id: number, from?: string) => { height += 100; setMsgs((prev) => [...prev, msg(id, from)]); flush(); },
        addTogether: (...ids: number[]) => { height += 100 * ids.length; setMsgs((prev) => [...prev, ...ids.map((id) => msg(id))]); flush(); },
        remove: (id: number) => { setMsgs((prev) => prev.filter((m) => m.id !== id)); flush(); },
        pill: () => el.querySelector('.sf-jump-latest')?.textContent?.trim(),
      };
    }

    it('counts every message when several arrive in one update', () => {
      const a = setup();
      a.set('react', true);
      a.addTogether(4, 5, 6);
      expect(a.pill()).toBe('3 new ↓');
      a.add(7);
      expect(a.pill()).toBe('4 new ↓');
    });

    it.each(['react', 'reply'])('holds the list, counts what came in, and follows the tail again once closed (%s)', (kind) => {
      const a = setup();
      a.set(kind, true);
      a.add(4);
      a.add(5, 'me'); // Sent from another device.
      expect(a.top()).toBe(800);
      expect(a.pill()).toBe('2 new ↓');
      a.set(kind, false);
      expect(a.top()).toBe(1000);
      expect(a.pill()).toBeUndefined();
    });

    it('stays put after closing when the reader was scrolled up', () => {
      const a = setup();
      a.scrollTo(300);
      a.set('reply', true);
      a.add(4);
      a.set('reply', false);
      expect(a.top()).toBe(300);
      expect(a.pill()).toBe('1 new ↓');
    });

    it('waits for the end of the press that closed it, and keeps holding if that press opened another', async () => {
      const a = setup();
      a.set('react', true);
      a.add(4);
      window.dispatchEvent(new Event('pointerdown'));
      a.set('react', false);
      expect(a.top()).toBe(800);
      window.dispatchEvent(new Event('pointerup'));
      a.set('reply', true);
      await new Promise((r) => setTimeout(r, 5));
      expect(a.top()).toBe(800);
      window.dispatchEvent(new Event('pointerdown'));
      a.set('reply', false);
      window.dispatchEvent(new Event('pointerup'));
      await new Promise((r) => setTimeout(r, 5));
      expect(a.top()).toBe(900);
    });

    it('follows the tail again when the message goes away while open', () => {
      const a = setup();
      a.set('react', true);
      a.add(4);
      a.remove(2);
      expect(a.top()).toBe(900);
    });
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
      expect(scrollIntoView).toHaveBeenCalledWith({ block: 'center', behavior: 'auto' });
    } finally {
      Element.prototype.scrollIntoView = origScrollIntoView;
    }
  });

  it('centers deep-linked message via scrollTop without triggering loadOlder (#sharkfin#3705)', async () => {
    const msgs: Msg[] = Array.from({ length: 50 }, (_, idx) => ({
      id: 3647 + idx,
      from: 'alice',
      body: `msg ${3647 + idx}`,
      sentAt: '2026-12-13T18:00:00Z',
    }));
    const onLoadOlder = vi.fn(async () => true);
    const [highlightId, setHighlightId] = createSignal<number | null>(null);
    const [listMsgs, setListMsgs] = createSignal<Msg[]>([]);

    const el = renderInto(() => (
      <MessageArea
        channel="infrastructure"
        messages={listMsgs()}
        highlightMessageId={highlightId()}
        hasMore={true}
        onLoadOlder={onLoadOlder}
      />
    ));
    const scroller = el.querySelector('.sf-messages') as HTMLDivElement;

    let scrollTopVal = 0;
    Object.defineProperty(scroller, 'clientHeight', { configurable: true, value: 640 });
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 4500 });
    Object.defineProperty(scroller, 'scrollTop', {
      configurable: true,
      get: () => scrollTopVal,
      set: (v: number) => {
        scrollTopVal = v;
      },
    });
    scroller.getBoundingClientRect = () => ({
      top: 100,
      bottom: 740,
      height: 640,
      left: 0,
      right: 800,
      width: 800,
      x: 0,
      y: 100,
      toJSON: () => {},
    });

    // Simulate cross-channel deep-link: highlight set, then 50-message window around 3671 arrives.
    setHighlightId(3671);
    flush();
    setListMsgs(msgs);
    flush();
    const rows = Array.from(el.querySelectorAll('.sf-msg')) as HTMLElement[];
    rows.forEach((row, idx) => {
      row.getBoundingClientRect = () => {
        const absTop = idx * 90;
        const top = 100 + absTop - scrollTopVal;
        return {
          top,
          bottom: top + 80,
          height: 80,
          left: 0,
          right: 800,
          width: 800,
          x: 0,
          y: top,
          toJSON: () => {},
        };
      };
    });

    await Promise.resolve();
    // Message 3671 is at index 24 -> absTop = 2160, center = 2200 -> centered scrollTop = 2200 - 320 = 1880.
    expect(scrollTopVal).toBeCloseTo(1880, 1);

    // Programmatic scroll event must be absorbed without triggering loadOlder.
    scroller.dispatchEvent(new Event('scroll'));
    expect(onLoadOlder).not.toHaveBeenCalled();

    // Target stays highlighted.
    const target = el.querySelector('[data-message-id="3671"]') as HTMLElement;
    expect(target.classList.contains('sf-msg--highlighted')).toBe(true);

    // A later incoming tail message while highlight is still active must NOT yank scroll
    // away from wherever the user has scrolled.
    scrollTopVal = 1200;
    scroller.dispatchEvent(new Event('scroll'));
    setListMsgs([
      ...msgs,
      { id: 3697, from: 'bob', body: 'later', sentAt: '2026-12-13T18:05:00Z' },
    ]);
    flush();
    await Promise.resolve();
    expect(scrollTopVal).toBe(1200);

    // Manual user scroll to the top still triggers loadOlder normally.
    scrollTopVal = 20;
    scroller.dispatchEvent(new Event('scroll'));
    expect(onLoadOlder).toHaveBeenCalledOnce();
  });

  it('aligns deep-linked message near top when taller than the viewport', async () => {
    const msgs: Msg[] = [
      { id: 1, from: 'alice', body: 'before', sentAt: '2026-12-13T18:00:00Z' },
      { id: 2, from: 'bob', body: 'very tall target', sentAt: '2026-12-13T18:01:00Z' },
      { id: 3, from: 'alice', body: 'after', sentAt: '2026-12-13T18:02:00Z' },
    ];
    const [highlightId, setHighlightId] = createSignal<number | null>(null);
    const el = renderInto(() => (
      <MessageArea channel="infrastructure" messages={msgs} highlightMessageId={highlightId()} />
    ));
    const scroller = el.querySelector('.sf-messages') as HTMLDivElement;

    let scrollTopVal = 0;
    Object.defineProperty(scroller, 'clientHeight', { configurable: true, value: 500 });
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 2400 });
    Object.defineProperty(scroller, 'scrollTop', {
      configurable: true,
      get: () => scrollTopVal,
      set: (v: number) => {
        scrollTopVal = v;
      },
    });
    scroller.getBoundingClientRect = () => ({
      top: 100,
      bottom: 600,
      height: 500,
      left: 0,
      right: 800,
      width: 800,
      x: 0,
      y: 100,
      toJSON: () => {},
    });
    const rows = Array.from(el.querySelectorAll('.sf-msg')) as HTMLElement[];
    const spans = [
      [0, 400],
      [400, 1400], // 1000px tall message (> 500px viewport)
      [1400, 2400],
    ];
    rows.forEach((row, idx) => {
      const [absTop, absBottom] = spans[idx]!;
      row.getBoundingClientRect = () => {
        const top = 100 + absTop - scrollTopVal;
        return {
          top,
          bottom: 100 + absBottom - scrollTopVal,
          height: absBottom - absTop,
          left: 0,
          right: 800,
          width: 800,
          x: 0,
          y: top,
          toJSON: () => {},
        };
      };
    });

    setHighlightId(2);
    flush();
    await Promise.resolve();
    // Aligned 16px below viewport top: absTop (400) - 16 = 384.
    expect(scrollTopVal).toBeCloseTo(384, 1);
  });

  // Fake layout: fixed-height rows in a scroller whose scrollTop is observable.
  function fakeLayout(scroller: HTMLElement, viewport: number, rowHeight: number, rowCount: () => number) {
    const state = { top: 0 };
    const rect = (top: number, height: number) =>
      ({ top, bottom: top + height, height, left: 0, right: 800, width: 800, x: 0, y: top, toJSON: () => {} }) as DOMRect;
    Object.defineProperty(scroller, 'clientHeight', { configurable: true, value: viewport });
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, get: () => rowCount() * rowHeight });
    Object.defineProperty(scroller, 'scrollTop', {
      configurable: true,
      get: () => state.top,
      set: (v: number) => {
        state.top = Math.min(v, Math.max(0, rowCount() * rowHeight - viewport));
      },
    });
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      if (this === scroller) return rect(0, viewport);
      const idx = Array.from(scroller.querySelectorAll('.sf-msg')).indexOf(this);
      return idx < 0 ? rect(0, 0) : rect(idx * rowHeight - state.top, rowHeight);
    });
    return state;
  }

  const numbered = (from: number, count: number): Msg[] =>
    Array.from({ length: count }, (_, i) => ({
      id: from + i,
      from: 'alice',
      body: `msg ${from + i}`,
      sentAt: '2026-12-13T18:00:00Z',
    }));

  it('keeps following the tail after jumping to a message near the bottom', async () => {
    const [highlightId, setHighlightId] = createSignal<number | null>(null);
    const [msgs, setMsgs] = createSignal<Msg[]>(numbered(1, 20));
    const el = renderInto(() => (
      <MessageArea channel="general" messages={msgs()} highlightMessageId={highlightId()} />
    ));
    const scroller = el.querySelector('.sf-messages') as HTMLDivElement;
    const state = fakeLayout(scroller, 500, 100, () => msgs().length);
    try {
      setHighlightId(20);
      flush();
      await Promise.resolve();
      expect(state.top).toBe(1500);

      setHighlightId(null);
      flush();
      setMsgs([...msgs(), ...numbered(21, 1)]);
      flush();
      await Promise.resolve();
      expect(state.top).toBe(1600);
    } finally {
      vi.restoreAllMocks();
    }
  });

  it('does not let an in-flight loadOlder undo a later deep-link jump', async () => {
    const [highlightId, setHighlightId] = createSignal<number | null>(null);
    const [seq, setSeq] = createSignal(0);
    const [msgs, setMsgs] = createSignal<Msg[]>(numbered(100, 30));
    let finishOlder!: () => void;
    const onLoadOlder = () => new Promise<boolean>((resolve) => (finishOlder = () => resolve(false)));
    const el = renderInto(() => (
      <MessageArea
        channel="general"
        messages={msgs()}
        highlightMessageId={highlightId()}
        highlightSeq={seq()}
        hasMore={true}
        onLoadOlder={onLoadOlder}
      />
    ));
    const scroller = el.querySelector('.sf-messages') as HTMLDivElement;
    const state = fakeLayout(scroller, 500, 100, () => msgs().length);
    try {
      state.top = 10;
      scroller.dispatchEvent(new Event('scroll'));

      // Jump to a replacement window while the older page is still loading.
      setSeq(1);
      flush();
      setHighlightId(20);
      flush();
      setMsgs(numbered(1, 50));
      flush();
      await Promise.resolve();
      expect(state.top).toBe(1700);

      await new Promise((r) => setTimeout(r, 80)); // let the settle frames finish
      finishOlder();
      await new Promise((r) => setTimeout(r, 50));
      expect(state.top).toBe(1700);
    } finally {
      vi.restoreAllMocks();
    }
  });

  // Starts an older-page load that the test resolves by hand.
  function renderWithPendingLoad(initial: Msg[]) {
    const [channel, setChannel] = createSignal('general');
    const [msgs, setMsgs] = createSignal<Msg[]>(initial);
    const [highlightId, setHighlightId] = createSignal<number | null>(null);
    const resolvers: Array<(prepended: boolean) => void> = [];
    const onLoadOlder = vi.fn(() => new Promise<boolean>((resolve) => resolvers.push(resolve)));
    const el = renderInto(() => (
      <MessageArea
        channel={channel()}
        messages={msgs()}
        highlightMessageId={highlightId()}
        hasMore={true}
        onLoadOlder={onLoadOlder}
      />
    ));
    const scroller = el.querySelector('.sf-messages') as HTMLDivElement;
    const state = fakeLayout(scroller, 500, 100, () => msgs().length);
    const scrollTo = (top: number) => {
      state.top = top;
      scroller.dispatchEvent(new Event('scroll'));
    };
    return { el, state, scrollTo, msgs, setMsgs, setChannel, setHighlightId, onLoadOlder, resolvers };
  }

  const settle = () => new Promise((r) => setTimeout(r, 60));

  it('does not move the reader when loadOlder reports that nothing was prepended', async () => {
    const t = renderWithPendingLoad(numbered(100, 30));
    try {
      await settle();
      t.scrollTo(10);
      t.setMsgs([...t.msgs(), ...numbered(130, 2)]);
      flush();
      t.resolvers[0]!(false);
      await settle();
      expect(t.state.top).toBe(10);
    } finally {
      vi.restoreAllMocks();
    }
  });

  it('ignores an older page from the previous channel and lets the new one load', async () => {
    const t = renderWithPendingLoad(numbered(100, 30));
    try {
      await settle();
      t.scrollTo(10);
      t.setChannel('devops');
      flush();
      t.setMsgs(numbered(500, 40));
      flush();
      await settle();
      expect(t.state.top).toBe(3500);

      t.scrollTo(20);
      expect(t.onLoadOlder).toHaveBeenCalledTimes(2);
      t.resolvers[0]!(true);
      await settle();
      expect(t.state.top).toBe(20);
    } finally {
      vi.restoreAllMocks();
    }
  });

  it('keeps a same-channel jump target in place when an older page prepends after it', async () => {
    const t = renderWithPendingLoad(numbered(100, 30));
    try {
      await settle();
      t.scrollTo(10);
      t.setHighlightId(115);
      flush();
      await settle();
      expect(t.state.top).toBe(1300); // row 15 centred

      t.setMsgs([...numbered(50, 50), ...t.msgs()]);
      flush();
      t.resolvers[0]!(true);
      await settle();
      expect(t.state.top).toBe(6300); // same row, 50 rows further down
    } finally {
      vi.restoreAllMocks();
    }
  });

  it('shows the tail when the deep-link target is missing from the loaded window', async () => {
    const t = renderWithPendingLoad([]);
    try {
      t.setHighlightId(9999);
      flush();
      t.setMsgs(numbered(1, 50));
      flush();
      await settle();
      t.scrollTo(0);

      t.setHighlightId(null);
      flush();
      await settle();
      expect(t.state.top).toBe(4500);
    } finally {
      vi.restoreAllMocks();
    }
  });

  it('leaves the reader in place when a missing target did not replace the window', async () => {
    const t = renderWithPendingLoad(numbered(1, 50));
    try {
      await settle();
      t.scrollTo(2000);
      t.setHighlightId(9999);
      flush();
      await settle();
      t.setHighlightId(null);
      flush();
      await settle();
      expect(t.state.top).toBe(2000);
    } finally {
      vi.restoreAllMocks();
    }
  });

  describe('while the reader has scrolled up', () => {
    let resized: () => void;
    const origResizeObserver = globalThis.ResizeObserver;

    beforeEach(() => {
      const callbacks: Array<() => void> = [];
      resized = () => callbacks.forEach((cb) => cb());
      globalThis.ResizeObserver = class {
        constructor(cb: () => void) {
          callbacks.push(cb);
        }
        observe() {}
        unobserve() {}
        disconnect() {}
      } as unknown as typeof ResizeObserver;
    });

    afterEach(() => {
      globalThis.ResizeObserver = origResizeObserver;
      vi.restoreAllMocks();
    });

    /** 50 rows of 100px in a 500px pane, with the middle of message 120 at the top edge. */
    async function scrolledUp() {
      const [msgs, setMsgs] = createSignal<Msg[]>(numbered(101, 50));
      const el = renderInto(() => <MessageArea channel="general" messages={msgs()} />);
      const scroller = el.querySelector('.sf-messages') as HTMLDivElement;
      const state = fakeLayout(scroller, 500, 100, () => msgs().length);
      await settle();
      state.top = 1950;
      scroller.dispatchEvent(new Event('scroll'));
      // Twenty rows above it, as when the rows above get taller.
      const grow = () => setMsgs([...numbered(81, 20), ...msgs()]);
      return { scroller, state, grow };
    }

    it("undoes the browser's own scroll when the list changed size, before the ResizeObserver runs", async () => {
      // WebKit moves the list on a new width and sends a scroll before the ResizeObserver runs.
      const t = await scrolledUp();
      t.grow();
      flush();
      t.state.top = 1900;
      t.scroller.dispatchEvent(new Event('scroll'));
      expect(t.state.top).toBe(3950);
      resized();
      expect(t.state.top).toBe(3950);
    });

    it('lets the reader scroll while the list changes size', async () => {
      const t = await scrolledUp();
      t.scroller.dispatchEvent(new Event('wheel'));
      t.grow();
      flush();
      t.state.top = 1900;
      t.scroller.dispatchEvent(new Event('scroll'));
      expect(t.state.top).toBe(1900);
    });

    it('takes a scroll after the ResizeObserver ran as the reader\'s', async () => {
      const t = await scrolledUp();
      t.grow();
      flush();
      resized();
      expect(t.state.top).toBe(3950);
      t.state.top = 1000;
      t.scroller.dispatchEvent(new Event('scroll'));
      expect(t.state.top).toBe(1000);
    });
  });

  describe('typing in a question card while scrolled up (#sharkfin#1549, #sharkfin#1557)', () => {
    let resized: () => void;
    const origResizeObserver = globalThis.ResizeObserver;

    beforeEach(() => {
      const callbacks: Array<() => void> = [];
      resized = () => callbacks.forEach((cb) => cb());
      globalThis.ResizeObserver = class {
        constructor(cb: () => void) {
          callbacks.push(cb);
        }
        observe() {}
        unobserve() {}
        disconnect() {}
      } as unknown as typeof ResizeObserver;
    });

    afterEach(() => {
      globalThis.ResizeObserver = origResizeObserver;
      vi.restoreAllMocks();
    });

    /**
     * 50 rows of 100px in a 500px pane, scrolled up to 4000 (1000px above the bottom), with a
     * question card holding an "Other" field in the list. `shrink` takes height off the bottom
     * of the list, as when a card or image below the viewport lays out again for a frame.
     */
    async function scrolledUpWithCard() {
      const [msgs, setMsgs] = createSignal<Msg[]>(numbered(101, 50));
      const el = renderInto(() => <MessageArea channel="general" messages={msgs()} />);
      document.body.appendChild(el);
      const scroller = el.querySelector('.sf-messages') as HTMLDivElement;
      const state = { top: 0, shrink: 0 };
      const height = () => msgs().length * 100 - state.shrink;
      const rect = (top: number, h: number) =>
        ({ top, bottom: top + h, height: h, left: 0, right: 800, width: 800, x: 0, y: top, toJSON: () => {} }) as DOMRect;
      Object.defineProperty(scroller, 'clientHeight', { configurable: true, value: 500 });
      Object.defineProperty(scroller, 'scrollHeight', { configurable: true, get: height });
      Object.defineProperty(scroller, 'scrollTop', {
        configurable: true,
        get: () => state.top,
        set: (v: number) => {
          state.top = Math.max(0, Math.min(v, height() - 500));
        },
      });
      vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
        if (this === scroller) return rect(0, 500);
        const idx = Array.from(scroller.querySelectorAll('.sf-msg')).indexOf(this);
        return idx < 0 ? rect(0, 0) : rect(idx * 100 - state.top, 100);
      });
      await settle();
      state.top = 4000;
      scroller.dispatchEvent(new Event('scroll'));

      const card = document.createElement('div');
      card.className = 'sf-question';
      const field = document.createElement('input');
      card.appendChild(field);
      scroller.querySelector('.sf-messages__content')!.appendChild(card);

      /** The list shrinks for a frame (the browser clamps scrollTop and scrolls), then grows back. */
      const shrinkAndRestore = () => {
        state.shrink = 1200;
        state.top = Math.min(state.top, height() - 500);
        scroller.dispatchEvent(new Event('scroll'));
        resized();
        state.shrink = 0;
        resized();
      };
      const newMessage = (id: number) => {
        setMsgs([...msgs(), ...numbered(id, 1)]);
        flush();
        resized();
      };
      /** A new message arrives and the browser scrolls before the ResizeObserver runs. */
      const growThenScrollTo = (top: number) => {
        setMsgs([...msgs(), ...numbered(900, 1)]);
        flush();
        state.top = top;
        scroller.dispatchEvent(new Event('scroll'));
      };
      return { el, scroller, state, card, field, shrinkAndRestore, newMessage, growThenScrollTo };
    }

    it('a keydown in a card field is not the reader scrolling: the list stays where it was', async () => {
      const t = await scrolledUpWithCard();
      try {
        t.field.focus();
        t.field.dispatchEvent(new KeyboardEvent('keydown', { key: 'a', bubbles: true, composed: true }));
        t.shrinkAndRestore();
        expect(t.state.top).toBe(4000);
        expect(document.activeElement).toBe(t.field);
      } finally {
        t.el.remove();
      }
    });

    it('a pointerdown in a card field is not the reader scrolling', async () => {
      const t = await scrolledUpWithCard();
      try {
        t.field.dispatchEvent(new Event('pointerdown', { bubbles: true, composed: true }));
        t.shrinkAndRestore();
        expect(t.state.top).toBe(4000);
      } finally {
        t.el.remove();
      }
    });

    it('a keydown from a field inside a shadow root of a card is not the reader scrolling', async () => {
      const t = await scrolledUpWithCard();
      try {
        const host = document.createElement('void-a2ui-surface');
        const root = host.attachShadow({ mode: 'open' });
        const inner = document.createElement('textarea');
        root.appendChild(inner);
        t.card.appendChild(host);
        inner.dispatchEvent(new KeyboardEvent('keydown', { key: 'End', bubbles: true, composed: true }));
        t.shrinkAndRestore();
        expect(t.state.top).toBe(4000);
      } finally {
        t.el.remove();
      }
    });

    it('never re-pins on a shrink of the list, even right after the reader scrolled', async () => {
      const t = await scrolledUpWithCard();
      try {
        t.scroller.dispatchEvent(new Event('wheel'));
        t.shrinkAndRestore();
        expect(t.state.top).toBe(4000);
      } finally {
        t.el.remove();
      }
    });

    it('new messages do not move the list after typing in a card', async () => {
      const t = await scrolledUpWithCard();
      try {
        t.field.dispatchEvent(new KeyboardEvent('keydown', { key: 'a', bubbles: true, composed: true }));
        t.shrinkAndRestore();
        t.newMessage(500);
        t.newMessage(501);
        expect(t.state.top).toBe(4000);
        expect(t.el.querySelector('.sf-jump-latest')).not.toBeNull();
      } finally {
        t.el.remove();
      }
    });

    it('PageDown on the list still counts as the reader scrolling', async () => {
      const t = await scrolledUpWithCard();
      try {
        t.scroller.dispatchEvent(new KeyboardEvent('keydown', { key: 'PageDown', bubbles: true }));
        // The list grows while the reader pages down; their scroll is kept.
        t.growThenScrollTo(4100);
        expect(t.state.top).toBe(4100);
      } finally {
        t.el.remove();
      }
    });

    it('a letter typed on the list itself is not the reader scrolling', async () => {
      const t = await scrolledUpWithCard();
      try {
        t.scroller.dispatchEvent(new KeyboardEvent('keydown', { key: 'a', bubbles: true }));
        t.growThenScrollTo(4100);
        expect(t.state.top).toBe(4000);
      } finally {
        t.el.remove();
      }
    });

    it('a pointerdown on the scroller itself (its scrollbar) counts as the reader scrolling', async () => {
      const t = await scrolledUpWithCard();
      try {
        t.scroller.dispatchEvent(new Event('pointerdown', { bubbles: true }));
        t.growThenScrollTo(4100);
        expect(t.state.top).toBe(4100);
      } finally {
        t.el.remove();
      }
    });
  });

  describe('while a linked message is highlighted', () => {
    let resized: () => void;
    const origResizeObserver = globalThis.ResizeObserver;

    beforeEach(() => {
      const callbacks: Array<() => void> = [];
      resized = () => callbacks.forEach((cb) => cb());
      globalThis.ResizeObserver = class {
        constructor(cb: () => void) {
          callbacks.push(cb);
        }
        observe() {}
        unobserve() {}
        disconnect() {}
      } as unknown as typeof ResizeObserver;
    });

    afterEach(() => {
      globalThis.ResizeObserver = origResizeObserver;
      vi.restoreAllMocks();
    });

    /** 50 rows of 100px in a 500px pane, with message 25 linked and centred. */
    async function jumped() {
      const [msgs, setMsgs] = createSignal<Msg[]>(numbered(101, 50));
      const [highlightId, setHighlightId] = createSignal<number | null>(null);
      const [sent, setSent] = createSignal(0);
      const el = renderInto(() => (
        <MessageArea
          channel="general"
          messages={msgs()}
          highlightMessageId={highlightId()}
          scrollToBottomTrigger={sent()}
        />
      ));
      const scroller = el.querySelector('.sf-messages') as HTMLDivElement;
      const state = fakeLayout(scroller, 500, 100, () => msgs().length);
      setHighlightId(125);
      flush();
      await settle();
      expect(state.top).toBe(2200);
      const prepend = () => {
        setMsgs([...numbered(81, 20), ...msgs()]);
        flush();
        resized();
      };
      return { el, scroller, state, msgs, setMsgs, setHighlightId, setSent, prepend };
    }

    it('undoes the browser\'s own scroll when the list changed size', async () => {
      const t = await jumped();
      t.setMsgs([...numbered(81, 20), ...t.msgs()]);
      flush();
      t.state.top = 3000;
      t.scroller.dispatchEvent(new Event('scroll'));
      expect(t.state.top).toBe(4200);
    });

    it('lets go when the list scrolls without a change of size', async () => {
      const t = await jumped();
      t.state.top = 1000;
      t.scroller.dispatchEvent(new Event('scroll'));
      t.prepend();
      expect(t.state.top).toBe(3000);
    });

    it.each([
      ['wheel', () => new Event('wheel'), true],
      ['touch', () => new Event('touchstart'), true],
      ['pointer', () => new Event('pointerdown'), true],
      ['key', () => new KeyboardEvent('keydown', { key: 'PageUp' }), true],
      ['modifier key', () => new KeyboardEvent('keydown', { key: 'Alt' }), false],
    ])('%s input', async (_name, event, letsGo) => {
      const t = await jumped();
      t.scroller.dispatchEvent(event());
      // Both at once: a new size, and a scroll that would otherwise count as the browser's.
      t.setMsgs([...t.msgs(), ...numbered(151, 5)]);
      flush();
      t.state.top = 1000;
      t.scroller.dispatchEvent(new Event('scroll'));
      expect(t.state.top).toBe(letsGo ? 1000 : 2200);
    });

    it('goes to the bottom at once when the reader sends a message', async () => {
      const t = await jumped();
      t.setSent(1);
      flush();
      expect(t.state.top).toBe(4500);
      t.prepend();
      expect(t.state.top).toBe(6500);
    });

    it('goes to the bottom at once on "Jump to latest"', async () => {
      const t = await jumped();
      t.el.querySelector('.sf-jump-latest void-button')!.dispatchEvent(new CustomEvent('void-click'));
      expect(t.state.top).toBe(4500);
    });

    it('still finds the message after the highlight, when its row was replaced', async () => {
      const t = await jumped();
      t.setHighlightId(null);
      flush();
      const all = t.msgs();
      const before = t.el.querySelector('[data-message-id="125"]');
      t.setMsgs(all.filter((m) => m.id !== 125));
      flush();
      t.setMsgs(all);
      flush();
      expect(t.el.querySelector('[data-message-id="125"]')).not.toBe(before);
      t.prepend();
      expect(t.state.top).toBe(4200);
    });

    it('makes the jump once the pane has a size, even after the highlight', async () => {
      const [highlightId, setHighlightId] = createSignal<number | null>(null);
      const el = renderInto(() => (
        <MessageArea channel="general" messages={numbered(101, 50)} highlightMessageId={highlightId()} />
      ));
      setHighlightId(125);
      flush();
      await settle();
      setHighlightId(null);
      flush();
      await settle();
      const state = fakeLayout(el.querySelector('.sf-messages') as HTMLDivElement, 500, 100, () => 50);
      resized();
      expect(state.top).toBe(2200);
    });
  });

  describe('a list detached from the tail', () => {
    afterEach(() => vi.restoreAllMocks());

    function detached(initial: Msg[]) {
      const [msgs, setMsgs] = createSignal<Msg[]>(initial);
      const [isDetached, setDetached] = createSignal(true);
      const [loading, setLoading] = createSignal(false);
      const resolvers: Array<(added: boolean) => void> = [];
      const onLoadNewer = vi.fn(() => new Promise<boolean>((resolve) => resolvers.push(resolve)));
      const onLoadOlder = vi.fn(() => new Promise<boolean>((resolve) => resolvers.push(resolve)));
      const onJumpToLatest = vi.fn();
      /** Height, in rows, that comes after the list is rendered (images, cards). */
      const late = { rows: 0 };
      const el = renderInto(() => (
        <MessageArea
          channel="general"
          messages={msgs()}
          currentUsername="alice"
          detachedFromTail={isDetached()}
          loadingNewer={loading()}
          onLoadNewer={onLoadNewer}
          hasMore={true}
          onLoadOlder={onLoadOlder}
          onJumpToLatest={onJumpToLatest}
        />
      ));
      const scroller = el.querySelector('.sf-messages') as HTMLDivElement;
      const state = fakeLayout(scroller, 500, 100, () => msgs().length + late.rows);
      const scrollTo = (top: number) => {
        scroller.dispatchEvent(new Event('wheel'));
        state.top = top;
        scroller.dispatchEvent(new Event('scroll'));
      };
      const jumpButton = () => el.querySelector('.sf-jump-latest void-button');
      return { el, scroller, state, late, scrollTo, setMsgs, setDetached, setLoading, resolvers, onLoadNewer, onLoadOlder, onJumpToLatest, jumpButton };
    }

    it('loads newer messages near its end without following it', async () => {
      const t = detached(numbered(1, 30));
      await settle();
      t.scrollTo(2300);
      expect(t.onLoadNewer).not.toHaveBeenCalled();
      t.scrollTo(2500);
      t.scrollTo(2490);
      expect(t.onLoadNewer).toHaveBeenCalledOnce();
      expect(t.jumpButton()).toBeTruthy();

      // Your own message among the loaded ones is no new message to go to.
      t.setMsgs(numbered(1, 60));
      flush();
      t.resolvers[0]!(true);
      await settle();
      expect(t.state.top).toBe(2490);
      expect(t.jumpButton()!.textContent).toContain('Jump to latest');
    });

    it('keeps the row in place when messages go at the top', async () => {
      const t = detached(numbered(1, 200));
      await settle();
      t.scrollTo(19_430);
      t.setMsgs(numbered(51, 200));
      flush();
      t.resolvers[0]!(true);
      await settle();
      expect(t.state.top).toBe(14_430);
    });

    it('keeps the row in place when messages go at the end', async () => {
      const t = detached(numbered(101, 200));
      await settle();
      t.scrollTo(30);
      expect(t.onLoadOlder).toHaveBeenCalledOnce();
      t.setMsgs(numbered(51, 200));
      flush();
      t.resolvers[0]!(true);
      await settle();
      expect(t.state.top).toBe(5030);
      expect(t.jumpButton()!.textContent).toContain('Jump to latest');
    });

    it('follows the tail once it is reached', async () => {
      const t = detached(numbered(1, 30));
      await settle();
      t.scrollTo(2500);
      t.setDetached(false);
      flush();
      t.resolvers[0]!(false);
      await settle();
      expect(t.jumpButton()).toBeNull();
      t.setMsgs(numbered(1, 31).map((m) => ({ ...m, from: 'bob' })));
      flush();
      await settle();
      expect(t.state.top).toBe(2600);
    });

    it('shows that it loads, or a button to load', async () => {
      const t = detached(numbered(1, 30));
      const bottom = () => t.el.querySelector('.sf-messages__bottom');
      expect(bottom()!.textContent).toContain('Load newer messages');
      bottom()!.querySelector('void-button')!.dispatchEvent(new CustomEvent('void-click'));
      expect(t.onLoadNewer).toHaveBeenCalledOnce();
      t.setLoading(true);
      flush();
      expect(bottom()!.querySelector('void-spinner')).toBeTruthy();
      expect(bottom()!.textContent).toContain('Loading newer messages');
      t.setLoading(false);
      t.setDetached(false);
      flush();
      expect(bottom()).toBeNull();
    });

    it('loads no page on "Jump to latest", not even when the new list is near its top for a moment', async () => {
      const t = detached(numbered(1, 100));
      await settle();
      t.scrollTo(3000);
      t.jumpButton()!.dispatchEvent(new CustomEvent('void-click'));
      expect(t.onJumpToLatest).toHaveBeenCalledOnce();
      t.scroller.dispatchEvent(new Event('scroll'));
      t.setMsgs(numbered(301, 50));
      t.setDetached(false);
      flush();
      t.late.rows = 2;
      t.state.top = 0;
      t.scroller.dispatchEvent(new Event('scroll'));
      await settle();
      expect(t.state.top).toBe(4700);
      expect(t.onLoadOlder).not.toHaveBeenCalled();
      expect(t.onLoadNewer).not.toHaveBeenCalled();
      expect(t.jumpButton()).toBeNull();
    });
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
      flush();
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
    flush();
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
    flush();
    setMsgs([
      ...msgs(),
      { id: 3, from: 'kazw', body: 'my message', sentAt: '2026-12-12T00:02:00Z' },
    ]);
    flush();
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

  it('preserves reading anchor position when container narrows while scrolled up', async () => {
    const msgs: Msg[] = [
      { id: 1, from: 'alice', body: 'first long command block', sentAt: '2026-12-12T00:00:00Z' },
      { id: 2, from: 'bob', body: 'target command to copy', sentAt: '2026-12-12T00:01:00Z' },
      { id: 3, from: 'alice', body: 'later message', sentAt: '2026-12-12T00:02:00Z' },
    ];

    const roCallbacks: Array<() => void> = [];
    const origResizeObserver = globalThis.ResizeObserver;
    globalThis.ResizeObserver = class MockResizeObserver {
      constructor(cb: () => void) {
        roCallbacks.push(cb);
      }
      observe() {}
      disconnect() {}
      unobserve() {}
    } as unknown as typeof ResizeObserver;

    try {
      const el = renderInto(() => <MessageArea channel="sharkfin" messages={msgs} />);
      const list = el.querySelector('.sf-messages') as HTMLDivElement;
      const rows = Array.from(el.querySelectorAll('.sf-msg')) as HTMLElement[];
      expect(rows).toHaveLength(3);

      let clientHeightVal = 400;
      let scrollHeightVal = 1200;
      let scrollTopVal = 360;
      let narrow = false;

      Object.defineProperty(list, 'clientHeight', { configurable: true, get: () => clientHeightVal });
      Object.defineProperty(list, 'scrollHeight', { configurable: true, get: () => scrollHeightVal });
      Object.defineProperty(list, 'scrollTop', {
        configurable: true,
        get: () => scrollTopVal,
        set: (v: number) => {
          scrollTopVal = v;
        },
      });
      list.getBoundingClientRect = () => ({ top: 0, bottom: clientHeightVal, height: clientHeightVal, left: 0, right: 600, width: 600, x: 0, y: 0, toJSON: () => {} });

      // Before resize: row[0] at [0..340], row[1] at [340..440], row[2] at [440..1200].
      // With scrollTop=360: row[1] starts 20px above viewport top (topFraction = 0.2).
      // After half-width resize (narrow=true): rows double in height ->
      // row[0] ends at 680, row[1] spans [680..880] (height 200).
      rows.forEach((row, idx) => {
        row.getBoundingClientRect = () => {
          const spans = narrow
            ? [
                [0, 680],
                [680, 880],
                [880, 2400],
              ]
            : [
                [0, 340],
                [340, 440],
                [440, 1200],
              ];
          const [absTop, absBottom] = spans[idx]!;
          const top = absTop - scrollTopVal;
          const bottom = absBottom - scrollTopVal;
          return { top, bottom, height: absBottom - absTop, left: 0, right: 600, width: 600, x: 0, y: top, toJSON: () => {} };
        };
      });

      // User scrolls up to 360 -> captures row[1] with topFraction = 0.2.
      list.dispatchEvent(new Event('scroll'));

      // Simulate half-width reflow: scrollHeight doubles, scrollTop initially remains 360.
      narrow = true;
      scrollHeightVal = 2400;
      roCallbacks.forEach((cb) => cb());

      // row[1] top is now 680, height is 200 -> 20% inside row[1] is 680 + 40 = 720.
      expect(scrollTopVal).toBeCloseTo(720, 1);

      // Browser dispatches async scroll event after scrollTop adjustment; must not drift anchor.
      list.dispatchEvent(new Event('scroll'));
      roCallbacks.forEach((cb) => cb());
      expect(scrollTopVal).toBeCloseTo(720, 1);
    } finally {
      globalThis.ResizeObserver = origResizeObserver;
    }
  });

  it('stays pinned to bottom on rapid width resize across sidebar breakpoint even if scrollTop clamps briefly', async () => {
    const msgs: Msg[] = [
      { id: 1, from: 'alice', body: 'msg 1', sentAt: '2026-12-12T00:00:00Z' },
      { id: 2, from: 'alice', body: 'msg 2', sentAt: '2026-12-12T00:01:00Z' },
    ];
    const el = renderInto(() => <MessageArea channel="sharkfin" messages={msgs} />);
    const list = el.querySelector('.sf-messages') as HTMLDivElement;

    let clientWidthVal = 560;
    let clientHeightVal = 400;
    let scrollHeightVal = 1200;
    let scrollTopVal = 800;

    Object.defineProperty(list, 'clientWidth', { configurable: true, get: () => clientWidthVal });
    Object.defineProperty(list, 'clientHeight', { configurable: true, get: () => clientHeightVal });
    Object.defineProperty(list, 'scrollHeight', { configurable: true, get: () => scrollHeightVal });
    Object.defineProperty(list, 'scrollTop', {
      configurable: true,
      get: () => scrollTopVal,
      set: (v: number) => {
        scrollTopVal = v;
      },
    });

    // Establish bottom-pinned metrics at 560px width (800 + 400 = 1200).
    list.dispatchEvent(new Event('scroll'));

    // Rapid resize crosses 640px breakpoint: sidebar hides (scroller widens to 640px),
    // clamping scrollTop below lastScrollTop (800 -> 700), then narrows with wrapped lines (scrollHeight=1600).
    clientWidthVal = 640;
    scrollHeightVal = 1600;
    scrollTopVal = 700;
    list.dispatchEvent(new Event('scroll'));

    expect(scrollTopVal).toBe(1600);
    expect(el.querySelector('.sf-jump-latest')).toBeFalsy();
  });

  it('keeps a message\'s elements when a reaction or a fresh link replaces its object', () => {
    const file = {
      id: 'a1', filename: 'a.mp4', contentType: 'video/mp4', sizeBytes: 1, inline: true,
      url: 'http://h/media/a1', urlExpiresAt: new Date(Date.now() + 600_000).toISOString(),
    };
    const msg: Msg = { id: 1, from: 'alice', body: '', sentAt: '2026-03-15T09:00:00Z', attachments: [file] };
    const [msgs, setMsgs] = createSignal<Msg[]>([msg]);
    const el = renderInto(() => <MessageArea messages={msgs()} />);
    const video = el.querySelector('video');
    expect(video).toBeTruthy();
    expect(el.querySelector('.sf-msg__text')).toBeNull();
    expect(el.querySelector('[aria-label="Copy message text"]')).toBeNull();

    setMsgs([
      { ...msg, id: 0, body: 'older', attachments: undefined },
      { ...msg, attachments: [{ ...file }], reactions: [{ emoji: '👍', count: 1, users: ['bob'] }] },
    ]);
    flush();
    expect(el.querySelector('video')).toBe(video);
    expect(el.querySelector('void-reaction')).toBeTruthy();
  });
});
