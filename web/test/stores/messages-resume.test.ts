// Coming back to the app shows the latest page at once instead of streaming the backlog (#scope#3147).
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createRoot, createEffect, flush } from 'solid-js';
import { createMessageStore } from '../../src/stores/messages';
import { createMockClient, flushPromises } from '../helpers';
import type { BroadcastMessage, Message } from '@workfort/sharkfin-client';

const msg = (id: number): Message => ({ id, channel: 'general', from: 'a', body: `m${id}`, sentAt: '2026-12-27T00:00:00Z' });
const range = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, i) => msg(from + i));
const live = (id: number) => ({ ...msg(id), channelType: 'public' }) as BroadcastMessage;
const RESUME = { preserveDetached: true, resetToLatest: true };

let hidden = false;
function setHidden(value: boolean) {
  hidden = value;
  document.dispatchEvent(new Event('visibilitychange'));
}

type Store = ReturnType<typeof createMessageStore>;
const ids = (store: Store) => store.messages().map((m) => m.id);

describe('message store on resume', () => {
  let frames: FrameRequestCallback[];
  let dispose: () => void;

  beforeEach(() => {
    hidden = false;
    Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });
    frames = [];
    vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => frames.push(cb));
    vi.stubGlobal('cancelAnimationFrame', () => {});
  });
  afterEach(() => {
    dispose?.();
    vi.unstubAllGlobals();
    delete (document as { hidden?: boolean }).hidden;
  });

  function runFrame() {
    for (const cb of frames.splice(0)) cb(0);
    flush();
  }

  /** The store showing `initial`; every later history request waits until the test answers it. */
  async function setup(initial: Message[]) {
    const client = createMockClient();
    const requests: { opts: Record<string, number>; resolve: (m: Message[]) => void; reject: (e: Error) => void }[] = [];
    vi.mocked(client.history).mockImplementation(((_ch: string, opts = {}) =>
      new Promise<Message[]>((resolve, reject) => requests.push({ opts, resolve, reject }))) as typeof client.history);
    let store!: Store;
    const writes: (number | undefined)[][] = [];
    createRoot((d) => {
      dispose = d;
      store = createMessageStore(client, () => 'general');
      createEffect(
        () => store.messages(),
        (list) => void writes.push(list.map((m) => m.id)),
      );
    });
    await flushPromises();
    requests.shift()!.resolve(initial);
    await flushPromises();
    writes.length = 0;
    return { client, store, requests, writes };
  }

  it('leaves the list alone while the tab is hidden', async () => {
    const { client, store, writes } = await setup(range(1, 3));
    setHidden(true);
    for (let id = 4; id <= 20; id++) client._emit('message', live(id));
    runFrame();
    expect(ids(store)).toEqual([1, 2, 3]);
    expect(writes).toEqual([]);
  });

  it('replaces the list with the latest page in one write, with what arrived meanwhile', async () => {
    const { client, store, requests, writes } = await setup(range(101, 150));
    const older = store.loadOlder();
    requests.shift()!.resolve(range(51, 100));
    await older;
    flush();
    expect(store.messages()).toHaveLength(100);
    const kept = store.messages().find((m) => m.id === 150);
    writes.length = 0;

    const resumed = store.refresh(RESUME);
    await flushPromises();
    expect(requests).toHaveLength(1);
    expect(requests[0]!.opts).toEqual({ limit: 50 });
    for (const id of [179, 180, 181, 182]) client._emit('message', live(id));
    runFrame();
    expect(writes).toEqual([]);
    expect(store.latestSnapSeq()).toBe(0);

    requests[0]!.resolve(range(131, 180));
    await resumed;
    await flushPromises();
    expect(ids(store)).toEqual(range(131, 182).map((m) => m.id));
    expect(writes).toHaveLength(1);
    expect(store.messages().find((m) => m.id === 150)).toBe(kept);
    expect(store.hasMore()).toBe(true);
    expect(store.latestSnapSeq()).toBe(1);
  });

  it('applies a reaction to a message held back during the reset', async () => {
    const { client, store, requests } = await setup(range(1, 3));
    const resumed = store.refresh(RESUME);
    await flushPromises();
    client._emit('message', live(4));
    const reactions = [{ emoji: '👍', count: 1, users: ['b'] }];
    client._emit('reaction.added', { channel: 'general', messageId: 4, reactions });
    requests[0]!.resolve(range(1, 3));
    await resumed;
    flush();
    expect(store.messages().at(-1)).toMatchObject({ id: 4, reactions });
  });

  it('shows the held messages when the reset fails', async () => {
    const { client, store, requests } = await setup(range(1, 3));
    const resumed = store.refresh(RESUME);
    await flushPromises();
    client._emit('message', live(4));
    requests[0]!.reject(new Error('boom'));
    await expect(resumed).rejects.toThrow('boom');
    flush();
    expect(ids(store)).toEqual([1, 2, 3, 4]);
    expect(store.latestSnapSeq()).toBe(0);
  });

  it('drops an older page that was loading when the list was reset', async () => {
    const { store, requests } = await setup(range(101, 150));
    const older = store.loadOlder();
    const resumed = store.refresh(RESUME);
    await flushPromises();
    requests[1]!.resolve(range(201, 250));
    await resumed;
    requests[0]!.resolve(range(51, 100));
    await expect(older).resolves.toBe(false);
    flush();
    expect(ids(store)).toEqual(range(201, 250).map((m) => m.id));
    expect(store.loadingOlder()).toBe(false);
  });

  it('waits for messagesAfter with new messages held back', async () => {
    const { client, store, requests } = await setup(range(1, 3));
    let go!: () => void;
    const resumed = store.refresh({ ...RESUME, after: new Promise<void>((r) => (go = r)) });
    await flushPromises();
    client._emit('message', live(4));
    expect(requests).toHaveLength(0);
    expect(ids(store)).toEqual([1, 2, 3]);
    go();
    await flushPromises();
    requests[0]!.resolve(range(1, 4));
    await resumed;
    flush();
    expect(ids(store)).toEqual([1, 2, 3, 4]);
  });

  it('a plain refresh neither resets nor snaps', async () => {
    const { store, requests } = await setup(range(101, 150));
    const older = store.loadOlder();
    requests.shift()!.resolve(range(51, 100));
    await older;
    const refreshed = store.refresh({ preserveDetached: true });
    requests[0]!.resolve(range(102, 151));
    await refreshed;
    flush();
    expect(ids(store)).toEqual(range(51, 151).map((m) => m.id));
    expect(store.latestSnapSeq()).toBe(0);
  });

  describe('with a deep-link jump', () => {
    it('keeps the window of a jump that is still loading', async () => {
      const { store, requests } = await setup([msg(200)]);
      const jump = store.loadAroundMessage(10);
      const resumed = store.refresh(RESUME);
      await flushPromises();
      expect(requests).toHaveLength(2);
      requests[0]!.resolve([msg(10)]);
      requests[1]!.resolve(range(11, 35));
      await jump;
      await resumed;
      flush();
      expect(requests).toHaveLength(2);
      expect(ids(store)).toEqual(range(10, 35).map((m) => m.id));
      expect(store.latestSnapSeq()).toBe(0);
    });

    it('keeps the window of a jump made during the reset', async () => {
      const { store, requests } = await setup([msg(200)]);
      const resumed = store.refresh(RESUME);
      await flushPromises();
      const jump = store.loadAroundMessage(10);
      requests[1]!.resolve([msg(10)]);
      requests[2]!.resolve(range(11, 35));
      await jump;
      requests[0]!.resolve(range(151, 200));
      await resumed;
      flush();
      expect(ids(store)[0]).toBe(10);
      expect(store.latestSnapSeq()).toBe(0);
    });

    it('does not snap away from a target near the tail that was opened while hidden', async () => {
      const { store, requests } = await setup(range(1, 3));
      setHidden(true);
      const jump = store.loadAroundMessage(60);
      requests[0]!.resolve(range(36, 60));
      requests[1]!.resolve(range(61, 65));
      await jump;
      setHidden(false);
      const resumed = store.refresh(RESUME);
      await flushPromises();
      requests[2]!.resolve(range(18, 67));
      await resumed;
      flush();
      expect(ids(store)).toContain(60);
      expect(ids(store).at(-1)).toBe(67);
      expect(store.latestSnapSeq()).toBe(0);
    });

    it('keeps that target when more than a page arrived since, and detaches from the tail', async () => {
      const { store, requests } = await setup(range(1, 3));
      setHidden(true);
      const jump = store.loadAroundMessage(60);
      requests[0]!.resolve(range(36, 60));
      requests[1]!.resolve(range(61, 65));
      await jump;
      setHidden(false);
      const resumed = store.refresh(RESUME);
      await flushPromises();
      requests[2]!.resolve(range(151, 200));
      await resumed;
      flush();
      expect(ids(store)).toEqual(range(36, 65).map((m) => m.id));
      expect(store.detachedFromTail()).toBe(true);
    });

    it('keeps a target that was already loaded', async () => {
      const { store, requests } = await setup(range(1, 50));
      store.noteJump();
      const resumed = store.refresh(RESUME);
      await flushPromises();
      requests[0]!.resolve(range(11, 60));
      await resumed;
      flush();
      expect(ids(store)).toEqual(range(1, 60).map((m) => m.id));
      expect(store.latestSnapSeq()).toBe(0);
    });

    it('keeps an already loaded target that is opened just as the latest page arrives', async () => {
      const { store, requests } = await setup(range(1, 50));
      const resumed = store.refresh(RESUME);
      await flushPromises();
      requests[0]!.resolve(range(11, 60));
      const jump = store.loadAroundMessage(5);
      await Promise.all([jump, resumed]);
      flush();
      expect(ids(store)).toContain(5);
      expect(store.latestSnapSeq()).toBe(0);
    });

    it('resets again after the tab was hidden since the jump', async () => {
      const { store, requests } = await setup(range(1, 50));
      store.noteJump();
      setHidden(true);
      setHidden(false);
      const resumed = store.refresh(RESUME);
      await flushPromises();
      requests[0]!.resolve(range(11, 60));
      await resumed;
      flush();
      expect(ids(store)).toEqual(range(11, 60).map((m) => m.id));
      expect(store.latestSnapSeq()).toBe(1);
    });
  });

  it('shows the first message of a burst at once and the rest together in the next frame', async () => {
    const { client, store, writes } = await setup(range(1, 3));
    client._emit('message', live(4));
    expect(ids(store)).toEqual([1, 2, 3, 4]);
    for (const id of [5, 6, 6, 4, 7]) client._emit('message', live(id));
    expect(ids(store)).toEqual([1, 2, 3, 4]);
    runFrame();
    expect(ids(store)).toEqual([1, 2, 3, 4, 5, 6, 7]);
    expect(writes).toHaveLength(2);
    runFrame();
    client._emit('message', live(8));
    expect(ids(store).at(-1)).toBe(8);
  });
});
