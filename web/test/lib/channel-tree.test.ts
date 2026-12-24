// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import type { Channel, UnreadCount } from '@workfort/sharkfin-client';
import {
  buildChannelTree, channelLabel, channelLabelOf, channelLabelWithName,
  channelShortName,
} from '../../src/lib/channel-tree';
import { unreadLookup } from '../../src/lib/channel-rank';
import { sumCounts } from '../../src/lib/team-sections';

describe('channel-tree helpers', () => {
  const channels: Channel[] = [
    { name: 'general', public: true, member: true },
    { name: 'sharkfin', uuid: 'u-sf', public: true, member: true },
    { name: 'sharkfin-ci', parentName: 'sharkfin', displayName: 'ci', public: true, member: true },
    { name: 'sharkfin-debug', parentName: 'sharkfin', public: true, member: false },
    { name: 'orphan-sub', parentName: 'archived-parent', displayName: 'sub', public: true, member: true },
  ];

  it('derives short names and promotes orphaned sub-channels', () => {
    expect(channelShortName(channels[2])).toBe('ci');
    expect(channelShortName(channels[3])).toBe('debug');
    expect(channelShortName(channels[0])).toBe('general');

    const tree = buildChannelTree(channels);
    expect(tree.map((n) => n.channel.name)).toEqual(['general', 'sharkfin', 'orphan-sub']);
    expect(tree[1].children.map((c) => c.name)).toEqual(['sharkfin-ci', 'sharkfin-debug']);
  });

  it('auto-expands parents when search matches a sub-channel', () => {
    const tree = buildChannelTree(channels, 'debug');
    expect(tree).toHaveLength(1);
    expect(tree[0].channel.name).toBe('sharkfin');
    expect(tree[0].autoExpand).toBe(true);
    expect(tree[0].children.map((c) => c.name)).toEqual(['sharkfin-debug']);
  });

  it('rolls up child unread and mention counts', () => {
    const unreads: UnreadCount[] = [
      { channel: 'sharkfin-ci', type: 'channel', unreadCount: 4, mentionCount: 1 },
      { channel: 'sharkfin-debug', type: 'channel', unreadCount: 2, mentionCount: 0 },
    ];
    expect(sumCounts([channels[2], channels[3]], unreadLookup(unreads))).toEqual({
      unreadCount: 6,
      mentionCount: 1,
    });
  });
});

describe('top-level display names', () => {
  const cubed = { name: 'tangledcubed', displayName: 'Tangled³', public: true, member: true };
  const editor = { name: 'show-editor', displayName: 'editor', parentName: 'show', public: true, member: true };
  const ops = { name: 'ops', public: true, member: true };

  it('labels a top-level channel by its display name and a sub-channel by its full name', () => {
    expect([cubed, editor, ops].map(channelLabel)).toEqual(['Tangled³', 'show-editor', 'ops']);
    expect([cubed, editor].map(channelLabelWithName)).toEqual(['#Tangled³ (#tangledcubed)', '#show-editor']);
    expect(channelLabelOf([cubed], 'tangledcubed')).toBe('Tangled³');
    expect(channelLabelOf([cubed], 'dm-1')).toBe('dm-1');
  });

  it('finds a channel by either', () => {
    for (const term of ['tangled³', 'cubed']) {
      expect(buildChannelTree([cubed, editor, ops], term).map((n) => n.channel.name)).toEqual(['tangledcubed']);
    }
  });
});
