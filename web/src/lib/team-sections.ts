// SPDX-License-Identifier: Apache-2.0
// The sidebar's team sections: which channels each has, what it shows by default, and the order of the teams.
import type { Channel, ChannelTeam } from '@workfort/sharkfin-client';
import {
  compareNames,
  rankChannelTree,
  rankChildren,
  rankStarredChannels,
  sidebarChannelOrder,
  unstarredChannelTree,
  type UnreadLookup,
} from './channel-rank';
import { buildChannelTree, channelShortName, type ChannelTreeNode } from './channel-tree';

/** The key of the section for channels without a team. */
export const OTHER_CHANNELS = 'none';
/** Teams without unread messages listed before "Show N more teams". */
export const QUIET_TEAM_LIMIT = 5;

export const teamKeyOf = (ch: Channel): string => ch.team?.id ?? OTHER_CHANNELS;

export interface TeamSection {
  key: string;
  /** Absent for the section of channels without a team. */
  team?: ChannelTeam;
  channels: Channel[];
}

export interface Counts {
  unreadCount: number;
  mentionCount: number;
}

/** What the order and the default lists depend on. The sidebar holds it still while the list is in use. */
export interface TeamOrder {
  unreads: UnreadLookup;
  /** Keys of the teams opened last, newest first. */
  recent: readonly string[];
  /** The current channel's name: always listed. */
  active: string;
}

/** Sections are for people who see channels of several teams; otherwise the sidebar keeps its plain list. */
export function hasSeveralTeams(channels: Channel[]): boolean {
  let first: string | undefined;
  for (const { team } of channels) {
    if (!team || team.id === first) continue;
    if (first !== undefined) return true;
    first = team.id;
  }
  return false;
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

export function sumCounts(channels: Channel[], unreads: UnreadLookup): Counts {
  let unreadCount = 0;
  let mentionCount = 0;
  for (const ch of channels) {
    const u = unreads.get(ch.name);
    unreadCount += u?.unreadCount ?? 0;
    mentionCount += u?.mentionCount ?? 0;
  }
  return { unreadCount, mentionCount };
}

/**
 * Section keys in sidebar order: teams with mentions, unread, opened recently, the person's other teams, teams they
 * are not in, each A to Z; channels without a team last. `more` are the teams behind "Show N more teams", none with `all`.
 */
export function orderTeams(
  sections: ReadonlyMap<string, TeamSection>,
  order: TeamOrder,
  myTeamIds: ReadonlySet<string>,
  all = false,
): { listed: string[]; more: string[] } {
  const ranked = [...sections.values()]
    .filter((s) => s.team)
    .map((section) => {
      const { unreadCount, mentionCount } = sumCounts(section.channels, order.unreads);
      const recent = order.recent.indexOf(section.key);
      const own = myTeamIds.has(section.key) || section.channels.some((c) => c.member);
      const tier = mentionCount > 0 ? 0 : unreadCount > 0 ? 1 : !own ? 4 : recent >= 0 ? 2 : 3;
      return { section, tier, recent: tier === 2 ? recent : 0 };
    })
    .sort(
      (a, b) => a.tier - b.tier || a.recent - b.recent || compareNames(a.section.team!.name, b.section.team!.name),
    );
  const listed: string[] = [];
  const more: string[] = [];
  let quiet = 0;
  for (const { section, tier } of ranked) {
    const isListed =
      all ||
      tier <= 1 || (tier <= 3 && quiet++ < QUIET_TEAM_LIMIT) || section.channels.some((c) => c.name === order.active);
    (isListed ? listed : more).push(section.key);
  }
  if (sections.has(OTHER_CHANNELS)) listed.push(OTHER_CHANNELS);
  return { listed, more };
}

/** The channels a section lists before "Show N more channels". */
export function defaultChannels(channels: Channel[], order: TeamOrder): Channel[] {
  const keep = new Set<string>();
  for (const ch of channels) {
    const u = order.unreads.get(ch.name);
    const isGeneral = ch.name === 'general' || channelShortName(ch) === 'general' || ch.name.endsWith('-general');
    if (ch.member || isGeneral || ch.name === order.active || (u?.unreadCount ?? 0) > 0 || (u?.mentionCount ?? 0) > 0) {
      keep.add(ch.name);
      // A sub-channel is listed under its parent.
      if (ch.parentName) keep.add(ch.parentName);
    }
  }
  return channels.filter((ch) => keep.has(ch.name));
}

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

/** Every channel in sidebar order, also those in closed sections and behind the "Show more" rows. */
export function teamChannelOrder(
  channels: Channel[],
  order: TeamOrder,
  myTeamIds: ReadonlySet<string>,
): Channel[] {
  const { unreads } = order;
  const flatten = (list: Channel[]) =>
    rankChannelTree(unstarredChannelTree(list), unreads).flatMap((node) => [node.channel, ...rankChildren(node.children)]);
  if (!hasSeveralTeams(channels)) return sidebarChannelOrder(channels, unreads);
  const sections = teamSections(channels.filter((c) => !c.starred));
  const { listed } = orderTeams(sections, order, myTeamIds, true);
  return [...rankStarredChannels(channels, unreads), ...listed.flatMap((key) => flatten(sections.get(key)!.channels))];
}
