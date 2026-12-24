// SPDX-License-Identifier: Apache-2.0
import type { BroadcastMessage } from '@workfort/sharkfin-client';

/**
 * The title of the standalone page's browser pop-up for a message, or null for
 * no pop-up. The server's `notify` decides: `active` and `critical` messages pop up.
 * Without it (an older server), DMs and direct mentions do.
 */
export function popupTitle(
  msg: Pick<BroadcastMessage, 'from' | 'channel' | 'channelType' | 'mentions' | 'metadata' | 'notify'>,
  me: string,
  /** What people see as the channel's name. */
  channelLabel: string = msg.channel,
): string | null {
  if (!me || msg.from === me) return null;
  if (msg.notify === 'passive' || msg.notify === 'none') return null;
  if (msg.channelType === 'dm') return `DM from ${msg.from}`;
  const mentioned = Array.isArray(msg.mentions) && msg.mentions.includes(me);
  if (!mentioned) {
    if (msg.notify === undefined) return null;
    if (msg.metadata?.source === 'alertmanager') return `Alert in #${channelLabel}`;
    if (msg.notify === 'critical') return `Critical alert in #${channelLabel}`;
    // Otherwise a team or handle mention, which `mentions` lists by its own name.
  }
  return `${msg.from} mentioned you in #${channelLabel}`;
}
