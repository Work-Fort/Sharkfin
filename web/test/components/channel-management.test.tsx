// SPDX-License-Identifier: Apache-2.0
// Set team and Move dialogs, and the aliases in the rename dialog.
import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
import { flush } from 'solid-js';
import { SharkfinError, type Channel } from '@workfort/sharkfin-client';
import { MoveChannelDialog } from '../../src/components/move-channel-dialog';
import { RenameChannelDialog } from '../../src/components/rename-channel-dialog';
import { SetTeamDialog } from '../../src/components/set-team-dialog';
import { flushPromises } from '../helpers';

let dispose = () => {};
afterEach(() => dispose());

function show(component: () => any) {
  const el = document.createElement('div');
  dispose = render(component, el);
  flush();
  return {
    el,
    button: (label: string) =>
      [...el.querySelectorAll('void-button')].find((b) => b.textContent?.trim() === label) as HTMLElement,
    fire: (target: Element | null, type: string, detail: object = {}) =>
      target!.dispatchEvent(new CustomEvent(type, { bubbles: true, detail })),
  };
}

const core = { id: 't1', slug: 'core', name: 'Core' };
const design = { id: 't2', slug: 'design', name: 'Design' };
const ch = (name: string, over: Partial<Channel> = {}): Channel => ({ uuid: `u-${name}`, name, public: true, member: true, ...over });

describe('SetTeamDialog', () => {
  const dialog = (onSave: (slug: string) => Promise<void>) =>
    show(() => <SetTeamDialog open channel="ops" team={core} teams={[core, design]} onSave={onSave} onClose={() => {}} />);

  it('starts at the current team, and saves another one or none', async () => {
    const onSave = vi.fn().mockResolvedValue(undefined);
    const { el, button, fire } = dialog(onSave);
    expect([...el.querySelectorAll('option')].map((o) => o.textContent)).toEqual(['No team (Other channels)', 'Core', 'Design']);
    expect(el.querySelector('select')!.value).toBe('core');
    fire(button('Set team'), 'void-click');
    expect(onSave).not.toHaveBeenCalled();
    fire(el.querySelector('void-select'), 'void-change', { value: 'design' });
    fire(button('Set team'), 'void-click');
    await flushPromises();
    fire(el.querySelector('void-select'), 'void-change', { value: '' });
    fire(button('Set team'), 'void-click');
    await flushPromises();
    expect(onSave.mock.calls).toEqual([['design'], ['']]);
  });

  it("shows the server's refusal", async () => {
    const { el, button, fire } = dialog(vi.fn().mockRejectedValue(new SharkfinError('unknown team: design')));
    fire(el.querySelector('void-select'), 'void-change', { value: 'design' });
    fire(button('Set team'), 'void-click');
    await flushPromises();
    flush();
    expect(el.querySelector('void-alert')?.textContent).toBe('unknown team: design');
  });
});

describe('MoveChannelDialog', () => {
  const many = Array.from({ length: 120 }, (_, i) => ch(`room-${String(i).padStart(3, '0')}`, { team: design }));
  const dialog = (channel: Channel, onMove: (parent: string) => Promise<void>) =>
    show(() => (
      <MoveChannelDialog open channel={channel} channels={[channel, ...many]} canChangeTeam onMove={onMove} onClose={() => {}} />
    ));
  const rows = (el: Element) => [...el.querySelectorAll<HTMLElement>('[data-parent]')].map((r) => r.dataset.parent);

  it('finds a parent among many, says what changes, and moves there', async () => {
    const onMove = vi.fn().mockResolvedValue(undefined);
    const { el, button, fire } = dialog(ch('ops', { displayName: 'Operations', team: core }), onMove);
    expect(rows(el)).toHaveLength(50);
    expect(el.textContent).toContain('70 more channels');
    fire(button('Move'), 'void-click');
    expect(onMove).not.toHaveBeenCalled();
    fire(el.querySelector('void-input'), 'void-input', { value: '#room-11' });
    expect(rows(el)).toHaveLength(10);
    fire(el.querySelector('[data-parent="room-117"]'), 'void-click');
    expect(el.querySelector('[role="status"]')?.textContent).toBe(
      'It joins the team Design. Its display name "Operations" is removed.',
    );
    fire(button('Move'), 'void-click');
    await flushPromises();
    expect(onMove).toHaveBeenCalledWith('u-room-117');
  });

  it('offers the top level to sub-channels only', async () => {
    const onMove = vi.fn().mockResolvedValue(undefined);
    expect(rows(dialog(ch('ops'), onMove).el)).not.toContain('');
    dispose();
    const { el, button, fire } = dialog(ch('room-001-x', { parentName: 'room-001' }), onMove);
    expect(rows(el)).not.toContain('room-001');
    fire(el.querySelector('[data-parent=""]'), 'void-click');
    fire(button('Move'), 'void-click');
    await flushPromises();
    expect(onMove).toHaveBeenCalledWith('');
  });
});

describe('aliases in RenameChannelDialog', () => {
  const dialog = (over: object) =>
    show(() => <RenameChannelDialog open channel="ops" onRename={() => {}} onClose={() => {}} {...over} />);
  const field = (el: Element) => el.querySelector('.sf-aliases__add void-input');

  it('are left out when they cannot be changed', () => {
    expect(field(dialog({}).el)).toBeNull();
  });

  it('are listed, added and removed', async () => {
    const onAddAlias = vi.fn().mockResolvedValue(undefined);
    const onRemoveAlias = vi.fn().mockResolvedValue(undefined);
    const { el, button, fire } = dialog({ aliases: ['old-ops'], onAddAlias, onRemoveAlias });
    expect(el.querySelector('[data-alias]')?.textContent).toContain('#old-ops');
    fire(field(el), 'void-input', { value: 'not valid' });
    fire(button('Add'), 'void-click');
    expect(onAddAlias).not.toHaveBeenCalled();
    fire(field(el), 'void-input', { value: '#operations' });
    fire(button('Add'), 'void-click');
    await flushPromises();
    expect(onAddAlias).toHaveBeenCalledWith('operations');
    fire(button('Remove'), 'void-click');
    await flushPromises();
    expect(onRemoveAlias).toHaveBeenCalledWith('old-ops');
  });

  it("show the server's refusal without its HTTP status", async () => {
    const onAddAlias = vi.fn().mockRejectedValue(new SharkfinError('HTTP 409: name already in use: random', 409));
    const { el, button, fire } = dialog({ onAddAlias, onRemoveAlias: vi.fn() });
    fire(field(el), 'void-input', { value: 'random' });
    fire(button('Add'), 'void-click');
    await flushPromises();
    flush();
    expect(el.querySelector('void-alert')?.textContent).toBe('name already in use: random');
  });
});
