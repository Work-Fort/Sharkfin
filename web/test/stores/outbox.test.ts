// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { flush } from 'solid-js';
import { SharkfinError } from '@workfort/sharkfin-client';
import { createOutbox, type Outbox } from '../../src/stores/outbox';
import { flushPromises } from '../helpers';

const boxes: Outbox[] = [];

/** An outbox as a page load makes it; `deliver` answers with message IDs 1, 2, ... */
function open(user = 'alice', base = 'http://chat/') {
  let next = 0;
  const deliver = vi.fn(async (_channel: string, _body: string, _key: string): Promise<number | undefined> => ++next);
  const box = createOutbox({ base: () => base });
  box.setDeliver(deliver);
  if (user) box.setUser(user);
  boxes.push(box);
  return { box, deliver };
}
const view = (box: Outbox) => (flush(), box.items().map((i) => [i.channel, i.body, i.status]));
/** What a reload would show. */
const stored = () => {
  const { box } = open();
  flush();
  return box.items();
};
const online = async (box: Outbox) => {
  box.setConnected(true);
  await box.flush();
  await flushPromises();
};
const lost = () => new Error('client: disconnected');

beforeEach(() => localStorage.clear());
afterEach(() => {
  while (boxes.length) boxes.pop()!.dispose();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('outbox', () => {
  it('queues while disconnected and keeps the messages across a reload', async () => {
    const { box, deliver } = open();
    await box.send('general', 'one');
    await box.send('general', 'two');
    expect(deliver).not.toHaveBeenCalled();
    expect(view(box)).toEqual([['general', 'one', 'queued'], ['general', 'two', 'queued']]);
    expect(view(open().box)).toEqual(view(box));
  });

  it('keeps users and servers apart, and shows the last user until one is known', async () => {
    await open().box.send('general', 'mine');
    expect(view(open('bob').box)).toEqual([]);
    expect(view(open('alice', 'http://chat/forts/b/').box)).toEqual([]);
    const unknown = open('');
    expect(view(unknown.box)).toEqual([['general', 'mine', 'queued']]);
    await online(unknown.box);
    expect(unknown.deliver).not.toHaveBeenCalled();
  });

  it('sends each channel in order, one at a time, with the same key on every try', async () => {
    const { box, deliver } = open();
    for (const body of ['one', 'two', 'three']) await box.send('general', body);
    await box.send('ops', 'other');
    const ids = box.items().map((i) => i.id);
    let release!: (id: number) => void;
    deliver.mockImplementationOnce(() => new Promise((r) => (release = r)));
    box.setConnected(true);
    const done = box.flush();
    void box.flush();
    await flushPromises();
    expect(deliver.mock.calls.map((c) => c[1])).toEqual(['one', 'other']);
    expect(view(box).find((r) => r[0] === 'general')).toEqual(['general', 'one', 'sending']);
    release(9);
    await done;
    expect(deliver.mock.calls.map((c) => c[1])).toEqual(['one', 'other', 'two', 'three']);
    expect(deliver.mock.calls.map((c) => c[2])).toEqual([ids[0], ids[3], ids[1], ids[2]]);
    expect(stored()).toEqual([]);
  });

  it('keeps a delivered row with its message ID for a moment, so it can swap with the real one', async () => {
    vi.useFakeTimers();
    const { box } = open();
    await box.send('general', 'one');
    box.setConnected(true);
    await box.flush();
    flush();
    expect(box.items()).toMatchObject([{ body: 'one', sentId: 1 }]);
    vi.advanceTimersByTime(3000);
    expect(view(box)).toEqual([]);
  });

  it('stays queued after a lost connection and goes out on the next one', async () => {
    const { box, deliver } = open();
    await box.send('general', 'one');
    await box.send('general', 'two');
    deliver.mockImplementationOnce(async () => {
      box.setConnected(false);
      throw lost();
    });
    await online(box);
    expect(deliver).toHaveBeenCalledTimes(1);
    expect(view(box).map((r) => r[2])).toEqual(['queued', 'queued']);
    expect(box.hasUnconfirmed()).toBe(true);
    await online(box);
    expect(deliver.mock.calls.map((c) => c[1])).toEqual(['one', 'one', 'two']);
    expect(deliver.mock.calls[1]![2]).toBe(deliver.mock.calls[0]![2]);
  });

  it('tries again by itself when a send times out on a live connection', async () => {
    vi.useFakeTimers();
    const { box, deliver } = open();
    await box.send('general', 'one');
    deliver.mockRejectedValueOnce(new Error('client: timeout'));
    box.setConnected(true);
    await box.flush();
    expect(deliver).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(5000);
    expect(deliver).toHaveBeenCalledTimes(2);
  });

  it('marks a refused message failed, sends the rest, and only tries it again on Retry', async () => {
    const { box, deliver } = open();
    await box.send('general', 'one');
    await box.send('general', 'two');
    deliver.mockRejectedValueOnce(new SharkfinError('channel is archived'));
    await online(box);
    expect(deliver.mock.calls.map((c) => c[1])).toEqual(['one', 'two']);
    expect(box.items().find((i) => i.body === 'one')).toMatchObject({ status: 'failed', error: 'channel is archived' });
    await online(box);
    expect(deliver).toHaveBeenCalledTimes(2);
    expect(stored()).toMatchObject([{ body: 'one', status: 'failed', error: 'channel is archived' }]);
    box.retry(box.items().find((i) => i.body === 'one')!.id);
    await flushPromises();
    expect(deliver.mock.calls.map((c) => c[1])).toEqual(['one', 'two', 'one']);
    expect(stored()).toEqual([]);
  });

  it('Cancel removes a queued message for good', async () => {
    const { box, deliver } = open();
    await box.send('general', 'one');
    await box.send('general', 'two');
    flush();
    box.cancel(box.items()[0]!.id);
    expect(view(box)).toEqual([['general', 'two', 'queued']]);
    expect(view(open().box)).toEqual([['general', 'two', 'queued']]);
    await online(box);
    expect(deliver.mock.calls.map((c) => c[1])).toEqual(['two']);
  });

  it('sends directly while connected, and queues only if the connection was lost', async () => {
    const { box, deliver } = open();
    await online(box);
    await box.send('general', 'one');
    expect(view(box)).toEqual([]);
    deliver.mockImplementationOnce(async () => {
      box.setConnected(false);
      throw lost();
    });
    await box.send('general', 'two');
    expect(view(box)).toEqual([['general', 'two', 'queued']]);
    await online(box);
    expect(deliver.mock.calls[2]).toEqual(deliver.mock.calls[1]);
    deliver.mockRejectedValueOnce(new SharkfinError('permission denied'));
    await expect(box.send('general', 'three')).rejects.toThrow('permission denied');
    expect(stored()).toEqual([]);
  });

  it('sends directly while connected even before the user is known', async () => {
    await open().box.send('general', 'of the last user');
    const { box, deliver } = open('');
    box.setConnected(true);
    await box.send('general', 'one');
    expect(deliver.mock.calls.map((c) => c[1])).toEqual(['one']);
  });

  it('puts a new message behind the ones still waiting in its channel', async () => {
    const { box, deliver } = open();
    await box.send('general', 'one');
    let release!: (id: number) => void;
    deliver.mockImplementationOnce(() => new Promise((r) => (release = r)));
    box.setConnected(true);
    void box.flush();
    await flushPromises();
    await box.send('general', 'two');
    expect(deliver).toHaveBeenCalledTimes(1);
    release(5);
    await flushPromises();
    expect(deliver.mock.calls.map((c) => c[1])).toEqual(['one', 'two']);
  });

  it('waits while the browser says it is offline', async () => {
    const { box, deliver } = open();
    box.setConnected(true);
    const onLine = vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false);
    vi.stubGlobal('location', { ...window.location, protocol: 'https:', hostname: 'chat.example' });
    await box.send('general', 'one');
    expect(deliver).not.toHaveBeenCalled();
    onLine.mockReturnValue(true);
    window.dispatchEvent(new Event('online'));
    await flushPromises();
    expect(deliver).toHaveBeenCalledTimes(1);
    vi.unstubAllGlobals();
  });

  it("does not send one user's messages over another user's session", async () => {
    const { box, deliver } = open();
    await box.send('general', 'one');
    box.setWhoami(async () => 'bob');
    await online(box);
    expect(deliver).not.toHaveBeenCalled();
  });

  it('adds to what another tab queued, and follows its changes', async () => {
    const a = open().box;
    const b = open().box;
    await a.send('general', 'from a');
    await b.send('general', 'from b');
    expect(view(b).map((r) => r[1])).toEqual(['from a', 'from b']);
    window.dispatchEvent(new StorageEvent('storage', { key: null }));
    expect(view(a)).toEqual(view(b));
  });

  it('works without storage and ignores broken data', async () => {
    localStorage.setItem('sharkfin:outbox:http://chat/:alice', '[{"id":1},null,{"id":"x","channel":"c","body":"ok","createdAt":"2026-01-01T00:00:00Z","status":"queued"}]');
    expect(view(open().box)).toEqual([['c', 'ok', 'queued']]);
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('quota');
    });
    const { box } = open('bob');
    await box.send('general', 'one');
    await box.send('general', 'two');
    expect(view(box).map((r) => r[1])).toEqual(['one', 'two']);
  });
});
