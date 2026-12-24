// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { render } from '@solidjs/web';
import { createSignal, flush } from 'solid-js';
import { RenameChannelDialog } from '../../src/components/rename-channel-dialog';
import { flushPromises } from '../helpers';

function renderInto(component: () => any) {
  const container = document.createElement('div');
  render(component, container);
  return container;
}

describe('RenameChannelDialog', () => {
  it('prefills channel name, displays UUID, and submits new name', async () => {
    const onRename = vi.fn().mockResolvedValue(undefined);
    const el = renderInto(() => (
      <RenameChannelDialog
        open={true}
        channel="agent-sharkfin"
        uuid="550e8400-e29b-41d4-a716-446655440000"
        onRename={onRename}
        onClose={() => {}}
      />
    ));

    expect(el.textContent).toContain('550e8400-e29b-41d4-a716-446655440000');
    const input = el.querySelector('void-input') as HTMLElement & { value?: string };
    expect(input.getAttribute('value') ?? input.value).toBe('agent-sharkfin');

    const renameBtn = () =>
      Array.from(el.querySelectorAll('void-button')).find((b) =>
        b.textContent?.includes('Rename'),
      ) as HTMLElement & { disabled?: boolean };
    const isDisabled = (btn: HTMLElement & { disabled?: boolean }) =>
      Boolean(btn.disabled) || btn.hasAttribute('disabled');

    // Unchanged name disables submit.
    expect(isDisabled(renameBtn())).toBe(true);

    // Invalid name stays disabled and shows hint.
    input.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'bad name' } }));
    expect(isDisabled(renameBtn())).toBe(true);
    expect(el.textContent).toContain('letters, numbers');

    // Valid new name enables submit and calls onRename.
    input.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: '#sharkfin' } }));
    expect(isDisabled(renameBtn())).toBe(false);
    renameBtn().dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await flushPromises();

    expect(onRename).toHaveBeenCalledWith('sharkfin');
  });

  it('sets or clears the display name without renaming', async () => {
    const onRename = vi.fn();
    const onDisplayName = vi.fn().mockResolvedValue(undefined);
    const onClose = vi.fn();
    const el = renderInto(() => (
      <RenameChannelDialog
        open={true}
        channel="tangledcubed"
        displayName="Tangled"
        onDisplayName={onDisplayName}
        onRename={onRename}
        onClose={onClose}
      />
    ));
    const field = el.querySelectorAll('void-input')[1] as HTMLElement;
    expect(field.getAttribute('value')).toBe('Tangled');
    const save = el.querySelectorAll('void-dialog-actions void-button')[1] as HTMLElement;
    expect(save.hasAttribute('disabled')).toBe(true);
    const type = (value: string) => field.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value } }));
    type('³'.repeat(65));
    expect(save.hasAttribute('disabled')).toBe(true);
    for (const [typed, sent] of [[' Tangled³ ', 'Tangled³'], ['', '']]) {
      type(typed);
      save.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      await flushPromises();
      expect(onDisplayName).toHaveBeenLastCalledWith(sent);
    }
    expect(onClose).toHaveBeenCalledTimes(2);
    expect(onRename).not.toHaveBeenCalled();
  });

  it('has no display name field for a sub-channel', () => {
    const el = renderInto(() => <RenameChannelDialog open={true} channel="show-ci" onRename={() => {}} onClose={() => {}} />);
    expect(el.querySelectorAll('void-input')).toHaveLength(1);
  });

  it('shows error alert when rename rejects', async () => {
    const onRename = vi.fn().mockRejectedValue(new Error('channel name already exists'));
    const el = renderInto(() => (
      <RenameChannelDialog
        open={true}
        channel="agent-sharkfin"
        onRename={onRename}
        onClose={() => {}}
      />
    ));

    const input = el.querySelector('void-input') as HTMLElement;
    input.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'general' } }));

    const renameBtn = Array.from(el.querySelectorAll('void-button')).find((b) =>
      b.textContent?.includes('Rename'),
    ) as HTMLElement;
    renameBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await flushPromises();

    expect(el.querySelector('void-alert')?.textContent).toContain('channel name already exists');
  });

  it('resets the typed name and error each time it reopens', () => {
    const [open, setOpen] = createSignal(true);
    const el = renderInto(() => (
      <RenameChannelDialog open={open()} channel="ops" onRename={() => {}} onClose={() => {}} />
    ));
    const input = el.querySelector('void-input') as HTMLElement;
    input.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'bad name' } }));
    expect(input.getAttribute('value')).toBe('bad name');
    expect(el.textContent).toContain('letters, numbers');

    setOpen(false);
    flush();
    setOpen(true);
    flush();
    expect(input.getAttribute('value')).toBe('ops');
    expect(el.textContent).not.toContain('letters, numbers');
  });

  it('stops listening to its elements once disposed', () => {
    const onClose = vi.fn();
    const container = document.createElement('div');
    const dispose = render(
      () => <RenameChannelDialog open={true} channel="ops" onRename={() => {}} onClose={onClose} />,
      container,
    );
    const dialog = container.querySelector('void-dialog') as HTMLElement;
    dialog.dispatchEvent(new CustomEvent('void-close', { detail: { reason: 'escape' } }));
    expect(onClose).toHaveBeenCalledOnce();
    dispose();
    dialog.dispatchEvent(new CustomEvent('void-close', { detail: { reason: 'escape' } }));
    expect(onClose).toHaveBeenCalledOnce();
  });
});
