// SPDX-License-Identifier: Apache-2.0
import { createSignal, createEffect, onCleanup, untrack, type Accessor } from 'solid-js';
import type { SharkfinClient, UnreadCount, BroadcastMessage, ChannelRenamed } from '@workfort/sharkfin-client';

function isDocumentVisible(): boolean {
  return typeof document === 'undefined' || !document.hidden;
}

function isMentioningUser(msg: BroadcastMessage, username: string): boolean {
  if (!username || msg.from === username) return false;
  if (Array.isArray(msg.mentions) && msg.mentions.includes(username)) return true;
  if (!msg.body) return false;
  const escaped = username.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const re = new RegExp(`(?:^|[\\s(\\[{"'])@${escaped}(?=$|[^a-zA-Z0-9_-])`);
  return re.test(msg.body);
}

export function createUnreadStore(
  client: SharkfinClient,
  activeChannel: Accessor<string>,
  isMember?: (channel: string) => boolean,
  currentUsername?: Accessor<string>,
) {
  const [unreads, setUnreads] = createSignal<UnreadCount[]>([]);
  const [entryUnread, setEntryUnread] = createSignal<{ channel: string; count: number } | null>(null);

  function markChannelRead(ch: string): void {
    if (!ch) return;
    if (!isMember || isMember(ch)) {
      client.markRead(ch).catch(() => {});
    }
    setUnreads((prev) =>
      prev.map((u) =>
        u.channel === ch ? { ...u, unreadCount: 0, mentionCount: 0 } : u,
      ),
    );
    setEntryUnread((cur) => (cur?.channel === ch ? null : cur));
  }

  const MARK_ALL_BATCH = 8;

  // Shift+Escape: clear every unread member channel/DM and advance server cursors.
  async function markAllRead(): Promise<void> {
    const targets = unreads()
      .filter((u) => (u.unreadCount > 0 || u.mentionCount > 0) && (!isMember || isMember(u.channel)))
      .map((u) => u.channel);
    if (targets.length === 0) return;
    const set = new Set(targets);
    setUnreads((prev) =>
      prev.map((u) => (set.has(u.channel) ? { ...u, unreadCount: 0, mentionCount: 0 } : u)),
    );
    setEntryUnread(null);
    for (let i = 0; i < targets.length; i += MARK_ALL_BATCH) {
      await Promise.all(
        targets.slice(i, i + MARK_ALL_BATCH).map((ch) => client.markRead(ch).catch(() => {})),
      );
    }
  }

  client.unreadCounts().then((counts) => {
    const ch = activeChannel();
    if (ch && isDocumentVisible()) {
      const activeEntry = counts.find((u) => u.channel === ch);
      if (activeEntry && activeEntry.unreadCount > 0) {
        setEntryUnread({ channel: ch, count: activeEntry.unreadCount });
      }
    }
    setUnreads(
      ch && isDocumentVisible()
        ? counts.map((u) =>
            u.channel === ch ? { ...u, unreadCount: 0, mentionCount: 0 } : u,
          )
        : counts,
    );
  }).catch(() => {});

  // Advance cursor when visible on active channel; otherwise increment unread/mention counts.
  const handler = (raw: unknown) => {
    const msg = raw as BroadcastMessage;
    const ch = activeChannel();
    const me = currentUsername?.() ?? '';
    if (me && msg.from === me) return;
    if (msg.channel === ch && isDocumentVisible()) {
      if (!isMember || isMember(ch)) {
        client.markRead(ch, msg.id).catch(() => {});
      }
      return;
    }
    const mentioned = isMentioningUser(msg, me);
    setUnreads((prev) => {
      const exists = prev.some((u) => u.channel === msg.channel);
      if (!exists) {
        return [
          ...prev,
          {
            channel: msg.channel,
            type: msg.channelType || 'channel',
            unreadCount: 1,
            mentionCount: mentioned ? 1 : 0,
          },
        ];
      }
      return prev.map((u) =>
        u.channel === msg.channel
          ? {
              ...u,
              unreadCount: u.unreadCount + 1,
              mentionCount: u.mentionCount + (mentioned ? 1 : 0),
            }
          : u,
      );
    });
  };
  client.on('message', handler);
  onCleanup(() => client.off('message', handler));

  const onRenamed = (raw: unknown) => {
    const ev = raw as ChannelRenamed;
    setUnreads((prev) =>
      prev.map((u) => (u.channel === ev.oldName ? { ...u, channel: ev.newName } : u)),
    );
    setEntryUnread((cur) =>
      cur && cur.channel === ev.oldName ? { ...cur, channel: ev.newName } : cur,
    );
  };
  client.on?.('channel.renamed', onRenamed);
  onCleanup(() => client.off?.('channel.renamed', onRenamed));

  // Mark read and reset counts when switching channels while visible.
  createEffect(() => {
    const ch = activeChannel();
    if (!ch) {
      setEntryUnread(null);
      return;
    }
    if (!isDocumentVisible()) return;
    const prevCount = untrack(() => unreads()).find((u) => u.channel === ch)?.unreadCount ?? 0;
    setEntryUnread(prevCount > 0 ? { channel: ch, count: prevCount } : null);
    if (!isMember || isMember(ch)) {
      client.markRead(ch).catch(() => {});
    }
    setUnreads((prev) =>
      prev.map((u) =>
        u.channel === ch ? { ...u, unreadCount: 0, mentionCount: 0 } : u,
      ),
    );
  });

  const totalUnread = () => unreads().reduce((sum, u) => sum + u.unreadCount, 0);
  const totalMentions = () => unreads().reduce((sum, u) => sum + u.mentionCount, 0);

  return { unreads, totalUnread, totalMentions, setUnreads, entryUnread, markChannelRead, markAllRead };
}
