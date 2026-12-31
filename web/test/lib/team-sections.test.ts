// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import type { Channel, ChannelTeam, UnreadCount } from '@workfort/sharkfin-client';
import { sidebarChannelOrder, unreadLookup } from '../../src/lib/channel-rank';
import {
  defaultChannels,
  needsTeamSections,
  orderTeams,
  OTHER_CHANNELS,
  ownTeamIds,
  reuseNodes,
  sortableSiblings,
  sumUnreads,
  teamChannelOrder,
  teamSections,
  type ListState,
} from '../../src/lib/team-sections';
import { buildChannelTree } from '../../src/lib/channel-tree';
import { NO_TEAM_CHANNELS, OWN_TEAMS, teamData, unread } from '../team-data';

const data = teamData();
const mine = ownTeamIds(data.channels, data.myTeams);
const state = (unreads: UnreadCount[] = [], active = ''): ListState => ({ unreads: unreadLookup(unreads), active });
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
    const { listed, more } = orderTeams(sections, state(), mine);
    expect(new Set([...listed, ...more])).toEqual(new Set(sections.keys()));
    expect(listed.length + more.length).toBe(sections.size);
  });

  it('orders own teams, then the others, A to Z whatever is unread, with other channels last', () => {
    const unreads = [unread('harbor-1-dev', 4), unread('tundra-5-general', 2), unread('announcements', 9)];
    const { listed, more } = orderTeams(teamSections(data.channels), state(unreads), mine);
    expect(slugs(listed)).toEqual([
      'atlas-1', 'beacon-1', 'cobalt-1', 'delta-1', 'ember-1', 'harbor-1', 'tundra-5', OTHER_CHANNELS,
    ]);
    expect(more).toHaveLength(100 - 7);
    const byName = (own: boolean) =>
      data.teams.filter((t) => mine.has(t.id) === own).sort((a, b) => a.name.localeCompare(b.name)).map((t) => t.id);
    const everyTeam = [...byName(true), ...byName(false)];
    expect(more).toEqual(everyTeam.filter((id) => !listed.includes(id)));
    const all = orderTeams(teamSections(data.channels), state(unreads), mine, true);
    expect(all).toEqual({ listed: [...everyTeam, OTHER_CHANNELS], more: [] });
  });

  it('lists the same quiet teams when one of them becomes unread', () => {
    const sections = teamSections(data.channels);
    expect(orderTeams(sections, state([unread('beacon-1-dev', 3)]), mine)).toEqual(orderTeams(sections, state(), mine));
  });

  it('counts a team with a joined channel as the person\'s own', () => {
    const channels = data.channels.map((c) => (c.name === 'tundra-5-dev' ? { ...c, member: true } : c));
    expect(ownTeamIds(channels, data.myTeams).has(idOf('tundra-5'))).toBe(true);
    expect(mine.has(idOf('tundra-5'))).toBe(false);
    expect(mine.size - 1, 'and the channels without a team').toBe(OWN_TEAMS);
  });

  it('always lists the team of the current channel', () => {
    const sections = teamSections(data.channels);
    const { listed, more } = orderTeams(sections, state([], 'tundra-5-dev-triage'), mine);
    expect(slugs(listed)).toContain('tundra-5');
    expect(more).not.toContain(idOf('tundra-5'));
  });

  it('lists joined, unread, general and current channels first and counts the rest', () => {
    const { channels } = teamSections(data.channels).get(idOf('atlas-1'))!;
    const base = ['atlas-1-general', 'atlas-1-dev', 'atlas-1-design', 'atlas-1-dev-nightly', 'atlas-1-dev-triage'];
    expect(names(defaultChannels(channels, state()))).toEqual(base);
    const order = state([unread('atlas-1-topic-07', 1)], 'atlas-1-topic-09');
    expect(names(defaultChannels(channels, order))).toEqual([...base, 'atlas-1-topic-07', 'atlas-1-topic-09']);
    // A team without a joined channel still shows its general.
    expect(names(defaultChannels(teamSections(data.channels).get(idOf('tundra-5'))!.channels, state()))).toEqual([
      'tundra-5-general',
    ]);
  });

  it('keeps the parent of a listed sub-channel', () => {
    const list = [
      { name: 'p', public: true, member: false },
      { name: 'p-x', parentName: 'p', public: true, member: true },
      { name: 'p-y', parentName: 'p', public: true, member: false },
    ];
    expect(names(defaultChannels(list, state()))).toEqual(['p', 'p-x']);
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
    const order = names(teamChannelOrder(starred, data.myTeams));
    expect(order).toHaveLength(data.channels.length);
    expect(new Set(order).size).toBe(data.channels.length);
    expect(order.slice(0, 5)).toEqual(['ember-1-dev', 'atlas-1-design', 'atlas-1-dev', 'atlas-1-dev-nightly', 'atlas-1-dev-triage']);
    expect(order.slice(-NO_TEAM_CHANNELS.length)).toEqual(NO_TEAM_CHANNELS);
  });
});

describe('when the sidebar has sections', () => {
  const atlas = data.channels.filter((c) => c.team?.slug === 'atlas-1');
  const unteamed = data.channels.filter((c) => !c.team);
  const plain = (list: Channel[]) => {
    expect(needsTeamSections(list)).toBe(false);
    expect(teamChannelOrder(list, data.myTeams)).toEqual(sidebarChannelOrder(list));
  };

  it('has them for several teams', () => {
    expect(needsTeamSections(data.channels)).toBe(true);
    expect(needsTeamSections(data.channels.filter((c) => c.team))).toBe(true);
  });

  it('has them for one team next to channels without a team, whichever comes first', () => {
    for (const list of [[...atlas, ...unteamed], [...unteamed, ...atlas]]) {
      expect(needsTeamSections(list)).toBe(true);
      // "announcements" sorts before "atlas-1-…" in the plain list; in sections, other channels come last.
      const order = names(teamChannelOrder(list, data.myTeams));
      expect(order).toHaveLength(list.length);
      expect(new Set(order.slice(0, atlas.length))).toEqual(new Set(names(atlas)));
      expect(order.slice(atlas.length)).toEqual(NO_TEAM_CHANNELS);
    }
  });

  it('keeps the plain list when every channel is in the same team', () => plain(atlas));
  it('keeps the plain list when no channel has a team', () => plain(atlas.map(({ team: _, ...c }) => c)));
  it('keeps the plain list without channels', () => plain([]));
});

it('adds up unread counts', () => {
  const list = data.channels.slice(0, 3);
  const counts = unreadLookup([unread(list[0].name, 3), unread(list[2].name, 2), unread('elsewhere', 9)]);
  expect(sumUnreads(list, counts)).toBe(5);
});

it('reuses the rows of unchanged channels', () => {
  const list = data.channels.slice(0, 7);
  const before = buildChannelTree(list);
  const after = reuseNodes(before, buildChannelTree([...list, data.channels[7]]));
  expect(after.slice(0, before.length).every((n, i) => n === before[i])).toBe(true);
  const fewer = reuseNodes(before, buildChannelTree(list.filter((c) => !c.name.endsWith('triage'))));
  expect(fewer.find((n) => n.channel.name.endsWith('-dev'))).not.toBe(before.find((n) => n.channel.name.endsWith('-dev')));
});

describe('teamChannelOrder with sorted sub-channels', () => {
  it("follows the reader's order in every team", () => {
    const team = (id: string) => ({ id, slug: id, name: id }) as ChannelTeam;
    const channel = (name: string, extra: Partial<Channel>) => ({ name, uuid: name, public: true, member: true, ...extra }) as Channel;
    const list = ['one', 'two'].flatMap((t) => [
      channel(t, { team: team(t) }),
      ...['a', 'b'].map((c) => channel(`${t}-${c}`, { team: team(t), parentName: t, parentUuid: t, displayName: c })),
    ]);
    const order = (parent: string) => (parent === 'two' ? ['two-b', 'two-a'] : []);
    expect(teamChannelOrder(list, [], order).map((c) => c.name)).toEqual(['one', 'one-a', 'one-b', 'two', 'two-b', 'two-a']);
  });
});

describe('sortableSiblings', () => {
  const ch = (name: string, over: Partial<Channel> = {}): Channel => ({ uuid: `u-${name}`, name, public: true, member: true, ...over });
  const child = (name: string, over: Partial<Channel> = {}) => ch(`film-${name}`, { parentName: 'film', parentUuid: 'u-film', ...over });
  const film = ch('film');
  const [cast, edit, music] = [child('cast'), child('edit'), child('music')];
  const of = (channels: Channel[], c: Channel, order?: () => string[]) => names(sortableSiblings(channels, c, state([], c.name), order));

  it("lists the sub-channels of the same parent in the reader's order", () => {
    const all = [film, music, edit, cast, ch('other')];
    expect(of(all, edit)).toEqual(['film-cast', 'film-edit', 'film-music']);
    expect(of(all, edit, () => ['u-film-music'])).toEqual(['film-music', 'film-cast', 'film-edit']);
  });

  it('is empty where the sidebar has no order menu', () => {
    expect(of([film, cast, edit], film)).toEqual([]);
    expect(of([film, cast], cast)).toEqual([]);
    expect(of([cast, edit], cast), 'parent not visible').toEqual([]);
    expect(of([{ ...film, starred: true }, cast, edit], cast), 'parent starred').toEqual([]);
    const starred = child('cast', { starred: true });
    expect(of([film, starred, edit, music], starred)).toEqual([]);
    expect(of([film, starred, edit, music], edit)).toEqual(['film-edit', 'film-music']);
  });

  it('leaves out siblings behind "Show more channels" of a team', () => {
    const team = { id: 't1', slug: 'studio', name: 'Studio' };
    const inTeam = (c: Channel, over: Partial<Channel> = {}): Channel => ({ ...c, team, ...over });
    const [a, b, c] = [inTeam(cast), inTeam(edit, { member: false }), inTeam(music)];
    expect(of([inTeam(film), a, b, c, ch('lobby')], a)).toEqual(['film-cast', 'film-music']);
  });
});
