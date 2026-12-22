// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { render } from '@solidjs/web';
import { createSignal, flush } from 'solid-js';
import { ChannelVisibilityDialog } from '../../src/components/channel-visibility-dialog';
import { flushPromises } from '../helpers';

const WARNING = 'Everyone who can read public channels will see its whole history.';

function renderDialog(isPublic: boolean, onConfirm: (next: boolean) => Promise<void> | void) {
  const el = document.createElement('div');
  render(
    () => <ChannelVisibilityDialog open={true} channel="ops" isPublic={isPublic} onConfirm={onConfirm} onClose={() => {}} />,
    el,
  );
  const confirm = Array.from(el.querySelectorAll('void-button')).find((b) => b.textContent?.includes('Make')) as HTMLElement;
  return { el, confirm: () => confirm.dispatchEvent(new CustomEvent('void-click', { bubbles: true })) };
}

describe('ChannelVisibilityDialog', () => {
  it('warns about the history before making a private channel public', async () => {
    const onConfirm = vi.fn().mockResolvedValue(undefined);
    const { el, confirm } = renderDialog(false, onConfirm);
    expect(el.textContent).toContain(WARNING);
    expect(onConfirm).not.toHaveBeenCalled();
    confirm();
    await flushPromises();
    expect(onConfirm).toHaveBeenCalledWith(true);
  });

  it('makes a public channel private without that warning', async () => {
    const onConfirm = vi.fn().mockResolvedValue(undefined);
    const { el, confirm } = renderDialog(true, onConfirm);
    expect(el.textContent).not.toContain(WARNING);
    confirm();
    await flushPromises();
    expect(onConfirm).toHaveBeenCalledWith(false);
  });

  it('keeps its action when the channel changes underneath it, so a second click cannot undo the first', async () => {
    const [isPublic, setIsPublic] = createSignal(false);
    const onConfirm = vi.fn(() => {
      setIsPublic(true);
    });
    const el = document.createElement('div');
    render(
      () => <ChannelVisibilityDialog open={true} channel="ops" isPublic={isPublic()} onConfirm={onConfirm} onClose={() => {}} />,
      el,
    );
    const confirm = () =>
      Array.from(el.querySelectorAll('void-button'))
        .find((b) => b.textContent?.includes('Make'))
        ?.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    confirm();
    await flushPromises();
    flush();
    expect(el.querySelector('void-dialog-title')?.textContent).toContain('Make public');
    confirm();
    await flushPromises();
    expect(onConfirm.mock.calls).toEqual([[true], [true]]);
  });

  it('shows why the server refused', async () => {
    const { el, confirm } = renderDialog(false, vi.fn().mockRejectedValue(new Error('permission denied by policy: manage ops')));
    confirm();
    await flushPromises();
    expect(el.querySelector('void-alert')?.textContent).toContain('permission denied by policy');
  });
});
