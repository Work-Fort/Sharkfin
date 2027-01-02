// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, it, expect, vi } from 'vitest';
import { render } from '@solidjs/web';
import { createSignal, flush } from 'solid-js';
import type { Channel, DM, UnreadCount } from '@workfort/sharkfin-client';
import { ChannelSidebar } from '../../src/components/sidebar';

const AMY: DM[] = [{ channel: 'dm-1', participants: ['amy', 'me'] }];

function setup(initial?: Channel[], activeChannel = 'alpha', initialDms = AMY) {
  const [channels, setChannels] = createSignal<Channel[]>(
    initial ?? [
      { name: 'alpha', public: true, member: true },
      { name: 'beta', public: true, member: true, starred: true },
      { name: 'gamma', public: true, member: true },
      { name: 'gamma-sub', public: true, member: true, parentName: 'gamma' },
    ],
  );
  const [unreads, setUnreads] = createSignal<UnreadCount[]>([]);
  const dms = initialDms;
  const onSelect = vi.fn();
  const onStar = vi.fn();
  const el = document.createElement('div');
  document.body.appendChild(el);
  const dispose = render(
    () => (
      <ChannelSidebar
        channels={channels()} dms={dms} unreads={unreads()} users={[]}
        activeChannel={activeChannel} onSelectChannel={onSelect} onToggleStar={onStar}
        onNewChannel={() => {}} onNewSubChannel={() => {}}
        currentUsername="me"
      />
    ),
    el,
  );
  const panel = () => el.querySelector('void-tabs-content[value="channels"] .sf-sidebar__panel')!;
  const names = (list: Element | null) =>
    list
      ? Array.from(list.querySelectorAll('void-list-item')).map((r) => r.getAttribute('data-channel'))
      : null;
  const starredList = () => panel().querySelector('void-list[aria-label="Starred channels"]');
  const channelList = () => panel().querySelector('void-list[aria-label="Channels"]');
  const label = (name: string) =>
    el.querySelector(`void-list-item[data-channel="${name}"] .sf-channel__name`)?.textContent;
  const button = (label: string) => el.querySelector(`void-button[aria-label="${label}"]`) as HTMLElement;
  const search = (value: string) => {
    el.querySelector('void-input[type="search"]')!.dispatchEvent(
      new CustomEvent('void-input', { bubbles: true, detail: { value } }),
    );
    flush();
  };
  return {
    el,
    panel,
    mentions: () => names(panel().querySelector('void-list[aria-label="Mentions"]')),
    starred: () => names(starredList()),
    rows: () => names(channelList()),
    starredList,
    channelList,
    label,
    button,
    search,
    setChannels,
    setUnreads,
    onSelect,
    onStar,
    cleanup: () => {
      dispose();
      el.remove();
    },
  };
}

/** Document order of two nodes: negative when a comes first. */
const before = (a: Node, b: Node) => (a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1);

describe('ChannelSidebar starred section', () => {
  it('shows New channel first, then starred channels, a divider and the labelled rest, each once', () => {
    const t = setup();
    expect(t.starred()).toEqual(['beta']);
    expect(t.rows()).toEqual(['alpha', 'gamma', 'gamma-sub']);
    const section = t.panel().querySelector('[data-section="starred"]')!;
    expect(section.querySelector('.sf-sidebar__section-head h3')?.textContent).toBe('Starred channels');
    const channels = t.panel().querySelector('[data-section="channels"]')!;
    expect(channels.querySelector('.sf-sidebar__section-head h3')?.textContent).toBe('Channels');
    expect(channels.contains(t.channelList())).toBe(true);
    const newBtn = t.panel().querySelector('.sf-sidebar__tab-action')!;
    const divider = t.panel().querySelector('void-divider')!;
    expect(t.panel().firstElementChild).toBe(newBtn);
    expect(before(newBtn, section)).toBe(-1);
    expect(before(t.starredList()!, divider)).toBe(-1);
    expect(before(divider, channels)).toBe(-1);
    expect(t.el.querySelectorAll('void-list-item[data-channel="beta"]').length).toBe(1);
    t.cleanup();
  });

  it('hides the heading, list and divider when nothing starred matches', () => {
    const t = setup([
      { name: 'alpha', public: true, member: true },
      { name: 'beta', public: true, member: true },
    ]);
    expect(t.panel().querySelector('[data-section="starred"]')).toBeNull();
    expect(t.panel().querySelector('void-divider')).toBeNull();
    expect(t.rows()).toEqual(['alpha', 'beta']);
    t.cleanup();

    const s = setup();
    s.search('alp');
    expect(s.panel().querySelector('[data-section="starred"]')).toBeNull();
    expect(s.panel().querySelector('void-divider')).toBeNull();
    expect(s.rows()).toEqual(['alpha']);
    s.search('bet');
    expect(s.starred()).toEqual(['beta']);
    expect(s.rows()).toEqual([]);
    s.cleanup();
  });

  it('keeps starred channels A-Z whatever is unread', () => {
    const starred = ['zed', 'bee', 'ant'].map((name) => ({ name, public: true, member: true, starred: true }));
    const t = setup([...starred, { name: 'plain', public: true, member: true }]);
    expect(t.starred()).toEqual(['ant', 'bee', 'zed']);
    const beeRow = t.el.querySelector('void-list-item[data-channel="bee"]')!;
    t.setUnreads([
      { channel: 'zed', type: 'channel', unreadCount: 2, mentionCount: 0 },
      { channel: 'bee', type: 'channel', unreadCount: 1, mentionCount: 0 },
    ]);
    flush();
    expect(t.starred()).toEqual(['ant', 'bee', 'zed']);
    // The row stays, only its badge is new.
    expect(t.el.querySelector('void-list-item[data-channel="bee"]')).toBe(beeRow);
    expect(beeRow.querySelector('void-badge')?.textContent).toBe('1');
    t.cleanup();
  });

  it('shows full names for a starred sub-channel and for an orphaned unstarred one', () => {
    const t = setup([
      { name: 'gamma', public: true, member: true, starred: true },
      { name: 'gamma-sub', public: true, member: true, parentName: 'gamma' },
      { name: 'delta', public: true, member: true },
      { name: 'delta-x', public: true, member: true, parentName: 'delta', starred: true },
    ]);
    expect(t.starred()).toEqual(['delta-x', 'gamma']);
    expect(t.rows()).toEqual(['delta', 'gamma-sub']);
    expect(t.label('delta-x')).toBe('delta-x');
    expect(t.label('gamma-sub')).toBe('gamma-sub');
    // Starred rows keep the row's controls: gamma can still get a sub-channel.
    expect(t.button('New sub-channel in #gamma')).toBeTruthy();
    expect(t.button('New sub-channel in #delta-x')).toBeNull();
    t.cleanup();
  });

  it('moves rows between sections on star changes without selecting or switching tabs', () => {
    const t = setup();
    const tabs = t.el.querySelector('void-tabs') as HTMLElement & { value?: string };
    const tab = () => tabs.value ?? tabs.getAttribute('value');
    t.setChannels((prev) => prev.map((c) => (c.name === 'gamma' ? { ...c, starred: true } : c)));
    flush();
    expect(t.starred()).toEqual(['beta', 'gamma']);
    expect(t.rows()).toEqual(['alpha', 'gamma-sub']);
    t.setChannels((prev) => prev.map((c) => ({ ...c, starred: false })));
    flush();
    expect(t.starredList()).toBeNull();
    expect(t.rows()).toEqual(['alpha', 'beta', 'gamma', 'gamma-sub']);
    expect(t.onSelect).not.toHaveBeenCalled();
    expect(tab()).toBe('channels');
    t.cleanup();
  });

  it('marks the active starred row once', () => {
    const t = setup(undefined, 'beta');
    const current = t.el.querySelectorAll('[aria-current="page"]');
    expect(current.length).toBe(1);
    expect(current[0].getAttribute('data-channel')).toBe('beta');
    expect(current[0].closest('void-list')?.getAttribute('aria-label')).toBe('Starred channels');
    t.cleanup();
  });
});

describe('ChannelSidebar mentions section', () => {
  const mention = (channel: string): UnreadCount => ({ channel, type: 'channel', unreadCount: 1, mentionCount: 1 });

  it('lists channels with mentions flat on top as well, and moves no other row for it', () => {
    const t = setup();
    const permanent = () => [
      ...t.panel().querySelectorAll('[data-section="starred"] void-list-item, [data-section="channels"] void-list-item'),
    ];
    const kept = permanent();
    expect(t.mentions()).toBeNull();
    t.setUnreads([mention('gamma-sub'), mention('beta')]);
    flush();
    expect(t.mentions()).toEqual(['beta', 'gamma-sub']);
    expect(t.label('gamma-sub'), 'the full name in Mentions').toBe('gamma-sub');
    expect(t.starred()).toEqual(['beta']);
    expect(t.rows()).toEqual(['alpha', 'gamma', 'gamma-sub']);
    expect(permanent(), 'the very same rows').toEqual(kept);
    expect(permanent().every((r, i) => r === kept[i])).toBe(true);
    const badges = [...t.el.querySelectorAll('void-list-item[data-channel="beta"] void-badge')];
    expect(badges.map((b) => b.textContent?.trim()), 'both rows show the mention').toEqual(['@1', '@1']);
    const ids = [...t.el.querySelectorAll('[id]')].map((n) => n.id);
    expect(new Set(ids).size, 'no id twice').toBe(ids.length);
    const section = t.panel().querySelector('[data-section="mentions"]')!;
    expect(section.querySelector('h3')?.textContent).toBe('Mentions');
    expect(section.nextElementSibling?.localName).toBe('void-divider');
    expect(before(section, t.channelList()!)).toBe(-1);
    t.setUnreads([]);
    flush();
    expect(t.mentions()).toBeNull();
    expect(t.starred()).toEqual(['beta']);
    expect(t.rows()).toEqual(['alpha', 'gamma', 'gamma-sub']);
    expect(permanent().every((r, i) => r === kept[i])).toBe(true);
    t.cleanup();
  });

  it('opens the channel from either row', () => {
    const t = setup();
    t.setUnreads([mention('beta')]);
    flush();
    const rows = [...t.el.querySelectorAll('void-list-item[data-channel="beta"]')];
    expect(rows).toHaveLength(2);
    for (const [i, row] of rows.entries()) {
      row.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(t.onSelect).toHaveBeenCalledTimes(i + 1);
      expect(t.onSelect).toHaveBeenLastCalledWith('beta');
    }
    t.cleanup();
  });

  it('scrolls to the permanent row of a channel opened from elsewhere', async () => {
    const scrolled: Element[] = [];
    const original = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function (this: Element) {
      scrolled.push(this);
    };
    try {
      const t = setup(undefined, 'beta');
      t.setUnreads([mention('beta')]);
      flush();
      await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
      expect(t.mentions()).toEqual(['beta']);
      expect(scrolled.map((el) => el.closest('[data-section]')?.getAttribute('data-section'))).toEqual(['starred']);
      t.cleanup();
    } finally {
      Element.prototype.scrollIntoView = original;
    }
  });

  it('is above Starred channels and leaves the sub-channels of a parent under it', () => {
    const t = setup();
    t.setUnreads([mention('gamma')]);
    flush();
    expect(t.mentions()).toEqual(['gamma']);
    expect(before(t.panel().querySelector('[data-section="mentions"]')!, t.starredList()!)).toBe(-1);
    expect(t.rows()).toEqual(['alpha', 'gamma', 'gamma-sub']);
    expect(t.label('gamma-sub')).toBe('sub');
    expect(t.el.querySelector('.sf-channel-item--child')?.getAttribute('data-channel')).toBe('gamma-sub');
    t.cleanup();
  });

  it('is filtered by the search', () => {
    const t = setup();
    t.setUnreads([mention('gamma'), mention('beta')]);
    flush();
    t.search('bet');
    expect(t.mentions()).toEqual(['beta']);
    expect(t.starred()).toEqual(['beta']);
    t.search('alp');
    expect(t.mentions()).toBeNull();
    expect(t.rows()).toEqual(['alpha']);
    t.cleanup();
  });
});

describe('ChannelSidebar DM sections', () => {
  const dm = (peer: string, starred = false): DM => ({ channel: `dm-${peer}`, participants: [peer, 'me'], starred });
  const unread = (peer: string, mentionCount = 0): UnreadCount => ({
    channel: `dm-${peer}`,
    type: 'dm',
    unreadCount: 1,
    mentionCount,
  });

  it('lists unread DMs on top, each once, and keeps both lists A-Z whatever is starred', () => {
    const t = setup(undefined, 'alpha', [dm('dora'), dm('carl', true), dm('Bea'), dm('abe'), dm('eve', true)]);
    const section = (key: string) => t.el.querySelector(`void-tabs-content[value="dms"] [data-section="${key}"]`);
    const peers = (key: string) => {
      const found = section(key);
      return found && [...found.querySelectorAll('.sf-dm__name')].map((n) => n.textContent);
    };
    expect(section('unread-dms')).toBeNull();
    expect(section('dms')!.querySelector('h3')?.textContent).toBe('Direct messages');
    expect(peers('dms')).toEqual(['abe', 'Bea', 'carl', 'dora', 'eve']);

    t.setUnreads([unread('eve'), unread('Bea', 1)]);
    flush();
    expect(section('unread-dms')!.querySelector('h3')?.textContent).toBe('Unread');
    expect(section('unread-dms')!.nextElementSibling?.localName).toBe('void-divider');
    expect(before(section('unread-dms')!, section('dms')!)).toBe(-1);
    expect(peers('unread-dms')).toEqual(['Bea', 'eve']);
    expect(peers('dms')).toEqual(['abe', 'carl', 'dora']);
    expect(t.button('Unstar DM with @eve')).toBeTruthy();

    t.search('e');
    expect(peers('unread-dms')).toEqual(['Bea', 'eve']);
    expect(peers('dms')).toEqual(['abe']);
    t.search('');
    t.setUnreads([]);
    flush();
    expect(section('unread-dms')).toBeNull();
    expect(peers('dms')).toEqual(['abe', 'Bea', 'carl', 'dora', 'eve']);
    t.cleanup();
  });
});

describe('ChannelSidebar stars', () => {
  it('toggles stars without opening the row', () => {
    const t = setup();
    expect(t.button('Unstar #beta').getAttribute('aria-pressed')).toBe('true');
    expect(t.button('Unstar #beta').classList.contains('sf-star--on')).toBe(true);
    for (const [label, channel, next] of [
      ['Unstar #beta', 'beta', false],
      ['Star #gamma', 'gamma', true],
      ['Star #gamma-sub', 'gamma-sub', true],
      ['Star DM with @amy', 'dm-1', true],
    ] as const) {
      const btn = t.button(label);
      btn.click();
      btn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(t.onStar).toHaveBeenLastCalledWith(channel, next);
    }
    expect(t.onSelect).not.toHaveBeenCalled();
    t.cleanup();
  });

  it('stays on the browsed tab when the lists change', () => {
    const t = setup();
    const tabs = t.el.querySelector('void-tabs') as HTMLElement & { value?: string };
    const tab = () => tabs.value ?? tabs.getAttribute('value');
    tabs.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'dms' } }));
    t.setChannels((prev) => prev.map((c) => (c.name === 'gamma' ? { ...c, starred: true } : c)));
    expect(tab()).toBe('dms');
    t.cleanup();
  });
});

describe('ChannelSidebar with a touch screen', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('has one menu in each row, with the star and the new sub-channel in it', () => {
    vi.stubGlobal('matchMedia', (media: string) => ({
      matches: media === '(any-pointer: coarse)',
      media,
      addEventListener: () => {},
      removeEventListener: () => {},
    }));
    const t = setup();
    expect(t.el.querySelectorAll('.sf-channel__star, .sf-channel__add-sub')).toHaveLength(0);
    const rows = [...t.el.querySelectorAll('.sf-channel-item, .sf-dm-item')];
    for (const row of rows) expect(row.querySelectorAll('.sf-channel__menu')).toHaveLength(1);
    const menu = (row: Element) => row.querySelector('.sf-channel__menu')!;
    const items = (row: Element) => {
      menu(row).dispatchEvent(new CustomEvent('void-open', { detail: { reason: 'trigger' } }));
      flush();
      return [...menu(row).querySelectorAll('void-dropdown-menu-item')].map((i) => i.textContent);
    };
    const channel = (name: string) => t.el.querySelector(`[data-channel="${name}"]`)!;
    const dm = t.el.querySelector('.sf-dm-item')!;
    expect(items(channel('beta'))).toEqual(['Unstar', 'New sub-channel']);
    expect(items(channel('gamma-sub'))).toEqual(['Star']);
    expect(items(dm)).toEqual(['Star']);
    const choose = (row: Element, value: string) =>
      menu(row).dispatchEvent(new CustomEvent('void-select', { bubbles: true, detail: { value } }));
    choose(channel('beta'), 'star');
    expect(t.onStar).toHaveBeenLastCalledWith('beta', false);
    choose(dm, 'star');
    expect(t.onStar).toHaveBeenLastCalledWith('dm-1', true);
    expect(t.onSelect).not.toHaveBeenCalled();
    t.cleanup();
  });
});
