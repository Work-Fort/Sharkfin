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
});
