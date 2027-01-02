// SPDX-License-Identifier: Apache-2.0
import { createEffect, createSignal, onCleanup, type Accessor } from 'solid-js';
import type {
  ChecklistItemState,
  ChecklistUpdate,
  CustomMediaUpdated,
  DecisionItem,
  DecisionsScope,
  FeedMessage,
  PromptResponse,
  SharkfinClient,
  UserPreferencesUpdated,
} from '@workfort/sharkfin-client';
import { withAttachmentUrls, type AttachmentUrls } from '../lib/attachments';
import { withCustomAsset } from '../lib/custom-media';
import { sendAnswer, sendChecklistToggle, withChecklistState, type AnswerInput, type AnswerOutcome } from '../lib/question';

const PAGE_SIZE = 50;
const MAX_PAGE_SIZE = 200;
/** How long a closed card stays to fade out; the transition in chat.css is as long. */
export const LEAVE_MS = 250;

interface DecisionsStoreOptions {
  /** True while the Decisions view is shown; otherwise only the count is loaded. */
  active: Accessor<boolean>;
}

const messageId = (d: DecisionItem) => d.message.id!;

/** Oldest first. */
function bySentAt(a: DecisionItem, b: DecisionItem): number {
  return Date.parse(a.message.sentAt) - Date.parse(b.message.sentAt) || messageId(a) - messageId(b);
}

/** The open question and checklist cards that wait for the reader, or that they sent. Loading them marks nothing as read. */
export function createDecisionsStore(client: SharkfinClient, opts: DecisionsStoreOptions) {
  const [items, setItems] = createSignal<DecisionItem[]>([]);
  const [leaving, setLeaving] = createSignal<ReadonlySet<number>>(new Set());
  const [openCount, setOpenCount] = createSignal(0);
  const [scope, setScopeSignal] = createSignal<DecisionsScope>('for_me');
  const [newestFirst, setNewestFirstSignal] = createSignal(true);
  const [hasMore, setHasMore] = createSignal(false);
  const [loading, setLoading] = createSignal(false);
  const [loadingMore, setLoadingMore] = createSignal(false);
  const [failed, setFailed] = createSignal(false);

  // Plain copies: a signal read lags its write until the next flush.
  let list: DecisionItem[] = [];
  let gone = new Set<number>();
  let current: DecisionsScope = 'for_me';
  let newest = true;
  let next: string | undefined;
  let shown: boolean | undefined;
  // Bumped per (re)load, so that the answer to an older request is dropped.
  let generation = 0;
  let running = false;
  let again = false;
  let disposed = false;
  const timers = new Set<ReturnType<typeof setTimeout>>();

  // The order as the server last said it is saved.
  let savedNewest = newest;
  // The reader's own choice until the server has answered it. Nothing else changes the order meanwhile.
  let wanted: boolean | undefined;
  let saving = false;
  // What was heard during a save may be newer than it: read the preferences again after it.
  let recheck = false;
  // Bumped per read and per change, so that the answer to an older read is dropped.
  let preferencesVersion = 0;
  /** Done once the server has answered for the first time, or couldn't. */
  const firstRead = refreshPreferences();

  const order = () => (newest ? 'desc' : 'asc');

  /** As the cards are shown, from the top: the first one that the server lists is at the bottom. */
  const byPlace = (a: DecisionItem, b: DecisionItem) => (newest ? bySentAt(a, b) : bySentAt(b, a));

  function publish(): void {
    setItems(list);
    setLeaving(new Set(gone));
  }

  /** Lets cards fade out before they are taken off the list. */
  function leave(ids: number[]): void {
    const fresh = ids.filter((id) => !gone.has(id));
    if (fresh.length === 0) return;
    for (const id of fresh) gone.add(id);
    const timer = setTimeout(() => {
      timers.delete(timer);
      const done = new Set(fresh.filter((id) => gone.has(id)));
      for (const id of done) gone.delete(id);
      list = list.filter((d) => !done.has(messageId(d)));
      publish();
    }, LEAVE_MS);
    timers.add(timer);
  }

  function reset(): void {
    for (const t of timers) clearTimeout(t);
    timers.clear();
    list = [];
    gone = new Set();
    next = undefined;
    publish();
    setHasMore(false);
    setFailed(false);
  }

  /** Shows a new state of the loaded pages. */
  function show(fresh: DecisionItem[]): void {
    const open = new Set(fresh.map(messageId));
    for (const id of open) gone.delete(id);
    const closed = list.filter((d) => !open.has(messageId(d)));
    leave(closed.map(messageId));
    list = closed.length > 0 ? [...fresh, ...closed].sort(byPlace) : fresh;
    publish();
  }

  async function load(): Promise<void> {
    const gen = ++generation;
    setLoadingMore(false);
    if (!shown) {
      try {
        const page = await client.listMyDecisions({ limit: 1 });
        if (gen === generation) setOpenCount(page.openCount);
      } catch {
        // Non-fatal; the next event or reconnect reads it again.
      }
      return;
    }
    setLoading(true);
    // Without it the cards would show in one order first and then in the other.
    await firstRead;
    if (gen !== generation) return;
    try {
      // As many cards as are on screen, so that a live update doesn't fold later pages away.
      // With the oldest first, new cards come after all others: when all are on screen, there must be room for them.
      const room = !newest && !next ? PAGE_SIZE : 0;
      const want = Math.max(PAGE_SIZE, list.length - gone.size + room);
      const fresh: DecisionItem[] = [];
      // Cards on screen that aren't in the pages so far. New cards can push the topmost ones to a later page: they are
      // only closed if the pages go beyond them.
      let missing: DecisionItem[] = [];
      let cursor: string | undefined;
      let count = 0;
      do {
        const page = await client.listMyDecisions({
          scope: current,
          order: order(),
          limit: Math.min(MAX_PAGE_SIZE, Math.max(want - fresh.length, missing.length)),
          ...(cursor ? { cursor } : {}),
        });
        if (gen !== generation) return;
        fresh.unshift(...[...page.decisions].reverse());
        const read = new Set(fresh.map(messageId));
        missing = list.filter((d) => !read.has(messageId(d)) && !gone.has(messageId(d)));
        count = page.openCount;
        cursor = page.decisions.length > 0 ? page.nextCursor : undefined;
      } while (cursor && (fresh.length < want || (missing.length > 0 && byPlace(missing[0]!, fresh[0]!) < 0)));
      next = cursor;
      setOpenCount(count);
      setHasMore(Boolean(cursor));
      setFailed(false);
      show(fresh);
    } catch {
      if (gen === generation) setFailed(true);
    } finally {
      if (gen === generation) setLoading(false);
    }
  }

  /** Reads the cards again. Calls during a read are one more read after it. */
  async function refresh(): Promise<void> {
    if (running) {
      again = true;
      return;
    }
    running = true;
    try {
      do {
        again = false;
        await load();
      } while (again && !disposed);
    } finally {
      running = false;
    }
  }

  /** Drops what is loading: it was asked for another scope or order, or before the reader closed a card. */
  function restart(): void {
    generation++;
    void refresh();
  }

  /** Loads the page of cards that go above those shown. */
  async function loadMore(): Promise<void> {
    if (!next || loadingMore() || running) return;
    const gen = generation;
    setLoadingMore(true);
    try {
      const page = await client.listMyDecisions({ scope: current, order: order(), limit: PAGE_SIZE, cursor: next });
      if (gen !== generation) return;
      const known = new Set(list.map(messageId));
      list = [...page.decisions.filter((d) => !known.has(messageId(d))).reverse(), ...list];
      next = page.nextCursor;
      publish();
      setOpenCount(page.openCount);
      setHasMore(Boolean(next));
      setFailed(false);
    } catch {
      if (gen === generation) setFailed(true);
    } finally {
      if (gen === generation) setLoadingMore(false);
    }
  }

  function setScope(value: DecisionsScope): void {
    if (value === current) return;
    current = value;
    setScopeSignal(value);
    reset();
    setLoading(true);
    restart();
  }

  /** Shows the cards in an order. */
  function applyNewestFirst(value: boolean): void {
    if (value === newest) return;
    newest = value;
    setNewestFirstSignal(value);
    if (!shown) return;
    reset();
    setLoading(true);
    restart();
  }

  /** Reads the order that the reader has saved, on any device. */
  async function refreshPreferences(): Promise<void> {
    if (saving) {
      recheck = true;
      return;
    }
    const version = ++preferencesVersion;
    try {
      const { decisionsNewestFirst } = await client.myPreferences();
      if (version !== preferencesVersion || disposed) return;
      savedNewest = decisionsNewestFirst;
      applyNewestFirst(decisionsNewestFirst);
    } catch {
      // Non-fatal; the next event or reconnect reads it again.
    }
  }

  /** Saves `wanted`, one request at a time, so that the last choice is the one that stays. */
  async function savePreferences(): Promise<void> {
    if (saving) return;
    saving = true;
    let refused = false;
    while (wanted !== undefined) {
      const value = wanted;
      try {
        savedNewest = (await client.updateMyPreferences({ decisionsNewestFirst: value })).decisionsNewestFirst;
        refused = false;
      } catch {
        refused = true;
      }
      if (wanted === value) wanted = undefined;
    }
    saving = false;
    if (disposed) return;
    // After a failure the switch goes back. The change may have been saved all the same: ask.
    applyNewestFirst(savedNewest);
    if (!refused && !recheck) return;
    recheck = false;
    await refreshPreferences();
  }

  /** Whether the newest card is at the bottom, or the oldest one. Saved for the reader, for all scopes and devices. */
  function setNewestFirst(value: boolean): void {
    if (value === newest) return;
    preferencesVersion++;
    wanted = value;
    applyNewestFirst(value);
    void savePreferences();
  }

  createEffect(
    () => opts.active(),
    (active) => {
      if (active === shown) return;
      shown = active;
      reset();
      if (!active) {
        restart();
        return;
      }
      current = 'for_me';
      setScopeSignal('for_me');
      setLoading(true);
      restart();
    },
  );

  function patch(change: (messages: FeedMessage[]) => FeedMessage[]): void {
    const before = list.map((d) => d.message);
    const after = change(before);
    if (after === before) return;
    list = list.map((d, i) => (after[i] === d.message ? d : { ...d, message: after[i]! }));
    publish();
  }

  /** The reader closed a card: it goes at once, and the count with it. */
  function close(id: number): void {
    if (!list.some((d) => messageId(d) === id) || gone.has(id)) return;
    leave([id]);
    publish();
    if (current === 'for_me') setOpenCount((n) => Math.max(0, n - 1));
    restart();
  }

  function applyChecklistState(id: number, state: ChecklistItemState[]): void {
    patch((messages) => withChecklistState(messages, id, state));
  }

  function answerQuestion(id: number, answer: AnswerInput): Promise<AnswerOutcome> {
    const channel = list.find((d) => messageId(d) === id)?.message.channel;
    return sendAnswer(client, channel, id, answer, (closed: number, _response: PromptResponse) => close(closed));
  }

  function toggleChecklist(id: number, itemId: string, checked: boolean): Promise<ChecklistUpdate> {
    return sendChecklistToggle(client, id, itemId, checked, applyChecklistState, close);
  }

  /** Closes a card that the reader sent. One that was closed meanwhile only leaves the list; other errors are thrown. */
  async function withdraw(id: number): Promise<void> {
    try {
      await client.a2uiWithdraw(id);
    } catch (err) {
      if ((err as { status?: number } | undefined)?.status !== 409) throw err;
      restart();
      return;
    }
    close(id);
  }

  const onChanged = () => void refresh();
  const onChecklistUpdated = (raw: unknown) => {
    const ev = raw as ChecklistUpdate;
    if (ev?.messageId && Array.isArray(ev.checklistState)) applyChecklistState(ev.messageId, ev.checklistState);
  };
  const onCustomMedia = (raw: unknown) => {
    const { asset } = raw as CustomMediaUpdated;
    patch((messages) => withCustomAsset(messages, asset));
  };
  const onPreferences = (raw: unknown) => {
    const { decisionsNewestFirst } = (raw as UserPreferencesUpdated).preferences;
    preferencesVersion++;
    if (saving) {
      if (decisionsNewestFirst !== wanted) recheck = true;
      return;
    }
    savedNewest = decisionsNewestFirst;
    applyNewestFirst(decisionsNewestFirst);
  };
  client.on?.('decisions.changed', onChanged);
  client.on?.('user_preferences.updated', onPreferences);
  client.on?.('a2ui.checklist_updated', onChecklistUpdated);
  client.on?.('custom_media.updated', onCustomMedia);
  onCleanup(() => {
    disposed = true;
    generation++;
    for (const t of timers) clearTimeout(t);
    client.off?.('decisions.changed', onChanged);
    client.off?.('user_preferences.updated', onPreferences);
    client.off?.('a2ui.checklist_updated', onChecklistUpdated);
    client.off?.('custom_media.updated', onCustomMedia);
  });
  return {
    items,
    leaving,
    openCount,
    scope,
    setScope,
    newestFirst,
    setNewestFirst,
    refreshPreferences,
    hasMore,
    loading,
    loadingMore,
    failed,
    refresh,
    loadMore,
    answerQuestion,
    toggleChecklist,
    withdraw,
    applyAttachmentUrls: (urls: AttachmentUrls) => patch((messages) => withAttachmentUrls(messages, urls)),
  };
}

export type DecisionsStore = ReturnType<typeof createDecisionsStore>;
