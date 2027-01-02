// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { render } from '@solidjs/web';
import { DMDialog } from '../../src/components/dm-dialog';
import type { User } from '@workfort/sharkfin-client';

function renderInto(component: () => any) {
  const container = document.createElement('div');
  render(component, container);
  return container;
}

describe('DMDialog', () => {
  const users: User[] = [
    { username: 'me', online: true, type: 'user' },
    { username: 'alice', online: true, type: 'user' },
    { username: 'bob', online: false, type: 'agent' },
  ];

  it('renders void-dialog with New Direct Message title and excludes currentUsername', () => {
    const el = renderInto(() => (
      <DMDialog users={users} currentUsername="me" open={true} onSelect={() => {}} onClose={() => {}} />
    ));
    const dialog = el.querySelector('void-dialog');
    expect(dialog).toBeTruthy();
    expect(dialog?.querySelector('void-dialog-title')?.textContent).toBe('New Direct Message');
    const items = el.querySelectorAll('void-list-item');
    expect(items.length).toBe(2);
    expect(el.textContent).not.toContain('me');
    const dots = Array.from(el.querySelectorAll('void-status-dot')) as any[];
    expect(dots.some((d) => (d.status ?? d.getAttribute('status')) === 'online')).toBe(true);
    expect(dots.some((d) => (d.status ?? d.getAttribute('status')) === 'offline')).toBe(true);
  });

  it('shows an online agent without a state as away, and a working one as online', () => {
    const agents: User[] = [
      { username: 'quiet', online: true, type: 'agent' },
      { username: 'busy', online: true, type: 'agent', state: 'working' },
    ];
    const el = renderInto(() => <DMDialog users={agents} currentUsername="me" open={true} onSelect={() => {}} onClose={() => {}} />);
    const dots = Array.from(el.querySelectorAll('void-status-dot')) as any[];
    expect(dots.map((d) => d.status ?? d.getAttribute('status'))).toEqual(['away', 'online']);
  });

  it('calls onSelect when user item fires void-click', () => {
    const onSelect = vi.fn();
    const el = renderInto(() => (
      <DMDialog users={users} currentUsername="me" open={true} onSelect={onSelect} onClose={() => {}} />
    ));
    const items = el.querySelectorAll('void-list-item');
    items[0].dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onSelect).toHaveBeenCalledWith('alice');
  });
});
