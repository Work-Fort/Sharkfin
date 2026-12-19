// SPDX-License-Identifier: Apache-2.0
import { createSignal, createEffect, createMemo, onCleanup, type Accessor } from 'solid-js';
import type {
  SharkfinClient,
  UnreadCount,
  BroadcastMessage,
  ChannelRenamed,
  ReadCursorUpdated,
} from '@workfort/sharkfin-client';
import { bodyMentionsUser, hasExplicitMentions } from '../lib/mentions';

function isDocumentVisible(): boolean {
  return typeof document === 'undefined' || !document.hidden;
}

export function isMentioningUser(msg: BroadcastMessage, username: string): boolean {
  if (!username || msg.from === username) return false;
  if (Array.isArray(msg.mentions) && msg.mentions.includes(username)) return true;
  if (hasExplicitMentions(msg) || !msg.body) return false;
  return bodyMentionsUser(msg.body, username);
}

/** Debounce for refetching counts after this identity's own read_cursor.updated events. */
export const READ_SYNC_DEBOUNCE_MS = 250;

export function createUnreadStore(
  client: SharkfinClient,
  activeChannel: Accessor<string>,
  isMember?: (channel: string) => boolean,
  currentUsername?: Accessor<string>,
  viewActive?: Accessor<boolean>,
) {
  // The active channel is only "being read" while a Chat view is mounted and
  // the document is visible. Memoized so ref-count changes (1 -> 2) don't
  // retrigger the mark-read effect.
  const viewing = createMemo(() => (viewActive ? viewActive() : true));
  const isReading = () => viewing() && isDocumentVisible();
  const [unreads, setRawUnreads] = createSignal<UnreadCount[]>([]);
  const [entryUnread, setEntryUnread] = createSignal<{ channel: string; count: number } | null>(null);
  // Bumped on every local change to the counts, so a refetch that started
  // before a newer message, markRead or markAllRead never overwrites it.
  let generation = 0;
  const setUnreads = (next: UnreadCount[] | ((prev: UnreadCount[]) => UnreadCount[])) => {
    generation++;
    return setRawUnreads(next as never);
  };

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

  const zeroActive = (counts: UnreadCount[]): UnreadCount[] => {
    const ch = activeChannel();
    return ch && isReading()
      ? counts.map((u) => (u.channel === ch ? { ...u, unreadCount: 0, mentionCount: 0 } : u))
      : counts;
  };

  client.unreadCounts().then((counts) => {
    const ch = activeChannel();
    if (ch && isReading()) {
      const activeEntry = counts.find((u) => u.channel === ch);
      if (activeEntry && activeEntry.unreadCount > 0) {
        setEntryUnread({ channel: ch, count: activeEntry.unreadCount });
      }
    }
    setUnreads(zeroActive(counts));
  }).catch(() => {});

  // Another session of this identity read a channel (or ran Mark all as read):
  // refetch the server's counts once per burst so this session's badges follow.
  let disposed = false;
  let syncTimer: ReturnType<typeof setTimeout> | undefined;
  // A refetch overtaken by a local change is dropped and retried, a few times per burst.
  const MAX_SYNC_RETRIES = 3;
  let syncRetries = 0;
  function scheduleResync(): void {
    if (syncTimer !== undefined) clearTimeout(syncTimer);
    syncTimer = setTimeout(resync, READ_SYNC_DEBOUNCE_MS);
  }
  function resync(): void {
    syncTimer = undefined;
    if (disposed) return;
    const startedAt = generation;
    client
      .unreadCounts()
      .then((counts) => {
        if (disposed) return;
        if (generation !== startedAt) {
          if (syncTimer === undefined && syncRetries < MAX_SYNC_RETRIES) {
            syncRetries++;
            scheduleResync();
          }
          return;
        }
        setUnreads(zeroActive(counts));
      })
      .catch(() => {});
  }
  const onCursorUpdated = (raw: unknown) => {
    const ev = raw as ReadCursorUpdated;
    const me = currentUsername?.() ?? '';
    if (!me || !ev || ev.username !== me) return;
    syncRetries = 0;
    scheduleResync();
  };
  client.on?.('read_cursor.updated', onCursorUpdated);
  onCleanup(() => {
    disposed = true;
    if (syncTimer !== undefined) clearTimeout(syncTimer);
    syncTimer = undefined;
    client.off?.('read_cursor.updated', onCursorUpdated);
  });

  // Advance cursor when visible on active channel; otherwise increment unread/mention counts.
  const handler = (raw: unknown) => {
    const msg = raw as BroadcastMessage;
    const ch = activeChannel();
    const me = currentUsername?.() ?? '';
    if (me && msg.from === me) return;
    if (msg.channel === ch && isReading()) {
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

  // Mark read and reset counts when switching channels, or when a Chat view
  // (re)mounts, while visible.
  createEffect(
    () => ({ ch: activeChannel(), active: viewing() }),
    ({ ch, active }) => {
      if (!ch) {
        setEntryUnread(null);
        return;
      }
      if (!active || !isDocumentVisible()) return;
      if (!isMember || isMember(ch)) {
        client.markRead(ch).catch(() => {});
      }
      // Take the count being cleared from the list being written, not a read of unreads().
      let prevCount = 0;
      setUnreads((prev) => {
        prevCount = prev.find((u) => u.channel === ch)?.unreadCount ?? 0;
        return prev.map((u) =>
          u.channel === ch ? { ...u, unreadCount: 0, mentionCount: 0 } : u,
        );
      });
      setEntryUnread(prevCount > 0 ? { channel: ch, count: prevCount } : null);
    },
  );

  const totalUnread = () => unreads().reduce((sum, u) => sum + u.unreadCount, 0);
  const totalMentions = () => unreads().reduce((sum, u) => sum + u.mentionCount, 0);

  return { unreads, totalUnread, totalMentions, setUnreads, entryUnread, markChannelRead, markAllRead };
}
