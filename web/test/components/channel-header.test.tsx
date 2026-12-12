// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { render } from 'solid-js/web';
import { ChannelHeader } from '../../src/components/channel-header';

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

  it('renders channel notification selector for channels and emits onNotifyChange', () => {
    const onNotifyChange = vi.fn();
    const el = renderInto(() => (
      <ChannelHeader
        name="sharkfin"
        isPublic={true}
        isDM={false}
        notifyLevel="all"
        onNotifyChange={onNotifyChange}
      />
    ));
    const selectHost = el.querySelector('void-select.sf-main__notify') as HTMLElement;
    expect(selectHost).toBeTruthy();
    selectHost.dispatchEvent(new CustomEvent('void-change', { detail: { value: 'mentions' }, bubbles: true }));
    expect(onNotifyChange).toHaveBeenCalledWith('mentions');

    const dmEl = renderInto(() => (
      <ChannelHeader
        name="dm_alice_bob"
        displayName="bob"
        isDM={true}
        onNotifyChange={onNotifyChange}
      />
    ));
    expect(dmEl.querySelector('void-select.sf-main__notify')).toBeFalsy();
  });
});
