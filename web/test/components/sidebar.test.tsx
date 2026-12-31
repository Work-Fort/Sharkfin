// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { render } from '@solidjs/web';
import { ChannelSidebar } from '../../src/components/sidebar';
import type { Channel, DM, UnreadCount, User } from '@workfort/sharkfin-client';

function renderInto(component: () => any) {
  const container = document.createElement('div');
  render(component, container);
  return container;
}

describe('ChannelSidebar', () => {
  const channels: Channel[] = [
    { name: 'general', public: true, member: true },
    { name: 'random', public: true, member: true },
  ];
  const dms: DM[] = [
    { channel: 'dm-1', participants: ['alice-chen', 'me'] },
  ];
  const unreads: UnreadCount[] = [
    { channel: 'general', type: 'public', unreadCount: 3, mentionCount: 1 },
    { channel: 'random', type: 'public', unreadCount: 0, mentionCount: 0 },
  ];
  const users: User[] = [
    { username: 'alice-chen', online: true, type: 'user' },
  ];

  it('renders channel names', () => {
    const el = renderInto(() => (
      <ChannelSidebar
        channels={channels} dms={dms} unreads={unreads} users={users}
        activeChannel="general" onSelectChannel={() => {}}
        currentUsername="me"
      />
    ));
    const names = el.querySelectorAll('[data-section="channels"] .sf-channel__name');
    expect(names.length).toBe(2);
    expect(names[0].textContent).toBe('general');
    expect(names[1].textContent).toBe('random');
  });

  it('marks active channel', () => {
    const el = renderInto(() => (
      <ChannelSidebar
        channels={channels} dms={dms} unreads={unreads} users={users}
        activeChannel="general" onSelectChannel={() => {}}
        currentUsername="me"
      />
    ));
    const items = el.querySelectorAll('void-list-item');
    const selectedItem = Array.from(items).find((item: any) => item.selected || item.hasAttribute('selected'));
    expect(selectedItem?.querySelector('.sf-channel__name')?.textContent).toBe('general');
  });

  it('shows unread badge on channel', () => {
    const el = renderInto(() => (
      <ChannelSidebar
        channels={channels} dms={dms} unreads={unreads} users={users}
        activeChannel="random" onSelectChannel={() => {}}
        currentUsername="me"
      />
    ));
    const badges = el.querySelectorAll('void-badge');
    expect(badges.length).toBeGreaterThan(0);
    expect(badges[0].textContent).toBe('3');
  });

  it('calls onSelectChannel when clicked', () => {
    const onSelect = vi.fn();
    const el = renderInto(() => (
      <ChannelSidebar
        channels={channels} dms={dms} unreads={unreads} users={users}
        activeChannel="general" onSelectChannel={onSelect}
        currentUsername="me"
      />
    ));
    const items = el.querySelectorAll('[data-section="channels"] void-list-item');
    items[1].dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onSelect).toHaveBeenCalledWith('random');
  });

  it('renders DM participants', () => {
    const el = renderInto(() => (
      <ChannelSidebar
        channels={channels} dms={dms} unreads={unreads} users={users}
        activeChannel="general" onSelectChannel={() => {}}
        currentUsername="me"
      />
    ));
    const dmList = el.querySelector('[data-section="dms"] void-list');
    const dmItems = dmList?.querySelectorAll('void-list-item');
    expect(dmItems?.length).toBe(1);
  });

  it('shows away status for online+idle user', () => {
    const usersWithIdle: User[] = [
      { username: 'alice-chen', online: true, type: 'user', state: 'idle' },
    ];
    const dms: DM[] = [
      { channel: 'dm-1', participants: ['alice-chen', 'testuser'] },
    ];
    const el = renderInto(() => (
      <ChannelSidebar
        channels={[]} dms={dms} unreads={[]} users={usersWithIdle}
        activeChannel="" onSelectChannel={() => {}}
        currentUsername="testuser"
      />
    ));
    const dot = el.querySelector('void-status-dot') as any;
    expect(dot?.status ?? dot?.getAttribute('status')).toBe('away');
  });

  it('calls onSelectChannel for every listed channel, joined or not', () => {
    const onSelect = vi.fn();
    const mixedChannels: Channel[] = [
      { name: 'general', public: true, member: true },
      { name: 'public-preview', public: true, member: false },
      { name: 'private-room', public: false, member: false },
    ];
    const el = renderInto(() => (
      <ChannelSidebar
        channels={mixedChannels} dms={dms} unreads={unreads} users={users}
        activeChannel="general" onSelectChannel={onSelect}
        currentUsername="me"
      />
    ));
    const row = (name: string) => el.querySelector(`void-list-item[data-channel="${name}"]`)!;
    row('public-preview').dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onSelect).toHaveBeenCalledWith('public-preview');

    // The server only lists a private channel to those who may read it.
    row('private-room').dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onSelect).toHaveBeenCalledWith('private-room');
  });

  it('marks non-member channels with unjoined class', () => {
    const mixedChannels: Channel[] = [
      { name: 'general', public: true, member: true },
      { name: 'unjoined', public: true, member: false },
    ];
    const el = renderInto(() => (
      <ChannelSidebar
        channels={mixedChannels} dms={[]} unreads={[]} users={[]}
        activeChannel="" onSelectChannel={() => {}}
        currentUsername="me"
      />
    ));
    const names = el.querySelectorAll('.sf-channel__name');
    expect(names[1].classList.contains('sf-channel__name--unjoined')).toBe(true);
  });

  it('filters channels by search term', () => {
    const el = renderInto(() => (
      <ChannelSidebar
        channels={channels} dms={dms} unreads={unreads} users={users}
        activeChannel="general" onSelectChannel={() => {}}
        currentUsername="me"
      />
    ));
    const searchInput = el.querySelector('void-input[type="search"]') as HTMLElement;
    searchInput.dispatchEvent(new CustomEvent('void-input', {
      bubbles: true,
      detail: { value: 'ran' },
    }));

    const names = el.querySelectorAll('.sf-channel__name');
    expect(names.length).toBe(1);
    expect(names[0].textContent).toBe('random');
  });

  it('filters DMs by participant name', () => {
    const testDms: DM[] = [
      { channel: 'dm-1', participants: ['alice-chen', 'me'] },
      { channel: 'dm-2', participants: ['bob-kim', 'me'] },
    ];
    const testUsers: User[] = [
      { username: 'alice-chen', online: true, type: 'user' },
      { username: 'bob-kim', online: true, type: 'user' },
    ];
    const el = renderInto(() => (
      <ChannelSidebar
        channels={[]} dms={testDms} unreads={[]} users={testUsers}
        activeChannel="" onSelectChannel={() => {}}
        currentUsername="me"
      />
    ));
    const searchInput = el.querySelector('void-input[type="search"]') as HTMLElement;
    searchInput.dispatchEvent(new CustomEvent('void-input', {
      bubbles: true,
      detail: { value: 'bob' },
    }));

    const dmList = el.querySelector('[data-section="dms"] void-list');
    const dmItems = dmList?.querySelectorAll('void-list-item');
    expect(dmItems?.length).toBe(1);
  });

  it('shows no channel access when can returns false for channel_list', () => {
    const el = renderInto(() => (
      <ChannelSidebar
        channels={[]} dms={[]} unreads={[]} users={[]}
        activeChannel="" onSelectChannel={() => {}}
        currentUsername="me" can={(p) => p !== 'channel_list'}
      />
    ));
    expect(el.textContent).toContain('No channel access');
  });

  it('shows other participant name in DMs (not current user)', () => {
    const testDms: DM[] = [
      { channel: 'dm-1', participants: ['alice-chen', 'bob-kim'] },
    ];
    const el = renderInto(() => (
      <ChannelSidebar
        channels={[]} dms={testDms} unreads={[]} users={users}
        activeChannel="" onSelectChannel={() => {}}
        currentUsername="bob-kim"
      />
    ));
    const dmItem = el.querySelector('void-list void-list-item .sf-dm__name');
    expect(dmItem?.textContent).toBe('alice-chen');
  });

  it('shows the settings button to everyone', () => {
    const onOpenSettings = vi.fn();
    const el = renderInto(() => (
      <ChannelSidebar
        channels={[]} dms={[]} unreads={[]} users={[]}
        activeChannel="" onSelectChannel={() => {}}
        onOpenSettings={onOpenSettings}
        currentUsername="bob"
        can={(p) => p !== 'manage_roles'}
      />
    ));
    const button = el.querySelector('void-button[aria-label="Settings"]') as HTMLElement;
    button.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onOpenSettings).toHaveBeenCalledOnce();
  });

  it.each([true, false])('puts the buttons on a line above the filter box, and the title only without hideTitle (hideTitle %s)', (hideTitle) => {
    const el = renderInto(() => (
      <ChannelSidebar
        channels={channels} dms={dms} unreads={unreads} users={users}
        activeChannel="general" onSelectChannel={() => {}}
        currentUsername="me" hideTitle={hideTitle} onOpenSettings={() => {}}
      />
    ));
    expect(!!el.querySelector('.sf-sidebar__title')).toBe(!hideTitle);
    const [head, input, ...rest] = [...el.querySelector('.sf-sidebar__top')!.children];
    expect(head!.matches('.sf-sidebar__head')).toBe(true);
    expect(head!.querySelector('void-button[aria-label="Settings"]')).toBeTruthy();
    expect(head!.querySelector('void-button[aria-label="New channel"]')).toBeFalsy();
    expect(input!.matches('void-input[type="search"]')).toBe(true);
    expect(rest).toEqual([]);
    const channelsPanel = el.querySelector('void-tabs-content[value="channels"]');
    expect(channelsPanel?.querySelector('void-button[aria-label="New channel"]')).toBeTruthy();
  });

  it('leaves out the line above the filter box when it would be empty', () => {
    const el = renderInto(() => (
      <ChannelSidebar
        channels={channels} dms={dms} unreads={unreads} users={users}
        activeChannel="general" onSelectChannel={() => {}}
        currentUsername="me" hideTitle={true}
      />
    ));
    expect(el.querySelector('.sf-sidebar__head')).toBeNull();
    expect(el.querySelector('.sf-sidebar__top > void-input')).toBeTruthy();
  });

  it.each([true, false])('names the box Filter channels, with a Search messages row below it (hideTitle %s)', (hideTitle) => {
    const onOpenSearch = vi.fn();
    const el = renderInto(() => (
      <ChannelSidebar
        channels={channels} dms={dms} unreads={unreads} users={users}
        activeChannel="general" onSelectChannel={() => {}}
        currentUsername="me" hideTitle={hideTitle}
        onOpenDecisions={() => {}} onOpenSearch={onOpenSearch} onOpenLatestFeed={() => {}}
      />
    ));
    const input = el.querySelector('void-input')!;
    expect(input.getAttribute('placeholder') ?? (input as any).placeholder).toBe('Filter channels');
    expect(input.getAttribute('aria-label')).toBe('Filter channels');
    expect([...el.querySelectorAll('.sf-sidebar__feed-label')].map((e) => e.textContent)).toEqual(['Decisions', 'Search messages', 'Latest feed']);
    const search = el.querySelector<HTMLElement>('.sf-sidebar__search-item')!;
    expect(search.getAttribute('role')).toBe('button');
    search.click();
    for (const key of ['Enter', ' ']) search.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }));
    expect(onOpenSearch).toHaveBeenCalledTimes(3);
  });

  it('shows urgent @mention badges on channels and unread badges on DMs', () => {
    const testUnreads: UnreadCount[] = [
      { channel: 'general', type: 'public', unreadCount: 5, mentionCount: 2 },
      { channel: 'dm-1', type: 'dm', unreadCount: 1, mentionCount: 0 },
    ];
    const el = renderInto(() => (
      <ChannelSidebar
        channels={channels} dms={dms} unreads={testUnreads} users={users}
        activeChannel="random" onSelectChannel={() => {}}
        currentUsername="me"
      />
    ));
    const genItem = el.querySelector('void-list-item[data-channel="general"]')!;
    expect(genItem.querySelector('.sf-channel__name--mentioned')).toBeTruthy();
    const badges = Array.from(genItem.querySelectorAll('void-badge')).map((b) => ({
      text: b.textContent,
      color: (b as any).color ?? b.getAttribute('color'),
    }));
    expect(badges).toEqual([
      { text: '5', color: 'info' },
      { text: '@2', color: 'error' },
    ]);

    const dmList = el.querySelector('[data-section="unread-dms"] void-list')!;
    const dmBadge = dmList.querySelector('void-badge') as any;
    expect(dmBadge?.textContent).toBe('1');
    expect(dmBadge?.color ?? dmBadge?.getAttribute('color')).toBe('error');
  });

  it('renders 2-tier sub-channels, collapses with rolled-up badges, and triggers onNewSubChannel', () => {
    const treeChannels: Channel[] = [
      { name: 'general', public: true, member: true },
      { name: 'sharkfin', public: true, member: true },
      { name: 'sharkfin-debug', parentName: 'sharkfin', displayName: 'debug', public: true, member: true },
    ];
    const treeUnreads: UnreadCount[] = [
      { channel: 'sharkfin-debug', type: 'channel', unreadCount: 4, mentionCount: 0 },
    ];
    const onSelect = vi.fn();
    const onNewSub = vi.fn();

    const el = renderInto(() => (
      <ChannelSidebar
        channels={treeChannels} dms={[]} unreads={treeUnreads} users={[]}
        activeChannel="general" onSelectChannel={onSelect} onNewSubChannel={onNewSub}
        currentUsername="me"
      />
    ));

    // Expanded by default: indented child shows short display label "debug"; screen readers get the full slug.
    const childRow = el.querySelector('.sf-channel-item--child') as HTMLElement;
    expect(childRow).toBeTruthy();
    expect(childRow.hasAttribute('title')).toBe(false);
    expect(childRow.getAttribute('aria-label')).toBe('#sharkfin-debug');
    expect(childRow.querySelector('.sf-channel__name')?.textContent).toBe('debug');

    // Click chevron collapses child row and shows rolled-up unread badge on parent without switching channel.
    const chevron = el.querySelector('.sf-channel__chevron') as HTMLElement;
    expect(chevron.getAttribute('aria-expanded')).toBe('true');
    chevron.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onSelect).not.toHaveBeenCalled();
    expect(el.querySelector('.sf-channel-item--child')).toBeFalsy();
    expect(chevron.getAttribute('aria-expanded')).toBe('false');
    // The chevron is drawn, not a text glyph: '▾'/'▸' are missing from some UI fonts and show as an empty box.
    expect(chevron.textContent?.trim()).toBe('');
    expect(chevron.querySelector('svg')).toBeTruthy();
    expect(chevron.querySelector('svg')?.getAttribute('aria-hidden')).toBe('true');
    const parentRow = el.querySelector('void-list-item[data-channel="sharkfin"]')!;
    expect(parentRow.classList.contains('sf-channel-item--parent')).toBe(true);
    const generalRow = el.querySelector('void-list-item[data-channel="general"]')!;
    expect(generalRow.classList.contains('sf-channel-item--parent')).toBe(false);
    expect(parentRow.querySelector('void-badge')?.textContent).toBe('4');

    // Click + on parent triggers onNewSubChannel without switching active channel.
    const addSub = parentRow.querySelector('.sf-channel__add-sub') as HTMLElement;
    addSub.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onNewSub).toHaveBeenCalledWith(treeChannels[1]);
    expect(onSelect).not.toHaveBeenCalled();
  });

  it('omits competing void-spacer inside channel, sub-channel, and DM rows so labels get full row width', () => {
    const el = renderInto(() => (
      <ChannelSidebar
        channels={[
          { name: 'infrastructure', public: true, member: true },
          { name: 'infrastructure-alerts', parentName: 'infrastructure', displayName: 'alerts', public: true, member: true },
        ]}
        dms={dms}
        unreads={[]}
        users={users}
        activeChannel="infrastructure"
        onSelectChannel={() => {}}
        currentUsername="me"
      />
    ));
    const listItems = Array.from(el.querySelectorAll('void-list-item'));
    expect(listItems.length).toBeGreaterThanOrEqual(3);
    for (const item of listItems) {
      expect(item.querySelector('void-spacer')).toBeFalsy();
    }
  });

  it('switches Channels and DMs tabs, puts create actions inside each tab, and badges inactive tab unreads', () => {
    const onNewChannel = vi.fn();
    const onNewDM = vi.fn();
    const tabUnreads: UnreadCount[] = [
      { channel: 'general', type: 'public', unreadCount: 5, mentionCount: 2 },
      { channel: 'dm-1', type: 'dm', unreadCount: 1, mentionCount: 0 },
    ];

    const el = renderInto(() => (
      <ChannelSidebar
        channels={channels}
        dms={dms}
        unreads={tabUnreads}
        users={users}
        activeChannel="random"
        onSelectChannel={() => {}}
        onNewChannel={onNewChannel}
        onNewDM={onNewDM}
        currentUsername="me"
      />
    ));

    const tabs = el.querySelector('void-tabs.sf-sidebar__tabs') as any;
    expect(tabs).toBeTruthy();
    expect(tabs.value ?? tabs.getAttribute('value')).toBe('channels');

    // Header has no + button; Channels tab owns + New channel and DMs tab owns + New DM.
    expect(el.querySelector('.sf-sidebar__head void-button[aria-label="New channel"]')).toBeFalsy();
    const newChBtn = el.querySelector('void-tabs-content[value="channels"] void-button[aria-label="New channel"]') as HTMLElement;
    const newDmBtn = el.querySelector('void-tabs-content[value="dms"] void-button[aria-label="New DM"]') as HTMLElement;
    expect(newChBtn).toBeTruthy();
    expect(newDmBtn).toBeTruthy();
    newChBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    newDmBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onNewChannel).toHaveBeenCalledOnce();
    expect(onNewDM).toHaveBeenCalledOnce();

    // Inactive DMs trigger shows unread badge "1"; active Channels trigger omits badge.
    const chTrigger = el.querySelector('void-tabs-trigger[value="channels"]')!;
    const dmTrigger = el.querySelector('void-tabs-trigger[value="dms"]')!;
    expect(chTrigger.querySelector('void-badge')).toBeFalsy();
    expect(dmTrigger.querySelector('void-badge')?.textContent).toBe('1');

    // Switching tab to "dms" moves unread badge to inactive Channels trigger ("@2").
    tabs.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'dms' }, bubbles: true }));
    expect(chTrigger.querySelector('void-badge')?.textContent).toBe('@2');
    expect(dmTrigger.querySelector('void-badge')).toBeFalsy();
  });

  it('auto-selects DMs tab when activeChannel is a DM', () => {
    const el = renderInto(() => (
      <ChannelSidebar
        channels={channels}
        dms={dms}
        unreads={[]}
        users={users}
        activeChannel="dm-1"
        onSelectChannel={() => {}}
        currentUsername="me"
      />
    ));
    const tabs = el.querySelector('void-tabs.sf-sidebar__tabs') as any;
    expect(tabs.value ?? tabs.getAttribute('value')).toBe('dms');
  });
  describe('Mark all as read button', () => {
    const markBtn = (el: HTMLElement) => el.querySelector('void-button.sf-mark-all-read') as HTMLElement | null;
    const caughtUp: UnreadCount[] = [
      { channel: 'general', type: 'public', unreadCount: 0, mentionCount: 0 },
    ];
    const renderWith = (opts: { unreads: UnreadCount[]; channels?: Channel[]; onMarkAllRead?: () => void; hideTitle?: boolean }) =>
      renderInto(() => (
        <ChannelSidebar
          channels={opts.channels ?? channels} dms={dms} unreads={opts.unreads} users={users}
          activeChannel="general" onSelectChannel={() => {}}
          currentUsername="me" onMarkAllRead={opts.onMarkAllRead}
          hideTitle={opts.hideTitle}
        />
      ));

    it('is absent without onMarkAllRead', () => {
      expect(markBtn(renderWith({ unreads }))).toBeNull();
    });

    it('renders in both header layouts with a Shift+Escape tooltip and no native title', () => {
      for (const hideTitle of [false, true]) {
        const el = renderWith({ unreads, onMarkAllRead: () => {}, hideTitle });
        const btn = markBtn(el);
        expect(btn).not.toBeNull();
        expect(btn!.getAttribute('aria-label')).toBe('Mark all as read');
        expect(btn!.hasAttribute('title')).toBe(false);
        const tooltip = btn!.closest('void-tooltip')!;
        expect(tooltip).not.toBeNull();
        expect(tooltip.querySelector('void-tooltip-content')?.textContent).toBe('Mark all as read (Shift+Escape)');
        // Placed before the Settings button.
        const settings = el.querySelector('void-button[aria-label="Settings"]');
        if (settings) {
          expect(tooltip.compareDocumentPosition(settings) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
        }
      }
    });

    it('is aria-disabled and inert when caught up', () => {
      const onMarkAllRead = vi.fn();
      const btn = markBtn(renderWith({ unreads: caughtUp, onMarkAllRead }))!;
      expect(btn.getAttribute('aria-disabled')).toBe('true');
      expect(btn.hasAttribute('disabled')).toBe(false);
      btn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(onMarkAllRead).not.toHaveBeenCalled();
    });

    it('ignores unreads in channels the user has not joined', () => {
      const onMarkAllRead = vi.fn();
      const btn = markBtn(
        renderWith({
          channels: [{ name: 'general', public: true, member: false }],
          unreads: [{ channel: 'general', type: 'public', unreadCount: 4, mentionCount: 0 }],
          onMarkAllRead,
        }),
      )!;
      expect(btn.getAttribute('aria-disabled')).toBe('true');
      btn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(onMarkAllRead).not.toHaveBeenCalled();
    });

    it('is enabled and calls onMarkAllRead when a member channel has unreads', () => {
      const onMarkAllRead = vi.fn();
      const btn = markBtn(renderWith({ unreads, onMarkAllRead }))!;
      expect(btn.hasAttribute('aria-disabled')).toBe(false);
      btn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(onMarkAllRead).toHaveBeenCalledOnce();
    });

    it('is enabled when only a DM has a mention', () => {
      const onMarkAllRead = vi.fn();
      const btn = markBtn(
        renderWith({
          unreads: [...caughtUp, { channel: 'dm-1', type: 'dm', unreadCount: 0, mentionCount: 1 }],
          onMarkAllRead,
        }),
      )!;
      expect(btn.hasAttribute('aria-disabled')).toBe(false);
      btn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(onMarkAllRead).toHaveBeenCalledOnce();
    });
  });
});
