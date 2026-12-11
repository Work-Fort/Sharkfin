// SPDX-License-Identifier: Apache-2.0
import { createSignal, createEffect, onCleanup, type Accessor } from 'solid-js';
import type { SharkfinClient, UnreadCount, BroadcastMessage } from '@workfort/sharkfin-client';

export function createUnreadStore(
  client: SharkfinClient,
  activeChannel: Accessor<string>,
  isMember?: (channel: string) => boolean,
) {
  const [unreads, setUnreads] = createSignal<UnreadCount[]>([]);

  client.unreadCounts().then((counts) => {
    const ch = activeChannel();
    setUnreads(
      ch
        ? counts.map((u) =>
            u.channel === ch ? { ...u, unreadCount: 0, mentionCount: 0 } : u,
          )
        : counts,
    );
  }).catch(() => {});

  // Increment count for messages arriving in non-active channels.
  const handler = (raw: unknown) => {
    const msg = raw as BroadcastMessage;
    if (msg.channel !== activeChannel()) {
      setUnreads((prev) =>
        prev.map((u) =>
          u.channel === msg.channel
            ? { ...u, unreadCount: u.unreadCount + 1 }
            : u,
        ),
      );
    }
  };
  client.on('message', handler);
  onCleanup(() => client.off('message', handler));

  // Mark read and reset counts when switching channels.
  createEffect(() => {
    const ch = activeChannel();
    if (!ch) return;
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
