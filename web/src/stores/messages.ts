// SPDX-License-Identifier: Apache-2.0
import { createSignal, createEffect, onCleanup, type Accessor } from 'solid-js';
import type {
  SharkfinClient,
  Message,
  BroadcastMessage,
  ChannelRenamed,
  PresenceUpdate,
  ReactionEvent,
  ReactionGroup,
  ReactionSelector,
  CustomMediaUpdated,
  AnswerResult,
  ChecklistItemState,
  ChecklistUpdate,
  CardUpdated,
  PromptResponse,
  MessageLinkPreviewsUpdated,
} from '@workfort/sharkfin-client';
import { hasExplicitMentions } from '../lib/mentions';
import { withCardUpdate } from '../lib/card-action';
import {
  sendAnswer,
  sendChecklistToggle,
  withChecklistState,
  withPromptResponse,
  type AnswerInput,
  type AnswerOutcome,
} from '../lib/question';
import { sameAttachments, withAttachmentUrls, type AttachmentUrls } from '../lib/attachments';
import {
  customContent,
  sameCustomContent,
  sameCustomReaction,
  withCustomAsset,
  type CustomSend,
} from '../lib/custom-media';
import { createLinkPreviewUpdates, linkPreviewFields, sameLinkPreviews } from '../lib/link-previews';
import { reactionKey } from '../lib/reactions';

function stringArraysEqual(a?: string[], b?: string[]): boolean {
  if (a === b) return true;
  if ((a?.length ?? 0) === 0 && (b?.length ?? 0) === 0) return true;
  if (!a || !b || a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) {
    if (a[i] !== b[i]) return false;
  }
  return true;
}

function reactionsEqual(a?: ReactionGroup[], b?: ReactionGroup[]): boolean {
  if (a === b) return true;
  if ((a?.length ?? 0) === 0 && (b?.length ?? 0) === 0) return true;
  if (!a || !b || a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) {
    const ga = a[i]!;
    const gb = b[i]!;
    if (
      ga.emoji !== gb.emoji ||
      ga.count !== gb.count ||
      !stringArraysEqual(ga.users, gb.users) ||
      !sameCustomReaction(ga, gb)
    ) {
      return false;
    }
  }
  return true;
}

function messageEqual(a: Message, b: Message): boolean {
  return (
    a.id === b.id &&
    a.seq === b.seq &&
    a.channel === b.channel &&
    a.from === b.from &&
    a.fromType === b.fromType &&
    a.body === b.body &&
    a.sentAt === b.sentAt &&
    a.threadId === b.threadId &&
    stringArraysEqual(a.mentions, b.mentions) &&
    hasExplicitMentions(a) === hasExplicitMentions(b) &&
    reactionsEqual(a.reactions, b.reactions) &&
    sameCustomContent(a, b) &&
    sameLinkPreviews(a, b) &&
    sameAttachments(a.attachments, b.attachments)
  );
}

function mergeMessages(existing: Message[], fetched: Message[], channel: string): Message[] {
  const existingById = new Map<number, Message>();
  for (const m of existing) {
    if (m.id != null) existingById.set(m.id, m);
  }

  const seenIds = new Set<number>();
  let minFetchedId = Infinity;
  let maxFetchedId = 0;
  const mergedFetched = fetched.map((m) => {
    if (m.id != null) {
      seenIds.add(m.id);
      if (m.id < minFetchedId) minFetchedId = m.id;
      if (m.id > maxFetchedId) maxFetchedId = m.id;
      const prev = existingById.get(m.id);
      if (prev && messageEqual(prev, m)) return prev;
    }
    return m;
  });

  const hasOverlap =
    minFetchedId < Infinity && existing.some((m) => m.id != null && m.id >= minFetchedId);
  const older =
    hasOverlap
      ? existing.filter(
          (m) =>
            m.id != null &&
            !seenIds.has(m.id) &&
            m.id < minFetchedId &&
            (m.channel == null || m.channel === channel),
        )
      : [];

  const trailing = existing.filter(
    (m) =>
      m.id != null &&
      !seenIds.has(m.id) &&
      m.id > maxFetchedId &&
      (m.channel == null || m.channel === channel),
  );

  const combined =
    older.length === 0 && trailing.length === 0
      ? mergedFetched
      : [...older, ...mergedFetched, ...trailing].sort((a, b) => (a.id ?? 0) - (b.id ?? 0));

  if (combined.length === existing.length && combined.every((m, idx) => m === existing[idx])) {
    return existing;
  }
  return combined;
}

/** The latest page plus anything newer already received; unchanged messages keep their identity. */
function latestPage(known: Message[], fetched: Message[], channel: string): Message[] {
  const minFetchedId = Math.min(...fetched.map((m) => m.id ?? Infinity));
  return mergeMessages(
    known.filter((m) => m.id != null && m.id >= minFetchedId),
    fetched,
    channel,
  );
}

/** The list with a page added by ID, oldest first; messages already in the list keep their identity. */
function withPage(list: Message[], page: Message[]): Message[] {
  const known = new Set(list.map((m) => m.id));
  const added = page.filter((m) => m.id == null || (!known.has(m.id) && known.add(m.id)));
  return [...list, ...added].sort((a, b) => (a.id ?? 0) - (b.id ?? 0));
}

function newestIdOf(list: Message[]): number {
  return list.reduce((max, m) => Math.max(max, m.id ?? 0), 0);
}

function toMessage(msg: BroadcastMessage): Message {
  return {
    id: msg.id,
    ...(msg.seq ? { seq: msg.seq } : {}),
    channel: msg.channel,
    from: msg.from,
    fromType: msg.fromType,
    body: msg.body,
    sentAt: msg.sentAt,
    threadId: msg.threadId,
    mentions: msg.mentions,
    ...(hasExplicitMentions(msg) ? { mentionsExplicit: true } : {}),
    ...(msg.attachments?.length ? { attachments: msg.attachments } : {}),
    ...(msg.metadata ? { metadata: msg.metadata } : {}),
    ...(msg.serviceCard ? { serviceCard: msg.serviceCard } : {}),
    ...linkPreviewFields(msg),
    ...customContent(msg),
  };
}

function isDocumentHidden(): boolean {
  return typeof document !== 'undefined' && document.hidden;
}

function nextFrame(run: () => void): void {
  if (typeof requestAnimationFrame === 'function') requestAnimationFrame(run);
  else setTimeout(run, 16);
}

export interface RefreshOptions {
  /** Give way to a deep-link jump and leave the older window it shows alone (focus, reconnect). */
  preserveDetached?: boolean;
  /** Replace the list with the latest page and show its end, unless a jump placed the reader (resume, reconnect). */
  resetToLatest?: boolean;
  /** Wait for this before loading; a reset already holds new messages back meanwhile. */
  after?: Promise<unknown>;
}

/**
 * Message to jump to: `seq` is the per-channel message number (canonical);
 * `messageId` is a legacy global id. A bare number is treated as a global id.
 */
export type MessageJumpTarget = number | { seq?: number; messageId?: number };

function normalizeJumpTarget(target: MessageJumpTarget): { seq?: number; messageId?: number } | null {
  const t = typeof target === 'number' ? { messageId: target } : target;
  const valid = (n?: number) => n != null && Number.isSafeInteger(n) && n > 0;
  if (valid(t?.seq)) return { seq: t.seq };
  if (valid(t?.messageId)) return { messageId: t.messageId };
  return null;
}

/** Whether a message is the given jump target (seq targets match `seq`, legacy targets match `id`). */
export function matchesJumpTarget(m: Message, target: { seq?: number; messageId?: number }): boolean {
  if (target.seq != null) return m.seq === target.seq;
  return target.messageId != null && m.id === target.messageId;
}

export interface SendMessageOptions extends CustomSend {
  /** Where to send; defaults to the active channel. */
  channel?: string;
  /** Finished uploads to attach, in order. */
  attachmentIds?: string[];
  /** Makes sending the message again safe. */
  idempotencyKey?: string;
}

const SEND_BROADCAST_FALLBACK_MS = 150;
const PAGE_SIZE = 50;
/** The most messages paging keeps loaded: past it, the end away from the reader is dropped. */
export const MAX_WINDOW_MESSAGES = 200;

export function createMessageStore(client: SharkfinClient, activeChannel: Accessor<string>) {
  const [messages, writeMessages] = createSignal<Message[]>([]);
  // Plain copy of the list as last written. messages() lags writes until the
  // next flush, so the store's own checks (deep-link target already loaded,
  // sent message already shown) read this instead; it never holds a previous
  // channel's rows after enterChannel() cleared the list.
  let listNow: Message[] = [];
  const previewUpdates = createLinkPreviewUpdates();
  const setMessages = (next: Message[] | ((prev: Message[]) => Message[])): void => {
    writeMessages((prev) => (listNow = previewUpdates.catchUp(typeof next === 'function' ? next(prev) : next)));
  };
  const [hasMore, setHasMore] = createSignal(false);
  // The channel whose first messages have come, or failed to.
  const [loadedChannel, setLoadedChannel] = createSignal('');
  /** The active channel's first messages are on their way: an empty list says nothing yet. */
  const loading = (): boolean => activeChannel() !== loadedChannel();
  const [loadingOlder, setLoadingOlder] = createSignal(false);
  const [loadingNewer, setLoadingNewer] = createSignal(false);
  const [detachedFromTail, setDetachedFromTail] = createSignal(false);
  // An older or newer page, or the jump to the latest one, is loading. One at a time: each may drop
  // the end of the list the other would add to. Unlike the signals, never lags.
  let paging = false;
  // The newest live message left out of the list because it is detached.
  let missedId = 0;
  // Mentions in messages sent from this page that can't read the channel, by
  // message ID. Only the send reply has them, so a reload drops them.
  const [unreadableMentions, setUnreadableMentions] = createSignal<ReadonlyMap<number, string[]>>(new Map());
  const pendingFallbackTimers = new Set<ReturnType<typeof setTimeout>>();
  const inFlightReactions = new Set<string>();
  let fetchSeq = 0;
  // The newest deep-link jump still loading; it never rejects.
  let jumpInFlight: Promise<boolean> | null = null;
  // A jump placed the reader at a message since the tab was last hidden, so a reset must not move them.
  let jumpKept = false;
  // Counts resets, each of which makes pages still loading for the old list stale.
  let resetSeq = 0;
  // Goes up when a reset replaced the list, for the view to show its end.
  const [latestSnapSeq, setLatestSnapSeq] = createSignal(0);
  // New messages not in the list yet: during a reset, or later ones of a burst in this frame.
  let held: Message[] = [];
  let resetsInFlight = 0;
  let burstFrame = false;

  /** Makes pages still loading stale. */
  function cancelPaging(): void {
    resetSeq++;
    paging = false;
    setLoadingOlder(false);
    setLoadingNewer(false);
  }

  /** Shows another part of the channel, to which pages still loading for the old one don't belong. */
  function replaceWindow(next: Message[], more: boolean, detached: boolean): void {
    cancelPaging();
    setMessages(next);
    setHasMore(more);
    setDetachedFromTail(detached);
  }

  /** Changes messages in the list and those held back from it. */
  function updateMessages(update: (prev: Message[]) => Message[]): void {
    held = update(held);
    setMessages(update);
  }

  /** Adds the held messages to the list in one write; returns whether it changed. */
  function showHeld(): boolean {
    const known = new Set(listNow.map((m) => m.id));
    const fresh = held.filter((m) => m.id == null || (!known.has(m.id) && known.add(m.id)));
    held = [];
    if (fresh.length === 0 || detachedFromTail()) return false;
    setMessages((prev) => [...prev, ...fresh]);
    return true;
  }

  /** Shows the first held message at once and the rest of a burst together in the next frame. */
  function showHeldSoon(): void {
    if (resetsInFlight > 0 || burstFrame || !showHeld()) return;
    burstFrame = true;
    nextFrame(() => {
      burstFrame = false;
      showHeldSoon();
    });
  }

  if (typeof document !== 'undefined') {
    const onVisibility = () => {
      if (document.hidden) jumpKept = false;
    };
    document.addEventListener('visibilitychange', onVisibility);
    onCleanup(() => document.removeEventListener('visibilitychange', onVisibility));
  }

  onCleanup(() => {
    for (const timer of pendingFallbackTimers) {
      clearTimeout(timer);
    }
    pendingFallbackTimers.clear();
  });

  // The channel the list currently holds. Switching resets the list and bumps
  // fetchSeq exactly once per switch, whichever of the channel effect below or a
  // deep-link loadAroundMessage notices the new channel first. Solid 2 runs
  // effects in no guaranteed order relative to the UI's deep-link effect, so the
  // switch must not bump fetchSeq again after a jump has started, or it would
  // cancel that jump (#sharkfin#3294).
  let shownChannel = '';
  function enterChannel(ch: string): boolean {
    if (ch === shownChannel) return false;
    shownChannel = ch;
    held = [];
    jumpKept = false;
    missedId = 0;
    replaceWindow([], false, false);
    setLoadedChannel('');
    fetchSeq++;
    return true;
  }

  /** Ends loading(), unless a newer fetch has taken over and will. */
  function firstLoadDone(ch: string, seq: number): void {
    if (ch === shownChannel && seq === fetchSeq) setLoadedChannel(ch);
  }

  // Load the newest page whenever the active channel changes, unless a deep-link
  // jump already entered the channel and is loading the page around its target.
  createEffect(
    () => activeChannel(),
    (ch) => {
      if (!enterChannel(ch) || !ch) return;
      const seq = fetchSeq;
      const reset = resetSeq;
      client
        .history(ch, { limit: PAGE_SIZE })
        .then((fetched) => {
          if (activeChannel() !== ch || seq !== fetchSeq || reset !== resetSeq) return;
          setMessages(fetched);
          setHasMore(fetched.length >= PAGE_SIZE);
        })
        .catch(() => {})
        .finally(() => firstLoadDone(ch, seq));
    },
  );

  // Append incoming messages for the active channel, deduplicating by ID. A hidden tab skips
  // them: becoming visible loads the latest page instead of streaming the backlog (#scope#3147).
  const handler = (raw: unknown) => {
    const msg = raw as BroadcastMessage;
    if (msg.channel !== activeChannel()) return;
    if (detachedFromTail() && resetsInFlight === 0) {
      missedId = Math.max(missedId, msg.id);
      return;
    }
    if (isDocumentHidden() && resetsInFlight === 0) return;
    held.push(toMessage(msg));
    showHeldSoon();
  };
  client.on('message', handler);
  onCleanup(() => client.off('message', handler));

  const onRenamed = (raw: unknown) => {
    const ev = raw as ChannelRenamed;
    updateMessages((prev) =>
      prev.map((m) => (m.channel === ev.oldName ? { ...m, channel: ev.newName } : m)),
    );
  };
  const onPresence = (raw: unknown) => {
    const { username, type } = raw as PresenceUpdate;
    if (!type) return;
    updateMessages((prev) =>
      prev.some((m) => m.from === username && m.fromType !== type)
        ? prev.map((m) => (m.from === username ? { ...m, fromType: type } : m))
        : prev,
    );
  };
  client.on?.('presence', onPresence);
  onCleanup(() => client.off?.('presence', onPresence));

  client.on?.('channel.renamed', onRenamed);
  onCleanup(() => client.off?.('channel.renamed', onRenamed));

  function applyPromptResponse(messageId: number, response: PromptResponse): void {
    updateMessages((prev) => withPromptResponse(prev, messageId, response));
  }
  const onResponded = (raw: unknown) => {
    const ev = raw as AnswerResult;
    if (ev?.response) applyPromptResponse(ev.response.messageId || ev.messageId, ev.response);
  };
  client.on?.('a2ui.responded', onResponded);
  onCleanup(() => client.off?.('a2ui.responded', onResponded));
  client.on?.('a2ui.outcome_updated', onResponded);
  onCleanup(() => client.off?.('a2ui.outcome_updated', onResponded));
  client.on?.('a2ui.withdrawn', onResponded);
  onCleanup(() => client.off?.('a2ui.withdrawn', onResponded));

  function applyChecklistState(messageId: number, state: ChecklistItemState[]): void {
    updateMessages((prev) => withChecklistState(prev, messageId, state));
  }
  const onChecklistUpdated = (raw: unknown) => {
    const ev = raw as ChecklistUpdate;
    if (ev?.messageId && Array.isArray(ev.checklistState)) applyChecklistState(ev.messageId, ev.checklistState);
  };
  const onCardUpdated = (raw: unknown) => {
    const ev = raw as CardUpdated;
    if (ev?.messageId && ev.card) updateMessages((prev) => withCardUpdate(prev, ev));
  };
  const onCustomMedia = (raw: unknown) => {
    const { asset } = raw as CustomMediaUpdated;
    updateMessages((prev) => withCustomAsset(prev, asset));
  };
  client.on?.('custom_media.updated', onCustomMedia);
  onCleanup(() => client.off?.('custom_media.updated', onCustomMedia));
  client.on?.('card.updated', onCardUpdated);
  onCleanup(() => client.off?.('card.updated', onCardUpdated));

  client.on?.('a2ui.checklist_updated', onChecklistUpdated);
  onCleanup(() => client.off?.('a2ui.checklist_updated', onChecklistUpdated));

  /** Ticks or unticks an item of a checklist in this list; see sendChecklistToggle. */
  function toggleChecklist(messageId: number, itemId: string, checked: boolean): Promise<ChecklistUpdate> {
    return sendChecklistToggle(client, messageId, itemId, checked, applyChecklistState, applyPromptResponse);
  }

  /** Answers a question in this list; see sendAnswer. */
  function answerQuestion(messageId: number, answer: AnswerInput): Promise<AnswerOutcome> {
    return sendAnswer(client, activeChannel(), messageId, answer, applyPromptResponse);
  }

  function applyLinkPreviews(messageId: number, update: Pick<MessageLinkPreviewsUpdated, 'linkPreviews' | 'linkPreviewsPending' | 'linkPreviewsRemoved'>): void {
    previewUpdates.note(messageId, update);
    updateMessages((prev) => previewUpdates.update(prev, messageId));
  }
  const onLinkPreviews = (raw: unknown) => {
    const ev = raw as MessageLinkPreviewsUpdated;
    applyLinkPreviews(ev.messageId, ev);
  };
  client.on?.('message.link_previews', onLinkPreviews);
  onCleanup(() => client.off?.('message.link_previews', onLinkPreviews));

  /** Removes the previews of your own message, for everyone and for good. */
  async function removeLinkPreviews(messageId: number): Promise<void> {
    try {
      await client.removeLinkPreviews(messageId);
      applyLinkPreviews(messageId, { linkPreviews: [], linkPreviewsPending: false, linkPreviewsRemoved: true });
    } catch {
      // Non-fatal: they are still there, to try again.
    }
  }

  function applyReactions(messageId: number, reactions: ReactionGroup[]): void {
    updateMessages((prev) => {
      const idx = prev.findIndex((m) => m.id === messageId);
      if (idx === -1) return prev;
      const next = prev.slice();
      next[idx] = { ...prev[idx], reactions };
      return next;
    });
  }

  /** Swaps in fresh signed links; messages without those attachments keep their identity. */
  function applyAttachmentUrls(urls: AttachmentUrls): void {
    updateMessages((prev) => withAttachmentUrls(prev, urls));
  }

  const onReaction = (raw: unknown) => {
    const ev = raw as ReactionEvent;
    if (ev.channel !== activeChannel()) return;
    applyReactions(ev.messageId, ev.reactions ?? []);
  };
  client.on?.('reaction.added', onReaction);
  client.on?.('reaction.removed', onReaction);
  onCleanup(() => {
    client.off?.('reaction.added', onReaction);
    client.off?.('reaction.removed', onReaction);
  });

  /**
   * Reloads the newest page. With `preserveDetached` (focus, reconnect) it gives way to a
   * deep-link jump: clicking a notification focuses the window and starts a jump at once, and
   * the tail must not show up under that jump (#sharkfin#605).
   */
  async function refresh(opts: RefreshOptions = {}): Promise<void> {
    if (!opts.resetToLatest) return loadLatest(opts);
    resetsInFlight++;
    try {
      await loadLatest(opts);
    } finally {
      resetsInFlight--;
      // Whatever the reset did not take in, as when it failed or gave way to a jump.
      showHeldSoon();
    }
  }

  async function loadLatest(opts: RefreshOptions): Promise<void> {
    if (opts.after) await opts.after;
    while (opts.preserveDetached && jumpInFlight) await jumpInFlight;
    const ch = activeChannel();
    if (!ch) return;
    if (opts.preserveDetached && detachedFromTail()) return;
    const seq = fetchSeq;
    const fetched = await client.history(ch, { limit: PAGE_SIZE });
    if (activeChannel() !== ch) return;
    if (seq !== fetchSeq) {
      // A jump (or a channel switch and back) started meanwhile and owns the list now. Catch up
      // after it, in case it failed and left the old list.
      return opts.preserveDetached ? loadLatest(opts) : undefined;
    }
    const wasDetached = detachedFromTail();
    if (opts.preserveDetached && wasDetached) return;
    if (opts.resetToLatest && !jumpKept && !jumpInFlight) {
      showLatest(fetched, ch);
      return;
    }
    let minFetchedId = Infinity;
    for (const m of fetched) {
      if (m.id != null && m.id < minFetchedId) minFetchedId = m.id;
    }
    if (opts.preserveDetached && jumpKept && listNow.length > 0 && !listNow.some((m) => m.id != null && m.id >= minFetchedId)) {
      // More than a page arrived since the jump: the latest page would replace its target.
      setDetachedFromTail(true);
      return;
    }
    if (wasDetached) {
      replaceWindow(fetched, fetched.length >= PAGE_SIZE, false);
      return;
    }
    setDetachedFromTail(false);
    let keptOlder = false;
    setMessages((prev) => {
      keptOlder =
        minFetchedId < Infinity &&
        prev.some((m) => m.id != null && m.id >= minFetchedId) &&
        prev.some((m) => m.id != null && m.id < minFetchedId);
      return mergeMessages(prev, fetched, ch);
    });
    if (!keptOlder) {
      setHasMore(fetched.length >= PAGE_SIZE);
    }
  }

  /** Replaces the list with the latest page and what arrived since, for the view to show its end. */
  function showLatest(fetched: Message[], ch: string): void {
    const newer = held;
    held = [];
    replaceWindow(latestPage([...listNow, ...newer], fetched, ch), fetched.length >= PAGE_SIZE, false);
    setLatestSnapSeq((n) => n + 1);
  }

  /**
   * The reader asked for the end of the channel: gives up any jump or page still loading and shows the
   * latest page. When that fails the list stays as it is.
   */
  async function jumpToLatest(): Promise<void> {
    const ch = activeChannel();
    if (!ch) return;
    jumpKept = false;
    const seq = ++fetchSeq;
    cancelPaging();
    const reset = resetSeq;
    paging = true;
    resetsInFlight++;
    const current = () => activeChannel() === ch && seq === fetchSeq && reset === resetSeq;
    try {
      const fetched = await client.history(ch, { limit: PAGE_SIZE });
      if (current()) showLatest(fetched, ch);
    } catch {
      // Still detached, so the view still offers the jump.
    } finally {
      if (current()) paging = false;
      firstLoadDone(ch, seq);
      resetsInFlight--;
      showHeldSoon();
    }
  }

  async function loadOlder(): Promise<boolean> {
    const ch = activeChannel();
    if (!ch || paging || !hasMore()) return false;
    let oldestId: number | undefined;
    for (const m of listNow) {
      if (m.id != null && (oldestId == null || m.id < oldestId)) {
        oldestId = m.id;
      }
    }
    if (oldestId == null) {
      setHasMore(false);
      return false;
    }

    const seq = fetchSeq;
    const reset = resetSeq;
    paging = true;
    setLoadingOlder(true);
    try {
      const older = await client.history(ch, { before: oldestId, limit: PAGE_SIZE });
      if (activeChannel() !== ch || seq !== fetchSeq || reset !== resetSeq) return false;
      setHasMore(older.length >= PAGE_SIZE);
      if (older.length === 0) return false;
      const merged = withPage(listNow, older);
      setMessages(merged.slice(0, MAX_WINDOW_MESSAGES));
      if (merged.length > MAX_WINDOW_MESSAGES) setDetachedFromTail(true);
      return true;
    } catch {
      return false;
    } finally {
      if (activeChannel() === ch && seq === fetchSeq && reset === resetSeq) {
        paging = false;
        setLoadingOlder(false);
      }
    }
  }

  /** Adds the page after the newest message of a detached list; at the end of the channel it is live again. */
  async function loadNewer(): Promise<boolean> {
    const ch = activeChannel();
    if (!ch || paging || !detachedFromTail()) return false;
    let newestId = newestIdOf(listNow);
    if (!newestId) return false;

    const seq = fetchSeq;
    const reset = resetSeq;
    const current = () => activeChannel() === ch && seq === fetchSeq && reset === resetSeq;
    paging = true;
    setLoadingNewer(true);
    let added = false;
    try {
      for (let again = false; ; again = true) {
        const newer = await client.history(ch, { after: newestId, limit: PAGE_SIZE });
        if (!current()) return false;
        if (newer.length > 0) {
          const merged = withPage(listNow, newer);
          setMessages(merged.slice(-MAX_WINDOW_MESSAGES));
          if (merged.length > MAX_WINDOW_MESSAGES) setHasMore(true);
          newestId = newestIdOf(merged);
          added = true;
        }
        if (newer.length >= PAGE_SIZE) return true;
        // A live message left out while the last page loaded is not in it: get it before the list
        // goes live. One the server doesn't return the second time is gone.
        if (missedId > newestId && !(again && newer.length === 0)) continue;
        setDetachedFromTail(false);
        return added;
      }
    } catch {
      return added;
    } finally {
      if (current()) {
        paging = false;
        setLoadingNewer(false);
      }
    }
  }

  const isReceived = (id: number) => listNow.some((m) => m.id === id) || held.some((m) => m.id === id);

  /** Sends to `opts.channel`, or else the active channel, and returns the message's ID. The body may be empty only with attachments. */
  async function sendMessage(body: string, opts?: SendMessageOptions): Promise<number | undefined> {
    const ch = opts?.channel ?? activeChannel();
    if (!ch) return undefined;
    const attachmentIds = opts?.attachmentIds ?? [];
    if (!body.trim() && attachmentIds.length === 0) throw new Error('A message needs text or an attachment.');
    const sendOpts = {
      ...(attachmentIds.length > 0 ? { attachmentIds } : {}),
      ...(opts?.idempotencyKey ? { idempotencyKey: opts.idempotencyKey } : {}),
      ...(opts?.customEmojiSpans?.length ? { customEmojiSpans: opts.customEmojiSpans } : {}),
      ...(opts?.stickerId ? { stickerId: opts.stickerId } : {}),
    };
    const { id: msgId, unreadableMentions: unreadable } = await (Object.keys(sendOpts).length > 0
      ? client.sendMessageResult(ch, body, sendOpts)
      : client.sendMessageResult(ch, body));
    if (unreadable?.length) setUnreadableMentions((prev) => new Map(prev).set(msgId, unreadable));
    if (typeof msgId === 'number' && !isReceived(msgId)) {
      const timer = setTimeout(() => {
        pendingFallbackTimers.delete(timer);
        if (activeChannel() === ch && !isReceived(msgId)) {
          refresh().catch(() => {});
        }
      }, SEND_BROADCAST_FALLBACK_MS);
      pendingFallbackTimers.add(timer);
    }
    return msgId;
  }

  function loadAroundMessage(rawTarget: MessageJumpTarget): Promise<boolean> {
    const jump = runJump(rawTarget)
      .then((found) => {
        if (found) noteJump();
        return found;
      })
      .finally(() => {
        if (jumpInFlight === jump) jumpInFlight = null;
      });
    jumpInFlight = jump;
    return jump;
  }

  /** The reader was taken to a message, so a resume or reconnect must leave them there. */
  function noteJump(): void {
    jumpKept = true;
  }

  async function runJump(rawTarget: MessageJumpTarget): Promise<boolean> {
    const ch = activeChannel();
    const target = normalizeJumpTarget(rawTarget);
    if (!ch || !target) return false;
    const isTarget = (m: Message) => matchesJumpTarget(m, target);
    // A jump that arrives before the channel effect saw the switch enters the
    // channel itself; the list it would check still belongs to the old channel.
    const entered = enterChannel(ch);
    if (!entered && listNow.some(isTarget)) return true;
    const seq = ++fetchSeq;
    // A page load superseded by this jump will not clear its own flag.
    cancelPaging();
    try {
      const [beforeAndAt, after] = await Promise.all([
        client.history(
          ch,
          target.seq != null
            ? { beforeSeq: target.seq + 1, limit: 25 }
            : { before: target.messageId! + 1, limit: 25 },
        ),
        client.history(
          ch,
          target.seq != null ? { afterSeq: target.seq, limit: 25 } : { after: target.messageId!, limit: 25 },
        ),
      ]);
      if (activeChannel() !== ch || seq !== fetchSeq) return false;
      const byId = new Map<number, Message>();
      const unkeyed: Message[] = [];
      for (const m of [...beforeAndAt, ...after]) {
        if (m.id != null) {
          byId.set(m.id, m);
        } else {
          unkeyed.push(m);
        }
      }
      const merged = [...byId.values(), ...unkeyed].sort((a, b) => (a.id ?? 0) - (b.id ?? 0));
      if (merged.length > 0) {
        replaceWindow(merged, beforeAndAt.length >= 25, after.length >= 25);
        return merged.some(isTarget);
      }
      const fallback = await client.history(ch, { limit: PAGE_SIZE });
      if (activeChannel() !== ch || seq !== fetchSeq) return false;
      replaceWindow(fallback, fallback.length >= PAGE_SIZE, false);
      return fallback.some(isTarget);
    } catch {
      // This jump superseded the normal channel load, so an empty view here
      // would stay blank. Load the tail instead.
      if (activeChannel() !== ch || seq !== fetchSeq || listNow.length > 0) return false;
      try {
        const tail = await client.history(ch, { limit: PAGE_SIZE });
        if (activeChannel() !== ch || seq !== fetchSeq) return false;
        replaceWindow(tail, tail.length >= PAGE_SIZE, false);
        return tail.some(isTarget);
      } catch {
        return false;
      }
    } finally {
      firstLoadDone(ch, seq);
    }
  }

  async function toggleReaction(messageId: number, emoji: ReactionSelector): Promise<void> {
    const ch = activeChannel();
    const selector = typeof emoji === 'string' ? emoji.trim() : emoji;
    if (!ch || !Number.isFinite(messageId) || messageId <= 0 || !reactionKey(selector)) return;
    const key = `${messageId}:${reactionKey(selector)}`;
    if (inFlightReactions.has(key)) return;
    inFlightReactions.add(key);
    try {
      const res = await client.toggleReaction(messageId, selector);
      if (activeChannel() !== ch) return;
      if (res?.reactions) {
        applyReactions(res.messageId ?? messageId, res.reactions);
      }
    } catch {
      // Non-fatal; keep authoritative server state without stuck toggles.
    } finally {
      inFlightReactions.delete(key);
    }
  }

  return {
    messages,
    loading,
    hasMore,
    loadingOlder,
    loadingNewer,
    detachedFromTail,
    unreadableMentions,
    sendMessage,
    refresh,
    loadOlder,
    loadNewer,
    jumpToLatest,
    loadAroundMessage,
    noteJump,
    latestSnapSeq,
    toggleReaction,
    removeLinkPreviews,
    answerQuestion,
    toggleChecklist,
    applyAttachmentUrls,
  };
}
