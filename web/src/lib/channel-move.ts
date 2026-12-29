// SPDX-License-Identifier: Apache-2.0
import type { Channel } from '@workfort/sharkfin-client';
import { compareNames } from './channel-rank';
import { channelLabel } from './channel-tree';

/**
 * The channels a channel can move under, A–Z: active top-level ones other than itself and its parent now. A public
 * channel can't go under a private one, and changing team that way needs the right to set teams.
 */
export function parentChoices(channel: Channel, channels: Channel[], canChangeTeam: boolean): Channel[] {
  return channels
    .filter(
      (c) =>
        !c.parentName &&
        !c.archived &&
        c.name !== channel.name &&
        c.name !== channel.parentName &&
        (c.public || !channel.public) &&
        (canChangeTeam || c.team?.id === channel.team?.id),
    )
    .sort((a, b) => compareNames(channelLabel(a), channelLabel(b)));
}
