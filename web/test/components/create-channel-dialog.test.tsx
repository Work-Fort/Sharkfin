// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { flush } from 'solid-js';
import { render } from '@solidjs/web';
import { SharkfinError } from '@workfort/sharkfin-client';
import { CreateChannelDialog } from '../../src/components/create-channel-dialog';
import { flushPromises } from '../helpers';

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

    expect(onCreate).toHaveBeenCalledWith('new-channel', true, {});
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
    expect(onCreate).toHaveBeenCalledWith('debug', false, { parent: 'ops' });
  });

  const core = { id: 't1', slug: 'core', name: 'Core' };
  const design = { id: 't2', slug: 'design', name: 'Design' };
  const fire = (target: Element | null | undefined, type: string, detail: object = {}) =>
    target!.dispatchEvent(new CustomEvent(type, { bubbles: true, detail }));
  const createButton = (el: Element) => [...el.querySelectorAll('void-button')].find((b) => b.textContent?.includes('Create'));

  it('creates a top-level channel with a display name in the team it was opened for', () => {
    const onCreate = vi.fn();
    const el = renderInto(() => (
      <CreateChannelDialog open={true} team={design} teams={[core, design]} onCreate={onCreate} onClose={() => {}} />
    ));
    flush();
    expect(el.querySelector('select')!.value).toBe('design');
    const [name, display] = el.querySelectorAll('void-input');
    fire(name, 'void-input', { value: 'ops' });
    fire(display, 'void-input', { value: 'x'.repeat(65) });
    fire(createButton(el), 'void-click');
    expect(onCreate).not.toHaveBeenCalled();
    fire(display, 'void-input', { value: ' Operations ' });
    fire(createButton(el), 'void-click');
    expect(onCreate).toHaveBeenCalledWith('ops', true, { team: 'design', displayName: 'Operations' });
  });

  it('offers no team without teams, and neither field for a sub-channel', () => {
    const plain = renderInto(() => <CreateChannelDialog open={true} teams={[]} onCreate={() => {}} onClose={() => {}} />);
    expect(plain.querySelector('void-select')).toBeNull();
    expect(plain.querySelectorAll('void-input')).toHaveLength(2);
    const sub = renderInto(() => (
      <CreateChannelDialog open={true} parentChannel={{ name: 'ops', public: true, member: true }} teams={[core]} onCreate={() => {}} onClose={() => {}} />
    ));
    expect(sub.querySelector('void-select')).toBeNull();
    expect(sub.querySelectorAll('void-input')).toHaveLength(1);
  });

  it('shows why the channel was not created and keeps what was typed', async () => {
    const onCreate = vi.fn().mockRejectedValue(new SharkfinError('channel name already exists: ops'));
    const el = renderInto(() => <CreateChannelDialog open={true} onCreate={onCreate} onClose={() => {}} />);
    flush();
    fire(el.querySelector('void-input'), 'void-input', { value: 'ops' });
    fire(createButton(el), 'void-click');
    await flushPromises();
    flush();
    expect(el.querySelector('void-alert')?.textContent).toBe('channel name already exists: ops');
    fire(createButton(el), 'void-click');
    expect(onCreate).toHaveBeenCalledTimes(2);
  });
});
