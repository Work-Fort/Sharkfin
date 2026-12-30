// SPDX-License-Identifier: Apache-2.0
// The signed-in user's own order of sub-channels, which the server keeps for all their devices (#sharkfin#1787).
import { createSignal, onCleanup } from 'solid-js';
import { SharkfinError, type SharkfinClient, type SidebarOrder } from '@workfort/sharkfin-client';

export type DropPlace = 'before' | 'after';

/** A change to the sub-channels of a parent, as UUIDs. Null when it doesn't apply to them. */
type Change = (children: readonly string[]) => readonly string[] | null;

/** How often a change is tried again on the latest order after another device was faster. */
const RETRIES = 3;

/** Puts one sub-channel right before or after another; those not shown (starred, say) keep their places. */
export function moveBeside(children: readonly string[], uuid: string, target: string, place: DropPlace): readonly string[] | null {
  const rest = children.filter((c) => c !== uuid);
  const at = rest.indexOf(target);
  if (at < 0 || rest.length === children.length) return null;
  rest.splice(place === 'before' ? at : at + 1, 0, uuid);
  return rest;
}

export type SidebarOrderStore = ReturnType<typeof createSidebarOrderStore>;

export function createSidebarOrderStore(client: SharkfinClient) {
  /** What the server last answered, by the parent's UUID. */
  let saved = new Map<string, SidebarOrder>();
  /** Changes shown but not saved yet, by the parent's UUID. */
  const pending = new Map<string, Change[]>();
  const [shown, setShown] = createSignal<ReadonlyMap<string, readonly string[]>>(new Map());
  const [failed, setFailed] = createSignal(false);

  function show() {
    const next = new Map<string, readonly string[]>();
    for (const [parent, order] of saved) {
      const changes = pending.get(parent);
      next.set(
        parent,
        changes
          ? changes.reduce<readonly string[]>((children, change) => change(children) ?? children, order.childUuids)
          : order.childUuids.slice(0, order.sortedCount),
      );
    }
    setShown(next);
  }

  let requests = 0;
  let answered = 0;

  /** Reads the orders again. An answer older than what is known already is dropped. */
  async function refresh(): Promise<void> {
    const seq = ++requests;
    const orders = await client.sidebarOrder?.();
    if (!orders || seq <= answered) return;
    answered = seq;
    const before = saved;
    saved = new Map(
      orders.map((order) => {
        const known = before.get(order.parentUuid);
        return [order.parentUuid, known && known.revision > order.revision ? known : order];
      }),
    );
    show();
  }

  /** Saves one change, on top of what other devices saved meanwhile. Returns whether that worked. */
  async function save(parent: string, change: Change): Promise<boolean> {
    for (let attempt = 0; ; attempt++) {
      const order = saved.get(parent);
      const children = order && change(order.childUuids);
      try {
        if (children) {
          saved.set(parent, await client.setSidebarOrder(parent, children, order.revision));
          return true;
        }
      } catch (err) {
        // 409: another device was faster. 400: a sub-channel is gone, or hidden now.
        if (!(err instanceof SharkfinError) || (err.status !== 409 && err.status !== 400)) return false;
      }
      if (attempt === RETRIES) return false;
      try {
        await refresh();
      } catch {
        return false;
      }
    }
  }

  /** Shows a change at once and saves it after the ones before it. When that fails, the saved order is shown again. */
  async function apply(parent: string, change: Change): Promise<void> {
    setFailed(false);
    const queue = pending.get(parent);
    if (queue) {
      queue.push(change);
      show();
      return;
    }
    const changes = [change];
    pending.set(parent, changes);
    show();
    while (changes.length > 0) {
      if (await save(parent, changes[0]!)) {
        changes.shift();
      } else {
        changes.length = 0;
        setFailed(true);
      }
      if (changes.length === 0) pending.delete(parent);
      show();
    }
  }

  refresh().catch(() => {});
  // Who sees which sub-channels may have changed.
  const onChannels = () => void refresh().catch(() => {});
  client.on?.('channel.updated', onChannels);
  client.on?.('channel.archived', onChannels);
  onCleanup(() => {
    client.off?.('channel.updated', onChannels);
    client.off?.('channel.archived', onChannels);
  });

  return {
    /** The sorted sub-channels of a parent; see ChildOrder. */
    childOrder: (parentUuid: string): readonly string[] => shown().get(parentUuid) ?? [],
    refresh,
    move: (parent: string, uuid: string, target: string, place: DropPlace) =>
      apply(parent, (children) => moveBeside(children, uuid, target, place)),
    reset: (parent: string) => apply(parent, () => []),
    /** The last change could not be saved. */
    failed,
    dismissFailure: () => setFailed(false),
  };
}
