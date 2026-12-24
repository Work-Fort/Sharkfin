// SPDX-License-Identifier: Apache-2.0
import type { Channel, DM, UnreadCount } from '@workfort/sharkfin-client';
import { buildChannelTree, channelLabel, channelMatches, channelShortName, type ChannelTreeNode } from './channel-tree';
import { dmPeerName } from './dm';

/**
 * Channel tiers, highest priority first. Stars do not rank a channel: starred
 * channels have a sidebar section of their own (rankStarredChannels).
 */
export const CHANNEL_TIER = { mentions: 0, unread: 1, other: 2 } as const;
/** DM tiers, highest priority first. */
export const DM_TIER = { unread: 0, starred: 1, other: 2 } as const;

export type UnreadLookup = ReadonlyMap<string, UnreadCount>;

export function unreadLookup(unreads: UnreadCount[]): UnreadLookup {
  return new Map(unreads.map((u) => [u.channel, u]));
}

/** Case-insensitive A–Z, with a codepoint fallback so ties are deterministic. */
export function compareNames(a: string, b: string): number {
  return a.localeCompare(b, undefined, { sensitivity: 'base' }) || (a < b ? -1 : a > b ? 1 : 0);
}

export function channelTier(ch: Channel, unreads: UnreadLookup): number {
  const u = unreads.get(ch.name);
  if ((u?.mentionCount ?? 0) > 0) return CHANNEL_TIER.mentions;
  if ((u?.unreadCount ?? 0) > 0) return CHANNEL_TIER.unread;
  return CHANNEL_TIER.other;
}

export function dmTier(dm: DM, unreads: UnreadLookup): number {
  const u = unreads.get(dm.channel);
  if ((u?.unreadCount ?? 0) > 0 || (u?.mentionCount ?? 0) > 0) return DM_TIER.unread;
  return dm.starred ? DM_TIER.starred : DM_TIER.other;
}

/**
 * Orders sub-channels within their parent: strictly A–Z by short name, so they
 * keep their place whatever their unread state (#sharkfin#1787). Their parent
 * group still rises with them (rankChannelTree). Returns the same channel
 * objects. `unreads` is unused and kept so callers rank every level alike.
 */
export function rankChildren(children: Channel[], _unreads?: UnreadLookup): Channel[] {
  return [...children].sort((a, b) => compareNames(channelShortName(a), channelShortName(b)));
}

/**
 * Orders parent groups by the best tier among the parent and its children.
 * Returns the same node objects, so keyed rendering moves rows instead of
 * rebuilding them.
 */
export function rankChannelTree(nodes: ChannelTreeNode[], unreads: UnreadLookup): ChannelTreeNode[] {
  const tier = (node: ChannelTreeNode) =>
    Math.min(channelTier(node.channel, unreads), ...node.children.map((c) => channelTier(c, unreads)));
  return [...nodes].sort(
    (a, b) => tier(a) - tier(b) || compareNames(channelLabel(a.channel), channelLabel(b.channel)),
  );
}

/** True when the search term (any case) is part of the channel's full or short name. */
export function channelMatchesSearch(ch: Channel, searchTerm: string): boolean {
  const term = searchTerm.trim().toLowerCase();
  return !term || channelMatches(ch, term);
}

/**
 * The starred channels matching the search, flat (a starred sub-channel is
 * listed on its own), by mentions, unread, then full name.
 */
export function rankStarredChannels(channels: Channel[], unreads: UnreadLookup, searchTerm = ''): Channel[] {
  return channels
    .filter((ch) => ch.starred && channelMatchesSearch(ch, searchTerm))
    .sort((a, b) => channelTier(a, unreads) - channelTier(b, unreads) || compareNames(channelLabel(a), channelLabel(b)));
}

/**
 * The channel tree without the starred channels. A sub-channel whose parent is
 * starred becomes a top-level row.
 */
export function unstarredChannelTree(channels: Channel[], searchTerm = ''): ChannelTreeNode[] {
  return buildChannelTree(
    channels.filter((ch) => !ch.starred),
    searchTerm,
  );
}

/** Every channel in sidebar order: the starred section, then the ranked tree. */
export function sidebarChannelOrder(channels: Channel[], unreads: UnreadLookup): Channel[] {
  return [
    ...rankStarredChannels(channels, unreads),
    ...rankChannelTree(unstarredChannelTree(channels), unreads).flatMap((node) => [
      node.channel,
      ...rankChildren(node.children, unreads),
    ]),
  ];
}

export function rankDms(dms: DM[], unreads: UnreadLookup, currentUsername?: string): DM[] {
  return [...dms].sort(
    (a, b) =>
      dmTier(a, unreads) - dmTier(b, unreads) ||
      compareNames(dmPeerName(a, currentUsername), dmPeerName(b, currentUsername)),
  );
}
