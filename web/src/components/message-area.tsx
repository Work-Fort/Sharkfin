// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createMemo, createSignal, on, onCleanup, onMount } from 'solid-js';
import type { Message as Msg, ReadCursor } from '@workfort/sharkfin-client';
import { formatDateLabel, isSameDay } from '../lib/date';
import { Message } from './message';

interface MessageAreaProps {
  channel?: string;
  messages: Msg[];
  knownUsers?: ReadonlySet<string>;
  knownChannels?: ReadonlySet<string>;
  onSelectChannel?: (channel: string) => void;
  readCursors?: ReadCursor[];
  currentUsername?: string;
  highlightMessageId?: number | null;
  hasMore?: boolean;
  loadingOlder?: boolean;
  onLoadOlder?: () => Promise<boolean> | void;
  unreadCountOnEntry?: number;
  onJumpToLatest?: () => void;
}

const CONTINUATION_WINDOW_MS = 5 * 60 * 1000;
const BOTTOM_THRESHOLD_PX = 24;
const JUMP_LATEST_THRESHOLD_PX = 120;
const TOP_LOAD_THRESHOLD_PX = 80;
const ALERT_LINE_RE = /^\[(FIRING|RESOLVED)(?::\d+)?\]\s+/i;

function isStructuredMessage(msg: Msg): boolean {
  return (
    msg.fromType === 'service' ||
    msg.from === 'alertmanager' ||
    ALERT_LINE_RE.test(msg.body)
  );
}

function formatSeenBy(readers: string[]): string {
  if (readers.length <= 3) return `Seen by ${readers.join(', ')}`;
  return `Seen by ${readers.slice(0, 3).join(', ')} +${readers.length - 3}`;
}

export function MessageArea(props: MessageAreaProps) {
  let messagesEl!: HTMLDivElement;
  let pinnedToBottom = true;
  let lastTailKey: string | number | undefined;
  let latchedDividerForChannel = false;

  const [showJumpLatest, setShowJumpLatest] = createSignal(false);
  const [newBelowCount, setNewBelowCount] = createSignal(0);
  const [newDividerId, setNewDividerId] = createSignal<number | null>(null);

  function isNearBottom(el: HTMLElement): boolean {
    return el.scrollHeight - el.scrollTop - el.clientHeight <= BOTTOM_THRESHOLD_PX;
  }

  function distanceFromBottom(el: HTMLElement): number {
    return Math.max(0, el.scrollHeight - el.scrollTop - el.clientHeight);
  }

  function jumpToLatest() {
    if (!messagesEl) return;
    pinnedToBottom = true;
    setShowJumpLatest(false);
    setNewBelowCount(0);
    messagesEl.scrollTop = messagesEl.scrollHeight;
    queueMicrotask(() => {
      if (messagesEl) messagesEl.scrollTop = messagesEl.scrollHeight;
    });
    props.onJumpToLatest?.();
  }

  function pinScrollBottom() {
    if (!messagesEl || !pinnedToBottom || props.highlightMessageId != null) return;
    messagesEl.scrollTop = messagesEl.scrollHeight;
  }

  function scheduleScrollBottom() {
    if (!messagesEl || !pinnedToBottom || props.highlightMessageId != null) return;
    pinScrollBottom();
    queueMicrotask(pinScrollBottom);
    if (typeof requestAnimationFrame === 'function') {
      requestAnimationFrame(pinScrollBottom);
    }
  }

  let loadingOlderInFlight = false;

  async function handleLoadOlder() {
    if (!props.onLoadOlder || !props.hasMore || props.loadingOlder || loadingOlderInFlight || !messagesEl) return;
    loadingOlderInFlight = true;
    const prevHeight = messagesEl.scrollHeight;
    const prevTop = messagesEl.scrollTop;
    pinnedToBottom = false;
    try {
      await props.onLoadOlder();
    } finally {
      loadingOlderInFlight = false;
      const restoreScroll = () => {
        if (!messagesEl) return;
        const delta = messagesEl.scrollHeight - prevHeight;
        if (delta > 0) {
          messagesEl.scrollTop = prevTop + delta;
        }
      };
      restoreScroll();
      queueMicrotask(restoreScroll);
      if (typeof requestAnimationFrame === 'function') {
        requestAnimationFrame(restoreScroll);
      }
    }
  }

  onMount(() => {
    if (!messagesEl || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => {
      pinScrollBottom();
    });
    ro.observe(messagesEl);
    onCleanup(() => ro.disconnect());
  });

  const readersByMessageId = createMemo(() => {
    const map = new Map<number, string[]>();
    const cursors = props.readCursors;
    if (!cursors || cursors.length === 0 || props.messages.length === 0) return map;

    for (const rc of cursors) {
      if (rc.lastReadMessageId <= 0) continue;
      if (props.currentUsername && rc.username === props.currentUsername) continue;
      let targetMsgId: number | undefined;
      for (const m of props.messages) {
        if (m.id != null && m.id <= rc.lastReadMessageId && m.from !== rc.username) {
          targetMsgId = m.id;
        }
      }
      if (targetMsgId != null) {
        const list = map.get(targetMsgId);
        if (list) {
          list.push(rc.username);
        } else {
          map.set(targetMsgId, [rc.username]);
        }
      }
    }
    return map;
  });

  // Reset scroll/unread state when switching channels.
  createEffect(on(
    () => props.channel,
    () => {
      pinnedToBottom = true;
      lastTailKey = undefined;
      latchedDividerForChannel = false;
      setShowJumpLatest(false);
      setNewBelowCount(0);
      setNewDividerId(null);
      scheduleScrollBottom();
    },
  ));

  // Latch the unread "New" divider target message once per channel visit.
  createEffect(() => {
    const count = props.unreadCountOnEntry ?? 0;
    const list = props.messages;
    if (count <= 0) {
      if (latchedDividerForChannel) setNewDividerId(null);
      return;
    }
    if (latchedDividerForChannel || list.length === 0) return;
    const idx = Math.max(0, list.length - count);
    const target = list[idx];
    latchedDividerForChannel = true;
    setNewDividerId(target?.id ?? null);
  });

  // Auto-scroll when messages or read receipts update at the tail, while pinned to bottom,
  // or count new incoming messages when scrolled up.
  createEffect(on(
    () => [props.channel, props.messages[props.messages.length - 1]?.id, props.messages[props.messages.length - 1]?.sentAt, props.readCursors] as const,
    ([, tailId, tailSent]) => {
      const tailKey = tailId ?? tailSent;
      if (lastTailKey !== undefined && tailKey !== undefined && tailKey !== lastTailKey && !pinnedToBottom) {
        setNewBelowCount((c) => c + 1);
        setShowJumpLatest(true);
      }
      lastTailKey = tailKey;
      scheduleScrollBottom();
    },
  ));

  // Scroll target message into view when deep-linked.
  createEffect(on(
    () => [props.highlightMessageId, props.messages.length] as const,
    ([targetId]) => {
      if (targetId == null || !messagesEl) return;
      queueMicrotask(() => {
        const targetEl = messagesEl.querySelector(`[data-message-id="${targetId}"]`) as HTMLElement | null;
        if (targetEl) {
          pinnedToBottom = false;
          targetEl.scrollIntoView?.({ block: 'center', behavior: 'smooth' });
        }
      });
    },
  ));

  return (
    <div class="sf-messages-wrap">
      <div
        class="sf-messages"
        ref={messagesEl}
        onScroll={() => {
          if (!messagesEl) return;
          const nearBottom = isNearBottom(messagesEl);
          pinnedToBottom = nearBottom;
          if (nearBottom) {
            setShowJumpLatest(false);
            setNewBelowCount(0);
          } else {
            setShowJumpLatest(distanceFromBottom(messagesEl) > JUMP_LATEST_THRESHOLD_PX || newBelowCount() > 0);
          }
          if (messagesEl.scrollTop <= TOP_LOAD_THRESHOLD_PX && props.hasMore && !props.loadingOlder) {
            void handleLoadOlder();
          }
        }}
      >
        <Show when={props.onLoadOlder && (props.loadingOlder || props.hasMore || (props.hasMore === false && props.messages.length > 0))}>
          <div class="sf-messages__top">
            <Show
              when={props.loadingOlder}
              fallback={
                <Show
                  when={props.hasMore}
                  fallback={<span class="sf-muted">Beginning of conversation</span>}
                >
                  <void-button size="sm" variant="ghost" on:void-click={() => void handleLoadOlder()}>
                    Load older messages
                  </void-button>
                </Show>
              }
            >
              <void-spinner size="sm" />
              <span class="sf-muted">Loading older messages…</span>
            </Show>
          </div>
        </Show>
        <For each={props.messages}>
          {(msg, i) => {
            const prev = () => (i() > 0 ? props.messages[i() - 1] : undefined);
            const isContinuation = () => {
              const p = prev();
              if (!p || p.from !== msg.from || p.sentAt == null) return false;
              if (!isSameDay(p.sentAt, msg.sentAt)) return false;
              if (isStructuredMessage(p) || isStructuredMessage(msg)) return false;
              const gap = new Date(msg.sentAt).getTime() - new Date(p.sentAt).getTime();
              return gap >= 0 && gap <= CONTINUATION_WINDOW_MS;
            };
            const showDivider = () => i() > 0 && prev()?.sentAt != null && !isSameDay(prev()!.sentAt, msg.sentAt);
            const showNewDivider = () => msg.id != null && newDividerId() === msg.id;
            const seenBy = () => (msg.id != null ? readersByMessageId().get(msg.id) : undefined);

            return (
              <>
                {showDivider() && (
                  <void-divider label={formatDateLabel(msg.sentAt)} />
                )}
                <Show when={showNewDivider()}>
                  <void-divider class="sf-unread-divider" label="New" />
                </Show>
                <Message
                  channel={props.channel}
                  messageId={msg.id}
                  highlighted={props.highlightMessageId != null && msg.id === props.highlightMessageId}
                  from={msg.from}
                  fromType={msg.fromType}
                  body={msg.body}
                  sentAt={msg.sentAt}
                  continuation={isContinuation()}
                  mentions={msg.mentions}
                  currentUsername={props.currentUsername}
                  knownUsers={props.knownUsers}
                  knownChannels={props.knownChannels}
                  onSelectChannel={props.onSelectChannel}
                />
                <Show when={seenBy() && seenBy()!.length > 0}>
                  <div class="sf-read-receipts" title={`Seen by ${seenBy()!.join(', ')}`}>
                    {formatSeenBy(seenBy()!)}
                  </div>
                </Show>
              </>
            );
          }}
        </For>
      </div>
      <Show when={showJumpLatest()}>
        <div class="sf-jump-latest">
          <void-button
            size="sm"
            variant="filled"
            color={newBelowCount() > 0 ? 'info' : 'default'}
            on:void-click={jumpToLatest}
          >
            {newBelowCount() > 0 ? `${newBelowCount()} new ↓` : 'Jump to latest ↓'}
          </void-button>
        </div>
      </Show>
    </div>
  );
}
