// SPDX-License-Identifier: Apache-2.0
import { createSignal, createEffect, onCleanup, type Accessor } from 'solid-js';
import type { SharkfinClient, UnreadCount, BroadcastMessage, ChannelRenamed } from '@workfort/sharkfin-client';

function isDocumentVisible(): boolean {
  return typeof document === 'undefined' || !document.hidden;
}

export function createUnreadStore(
  client: SharkfinClient,
  activeChannel: Accessor<string>,
  isMember?: (channel: string) => boolean,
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

  // Advance cursor when visible on active channel; otherwise increment unread count.
  const handler = (raw: unknown) => {
    const msg = raw as BroadcastMessage;
    const ch = activeChannel();
    if (msg.channel === ch && isDocumentVisible()) {
      if (!isMember || isMember(ch)) {
        client.markRead(ch, msg.id).catch(() => {});
      }
      return;
    }
    setUnreads((prev) => {
      const exists = prev.some((u) => u.channel === msg.channel);
      if (!exists) {
        return [
          ...prev,
          {
            channel: msg.channel,
            type: msg.channelType || 'channel',
            unreadCount: 1,
            mentionCount: 0,
          },
        ];
      }
      return prev.map((u) =>
        u.channel === msg.channel
          ? { ...u, unreadCount: u.unreadCount + 1 }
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

  return { unreads, totalUnread, setUnreads };
}
