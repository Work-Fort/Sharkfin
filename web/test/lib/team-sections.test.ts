// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import type { Channel, UnreadCount } from '@workfort/sharkfin-client';
import { sidebarChannelOrder, unreadLookup } from '../../src/lib/channel-rank';
import {
  defaultChannels,
  needsTeamSections,
  orderTeams,
  OTHER_CHANNELS,
  reuseNodes,
  sumCounts,
  teamChannelOrder,
  teamSections,
  type TeamOrder,
} from '../../src/lib/team-sections';
import { buildChannelTree } from '../../src/lib/channel-tree';
import { NO_TEAM_CHANNELS, OWN_TEAMS, teamData, unread } from '../team-data';

const data = teamData();
const mine = new Set(data.myTeams.map((t) => t.id));
const orderOf = (unreads: UnreadCount[] = [], extra: Partial<TeamOrder> = {}): TeamOrder => ({
  unreads: unreadLookup(unreads),
  recent: [],
  active: '',
  ...extra,
});
const names = (list: Channel[]) => list.map((c) => c.name);
const idOf = (slug: string) => data.teams.find((t) => t.slug === slug)!.id;
const slugs = (keys: string[]) => keys.map((k) => data.teams.find((t) => t.id === k)?.slug ?? k);

describe('team sections with 1,200 users, 100 teams and 700+ channels', () => {
  it('has the size it claims', () => {
    expect(data.users.length).toBeGreaterThanOrEqual(1000);
    expect(data.teams).toHaveLength(100);
    expect(data.channels.length).toBeGreaterThan(700);
  });

  it('puts every channel in exactly one section', () => {
    const sections = teamSections(data.channels);
    const all = [...sections.values()].flatMap((s) => names(s.channels));
    expect(all).toHaveLength(data.channels.length);
    expect(new Set(all)).toEqual(new Set(names(data.channels)));
    expect(names(sections.get(OTHER_CHANNELS)!.channels)).toEqual(NO_TEAM_CHANNELS);
    const { listed, more } = orderTeams(sections, orderOf(), mine);
    expect(new Set([...listed, ...more])).toEqual(new Set(sections.keys()));
    expect(listed.length + more.length).toBe(sections.size);
  });

  it('orders by mentions, unread, recent, then A to Z, with other channels last', () => {
    const order = orderOf([unread('harbor-1-dev', 4), unread('onyx-1-general', 2, 1), unread('announcements', 9, 9)], {
      recent: [idOf('juniper-1'), idOf('delta-1')],
    });
    const { listed, more } = orderTeams(teamSections(data.channels), order, mine);
    expect(slugs(listed)).toEqual([
      'onyx-1', 'harbor-1', 'juniper-1', 'delta-1', 'atlas-1', 'beacon-1', 'cobalt-1', OTHER_CHANNELS,
    ]);
    expect(more).toHaveLength(100 - 7);
    // The person's own quiet teams come before those they are not in.
    expect(slugs(more).slice(0, OWN_TEAMS - 7).every((s) => mine.has(idOf(s)))).toBe(true);
    expect(mine.has(more[OWN_TEAMS - 7])).toBe(false);
  });

  it('always lists the team of the current channel', () => {
    const sections = teamSections(data.channels);
    const { listed, more } = orderTeams(sections, orderOf([], { active: 'tundra-5-dev-triage' }), mine);
    expect(slugs(listed)).toContain('tundra-5');
    expect(more).not.toContain(idOf('tundra-5'));
  });

  it('lists joined, unread, general and current channels first and counts the rest', () => {
    const { channels } = teamSections(data.channels).get(idOf('atlas-1'))!;
    const base = ['atlas-1-general', 'atlas-1-dev', 'atlas-1-design', 'atlas-1-dev-nightly', 'atlas-1-dev-triage'];
    expect(names(defaultChannels(channels, orderOf()))).toEqual(base);
    const order = orderOf([unread('atlas-1-topic-07', 1)], { active: 'atlas-1-topic-09' });
    expect(names(defaultChannels(channels, order))).toEqual([...base, 'atlas-1-topic-07', 'atlas-1-topic-09']);
    // A team without a joined channel still shows its general.
    expect(names(defaultChannels(teamSections(data.channels).get(idOf('tundra-5'))!.channels, orderOf()))).toEqual([
      'tundra-5-general',
    ]);
  });

  it('keeps the parent of a listed sub-channel', () => {
    const list = [
      { name: 'p', public: true, member: false },
      { name: 'p-x', parentName: 'p', public: true, member: true },
      { name: 'p-y', parentName: 'p', public: true, member: false },
    ];
    expect(names(defaultChannels(list, orderOf()))).toEqual(['p', 'p-x']);
  });

  it('searches every channel, grouped by team', () => {
    const found = teamSections(data.channels, 'RELEASES');
    expect(found.size).toBe(100);
    expect([...found.values()].every((s) => s.channels.length === 1)).toBe(true);
    const triage = teamSections(data.channels, 'iris-3-dev-tri');
    expect([...triage.values()].map((s) => names(s.channels))).toEqual([['iris-3-dev', 'iris-3-dev-triage']]);
    // By team name: all of its channels.
    expect([...teamSections(data.channels, 'Iris 3').values()].map((s) => s.channels.length)).toEqual([7]);
    expect(teamSections(data.channels, 'no such channel').size).toBe(0);
  });

  it('gives Alt+Up/Down every channel once, in the order of the sections', () => {
    const starred = data.channels.map((c) => (c.name === 'ember-1-dev' ? { ...c, starred: true } : c));
    const order = names(teamChannelOrder(starred, orderOf([unread('kestrel-1-dev', 1)]), mine));
    expect(order).toHaveLength(data.channels.length);
    expect(new Set(order).size).toBe(data.channels.length);
    expect(order[0]).toBe('ember-1-dev');
    expect(order[1]).toBe('kestrel-1-dev');
    expect(order.slice(-NO_TEAM_CHANNELS.length)).toEqual(NO_TEAM_CHANNELS);
  });
});

describe('when the sidebar has sections', () => {
  const atlas = data.channels.filter((c) => c.team?.slug === 'atlas-1');
  const unteamed = data.channels.filter((c) => !c.team);
  const plain = (list: Channel[]) => {
    expect(needsTeamSections(list)).toBe(false);
    expect(teamChannelOrder(list, orderOf(), mine)).toEqual(sidebarChannelOrder(list, orderOf().unreads));
  };

  it('has them for several teams', () => {
    expect(needsTeamSections(data.channels)).toBe(true);
    expect(needsTeamSections(data.channels.filter((c) => c.team))).toBe(true);
  });

  it('has them for one team next to channels without a team, whichever comes first', () => {
    for (const list of [[...atlas, ...unteamed], [...unteamed, ...atlas]]) {
      expect(needsTeamSections(list)).toBe(true);
      // "announcements" sorts before "atlas-1-…" in the plain list; in sections, other channels come last.
      const order = names(teamChannelOrder(list, orderOf(), mine));
      expect(order).toHaveLength(list.length);
      expect(new Set(order.slice(0, atlas.length))).toEqual(new Set(names(atlas)));
      expect(order.slice(atlas.length)).toEqual(NO_TEAM_CHANNELS);
    }
  });

  it('keeps the plain list when every channel is in the same team', () => plain(atlas));
  it('keeps the plain list when no channel has a team', () => plain(atlas.map(({ team: _, ...c }) => c)));
  it('keeps the plain list without channels', () => plain([]));
});

it('adds up unread and mention counts', () => {
  const list = names(data.channels).slice(0, 3).map((name) => ({ name, public: true, member: true }));
  const counts = unreadLookup([unread(list[0].name, 3, 1), unread(list[2].name, 2), unread('elsewhere', 9, 9)]);
  expect(sumCounts(list, counts)).toEqual({ unreadCount: 5, mentionCount: 1 });
});

it('reuses the rows of unchanged channels', () => {
  const list = data.channels.slice(0, 7);
  const before = buildChannelTree(list);
  const after = reuseNodes(before, buildChannelTree([...list, data.channels[7]]));
  expect(after.slice(0, before.length).every((n, i) => n === before[i])).toBe(true);
  const fewer = reuseNodes(before, buildChannelTree(list.filter((c) => !c.name.endsWith('triage'))));
  expect(fewer.find((n) => n.channel.name.endsWith('-dev'))).not.toBe(before.find((n) => n.channel.name.endsWith('-dev')));
});
