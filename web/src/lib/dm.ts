// SPDX-License-Identifier: Apache-2.0
import type { DM, User } from '@workfort/sharkfin-client';
import { isBotType } from './identity-type';

/** Returns the other participant's username for a DM channel. */
export function dmPeerName(
  dm: Pick<DM, 'channel' | 'participants' | 'participant'>,
  currentUsername?: string,
): string {
  const list = dm.participants ?? [];
  const other = list.find((p) => p && p !== currentUsername);
  if (other) return other;
  if (dm.participant && dm.participant !== currentUsername) return dm.participant;
  if (list[0]) return list[0];
  if (dm.participant) return dm.participant;
  return dm.channel;
}

/**
 * Maps a User record to a Voidable status-dot value; `presenceLabel` names it in words.
 * Agents are green only while working, and gray while waking. People are green unless
 * they stepped away. Services and bots are green whenever connected, because the server
 * starts every connection as idle.
 */
export function userPresenceStatus(user?: User): 'online' | 'away' | 'offline' {
  if (!user?.online) return 'offline';
  if (isBotType(user.type)) return 'online';
  const state = user.state?.trim();
  if (user.type === 'agent') {
    if (state === 'waking') return 'offline';
    return state === 'working' || state === 'active' ? 'online' : 'away';
  }
  return state === 'idle' || state === 'away' ? 'away' : 'online';
}
