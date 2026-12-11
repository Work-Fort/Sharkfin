// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render } from 'solid-js/web';

// Use vi.hoisted so these are available inside the hoisted vi.mock factory.
const mocks = vi.hoisted(() => {
  let _canFn: (p: string) => boolean = () => true;
  const _joinChannel = vi.fn().mockResolvedValue(undefined);
  const _channelsApi = vi.fn().mockResolvedValue([{ name: 'general', public: true, member: true }]);
  const _markRead = vi.fn().mockResolvedValue(undefined);
  let _setChannels: ((chs: Array<{ name: string; public: boolean; member: boolean }>) => void) | null = null;
  let _setActive: ((ch: string) => void) | null = null;
  return {
    setCanFn: (fn: (p: string) => boolean) => { _canFn = fn; },
    can: (p: string) => _canFn(p),
    joinChannel: _joinChannel,
    channelsApi: _channelsApi,
    markRead: _markRead,
    registerChannelsSetter: (fn: (chs: Array<{ name: string; public: boolean; member: boolean }>) => void) => {
      _setChannels = fn;
    },
    registerActiveSetter: (fn: (ch: string) => void) => {
      _setActive = fn;
    },
    setChannels: (chs: Array<{ name: string; public: boolean; member: boolean }>) => _setChannels?.(chs),
    setActiveChannel: (ch: string) => _setActive?.(ch),
  };
});

vi.mock('../../src/client', () => ({
  getClient: () => ({
    joinChannel: mocks.joinChannel,
    channels: mocks.channelsApi,
    markRead: mocks.markRead,
    inviteToChannel: vi.fn().mockResolvedValue(undefined),
    setState: vi.fn().mockResolvedValue(undefined),
  }),
}));

vi.mock('../../src/stores', async () => {
  const { createSignal } = await import('solid-js');
  const [channels, setChannels] = createSignal([{ name: 'general', public: true, member: true }]);
  const [activeChannel, setActiveChannel] = createSignal('');
  const [dms] = createSignal([]);
  const [messages] = createSignal([]);
  const [unreads] = createSignal([]);
  const [users] = createSignal([]);
  const [connectionState] = createSignal('connected');
  const [disconnected] = createSignal(false);
  const [loading] = createSignal(false);

  mocks.registerChannelsSetter(setChannels);
  mocks.registerActiveSetter(setActiveChannel);

  return {
    initApp: async () => {},
    getStores: () => ({
      channels: { channels, activeChannel, setActiveChannel, dms, setChannels, setDms: () => {} },
      messages: { messages, sendMessage: vi.fn().mockResolvedValue(undefined) },
      users: { users, setUsers: () => {} },
      unread: { unreads, totalUnread: () => 0, setUnreads: () => {} },
      permissions: { can: mocks.can, permissions: () => [] },
    }),
    connectionState,
    disconnected,
    loading,
    resetStores: () => {},
  };
});

import { SharkfinChat } from '../../src/components/chat';

const disposers: Array<() => void> = [];

function renderInto(component: () => any) {
  const container = document.createElement('div');
  disposers.push(render(component, container));
  return container;
}

describe('SharkfinChat', () => {
  afterEach(() => {
    while (disposers.length > 0) {
      disposers.pop()?.();
    }
  });

  beforeEach(() => {
    mocks.setCanFn(() => true);
    mocks.joinChannel.mockClear();
    mocks.channelsApi.mockClear();
    mocks.markRead.mockClear();
    mocks.setChannels([{ name: 'general', public: true, member: true }]);
    mocks.setActiveChannel('');
  });

  it('renders main layout structure when connected', async () => {
    const el = renderInto(() => <SharkfinChat connected={true} />);
    await new Promise(r => setTimeout(r, 100));
    expect(el.querySelector('.sf-main')).toBeTruthy();
    expect(el.querySelector('.sf-main__header')).toBeTruthy();
    expect(el.querySelector('.sf-messages')).toBeTruthy();
    expect(el.querySelector('.sf-input')).toBeTruthy();
  });

  it('shows sign-in banner when initApp fails', async () => {
    const stores = await import('../../src/stores');
    const original = stores.initApp;
    (stores as any).initApp = async () => { throw new Error('auth'); };
    const el = renderInto(() => <SharkfinChat connected={false} />);
    await new Promise(r => setTimeout(r, 100));
    const banner = el.querySelector('void-banner');
    expect(banner).toBeTruthy();
    expect(banner?.querySelector('void-banner-description')?.textContent).toBe('Sign in to use Chat');
    (stores as any).initApp = original;
  });

  it('shows no-permission message when history permission is denied', async () => {
    mocks.setCanFn((p: string) => p !== 'history');
    const el = renderInto(() => <SharkfinChat connected={true} />);
    await new Promise(r => setTimeout(r, 100));
    expect(el.textContent).toContain("You don't have permission to view message history.");
  });

  it('shows Join channel banner for non-member channels and calls joinChannel on click', async () => {
    mocks.setChannels([{ name: 'announcements', public: true, member: false }]);
    mocks.channelsApi.mockResolvedValue([{ name: 'announcements', public: true, member: true }]);
    const el = renderInto(() => <SharkfinChat connected={true} />);
    await new Promise(r => setTimeout(r, 100));

    const joinBar = el.querySelector('.sf-join-bar');
    expect(joinBar).toBeTruthy();
    expect(joinBar?.textContent).toContain("You're previewing #announcements.");

    const btn = joinBar?.querySelector('void-button') as HTMLElement;
    expect(btn).toBeTruthy();
    btn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await new Promise(r => setTimeout(r, 50));

    expect(mocks.joinChannel).toHaveBeenCalledWith('announcements');
    expect(mocks.markRead).toHaveBeenCalledWith('announcements');
  });
});
