// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createMemo, createSignal, on, onCleanup, onMount } from 'solid-js';
import type { Handle, Message as Msg, ReadCursor } from '@workfort/sharkfin-client';
import { formatDateLabel, isSameDay } from '../lib/date';
import type { DeepLinkTarget } from '../lib/deeplink';
import { Message } from './message';

interface MessageAreaProps {
  channel?: string;
  messages: Msg[];
  knownUsers?: ReadonlySet<string>;
  handlesBySlug?: ReadonlyMap<string, Handle>;
  knownChannels?: ReadonlySet<string>;
  onSelectChannel?: (channel: string) => void;
  onNavigateDeepLink?: (target: DeepLinkTarget) => void;
  onInsertReference?: (ref: string) => void;
  onShowInfo?: (messageId: number) => void;
  infoMessageId?: number | null;
  canReact?: boolean;
  onToggleReaction?: (messageId: number, emoji: string) => void;
  readCursors?: ReadCursor[];
  currentUsername?: string;
  highlightMessageId?: number | null;
  highlightSeq?: number;
  detachedFromTail?: boolean;
  hasMore?: boolean;
  loadingOlder?: boolean;
  onLoadOlder?: () => Promise<boolean> | void;
  unreadCountOnEntry?: number;
  onJumpToLatest?: () => void;
  scrollToBottomTrigger?: number;
}

const CONTINUATION_WINDOW_MS = 5 * 60 * 1000;
const BOTTOM_THRESHOLD_PX = 40;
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

interface ScrollAnchor {
  el: HTMLElement;
  topFraction: number;
  relTop: number;
}

export function MessageArea(props: MessageAreaProps) {
  let messagesEl!: HTMLDivElement;
  let contentEl!: HTMLDivElement;
  let pinnedToBottom = true;
  let lastTailKey: string | number | undefined;
  let latchedDividerForChannel = false;
  let lastScrollTop = 0;
  let lastScrollHeight = 0;
  let lastClientHeight = 0;
  let lastClientWidth = 0;
  let scrollAnchor: ScrollAnchor | null = null;
  let anchorAdjustTarget: number | null = null;

  const [showJumpLatest, setShowJumpLatest] = createSignal(false);
  const [newBelowCount, setNewBelowCount] = createSignal(0);
  const [newDividerId, setNewDividerId] = createSignal<number | null>(null);

  function recordScrollMetrics(el: HTMLElement) {
    lastScrollTop = el.scrollTop;
    lastScrollHeight = el.scrollHeight;
    lastClientHeight = el.clientHeight;
    lastClientWidth = el.clientWidth;
  }

  function captureScrollAnchor(scroller: HTMLElement) {
    if (pinnedToBottom && props.highlightMessageId == null) {
      scrollAnchor = null;
      return;
    }
    const scrollerRect = scroller.getBoundingClientRect();
    if (scrollerRect.height <= 0) return;
    const rows = scroller.querySelectorAll<HTMLElement>('.sf-msg');
    for (const row of rows) {
      const rect = row.getBoundingClientRect();
      if (rect.height <= 0) continue;
      if (rect.bottom > scrollerRect.top + 1) {
        const relTop = rect.top - scrollerRect.top;
        scrollAnchor = {
          el: row,
          topFraction: relTop < 0 ? Math.min(1, -relTop / rect.height) : 0,
          relTop: relTop >= 0 ? relTop : 0,
        };
        return;
      }
    }
    scrollAnchor = null;
  }

  function restoreScrollAnchor(scroller: HTMLElement) {
    if (!scrollAnchor || !scroller.contains(scrollAnchor.el)) return;
    const scrollerRect = scroller.getBoundingClientRect();
    const rowRect = scrollAnchor.el.getBoundingClientRect();
    if (scrollerRect.height <= 0 || rowRect.height <= 0) return;
    const targetRelTop =
      scrollAnchor.topFraction > 0
        ? -(scrollAnchor.topFraction * rowRect.height)
        : scrollAnchor.relTop;
    const currentRelTop = rowRect.top - scrollerRect.top;
    const delta = currentRelTop - targetRelTop;
    if (Math.abs(delta) < 0.5) return;
    const maxScroll = Math.max(0, scroller.scrollHeight - scroller.clientHeight);
    const nextTop = Math.min(maxScroll, Math.max(0, scroller.scrollTop + delta));
    anchorAdjustTarget = nextTop;
    scroller.scrollTop = nextTop;
    recordScrollMetrics(scroller);
  }

  function isNearBottom(el: HTMLElement): boolean {
    return el.scrollHeight - el.scrollTop - el.clientHeight <= BOTTOM_THRESHOLD_PX;
  }

  function distanceFromBottom(el: HTMLElement): number {
    return Math.max(0, el.scrollHeight - el.scrollTop - el.clientHeight);
  }

  function pinScrollBottom() {
    if (!messagesEl || !pinnedToBottom || props.highlightMessageId != null) return;
    scrollAnchor = null;
    anchorAdjustTarget = null;
    messagesEl.scrollTop = messagesEl.scrollHeight;
    recordScrollMetrics(messagesEl);
  }

  function scheduleScrollBottom() {
    if (!messagesEl || !pinnedToBottom || props.highlightMessageId != null) return;
    pinScrollBottom();
    queueMicrotask(pinScrollBottom);
    if (typeof requestAnimationFrame === 'function') {
      requestAnimationFrame(() => {
        pinScrollBottom();
        requestAnimationFrame(pinScrollBottom);
      });
    }
  }

  function jumpToLatest() {
    if (!messagesEl) return;
    pinnedToBottom = true;
    setShowJumpLatest(false);
    setNewBelowCount(0);
    scheduleScrollBottom();
    props.onJumpToLatest?.();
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
      if (messagesEl) {
        recordScrollMetrics(messagesEl);
        captureScrollAnchor(messagesEl);
      }
      queueMicrotask(() => {
        restoreScroll();
        if (messagesEl) {
          recordScrollMetrics(messagesEl);
          captureScrollAnchor(messagesEl);
        }
      });
      if (typeof requestAnimationFrame === 'function') {
        requestAnimationFrame(() => {
          restoreScroll();
          if (messagesEl) {
            recordScrollMetrics(messagesEl);
            captureScrollAnchor(messagesEl);
          }
        });
      }
    }
  }

  onMount(() => {
    if (!messagesEl || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => {
      if (pinnedToBottom && props.highlightMessageId == null) {
        pinScrollBottom();
      } else if (!loadingOlderInFlight) {
        restoreScrollAnchor(messagesEl);
      }
    });
    ro.observe(messagesEl);
    if (contentEl) ro.observe(contentEl);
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
      lastScrollTop = 0;
      lastScrollHeight = 0;
      lastClientHeight = 0;
      lastClientWidth = 0;
      scrollAnchor = null;
      anchorAdjustTarget = null;
      latchedDividerForChannel = false;
      setShowJumpLatest(false);
      setNewBelowCount(0);
      setNewDividerId(null);
      scheduleScrollBottom();
    },
  ));

  // Force-pin to bottom when the current user sends a message.
  createEffect(on(
    () => props.scrollToBottomTrigger,
    (seq) => {
      if (seq == null || seq <= 0) return;
      pinnedToBottom = true;
      setShowJumpLatest(false);
      setNewBelowCount(0);
      scheduleScrollBottom();
    },
    { defer: true },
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
  // force-pin on self-sent tail messages, or count new incoming messages when scrolled up.
  createEffect(on(
    () => {
      const tail = props.messages[props.messages.length - 1];
      return [props.channel, tail?.id, tail?.sentAt, tail?.from, props.readCursors] as const;
    },
    ([, tailId, tailSent, tailFrom]) => {
      const tailKey = tailId ?? tailSent;
      const isNewTail = lastTailKey !== undefined && tailKey !== undefined && tailKey !== lastTailKey;
      const isOwnTail = Boolean(isNewTail && props.currentUsername && tailFrom === props.currentUsername);
      if (isOwnTail) {
        pinnedToBottom = true;
        setShowJumpLatest(false);
        setNewBelowCount(0);
      } else if (isNewTail && !pinnedToBottom) {
        setNewBelowCount((c) => c + 1);
        setShowJumpLatest(true);
      }
      lastTailKey = tailKey;
      scheduleScrollBottom();
    },
  ));

  // Scroll target message into view when deep-linked.
  // Track props.messages (not just .length) so replacing a 50-message window
  // with a different 50-message window around the target still scrolls cleanly.
  createEffect(on(
    () => [props.highlightMessageId, props.highlightSeq, props.messages] as const,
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
          if (anchorAdjustTarget !== null && Math.abs(messagesEl.scrollTop - anchorAdjustTarget) <= 1.5) {
            anchorAdjustTarget = null;
            recordScrollMetrics(messagesEl);
            return;
          }
          anchorAdjustTarget = null;
          const nearBottom = isNearBottom(messagesEl);
          if (nearBottom) {
            pinnedToBottom = true;
            scrollAnchor = null;
            setShowJumpLatest(false);
            setNewBelowCount(0);
            recordScrollMetrics(messagesEl);
          } else {
            const widthResized =
              pinnedToBottom &&
              lastClientWidth > 0 &&
              messagesEl.clientWidth !== lastClientWidth;
            const layoutGrew =
              pinnedToBottom &&
              lastScrollHeight > 0 &&
              (messagesEl.scrollHeight > lastScrollHeight || messagesEl.clientHeight < lastClientHeight) &&
              messagesEl.scrollTop >= lastScrollTop - 1;
            if ((widthResized || layoutGrew) && props.highlightMessageId == null) {
              pinScrollBottom();
            } else {
              pinnedToBottom = false;
              setShowJumpLatest(distanceFromBottom(messagesEl) > JUMP_LATEST_THRESHOLD_PX || newBelowCount() > 0);
              recordScrollMetrics(messagesEl);
              captureScrollAnchor(messagesEl);
            }
          }
          if (messagesEl.scrollTop <= TOP_LOAD_THRESHOLD_PX && props.hasMore && !props.loadingOlder) {
            void handleLoadOlder();
          }
        }}
      >
        <div class="sf-messages__content" ref={contentEl}>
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
                    reactions={msg.reactions}
                    canReact={props.canReact}
                    onToggleReaction={props.onToggleReaction}
                    currentUsername={props.currentUsername}
                    knownUsers={props.knownUsers}
                    handlesBySlug={props.handlesBySlug}
                    knownChannels={props.knownChannels}
                    onSelectChannel={props.onSelectChannel}
                    onNavigateDeepLink={props.onNavigateDeepLink}
                    onInsertReference={props.onInsertReference}
                    onShowInfo={props.onShowInfo}
                    infoActive={props.infoMessageId != null && msg.id === props.infoMessageId}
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
      </div>
      <Show when={showJumpLatest() || props.detachedFromTail}>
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
