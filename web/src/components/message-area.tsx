// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createMemo, on, onCleanup, onMount } from 'solid-js';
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
}

const CONTINUATION_WINDOW_MS = 5 * 60 * 1000;
const BOTTOM_THRESHOLD_PX = 24;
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

  function isNearBottom(el: HTMLElement): boolean {
    return el.scrollHeight - el.scrollTop - el.clientHeight <= BOTTOM_THRESHOLD_PX;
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

  // Reset pin state when switching channels.
  createEffect(on(
    () => props.channel,
    () => {
      pinnedToBottom = true;
      scheduleScrollBottom();
    },
  ));

  // Auto-scroll when messages or read receipts update, while pinned to bottom.
  createEffect(on(
    () => [props.channel, props.messages.length, props.messages[props.messages.length - 1]?.id, props.readCursors] as const,
    () => {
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
    <div
      class="sf-messages"
      ref={messagesEl}
      onScroll={() => {
        if (messagesEl) pinnedToBottom = isNearBottom(messagesEl);
      }}
    >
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
          const seenBy = () => (msg.id != null ? readersByMessageId().get(msg.id) : undefined);

          return (
            <>
              {showDivider() && (
                <void-divider label={formatDateLabel(msg.sentAt)} />
              )}
              <Message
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
  );
}
