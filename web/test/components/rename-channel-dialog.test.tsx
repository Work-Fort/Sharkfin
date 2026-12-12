// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { render } from 'solid-js/web';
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
});
