// SPDX-License-Identifier: Apache-2.0
import type { DM, User } from '@workfort/sharkfin-client';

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

/** Maps a User record to a Voidable status-dot value. */
export function userPresenceStatus(user?: User): 'online' | 'away' | 'offline' {
  if (!user?.online) return 'offline';
  return user.state === 'idle' ? 'away' : 'online';
}
