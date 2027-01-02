// SPDX-License-Identifier: Apache-2.0
import type { DM, User } from '@workfort/sharkfin-client';
import { formatPresence } from '@workfort/ui/profile';
import type { PresenceDisplay } from '@workfort/ui/profile';
import { sharedIdentityType } from './identity-type';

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

/** The dot of a user's presence, by the rules that every WorkFort app shares. */
export function userPresenceStatus(user?: User): PresenceDisplay['tone'] {
  return (user && formatPresence({ type: sharedIdentityType(user.type), online: user.online, state: user.state })?.tone) ?? 'offline';
}
