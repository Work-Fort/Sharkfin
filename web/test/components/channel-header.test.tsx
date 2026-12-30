// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, it, expect, vi } from 'vitest';
import { flush } from 'solid-js';
import { render } from '@solidjs/web';
import { ChannelHeader, NARROW_WIDTH } from '../../src/components/channel-header';
import { wideWindow } from '../helpers';

function renderInto(component: () => any) {
  const container = document.createElement('div');
  render(component, container);
  return container;
}

describe('ChannelHeader', () => {
  let restoreWindow = () => {};
  beforeEach(() => {
    restoreWindow = wideWindow();
  });
  afterEach(() => restoreWindow());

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

  it('shows invite button for private channels', () => {
    const el = renderInto(() => (
      <ChannelHeader name="private" isPublic={false} onInvite={() => {}} />
    ));
    expect(el.querySelector('void-button')).toBeTruthy();
  });

  it('hides invite button for public channels', () => {
    const el = renderInto(() => (
      <ChannelHeader name="public" isPublic={true} onInvite={() => {}} />
    ));
    expect(el.querySelector('void-button')).toBeFalsy();
  });

  it('draws every channel action with an outline', () => {
    const variants = (over: object) => {
      const el = renderInto(() => (
        <ChannelHeader
          name="ops"
          isPublic={true}
          onRename={() => {}}
          onChangeVisibility={() => {}}
          onChangeDefault={() => {}}
          onArchive={() => {}}
          onUnarchive={() => {}}
          can={() => true}
          {...over}
        />
      ));
      return Array.from(el.querySelectorAll('void-button')).map((b) => [b.textContent?.trim(), b.getAttribute('variant')]);
    };
    const outlined = (...labels: string[]) => labels.map((label) => [label, 'outline']);
    expect(variants({})).toEqual(outlined('Rename', 'Make private', 'Make default', 'Archive'));
    expect(variants({ isPublic: false, isDefault: true })).toEqual(outlined('Rename', 'Make public', 'Remove default', 'Archive'));
    expect(variants({ archived: true })).toEqual(outlined('Unarchive'));
  });

  it('offers Wake agents to operators, except in archived channels and DMs', () => {
    const onWakeAgents = vi.fn();
    const labels = (over: object) => {
      const el = renderInto(() => (
        <ChannelHeader name="ops" isPublic={false} onWakeAgents={onWakeAgents} can={(p) => p === 'manage_roles'} {...over} />
      ));
      const buttons = Array.from(el.querySelectorAll('void-button'));
      buttons[0]?.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
      return buttons.map((b) => b.textContent?.trim());
    };
    expect(labels({})).toEqual(['Wake agents']);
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
      return Array.from(el.querySelectorAll('void-button')).map((b) => b.textContent?.trim());
    };
    expect(labels({})).toEqual(['Set team', 'Move']);
    expect(labels({}, ['move_channel'])).toEqual(['Move']);
    expect(labels({ onMove: undefined })).toEqual(['Set team']);
    expect(labels({ archived: true })).toEqual([]);
    expect(labels({ isDM: true })).toEqual([]);
  });

  it('offers the other visibility only to people allowed to change it', () => {
    const onChangeVisibility = vi.fn();
    const labels = (el: HTMLElement) => Array.from(el.querySelectorAll('void-button')).map((b) => b.textContent?.trim());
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
    el.querySelector('void-button')?.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onChangeVisibility).toHaveBeenCalledOnce();
    expect(labels(header({ isPublic: false }))).toEqual(['Make public']);

    expect(labels(header({ can: () => false }))).toEqual([]);
    expect(labels(header({ can: undefined }))).toEqual([]);
    expect(labels(header({ isDM: true }))).toEqual([]);
    expect(labels(header({ archived: true }))).toEqual([]);
  });

  it('offers to change the default flag only on public channels and to people allowed to', () => {
    const onChangeDefault = vi.fn();
    const labels = (el: HTMLElement) => Array.from(el.querySelectorAll('void-button')).map((b) => b.textContent?.trim());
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
    el.querySelector('void-button')?.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onChangeDefault).toHaveBeenCalledOnce();
    expect(labels(header({ isDefault: true }))).toEqual(['Remove default']);
    expect(labels(header({ isPublic: false }))).toEqual([]);
    expect(labels(header({ isPublic: false, isDefault: true }))).toEqual(['Remove default']);
    expect(labels(header({ can: () => false }))).toEqual([]);
    expect(labels(header({ isDM: true }))).toEqual([]);
    expect(labels(header({ archived: true }))).toEqual([]);
  });

  it('renders void-divider', () => {
    const el = renderInto(() => <ChannelHeader name="general" />);
    expect(el.querySelector('void-divider')).toBeTruthy();
  });

  it('shows Rename button only for non-DM channels when permitted and triggers onRename', () => {
    const onRename = vi.fn();
    const adminEl = renderInto(() => (
      <ChannelHeader
        name="agent-ops"
        isPublic={true}
        isDM={false}
        onRename={onRename}
        can={(p) => p === 'rename_channel'}
      />
    ));
    const renameBtn = Array.from(adminEl.querySelectorAll('void-button')).find(
      (b) => b.textContent?.trim() === 'Rename',
    );
    expect(renameBtn).toBeTruthy();
    renameBtn?.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    expect(onRename).toHaveBeenCalledOnce();

    const userEl = renderInto(() => (
      <ChannelHeader
        name="agent-ops"
        isPublic={true}
        isDM={false}
        onRename={onRename}
        can={() => false}
      />
    ));
    expect(userEl.querySelector('void-button')).toBeFalsy();

    const dmEl = renderInto(() => (
      <ChannelHeader
        name="dm-alice-bob"
        isPublic={false}
        isDM={true}
        onRename={onRename}
        can={() => true}
      />
    ));
    const dmRenameBtn = Array.from(dmEl.querySelectorAll('void-button')).find(
      (b) => b.textContent?.trim() === 'Rename',
    );
    expect(dmRenameBtn).toBeFalsy();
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
    const dot = el.querySelector('void-status-dot') as any;
    expect(dot?.status ?? dot?.getAttribute('status')).toBe('online');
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

  it('shows Archive next to Rename except on general/DMs and renders Archived/Unarchive state', () => {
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
    const archiveBtn = Array.from(opsEl.querySelectorAll('void-button')).find(
      (b) => b.textContent?.trim() === 'Archive',
    );
    expect(archiveBtn).toBeTruthy();
    archiveBtn?.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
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
    expect(
      Array.from(generalEl.querySelectorAll('void-button')).find((b) => b.textContent?.trim() === 'Archive'),
    ).toBeFalsy();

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
    const unarchiveBtn = Array.from(archivedEl.querySelectorAll('void-button')).find(
      (b) => b.textContent?.trim() === 'Unarchive',
    );
    expect(unarchiveBtn).toBeTruthy();
    unarchiveBtn?.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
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

  describe('in a narrow window', () => {
    const original = window.matchMedia;
    let width = NARROW_WIDTH;
    beforeEach(() => {
      width = NARROW_WIDTH;
      window.matchMedia = ((q: string) => ({
        matches: width <= Number(/max-width: (\d+)px/.exec(q)?.[1]),
        media: q,
        addEventListener: () => {},
        removeEventListener: () => {},
      })) as unknown as typeof window.matchMedia;
    });
    afterEach(() => {
      window.matchMedia = original;
    });

    const handlers = () => ({
      onRename: vi.fn(),
      onChangeVisibility: vi.fn(),
      onArchive: vi.fn(),
      onUnarchive: vi.fn(),
      onInvite: vi.fn(),
    });
    const openMenu = (el: HTMLElement) => {
      el.querySelector('void-popover')!.dispatchEvent(new CustomEvent('void-open'));
      flush();
      return el.querySelector('void-menu')!;
    };
    const labels = (el: HTMLElement) => Array.from(el.querySelectorAll('void-menu-item')).map((i) => i.textContent?.trim());

    it('folds the actions up to the breakpoint, and not above it', () => {
      const buttons = () =>
        Array.from(
          renderInto(() => <ChannelHeader name="ops" can={() => true} onRename={() => {}} />).querySelectorAll('void-button'),
        ).map((b) => b.getAttribute('aria-label') ?? b.textContent?.trim());
      expect(buttons()).toEqual(['Channel actions']);
      width = NARROW_WIDTH + 1;
      expect(buttons()).toEqual(['Rename']);
    });

    it('moves the allowed actions into one menu', () => {
      const on = handlers();
      const el = renderInto(() => <ChannelHeader name="ops" isPublic={false} can={() => true} {...on} />);
      expect(Array.from(el.querySelectorAll('void-button')).map((b) => b.getAttribute('aria-label'))).toEqual(['Channel actions']);
      const menu = openMenu(el);
      expect(labels(el)).toEqual(['Rename', 'Make public', 'Archive', 'Invite']);
      for (const [value, handler] of [
        ['rename', on.onRename],
        ['visibility', on.onChangeVisibility],
        ['archive', on.onArchive],
        ['invite', on.onInvite],
      ] as const) {
        menu.dispatchEvent(new CustomEvent('void-select', { detail: { value } }));
        expect(handler).toHaveBeenCalledOnce();
      }
    });

    it('offers only Unarchive for an archived channel', () => {
      const on = handlers();
      const el = renderInto(() => <ChannelHeader name="ops" archived can={() => true} {...on} />);
      openMenu(el).dispatchEvent(new CustomEvent('void-select', { detail: { value: 'unarchive' } }));
      expect(labels(el)).toEqual(['Unarchive']);
      expect(on.onUnarchive).toHaveBeenCalledOnce();
    });

    it('has no menu when nothing is allowed', () => {
      const el = renderInto(() => <ChannelHeader name="ops" isPublic={true} can={() => false} {...handlers()} />);
      expect(el.querySelector('void-popover')).toBeFalsy();
      expect(el.querySelector('void-button')).toBeFalsy();
    });
  });
});
