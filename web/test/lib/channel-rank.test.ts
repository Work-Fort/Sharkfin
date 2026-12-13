// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import type { Channel, DM, UnreadCount } from '@workfort/sharkfin-client';
import { buildChannelTree } from '../../src/lib/channel-tree';
import { rankChannelTree, rankChildren, rankDms, unreadLookup } from '../../src/lib/channel-rank';

const ch = (name: string, extra: Partial<Channel> = {}): Channel => ({ name, public: true, member: true, ...extra });
const unread = (channel: string, unreadCount: number, mentionCount = 0): UnreadCount => ({
  channel,
  type: 'channel',
  unreadCount,
  mentionCount,
});

function order(channels: Channel[], unreads: UnreadCount[], search = ''): string[] {
  const map = unreadLookup(unreads);
  return rankChannelTree(buildChannelTree(channels, search), map).flatMap((node) => [
    node.channel.name,
    ...rankChildren(node.children, map).map((c) => c.name),
  ]);
}

describe('channel ranking', () => {
  it('orders mentions, starred, unread, then other, A-Z within each tier', () => {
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
      // Unread does not lift a starred channel above the others in its tier.
      unread('star-b', 4),
    ];
    expect(order(channels, unreads)).toEqual([
      'mention-a', 'mention-b', 'star-a', 'star-b', 'unread-a', 'unread-b', 'alpha', 'Beta', 'zeta',
    ]);
  });

  it('lists each channel once as it moves between tiers', () => {
    const channels = [ch('alpha'), ch('beta', { starred: true }), ch('gamma')];
    expect(order(channels, [])).toEqual(['beta', 'alpha', 'gamma']);
    expect(order(channels, [unread('gamma', 1, 1), unread('beta', 1)])).toEqual(['gamma', 'beta', 'alpha']);
    expect(order(channels, [unread('beta', 1, 1)])).toEqual(['beta', 'alpha', 'gamma']);
    expect(order([ch('alpha'), ch('beta'), ch('gamma', { starred: true })], [])).toEqual(['gamma', 'alpha', 'beta']);
  });

  it('promotes a parent to its best child tier and ranks children', () => {
    const child = (parent: string, short: string, extra: Partial<Channel> = {}) =>
      ch(`${parent}-${short}`, { parentName: parent, ...extra });
    const channels = [
      ch('aaa'),
      ch('mmm'),
      ch('zzz'),
      child('zzz', 'a'),
      child('zzz', 'b', { starred: true }),
      child('zzz', 'c'),
    ];
    expect(order(channels, [])).toEqual(['zzz', 'zzz-b', 'zzz-a', 'zzz-c', 'aaa', 'mmm']);
    expect(order(channels, [unread('zzz-c', 1, 1), unread('mmm', 1)])).toEqual([
      'zzz', 'zzz-c', 'zzz-b', 'zzz-a', 'mmm', 'aaa',
    ]);
    // Search keeps the ranking across matching groups.
    expect(order(channels, [unread('mmm', 1)], 'm')).toEqual(['mmm']);
    expect(order([ch('ma'), ch('mb', { starred: true })], [], 'm')).toEqual(['mb', 'ma']);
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
