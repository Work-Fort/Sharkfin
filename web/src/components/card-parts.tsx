// SPDX-License-Identifier: Apache-2.0
// What the question card and the structured decision card have in common: who sent it, and how it ended.
import { Show } from 'solid-js';
import type { JSX } from '@solidjs/web';
import type { User } from '@workfort/sharkfin-client';
import { formatLocalizedTimestamp, formatTimestampForSpeech, formatTimestampTooltip } from '../lib/date';
import { IdentityBadge } from './identity-badge';
import { isBotType } from '../lib/identity-type';
import { SenderAvatar, senderName } from './sender-avatar';

/** Who sent a card, where and when, with what can be done about it at the end of the line. */
export function CardSender(props: { username: string; type?: string; user?: User; place: string; sentAt: string; actions?: JSX.Element }) {
  return (
    <div class="sf-card-sender">
      <SenderAvatar username={props.username} type={props.type} user={props.user} size="md" aria-hidden="true" />
      <div class="sf-card-sender__who">
        <span class="sf-card-sender__line">
          <span class="sf-card-sender__name">{senderName(props.username, props.type, props.user)}</span>
          <Show when={isBotType(props.type)}>
            <IdentityBadge type={props.type} />
          </Show>
        </span>
        <span class="sf-card-sender__where">
          <span class="sf-decision__parts">
            <span class="sf-decision__part sf-card-sender__place">{props.place}</span>
            <span class="sf-decision__part">
              <span class="sf-decision__part-dot"> · </span>
              <time
                datetime={props.sentAt}
                title={formatTimestampTooltip(props.sentAt)}
                aria-label={formatTimestampForSpeech(props.sentAt)}
              >
                {formatLocalizedTimestamp(props.sentAt)}
              </time>
            </span>
          </span>
        </span>
      </div>
      <div class="sf-card-sender__actions">{props.actions}</div>
    </div>
  );
}

/** How a card ended: a green check, a red arrow back when it was sent back, or a neutral one when it was withdrawn. */
export function CardOutcome(props: { tone: 'success' | 'danger' | 'neutral'; children: JSX.Element }) {
  return (
    <p class="sf-decision__outcome" role="status" data-tone={props.tone}>
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
        <path d={props.tone !== 'success' ? 'M9 14l-4 -4l4 -4M5 10h11a4 4 0 1 1 0 8h-1' : 'M3 12a9 9 0 1 0 18 0a9 9 0 0 0 -18 0M9 12l2 2l4 -4'} />
      </svg>
      <span>{props.children}</span>
    </p>
  );
}

/** The note that came with an answer: three lines of it while the card is closed. */
export function CardNote(props: { note?: string; open: boolean }) {
  return (
    <Show when={props.note}>
      <p class="sf-decision__given" data-clamped={props.open ? undefined : 'true'}>{props.note}</p>
    </Show>
  );
}
