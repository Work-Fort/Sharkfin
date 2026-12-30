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
const page = (ids: number[], openCount: number, nextCursor?: string): DecisionsPage => ({
  decisions: ids.map(item),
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
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it('reads only the count until the view is shown', async () => {
    const { client, store, setActive, ids } = setup();
    await settle();
    expect(client.listMyDecisions.mock.calls).toEqual([[{ limit: 1 }]]);
    expect(store.openCount()).toBe(2);
    expect(ids()).toEqual([]);
    setActive(true);
    await settle();
    expect(client.listMyDecisions).toHaveBeenLastCalledWith({ scope: 'for_me', limit: 50 });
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

  it('pages, keeps later pages on a live update, and never counts the other tab', async () => {
    const { client, store, setActive, ids } = setup();
    await settle();
    client.listMyDecisions.mockResolvedValueOnce(page(Array.from({ length: 50 }, (_, i) => i + 1), 52, 'n'));
    setActive(true);
    await settle();
    expect(store.hasMore()).toBe(true);
    client.listMyDecisions.mockResolvedValueOnce(page([51, 52], 52));
    await store.loadMore();
    await settle();
    expect(client.listMyDecisions).toHaveBeenLastCalledWith({ scope: 'for_me', limit: 50, cursor: 'n' });
    expect(ids()).toHaveLength(52);
    expect(store.hasMore()).toBe(false);
    void store.refresh();
    await settle();
    expect(client.listMyDecisions).toHaveBeenLastCalledWith({ scope: 'for_me', limit: 52 });

    client.listMyDecisions.mockResolvedValue(page([7], 52));
    store.setScope('untargeted');
    await settle();
    expect(client.listMyDecisions).toHaveBeenLastCalledWith({ scope: 'untargeted', limit: 50 });
    expect(ids()).toEqual([7]);
    expect(store.openCount()).toBe(52);
  });

  it('withdraws a sent card without changing the count', async () => {
    const { client, store, setActive, ids } = setup();
    setActive(true);
    await settle();
    store.setScope('sent');
    await settle();
    expect(client.listMyDecisions).toHaveBeenLastCalledWith({ scope: 'sent', limit: 50 });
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
