// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { render } from 'solid-js/web';

// Use vi.hoisted so these are available inside the hoisted vi.mock factory.
const mocks = vi.hoisted(() => {
  let _canFn: (p: string) => boolean = () => true;
  const _joinChannel = vi.fn().mockResolvedValue(undefined);
  const _renameChannel = vi.fn().mockResolvedValue(undefined);
  const _channelsApi = vi.fn().mockResolvedValue([{ uuid: 'uuid-gen', name: 'general', public: true, member: true }]);
  const _markRead = vi.fn().mockResolvedValue(undefined);
  const _loadAroundMessage = vi.fn().mockResolvedValue(undefined);
  let _setChannels: ((chs: Array<{ uuid?: string; name: string; public: boolean; member: boolean }>) => void) | null = null;
  let _setActive: ((ch: string) => void) | null = null;
  let _setMessages: ((msgs: Array<{ id: number; channel?: string; from: string; body: string; sentAt: string }>) => void) | null = null;
  return {
    setCanFn: (fn: (p: string) => boolean) => { _canFn = fn; },
    can: (p: string) => _canFn(p),
    joinChannel: _joinChannel,
    renameChannel: _renameChannel,
    channelsApi: _channelsApi,
    markRead: _markRead,
    loadAroundMessage: _loadAroundMessage,
    registerChannelsSetter: (fn: (chs: Array<{ uuid?: string; name: string; public: boolean; member: boolean }>) => void) => {
      _setChannels = fn;
    },
    registerActiveSetter: (fn: (ch: string) => void) => {
      _setActive = fn;
    },
    registerMessagesSetter: (fn: (msgs: Array<{ id: number; channel?: string; from: string; body: string; sentAt: string }>) => void) => {
      _setMessages = fn;
    },
    setChannels: (chs: Array<{ uuid?: string; name: string; public: boolean; member: boolean }>) => _setChannels?.(chs),
    setActiveChannel: (ch: string) => _setActive?.(ch),
    setMessages: (msgs: Array<{ id: number; channel?: string; from: string; body: string; sentAt: string }>) => _setMessages?.(msgs),
  };
});

vi.mock('../../src/client', () => ({
  getClient: () => ({
    joinChannel: mocks.joinChannel,
    renameChannel: mocks.renameChannel,
    channels: mocks.channelsApi,
    markRead: mocks.markRead,
    inviteToChannel: vi.fn().mockResolvedValue(undefined),
    setState: vi.fn().mockResolvedValue(undefined),
    on: vi.fn(),
    off: vi.fn(),
  }),
}));

vi.mock('../../src/stores', async () => {
  const { createSignal } = await import('solid-js');
  const [channels, setChannels] = createSignal<Array<{ uuid?: string; name: string; public: boolean; member: boolean }>>([{ uuid: 'uuid-gen', name: 'general', public: true, member: true }]);
  const [activeChannel, setActiveChannel] = createSignal('');
  const [dms] = createSignal([]);
  const [messages, setMessages] = createSignal<Array<{ id: number; channel?: string; from: string; body: string; sentAt: string }>>([]);
  const [unreads] = createSignal([]);
  const [users] = createSignal([]);
  const [connectionState] = createSignal('connected');
  const [disconnected] = createSignal(false);
  const [loading] = createSignal(false);

  mocks.registerChannelsSetter(setChannels);
  mocks.registerActiveSetter(setActiveChannel);
  mocks.registerMessagesSetter(setMessages);

  return {
    initApp: async () => {},
    getStores: () => ({
      channels: { channels, activeChannel, setActiveChannel, dms, setChannels, setDms: () => {} },
      messages: { messages, sendMessage: vi.fn().mockResolvedValue(undefined), loadAroundMessage: mocks.loadAroundMessage },
      users: { users, setUsers: () => {} },
      unread: { unreads, totalUnread: () => 0, totalMentions: () => 0, setUnreads: () => {} },
      permissions: { can: mocks.can, permissions: () => [] },
    }),
    connectionState,
    disconnected,
    loading,
    currentUsername: () => '',
    setCurrentUsername: () => {},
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
    mocks.renameChannel.mockClear();
    mocks.channelsApi.mockClear();
    mocks.markRead.mockClear();
    mocks.loadAroundMessage.mockClear();
    mocks.setChannels([{ uuid: 'uuid-gen', name: 'general', public: true, member: true }]);
    mocks.setActiveChannel('');
    mocks.setMessages([]);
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

  it('renames active channel using UUID via RenameChannelDialog', async () => {
    mocks.setChannels([{ uuid: 'uuid-sf', name: 'agent-sharkfin', public: true, member: true }]);
    mocks.setActiveChannel('agent-sharkfin');
    const el = renderInto(() => <SharkfinChat connected={true} />);
    await new Promise(r => setTimeout(r, 100));

    const headerRenameBtn = Array.from(el.querySelectorAll('.sf-main__header void-button')).find(
      (b) => b.textContent?.trim() === 'Rename',
    ) as HTMLElement;
    expect(headerRenameBtn).toBeTruthy();
    headerRenameBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));

    const dialog = Array.from(el.querySelectorAll('void-dialog')).find(
      (d) => d.textContent?.includes('Rename Channel'),
    ) as HTMLElement;
    expect(dialog).toBeTruthy();

    const input = dialog.querySelector('void-input') as HTMLElement;
    input.dispatchEvent(new CustomEvent('void-input', { bubbles: true, detail: { value: 'sharkfin' } }));
    const submitBtn = Array.from(dialog.querySelectorAll('void-button')).find(
      (b) => b.textContent?.trim() === 'Rename',
    ) as HTMLElement;
    submitBtn.dispatchEvent(new CustomEvent('void-click', { bubbles: true }));
    await new Promise(r => setTimeout(r, 50));

    expect(mocks.renameChannel).toHaveBeenCalledWith('uuid-sf', 'sharkfin');
    expect(el.querySelector('.sf-main__channel-name')?.textContent).toBe('sharkfin');
  });

  it('navigates to channel by name or UUID on workfort:open-channel event', async () => {
    mocks.setChannels([
      { uuid: 'uuid-gen', name: 'general', public: true, member: true },
      { uuid: 'uuid-sf', name: 'sharkfin', public: true, member: true },
    ]);
    const el = renderInto(() => <SharkfinChat connected={true} />);
    await new Promise(r => setTimeout(r, 100));

    window.dispatchEvent(new CustomEvent('workfort:open-channel', { detail: { channel: 'uuid-sf' } }));
    await new Promise(r => setTimeout(r, 30));
    expect(el.querySelector('.sf-main__channel-name')?.textContent).toBe('sharkfin');
  });

  it('opens the Message info drawer from the Reply menu beside the timeline and resets on channel switch', async () => {
    mocks.setChannels([
      { uuid: 'uuid-gen', name: 'general', public: true, member: true },
      { uuid: 'uuid-sf', name: 'sharkfin', public: true, member: true },
    ]);
    const el = renderInto(() => <SharkfinChat connected={true} />);
    mocks.setActiveChannel('general');
    mocks.setMessages([
      { id: 7, channel: 'general', from: 'kazw', body: 'react to me', sentAt: '2026-12-12T00:00:00Z' },
    ]);
    await new Promise(r => setTimeout(r, 50));
    expect(el.querySelector('.sf-msg-info')).toBeFalsy();

    const replyPopover = el.querySelector('[data-message-id="7"] void-popover.sf-msg__reply-popover') as HTMLElement;
    replyPopover.dispatchEvent(new CustomEvent('void-open', { bubbles: true }));
    const menu = replyPopover.querySelector('void-menu.sf-msg__reply-menu') as HTMLElement;
    menu.dispatchEvent(new CustomEvent('void-select', { bubbles: true, detail: { value: 'info' } }));

    const drawer = el.querySelector('.sf-chat-body > aside.sf-msg-info');
    expect(drawer).toBeTruthy();
    expect(el.querySelector('.sf-chat-body > .sf-chat-col .sf-messages')).toBeTruthy();
    expect(drawer?.querySelector('.sf-msg-info__sender-name')?.textContent).toBe('kazw');
    expect(el.querySelector('[data-message-id="7"]')?.classList.contains('sf-msg--info-active')).toBe(true);

    mocks.setActiveChannel('sharkfin');
    await new Promise(r => setTimeout(r, 0));
    expect(el.querySelector('.sf-msg-info')).toBeFalsy();
  });

  it('opens initial route prop with channel and message_id and highlights target message', async () => {
    mocks.setChannels([
      { uuid: 'uuid-gen', name: 'general', public: true, member: true },
      { uuid: 'uuid-sf', name: 'sharkfin', public: true, member: true },
    ]);
    mocks.loadAroundMessage.mockImplementationOnce(async (id: number) => {
      mocks.setMessages([
        { id, channel: 'sharkfin', from: 'kazw', body: 'deep linked msg', sentAt: '2026-12-12T00:00:00Z' },
      ]);
    });
    const el = renderInto(() => (
      <SharkfinChat connected={true} route="/forts/default/chat?channel=uuid-sf&message_id=42" />
    ));
    await new Promise(r => setTimeout(r, 100));

    expect(el.querySelector('.sf-main__channel-name')?.textContent).toBe('sharkfin');
    expect(mocks.loadAroundMessage).toHaveBeenCalledWith(42);
    expect(el.querySelector('[data-message-id="42"]')?.classList.contains('sf-msg--highlighted')).toBe(true);
  });

  it('handles workfort:deep-link CustomEvent with rawRoute/search/channel/messageId', async () => {
    mocks.setChannels([
      { uuid: 'uuid-gen', name: 'general', public: true, member: true },
      { uuid: 'uuid-sf', name: 'sharkfin', public: true, member: true },
    ]);
    mocks.loadAroundMessage.mockImplementationOnce(async (id: number) => {
      mocks.setMessages([
        { id, channel: 'sharkfin', from: 'alice', body: 'linked msg', sentAt: '2026-12-12T00:00:00Z' },
      ]);
    });
    const el = renderInto(() => <SharkfinChat connected={true} />);
    await new Promise(r => setTimeout(r, 100));

    window.dispatchEvent(
      new CustomEvent('workfort:deep-link', {
        detail: {
          rawRoute: '/forts/default/chat?channel=sharkfin&message_id=77',
          search: '?channel=sharkfin&message_id=77',
          channel: 'sharkfin',
          messageId: 77,
        },
      }),
    );
    await new Promise(r => setTimeout(r, 50));

    expect(el.querySelector('.sf-main__channel-name')?.textContent).toBe('sharkfin');
    expect(mocks.loadAroundMessage).toHaveBeenCalledWith(77);
    expect(el.querySelector('[data-message-id="77"]')?.classList.contains('sf-msg--highlighted')).toBe(true);
  });
});
