// SPDX-License-Identifier: Apache-2.0
import { Show } from 'solid-js';
import { formatTime, initialsFor } from '../lib/date';

interface MessageProps {
  from: string;
  fromType?: string;
  body: string;
  sentAt: string;
  continuation?: boolean;
}

export function Message(props: MessageProps) {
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
            <Show when={props.fromType && props.fromType !== 'user'}>
              <void-badge size="sm" variant="outline" color="info">{props.fromType}</void-badge>
            </Show>
            <span class="sf-msg__time">{formatTime(props.sentAt)}</span>
          </div>
        </Show>
        <div class="sf-msg__text">{props.body}</div>
      </div>
    </div>
  );
}
