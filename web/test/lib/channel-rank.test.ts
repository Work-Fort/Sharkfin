// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import type { Channel, DM, UnreadCount } from '@workfort/sharkfin-client';
import {
  rankChannelTree,
  rankChildren,
  rankDms,
  rankMentionedChannels,
  rankStarredChannels,
  remainingChannels,
  sidebarChannelOrder,
  unreadLookup,
} from '../../src/lib/channel-rank';
import { buildChannelTree } from '../../src/lib/channel-tree';

const ch = (name: string, extra: Partial<Channel> = {}): Channel => ({ name, public: true, member: true, ...extra });
const unread = (channel: string, unreadCount: number, mentionCount = 0): UnreadCount => ({
  channel,
  type: 'channel',
  unreadCount,
  mentionCount,
});

/** The Channels list below the other sections, flattened as the sidebar shows it. */
function order(channels: Channel[], search = ''): string[] {
  return rankChannelTree(buildChannelTree(remainingChannels(channels), search)).flatMap((node) => [
    node.channel.name,
    ...rankChildren(node.children).map((c) => c.name),
  ]);
}

function mentioned(channels: Channel[], unreads: UnreadCount[], search = ''): string[] {
  return rankMentionedChannels(channels, unreadLookup(unreads), search).map((c) => c.name);
}

function starred(channels: Channel[], search = ''): string[] {
  return rankStarredChannels(channels, search).map((c) => c.name);
}

describe('channel ranking', () => {
  it('orders the other channels A-Z, those with mentions included, leaving starred ones out', () => {
    const channels = [
      ch('zeta'),
      ch('Beta'),
      ch('unread-b', {}),
      ch('unread-a'),
      ch('star-b', { starred: true }),
      ch('star-a', { starred: true }),
      ch('mention-b'),
      ch('mention-a'),
      ch('alpha'),
    ];
    const unreads = [
      unread('unread-a', 1),
      unread('unread-b', 9),
      unread('mention-a', 1, 1),
      unread('mention-b', 5, 3),
      unread('star-b', 4),
    ];
    expect(order(channels)).toEqual([
      'alpha', 'Beta', 'mention-a', 'mention-b', 'unread-a', 'unread-b', 'zeta',
    ]);
    expect(mentioned(channels, unreads)).toEqual(['mention-a', 'mention-b']);
  });

  it('orders starred channels A-Z, those with mentions included', () => {
    const channels = [
      ch('s-zed', { starred: true }),
      ch('s-Bee', { starred: true }),
      ch('s-unread', { starred: true }),
      ch('s-mention', { starred: true }),
      ch('s-ant', { starred: true }),
      ch('plain'),
      ch('loud'),
    ];
    const unreads = [unread('s-unread', 2), unread('s-mention', 1, 1), unread('loud', 9, 9)];
    expect(starred(channels)).toEqual(['s-ant', 's-Bee', 's-mention', 's-unread', 's-zed']);
    expect(mentioned(channels, unreads)).toEqual(['loud', 's-mention']);
  });

  it('lists a channel with mentions a second time, and leaves it in starred or the tree', () => {
    const channels = [ch('alpha'), ch('beta', { starred: true }), ch('gamma')];
    expect(mentioned(channels, [])).toEqual([]);
    expect(mentioned(channels, [unread('gamma', 1, 1), unread('beta', 2, 1)])).toEqual(['beta', 'gamma']);
    expect(starred(channels)).toEqual(['beta']);
    expect(order(channels)).toEqual(['alpha', 'gamma']);
  });

  it('splits parents and sub-channels by their own star', () => {
    const channels = [
      ch('gamma', { starred: true }),
      ch('gamma-sub', { parentName: 'gamma' }),
      ch('delta'),
      ch('delta-x', { parentName: 'delta', starred: true }),
      ch('delta-y', { parentName: 'delta' }),
    ];
    expect(starred(channels)).toEqual(['delta-x', 'gamma']);
    // gamma-sub is promoted to the top level; delta keeps only its unstarred child.
    expect(order(channels)).toEqual(['delta', 'delta-y', 'gamma-sub']);
  });

  it('filters every section by search, matching full and short names', () => {
    const channels = [
      ch('ops', { starred: true }),
      ch('ops-debug', { parentName: 'ops', displayName: 'debugging' }),
      ch('team'),
      ch('team-alerts', { parentName: 'team', starred: true, displayName: 'pager' }),
    ];
    expect(starred(channels, 'pager')).toEqual(['team-alerts']);
    expect(starred(channels, 'TEAM-AL')).toEqual(['team-alerts']);
    expect(starred(channels, 'debug')).toEqual([]);
    expect(order(channels, 'debug')).toEqual(['ops-debug']);
    expect(starred(channels, 'nothing')).toEqual([]);
    const both = [unread('ops-debug', 1, 1), unread('team-alerts', 1, 1)];
    expect(mentioned(channels, both, 'debug')).toEqual(['ops-debug']);
    expect(mentioned(channels, both, 'TEAM-AL')).toEqual(['team-alerts']);
  });

  it('orders parent groups A-Z, each followed by its sub-channels', () => {
    const child = (short: string) => ch(`zzz-${short}`, { parentName: 'zzz' });
    const channels = [ch('mmm'), ch('zzz'), ch('aaa'), child('c'), child('a'), child('b')];
    expect(order(channels)).toEqual(['aaa', 'mmm', 'zzz', 'zzz-a', 'zzz-b', 'zzz-c']);
  });

  it('keeps the sub-channels of a parent with mentions under it', () => {
    const channels = [ch('gamma'), ch('gamma-sub', { parentName: 'gamma' }), ch('alpha'), ch('zulu')];
    expect(mentioned(channels, [unread('gamma', 1, 1)])).toEqual(['gamma']);
    const tree = rankChannelTree(buildChannelTree(remainingChannels(channels)));
    expect(tree.map((n) => [n.channel.name, n.children.map((c) => c.name)])).toEqual([
      ['alpha', []], ['gamma', ['gamma-sub']], ['zulu', []],
    ]);
  });

  it('orders sub-channels A-Z by short name (#sharkfin#1787)', () => {
    const sr = 'kazatronics-showrunner';
    const channels = [
      ch(sr),
      ch(`${sr}-editor`, { parentName: sr, displayName: 'editor' }),
      ch(`${sr}-writersroom`, { parentName: sr, displayName: 'writersroom' }),
      ch(`${sr}-screening-room`, { parentName: sr, displayName: 'screening-room' }),
    ];
    const expected = [sr, `${sr}-editor`, `${sr}-screening-room`, `${sr}-writersroom`];
    expect(order(channels)).toEqual(expected);
    expect(sidebarChannelOrder(channels).map((c) => c.name)).toEqual(expected);
  });

  it('gives the keyboard order of the sidebar: starred, then the tree, each channel once', () => {
    const channels = [
      ch('alpha'),
      ch('beta', { starred: true }),
      ch('gamma'),
      ch('gamma-sub', { parentName: 'gamma' }),
      ch('zulu', { starred: true }),
    ];
    expect(sidebarChannelOrder(channels).map((c) => c.name)).toEqual(['beta', 'zulu', 'alpha', 'gamma', 'gamma-sub']);
  });

  it('orders DMs unread, then the others, each by peer name and not by star', () => {
    const dm = (peer: string, starred = false): DM => ({ channel: `dm-${peer}`, participants: [peer], starred });
    const dms = [dm('dora'), dm('carl', true), dm('bea'), dm('abe'), dm('eve', true)];
    const map = unreadLookup([unread('dm-eve', 1), unread('dm-dora', 1, 1)]);
    expect(rankDms(dms, map, 'me').map((d) => d.channel)).toEqual([
      'dm-dora', 'dm-eve', 'dm-abe', 'dm-bea', 'dm-carl',
    ]);
  });
});

describe('the order of sub-channels', () => {
  const sub = (short: string, extra: Partial<Channel> = {}) =>
    ch(`dev-${short}`, { uuid: short, parentName: 'dev', parentUuid: 'dev', displayName: short, ...extra });
  const children = [sub('web'), sub('Api'), sub('new'), sub('docs')];
  const names = (list: Channel[]) => list.map((c) => c.uuid);
  const sorted = (...uuids: string[]) => (parent: string) => (parent === 'dev' ? uuids : []);

  it('lists the sorted ones first, then the others A-Z', () => {
    expect(names(rankChildren(children))).toEqual(['Api', 'docs', 'new', 'web']);
    expect(names(rankChildren(children, sorted('web', 'docs')))).toEqual(['web', 'docs', 'Api', 'new']);
    // One that is hidden now takes no place.
    expect(names(rankChildren(children, sorted('hidden', 'web')))).toEqual(['web', 'Api', 'docs', 'new']);
  });

  it('sorts A-Z as the server does', () => {
    const list = [sub('b_c'), sub('b-c'), sub('B'), sub('é'), sub('z')];
    expect(names(rankChildren(list))).toEqual(['B', 'b-c', 'b_c', 'z', 'é']);
  });

  it('is the keyboard order too, and a star takes only its own channel out', () => {
    const channels = [ch('dev', { uuid: 'dev' }), ...children, ch('zeta')];
    const order = sorted('web', 'docs', 'Api', 'new');
    expect(names(sidebarChannelOrder(channels, order))).toEqual(['dev', 'web', 'docs', 'Api', 'new', undefined]);
    const starred = channels.map((c) => (c.uuid === 'docs' ? { ...c, starred: true } : c));
    expect(names(sidebarChannelOrder(starred, order))).toEqual(['docs', 'dev', 'web', 'Api', 'new', undefined]);
  });
});
