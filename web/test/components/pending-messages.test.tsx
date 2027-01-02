// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';
import { OfflineStart, PendingMessages } from '../../src/components/pending-messages';
import { getOutbox, resetOutbox, type OutboxItem } from '../../src/stores/outbox';
import { fakeOutboxHost } from '../helpers';

let dispose: (() => void) | undefined;
function mount(ui: () => any) {
  const el = document.createElement('div');
  dispose = render(ui, el);
  flush();
  return el;
}
const item = (id: string, over: Partial<OutboxItem> = {}): OutboxItem => ({
  id, channel: 'general', body: `body ${id}`, createdAt: '2026-01-01T00:00:00Z', status: 'queued', ...over,
});
const buttons = (row: Element) => [...row.querySelectorAll('void-button')].map((b) => b.textContent!.trim());
const click = (row: Element, name: string) =>
  [...row.querySelectorAll('void-button')].find((b) => b.textContent!.trim() === name)!.dispatchEvent(new CustomEvent('void-click'));

beforeEach(() => {
  resetOutbox();
});
afterEach(() => {
  delete window.__WORKFORT_OUTBOX__;
  dispose?.();
  dispose = undefined;
  resetOutbox();
  vi.useRealTimers();
});

describe('PendingMessages', () => {
  it('shows each state with what can be done about it', () => {
    const [items, setItems] = createSignal([item('a'), item('b', { status: 'sending' }), item('c', { status: 'failed', error: 'channel is archived' })]);
    const onCancel = vi.fn();
    const onRetry = vi.fn();
    const el = mount(() => <PendingMessages items={items()} onCancel={onCancel} onRetry={onRetry} renderMessage={(i) => <p>{i.body}</p>} />);
    const rows = () => [...el.querySelectorAll('.sf-pending')];
    expect(rows().map((r) => r.querySelector('void-badge')!.textContent)).toEqual([
      'Not sent yet. Keep this page open.', 'Sending…', 'Failed to send: channel is archived',
    ]);
    expect(rows().map(buttons)).toEqual([['Cancel'], [], ['Retry', 'Cancel']]);
    click(rows()[0]!, 'Cancel');
    click(rows()[2]!, 'Retry');
    expect(onCancel).toHaveBeenCalledExactlyOnceWith('a');
    expect(onRetry).toHaveBeenCalledExactlyOnceWith('c');

    // The same row changes state in place.
    const first = rows()[0];
    setItems([item('a', { status: 'sending' })]);
    flush();
    expect(rows()).toEqual([first]);
    expect(first!.querySelector('void-badge')!.textContent).toBe('Sending…');
  });
});

describe('TestWebOutboxOfflineNotice', () => {
  const notice = () =>
    mount(() => <PendingMessages items={[item('a')]} onCancel={() => {}} onRetry={() => {}} renderMessage={(i) => <p>{i.body}</p>} />).querySelector('void-badge')!.textContent;

  it('asks to keep the page open in a browser', () => {
    expect(notice()).toBe('Not sent yet. Keep this page open.');
  });

  it('never does in the WorkFort apps, which keep the message', () => {
    window.__WORKFORT_OUTBOX__ = fakeOutboxHost().bridge;
    expect(notice()).toBe("Not sent yet. Goes out when you're back online.");
  });
});

describe('OfflineStart', () => {
  it('lists what is waiting and keeps trying to connect until it is gone', async () => {
    const outbox = getOutbox();
    outbox.setUser('alice');
    await outbox.send('general', 'still here');
    vi.useFakeTimers();
    const retry = vi.fn(async () => {});
    const el = mount(() => <OfflineStart retry={retry} />);
    expect(el.textContent).toContain('Reconnecting');
    expect(el.querySelector('.sf-pending')!.textContent).toContain('still here');
    click(el.querySelector('.sf-pending')!, 'Cancel');
    flush();
    expect(el.querySelector('.sf-pending')).toBeNull();
    await vi.advanceTimersByTimeAsync(6500);
    expect(retry).toHaveBeenCalledTimes(2);
    dispose!();
    dispose = undefined;
    await vi.advanceTimersByTimeAsync(6500);
    expect(retry).toHaveBeenCalledTimes(2);
  });
});
