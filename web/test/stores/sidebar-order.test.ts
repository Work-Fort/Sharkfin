// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it, vi } from 'vitest';
import { createRoot, flush } from 'solid-js';
import { SharkfinError, type SidebarOrder } from '@workfort/sharkfin-client';
import { createSidebarOrderStore, moveBeside } from '../../src/stores/sidebar-order';

/** A server with one parent, `p`, that checks revisions. */
function fakeServer(children: string[]) {
  const listeners = new Map<string, () => void>();
  const state = { sorted: [] as string[], children, revision: 0, fail: undefined as unknown };
  const answer = (): SidebarOrder => {
    const sorted = state.sorted.filter((c) => state.children.includes(c));
    const rest = state.children.filter((c) => !sorted.includes(c)).sort();
    return { parentUuid: 'p', childUuids: [...sorted, ...rest], sortedCount: sorted.length, revision: state.revision };
  };
  const client = {
    sidebarOrder: vi.fn(async () => [answer()]),
    setSidebarOrder: vi.fn(async (_parent: string, list: readonly string[], revision: number) => {
      if (state.fail) throw state.fail;
      if (revision !== state.revision) throw new SharkfinError('the order has changed', 409);
      if (list.some((c) => !state.children.includes(c))) throw new SharkfinError('refused', 400);
      state.sorted = [...list];
      state.revision++;
      return answer();
    }),
    on: (type: string, fn: () => void) => listeners.set(type, fn),
    off: (type: string) => listeners.delete(type),
  };
  return { client, state, emit: (type: string) => listeners.get(type)?.() };
}

async function setup(children = ['a', 'b', 'c']) {
  const server = fakeServer(children);
  let dispose!: () => void;
  const store = createRoot((d) => {
    dispose = d;
    return createSidebarOrderStore(server.client as never);
  });
  const settle = async () => {
    for (let i = 0; i < 20; i++) await Promise.resolve();
    flush();
  };
  await settle();
  const order = () => {
    flush();
    return store.childOrder('p');
  };
  return { ...server, store, settle, order, dispose };
}

describe('moveBeside', () => {
  it('moves one and leaves the others, listed or not, in their order', () => {
    expect(moveBeside(['a', 'starred', 'b', 'c'], 'b', 'a', 'before')).toEqual(['b', 'a', 'starred', 'c']);
    expect(moveBeside(['a', 'b', 'c'], 'a', 'c', 'after')).toEqual(['b', 'c', 'a']);
    expect(moveBeside(['a', 'b'], 'gone', 'a', 'before')).toBeNull();
    expect(moveBeside(['a', 'b'], 'a', 'gone', 'before')).toBeNull();
  });
});

describe('sidebar order store', () => {
  it('is alphabetical until something is moved, and shows a move before the server answers', async () => {
    const { store, order, settle, client } = await setup();
    expect(order()).toEqual([]);
    void store.move('p', 'c', 'a', 'before');
    expect(order()).toEqual(['c', 'a', 'b']);
    await settle();
    expect(client.setSidebarOrder).toHaveBeenCalledWith('p', ['c', 'a', 'b'], 0);
    expect(order()).toEqual(['c', 'a', 'b']);
    void store.reset('p');
    expect(order()).toEqual([]);
    await settle();
    expect(client.setSidebarOrder).toHaveBeenLastCalledWith('p', [], 1);
    expect(order()).toEqual([]);
    expect(store.failed()).toBe(false);
  });

  it('saves quick moves one after the other, each on the revision of the one before', async () => {
    const { store, order, settle, client } = await setup();
    void store.move('p', 'c', 'b', 'before');
    void store.move('p', 'c', 'a', 'before');
    expect(order()).toEqual(['c', 'a', 'b']);
    await settle();
    expect(client.setSidebarOrder.mock.calls.map((c) => [c[1], c[2]])).toEqual([
      [['a', 'c', 'b'], 0],
      [['c', 'a', 'b'], 1],
    ]);
    expect(order()).toEqual(['c', 'a', 'b']);
  });

  it('applies a move to the newer order of another device', async () => {
    const { store, order, settle, state } = await setup();
    state.sorted = ['c', 'b', 'a'];
    state.revision = 5;
    void store.move('p', 'a', 'c', 'before');
    await settle();
    expect(state).toMatchObject({ sorted: ['a', 'c', 'b'], revision: 6 });
    expect(order()).toEqual(['a', 'c', 'b']);
    expect(store.failed()).toBe(false);
  });

  it('leaves out a sub-channel that was hidden meanwhile, and finds a new one', async () => {
    const { store, settle, state } = await setup();
    state.children = ['a', 'b', 'new'];
    void store.move('p', 'b', 'a', 'before');
    await settle();
    expect(state.sorted).toEqual(['b', 'a', 'new']);
    state.children = ['a', 'b', 'new', 'newer'];
    void store.move('p', 'newer', 'b', 'before');
    await settle();
    expect(state.sorted).toEqual(['newer', 'b', 'a', 'new']);
  });

  it('goes back to the saved order when saving fails, until the next change', async () => {
    const { store, order, settle, state, client } = await setup();
    void store.move('p', 'b', 'a', 'before');
    await settle();
    state.fail = new SharkfinError('down', 500);
    void store.move('p', 'c', 'b', 'before');
    void store.move('p', 'a', 'b', 'before');
    await settle();
    expect(client.setSidebarOrder).toHaveBeenCalledTimes(2);
    expect(order()).toEqual(['b', 'a', 'c']);
    expect(store.failed()).toBe(true);
    state.fail = undefined;
    void store.move('p', 'c', 'b', 'before');
    await settle();
    expect(store.failed()).toBe(false);
    expect(order()).toEqual(['c', 'b', 'a']);
  });

  it('gives up after a few tries, and never on a hidden channel for ever', async () => {
    const { store, settle, client } = await setup();
    void store.move('p', 'gone', 'a', 'before');
    await settle();
    await settle();
    expect(store.failed()).toBe(true);
    expect(client.setSidebarOrder).not.toHaveBeenCalled();
    expect(client.sidebarOrder.mock.calls.length).toBeLessThan(6);
  });

  it('reads the order again when channels change', async () => {
    const { order, settle, state, emit, dispose } = await setup();
    state.sorted = ['b'];
    state.revision = 1;
    emit('channel.updated');
    await settle();
    expect(order()).toEqual(['b']);
    dispose();
  });
});
