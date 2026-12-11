// SPDX-License-Identifier: Apache-2.0
import { Show, createMemo } from 'solid-js';
import { formatTime, initialsFor } from '../lib/date';

const BADGED_TYPES = new Set(['agent', 'service', 'bot']);
const ALERT_LINE_RE = /^\[(FIRING|RESOLVED)(?::(\d+))?\]\s+([^\n]+)(?:\n([\s\S]*))?$/i;

interface ParsedAlert {
  status: 'FIRING' | 'RESOLVED';
  badge: string;
  title: string;
  details: string;
}

function parseAlertBody(body: string): ParsedAlert | null {
  const match = body.match(ALERT_LINE_RE);
  if (!match) return null;
  const status = match[1].toUpperCase() as 'FIRING' | 'RESOLVED';
  const count = match[2];
  return {
    status,
    badge: count ? `${status}:${count}` : status,
    title: match[3].trim(),
    details: (match[4] ?? '').trim(),
  };
}

interface MessageProps {
  from: string;
  fromType?: string;
  body: string;
  sentAt: string;
  continuation?: boolean;
}

export function Message(props: MessageProps) {
  const alert = createMemo(() => parseAlertBody(props.body));

  return (
    <div class={`sf-msg${props.continuation ? ' sf-msg--cont' : ''}`}>
      <void-avatar
        class={`sf-msg__avatar${props.continuation ? ' sf-msg__avatar--hidden' : ''}`}
        initials={initialsFor(props.from)}
        alt={props.from}
        size="md"
      />
      <div class="sf-msg__body">
        <Show when={!props.continuation}>
          <div class="sf-msg__header">
            <span class="sf-msg__author">{props.from}</span>
            <Show when={props.fromType && BADGED_TYPES.has(props.fromType)}>
              <void-badge size="sm" variant="outline" color="info">{props.fromType}</void-badge>
            </Show>
            <span class="sf-msg__time">{formatTime(props.sentAt)}</span>
          </div>
        </Show>
        <Show
          when={alert()}
          fallback={<div class="sf-msg__text">{props.body}</div>}
        >
          {(parsed) => (
            <div class={`sf-msg__alert sf-msg__alert--${parsed().status.toLowerCase()}`}>
              <div class="sf-msg__alert-head">
                <void-badge
                  size="sm"
                  variant="filled"
                  color={parsed().status === 'FIRING' ? 'error' : 'success'}
                >
                  {parsed().badge}
                </void-badge>
                <span class="sf-msg__alert-title">{parsed().title}</span>
              </div>
              <Show when={parsed().details}>
                <div class="sf-msg__text sf-msg__alert-details">{parsed().details}</div>
              </Show>
            </div>
          )}
        </Show>
      </div>
    </div>
  );
}
