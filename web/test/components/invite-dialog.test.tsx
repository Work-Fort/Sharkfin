// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { render } from 'solid-js/web';
import { InviteDialog } from '../../src/components/invite-dialog';
import type { User } from '@workfort/sharkfin-client';

function renderInto(component: () => any) {
  const container = document.createElement('div');
  render(component, container);
  return container;
}

describe('InviteDialog', () => {
  const users: User[] = [
    { username: 'alice', online: true, type: 'user' },
    { username: 'bob', online: false, type: 'agent' },
  ];

  it('renders void-dialog with invite title and filters users', () => {
    const el = renderInto(() => (
      <InviteDialog channel="private-ch" users={users} open={true} onInvite={() => {}} onClose={() => {}} />
    ));
    const dialog = el.querySelector('void-dialog');
    expect(dialog).toBeTruthy();
    expect(dialog?.querySelector('void-dialog-title')?.textContent).toBe('Invite to #private-ch');

    const search = el.querySelector('void-input') as HTMLElement;
    search.dispatchEvent(new CustomEvent('void-input', {
      bubbles: true,
      detail: { value: 'bob' },
    }));
    expect(el.querySelectorAll('void-list-item').length).toBe(1);
    expect(el.querySelector('void-badge')?.textContent).toBe('agent');
  });

  it('calls onInvite with channel and username on void-click', () => {
    const onInvite = vi.fn();
    const el = renderInto(() => (
      <InviteDialog channel="private-ch" users={users} open={true} onInvite={onInvite} onClose={() => {}} />
    ));
    const items = el.querySelectorAll('void-list-item');
    items[0].dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onInvite).toHaveBeenCalledWith('private-ch', 'alice');
  });
});
