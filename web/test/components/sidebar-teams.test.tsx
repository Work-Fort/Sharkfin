// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { render } from '@solidjs/web';
import { createSignal, flush } from 'solid-js';
import type { Channel, ChannelTeam, UnreadCount } from '@workfort/sharkfin-client';
import { ChannelSidebar } from '../../src/components/sidebar';
import { saveLastChannel } from '../../src/lib/last-channel';
import { readPreferences, resetPagePreferences } from '../../src/lib/preferences';
import { resetTeamSections } from '../../src/stores/team-sections';
import { NO_TEAM_CHANNELS, teamData, unread } from '../team-data';

const data = teamData();
let dispose = () => {};

beforeEach(() => {
  resetPagePreferences();
  resetTeamSections();
});
afterEach(() => {
  dispose();
  document.body.innerHTML = '';
});

function show(active: string, opts: { channels?: Channel[]; unreads?: UnreadCount[]; can?: (p: string) => boolean; onNewTeamChannel?: (team: ChannelTeam) => void; live?: () => Channel[] } = {}) {
  dispose();
  const el = document.body.appendChild(document.createElement('div'));
  const [channel, setChannel] = createSignal(active);
  const [unreads, setUnreads] = createSignal(opts.unreads ?? []);
  dispose = render(
    () => (
      <ChannelSidebar
        channels={opts.live?.() ?? opts.channels ?? data.channels}
        myTeams={data.myTeams}
        dms={[]}
        users={data.users}
        unreads={unreads()}
        activeChannel={channel()}
        onSelectChannel={setChannel}
        currentUsername="me"
        can={opts.can}
        onNewTeamChannel={opts.onNewTeamChannel}
      />
    ),
    el,
  );
  flush();
  const section = (slug: string) => {
    const id = data.teams.find((t) => t.slug === slug)?.id ?? slug;
    return el.querySelector<HTMLElement>(`[data-team="${id}"]`);
  };
  const act = (fn: () => void) => {
    fn();
    flush();
  };
  return {
    el,
    section,
    act,
    open: (name: string) => act(() => setChannel(name)),
    setUnreads: (u: UnreadCount[]) => act(() => setUnreads(u)),
    toggle: (slug: string) =>
      act(() => section(slug)!.querySelector('.sf-channel__chevron')!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }))),
    more: (scope: Element) =>
      act(() => [...scope.querySelectorAll('.sf-teams__more')].at(-1)!.dispatchEvent(new CustomEvent('void-click'))),
    isOpen: (slug: string) => section(slug)?.querySelector('.sf-channel__chevron')?.getAttribute('aria-expanded'),
    titles: () => [...el.querySelectorAll('.sf-team__head h3')].map((h) => h.textContent),
    rows: (scope: Element = el) => [...scope.querySelectorAll<HTMLElement>('[data-channel]')].map((r) => r.dataset.channel!),
  };
}

const reload = (active: string) => {
  resetTeamSections();
  return show(active);
};

describe('team sections', () => {
  it('opens the current team and collapses the others, five quiet teams and other channels', () => {
    const s = show('cobalt-1-dev');
    expect(s.titles()).toEqual(['Atlas 1', 'Beacon 1', 'Cobalt 1', 'Delta 1', 'Ember 1', 'Other channels']);
    expect(s.isOpen('cobalt-1')).toBe('true');
    expect(s.rows()).toEqual([
      'cobalt-1-design', 'cobalt-1-dev', 'cobalt-1-dev-nightly', 'cobalt-1-dev-triage', 'cobalt-1-general',
    ]);
    expect(s.section('cobalt-1')!.textContent).toContain('Show 2 more channels');
    expect(s.el.textContent).toContain('Show 95 more teams');
  });

  it('reaches every channel once through the "Show more" rows', () => {
    const s = show('cobalt-1-dev');
    s.more(s.el);
    for (const t of data.teams) if (t.slug !== 'cobalt-1') s.toggle(t.slug);
    s.toggle('none');
    for (const head of s.el.querySelectorAll('.sf-team')) if (head.querySelector('.sf-teams__more')) s.more(head);
    const rows = s.rows();
    expect(rows).toHaveLength(data.channels.length);
    expect(new Set(rows)).toEqual(new Set(data.channels.map((c) => c.name)));
  });

  it('remembers what was opened and closed, but not what a channel opened', () => {
    const s = show('cobalt-1-dev');
    s.toggle('atlas-1');
    s.toggle('cobalt-1');
    s.open('beacon-1-dev');
    expect(s.isOpen('beacon-1')).toBe('true');
    const again = reload('cobalt-1-general');
    expect([again.isOpen('atlas-1'), again.isOpen('beacon-1')]).toEqual(['true', 'false']);
    expect(again.isOpen('cobalt-1'), 'opened by its channel').toBe('true');
    again.toggle('cobalt-1');
    // As Chat does for the open channel.
    saveLastChannel(data.channels.find((c) => c.name === 'cobalt-1-general')!.uuid ?? 'cobalt-1-general');
    expect(reload('cobalt-1-general').isOpen('cobalt-1'), 'closed by hand, same channel').toBe('false');
  });

  it('shows the counts of a collapsed team and the team of an opened channel', () => {
    const s = show('cobalt-1-dev', { unreads: [unread('iris-1-dev', 4), unread('onyx-1-dev-triage', 3)] });
    expect(s.titles().slice(-3)).toEqual(['Iris 1', 'Onyx 1', 'Other channels']);
    expect(s.section('onyx-1')!.querySelector('void-badge')!.textContent).toBe('3');
    expect(s.section('iris-1')!.querySelector('void-badge')!.textContent).toBe('4');
    s.open('tundra-5-releases');
    expect(s.isOpen('tundra-5')).toBe('true');
    expect(s.rows(s.section('tundra-5')!)).toEqual(['tundra-5-general', 'tundra-5-releases']);
  });

  it('lists a channel with mentions on top as well as in its team, and changes no order for it or for unread messages', () => {
    const s = show('cobalt-1-dev');
    const before = s.titles();
    const cobalt = s.rows(s.section('cobalt-1')!);
    const mentions = () => s.el.querySelector('[data-section="mentions"]');
    expect(mentions()).toBeNull();
    s.setUnreads([unread('ember-1-dev', 2), unread('cobalt-1-general', 1, 1), unread('onyx-1-dev', 2, 1)]);
    expect(s.titles(), 'and the team of an unread channel').toEqual([...before.slice(0, -1), 'Onyx 1', 'Other channels']);
    expect(s.section('ember-1')!.querySelector('void-badge')!.textContent).toBe('2');
    expect(s.rows(mentions()!)).toEqual(['cobalt-1-general', 'onyx-1-dev']);
    expect(s.rows(s.section('cobalt-1')!)).toEqual(cobalt);
    expect(s.section('onyx-1')!.querySelector('void-badge')!.textContent, 'a closed team counts them').toBe('2');
    s.setUnreads([]);
    expect(mentions()).toBeNull();
    expect(s.titles()).toEqual(before);
    expect(s.rows(s.section('cobalt-1')!)).toEqual(cobalt);
  });

  it('keeps a team in place when the only channel joined in it has mentions', () => {
    const channels = data.channels.map((c) => (c.name === 'atlas-2-dev' ? { ...c, member: true } : c));
    const s = show('cobalt-1-dev', { channels });
    const before = s.titles();
    expect(before[1]).toBe('Atlas 2');
    s.setUnreads([unread('atlas-2-dev', 1, 1)]);
    expect(s.titles()).toEqual(before);
  });

  it('keeps the rows themselves when only counts change', () => {
    const s = show('cobalt-1-dev');
    const row = s.el.querySelector('[data-channel="cobalt-1-general"]');
    s.setUnreads([unread('cobalt-1-releases', 2)]);
    expect(s.rows(s.section('cobalt-1')!).at(-1)).toBe('cobalt-1-releases');
    expect(s.el.querySelector('[data-channel="cobalt-1-general"]')).toBe(row);
  });

  it('keeps the order of the teams when channels are opened', () => {
    const s = show('cobalt-1-dev');
    const before = s.titles();
    s.open('ember-1-dev');
    expect(s.titles()).toEqual(before);
    s.open('tundra-5-releases');
    expect(s.titles()).toEqual([...before.slice(0, -1), 'Tundra 5', 'Other channels']);
  });

  it('keeps starred channels on top, once', () => {
    const channels = data.channels.map((c) => (c.name === 'cobalt-1-dev' ? { ...c, starred: true } : c));
    const s = show('cobalt-1-dev', { channels });
    expect(s.rows()[0]).toBe('cobalt-1-dev');
    expect(s.rows().filter((n) => n === 'cobalt-1-dev')).toHaveLength(1);
  });

  it('has a section for one team and one for the channels without a team', () => {
    const channels = data.channels.filter((c) => !c.team || c.team.slug === 'atlas-1');
    const s = show('atlas-1-dev', { channels });
    expect(s.titles()).toEqual(['Atlas 1', 'Other channels']);
    expect(s.el.querySelector('[data-section="channels"]')).toBeNull();
    expect([s.isOpen('atlas-1'), s.isOpen('none')]).toEqual(['true', 'false']);
    s.toggle('none');
    expect(s.rows(s.section('none')!)).toEqual(NO_TEAM_CHANNELS);
    s.toggle('atlas-1');
    expect(s.rows()).toEqual(NO_TEAM_CHANNELS);
  });

  it('is the plain list when all channels are in one team, or none is', () => {
    const one = data.channels.filter((c) => c.team?.slug === 'atlas-1');
    for (const channels of [one, one.map(({ team: _, ...c }) => c)]) {
      const s = show('atlas-1-dev', { channels });
      expect(s.el.querySelector('.sf-teams, .sf-team')).toBeNull();
      expect(s.el.querySelector('[data-section="channels"] h3')!.textContent).toBe('Channels');
      expect(s.rows()).toHaveLength(one.length);
    }
  });
});

describe('the + of a team', () => {
  it('starts a channel in that team without folding it, and is missing for other channels', () => {
    const picked: string[] = [];
    const { el, section, act } = show('cobalt-1-dev', { onNewTeamChannel: (t) => picked.push(t.slug) });
    const chevron = section('cobalt-1')!.querySelector('.sf-channel__chevron')!;
    const add = section('cobalt-1')!.querySelector('.sf-team__add')!;
    act(() => {
      add.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      add.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    });
    expect(picked).toEqual(['cobalt-1']);
    expect(chevron.getAttribute('aria-expanded')).toBe('true');
    expect(el.querySelector('[data-team="none"] .sf-team__add')).toBeNull();
  });

  it('needs the rights to create channels and to set teams', () => {
    for (const missing of ['create_channel', 'set_channel_team']) {
      const { el } = show('cobalt-1-dev', { can: (p) => p !== missing, onNewTeamChannel: () => {} });
      expect(el.querySelector('.sf-team')).not.toBeNull();
      expect(el.querySelector('.sf-team__add')).toBeNull();
    }
  });
});

it('opens the section the current channel moves to', () => {
  const [channels, setChannels] = createSignal(data.channels);
  const { section, act, toggle } = show('cobalt-1-dev', { live: channels });
  const isOpen = (slug: string) => section(slug)!.querySelector('.sf-channel__chevron')!.getAttribute('aria-expanded');
  toggle('atlas-1');
  toggle('atlas-1');
  expect(isOpen('atlas-1')).toBe('false');
  const atlas = data.teams.find((t) => t.slug === 'atlas-1');
  act(() => setChannels((prev) => prev.map((c) => (c.name === 'cobalt-1-dev' ? { ...c, team: atlas } : c))));
  expect(isOpen('atlas-1')).toBe('true');
  // Other changes leave a section closed by hand alone.
  toggle('atlas-1');
  act(() => setChannels((prev) => [...prev]));
  expect(isOpen('atlas-1')).toBe('false');
});
