// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { render } from 'solid-js/web';
import { CreateChannelDialog } from '../../src/components/create-channel-dialog';

function renderInto(component: () => any) {
  const container = document.createElement('div');
  render(component, container);
  return container;
}

describe('CreateChannelDialog', () => {
  it('renders dialog with channel name input', () => {
    const el = renderInto(() => (
      <CreateChannelDialog open={true} onCreate={() => {}} onClose={() => {}} />
    ));
    expect(el.querySelector('void-dialog')).toBeTruthy();
    expect(el.querySelector('void-input[placeholder*="hannel"]')).toBeTruthy();
  });

  it('renders public/private toggle', () => {
    const el = renderInto(() => (
      <CreateChannelDialog open={true} onCreate={() => {}} onClose={() => {}} />
    ));
    const checkbox = el.querySelector('void-checkbox');
    expect(checkbox).toBeTruthy();
  });

  it('calls onCreate with name and visibility', () => {
    const onCreate = vi.fn();
    const el = renderInto(() => (
      <CreateChannelDialog open={true} onCreate={onCreate} onClose={() => {}} />
    ));
    const input = el.querySelector('void-input') as HTMLElement;
    input.dispatchEvent(new CustomEvent('void-input', {
      bubbles: true,
      detail: { value: 'new-channel' },
    }));

    const buttons = el.querySelectorAll('void-button');
    const createBtn = Array.from(buttons).find(b => b.textContent?.includes('Create'));
    createBtn?.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));

    expect(onCreate).toHaveBeenCalledWith('new-channel', true);
  });

  it('locks private visibility and previews canonical slug for sub-channels', () => {
    const onCreate = vi.fn();
    const el = renderInto(() => (
      <CreateChannelDialog
        open={true}
        parentChannel={{ name: 'ops', public: false, member: true }}
        onCreate={onCreate}
        onClose={() => {}}
      />
    ));
    expect(el.querySelector('void-dialog-title')?.textContent).toContain('#ops');
    const checkbox = el.querySelector('void-checkbox') as HTMLElement;
    expect(checkbox.hasAttribute('disabled')).toBe(true);

    const input = el.querySelector('void-input') as HTMLElement;
    input.dispatchEvent(new CustomEvent('void-input', {
      bubbles: true,
      detail: { value: 'debug' },
    }));
    expect(el.querySelector('.sf-dialog__hint')?.textContent).toContain('#ops-debug');

    const createBtn = Array.from(el.querySelectorAll('void-button')).find(b => b.textContent?.includes('Create'));
    createBtn?.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onCreate).toHaveBeenCalledWith('debug', false, 'ops');
  });
});
