// SPDX-License-Identifier: Apache-2.0
import { createSignal, createEffect, onCleanup, type Accessor } from 'solid-js';
import type { SharkfinClient, Message, BroadcastMessage, ChannelRenamed } from '@workfort/sharkfin-client';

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

export function createMessageStore(client: SharkfinClient, activeChannel: Accessor<string>) {
  const [messages, setMessages] = createSignal<Message[]>([]);
  const pendingFallbackTimers = new Set<ReturnType<typeof setTimeout>>();

  onCleanup(() => {
    for (const timer of pendingFallbackTimers) {
      clearTimeout(timer);
    }
    pendingFallbackTimers.clear();
  });

  // Refetch history whenever active channel changes.
  createEffect(() => {
    const ch = activeChannel();
    if (!ch) return;
    client
      .history(ch, { limit: 50 })
      .then((fetched) => {
        if (activeChannel() !== ch) return;
        setMessages(fetched);
      })
      .catch(() => {});
  });

  // Append incoming messages for the active channel, deduplicating by ID.
  const handler = (raw: unknown) => {
    const msg = raw as BroadcastMessage;
    if (msg.channel === activeChannel()) {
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

  async function refresh(): Promise<void> {
    const ch = activeChannel();
    if (!ch) return;
    const fetched = await client.history(ch, { limit: 50 });
    if (activeChannel() !== ch) return;
    setMessages((prev) => mergeMessages(prev, fetched, ch));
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

  return { messages, sendMessage, refresh };
}
