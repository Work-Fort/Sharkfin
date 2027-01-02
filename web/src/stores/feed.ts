// SPDX-License-Identifier: Apache-2.0
import { createEffect, createSignal, onCleanup, type Accessor } from 'solid-js';
import type {
  SharkfinClient,
  BroadcastMessage,
  ChannelRenamed,
  FeedMessage,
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
import { withAttachmentUrls, type AttachmentUrls } from '../lib/attachments';
import { customContent, withCustomAsset } from '../lib/custom-media';
import { createLinkPreviewUpdates, linkPreviewFields } from '../lib/link-previews';
import { reactionKey } from '../lib/reactions';
import { isMentioningUser } from './unread';

export type FeedFilter = 'all' | 'mentions';

const PAGE_SIZE = 50;

interface FeedStoreOptions {
  /** True while the Latest feed view is shown; loads the first page on activation. */
  active: Accessor<boolean>;
  /** Whether live messages from this channel belong in the feed (joined, non-archived). */
  isFeedChannel: (channel: string) => boolean;
  currentUsername?: Accessor<string>;
}

/**
 * Latest feed: a read-only, chronological view across joined, non-archived
 * channels (DMs excluded). It never marks anything read.
 */
export function createFeedStore(client: SharkfinClient, opts: FeedStoreOptions) {
  const [messages, writeMessages] = createSignal<FeedMessage[]>([]);
  const previewUpdates = createLinkPreviewUpdates();
  const setMessages = (next: FeedMessage[] | ((prev: FeedMessage[]) => FeedMessage[])): void => {
    writeMessages((prev) => previewUpdates.catchUp(typeof next === 'function' ? next(prev) : next));
  };
  const [filter, setFilterSignal] = createSignal<FeedFilter>('all');
  // Plain copy of the filter for loads and live messages: reads of filter() lag
  // the write in setFilter until the next flush, and loads also start from
  // effect callbacks, where a signal read would not be tracked anyway.
  let mode: FeedFilter = 'all';
  const [hasMore, setHasMore] = createSignal(false);
  const [loading, setLoading] = createSignal(false);
  const [loadingOlder, setLoadingOlder] = createSignal(false);
  // Bumped per (re)load so stale replies from a previous filter are dropped.
  let generation = 0;

  async function loadInitial(): Promise<void> {
    const gen = ++generation;
    setLoading(true);
    setLoadingOlder(false);
    try {
      const res = await client.feed({ limit: PAGE_SIZE, mentionsOnly: mode === 'mentions' });
      if (gen !== generation) return;
      setMessages(res.messages);
      setHasMore(res.hasMore);
    } catch {
      // Non-fatal; keep the current page.
    } finally {
      if (gen === generation) setLoading(false);
    }
  }

  /** Re-fetch the newest page (reconnect / resume), keeping the filter. */
  function refresh(): Promise<void> {
    return loadInitial();
  }

  async function loadOlder(): Promise<boolean> {
    const oldest = messages()[0];
    if (!hasMore() || loadingOlder() || oldest?.id == null) return false;
    const gen = generation;
    setLoadingOlder(true);
    try {
      const res = await client.feed({
        beforeId: oldest.id,
        limit: PAGE_SIZE,
        mentionsOnly: mode === 'mentions',
      });
      if (gen !== generation) return false;
      const known = new Set(messages().map((m) => m.id));
      const older = res.messages.filter((m) => !known.has(m.id));
      setHasMore(res.hasMore && res.messages.length > 0);
      if (older.length === 0) return false;
      setMessages((prev) => [...older, ...prev]);
      return true;
    } catch {
      return false;
    } finally {
      if (gen === generation) setLoadingOlder(false);
    }
  }

  function setFilter(next: FeedFilter): void {
    if (next === mode) return;
    mode = next;
    setFilterSignal(next);
    setMessages([]);
    setHasMore(false);
    if (opts.active()) void loadInitial();
  }

  createEffect(
    () => opts.active(),
    (active) => {
      if (active) void loadInitial();
    },
  );

  const onMessage = (raw: unknown) => {
    const msg = raw as BroadcastMessage;
    if (msg.id == null || msg.channelType === 'dm' || !opts.isFeedChannel(msg.channel)) return;
    if (mode === 'mentions' && !isMentioningUser(msg, opts.currentUsername?.() ?? '')) return;
    setMessages((prev) => {
      if (prev.some((m) => m.id === msg.id)) return prev;
      return [
        ...prev,
        {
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
          attachments: msg.attachments,
          ...(msg.metadata ? { metadata: msg.metadata } : {}),
          ...(msg.serviceCard ? { serviceCard: msg.serviceCard } : {}),
          ...linkPreviewFields(msg),
          ...customContent(msg),
        },
      ];
    });
  };

  function applyPromptResponse(messageId: number, response: PromptResponse): void {
    setMessages((prev) => withPromptResponse(prev, messageId, response));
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
    setMessages((prev) => withChecklistState(prev, messageId, state));
  }
  const onChecklistUpdated = (raw: unknown) => {
    const ev = raw as ChecklistUpdate;
    if (ev?.messageId && Array.isArray(ev.checklistState)) applyChecklistState(ev.messageId, ev.checklistState);
  };
  const onCardUpdated = (raw: unknown) => {
    const ev = raw as CardUpdated;
    if (ev?.messageId && ev.card) setMessages((prev) => withCardUpdate(prev, ev));
  };
  const onCustomMedia = (raw: unknown) => {
    const { asset } = raw as CustomMediaUpdated;
    setMessages((prev) => withCustomAsset(prev, asset));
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
    return sendAnswer(client, messages().find((m) => m.id === messageId)?.channel, messageId, answer, applyPromptResponse);
  }

  function applyLinkPreviews(messageId: number, update: Pick<MessageLinkPreviewsUpdated, 'linkPreviews' | 'linkPreviewsPending' | 'linkPreviewsRemoved'>): void {
    previewUpdates.note(messageId, update);
    setMessages((prev) => previewUpdates.update(prev, messageId));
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
    setMessages((prev) => {
      const idx = prev.findIndex((m) => m.id === messageId);
      if (idx === -1) return prev;
      const next = prev.slice();
      next[idx] = { ...prev[idx], reactions };
      return next;
    });
  }

  /** Swaps in fresh signed links; messages without those attachments keep their identity. */
  function applyAttachmentUrls(urls: AttachmentUrls): void {
    setMessages((prev) => withAttachmentUrls(prev, urls));
  }

  const onReaction = (raw: unknown) => {
    const ev = raw as ReactionEvent;
    applyReactions(ev.messageId, ev.reactions ?? []);
  };

  const onRenamed = (raw: unknown) => {
    const ev = raw as ChannelRenamed;
    setMessages((prev) =>
      prev.some((m) => m.channel === ev.oldName)
        ? prev.map((m) => (m.channel === ev.oldName ? { ...m, channel: ev.newName } : m))
        : prev,
    );
  };

  const onPresence = (raw: unknown) => {
    const { username, type } = raw as PresenceUpdate;
    if (!type) return;
    setMessages((prev) =>
      prev.some((m) => m.from === username && m.fromType !== type)
        ? prev.map((m) => (m.from === username ? { ...m, fromType: type } : m))
        : prev,
    );
  };
  client.on?.('presence', onPresence);
  onCleanup(() => client.off?.('presence', onPresence));

  client.on('message', onMessage);
  client.on?.('reaction.added', onReaction);
  client.on?.('reaction.removed', onReaction);
  client.on?.('channel.renamed', onRenamed);
  onCleanup(() => {
    client.off('message', onMessage);
    client.off?.('reaction.added', onReaction);
    client.off?.('reaction.removed', onReaction);
    client.off?.('channel.renamed', onRenamed);
  });

  const inFlightReactions = new Set<string>();
  async function toggleReaction(messageId: number, emoji: ReactionSelector): Promise<void> {
    const selector = typeof emoji === 'string' ? emoji.trim() : emoji;
    if (!Number.isFinite(messageId) || messageId <= 0 || !reactionKey(selector)) return;
    const key = `${messageId}:${reactionKey(selector)}`;
    if (inFlightReactions.has(key)) return;
    inFlightReactions.add(key);
    try {
      const res = await client.toggleReaction(messageId, selector);
      if (res?.reactions) applyReactions(res.messageId ?? messageId, res.reactions);
    } catch {
      // Non-fatal.
    } finally {
      inFlightReactions.delete(key);
    }
  }

  return {
    messages,
    filter,
    setFilter,
    hasMore,
    loading,
    loadingOlder,
    loadInitial,
    loadOlder,
    refresh,
    toggleReaction,
    removeLinkPreviews,
    answerQuestion,
    toggleChecklist,
    applyAttachmentUrls,
  };
}
