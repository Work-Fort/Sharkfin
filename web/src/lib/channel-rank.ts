// SPDX-License-Identifier: Apache-2.0
import type { Channel, DM, UnreadCount } from '@workfort/sharkfin-client';
import { channelShortName, type ChannelTreeNode } from './channel-tree';
import { dmPeerName } from './dm';

/** Channel tiers, highest priority first. */
export const CHANNEL_TIER = { mentions: 0, starred: 1, unread: 2, other: 3 } as const;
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
  if (ch.starred) return CHANNEL_TIER.starred;
  if ((u?.unreadCount ?? 0) > 0) return CHANNEL_TIER.unread;
  return CHANNEL_TIER.other;
}

export function dmTier(dm: DM, unreads: UnreadLookup): number {
  const u = unreads.get(dm.channel);
  if ((u?.unreadCount ?? 0) > 0 || (u?.mentionCount ?? 0) > 0) return DM_TIER.unread;
  return dm.starred ? DM_TIER.starred : DM_TIER.other;
}

/** Orders sub-channels within their parent. Returns the same channel objects. */
export function rankChildren(children: Channel[], unreads: UnreadLookup): Channel[] {
  return [...children].sort(
    (a, b) =>
      channelTier(a, unreads) - channelTier(b, unreads) ||
      compareNames(channelShortName(a), channelShortName(b)),
  );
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
    (a, b) => tier(a) - tier(b) || compareNames(a.channel.name, b.channel.name),
  );
}

export function rankDms(dms: DM[], unreads: UnreadLookup, currentUsername?: string): DM[] {
  return [...dms].sort(
    (a, b) =>
      dmTier(a, unreads) - dmTier(b, unreads) ||
      compareNames(dmPeerName(a, currentUsername), dmPeerName(b, currentUsername)),
  );
}
