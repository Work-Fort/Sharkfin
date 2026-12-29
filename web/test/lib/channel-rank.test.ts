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
function order(channels: Channel[], unreads: UnreadCount[], search = ''): string[] {
  const rest = remainingChannels(channels, unreadLookup(unreads));
  return rankChannelTree(buildChannelTree(rest, search)).flatMap((node) => [
    node.channel.name,
    ...rankChildren(node.children).map((c) => c.name),
  ]);
}

function mentioned(channels: Channel[], unreads: UnreadCount[], search = ''): string[] {
  return rankMentionedChannels(channels, unreadLookup(unreads), search).map((c) => c.name);
}

function starred(channels: Channel[], unreads: UnreadCount[], search = ''): string[] {
  return rankStarredChannels(channels, unreadLookup(unreads), search).map((c) => c.name);
}

describe('channel ranking', () => {
  it('orders the other channels A-Z whatever is unread, leaving starred and mentioned ones out', () => {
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
    expect(order(channels, unreads)).toEqual([
      'alpha', 'Beta', 'unread-a', 'unread-b', 'zeta',
    ]);
    expect(mentioned(channels, unreads)).toEqual(['mention-a', 'mention-b']);
  });

  it('orders starred channels A-Z whatever is unread, without those that have mentions', () => {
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
    expect(starred(channels, unreads)).toEqual(['s-ant', 's-Bee', 's-unread', 's-zed']);
    expect(mentioned(channels, unreads)).toEqual(['loud', 's-mention']);
  });

  it('lists each channel once, in mentions, starred or the tree', () => {
    const channels = [ch('alpha'), ch('beta', { starred: true }), ch('gamma')];
    expect(starred(channels, [])).toEqual(['beta']);
    expect(order(channels, [])).toEqual(['alpha', 'gamma']);
    expect(mentioned(channels, [])).toEqual([]);
    const both = [unread('gamma', 1, 1), unread('beta', 2, 1)];
    expect(mentioned(channels, both)).toEqual(['beta', 'gamma']);
    expect(starred(channels, both)).toEqual([]);
    expect(order(channels, both)).toEqual(['alpha']);
  });

  it('splits parents and sub-channels by their own star', () => {
    const channels = [
      ch('gamma', { starred: true }),
      ch('gamma-sub', { parentName: 'gamma' }),
      ch('delta'),
      ch('delta-x', { parentName: 'delta', starred: true }),
      ch('delta-y', { parentName: 'delta' }),
    ];
    expect(starred(channels, [])).toEqual(['delta-x', 'gamma']);
    // gamma-sub is promoted to the top level; delta keeps only its unstarred child.
    expect(order(channels, [])).toEqual(['delta', 'delta-y', 'gamma-sub']);
  });

  it('filters every section by search, matching full and short names', () => {
    const channels = [
      ch('ops', { starred: true }),
      ch('ops-debug', { parentName: 'ops', displayName: 'debugging' }),
      ch('team'),
      ch('team-alerts', { parentName: 'team', starred: true, displayName: 'pager' }),
    ];
    expect(starred(channels, [], 'pager')).toEqual(['team-alerts']);
    expect(starred(channels, [], 'TEAM-AL')).toEqual(['team-alerts']);
    expect(starred(channels, [], 'debug')).toEqual([]);
    expect(order(channels, [], 'debug')).toEqual(['ops-debug']);
    expect(starred(channels, [], 'nothing')).toEqual([]);
    const both = [unread('ops-debug', 1, 1), unread('team-alerts', 1, 1)];
    expect(mentioned(channels, both, 'debug')).toEqual(['ops-debug']);
    expect(mentioned(channels, both, 'TEAM-AL')).toEqual(['team-alerts']);
    expect(order(channels, both, 'debug')).toEqual([]);
  });

  it('keeps parent groups A-Z when they or their sub-channels are unread', () => {
    const child = (short: string) => ch(`zzz-${short}`, { parentName: 'zzz' });
    const channels = [ch('mmm'), ch('zzz'), ch('aaa'), child('c'), child('a'), child('b')];
    const expected = ['aaa', 'mmm', 'zzz', 'zzz-a', 'zzz-b', 'zzz-c'];
    expect(order(channels, [])).toEqual(expected);
    expect(order(channels, [unread('zzz-c', 5), unread('mmm', 1)])).toEqual(expected);
  });

  it('makes the sub-channels of a parent with mentions top-level rows', () => {
    const channels = [ch('gamma'), ch('gamma-sub', { parentName: 'gamma' }), ch('alpha'), ch('zulu')];
    const unreads = unreadLookup([unread('gamma', 1, 1)]);
    expect(mentioned(channels, [unread('gamma', 1, 1)])).toEqual(['gamma']);
    const tree = rankChannelTree(buildChannelTree(remainingChannels(channels, unreads)));
    expect(tree.map((n) => [n.channel.name, n.children.length])).toEqual([['alpha', 0], ['gamma-sub', 0], ['zulu', 0]]);
  });

  it('keeps sub-channels A-Z by short name whatever their unread state (#sharkfin#1787)', () => {
    const sr = 'kazatronics-showrunner';
    const channels = [
      ch(sr),
      ch(`${sr}-editor`, { parentName: sr, displayName: 'editor' }),
      ch(`${sr}-writersroom`, { parentName: sr, displayName: 'writersroom' }),
      ch(`${sr}-screening-room`, { parentName: sr, displayName: 'screening-room' }),
    ];
    const unreads = [unread(`${sr}-writersroom`, 4), unread(`${sr}-screening-room`, 1)];
    const expected = [sr, `${sr}-editor`, `${sr}-screening-room`, `${sr}-writersroom`];
    expect(order(channels, unreads)).toEqual(expected);
    expect(sidebarChannelOrder(channels, unreadLookup(unreads)).map((c) => c.name)).toEqual(expected);
  });

  it('gives the keyboard order of the sidebar: mentions, starred, then the tree', () => {
    const channels = [
      ch('alpha'),
      ch('beta', { starred: true }),
      ch('gamma'),
      ch('gamma-sub', { parentName: 'gamma' }),
      ch('zulu', { starred: true }),
    ];
    const map = unreadLookup([unread('gamma-sub', 1, 1), unread('zulu', 1)]);
    expect(sidebarChannelOrder(channels, map).map((c) => c.name)).toEqual([
      'gamma-sub', 'beta', 'zulu', 'alpha', 'gamma',
    ]);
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
