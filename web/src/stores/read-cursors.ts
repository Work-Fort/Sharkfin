// SPDX-License-Identifier: Apache-2.0
import { createSignal, createEffect, onCleanup, type Accessor } from 'solid-js';
import type {
  SharkfinClient,
  ReadCursor,
  ReadCursorUpdated,
  ChannelRenamed,
} from '@workfort/sharkfin-client';

export function createReadCursorStore(
  client: SharkfinClient,
  activeChannel: Accessor<string>,
) {
  const [cursors, setCursors] = createSignal<ReadCursor[]>([]);

  function fetchFor(ch: string): Promise<void> {
    if (!ch || typeof client.readCursors !== 'function') {
      setCursors([]);
      return Promise.resolve();
    }
    return client
      .readCursors(ch)
      .then((res) => {
        if (activeChannel() !== ch) return;
        setCursors(res?.cursors ?? []);
      })
      .catch(() => {
        if (activeChannel() === ch) setCursors([]);
      });
  }

  createEffect(
    () => activeChannel(),
    (ch) => {
      if (!ch) {
        setCursors([]);
        return;
      }
      void fetchFor(ch);
    },
  );

  const onCursorUpdated = (raw: unknown) => {
    const ev = raw as ReadCursorUpdated;
    if (ev.channel !== activeChannel()) return;
    setCursors((prev) => {
      const existing = prev.find((c) => c.username === ev.username);
      if (existing) {
        return prev.map((c) =>
          c.username === ev.username && ev.lastReadMessageId > c.lastReadMessageId
            ? {
                ...c,
                lastReadMessageId: ev.lastReadMessageId,
                updatedAt: ev.updatedAt ?? c.updatedAt,
                type: ev.type ?? c.type,
              }
            : c,
        );
      }
      return [
        ...prev,
        {
          username: ev.username,
          type: ev.type ?? 'user',
          lastReadMessageId: ev.lastReadMessageId,
          updatedAt: ev.updatedAt,
        },
      ];
    });
  };
  client.on?.('read_cursor.updated', onCursorUpdated);
  onCleanup(() => client.off?.('read_cursor.updated', onCursorUpdated));

  const onChannelRenamed = (raw: unknown) => {
    const ev = raw as ChannelRenamed;
    if (activeChannel() === ev.newName) {
      void fetchFor(ev.newName);
    }
  };
  client.on?.('channel.renamed', onChannelRenamed);
  onCleanup(() => client.off?.('channel.renamed', onChannelRenamed));

  function refresh(): Promise<void> {
    return fetchFor(activeChannel());
  }

  return { cursors, refresh };
}
