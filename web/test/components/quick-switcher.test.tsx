// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { render } from 'solid-js/web';
import { QuickSwitcher } from '../../src/components/quick-switcher';

function renderInto(component: () => any) {
  const container = document.createElement('div');
  render(component, container);
  return container;
}

describe('QuickSwitcher', () => {
  const channels = [
    { name: 'general', public: true, member: true },
    { name: 'sharkfin', public: true, member: true },
    { name: 'infrastructure', public: true, member: true },
  ];
  const dms = [
    { channel: 'dm_alice_kazw', participants: ['alice', 'kazw'] },
  ];
  const unreads = [
    { channel: 'infrastructure', type: 'channel', unreadCount: 2, mentionCount: 1 },
  ];
  const users = [
    { username: 'alice', online: true, type: 'user', state: 'active' },
  ];

  it('prioritizes mentions/unread channels and filters across channels and DMs', () => {
    const onSelect = vi.fn();
    const onClose = vi.fn();
    const el = renderInto(() => (
      <QuickSwitcher
        open={true}
        channels={channels}
        dms={dms}
        unreads={unreads}
        users={users}
        activeChannel="general"
        currentUsername="kazw"
        onSelect={onSelect}
        onClose={onClose}
      />
    ));

    const listItems = () => Array.from(el.querySelectorAll('void-list-item'));
    expect(listItems()[0]?.textContent).toContain('infrastructure');

    const input = el.querySelector('void-input') as HTMLElement;
    input.dispatchEvent(new CustomEvent('void-input', { detail: { value: 'ali' }, bubbles: true }));
    expect(listItems()).toHaveLength(1);
    expect(listItems()[0]?.textContent).toContain('alice');

    listItems()[0].dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onSelect).toHaveBeenCalledWith('dm_alice_kazw');
    expect(onClose).toHaveBeenCalledOnce();
  });

  it('supports keyboard ArrowDown and Enter selection', () => {
    const onSelect = vi.fn();
    const onClose = vi.fn();
    const el = renderInto(() => (
      <QuickSwitcher
        open={true}
        channels={channels}
        dms={dms}
        unreads={[]}
        users={users}
        activeChannel="general"
        currentUsername="kazw"
        onSelect={onSelect}
        onClose={onClose}
      />
    ));

    const stack = el.querySelector('void-stack') as HTMLElement;
    stack.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }));
    stack.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
    expect(onSelect).toHaveBeenCalledOnce();
    expect(onClose).toHaveBeenCalledOnce();
  });

  it('ranks mentions, starred, unread, joined, then unjoined when the query is empty', () => {
    const el = renderInto(() => (
      <QuickSwitcher
        open={true}
        channels={[
          { name: 'a-unjoined', public: true, member: false },
          { name: 'b-joined', public: true, member: true },
          { name: 'c-unread', public: true, member: true },
          { name: 'd-starred', public: true, member: true, starred: true },
          { name: 'e-mention', public: true, member: true },
        ]}
        dms={[]}
        unreads={[
          { channel: 'c-unread', type: 'channel', unreadCount: 1, mentionCount: 0 },
          { channel: 'e-mention', type: 'channel', unreadCount: 1, mentionCount: 1 },
        ]}
        users={[]}
        activeChannel="b-joined"
        currentUsername="kazw"
        onSelect={() => {}}
        onClose={() => {}}
      />
    ));
    const names = Array.from(el.querySelectorAll('.sf-picker__name')).map((n) => n.textContent);
    expect(names).toEqual(['e-mention', 'd-starred', 'c-unread', 'b-joined', 'a-unjoined']);
    expect(el.querySelectorAll('[aria-label="Starred"]')).toHaveLength(1);
  });
});
