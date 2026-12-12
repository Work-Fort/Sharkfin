// SPDX-License-Identifier: Apache-2.0
import { createSignal, createEffect, onCleanup, type Accessor } from 'solid-js';
import type {
  SharkfinClient,
  Message,
  BroadcastMessage,
  ChannelRenamed,
  ReactionEvent,
  ReactionGroup,
} from '@workfort/sharkfin-client';

function mergeMessages(existing: Message[], fetched: Message[], channel: string): Message[] {
  const seenIds = new Set<number>();
  let maxFetchedId = 0;
  for (const m of fetched) {
    if (m.id != null) {
      seenIds.add(m.id);
      if (m.id > maxFetchedId) maxFetchedId = m.id;
    }
  }
  const trailing = existing.filter(
    (m) =>
      m.id != null &&
      !seenIds.has(m.id) &&
      m.id > maxFetchedId &&
      (m.channel == null || m.channel === channel),
  );
  if (trailing.length === 0) return fetched;
  return [...fetched, ...trailing].sort((a, b) => (a.id ?? 0) - (b.id ?? 0));
}

const SEND_BROADCAST_FALLBACK_MS = 150;
const PAGE_SIZE = 50;

export function createMessageStore(client: SharkfinClient, activeChannel: Accessor<string>) {
  const [messages, setMessages] = createSignal<Message[]>([]);
  const [hasMore, setHasMore] = createSignal(false);
  const [loadingOlder, setLoadingOlder] = createSignal(false);
  const [detachedFromTail, setDetachedFromTail] = createSignal(false);
  const pendingFallbackTimers = new Set<ReturnType<typeof setTimeout>>();
  const inFlightReactions = new Set<string>();
  let fetchSeq = 0;

  onCleanup(() => {
    for (const timer of pendingFallbackTimers) {
      clearTimeout(timer);
    }
    pendingFallbackTimers.clear();
  });

  // Refetch history whenever active channel changes.
  createEffect(() => {
    const ch = activeChannel();
    setMessages([]);
    setHasMore(false);
    setLoadingOlder(false);
    setDetachedFromTail(false);
    if (!ch) return;
    const seq = ++fetchSeq;
    client
      .history(ch, { limit: PAGE_SIZE })
      .then((fetched) => {
        if (activeChannel() !== ch || seq !== fetchSeq) return;
        setMessages(fetched);
        setHasMore(fetched.length >= PAGE_SIZE);
      })
      .catch(() => {});
  });

  // Append incoming messages for the active channel, deduplicating by ID.
  const handler = (raw: unknown) => {
    const msg = raw as BroadcastMessage;
    if (msg.channel === activeChannel() && !detachedFromTail()) {
      setMessages((prev) => {
        if (msg.id != null && prev.some((m) => m.id === msg.id)) return prev;
        return [
          ...prev,
          {
            id: msg.id,
            channel: msg.channel,
            from: msg.from,
            fromType: msg.fromType,
            body: msg.body,
            sentAt: msg.sentAt,
            threadId: msg.threadId,
            mentions: msg.mentions,
          },
        ];
      });
    }
  };
  client.on('message', handler);
  onCleanup(() => client.off('message', handler));

  const onRenamed = (raw: unknown) => {
    const ev = raw as ChannelRenamed;
    setMessages((prev) =>
      prev.map((m) => (m.channel === ev.oldName ? { ...m, channel: ev.newName } : m)),
    );
  };
  client.on?.('channel.renamed', onRenamed);
  onCleanup(() => client.off?.('channel.renamed', onRenamed));

  function applyReactions(messageId: number, reactions: ReactionGroup[]): void {
    setMessages((prev) => {
      const idx = prev.findIndex((m) => m.id === messageId);
      if (idx === -1) return prev;
      const next = prev.slice();
      next[idx] = { ...prev[idx], reactions };
      return next;
    });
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

  async function refresh(): Promise<void> {
    const ch = activeChannel();
    if (!ch) return;
    const fetched = await client.history(ch, { limit: PAGE_SIZE });
    if (activeChannel() !== ch) return;
    const wasDetached = detachedFromTail();
    setDetachedFromTail(false);
    setHasMore(fetched.length >= PAGE_SIZE);
    setMessages((prev) => (wasDetached ? fetched : mergeMessages(prev, fetched, ch)));
  }

  async function loadOlder(): Promise<boolean> {
    const ch = activeChannel();
    if (!ch || loadingOlder() || !hasMore()) return false;
    let oldestId: number | undefined;
    for (const m of messages()) {
      if (m.id != null && (oldestId == null || m.id < oldestId)) {
        oldestId = m.id;
      }
    }
    if (oldestId == null) {
      setHasMore(false);
      return false;
    }

    const seq = fetchSeq;
    setLoadingOlder(true);
    try {
      const older = await client.history(ch, { before: oldestId, limit: PAGE_SIZE });
      if (activeChannel() !== ch || seq !== fetchSeq) return false;
      setHasMore(older.length >= PAGE_SIZE);
      if (older.length === 0) return false;
      setMessages((prev) => {
        const byId = new Map<number, Message>();
        const unkeyed: Message[] = [];
        for (const m of [...older, ...prev]) {
          if (m.id != null) {
            byId.set(m.id, m);
          } else {
            unkeyed.push(m);
          }
        }
        return [...byId.values(), ...unkeyed].sort((a, b) => (a.id ?? 0) - (b.id ?? 0));
      });
      return true;
    } catch {
      return false;
    } finally {
      if (activeChannel() === ch && seq === fetchSeq) {
        setLoadingOlder(false);
      }
    }
  }

  async function sendMessage(body: string): Promise<void> {
    const ch = activeChannel();
    if (!ch) return;
    const msgId = await client.sendMessage(ch, body);
    if (typeof msgId === 'number' && !messages().some((m) => m.id === msgId)) {
      const timer = setTimeout(() => {
        pendingFallbackTimers.delete(timer);
        if (activeChannel() === ch && !messages().some((m) => m.id === msgId)) {
          refresh().catch(() => {});
        }
      }, SEND_BROADCAST_FALLBACK_MS);
      pendingFallbackTimers.add(timer);
    }
  }

  async function loadAroundMessage(messageId: number): Promise<void> {
    const ch = activeChannel();
    if (!ch || !Number.isFinite(messageId) || messageId <= 0) return;
    if (messages().some((m) => m.id === messageId)) return;
    const seq = ++fetchSeq;
    try {
      const [beforeAndAt, after] = await Promise.all([
        client.history(ch, { before: messageId + 1, limit: 25 }),
        client.history(ch, { after: messageId, limit: 25 }),
      ]);
      if (activeChannel() !== ch || seq !== fetchSeq) return;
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
        setMessages(merged);
        setHasMore(beforeAndAt.length >= 25);
        setDetachedFromTail(after.length >= 25);
        return;
      }
      const fallback = await client.history(ch, { limit: PAGE_SIZE });
      if (activeChannel() !== ch || seq !== fetchSeq) return;
      setMessages(fallback);
      setHasMore(fallback.length >= PAGE_SIZE);
      setDetachedFromTail(false);
    } catch {
      // Ignore transient errors when deep-linking to history.
    }
  }

  async function toggleReaction(messageId: number, emoji: string): Promise<void> {
    const ch = activeChannel();
    const trimmed = emoji.trim();
    if (!ch || !Number.isFinite(messageId) || messageId <= 0 || !trimmed) return;
    const key = `${messageId}:${trimmed}`;
    if (inFlightReactions.has(key)) return;
    inFlightReactions.add(key);
    try {
      const res = await client.toggleReaction(messageId, trimmed);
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
    hasMore,
    loadingOlder,
    detachedFromTail,
    sendMessage,
    refresh,
    loadOlder,
    loadAroundMessage,
    toggleReaction,
  };
}
