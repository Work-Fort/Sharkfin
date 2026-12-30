// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it, vi } from 'vitest';
import { render } from '@solidjs/web';
import { createSignal, flush } from 'solid-js';
import type { Channel, UnreadCount } from '@workfort/sharkfin-client';
import { ChannelSidebar } from '../../src/components/sidebar';

const sub = (short: string, extra: Partial<Channel> = {}): Channel => ({
  name: `dev-${short}`, uuid: short, public: true, member: true, parentName: 'dev', parentUuid: 'dev', displayName: short, ...extra,
});
const CHANNELS: Channel[] = [
  { name: 'dev', uuid: 'dev', public: true, member: true },
  sub('api'), sub('docs'), sub('web'),
  { name: 'ops', uuid: 'ops', public: true, member: true },
  { ...sub('only'), name: 'ops-only', parentName: 'ops', parentUuid: 'ops' },
];

let cleanup = () => {};
afterEach(() => cleanup());

function setup(initial: readonly string[] = []) {
  const [channels, setChannels] = createSignal(CHANNELS);
  const [unreads, setUnreads] = createSignal<UnreadCount[]>([]);
  const [sorted, setSorted] = createSignal(initial);
  const [failed, setFailed] = createSignal(false);
  const order = {
    childOrder: (parent: string) => (parent === 'dev' ? sorted() : []),
    refresh: vi.fn(async () => {}),
    move: vi.fn(async () => {}),
    reset: vi.fn(async () => {}),
    failed,
    dismissFailure: vi.fn(() => void setFailed(false)),
  };
  const onSelect = vi.fn();
  const el = document.createElement('div');
  document.body.appendChild(el);
  const dispose = render(
    () => (
      <ChannelSidebar
        channels={channels()} dms={[]} unreads={unreads()} users={[]} activeChannel="dev" currentUsername="me"
        onSelectChannel={onSelect} onToggleStar={() => {}} order={order}
      />
    ),
    el,
  );
  cleanup = () => {
    dispose();
    el.remove();
  };
  flush();
  const row = (name: string) => el.querySelector<HTMLElement>(`.sf-channel-item--child[data-channel="${name}"]`)!;
  const children = () => [...el.querySelectorAll<HTMLElement>('[data-sort-in="dev"]')].map((r) => r.dataset.channel);
  const menu = (name: string) => row(name).querySelector<HTMLElement>('.sf-channel__menu');
  const open = (name: string) => {
    menu(name)!.dispatchEvent(new CustomEvent('void-open', { detail: { reason: 'trigger' } }));
    flush();
    return [...menu(name)!.querySelectorAll('void-dropdown-menu-item')];
  };
  const choose = (name: string, value: string) => {
    menu(name)!.dispatchEvent(new CustomEvent('void-select', { bubbles: true, detail: { value } }));
    flush();
  };
  return { el, order, row, children, menu, open, choose, onSelect, setChannels, setUnreads, setSorted, setFailed };
}

describe('sorting sub-channels in the sidebar', () => {
  it("lists them in the reader's order, which unread messages and mentions don't change", () => {
    const { children, setUnreads, setSorted, setChannels } = setup(['web', 'api', 'docs']);
    expect(children()).toEqual(['dev-web', 'dev-api', 'dev-docs']);
    setUnreads([{ channel: 'dev-docs', type: 'channel', unreadCount: 4, mentionCount: 2 }]);
    flush();
    expect(children()).toEqual(['dev-web', 'dev-api', 'dev-docs']);
    setChannels((prev) => [...prev, sub('aaa')]);
    flush();
    expect(children()).toEqual(['dev-web', 'dev-api', 'dev-docs', 'dev-aaa']);
    setSorted([]);
    flush();
    expect(children()).toEqual(['dev-aaa', 'dev-api', 'dev-docs', 'dev-web']);
  });

  it('keeps the rows, and so an open menu, when a sub-channel is created next to them', () => {
    const { el, row, menu, open, children, setChannels } = setup(['web', 'api', 'docs']);
    const names = ['dev-web', 'dev-api', 'dev-docs'];
    const before = names.map(row);
    const parent = el.querySelector('[data-channel="dev"]');
    open('dev-api');
    setChannels((prev) => [...prev, sub('aaa')]);
    flush();
    expect(children()).toEqual([...names, 'dev-aaa']);
    names.forEach((name, i) => expect(row(name), name).toBe(before[i]));
    expect(el.querySelector('[data-channel="dev"]')).toBe(parent);
    expect(menu('dev-api')!.querySelectorAll('void-dropdown-menu-item')).toHaveLength(3);
  });

  it('gives an only sub-channel its menu, and a channel its first sub-channel, in the same rows', () => {
    const { el, row, menu, setChannels } = setup();
    const only = row('ops-only');
    const ops = el.querySelector('[data-channel="ops"]')!;
    const second = { ...sub('two'), name: 'ops-two', parentName: 'ops', parentUuid: 'ops' };
    setChannels((prev) => [...prev, second]);
    flush();
    expect(row('ops-only')).toBe(only);
    expect(menu('ops-only')).not.toBeNull();
    setChannels((prev) => prev.filter((c) => c.parentName !== 'ops'));
    flush();
    expect(el.querySelector('[data-channel="ops"]')).toBe(ops);
    expect(ops.classList.contains('sf-channel-item--parent')).toBe(false);
    expect(ops.querySelector('.sf-channel__chevron')).toBeNull();
    setChannels((prev) => [...prev, second]);
    flush();
    expect(ops.classList.contains('sf-channel-item--parent')).toBe(true);
    expect(ops.querySelector('.sf-channel__chevron')).not.toBeNull();
    expect(row('ops-two')).not.toBeNull();
  });

  it('keeps the rows in a team section too', () => {
    const { el, row, open, setChannels } = setup();
    const team = { id: 't1', slug: 'core', name: 'Core' } as Channel['team'];
    setChannels((prev) => prev.map((c) => (c.name.startsWith('dev') ? { ...c, team } : c)));
    flush();
    expect(el.querySelector('.sf-team [data-channel="dev-api"]')).toBe(row('dev-api'));
    const before = row('dev-api');
    open('dev-api');
    setChannels((prev) => [...prev, sub('aaa', { team })]);
    flush();
    expect(row('dev-aaa')).not.toBeNull();
    expect(row('dev-api')).toBe(before);
  });

  it('has the exact menu, inside the row, with what is not possible disabled', () => {
    const { row, menu, open } = setup();
    expect(row('dev-api').contains(menu('dev-api'))).toBe(true);
    const state = (name: string) => open(name).map((i) => [i.textContent, i.hasAttribute('disabled')]);
    expect(state('dev-api')).toEqual([['Move up', true], ['Move down', false], ['Reset order', true]]);
    expect(state('dev-docs')).toEqual([['Move up', false], ['Move down', false], ['Reset order', true]]);
    expect(state('dev-web')).toEqual([['Move up', false], ['Move down', true], ['Reset order', true]]);
  });

  it('has no menu for a top-level channel or an only sub-channel', () => {
    const { el, menu } = setup();
    expect(menu('ops-only')).toBeNull();
    expect(el.querySelectorAll('.sf-channel__menu')).toHaveLength(3);
  });

  it('moves beside the neighbour and resets, without opening the channel', () => {
    const { order, open, choose, onSelect } = setup(['web', 'api', 'docs']);
    choose('dev-api', 'up');
    expect(order.move).toHaveBeenLastCalledWith('dev', 'api', 'web', 'before');
    choose('dev-api', 'down');
    expect(order.move).toHaveBeenLastCalledWith('dev', 'api', 'docs', 'after');
    expect(open('dev-api')[2]!.hasAttribute('disabled')).toBe(false);
    choose('dev-api', 'reset');
    expect(order.reset).toHaveBeenCalledWith('dev');
    expect(onSelect).not.toHaveBeenCalled();
  });

  it('opens the menu on a right click', () => {
    const { row, menu } = setup();
    const e = new MouseEvent('contextmenu', { bubbles: true, cancelable: true });
    row('dev-docs').dispatchEvent(e);
    expect(e.defaultPrevented).toBe(true);
    expect((menu('dev-docs') as HTMLElement & { open: boolean }).open).toBe(true);
  });

  it('says when the order could not be saved', () => {
    const { el, order, setFailed } = setup();
    expect(el.querySelector('.sf-sidebar__order-error')).toBeNull();
    setFailed(true);
    flush();
    expect(el.querySelector('.sf-sidebar__order-error void-alert-description')!.textContent).toBe('Could not save channel order.');
    el.querySelector<HTMLElement>('.sf-sidebar__order-error button')!.click();
    flush();
    expect(order.dismissFailure).toHaveBeenCalled();
    expect(el.querySelector('.sf-sidebar__order-error')).toBeNull();
  });
});
