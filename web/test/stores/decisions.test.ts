// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createRoot, createSignal, flush } from 'solid-js';
import type { DecisionItem, DecisionsPage } from '@workfort/sharkfin-client';
import { LEAVE_MS, createDecisionsStore } from '../../src/stores/decisions';
import { createMockClient } from '../helpers';

function item(id: number): DecisionItem {
  return {
    channelUuid: 'u',
    message: { id, seq: id, channel: 'dev', from: 'bot', body: `q${id}`, sentAt: `2026-12-14T10:00:${String(id).padStart(2, '0')}Z` },
  };
}
/** A page as the server sends it: newest first, whatever the order of `ids`. */
const page = (ids: number[], openCount: number, nextCursor?: string): DecisionsPage => ({
  decisions: [...ids].sort((a, b) => b - a).map(item),
  openCount,
  ...(nextCursor ? { nextCursor } : {}),
});

const settle = async () => {
  for (let i = 0; i < 10; i++) await Promise.resolve();
  flush();
};

function setup() {
  const client = createMockClient() as ReturnType<typeof createMockClient> & Record<string, ReturnType<typeof vi.fn>>;
  client.listMyDecisions = vi.fn().mockResolvedValue(page([1, 2], 2));
  const [active, setActive] = createSignal(false);
  const store = createRoot(() => createDecisionsStore(client as never, { active }));
  const ids = () => store.items().map((d) => d.message.id);
  return { client, store, setActive, ids };
}

describe('createDecisionsStore', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    localStorage.clear();
  });
  afterEach(() => vi.useRealTimers());

  it('reads only the count until the view is shown', async () => {
    const { client, store, setActive, ids } = setup();
    await settle();
    expect(client.listMyDecisions.mock.calls).toEqual([[{ limit: 1 }]]);
    expect(store.openCount()).toBe(2);
    expect(ids()).toEqual([]);
    setActive(true);
    await settle();
    expect(client.listMyDecisions).toHaveBeenLastCalledWith({ scope: 'for_me', order: 'desc', limit: 50 });
    expect(ids()).toEqual([1, 2]);
  });

  it('fades a card out when an event says that the list changed', async () => {
    const { client, store, setActive, ids } = setup();
    setActive(true);
    await settle();
    client.listMyDecisions.mockResolvedValue(page([2, 3], 2));
    (client as any)._emit('decisions.changed', {});
    await settle();
    expect(ids()).toEqual([1, 2, 3]);
    expect([...store.leaving()]).toEqual([1]);
    vi.advanceTimersByTime(LEAVE_MS);
    flush();
    expect(ids()).toEqual([2, 3]);
    expect(store.leaving().size).toBe(0);
  });

  it('takes an answered card off the list and the count at once', async () => {
    const { client, store, setActive, ids } = setup();
    setActive(true);
    await settle();
    client.a2uiRespond = vi.fn().mockResolvedValue({ response: { messageId: 1, choices: ['A'] } });
    client.listMyDecisions.mockReturnValue(new Promise(() => {}));
    await store.answerQuestion(1, { choices: ['A'] });
    await settle();
    expect(store.openCount()).toBe(1);
    expect([...store.leaving()]).toEqual([1]);
    vi.advanceTimersByTime(LEAVE_MS);
    flush();
    expect(ids()).toEqual([2]);
  });

  it('ticks an item in place, and closes the checklist with the last one', async () => {
    const { client, store, setActive } = setup();
    setActive(true);
    await settle();
    const state = [{ itemId: 'A', checked: true }];
    client.a2uiChecklistToggle = vi.fn().mockResolvedValue({ messageId: 1, checklistState: state });
    await store.toggleChecklist(1, 'A', true);
    await settle();
    expect(store.items()[0]!.message.checklistState).toEqual(state);
    expect(store.leaving().size).toBe(0);
    client.a2uiChecklistToggle.mockResolvedValue({ messageId: 1, checklistState: state, response: { messageId: 1, choices: ['A'] } });
    client.listMyDecisions.mockResolvedValue(page([2], 1));
    await store.toggleChecklist(1, 'A', true);
    await settle();
    expect([...store.leaving()]).toEqual([1]);
  });

  it('puts older pages above, keeps them on a live update, and never counts the other tab', async () => {
    const { client, store, setActive, ids } = setup();
    await settle();
    client.listMyDecisions.mockResolvedValueOnce(page(Array.from({ length: 50 }, (_, i) => i + 3), 52, 'n'));
    setActive(true);
    await settle();
    expect(store.hasMore()).toBe(true);
    client.listMyDecisions.mockResolvedValueOnce(page([1, 2, 3], 52));
    await store.loadMore();
    await settle();
    expect(client.listMyDecisions).toHaveBeenLastCalledWith({ scope: 'for_me', order: 'desc', limit: 50, cursor: 'n' });
    expect(ids()).toEqual(Array.from({ length: 52 }, (_, i) => i + 1));
    expect(store.hasMore()).toBe(false);
    void store.refresh();
    await settle();
    expect(client.listMyDecisions).toHaveBeenLastCalledWith({ scope: 'for_me', order: 'desc', limit: 52 });

    client.listMyDecisions.mockResolvedValue(page([7], 52));
    store.setScope('untargeted');
    await settle();
    expect(client.listMyDecisions).toHaveBeenLastCalledWith({ scope: 'untargeted', order: 'desc', limit: 50 });
    expect(ids()).toEqual([7]);
    expect(store.openCount()).toBe(52);
  });

  it('keeps the oldest cards when new ones push them off the page, and drops those that closed', async () => {
    const { client, store, setActive, ids } = setup();
    // As the server does: newest first, the cursor being the last ID of the page.
    let open = Array.from({ length: 60 }, (_, i) => i + 1);
    client.listMyDecisions.mockImplementation(async ({ limit, cursor }: { limit: number; cursor?: string }) => {
      const rest = open.filter((id) => !cursor || id < Number(cursor)).sort((a, b) => b - a);
      const ids = rest.slice(0, limit);
      return page(ids, open.length, rest.length > limit ? String(ids.at(-1)) : undefined);
    });
    setActive(true);
    await settle();
    expect(ids()).toEqual(open.slice(10));
    // Two arrive, and one in the middle closes.
    open = [...open.filter((id) => id !== 30), 61, 62];
    client.listMyDecisions.mockClear();
    (client as any)._emit('decisions.changed', {});
    await settle();
    expect([...store.leaving()]).toEqual([30]);
    expect(ids().slice(0, 3)).toEqual([10, 11, 12]);
    expect(ids().slice(-2)).toEqual([61, 62]);
    // The second read is for the cards that the first one lacked, not for a page more.
    expect(client.listMyDecisions.mock.calls.map(([o]: any) => o.limit)).toEqual([50, 2]);
    vi.advanceTimersByTime(LEAVE_MS);
    flush();
    expect(ids()).not.toContain(30);
    // The next page goes on where the list starts.
    const first = ids()[0]!;
    await store.loadMore();
    await settle();
    expect(ids()).toEqual(open);
    expect(first).toBeGreaterThan(1);
    expect(store.hasMore()).toBe(false);
  });

  it('DecisionsNewestFirstToggleReversesOrder: the oldest card stays at the bottom, also after a reload', async () => {
    const { client, store, setActive, ids } = setup();
    // As the server does: the cursor is the last ID of the page, in either order.
    let open = Array.from({ length: 60 }, (_, i) => i + 1);
    const serve = async ({ limit, cursor, order }: { limit: number; cursor?: string; order?: string }) => {
      const sign = order === 'desc' ? -1 : 1;
      const rest = open.filter((id) => !cursor || sign * (id - Number(cursor)) > 0).sort((a, b) => sign * (a - b));
      const list = rest.slice(0, limit);
      return { decisions: list.map(item), openCount: open.length, ...(rest.length > limit ? { nextCursor: String(list.at(-1)) } : {}) };
    };
    client.listMyDecisions.mockImplementation(serve);
    setActive(true);
    await settle();
    expect(store.newestFirst()).toBe(true);
    expect(client.listMyDecisions).toHaveBeenLastCalledWith({ scope: 'for_me', order: 'desc', limit: 50 });
    expect(ids().at(-1)).toBe(60);

    store.setNewestFirst(false);
    await settle();
    expect(store.newestFirst()).toBe(false);
    expect(client.listMyDecisions).toHaveBeenLastCalledWith({ scope: 'for_me', order: 'asc', limit: 50 });
    expect(ids()).toEqual(open.slice(0, 50).reverse());

    // Newer ones load above.
    await store.loadMore();
    await settle();
    expect(client.listMyDecisions).toHaveBeenLastCalledWith({ scope: 'for_me', order: 'asc', limit: 50, cursor: '50' });
    expect(ids()).toEqual([...open].reverse());
    expect(store.hasMore()).toBe(false);

    // One arrives at the top, and one that closes fades out in its place.
    open = [...open.filter((id) => id !== 30), 61];
    (client as any)._emit('decisions.changed', {});
    await settle();
    expect(ids()).toEqual(Array.from({ length: 61 }, (_, i) => 61 - i));
    expect([...store.leaving()]).toEqual([30]);
    vi.advanceTimersByTime(LEAVE_MS);
    flush();
    expect(ids()).toEqual([...open].reverse());

    store.setScope('sent');
    await settle();
    expect(client.listMyDecisions).toHaveBeenLastCalledWith({ scope: 'sent', order: 'asc', limit: 50 });

    const reloaded = setup();
    reloaded.client.listMyDecisions.mockImplementation(serve);
    reloaded.setActive(true);
    await settle();
    expect(reloaded.store.newestFirst()).toBe(false);
    expect(reloaded.ids().at(-1)).toBe(1);
    reloaded.store.setNewestFirst(true);
    await settle();
    expect(reloaded.ids().at(-1)).toBe(61);
    expect(setup().store.newestFirst()).toBe(true);
  });

  it('withdraws a sent card without changing the count', async () => {
    const { client, store, setActive, ids } = setup();
    setActive(true);
    await settle();
    store.setScope('sent');
    await settle();
    expect(client.listMyDecisions).toHaveBeenLastCalledWith({ scope: 'sent', order: 'desc', limit: 50 });
    client.a2uiWithdraw = vi.fn().mockResolvedValue(undefined);
    client.listMyDecisions.mockResolvedValue(page([2], 2));
    await store.withdraw(1);
    await settle();
    expect(client.a2uiWithdraw).toHaveBeenCalledWith(1);
    expect(store.openCount()).toBe(2);
    expect([...store.leaving()]).toEqual([1]);
    vi.advanceTimersByTime(LEAVE_MS);
    flush();
    expect(ids()).toEqual([2]);
  });

  it('reads the list again when a card was closed before the withdrawal, and throws other errors', async () => {
    const { client, store, setActive, ids } = setup();
    setActive(true);
    await settle();
    store.setScope('sent');
    await settle();
    client.a2uiWithdraw = vi.fn().mockRejectedValue(Object.assign(new Error('forbidden'), { status: 403 }));
    await expect(store.withdraw(1)).rejects.toThrow('forbidden');
    await settle();
    expect(ids()).toEqual([1, 2]);
    expect(store.leaving().size).toBe(0);
    client.a2uiWithdraw.mockRejectedValue(Object.assign(new Error('already answered'), { status: 409 }));
    client.listMyDecisions.mockResolvedValue(page([2], 2));
    await store.withdraw(1);
    await settle();
    expect([...store.leaving()]).toEqual([1]);
    vi.advanceTimersByTime(LEAVE_MS);
    flush();
    expect(ids()).toEqual([2]);
    expect(store.failed()).toBe(false);
  });

  it('says when it could not load, and recovers', async () => {
    const { client, store, setActive, ids } = setup();
    await settle();
    client.listMyDecisions.mockRejectedValueOnce(new Error('down'));
    setActive(true);
    await settle();
    expect(store.failed()).toBe(true);
    expect(store.loading()).toBe(false);
    void store.refresh();
    await settle();
    expect(store.failed()).toBe(false);
    expect(ids()).toEqual([1, 2]);
  });
});
