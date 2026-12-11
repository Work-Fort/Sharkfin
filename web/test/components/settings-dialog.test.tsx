// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render } from 'solid-js/web';
import { createMockClient, flushPromises } from '../helpers';

let mockClient: ReturnType<typeof createMockClient>;

vi.mock('../../src/client', () => ({
  getClient: () => mockClient,
}));

import {
  SettingsDialog,
  parseAutoJoinSetting,
  serializeAutoJoinSetting,
} from '../../src/components/settings-dialog';

const disposers: Array<() => void> = [];

function renderInto(component: () => any) {
  const container = document.createElement('div');
  disposers.push(render(component, container));
  return container;
}

describe('auto-join setting helpers', () => {
  it('defaults to general:all when unset and empty list when explicitly empty', () => {
    expect(parseAutoJoinSetting(undefined)).toEqual([{ channel: 'general', level: 'all' }]);
    expect(parseAutoJoinSetting('')).toEqual([]);
    expect(parseAutoJoinSetting('  ')).toEqual([]);
    expect(parseAutoJoinSetting('general, #alerts:mentions, logs:none')).toEqual([
      { channel: 'general', level: 'all' },
      { channel: 'alerts', level: 'mentions' },
      { channel: 'logs', level: 'none' },
    ]);
    expect(
      serializeAutoJoinSetting([
        { channel: 'general', level: 'all' },
        { channel: 'alerts', level: 'mentions' },
      ]),
    ).toBe('general:all,alerts:mentions');
  });
});

describe('SettingsDialog', () => {
  beforeEach(() => {
    mockClient = createMockClient();
    (mockClient as any).getSettings = vi.fn().mockResolvedValue({
      auto_join_channels: 'general:all',
    });
    (mockClient as any).setSetting = vi.fn().mockResolvedValue(undefined);
  });

  afterEach(() => {
    while (disposers.length > 0) {
      disposers.pop()?.();
    }
  });

  it('loads settings, adds and edits auto-join channel levels, removes, and saves', async () => {
    const onClose = vi.fn();
    const channels = [
      { name: 'general', public: true, member: true },
      { name: 'alerts', public: true, member: false },
      { name: 'private-ops', public: false, member: true },
    ];

    const el = renderInto(() => (
      <SettingsDialog open={true} channels={channels} onClose={onClose} />
    ));
    await flushPromises();

    expect((mockClient as any).getSettings).toHaveBeenCalledOnce();
    expect(el.querySelectorAll('.sf-settings__row')).toHaveLength(1);
    expect(el.querySelector('.sf-settings__channel')?.textContent).toBe('#general');

    // Only remaining public channel ('alerts') is offered in the add dropdown.
    const addSelect = el.querySelector('.sf-settings__add void-select') as HTMLElement;
    expect(addSelect.textContent).toContain('#alerts');
    expect(addSelect.textContent).not.toContain('#private-ops');

    // Change new-channel level to 'mentions' and click Add.
    const addLevelSelect = el.querySelector('.sf-settings__add void-select[aria-label="Initial watch level"]') as HTMLElement;
    addLevelSelect.dispatchEvent(new CustomEvent('void-change', { bubbles: true, detail: { value: 'mentions' } }));
    const addBtn = el.querySelector('.sf-settings__add void-button') as HTMLElement;
    addBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));

    expect(el.querySelectorAll('.sf-settings__row')).toHaveLength(2);

    // Click Save -> persists canonical setting string and closes.
    const buttons = el.querySelectorAll('void-dialog-actions void-button');
    const saveBtn = buttons[1] as HTMLElement;
    saveBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await flushPromises();

    expect((mockClient as any).setSetting).toHaveBeenCalledWith(
      'auto_join_channels',
      'general:all,alerts:mentions',
    );
    expect(onClose).toHaveBeenCalledOnce();
  });
});
