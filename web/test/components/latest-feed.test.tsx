// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { render } from '@solidjs/web';
import type { Channel, DM, Message as Msg } from '@workfort/sharkfin-client';
import { ChannelSidebar } from '../../src/components/sidebar';
import { MessageArea } from '../../src/components/message-area';

const isSelected = (el: Element) => Boolean((el as any).selected) || el.hasAttribute('selected');
const isCurrent = (el: Element) => el.getAttribute('aria-current') === 'page';
const selectedChannelRows = (root: Element) => [...root.querySelectorAll('.sf-channel-item, .sf-dm-item')].filter(isSelected);

/** Clicks a page link, which must not load the page anew. */
function pressEntry(el: Element) {
  const click = new MouseEvent('click', { bubbles: true, cancelable: true });
  el.dispatchEvent(click);
  expect(click.defaultPrevented).toBe(true);
}

function renderInto(component: () => any) {
  const container = document.createElement('div');
  // In the document: Solid listens for clicks there.
  document.body.append(container);
  render(component, container);
  return container;
}

describe('Latest feed sidebar entry', () => {
  const channels: Channel[] = [
    { name: 'general', public: true, member: true },
    { name: 'random', public: true, member: true },
  ];
  const dms: DM[] = [{ channel: 'dm-1', participants: ['alice', 'me'] }];

  for (const menu of [true, false]) {
    it(`sits between the search bar and the tabs (menu=${menu})`, () => {
      const el = renderInto(() => (
        <ChannelSidebar
          channels={channels} dms={dms} unreads={[]} users={[]}
          activeChannel="general" onSelectChannel={() => {}}
          currentUsername="me" {...(menu ? { onOpenSettings: () => {} } : {})}
          onOpenLatestFeed={() => {}}
        />
      ));
      const search = el.querySelector('void-input[type="search"]')!;
      const feed = el.querySelector('.sf-sidebar__feed-item')!;
      const tabs = el.querySelector('void-tabs')!;
      expect(feed.textContent).toContain('Latest feed');
      expect(search.compareDocumentPosition(feed) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      expect(feed.compareDocumentPosition(tabs) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    });
  }

  it('comes after Decisions, whose badge counts what is open', () => {
    const onOpen = vi.fn();
    const show = (count: number, active = false) =>
      renderInto(() => (
        <ChannelSidebar
          channels={channels} dms={dms} unreads={[]} users={[]}
          activeChannel="general" onSelectChannel={() => {}} currentUsername="me"
          onOpenLatestFeed={() => {}} onOpenDecisions={onOpen} decisionsCount={count} decisionsActive={active}
        />
      ));
    const el = show(3);
    const entries = [...el.querySelectorAll('.sf-sidebar__feed .sf-sidebar__feed-label')].map((e) => e.textContent);
    expect(entries).toEqual(['Decisions', 'Latest feed']);
    const badge = el.querySelector('.sf-sidebar__decisions-item void-badge')!;
    expect(badge.textContent!.trim()).toBe('3');
    expect(badge.getAttribute('color')).toBe('error');
    expect(badge.getAttribute('variant')).toBe('filled');
    pressEntry(el.querySelector('.sf-sidebar__decisions-item')!);
    expect(onOpen).toHaveBeenCalledTimes(1);

    const none = show(0, true);
    expect(none.querySelector('.sf-sidebar__decisions-item void-badge')).toBeNull();
    expect(selectedChannelRows(none).length).toBe(0);
  });

  it('is hidden without onOpenLatestFeed', () => {
    const el = renderInto(() => (
      <ChannelSidebar
        channels={channels} dms={dms} unreads={[]} users={[]}
        activeChannel="general" onSelectChannel={() => {}} currentUsername="me"
      />
    ));
    expect(el.querySelector('.sf-sidebar__feed-item')).toBeNull();
  });

  it('opens the feed on click and highlights only itself while active', () => {
    const onOpen = vi.fn();
    const el = renderInto(() => (
      <ChannelSidebar
        channels={channels} dms={dms} unreads={[]} users={[]}
        activeChannel="general" onSelectChannel={() => {}} currentUsername="me"
        latestFeedActive onOpenLatestFeed={onOpen}
      />
    ));
    const feed = el.querySelector('.sf-sidebar__feed-item')!;
    expect(isCurrent(feed)).toBe(true);
    expect(selectedChannelRows(el).length).toBe(0);
    expect(el.querySelectorAll('[aria-current="page"]').length).toBe(1);

    pressEntry(feed);
    expect(onOpen).toHaveBeenCalledTimes(1);
  });

  it('highlights the active channel, not the feed, in channel view', () => {
    const el = renderInto(() => (
      <ChannelSidebar
        channels={channels} dms={dms} unreads={[]} users={[]}
        activeChannel="general" onSelectChannel={() => {}} currentUsername="me"
        onOpenLatestFeed={() => {}}
      />
    ));
    expect(isCurrent(el.querySelector('.sf-sidebar__feed-item')!)).toBe(false);
    expect(selectedChannelRows(el).length).toBe(1);
  });
});

describe('MessageArea feed mode', () => {
  const msgs: Msg[] = [
    { id: 1, seq: 4, channel: 'dev', from: 'alice', body: 'one', sentAt: '2026-03-15T09:00:00Z' },
    { id: 2, seq: 9, channel: 'ops', from: 'alice', body: 'two', sentAt: '2026-03-15T09:00:30Z' },
    { id: 3, seq: 5, channel: 'dev', from: 'alice', body: 'three', sentAt: '2026-03-15T09:00:40Z' },
    { id: 4, seq: 6, channel: 'dev', from: 'alice', body: 'four', sentAt: '2026-03-15T09:00:50Z' },
  ];

  it('never groups consecutive messages across channels', () => {
    const el = renderInto(() => <MessageArea feedMode channel="latest-feed:all" messages={msgs} />);
    const rows = [...el.querySelectorAll('.sf-msg')];
    expect(rows.map((r) => r.classList.contains('sf-msg--cont'))).toEqual([false, false, false, true]);
  });

  it('shows a channel tag that jumps to the source message', () => {
    const onNav = vi.fn();
    const el = renderInto(() => (
      <MessageArea feedMode channel="latest-feed:all" messages={msgs} onNavigateDeepLink={onNav} />
    ));
    const tags = [...el.querySelectorAll<HTMLButtonElement>('.sf-msg__channel-tag')];
    expect(tags.map((t) => t.textContent)).toEqual(['#dev#4', '#ops#9', '#dev#5']);
    tags[1].click();
    expect(onNav).toHaveBeenCalledWith({ channel: 'ops', seq: 9, messageId: undefined });
  });

  it('shows no channel tag outside feed mode', () => {
    const el = renderInto(() => <MessageArea channel="dev" messages={msgs} />);
    expect(el.querySelector('.sf-msg__channel-tag')).toBeNull();
  });
});

describe('Stats sidebar entry', () => {
  const entry = (props: { onOpenStats?: () => void; statsActive?: boolean }) =>
    renderInto(() => (
      <ChannelSidebar
        channels={[{ name: 'general', public: true, member: true }]} dms={[]} unreads={[]} users={[]}
        activeChannel="general" onSelectChannel={() => {}} currentUsername="me" {...props}
      />
    ));

  it('is the last item of the sidebar and opens the page', () => {
    const open = vi.fn();
    const el = entry({ onOpenStats: open });
    const item = el.querySelector('.sf-sidebar__stats-item')!;
    expect(item.textContent).toContain('Stats');
    const items = el.querySelectorAll('void-list-item, .sf-sidebar__feed-item');
    expect(items[items.length - 1]).toBe(item);
    pressEntry(item);
    expect(open).toHaveBeenCalledOnce();
    // Space as well as the Enter a link has, and a modified click stays with the browser.
    const space = new KeyboardEvent('keydown', { key: ' ', bubbles: true, cancelable: true });
    item.dispatchEvent(space);
    expect(space.defaultPrevented).toBe(true);
    expect(open).toHaveBeenCalledTimes(2);
    item.addEventListener('click', (e) => e.preventDefault());
    item.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, ctrlKey: true }));
    expect(open).toHaveBeenCalledTimes(2);
  });

  it('is the only selected item while the page is shown', () => {
    const el = entry({ onOpenStats: () => {}, statsActive: true });
    const current = el.querySelectorAll('[aria-current="page"]');
    expect(current).toHaveLength(1);
    expect(current[0].classList).toContain('sf-sidebar__stats-item');
  });

  it('is hidden from people who may not read messages', () => {
    expect(entry({}).querySelector('.sf-sidebar__stats-item')).toBeNull();
  });
});
