// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, it, expect, vi } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';
import { ChannelHeader } from '../../src/components/channel-header';
import { channelActions, chooseChannelAction } from '../helpers';

function renderInto(component: () => any) {
  const container = document.createElement('div');
  render(component, container);
  return container;
}

describe('ChannelHeader', () => {
  it('renders channel name with hash', () => {
    const el = renderInto(() => <ChannelHeader name="general" />);
    expect(el.querySelector('.sf-main__channel-hash')?.textContent).toBe('#');
    expect(el.querySelector('.sf-main__channel-name')?.textContent).toBe('general');
  });

  it('has the whole name in a tooltip, for when it is cut off', () => {
    const title = (over: object) =>
      renderInto(() => <ChannelHeader name="ops" {...over} />).querySelector('.sf-main__channel-name')?.getAttribute('title');
    expect(title({})).toBe('#ops');
    expect(title({ displayName: 'Operations' })).toBe('Operations (#ops)');
    expect(title({ name: 'dm_alice_bob', displayName: 'bob', isDM: true })).toBe('bob');
  });

  it('renders topic when provided', () => {
    const el = renderInto(() => <ChannelHeader name="general" topic="Team updates" />);
    expect(el.querySelector('.sf-main__topic')?.textContent).toBe('Team updates');
  });

  it('renders without topic', () => {
    const el = renderInto(() => <ChannelHeader name="random" />);
    expect(el.querySelector('.sf-main__topic')).toBeFalsy();
  });

  it('offers Invite in private channels only', () => {
    const labels = (isPublic: boolean) =>
      channelActions(renderInto(() => <ChannelHeader name="ops" isPublic={isPublic} onInvite={() => {}} />));
    expect(labels(false)).toEqual(['Invite']);
    expect(labels(true)).toEqual([]);
  });

  it('keeps the items of an open menu when the actions change, so that the focus stays', () => {
    const [isPublic, setPublic] = createSignal(false);
    const [canMove, setCanMove] = createSignal(false);
    const el = renderInto(() => (
      <ChannelHeader
        name="ops"
        isPublic={isPublic()}
        onNewSubChannel={() => {}}
        onMoveUp={canMove() ? () => {} : undefined}
        onRename={() => {}}
        onChangeVisibility={() => {}}
        can={() => true}
      />
    ));
    expect(channelActions(el)).toEqual(['New sub-channel', 'Rename', 'Make public']);
    const before = Array.from(el.querySelectorAll('void-menu-item'));
    setPublic(true);
    setCanMove(true);
    flush();
    const after = Array.from(el.querySelectorAll('void-menu-item'));
    expect(after.map((i) => i.textContent)).toEqual(['New sub-channel', 'Move up', 'Rename', 'Make private']);
    expect(before.every((item) => after.includes(item))).toBe(true);
  });

  it('offers Wake agents to operators, except in archived channels and DMs', () => {
    const onWakeAgents = vi.fn();
    const labels = (over: object) => {
      const el = renderInto(() => (
        <ChannelHeader name="ops" isPublic={false} onWakeAgents={onWakeAgents} can={(p) => p === 'manage_roles'} {...over} />
      ));
      return channelActions(el);
    };
    expect(labels({})).toEqual(['Wake agents']);
    chooseChannelAction(
      renderInto(() => <ChannelHeader name="ops" onWakeAgents={onWakeAgents} can={(p) => p === 'manage_roles'} />),
      'Wake agents',
    );
    expect(onWakeAgents).toHaveBeenCalledOnce();
    expect(labels({ archived: true })).toEqual([]);
    expect(labels({ isDM: true })).toEqual([]);
    expect(labels({ can: () => false })).toEqual([]);
  });

  it('offers Set team and Move only where they apply and to people allowed to', () => {
    const labels = (over: object, allowed = ['set_channel_team', 'move_channel']) => {
      const el = renderInto(() => (
        <ChannelHeader name="ops" isPublic={true} onSetTeam={() => {}} onMove={() => {}} can={(p) => allowed.includes(p)} {...over} />
      ));
      return channelActions(el);
    };
    expect(labels({})).toEqual(['Set team', 'Move']);
    expect(labels({}, ['move_channel'])).toEqual(['Move']);
    expect(labels({ onMove: undefined })).toEqual(['Set team']);
    expect(labels({ archived: true })).toEqual([]);
    expect(labels({ isDM: true })).toEqual([]);
  });

  it('offers the other visibility only to people allowed to change it', () => {
    const onChangeVisibility = vi.fn();
    const labels = channelActions;
    const header = (over: object) =>
      renderInto(() => (
        <ChannelHeader
          name="ops"
          isPublic={true}
          onChangeVisibility={onChangeVisibility}
          can={(p) => p === 'change_channel_visibility'}
          {...over}
        />
      ));

    const el = header({});
    expect(labels(el)).toEqual(['Make private']);
    chooseChannelAction(el, 'Make private');
    expect(onChangeVisibility).toHaveBeenCalledOnce();
    expect(labels(header({ isPublic: false }))).toEqual(['Make public']);

    expect(labels(header({ can: () => false }))).toEqual([]);
    expect(labels(header({ can: undefined }))).toEqual([]);
    expect(labels(header({ isDM: true }))).toEqual([]);
    expect(labels(header({ archived: true }))).toEqual([]);
  });

  it('offers to change the default flag only on public channels and to people allowed to', () => {
    const onChangeDefault = vi.fn();
    const labels = channelActions;
    const header = (over: object) =>
      renderInto(() => (
        <ChannelHeader
          name="ops"
          isPublic={true}
          onChangeDefault={onChangeDefault}
          can={(p) => p === 'set_default_channel'}
          {...over}
        />
      ));

    const el = header({});
    expect(labels(el)).toEqual(['Make default']);
    chooseChannelAction(el, 'Make default');
    expect(onChangeDefault).toHaveBeenCalledOnce();
    expect(labels(header({ isDefault: true }))).toEqual(['Remove default']);
    expect(labels(header({ isPublic: false }))).toEqual([]);
    expect(labels(header({ isPublic: false, isDefault: true }))).toEqual(['Remove default']);
    expect(labels(header({ can: () => false }))).toEqual([]);
    expect(labels(header({ isDM: true }))).toEqual([]);
    expect(labels(header({ archived: true }))).toEqual([]);
  });

  it('ChannelHeaderMenuIncludesNewSubChannelAndSubChannelOrder', () => {
    const on = { onNewSubChannel: vi.fn(), onMoveUp: vi.fn(), onMoveDown: vi.fn(), onResetOrder: vi.fn(), onRename: vi.fn(), onArchive: vi.fn() };
    const header = (over: object) =>
      renderInto(() => <ChannelHeader name="ops" isPublic={true} onRename={on.onRename} onArchive={on.onArchive} can={() => true} {...over} />);
    /** The menu's items in order, with "|" for the line. */
    const layout = (el: HTMLElement) => {
      channelActions(el);
      return Array.from(el.querySelectorAll('void-menu-item, void-menu void-divider')).map((i) =>
        i.localName === 'void-divider' ? '|' : i.textContent?.trim(),
      );
    };

    const top = header({ onNewSubChannel: on.onNewSubChannel });
    expect(layout(top)).toEqual(['New sub-channel', '|', 'Rename', 'Archive']);
    chooseChannelAction(top, 'New sub-channel');
    expect(on.onNewSubChannel).toHaveBeenCalledOnce();
    expect(layout(header({ onNewSubChannel: on.onNewSubChannel, can: (p: string) => p !== 'create_channel' }))).toEqual(['Rename', 'Archive']);

    const order = { onMoveUp: on.onMoveUp, onMoveDown: on.onMoveDown, onResetOrder: on.onResetOrder };
    const sub = header(order);
    expect(layout(sub)).toEqual(['Move up', 'Move down', 'Reset order', '|', 'Rename', 'Archive']);
    for (const [label, handler] of [['Move up', on.onMoveUp], ['Move down', on.onMoveDown], ['Reset order', on.onResetOrder]] as const) {
      chooseChannelAction(sub, label);
      expect(handler, label).toHaveBeenCalledOnce();
    }
    expect(layout(header({ onMoveDown: on.onMoveDown }))).toEqual(['Move down', '|', 'Rename', 'Archive']);
    // Sorting is the reader's own, so it needs no permission; there is no line without other actions.
    expect(layout(header({ onMoveUp: on.onMoveUp, can: () => false }))).toEqual(['Move up']);
    expect(layout(header({}))).toEqual(['Rename', 'Archive']);
    for (const over of [{ archived: true }, { isDM: true }]) expect(layout(header({ ...order, onNewSubChannel: on.onNewSubChannel, ...over }))).toEqual([]);
  });

  it('renders void-divider', () => {
    const el = renderInto(() => <ChannelHeader name="general" />);
    expect(el.querySelector('void-divider')).toBeTruthy();
  });

  it('offers Rename only for non-DM channels when permitted and triggers onRename', () => {
    const onRename = vi.fn();
    const header = (over: object) =>
      renderInto(() => (
        <ChannelHeader name="agent-ops" isPublic={true} onRename={onRename} can={(p) => p === 'rename_channel'} {...over} />
      ));
    const el = header({});
    expect(channelActions(el)).toEqual(['Rename']);
    chooseChannelAction(el, 'Rename');
    expect(onRename).toHaveBeenCalledOnce();
    expect(channelActions(header({ can: () => false }))).toEqual([]);
    expect(channelActions(header({ isPublic: false, isDM: true, can: () => true }))).toEqual([]);
  });

  it('renders DM participant avatar, name, and status dot instead of #', () => {
    const el = renderInto(() => (
      <ChannelHeader
        name="dm_alice_bob"
        displayName="bob"
        isDM={true}
        presenceStatus="online"
        isPublic={false}
      />
    ));
    expect(el.querySelector('.sf-main__channel-hash')).toBeFalsy();
    expect(el.querySelector('.sf-main__channel-name')?.textContent).toBe('bob');
    const avatar = el.querySelector('void-avatar') as any;
    expect(avatar).toBeTruthy();
    expect(avatar.alt ?? avatar.getAttribute('alt')).toBe('bob');
    expect(avatar.status ?? avatar.getAttribute('status')).toBe('online');
  });

  it('offers the notification levels and critical alerts of a channel', () => {
    const onNotifyChange = vi.fn().mockResolvedValue(true);
    const onCriticalChange = vi.fn().mockResolvedValue(true);
    const header = (over: object) =>
      renderInto(() => (
        <ChannelHeader
          name="ops"
          isPublic={true}
          notifyLevel="all"
          onNotifyChange={onNotifyChange}
          onCriticalChange={onCriticalChange}
          {...over}
        />
      ));
    const trigger = (el: HTMLElement) => el.querySelector('void-button.sf-main__notify')?.textContent?.trim();
    const toggle = (el: HTMLElement) => el.querySelector('void-switch') as HTMLElement;

    const el = header({});
    expect(trigger(el)).toBe('All messages');
    const group = el.querySelector('void-radio-group') as HTMLElement;
    expect(Array.from(group.querySelectorAll('void-radio')).map((r) => r.textContent?.trim())).toEqual([
      'All messages',
      'Mentions only',
      'Muted',
    ]);
    group.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'mentions' } }));
    expect(onNotifyChange).toHaveBeenCalledWith('mentions');
    expect(toggle(el).textContent?.trim()).toBe('Critical alerts');
    expect(toggle(el).hasAttribute('checked')).toBe(false);
    toggle(el).dispatchEvent(new CustomEvent('void-change', { detail: { checked: true } }));
    expect(onCriticalChange).toHaveBeenCalledWith(true);

    const on = header({ notifyCritical: true });
    expect(trigger(on)).toBe('Critical');
    expect(toggle(on).hasAttribute('checked')).toBe(true);

    // Muting silences critical alerts too.
    const muted = header({ notifyLevel: 'none', notifyCritical: true });
    expect(trigger(muted)).toBe('Muted');
    expect(toggle(muted).hasAttribute('disabled')).toBe(true);
    expect(muted.querySelector('.sf-notify-menu__hint')?.textContent).toContain('Muted');
  });

  it('offers only critical alerts in a DM', () => {
    const el = renderInto(() => <ChannelHeader name="dm_alice_bob" displayName="bob" isDM={true} onCriticalChange={vi.fn()} />);
    expect(el.querySelector('void-radio-group')).toBeFalsy();
    const toggle = el.querySelector('void-switch') as HTMLElement;
    expect(toggle).toBeTruthy();
    expect(toggle.hasAttribute('disabled')).toBe(false);
  });

  it('puts the switch back when the change is not saved', async () => {
    const el = renderInto(() => (
      <ChannelHeader name="ops" isPublic={true} notifyLevel="all" onNotifyChange={vi.fn()} onCriticalChange={() => Promise.resolve(false)} />
    ));
    const toggle = el.querySelector('void-switch') as HTMLElement & { checked: boolean };
    toggle.checked = true;
    toggle.dispatchEvent(new CustomEvent('void-change', { detail: { checked: true } }));
    await Promise.resolve();
    await Promise.resolve();
    expect(toggle.checked).toBe(false);
  });

  it('offers Archive after Rename except on general/DMs and renders Archived/Unarchive state', () => {
    const onArchive = vi.fn();
    const onUnarchive = vi.fn();

    const opsEl = renderInto(() => (
      <ChannelHeader
        name="ops-old"
        isPublic={true}
        isDM={false}
        onRename={() => {}}
        onArchive={onArchive}
        can={(p) => p === 'rename_channel' || p === 'archive_channel'}
      />
    ));
    expect(channelActions(opsEl)).toEqual(['Rename', 'Archive']);
    chooseChannelAction(opsEl, 'Archive');
    expect(onArchive).toHaveBeenCalledOnce();

    // Never offer Archive on #general.
    const generalEl = renderInto(() => (
      <ChannelHeader
        name="general"
        isPublic={true}
        isDM={false}
        onArchive={onArchive}
        can={() => true}
      />
    ));
    expect(channelActions(generalEl)).toEqual([]);

    // Archived view shows Archived badge + Unarchive, hides Rename/Invite/Notify.
    const archivedEl = renderInto(() => (
      <ChannelHeader
        name="ops-old"
        isPublic={false}
        isDM={false}
        archived={true}
        onNotifyChange={() => {}}
        onRename={() => {}}
        onInvite={() => {}}
        onUnarchive={onUnarchive}
        can={() => true}
      />
    ));
    expect(archivedEl.querySelector('void-badge')?.textContent).toBe('Archived');
    expect(archivedEl.querySelector('.sf-main__notify')).toBeFalsy();
    expect(channelActions(archivedEl)).toEqual(['Unarchive']);
    chooseChannelAction(archivedEl, 'Unarchive');
    expect(onUnarchive).toHaveBeenCalledOnce();
  });

  it('shows a star toggle and hides it on unstarred archived channels', () => {
    const onToggle = vi.fn();
    const el = renderInto(() => <ChannelHeader name="general" onToggleStar={onToggle} />);
    const star = el.querySelector('void-button[aria-label="Star #general"]')!;
    star.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onToggle).toHaveBeenCalledWith(true);

    const archived = renderInto(() => <ChannelHeader name="old" archived onToggleStar={onToggle} />);
    expect(archived.querySelector('.sf-star')).toBeFalsy();
    const starred = renderInto(() => <ChannelHeader name="old" archived starred onToggleStar={onToggle} />);
    expect(starred.querySelector('void-button[aria-label="Unstar #old"]')).toBeTruthy();
    const dm = renderInto(() => <ChannelHeader name="dm-1" displayName="amy" isDM onToggleStar={onToggle} />);
    expect(dm.querySelector('void-button[aria-label="Star DM with @amy"]')).toBeTruthy();
  });

  // At most a few controls in one row, however wide the window (#workfort#3912).
  describe.each([1600, 390])('ChannelHeaderOverflowAtWideViewport (%ipx)', (width) => {
    const original = window.matchMedia;
    afterEach(() => {
      window.matchMedia = original;
    });
    const setWidth = () => {
      window.matchMedia = ((media: string) => ({
        matches: width <= Number(/max-width: (\d+)px/.exec(media)?.[1]),
        media,
        addEventListener: () => {},
        removeEventListener: () => {},
      })) as unknown as typeof window.matchMedia;
    };
    const handlers = () => ({
      onRename: vi.fn(),
      onSetTeam: vi.fn(),
      onMove: vi.fn(),
      onChangeVisibility: vi.fn(),
      onChangeDefault: vi.fn(),
      onWakeAgents: vi.fn(),
      onArchive: vi.fn(),
      onUnarchive: vi.fn(),
      onInvite: vi.fn(),
    });
    const inline = (el: HTMLElement) => Array.from(el.querySelectorAll('void-button')).map((b) => b.getAttribute('aria-label'));

    it('has only the notifications and the actions menu inline, and every action works from the menu', () => {
      setWidth();
      const on = handlers();
      const header = (over: object) =>
        renderInto(() => (
          <ChannelHeader name="ops" notifyLevel="all" onNotifyChange={() => Promise.resolve(true)} can={() => true} {...on} {...over} />
        ));
      const inlineControls = ['Channel notifications: All messages', 'Channel actions'];

      const open = header({ isPublic: true });
      expect(inline(open)).toEqual(inlineControls);
      expect(channelActions(open)).toEqual(['Rename', 'Set team', 'Move', 'Make private', 'Make default', 'Wake agents', 'Archive']);
      const closed = header({ isPublic: false, isDefault: true });
      expect(inline(closed)).toEqual(inlineControls);
      expect(channelActions(closed)).toEqual([
        'Rename', 'Set team', 'Move', 'Make public', 'Remove default', 'Wake agents', 'Invite', 'Archive',
      ]);
      // Destructive, so last even when Invite is there.
      expect(channelActions(closed).at(-1)).toBe('Archive');

      for (const [label, handler] of [
        ['Rename', on.onRename],
        ['Set team', on.onSetTeam],
        ['Move', on.onMove],
        ['Make public', on.onChangeVisibility],
        ['Remove default', on.onChangeDefault],
        ['Wake agents', on.onWakeAgents],
        ['Archive', on.onArchive],
        ['Invite', on.onInvite],
      ] as const) {
        chooseChannelAction(closed, label);
        expect(handler, label).toHaveBeenCalledOnce();
      }
    });

    it('offers only Unarchive for an archived channel', () => {
      setWidth();
      const on = handlers();
      const el = renderInto(() => <ChannelHeader name="ops" archived can={() => true} {...on} />);
      expect(inline(el)).toEqual(['Channel actions']);
      expect(channelActions(el)).toEqual(['Unarchive']);
      chooseChannelAction(el, 'Unarchive');
      expect(on.onUnarchive).toHaveBeenCalledOnce();
    });

    it('has no menu when nothing is allowed', () => {
      setWidth();
      const el = renderInto(() => <ChannelHeader name="ops" isPublic={true} can={() => false} {...handlers()} />);
      expect(el.querySelector('void-popover')).toBeFalsy();
      expect(el.querySelector('void-button')).toBeFalsy();
    });
  });
});
