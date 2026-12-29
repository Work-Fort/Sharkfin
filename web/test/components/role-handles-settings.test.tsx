import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
import { SharkfinError, type Handle } from '@workfort/sharkfin-client';
import { createMockClient, flushPromises } from '../helpers';

let client: any;
vi.mock('../../src/client', () => ({ getClient: () => client, getApiBaseUrl: () => '' }));

import { RoleHandlesSettings } from '../../src/components/role-handles-settings';

let handles: Handle[];
let dispose: (() => void) | undefined;

async function show(canManage: boolean) {
  const el = document.createElement('div');
  dispose = render(() => <RoleHandlesSettings currentUsername="kim" canManage={canManage} />, el);
  await flushPromises();
  return el;
}
const row = (el: Element, slug: string) => el.querySelector(`[data-handle="${slug}"]`)!;
const actions = (el: Element, slug: string) =>
  [...row(el, slug).querySelectorAll('void-button')].map((b) => b.textContent!.trim());
async function click(target: Element | null | undefined) {
  target!.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
  await flushPromises();
}
const press = (el: Element, label: string) => click(el.querySelector(`void-button[aria-label="${label}"]`));
const dialog = (el: Element) => el.querySelector('.sf-settings-confirm')!;
const confirm = (el: Element) => click(dialog(el).querySelector('void-button[color="error"]'));

beforeEach(() => {
  handles = [
    { slug: 'team', mode: 'broadcast', members: ['kim'] },
    { slug: 'nexus', mode: 'exclusive', holder: 'nexus-lead', holderOnline: true },
    { slug: 'desk', mode: 'exclusive', holder: 'kim' },
    { slug: 'old', mode: 'exclusive' },
  ];
  const set = (slug: string, holder?: string) => {
    handles = handles.map((h) => (h.slug === slug ? { ...h, holder } : h));
    return { slug, holder, changed: true };
  };
  client = Object.assign(createMockClient(), {
    listHandles: vi.fn(async () => handles),
    claimHandle: vi.fn(async (slug: string) => set(slug, 'kim')),
    releaseHandle: vi.fn(async (slug: string) => set(slug)),
    deleteHandle: vi.fn(async (slug: string) => void (handles = handles.filter((h) => h.slug !== slug))),
  });
});
afterEach(() => dispose?.());

describe('RoleHandlesSettings', () => {
  it('shows every handle with its holder, and what the caller may do', async () => {
    const el = await show(false);
    expect(client.listHandles).toHaveBeenCalledWith(true);
    expect([...el.querySelectorAll('[data-handle]')].map((h) => h.getAttribute('data-handle'))).toEqual(['desk', 'nexus', 'old']);
    expect(row(el, 'nexus').textContent).toContain('Held by nexus-lead');
    expect(row(el, 'nexus').textContent).toContain('Online');
    expect(row(el, 'old').textContent).toContain('Unheld');
    expect(actions(el, 'desk')).toEqual(['Release']);
    expect(actions(el, 'nexus')).toEqual(['Claim']);
    expect(actions(el, 'old')).toEqual(['Claim']);
  });

  it('gives administrators Release for all and Delete for those nobody holds', async () => {
    const el = await show(true);
    expect(actions(el, 'desk')).toEqual(['Release']);
    expect(actions(el, 'nexus')).toEqual(['Claim', 'Release']);
    expect(actions(el, 'old')).toEqual(['Claim', 'Delete']);
  });

  it('claims a free handle and releases its own at once', async () => {
    const el = await show(false);
    await press(el, 'Claim @old');
    expect(client.claimHandle).toHaveBeenCalledWith('old');
    expect(row(el, 'old').textContent).toContain('Held by you');
    await press(el, 'Release @old');
    expect(client.releaseHandle).toHaveBeenCalledWith('old');
    expect(row(el, 'old').textContent).toContain('Nobody holds it');
  });

  it('says so in the row when the caller may not claim it, and stops offering it', async () => {
    client.claimHandle.mockRejectedValue(new SharkfinError('not allowed to claim this handle'));
    const el = await show(false);
    await press(el, 'Claim @old');
    expect(row(el, 'old').querySelector('void-alert')?.textContent).toBe(
      '@old could not be claimed. Not allowed to claim this handle.',
    );
    expect(actions(el, 'old')).toEqual([]);
    expect(actions(el, 'nexus')).toEqual(['Claim']);
  });

  it('asks before it takes a handle from someone', async () => {
    const el = await show(true);
    await press(el, 'Claim @nexus');
    expect(client.claimHandle).not.toHaveBeenCalled();
    expect(dialog(el).textContent).toContain('nexus-lead holds @nexus now');
    await confirm(el);
    expect(client.claimHandle).toHaveBeenCalledWith('nexus');
    expect(row(el, 'nexus').textContent).toContain('Held by you');

    handles = handles.map((h) => (h.slug === 'nexus' ? { ...h, holder: 'nexus-lead' } : h));
    client._emit('handle.changed', {});
    await flushPromises();
    await press(el, 'Release @nexus');
    expect(client.releaseHandle).not.toHaveBeenCalled();
    await confirm(el);
    expect(client.releaseHandle).toHaveBeenCalledWith('nexus');
  });

  it('deletes a handle, or keeps the question open with the reason', async () => {
    client.deleteHandle.mockRejectedValueOnce(
      new SharkfinError('HTTP 409: the handle belongs to a Hive team or project: remove it there first', 409),
    );
    const el = await show(true);
    await press(el, 'Delete @old');
    await confirm(el);
    expect(dialog(el).querySelector('void-alert')?.textContent).toBe(
      '@old could not be deleted. The handle belongs to a Hive team or project: remove it there first.',
    );
    expect(dialog(el).hasAttribute('open')).toBe(true);
    await confirm(el);
    expect(row(el, 'old')).toBeNull();
    expect(dialog(el).hasAttribute('open')).toBe(false);
  });

  it('finds handles by name and holder', async () => {
    const el = await show(false);
    const search = async (value: string) => {
      el.querySelector('void-input[name="handle_filter"]')!.dispatchEvent(
        new CustomEvent('void-input', { bubbles: true, detail: { value } }),
      );
      await flushPromises();
      return [...el.querySelectorAll('[data-handle]')].map((h) => h.getAttribute('data-handle'));
    };
    expect(await search('-lead')).toEqual(['nexus']);
    expect(await search('@de')).toEqual(['desk']);
    expect(await search('zzz')).toEqual([]);
    expect(el.textContent).toContain('No handles match the search.');
  });
});
