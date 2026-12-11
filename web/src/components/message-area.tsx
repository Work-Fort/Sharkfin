// SPDX-License-Identifier: Apache-2.0
import { For, createEffect, on } from 'solid-js';
import type { Message as Msg } from '@workfort/sharkfin-client';
import { formatDateLabel, isSameDay } from '../lib/date';
import { Message } from './message';

interface MessageAreaProps {
  messages: Msg[];
  knownUsers?: ReadonlySet<string>;
  knownChannels?: ReadonlySet<string>;
  onSelectChannel?: (channel: string) => void;
}

const CONTINUATION_WINDOW_MS = 5 * 60 * 1000;
const ALERT_LINE_RE = /^\[(FIRING|RESOLVED)(?::\d+)?\]\s+/i;

function isStructuredMessage(msg: Msg): boolean {
  return (
    msg.fromType === 'service' ||
    msg.from === 'alertmanager' ||
    ALERT_LINE_RE.test(msg.body)
  );
}

export function MessageArea(props: MessageAreaProps) {
  let messagesEl!: HTMLDivElement;

  // Auto-scroll when messages change.
  createEffect(on(
    () => props.messages.length,
    () => {
      if (messagesEl) {
        queueMicrotask(() => { messagesEl.scrollTop = messagesEl.scrollHeight; });
      }
    }
  ));

  return (
    <div class="sf-messages" ref={messagesEl}>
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

          return (
            <>
              {showDivider() && (
                <void-divider label={formatDateLabel(msg.sentAt)} />
              )}
              <Message
                from={msg.from}
                fromType={msg.fromType}
                body={msg.body}
                sentAt={msg.sentAt}
                continuation={isContinuation()}
                knownUsers={props.knownUsers}
                knownChannels={props.knownChannels}
                onSelectChannel={props.onSelectChannel}
              />
            </>
          );
        }}
      </For>
    </div>
  );
}
