// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render } from '@solidjs/web';
import type { Channel } from '@workfort/sharkfin-client';
import { createMockClient, flushPromises } from '../helpers';

let mockClient: ReturnType<typeof createMockClient>;

vi.mock('../../src/client', () => ({
  getClient: () => mockClient,
  getApiBaseUrl: () => '',
}));

import { SettingsDialog } from '../../src/components/settings-dialog';
import { createChannelStore } from '../../src/stores/channels';

const channel = (name: string, more: Partial<Channel> = {}): Channel => ({
  uuid: `id-${name}`,
  name,
  public: true,
  member: true,
  notifyLevel: 'all',
  ...more,
});

const CHANNELS: Channel[] = [
  channel('random', { notifyLevel: 'mentions' }),
  channel('lounge-design', { parentName: 'lounge', displayName: 'design' }),
  channel('lounge', { notifyCritical: true, displayName: 'The Lounge' }),
  channel('builds', { notifyLevel: 'none', notifyCritical: true, team: { id: 't1', name: 'Platform' } as Channel['team'] }),
  channel('not-joined', { member: false }),
  channel('old', { archived: true }),
];

describe('channel notification settings', () => {
  const originalFetch = globalThis.fetch;
  let dispose: (() => void) | undefined;
  let store: ReturnType<typeof createChannelStore>;

  beforeEach(() => {
    mockClient = createMockClient();
    globalThis.fetch = vi.fn(async () => new Response('{}', { status: 200 })) as typeof fetch;
  });

  afterEach(() => {
    globalThis.fetch = originalFetch;
    dispose?.();
    dispose = undefined;
  });

  async function open(channels: Channel[] = CHANNELS): Promise<HTMLElement> {
    mockClient.channels.mockResolvedValue(channels);
    const el = document.createElement('div');
    dispose = render(() => {
      store = createChannelStore(mockClient);
      return (
        <SettingsDialog
          open={true}
          channels={store.channels()}
          onChannelNotify={(ch, change) => store.setChannelNotify(ch, change)}
          onClose={() => {}}
        />
      );
    }, el);
    await flushPromises();
    expect(el.querySelector('.sf-channel-notify__list')).toBeNull();
    fire(el.querySelector('void-tabs')!, 'void-change', { value: 'notifications' });
    await flushPromises();
    return el;
  }

  const fire = (el: Element, type: string, detail?: object) =>
    el.dispatchEvent(new CustomEvent(type, { bubbles: true, detail }));
  const rowNames = (el: HTMLElement) =>
    Array.from(el.querySelectorAll<HTMLElement>('.sf-channel-notify__row'), (r) => r.dataset.channel);
  const row = (el: HTMLElement, name: string) => el.querySelector<HTMLElement>(`[data-channel="${name}"]`)!;
  const levelControl = (el: HTMLElement, name: string) =>
    row(el, name).querySelector('void-segmented-control') as HTMLElement & { value: string };
  const criticalSwitch = (el: HTMLElement, name: string) =>
    row(el, name).querySelector('void-switch') as HTMLElement & { checked: boolean; disabled: boolean };
  // Voidable is not registered here, so a value may be an attribute or a property.
  const valueOf = (el: HTMLElement & { value?: string }) => el.value ?? el.getAttribute('value');
  const isOn = (el: HTMLElement, name: 'checked' | 'disabled') =>
    Boolean((el as unknown as Record<string, unknown>)[name]) || el.hasAttribute(name);
  const stored = (name: string) => store.channels().find((c) => c.name === name)!;
  const errorText = (el: HTMLElement) => el.querySelector('void-alert[color="error"]')?.textContent;

  async function search(el: HTMLElement, value: string) {
    fire(el.querySelector('void-input[name="channel_notify_filter"]')!, 'void-input', { value });
    await flushPromises();
  }
  async function filterLevel(el: HTMLElement, value: string) {
    fire(el.querySelector('void-select[aria-label="Current level"]')!, 'void-change', { value });
    await flushPromises();
  }
  async function chooseBulk(el: HTMLElement, value: string) {
    fire(el.querySelector('void-select[aria-label="Level for all listed channels"]')!, 'void-change', { value });
    await flushPromises();
  }
  const applyButton = (el: HTMLElement) => el.querySelector<HTMLElement>('.sf-channel-notify__apply')!;

  it('lists the joined, unarchived channels with their settings', async () => {
    const el = await open();
    expect(rowNames(el)).toEqual(['builds', 'lounge', 'lounge-design', 'random']);
    expect(['builds', 'lounge', 'random'].map((n) => valueOf(levelControl(el, n)))).toEqual(['none', 'all', 'mentions']);
    expect(isOn(criticalSwitch(el, 'lounge'), 'checked')).toBe(true);
    expect(isOn(criticalSwitch(el, 'random'), 'checked')).toBe(false);
    expect(isOn(criticalSwitch(el, 'builds'), 'disabled')).toBe(true);
    expect(isOn(criticalSwitch(el, 'lounge'), 'disabled')).toBe(false);
    expect(row(el, 'builds').textContent).toContain('Platform');
    expect(row(el, 'lounge').textContent).toContain('The Lounge');
    expect(row(el, 'lounge-design').textContent).toContain('in #lounge');
  });

  it('filters by name, display name, team and level', async () => {
    const el = await open();
    for (const [term, names] of [
      ['#rand', ['random']],
      ['THE lounge', ['lounge']],
      ['platform', ['builds']],
      ['nothing-like-it', []],
      ['', ['builds', 'lounge', 'lounge-design', 'random']],
    ] as const) {
      await search(el, term);
      expect(rowNames(el), term).toEqual(names);
    }
    for (const [level, names] of [
      ['all', ['lounge', 'lounge-design']],
      ['mentions', ['random']],
      ['none', ['builds']],
      ['critical', ['lounge']],
    ] as const) {
      await filterLevel(el, level);
      expect(rowNames(el), level).toEqual(names);
    }
    await filterLevel(el, 'all');
    await search(el, 'design');
    expect(rowNames(el)).toEqual(['lounge-design']);
  });

  it('keeps a changed channel listed until the filters change', async () => {
    const el = await open();
    await filterLevel(el, 'all');
    const before = row(el, 'lounge');
    fire(levelControl(el, 'lounge'), 'void-change', { value: 'mentions' });
    await flushPromises();
    expect(stored('lounge').notifyLevel).toBe('mentions');
    expect(rowNames(el)).toEqual(['lounge', 'lounge-design']);
    expect(row(el, 'lounge')).toBe(before);
    expect(valueOf(levelControl(el, 'lounge'))).toBe('mentions');
    // A bulk change covers what is listed and has another level: here only lounge-design.
    expect(applyButton(el).textContent).toBe('Change 1');
    await chooseBulk(el, 'none');
    expect(applyButton(el).textContent).toBe('Change 2');

    await search(el, 'lounge');
    expect(rowNames(el)).toEqual(['lounge-design']);

    await search(el, '');
    await filterLevel(el, 'critical');
    fire(criticalSwitch(el, 'lounge'), 'void-change', { checked: false });
    await flushPromises();
    expect(rowNames(el)).toEqual(['lounge']);
    await filterLevel(el, 'mentions');
    expect(rowNames(el)).toEqual(['lounge', 'random']);
    await filterLevel(el, 'critical');
    expect(rowNames(el)).toEqual([]);
  });

  it('saves a level and the critical flag at once, in the same row', async () => {
    const el = await open();
    const before = row(el, 'random');
    fire(levelControl(el, 'random'), 'void-change', { value: 'all' });
    await flushPromises();
    expect(mockClient.setChannelNotify).toHaveBeenLastCalledWith('random', 'all');
    expect(stored('random').notifyLevel).toBe('all');

    fire(criticalSwitch(el, 'random'), 'void-change', { checked: true });
    await flushPromises();
    expect(mockClient.setChannelNotify).toHaveBeenLastCalledWith('random', undefined, { notifyCritical: true });
    expect(stored('random').notifyCritical).toBe(true);
    // A new row would lose the keyboard focus.
    expect(row(el, 'random')).toBe(before);
    expect(errorText(el)).toBeUndefined();
  });

  it('shows a change before the server answers, and reverts it with an error when it fails', async () => {
    const el = await open();
    let reject!: (err: Error) => void;
    mockClient.setChannelNotify.mockReturnValueOnce(new Promise((_, r) => (reject = r)));
    const control = levelControl(el, 'random');
    control.value = 'none'; // what the click itself does
    fire(control, 'void-change', { value: 'none' });
    await flushPromises();
    expect(stored('random').notifyLevel).toBe('none');
    reject(new Error('server said no'));
    await flushPromises();
    expect(stored('random').notifyLevel).toBe('mentions');
    expect(valueOf(control)).toBe('mentions');
    expect(errorText(el)).toBe('Could not change #random: server said no');

    mockClient.setChannelNotify.mockRejectedValueOnce(new Error('again'));
    const toggle = criticalSwitch(el, 'lounge');
    toggle.checked = false;
    fire(toggle, 'void-change', { checked: false });
    await flushPromises();
    expect(stored('lounge').notifyCritical).toBe(true);
    expect(toggle.checked).toBe(true);
    expect(errorText(el)).toBe('Could not change #lounge: again');

    // The next change that is saved clears the error.
    fire(levelControl(el, 'random'), 'void-change', { value: 'all' });
    await flushPromises();
    expect(errorText(el)).toBeUndefined();
  });

  it('ends on what the server has when changes overlap', async () => {
    const el = await open();
    const answers: { resolve: () => void; reject: (err: Error) => void }[] = [];
    mockClient.setChannelNotify.mockImplementation(
      () => new Promise<any>((resolve, reject) => answers.push({ resolve: () => resolve({}), reject })),
    );
    fire(levelControl(el, 'random'), 'void-change', { value: 'all' });
    await flushPromises();
    fire(levelControl(el, 'random'), 'void-change', { value: 'none' });
    await flushPromises();
    answers[0]!.resolve();
    await flushPromises();
    expect(stored('random').notifyLevel).toBe('none');
    answers[1]!.reject(new Error('no'));
    await flushPromises();
    expect(stored('random').notifyLevel).toBe('all');
  });

  it('changes only the listed channels that have another level', async () => {
    const el = await open();
    await search(el, 'lounge');
    await chooseBulk(el, 'none');
    expect(applyButton(el).textContent).toBe('Change 2');
    fire(applyButton(el), 'void-click');
    await flushPromises();
    expect(mockClient.setChannelNotify.mock.calls).toEqual([['lounge', 'none'], ['lounge-design', 'none']]);
    expect(stored('random').notifyLevel).toBe('mentions');
    expect(el.querySelector('void-alert[color="success"]')?.textContent).toBe('Set 2 channels to Muted.');

    await search(el, '');
    await chooseBulk(el, 'mentions');
    expect(applyButton(el).textContent).toBe('Change 3'); // not random
    await chooseBulk(el, 'none');
    expect(applyButton(el).textContent).toBe('Change 1');
  });

  it('draws long lists in parts, changes all of them a few at a time, and sums up the failures', async () => {
    const many = Array.from({ length: 250 }, (_, i) => channel(`c-${String(i).padStart(3, '0')}`));
    const el = await open(many);
    expect(rowNames(el)).toHaveLength(100);
    const more = Array.from(el.querySelectorAll('void-button')).find((b) => b.textContent === 'Show 100 more')!;
    fire(more, 'void-click');
    await flushPromises();
    expect(rowNames(el)).toHaveLength(200);

    let running = 0;
    let most = 0;
    mockClient.setChannelNotify.mockImplementation(async (name: string) => {
      most = Math.max(most, ++running);
      await new Promise((r) => setTimeout(r, 1));
      running--;
      if (Number(name.slice(2)) < 7) throw new Error('busy');
      return {} as any;
    });
    await chooseBulk(el, 'none');
    fire(applyButton(el), 'void-click');
    await flushPromises();
    expect(applyButton(el).textContent).toMatch(/^Saving \d+ of 250…$/);
    expect(isOn(applyButton(el), 'disabled')).toBe(true);
    expect(isOn(levelControl(el, 'c-000'), 'disabled')).toBe(true);
    await vi.waitFor(() => expect(applyButton(el).textContent).toBe('Change 7'), { timeout: 5000 });
    expect(mockClient.setChannelNotify).toHaveBeenCalledTimes(250);
    expect(most).toBe(6);
    expect(errorText(el)).toBe(
      'Could not change 7 of 250 channels (#c-000, #c-001, #c-002, #c-003, #c-004 and 2 more): busy',
    );
    expect(store.channels().filter((c) => c.notifyLevel === 'all')).toHaveLength(7);
  });
});
