// SPDX-License-Identifier: Apache-2.0
// The sidebar's team sections: which channels each has, what it shows by default, and the order of the teams.
import type { Channel, ChannelTeam } from '@workfort/sharkfin-client';
import {
  compareNames,
  flattenChannelTree,
  rankChildren,
  rankStarredChannels,
  remainingChannels,
  sidebarChannelOrder,
  type ChildOrder,
  type UnreadLookup,
} from './channel-rank';
import { buildChannelTree, channelShortName, type ChannelTreeNode } from './channel-tree';

/** The key of the section for channels without a team. */
export const OTHER_CHANNELS = 'none';
/** The person's own teams listed before "Show N more teams", besides those with unread messages. */
export const OWN_TEAM_LIMIT = 5;

export const teamKeyOf = (ch: Channel): string => ch.team?.id ?? OTHER_CHANNELS;

export interface TeamSection {
  key: string;
  /** Absent for the section of channels without a team. */
  team?: ChannelTeam;
  channels: Channel[];
}

/** What decides which teams and channels are listed before "Show more". It never changes their order. */
export interface ListState {
  unreads: UnreadLookup;
  /** The current channel's name: always listed. */
  active: string;
}

/**
 * Whether the channels fall in two or more sections: several teams, or a team next to channels without one. When all
 * of them are in the same team, or none has a team, the sidebar keeps its plain list.
 */
export function needsTeamSections(channels: Channel[]): boolean {
  return channels.some((ch) => teamKeyOf(ch) !== teamKeyOf(channels[0]));
}

/**
 * Splits channels by team. A search keeps what it keeps in the plain list (a match, and the parent it is under), and
 * every channel of a team that matches by name.
 */
export function teamSections(channels: Channel[], searchTerm = ''): Map<string, TeamSection> {
  const sections = new Map<string, TeamSection>();
  for (const ch of channels) {
    const key = teamKeyOf(ch);
    const section = sections.get(key);
    if (section) section.channels.push(ch);
    else sections.set(key, { key, team: ch.team, channels: [ch] });
  }
  const term = searchTerm.trim().toLowerCase();
  if (!term) return sections;
  for (const [key, section] of sections) {
    const { team } = section;
    if (team && (team.name.toLowerCase().includes(term) || team.slug.toLowerCase().includes(term))) continue;
    section.channels = buildChannelTree(section.channels, term).flatMap((n) => [n.channel, ...n.children]);
    if (section.channels.length === 0) sections.delete(key);
  }
  return sections;
}

/** Unread messages in the channels, those with mentions included. */
export function sumUnreads(channels: Channel[], unreads: UnreadLookup): number {
  return channels.reduce((sum, ch) => sum + (unreads.get(ch.name)?.unreadCount ?? 0), 0);
}

/**
 * Keys of the teams the person is in, or has joined a channel of. Takes every channel, also the starred ones listed
 * above the teams, so that a star does not move a team.
 */
export function ownTeamIds(channels: Channel[], myTeams: ChannelTeam[] = []): Set<string> {
  return new Set([...myTeams.map((t) => t.id), ...channels.filter((c) => c.member).map(teamKeyOf)]);
}

/**
 * Section keys in sidebar order: the person's own teams, then the others, each A to Z; channels without a team last.
 * `more` are the teams behind "Show N more teams", in the same order, none with `all`.
 */
export function orderTeams(
  sections: ReadonlyMap<string, TeamSection>,
  { unreads, active }: ListState,
  own: ReadonlySet<string>,
  all = false,
): { listed: string[]; more: string[] } {
  const teams = [...sections.values()]
    .filter((s) => s.team)
    .sort(
      (a, b) => Number(own.has(b.key)) - Number(own.has(a.key)) || compareNames(a.team!.name, b.team!.name),
    );
  const listed: string[] = [];
  const more: string[] = [];
  teams.forEach(({ key, channels }, i) => {
    // The first own teams count whether unread or not, so reading one does not bring in another.
    const isListed =
      all ||
      (own.has(key) && i < OWN_TEAM_LIMIT) ||
      sumUnreads(channels, unreads) > 0 ||
      channels.some((c) => c.name === active);
    (isListed ? listed : more).push(key);
  });
  if (sections.has(OTHER_CHANNELS)) listed.push(OTHER_CHANNELS);
  return { listed, more };
}

/** The teams a channel can be put in: the person's own and those of the channels they see, A–Z. */
export function availableTeams(channels: Channel[], myTeams: ChannelTeam[] = []): ChannelTeam[] {
  const teams = new Map<string, ChannelTeam>();
  for (const team of [...myTeams, ...channels.map((c) => c.team)]) {
    if (team && !teams.has(team.id)) teams.set(team.id, team);
  }
  return [...teams.values()].sort((a, b) => compareNames(a.name, b.name));
}

/** The channels a section lists before "Show N more channels". */
export function defaultChannels(channels: Channel[], { unreads, active }: ListState): Channel[] {
  const keep = new Set<string>();
  for (const ch of channels) {
    const isGeneral = ch.name === 'general' || channelShortName(ch) === 'general' || ch.name.endsWith('-general');
    if (ch.member || isGeneral || ch.name === active || (unreads.get(ch.name)?.unreadCount ?? 0) > 0) {
      keep.add(ch.name);
      // A sub-channel is listed under its parent.
      if (ch.parentName) keep.add(ch.parentName);
    }
  }
  return channels.filter((ch) => keep.has(ch.name));
}

/**
 * The sub-channels the sidebar lists together with this one, in the reader's order; empty when it can't be sorted
 * there: it is starred, has no sibling, or its parent is not listed above it. Channels behind "Show N more channels"
 * are left out, so that a move is always past a row the reader sees.
 */
export function sortableSiblings(channels: Channel[], ch: Channel, state: ListState, order?: ChildOrder): Channel[] {
  if (!ch.uuid || !ch.parentUuid) return [];
  const remaining = remainingChannels(channels);
  const listed = needsTeamSections(channels)
    ? defaultChannels(remaining.filter((c) => teamKeyOf(c) === teamKeyOf(ch)), state)
    : remaining;
  if (!listed.includes(ch) || !listed.some((c) => c.name === ch.parentName)) return [];
  const siblings = listed.filter((c) => c.parentName === ch.parentName);
  return siblings.length > 1 ? rankChildren(siblings, order) : [];
}

/** For memos of lists: whether two have the same items in the same order. */
export const sameItems = <T>(a: readonly T[], b: readonly T[]): boolean =>
  a.length === b.length && a.every((v, i) => v === b[i]);

/** Returns the previous nodes where nothing in them changed, so their rows stay in place instead of being rebuilt. */
export function reuseNodes(previous: ChannelTreeNode[] | undefined, next: ChannelTreeNode[]): ChannelTreeNode[] {
  if (!previous) return next;
  const before = new Map(previous.map((n) => [n.channel, n]));
  return next.map((node) => {
    const old = before.get(node.channel);
    const same =
      old &&
      old.autoExpand === node.autoExpand &&
      old.children.length === node.children.length &&
      old.children.every((c, i) => c === node.children[i]);
    return same ? old : node;
  });
}

/**
 * Every channel once, at its permanent place in the sidebar, also those in closed sections and behind the "Show more"
 * rows. What is unread or mentioned changes nothing.
 */
export function teamChannelOrder(channels: Channel[], myTeams: ChannelTeam[] = [], order?: ChildOrder): Channel[] {
  if (!needsTeamSections(channels)) return sidebarChannelOrder(channels, order);
  const sections = teamSections(remainingChannels(channels));
  const { listed } = orderTeams(sections, { unreads: new Map(), active: '' }, ownTeamIds(channels, myTeams), true);
  return [
    ...rankStarredChannels(channels),
    ...listed.flatMap((key) => flattenChannelTree(sections.get(key)!.channels, order)),
  ];
}
