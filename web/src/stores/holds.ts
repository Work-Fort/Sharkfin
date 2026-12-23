// SPDX-License-Identifier: Apache-2.0
import { createSignal, onCleanup } from 'solid-js';
import { SharkfinError, type Hold, type SharkfinClient } from '@workfort/sharkfin-client';
import { PERM_HOLD, PERM_RELEASE, supersedes } from '../lib/holds';

/** What an open card shows about its target. */
export interface HoldView {
  hold?: Hold;
  loading: boolean;
  /** Flow answered for this target. Until then it is only what the message claims. */
  resolved: boolean;
  releasing: boolean;
  /** The last request failed. */
  error?: string;
  /** Someone else changed the hold before the release. */
  changed: boolean;
}

/** The hold a person is about to ask for. */
export interface HoldRequest {
  /** The message whose card this came from; the server reads the target from it. */
  messageId: number;
  target: string;
  username: string;
}

const failure = (err: unknown) =>
  err instanceof SharkfinError ? err.serverMessage : 'Sharkfin could not be reached. Nothing was tried again.';

/**
 * Holds of the targets whose cards are open. Flow owns them: a card reads its hold when it opens, follows
 * `hold.changed`, and is forgotten when it closes. No request is ever repeated.
 */
export function createHoldStore(client: SharkfinClient, can: (permission: string) => boolean) {
  const [views, setViews] = createSignal<ReadonlyMap<string, HoldView>>(new Map());
  const [request, setRequest] = createSignal<HoldRequest | null>(null);
  const openCards = new Map<string, { count: number; messageId: number }>();

  /** Changes the view of a target; without an open card there is none. */
  function update(target: string, change: (view: HoldView) => Partial<HoldView>) {
    setViews((prev) => {
      const view = prev.get(target);
      return view ? new Map(prev).set(target, { ...view, ...change(view) }) : prev;
    });
  }

  const apply = (target: string, hold: Hold) =>
    update(target, (view) => (supersedes(hold, view.hold) ? { hold } : {}));

  async function load(target: string, messageId: number) {
    let before: Hold | undefined;
    update(target, (view) => {
      before = view.hold;
      return { loading: true, resolved: false, error: undefined, changed: false };
    });
    try {
      const hold = await client.agentHold(messageId);
      update(target, (view) => {
        // An event that overtook this answer is newer than "no hold".
        if (!hold) return { loading: false, resolved: true, ...(view.hold === before ? { hold: undefined } : {}) };
        return { loading: false, resolved: true, ...(supersedes(hold, view.hold) ? { hold } : {}) };
      });
    } catch (err) {
      update(target, () => ({ loading: false, error: failure(err) }));
    }
  }

  const onChanged = (raw: unknown) => {
    const hold = raw as Hold;
    apply(`${hold.target.kind}:${hold.target.id}`, hold);
  };
  const onReconnect = () => {
    for (const [target, { messageId }] of openCards) void load(target, messageId);
  };
  client.on('hold.changed', onChanged);
  client.on('reconnect', onReconnect);
  onCleanup(() => {
    client.off('hold.changed', onChanged);
    client.off('reconnect', onReconnect);
  });

  return {
    canHold: () => can(PERM_HOLD),
    canRelease: () => can(PERM_RELEASE),
    /** Whether this person gets to see holds at all. */
    visible: () => can(PERM_HOLD) || can(PERM_RELEASE),
    view: (target: string) => views().get(target),

    /** A card for the target opened, on a message. Returns what to call when it closes. */
    open(target: string, messageId: number): () => void {
      openCards.set(target, { count: (openCards.get(target)?.count ?? 0) + 1, messageId });
      setViews((prev) =>
        prev.has(target) ? prev : new Map(prev).set(target, { loading: true, resolved: false, releasing: false, changed: false }),
      );
      void load(target, messageId);
      return () => {
        const card = openCards.get(target)!;
        if (--card.count > 0) return;
        openCards.delete(target);
        setViews((prev) => {
          const next = new Map(prev);
          next.delete(target);
          return next;
        });
      };
    },

    /** The hold being asked for: the dialog is open while there is one. */
    request,
    ask: (req: HoldRequest) => setRequest(req),
    cancelRequest: () => setRequest(null),

    /** Asks Flow for the open hold before one is confirmed. Rejects with a message to show. */
    async check({ messageId, target }: HoldRequest) {
      try {
        const hold = await client.agentHold(messageId);
        if (hold) apply(target, hold);
        return hold;
      } catch (err) {
        throw new Error(failure(err));
      }
    },

    /** Holds the target. Rejects with a message to show. */
    async hold({ messageId, target }: HoldRequest, reason: string) {
      try {
        const result = await client.holdAgent(messageId, reason);
        apply(target, result.hold);
        return result;
      } catch (err) {
        throw new Error(failure(err));
      }
    },

    /** Releases the hold exactly as the card shows it. */
    async release(target: string, messageId: number) {
      const view = views().get(target);
      if (!view?.hold || view.releasing) return;
      const { holdId, generation } = view.hold;
      update(target, () => ({ releasing: true, error: undefined, changed: false }));
      try {
        const hold = await client.releaseAgent(messageId, holdId, generation);
        update(target, (v) => ({ releasing: false, ...(supersedes(hold, v.hold) ? { hold } : {}) }));
      } catch (err) {
        const current = err instanceof SharkfinError && err.status === 409 ? (err.body?.hold as Hold | undefined) : undefined;
        update(target, () =>
          current ? { releasing: false, changed: true, hold: current } : { releasing: false, error: failure(err) },
        );
      }
    },
  };
}

export type HoldStore = ReturnType<typeof createHoldStore>;
