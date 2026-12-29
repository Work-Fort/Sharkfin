// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import type { Channel } from '@workfort/sharkfin-client';
import { parentChoices } from '../../src/lib/channel-move';
import { availableTeams } from '../../src/lib/team-sections';

const core = { id: 't1', slug: 'core', name: 'Core' };
const design = { id: 't2', slug: 'design', name: 'design' };
const ch = (name: string, over: Partial<Channel> = {}): Channel => ({ name, public: true, member: true, ...over });

describe('parentChoices', () => {
  const ops = ch('ops', { team: core });
  const sub = ch('ops-debug', { parentName: 'ops', team: core });
  const list = [
    ch('zeta', { team: core }),
    ops,
    sub,
    ch('alpha', { team: design }),
    ch('secret', { public: false, team: core }),
    ch('old', { archived: true, team: core }),
  ];
  const names = (c: Channel, canChangeTeam = true) => parentChoices(c, list, canChangeTeam).map((x) => x.name);

  it('lists active top-level channels A–Z without itself, and no private one for a public channel', () => {
    expect(names(ops)).toEqual(['alpha', 'zeta']);
  });
  it('leaves out the current parent', () => {
    expect(names(sub)).toEqual(['alpha', 'zeta']);
  });
  it('lets a private channel go under a private one', () => {
    expect(names(ch('mine', { public: false }))).toEqual(['alpha', 'ops', 'secret', 'zeta']);
  });
  it('keeps to the same team without the right to change it', () => {
    expect(names(ops, false)).toEqual(['zeta']);
  });
});

describe('availableTeams', () => {
  it('merges own teams with those of the channels, once each, A–Z whatever the case', () => {
    const channels = [ch('a', { team: design }), ch('b', { team: { ...core } }), ch('c')];
    const own = [{ id: 't3', slug: 'beta', name: 'Beta' }, core];
    expect(availableTeams(channels, own).map((t) => t.name)).toEqual(['Beta', 'Core', 'design']);
    expect(availableTeams([ch('c')])).toEqual([]);
  });
});
