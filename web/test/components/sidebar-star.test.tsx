// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { render } from '@solidjs/web';
import { createSignal, flush } from 'solid-js';
import type { Channel, DM, UnreadCount } from '@workfort/sharkfin-client';
import { ChannelSidebar } from '../../src/components/sidebar';

function setup() {
  const [channels, setChannels] = createSignal<Channel[]>([
    { name: 'alpha', public: true, member: true },
    { name: 'beta', public: true, member: true, starred: true },
    { name: 'gamma', public: true, member: true },
    { name: 'gamma-sub', public: true, member: true, parentName: 'gamma' },
  ]);
  const [unreads, setUnreads] = createSignal<UnreadCount[]>([]);
  const dms: DM[] = [{ channel: 'dm-1', participants: ['amy', 'me'] }];
  const onSelect = vi.fn();
  const onStar = vi.fn();
  const el = document.createElement('div');
  document.body.appendChild(el);
  const dispose = render(
    () => (
      <ChannelSidebar
        channels={channels()} dms={dms} unreads={unreads()} users={[]}
        activeChannel="alpha" onSelectChannel={onSelect} onToggleStar={onStar}
        currentUsername="me"
      />
    ),
    el,
  );
  const rows = () =>
    Array.from(el.querySelectorAll('void-list')[0].querySelectorAll('void-list-item')).map((r) =>
      r.getAttribute('data-channel'),
    );
  const button = (label: string) => el.querySelector(`void-button[aria-label="${label}"]`) as HTMLElement;
  return {
    el,
    rows,
    button,
    setChannels,
    setUnreads,
    onSelect,
    onStar,
    cleanup: () => {
      dispose();
      el.remove();
    },
  };
}

describe('ChannelSidebar stars', () => {
  it('reorders rows without duplicating them', () => {
    const t = setup();
    expect(t.rows()).toEqual(['beta', 'alpha', 'gamma', 'gamma-sub']);

    const betaRow = t.el.querySelector('void-list-item[data-channel="beta"]');
    t.setUnreads([{ channel: 'gamma-sub', type: 'channel', unreadCount: 1, mentionCount: 1 }]);
    flush();
    expect(t.rows()).toEqual(['gamma', 'gamma-sub', 'beta', 'alpha']);
    // Unread changes move existing rows instead of rebuilding them.
    expect(t.el.querySelector('void-list-item[data-channel="beta"]')).toBe(betaRow);

    t.setUnreads([]);
    t.setChannels((prev) => prev.map((c) => (c.name === 'beta' ? { ...c, starred: false } : c)));
    flush();
    expect(t.rows()).toEqual(['alpha', 'beta', 'gamma', 'gamma-sub']);
    t.cleanup();
  });

  it('toggles stars without opening the row', () => {
    const t = setup();
    expect(t.button('Unstar #beta').getAttribute('aria-pressed')).toBe('true');
    expect(t.button('Unstar #beta').classList.contains('sf-star--on')).toBe(true);
    for (const [label, channel, next] of [
      ['Unstar #beta', 'beta', false],
      ['Star #gamma', 'gamma', true],
      ['Star #gamma-sub', 'gamma-sub', true],
      ['Star DM with @amy', 'dm-1', true],
    ] as const) {
      const btn = t.button(label);
      btn.click();
      btn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      expect(t.onStar).toHaveBeenLastCalledWith(channel, next);
    }
    expect(t.onSelect).not.toHaveBeenCalled();
    t.cleanup();
  });

  it('stays on the browsed tab when the lists change', () => {
    const t = setup();
    const tabs = t.el.querySelector('void-tabs') as HTMLElement & { value?: string };
    const tab = () => tabs.value ?? tabs.getAttribute('value');
    tabs.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'dms' } }));
    t.setChannels((prev) => prev.map((c) => (c.name === 'gamma' ? { ...c, starred: true } : c)));
    expect(tab()).toBe('dms');
    t.cleanup();
  });
});
