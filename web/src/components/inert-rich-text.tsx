// SPDX-License-Identifier: Apache-2.0
import type { JSX } from '@solidjs/web';
import { MENTION_CLASS } from './shared-profile';
import { formatLocalizedTimestamp } from '../lib/date';
import { parseMessageSegments } from '../lib/mentions';
import { splitTimestamps } from '../lib/timestamps';

/**
 * Mentions, #channel and #channel#seq refs and timestamps drawn as in a message, but none of them
 * interactive: for an option's text inside its button or checkbox, which must hold no other control, and for the
 * caption of the media viewer.
 */
export function inertRichText(text: string): JSX.Element {
  return parseMessageSegments(text).map((seg) => {
    if (seg.type === 'mention') return <span class={MENTION_CLASS}>@{seg.value}</span>;
    if (seg.type === 'channel') return <span class="sf-channel-ref">#{seg.value}</span>;
    if (seg.type === 'message-ref') return <span class="sf-channel-ref">{seg.label}</span>;
    return splitTimestamps(seg.value).map((part) =>
      part.type === 'timestamp' ? (
        <time class="sf-timestamp" datetime={part.value}>
          {formatLocalizedTimestamp(part.value)}
        </time>
      ) : (
        part.value
      ),
    );
  }) as unknown as JSX.Element;
}
