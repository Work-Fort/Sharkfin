// SPDX-License-Identifier: Apache-2.0
import type { Channel, DM, UnreadCount } from '@workfort/sharkfin-client';
import { buildChannelTree, channelLabel, channelMatches, channelShortName, type ChannelTreeNode } from './channel-tree';
import { dmPeerName } from './dm';

export type UnreadLookup = ReadonlyMap<string, UnreadCount>;

export function unreadLookup(unreads: UnreadCount[]): UnreadLookup {
  return new Map(unreads.map((u) => [u.channel, u]));
}

/** Case-insensitive A–Z, with a codepoint fallback so ties are deterministic. */
export function compareNames(a: string, b: string): number {
  return a.localeCompare(b, undefined, { sensitivity: 'base' }) || (a < b ? -1 : a > b ? 1 : 0);
}

/** Whether the channel is also listed in the Mentions section, besides its usual place. */
export function hasMentions(ch: Channel, unreads: UnreadLookup): boolean {
  return (unreads.get(ch.name)?.mentionCount ?? 0) > 0;
}

/** Whether the DM is listed in the Unread section. */
export function isUnreadDm(dm: DM, unreads: UnreadLookup): boolean {
  const u = unreads.get(dm.channel);
  return (u?.unreadCount ?? 0) > 0 || (u?.mentionCount ?? 0) > 0;
}

/** Sub-channels within their parent, A–Z by short name (#sharkfin#1787). Returns the same channel objects. */
export function rankChildren(children: Channel[]): Channel[] {
  return [...children].sort((a, b) => compareNames(channelShortName(a), channelShortName(b)));
}

const byLabel = (a: Channel, b: Channel) => compareNames(channelLabel(a), channelLabel(b));

/** Parent groups A–Z. Returns the same node objects, so keyed rendering keeps their rows. */
export function rankChannelTree(nodes: ChannelTreeNode[]): ChannelTreeNode[] {
  return [...nodes].sort((a, b) => byLabel(a.channel, b.channel));
}

/** True when the search term (any case) is part of the channel's full or short name. */
export function channelMatchesSearch(ch: Channel, searchTerm: string): boolean {
  const term = searchTerm.trim().toLowerCase();
  return !term || channelMatches(ch, term);
}

/** The channels with mentions that match the search, flat, A–Z by full name. */
export function rankMentionedChannels(channels: Channel[], unreads: UnreadLookup, searchTerm = ''): Channel[] {
  return channels.filter((ch) => hasMentions(ch, unreads) && channelMatchesSearch(ch, searchTerm)).sort(byLabel);
}

/**
 * The starred channels that match the search, with or without mentions, flat (a
 * starred sub-channel is listed on its own), A–Z by full name.
 */
export function rankStarredChannels(channels: Channel[], searchTerm = ''): Channel[] {
  return channels.filter((ch) => ch.starred && channelMatchesSearch(ch, searchTerm)).sort(byLabel);
}

/**
 * The channels below the Starred channels section, with or without mentions. In
 * their tree, a sub-channel whose parent is starred becomes a top-level row.
 */
export function remainingChannels(channels: Channel[]): Channel[] {
  return channels.filter((ch) => !ch.starred);
}

/** A list of channels as rows: parents A–Z, each followed by its sub-channels. */
export function flattenChannelTree(channels: Channel[]): Channel[] {
  return rankChannelTree(buildChannelTree(channels)).flatMap((node) => [node.channel, ...rankChildren(node.children)]);
}

/**
 * Every channel once, at its permanent place in the sidebar without team sections: starred, then the tree. The
 * Mentions section only repeats channels, so it is left out and a mention changes no order.
 */
export function sidebarChannelOrder(channels: Channel[]): Channel[] {
  return [...rankStarredChannels(channels), ...flattenChannelTree(remainingChannels(channels))];
}

/** DMs in sidebar order: the unread ones, then the others, each A–Z by the other person's name. */
export function rankDms(dms: DM[], unreads: UnreadLookup, currentUsername?: string): DM[] {
  return [...dms].sort(
    (a, b) =>
      Number(isUnreadDm(b, unreads)) - Number(isUnreadDm(a, unreads)) ||
      compareNames(dmPeerName(a, currentUsername), dmPeerName(b, currentUsername)),
  );
}
