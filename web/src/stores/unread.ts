// SPDX-License-Identifier: Apache-2.0
import { createSignal, createEffect, onCleanup, type Accessor } from 'solid-js';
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

  client.unreadCounts().then((counts) => {
    const ch = activeChannel();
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
  };
  client.on?.('channel.renamed', onRenamed);
  onCleanup(() => client.off?.('channel.renamed', onRenamed));

  // Mark read and reset counts when switching channels while visible.
  createEffect(() => {
    const ch = activeChannel();
    if (!ch || !isDocumentVisible()) return;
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

  return { unreads, totalUnread, totalMentions, setUnreads };
}
