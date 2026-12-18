// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import type { Channel, DM, UnreadCount } from '@workfort/sharkfin-client';
import {
  rankChannelTree,
  rankChildren,
  rankDms,
  rankStarredChannels,
  sidebarChannelOrder,
  unreadLookup,
  unstarredChannelTree,
} from '../../src/lib/channel-rank';

const ch = (name: string, extra: Partial<Channel> = {}): Channel => ({ name, public: true, member: true, ...extra });
const unread = (channel: string, unreadCount: number, mentionCount = 0): UnreadCount => ({
  channel,
  type: 'channel',
  unreadCount,
  mentionCount,
});

/** The unstarred Channels list, flattened as the sidebar shows it. */
function order(channels: Channel[], unreads: UnreadCount[], search = ''): string[] {
  const map = unreadLookup(unreads);
  return rankChannelTree(unstarredChannelTree(channels, search), map).flatMap((node) => [
    node.channel.name,
    ...rankChildren(node.children, map).map((c) => c.name),
  ]);
}

function starred(channels: Channel[], unreads: UnreadCount[], search = ''): string[] {
  return rankStarredChannels(channels, unreadLookup(unreads), search).map((c) => c.name);
}

describe('channel ranking', () => {
  it('orders unstarred channels by mentions, unread, then A-Z, leaving starred ones out', () => {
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
      'mention-a', 'mention-b', 'unread-a', 'unread-b', 'alpha', 'Beta', 'zeta',
    ]);
  });

  it('orders starred channels by mentions, unread, then A-Z', () => {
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
    expect(starred(channels, unreads)).toEqual(['s-mention', 's-unread', 's-ant', 's-Bee', 's-zed']);
  });

  it('lists each channel once, in starred or in the tree', () => {
    const channels = [ch('alpha'), ch('beta', { starred: true }), ch('gamma')];
    expect(starred(channels, [])).toEqual(['beta']);
    expect(order(channels, [])).toEqual(['alpha', 'gamma']);
    // An unstarred channel with mentions stays in the tree.
    expect(starred(channels, [unread('gamma', 1, 1)])).toEqual(['beta']);
    expect(order(channels, [unread('gamma', 1, 1)])).toEqual(['gamma', 'alpha']);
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
    const tree = unstarredChannelTree(channels);
    expect(tree.find((n) => n.channel.name === 'gamma-sub')?.children).toEqual([]);
  });

  it('filters both sections by search, matching full and short names', () => {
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
  });

  it('promotes a parent to its best child tier and ranks children', () => {
    const child = (parent: string, short: string, extra: Partial<Channel> = {}) =>
      ch(`${parent}-${short}`, { parentName: parent, ...extra });
    const channels = [ch('aaa'), ch('mmm'), ch('zzz'), child('zzz', 'a'), child('zzz', 'b'), child('zzz', 'c')];
    expect(order(channels, [])).toEqual(['aaa', 'mmm', 'zzz', 'zzz-a', 'zzz-b', 'zzz-c']);
    // The parent rises to its busiest child's tier, but sub-channels stay A-Z.
    expect(order(channels, [unread('zzz-c', 1, 1), unread('mmm', 1)])).toEqual([
      'zzz', 'zzz-a', 'zzz-b', 'zzz-c', 'mmm', 'aaa',
    ]);
    // Search keeps the ranking across matching groups.
    expect(order(channels, [unread('mmm', 1)], 'm')).toEqual(['mmm']);
  });

  it('keeps sub-channels A-Z by short name whatever their unread state (#sharkfin#1787)', () => {
    const sr = 'kazatronics-showrunner';
    const channels = [
      ch(sr),
      ch(`${sr}-editor`, { parentName: sr, displayName: 'editor' }),
      ch(`${sr}-writersroom`, { parentName: sr, displayName: 'writersroom' }),
      ch(`${sr}-screening-room`, { parentName: sr, displayName: 'screening-room' }),
    ];
    const unreads = [unread(`${sr}-writersroom`, 4), unread(`${sr}-screening-room`, 1, 1)];
    const expected = [sr, `${sr}-editor`, `${sr}-screening-room`, `${sr}-writersroom`];
    expect(order(channels, unreads)).toEqual(expected);
    expect(sidebarChannelOrder(channels, unreadLookup(unreads)).map((c) => c.name)).toEqual(expected);
  });

  it('gives the keyboard order of the sidebar: starred, then the tree', () => {
    const channels = [
      ch('alpha'),
      ch('beta', { starred: true }),
      ch('gamma'),
      ch('gamma-sub', { parentName: 'gamma' }),
      ch('zulu', { starred: true }),
    ];
    const map = unreadLookup([unread('gamma-sub', 1, 1), unread('zulu', 1)]);
    expect(sidebarChannelOrder(channels, map).map((c) => c.name)).toEqual([
      'zulu', 'beta', 'gamma', 'gamma-sub', 'alpha',
    ]);
  });

  it('orders DMs unread, starred, then other by peer name', () => {
    const dm = (peer: string, starred = false): DM => ({ channel: `dm-${peer}`, participants: [peer], starred });
    const dms = [dm('dora'), dm('carl', true), dm('bea'), dm('abe'), dm('eve', true)];
    const map = unreadLookup([unread('dm-eve', 1), unread('dm-dora', 2)]);
    expect(rankDms(dms, map, 'me').map((d) => d.channel)).toEqual([
      'dm-dora', 'dm-eve', 'dm-carl', 'dm-abe', 'dm-bea',
    ]);
  });
});
