import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
import { SharkfinError, type MentionGroup, type User } from '@workfort/sharkfin-client';
import { createMockClient, flushPromises } from '../helpers';

let client: any;
vi.mock('../../src/client', () => ({ getClient: () => client, getApiBaseUrl: () => '' }));

import { MentionGroupsSettings } from '../../src/components/mention-groups-settings';

let groups: MentionGroup[];
let dispose: (() => void) | undefined;
const onChanged = vi.fn();
const user = (username: string, type = 'user'): User => ({ username, type, online: false });

async function show(users: User[] = [user('kim'), user('bo'), user('helper', 'agent')]) {
  const el = document.createElement('div');
  dispose = render(() => <MentionGroupsSettings users={users} currentUsername="kim" onChanged={onChanged} />, el);
  await flushPromises();
  return el;
}
const row = (el: Element, slug: string) => el.querySelector(`[data-group="${slug}"]`)!;
const button = (el: Element, label: string) => el.querySelector(`void-button[aria-label="${label}"]`);
async function click(target: Element | null | undefined) {
  target!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
  await flushPromises();
}
async function type(el: Element, name: string, value: string) {
  el.querySelector(`void-input[name="${name}"]`)!.dispatchEvent(
    new CustomEvent('void-input', { bubbles: true, detail: { value } }),
  );
  await flushPromises();
}
const createButton = (el: Element) => el.querySelector('.sf-groups__create void-button')!;
const people = (el: Element) => [...el.querySelectorAll('[data-person]')].map((p) => p.getAttribute('data-person'));

beforeEach(() => {
  onChanged.mockClear();
  groups = [
    { id: 2, slug: 'ops', mode: 'broadcast', createdBy: 'bo', members: ['bo'] },
    { id: 1, slug: 'design', createdBy: 'kim', members: ['bo', 'kim'] },
    { id: 3, slug: 'sharkfin', mode: 'exclusive', createdBy: 'kim', members: ['helper'] },
  ];
  client = Object.assign(createMockClient(), {
    listMentionGroups: vi.fn(async () => structuredClone(groups)),
    listHandles: vi.fn(async () => [{ slug: 'sharkfin', mode: 'exclusive' }]),
    createMentionGroup: vi.fn(async (slug: string) => {
      groups.push({ id: 9, slug, createdBy: 'kim' });
      return 9;
    }),
    deleteMentionGroup: vi.fn(async (slug: string) => void (groups = groups.filter((g) => g.slug !== slug))),
    addMentionGroupMember: vi.fn(
      async (slug: string, name: string) => void groups.find((g) => g.slug === slug)!.members!.push(name),
    ),
    removeMentionGroupMember: vi.fn(async (slug: string, name: string) => {
      const g = groups.find((x) => x.slug === slug)!;
      g.members = g.members!.filter((m) => m !== name);
    }),
  });
});
afterEach(() => dispose?.());

describe('MentionGroupsSettings', () => {
  it('lists the groups without the handles, and lets only their maker change them', async () => {
    const el = await show();
    expect([...el.querySelectorAll('[data-group]')].map((g) => g.getAttribute('data-group'))).toEqual(['design', 'ops']);
    expect(row(el, 'design').textContent).toContain('2 members');
    expect(row(el, 'ops').textContent).toContain('1 member');
    expect(button(el, 'Delete @design')).not.toBeNull();
    expect(button(el, 'Delete @ops')).toBeNull();
    await click(button(el, 'Show members of @ops'));
    expect(people(el)).toEqual(['bo']);
    expect(button(el, 'Remove bo')).toBeNull();
  });

  it('checks a name while it is typed, and creates the group', async () => {
    const el = await show();
    const problem = () => (el.querySelector('.sf-groups__create void-field') as any).getAttribute('error');
    for (const bad of ['two words', 'all', 'bo', 'sharkfin', 'design']) {
      await type(el, 'new_group', bad);
      expect(problem(), bad).toBeTruthy();
      await click(createButton(el));
    }
    expect(client.createMentionGroup).not.toHaveBeenCalled();
    await type(el, 'new_group', '@qa');
    await click(createButton(el));
    expect(client.createMentionGroup).toHaveBeenCalledWith('qa');
    expect(row(el, 'qa').textContent).toContain('0 members');
    expect(onChanged).toHaveBeenCalledOnce();
  });

  it('shows why the server refused a group', async () => {
    client.createMentionGroup.mockRejectedValue(new SharkfinError('permission denied by policy: create mention groups'));
    const el = await show();
    await type(el, 'new_group', 'qa');
    await click(createButton(el));
    expect(el.querySelector('void-alert[color="error"]')?.textContent).toBe(
      '@qa could not be created. Permission denied by policy: create mention groups.',
    );
  });

  it('adds and removes members, and keeps the group open', async () => {
    const el = await show();
    await click(button(el, 'Edit members of @design'));
    expect(people(el)).toEqual(['bo', 'kim']);
    await click(button(el, 'Remove bo'));
    expect(client.removeMentionGroupMember).toHaveBeenCalledWith('design', 'bo');
    expect(people(el)).toEqual(['kim']);
    await type(el, 'group_people', 'help');
    await click(button(el, 'Add helper'));
    expect(client.addMentionGroupMember).toHaveBeenCalledWith('design', 'helper');
    expect(button(el, 'Remove helper')).not.toBeNull();
    expect(row(el, 'design').textContent).toContain('2 members');

    client.removeMentionGroupMember.mockRejectedValue(new SharkfinError('user not found: helper'));
    await click(button(el, 'Remove helper'));
    expect(row(el, 'design').querySelector('void-alert')?.textContent).toContain('User not found: helper.');
  });

  it('draws only the first of many people', async () => {
    const el = await show(Array.from({ length: 1500 }, (_, i) => user(`agent-${i}`, 'agent')));
    await click(button(el, 'Edit members of @design'));
    await type(el, 'group_people', 'agent-1');
    expect(people(el)).toHaveLength(10);
    expect(people(el)[0]).toBe('agent-1');
    expect(row(el, 'design').textContent).toContain('Show more');
  });

  it('asks before it deletes a group', async () => {
    const el = await show();
    await click(button(el, 'Delete @design'));
    expect(client.deleteMentionGroup).not.toHaveBeenCalled();
    const dialog = el.querySelector('.sf-settings-confirm')!;
    expect(dialog.querySelector('void-dialog-title')?.textContent).toBe('Delete @design?');
    await click(dialog.querySelector('void-button[color="error"]'));
    expect(client.deleteMentionGroup).toHaveBeenCalledWith('design');
    expect(row(el, 'design')).toBeNull();
    expect(dialog.hasAttribute('open')).toBe(false);
  });

  it('says when the groups cannot be loaded', async () => {
    client.listMentionGroups.mockRejectedValue(new Error('gone'));
    const el = await show();
    expect(el.textContent).toContain('The groups could not be loaded. Please try again.');
    expect(el.querySelector('void-skeleton')).toBeNull();
  });
});
