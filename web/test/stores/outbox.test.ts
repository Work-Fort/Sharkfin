// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { flush } from 'solid-js';
import { SharkfinError } from '@workfort/sharkfin-client';
import { OutboxFullError, createOutbox, type Outbox } from '../../src/stores/outbox';
import { fakeOutboxHost, flushPromises } from '../helpers';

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
const online = async (box: Outbox) => {
  box.setConnected(true);
  await box.flush();
  await flushPromises();
};
const lost = () => new Error('client: disconnected');

afterEach(() => {
  delete window.__WORKFORT_OUTBOX__;
  while (boxes.length) boxes.pop()!.dispose();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('outbox', () => {
  it('queues while disconnected, and keeps nothing for another page', async () => {
    const { box, deliver } = open();
    await box.send('general', 'one');
    await box.send('general', 'two');
    expect(deliver).not.toHaveBeenCalled();
    expect(view(box)).toEqual([['general', 'one', 'queued'], ['general', 'two', 'queued']]);
    const next = open().box;
    await flushPromises();
    expect(view(next)).toEqual([]);
  });

  it('keeps users and servers apart, and shows the last user until one is known', async () => {
    let base = 'http://chat/';
    const box = createOutbox({ base: () => base });
    boxes.push(box);
    const deliver = vi.fn(async () => 1);
    box.setDeliver(deliver);
    box.setUser('alice');
    await box.send('general', 'mine');
    box.setUser('');
    await flushPromises();
    expect(view(box)).toEqual([['general', 'mine', 'queued']]);
    await online(box);
    expect(deliver).not.toHaveBeenCalled();
    box.setUser('bob');
    expect(view(box)).toEqual([]);
    await flushPromises();
    expect(view(box)).toEqual([]);
    expect(deliver).not.toHaveBeenCalled();
    box.setConnected(false);
    box.setUser('alice');
    await flushPromises();
    expect(view(box)).toEqual([['general', 'mine', 'queued']]);
    base = 'http://chat/forts/b/';
    await box.flush();
    expect(view(box)).toEqual([]);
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
    expect(box.hasUnconfirmed()).toBe(false);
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
    box.retry(box.items().find((i) => i.body === 'one')!.id);
    await flushPromises();
    expect(deliver.mock.calls.map((c) => c[1])).toEqual(['one', 'two', 'one']);
    expect(box.items().filter((i) => i.sentId === undefined)).toEqual([]);
  });

  it('Cancel removes a queued message for good', async () => {
    const { box, deliver } = open();
    await box.send('general', 'one');
    await box.send('general', 'two');
    flush();
    box.cancel(box.items()[0]!.id);
    expect(view(box)).toEqual([['general', 'two', 'queued']]);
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
    await flushPromises();
    expect(view(box).filter((r) => r[1] === 'three')).toEqual([]);
  });

  it('sends directly while connected even before the user is known', async () => {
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

  it('refuses one message too many and drops none of the others', async () => {
    const { box } = open();
    for (let i = 0; i < 500; i++) await box.send('general', `m${i}`);
    await expect(box.send('general', 'one too many')).rejects.toThrow("Too many messages are waiting. Send this one when you're back online.");
    expect(view(box)).toHaveLength(500);
    box.cancel(box.items()[7]!.id);
    await box.send('general', 'now it fits');
    expect(view(box)).toHaveLength(500);
    expect(view(box).at(-1)![1]).toBe('now it fits');
  }, 20_000);

  it('refuses a message that is too large, and more than 4 MiB together', async () => {
    const { box } = open();
    await expect(box.send('general', 'é'.repeat(33 * 1024))).rejects.toBeInstanceOf(OutboxFullError);
    const big = 'x'.repeat(65_000);
    for (let i = 0; i < 64; i++) await box.send('general', big);
    await expect(box.send('general', big)).rejects.toBeInstanceOf(OutboxFullError);
    expect(view(box)).toHaveLength(64);
  });
});

describe('the outbox of the WorkFort apps', () => {
  let host: ReturnType<typeof fakeOutboxHost>;
  beforeEach(() => {
    host = fakeOutboxHost();
    window.__WORKFORT_OUTBOX__ = host.bridge;
  });
  const bodies = () => host.rows().map((r) => (r.payload as { body: string }).body);

  it('has a message before it is shown as queued, with its text and author and nothing else', async () => {
    const { box } = open();
    await flushPromises();
    const sent = box.send('general', 'one', { stickerId: 's-1' });
    expect(view(box)).toEqual([]);
    await sent;
    expect(view(box)).toEqual([['general', 'one', 'queued']]);
    expect(host.rows()).toMatchObject([{ id: box.items()[0]!.id, payload: { user: 'alice', channel: 'general', body: 'one', stickerId: 's-1' } }]);
    expect(Object.keys(host.rows()[0]!.payload as object).sort()).toEqual(['body', 'channel', 'stickerId', 'user']);
  });

  it('sends what an earlier page left, once, with the same key, and then removes it', async () => {
    const before = open().box;
    await before.send('general', 'one');
    await before.send('general', 'two');
    const ids = host.rows().map((r) => r.id);
    before.dispose();
    const { box, deliver } = open('');
    await flushPromises();
    expect(view(box), 'before we know who is signed in').toHaveLength(2);
    expect(box.hasUnconfirmed(), 'the earlier page may have sent them').toBe(true);
    await online(box);
    expect(deliver).not.toHaveBeenCalled();
    const removedBefore: number[] = [];
    deliver.mockImplementation(async () => (removedBefore.push(host.rows().length), removedBefore.length));
    box.setUser('alice');
    await flushPromises();
    await flushPromises();
    expect(deliver.mock.calls.map((c) => [c[1], c[2]])).toEqual([['one', ids[0]], ['two', ids[1]]]);
    expect(removedBefore, 'removed only after the answer').toEqual([2, 1]);
    expect(host.rows()).toEqual([]);
  });

  it('keeps a message whose confirmation was lost', async () => {
    const { box, deliver } = open();
    await online(box);
    deliver.mockImplementationOnce(async () => {
      box.setConnected(false);
      throw lost();
    });
    await box.send('general', 'one');
    expect(host.rows()[0]!.id).toBe(deliver.mock.calls[0]![2]);
    await online(box);
    expect(deliver.mock.calls[1]).toEqual(deliver.mock.calls[0]);
    expect(host.rows()).toEqual([]);
  });

  it.each(['full', 'too_large'])('refuses a message when the app says %s', async (code) => {
    const { box } = open();
    await box.send('general', 'one');
    host.refuse(code);
    await expect(box.send('general', 'two')).rejects.toBeInstanceOf(OutboxFullError);
    expect(view(box)).toEqual([['general', 'one', 'queued']]);
    expect(bodies()).toEqual(['one']);
  });

  it.each(['conflict', 'signed_out'])('does not promise to send when the app says %s', async (code) => {
    const { box } = open();
    await flushPromises();
    host.refuse(code);
    await expect(box.send('general', 'one')).rejects.toMatchObject({ code });
    expect(view(box)).toEqual([]);
  });

  it('opens again after a wipe, and neither shows, sends nor restores what was wiped', async () => {
    const { box, deliver } = open();
    await box.send('general', 'one');
    await box.send('general', 'two');
    let answer!: (id: number) => void;
    deliver.mockImplementationOnce(() => new Promise((r) => (answer = r)));
    box.setConnected(true);
    void box.flush();
    await flushPromises();
    expect(deliver).toHaveBeenCalledTimes(1);
    host.wipe();
    expect(view(box)).toEqual([]);
    answer(1);
    await flushPromises();
    expect(deliver, 'the second was not sent').toHaveBeenCalledTimes(1);
    expect(view(box)).toEqual([]);
    expect(host.calls.filter((c) => c.startsWith('open')).length).toBe(2);
    box.setConnected(false);
    await box.send('general', 'three');
    await online(box);
    expect(deliver.mock.calls.map((c) => c[1])).toEqual(['one', 'three']);
  });

  it('never sends a message as another user', async () => {
    const alice = open().box;
    await alice.send('general', 'from alice');
    alice.dispose();
    const { box, deliver } = open('bob');
    await online(box);
    expect(view(box)).toEqual([]);
    expect(deliver).not.toHaveBeenCalled();
    expect(bodies()).toEqual(['from alice']);
  });

  it('passes the signal on when it asks who is signed in', async () => {
    const { box, deliver } = open();
    await box.send('general', 'one');
    let asked: AbortSignal | undefined;
    box.setWhoami((signal) => ((asked = signal), new Promise(() => {})));
    box.setConnected(true);
    void box.flush();
    await flushPromises();
    expect(asked!.aborted).toBe(false);
    host.wipe();
    expect(asked!.aborted).toBe(true);
    expect(deliver).not.toHaveBeenCalled();
  });

  it('shows what another window queued, and cancels it there too', async () => {
    const a = open().box;
    const b = open().box;
    await a.send('general', 'from a');
    await b.flush();
    expect(view(b)).toEqual([['general', 'from a', 'queued']]);
    b.cancel(b.items()[0]!.id);
    await flushPromises();
    expect(view(b)).toEqual([]);
    expect(host.rows()).toEqual([]);
  });

  it('does not bring back a cancelled message while the list is being read', async () => {
    const { box, deliver } = open();
    await box.send('general', 'one');
    await box.send('general', 'two');
    box.setConnected(true);
    const id = box.items()[0]!.id;
    const done = box.flush();
    box.cancel(id);
    await done;
    await flushPromises();
    expect(deliver.mock.calls.map((c) => c[1])).toEqual(['two']);
    expect(host.rows()).toEqual([]);
  });

  it('tries a failed removal again, and does not send the message meanwhile', async () => {
    const { box, deliver } = open();
    await box.send('general', 'one');
    await flushPromises();
    host.failRemovals(1);
    box.cancel(box.items()[0]!.id);
    await flushPromises();
    expect(host.rows()).toHaveLength(1);
    await online(box);
    expect(deliver).not.toHaveBeenCalled();
    expect(host.rows()).toEqual([]);
  });

  it('ignores items it can not read', async () => {
    const other = await host.bridge.open('sharkfin');
    await other.put('x', { body: 5 });
    await other.put('y', null);
    const { box, deliver } = open();
    await online(box);
    expect(view(box)).toEqual([]);
    expect(deliver).not.toHaveBeenCalled();
    expect(host.rows()).toHaveLength(2);
  });
});
