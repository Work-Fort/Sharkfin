// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';

// Use vi.hoisted so these are available inside the hoisted vi.mock factory.
const mocks = vi.hoisted(() => {
  let _canFn: (p: string) => boolean = () => true;
  const _sidebarOrder = {
    childOrder: vi.fn((_parent: string): readonly string[] => []),
    move: vi.fn().mockResolvedValue(undefined),
    reset: vi.fn().mockResolvedValue(undefined),
  };
  const _joinChannel = vi.fn().mockResolvedValue(undefined);
  const _renameChannel = vi.fn().mockResolvedValue(undefined);
  const _channelsApi = vi.fn().mockResolvedValue([{ uuid: 'uuid-gen', name: 'general', public: true, member: true }]);
  const _markRead = vi.fn().mockResolvedValue(undefined);
  const _markAllRead = vi.fn().mockResolvedValue(undefined);
  const _loadAroundMessage = vi.fn().mockResolvedValue(true);
  const _send = vi.fn().mockResolvedValue(undefined);
  const _listHandles = vi.fn().mockResolvedValue([]);
  const _listeners = new Map<string, Set<(...args: unknown[]) => void>>();
  let _setChannels: ((chs: Array<{ uuid?: string; name: string; public: boolean; member: boolean }>) => void) | null = null;
  let _setActive: ((ch: string) => void) | null = null;
  let _getActive: (() => string) | null = null;
  let _setMessages: ((msgs: Array<{ id: number; channel?: string; from: string; body: string; sentAt: string }>) => void) | null = null;
  let _setUsers: ((us: Array<{ username: string; online: boolean; type?: string }>) => void) | null = null;
  return {
    setCanFn: (fn: (p: string) => boolean) => { _canFn = fn; },
    can: (p: string) => _canFn(p),
    sidebarOrder: _sidebarOrder,
    /** Only for the tests that set it. */
    outbox: undefined as unknown,
    joinChannel: _joinChannel,
    renameChannel: _renameChannel,
    channelsApi: _channelsApi,
    markRead: _markRead,
    markAllRead: _markAllRead,
    loadAroundMessage: _loadAroundMessage,
    send: _send,
    listHandles: _listHandles,
    on: vi.fn((ev: string, fn: (...args: unknown[]) => void) => {
      if (!_listeners.has(ev)) _listeners.set(ev, new Set());
      _listeners.get(ev)!.add(fn);
    }),
    off: vi.fn((ev: string, fn: (...args: unknown[]) => void) => {
      _listeners.get(ev)?.delete(fn);
    }),
    emit: (ev: string, data?: unknown) => {
      _listeners.get(ev)?.forEach((fn) => fn(data));
    },
    clearListeners: () => { _listeners.clear(); },
    registerChannelsSetter: (fn: (chs: Array<{ uuid?: string; name: string; public: boolean; member: boolean }>) => void) => {
      _setChannels = fn;
    },
    registerActiveAccessors: (getter: () => string, setter: (ch: string) => void) => {
      _getActive = getter;
      _setActive = setter;
    },
    registerMessagesSetter: (fn: (msgs: Array<{ id: number; channel?: string; from: string; body: string; sentAt: string }>) => void) => {
      _setMessages = fn;
    },
    registerUsersSetter: (fn: (us: Array<{ username: string; online: boolean; type?: string }>) => void) => {
      _setUsers = fn;
    },
    setChannels: (chs: Array<{ uuid?: string; name: string; public: boolean; member: boolean }>) => _setChannels?.(chs),
    setActiveChannel: (ch: string) => _setActive?.(ch),
    getActiveChannel: () => _getActive?.() ?? '',
    setMessages: (msgs: Array<{ id: number; channel?: string; from: string; body: string; sentAt: string }>) => _setMessages?.(msgs),
    setUsers: (us: Array<{ username: string; online: boolean; type?: string }>) => _setUsers?.(us),
  };
});

vi.mock('../../src/client', () => ({
  getClient: () => ({
    joinChannel: mocks.joinChannel,
    renameChannel: mocks.renameChannel,
    channels: mocks.channelsApi,
    markRead: mocks.markRead,
    listHandles: mocks.listHandles,
    inviteToChannel: vi.fn().mockResolvedValue(undefined),
    uiActivity: vi.fn(() => true),
    on: mocks.on,
    off: mocks.off,
  }),
}));

vi.mock('../../src/stores', async () => {
  const { createSignal } = await import('solid-js');
  const [channels, setChannels] = createSignal<Array<{ uuid?: string; name: string; public: boolean; member: boolean }>>([{ uuid: 'uuid-gen', name: 'general', public: true, member: true }]);
  const [activeChannel, setActiveChannel] = createSignal('');
  const [dms] = createSignal([]);
  const [messages, setMessages] = createSignal<Array<{ id: number; channel?: string; from: string; body: string; sentAt: string }>>([]);
  const [unreads] = createSignal([]);
  const [users, setUsers] = createSignal<Array<{ username: string; online: boolean; type?: string }>>([]);
  const [connectionState] = createSignal('connected');
  const [disconnected] = createSignal(false);
  const [loading] = createSignal(false);

  mocks.registerChannelsSetter(setChannels);
  mocks.registerActiveAccessors(activeChannel, setActiveChannel);
  mocks.registerMessagesSetter(setMessages);
  mocks.registerUsersSetter(setUsers);

  return {
    initApp: async () => {},
    getStores: () => ({
      channels: {
        channels, activeChannel, setActiveChannel, dms, setChannels, setDms: () => {},
        refreshChannels: async () => setChannels(await mocks.channelsApi()),
      },
      messages: { messages, loadAroundMessage: mocks.loadAroundMessage },
      uploads: { send: mocks.send },
      users: { users, setUsers: () => {} },
      unread: { unreads, totalUnread: () => 0, totalMentions: () => 0, setUnreads: () => {}, markChannelRead: mocks.markRead, markAllRead: mocks.markAllRead },
      permissions: { can: mocks.can, permissions: () => [] },
      sidebarOrder: mocks.sidebarOrder,
      holds: { request: () => null, visible: () => false },
      outbox: mocks.outbox,
    }),
    connectionState,
    disconnected,
    loading,
    currentUsername: () => '',
    setCurrentUsername: () => {},
    resetStores: () => {},
    enterChatView: () => {},
    leaveChatView: () => {},
    viewActive: () => true,
  };
});

import { SharkfinChat } from '../../src/components/chat';
import { OUTBOX_FULL, OutboxFullError, type OutboxItem } from '../../src/stores/outbox';
import { resetDrafts } from '../../src/lib/drafts';
import { channelActions, chooseChannelAction } from '../helpers';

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
    // Chat keeps the page URL in step with where the reader is (lib/nav-history): start each test clean.
    window.history.replaceState(null, '', '/');
  });

  beforeEach(() => {
    mocks.setCanFn(() => true);
    mocks.joinChannel.mockClear();
    mocks.renameChannel.mockClear();
    mocks.channelsApi.mockClear();
    mocks.markRead.mockClear();
    mocks.markAllRead.mockClear();
    mocks.loadAroundMessage.mockClear();
    mocks.listHandles.mockReset();
    mocks.listHandles.mockResolvedValue([]);
    mocks.on.mockClear();
    mocks.off.mockClear();
    mocks.clearListeners();
    mocks.setChannels([{ uuid: 'uuid-gen', name: 'general', public: true, member: true }]);
    mocks.setActiveChannel('');
    mocks.setMessages([]);
    mocks.setUsers([]);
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

    chooseChannelAction(el, 'Rename');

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

  it('ChannelHeaderMenuIncludesNewSubChannelAndSubChannelOrder', async () => {
    const child = (short: string) => ({
      uuid: `u-${short}`, name: `film-${short}`, public: true, member: true, parentName: 'film', parentUuid: 'u-film',
    });
    mocks.setChannels([{ uuid: 'u-film', name: 'film', public: true, member: true }, child('cast'), child('edit'), child('music')]);
    mocks.setActiveChannel('film');
    const el = renderInto(() => <SharkfinChat connected={true} />);
    await new Promise(r => setTimeout(r, 100));
    const order = () => channelActions(el).filter((l) => /sub-channel|^Move .|order/.test(l!));
    const show = async (name: string) => {
      mocks.setActiveChannel(name);
      await new Promise(r => setTimeout(r, 20));
    };

    expect(order()).toEqual(['New sub-channel']);
    chooseChannelAction(el, 'New sub-channel');
    await new Promise(r => setTimeout(r, 20));
    expect(el.querySelector('void-dialog[open] void-dialog-title')?.textContent).toBe('New Sub-Channel in #film');

    await show('film-cast');
    expect(order()).toEqual(['Move down']);
    await show('film-music');
    expect(order()).toEqual(['Move up']);
    await show('film-edit');
    expect(order()).toEqual(['Move up', 'Move down']);
    chooseChannelAction(el, 'Move up');
    expect(mocks.sidebarOrder.move).toHaveBeenLastCalledWith('u-film', 'u-edit', 'u-cast', 'before');
    chooseChannelAction(el, 'Move down');
    expect(mocks.sidebarOrder.move).toHaveBeenLastCalledWith('u-film', 'u-edit', 'u-music', 'after');

    mocks.sidebarOrder.childOrder.mockReturnValue(['u-music']);
    await show('film-music');
    expect(order()).toEqual(['Move down', 'Reset order']);
    chooseChannelAction(el, 'Reset order');
    expect(mocks.sidebarOrder.reset).toHaveBeenCalledWith('u-film');
    mocks.sidebarOrder.childOrder.mockReturnValue([]);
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
    mocks.loadAroundMessage.mockImplementationOnce(async ({ messageId: id }: { messageId: number }) => {
      mocks.setMessages([
        { id, channel: 'sharkfin', from: 'kazw', body: 'deep linked msg', sentAt: '2026-12-12T00:00:00Z' },
      ]);
    });
    const el = renderInto(() => (
      <SharkfinChat connected={true} route="/forts/default/chat?channel=uuid-sf&message_id=42" />
    ));
    await new Promise(r => setTimeout(r, 100));

    expect(el.querySelector('.sf-main__channel-name')?.textContent).toBe('sharkfin');
    expect(mocks.loadAroundMessage).toHaveBeenCalledWith({ messageId: 42 });
    expect(el.querySelector('[data-message-id="42"]')?.classList.contains('sf-msg--highlighted')).toBe(true);
  });

  it('handles workfort:deep-link CustomEvent with rawRoute/search/channel/messageId', async () => {
    mocks.setChannels([
      { uuid: 'uuid-gen', name: 'general', public: true, member: true },
      { uuid: 'uuid-sf', name: 'sharkfin', public: true, member: true },
    ]);
    mocks.loadAroundMessage.mockImplementationOnce(async ({ messageId: id }: { messageId: number }) => {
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
    expect(mocks.loadAroundMessage).toHaveBeenCalledWith({ messageId: 77 });
    expect(el.querySelector('[data-message-id="77"]')?.classList.contains('sf-msg--highlighted')).toBe(true);
  });

  it('switches to target channel BEFORE calling loadAroundMessage on cross-channel #channel#id click and highlights on first jump (#sharkfin#3294)', async () => {
    mocks.setChannels([
      { uuid: 'uuid-gen', name: 'general', public: true, member: true },
      { uuid: 'uuid-sf', name: 'sharkfin', public: true, member: true },
    ]);
    const el = renderInto(() => <SharkfinChat connected={true} />);
    mocks.setActiveChannel('general');
    mocks.setMessages([
      { id: 10, channel: 'general', from: 'kazw', body: 'see #sharkfin#3027', sentAt: '2026-12-13T09:00:00Z' },
    ]);
    await new Promise(r => setTimeout(r, 50));

    let channelAtLoadTime = '';
    mocks.loadAroundMessage.mockImplementationOnce(async ({ seq }: { seq: number }) => {
      channelAtLoadTime = mocks.getActiveChannel();
      mocks.setMessages([
        { id: 90001, seq, channel: 'sharkfin', from: 'alice', body: 'target message', sentAt: '2026-12-13T08:00:00Z' },
      ]);
      return true;
    });

    const refBtn = el.querySelector('button.sf-channel-ref--link') as HTMLButtonElement;
    expect(refBtn?.textContent).toBe('#sharkfin#3027');
    refBtn.click();
    await new Promise(r => setTimeout(r, 50));

    expect(channelAtLoadTime).toBe('sharkfin');
    expect(mocks.loadAroundMessage).toHaveBeenCalledWith({ seq: 3027 });
    const target = el.querySelector('[data-message-seq="3027"]');
    expect(target?.getAttribute('data-message-id')).toBe('90001');
    expect(target?.classList.contains('sf-msg--highlighted')).toBe(true);
  });

  it('opens an initial /c/<channel>/<seq> route and highlights the message with that seq', async () => {
    mocks.setChannels([
      { uuid: 'uuid-gen', name: 'general', public: true, member: true },
      { uuid: 'uuid-sf', name: 'sharkfin', public: true, member: true },
    ]);
    mocks.loadAroundMessage.mockImplementationOnce(async ({ seq }: { seq: number }) => {
      mocks.setMessages([
        { id: 500, seq: seq - 1, channel: 'sharkfin', from: 'kazw', body: 'before', sentAt: '2026-12-12T00:00:00Z' },
        { id: 512, seq, channel: 'sharkfin', from: 'kazw', body: 'deep linked msg', sentAt: '2026-12-12T00:00:01Z' },
      ]);
    });
    const el = renderInto(() => (
      <SharkfinChat connected={true} route="/forts/default/chat/c/sharkfin/12" />
    ));
    await new Promise(r => setTimeout(r, 100));

    expect(el.querySelector('.sf-main__channel-name')?.textContent).toBe('sharkfin');
    expect(mocks.loadAroundMessage).toHaveBeenCalledWith({ seq: 12 });
    expect(el.querySelector('.sf-msg--highlighted')?.getAttribute('data-message-seq')).toBe('12');
    expect(el.querySelector('.sf-msg--highlighted')?.getAttribute('data-message-id')).toBe('512');
  });

  it('re-renders @handle mention pills live, with a card, on handle.changed without reload', async () => {
    mocks.setChannels([{ uuid: 'uuid-wf', name: 'workfort', public: true, member: true }]);
    mocks.setUsers([{ username: 'kazw', online: true, type: 'user' }]);
    mocks.listHandles
      .mockResolvedValueOnce([])
      .mockResolvedValueOnce([
        { slug: 'workfort', mode: 'exclusive', holder: 'agent-workfort-antigravity', holderOnline: true },
      ]);
    const el = renderInto(() => <SharkfinChat connected={true} />);
    mocks.setActiveChannel('workfort');
    mocks.setMessages([
      { id: 50, channel: 'workfort', from: 'kazw', body: 'ping @workfort', sentAt: '2026-12-13T09:00:00Z' },
    ]);
    await new Promise(r => setTimeout(r, 50));
    expect(el.querySelector('.sf-mention')).toBeFalsy();

    mocks.emit('handle.changed', { slug: 'workfort', holder: 'agent-workfort-antigravity', changed: true });
    await new Promise(r => setTimeout(r, 50));

    const pill = el.querySelector('.sf-mention') as HTMLElement | null;
    expect(pill?.textContent).toBe('@workfort');
    expect(pill?.hasAttribute('title')).toBe(false);
    expect(pill?.closest('void-hover-card')).toBeTruthy();
  });

  it('closes Message info drawer on Escape without marking channel read', async () => {
    mocks.setChannels([{ uuid: 'uuid-gen', name: 'general', public: true, member: true }]);
    const el = renderInto(() => <SharkfinChat connected={true} />);
    mocks.setActiveChannel('general');
    mocks.setMessages([
      { id: 7, channel: 'general', from: 'kazw', body: 'hello', sentAt: '2026-12-13T09:00:00Z' },
    ]);
    await new Promise(r => setTimeout(r, 50));

    const replyPopover = el.querySelector('[data-message-id="7"] void-popover.sf-msg__reply-popover') as HTMLElement;
    replyPopover.dispatchEvent(new CustomEvent('void-open', { bubbles: true }));
    const menu = replyPopover.querySelector('void-menu.sf-msg__reply-menu') as HTMLElement;
    menu.dispatchEvent(new CustomEvent('void-select', { bubbles: true, detail: { value: 'info' } }));
    expect(el.querySelector('.sf-msg-info')).toBeTruthy();

    mocks.markRead.mockClear();
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', cancelable: true }));
    await new Promise(r => setTimeout(r, 0));

    expect(el.querySelector('.sf-msg-info')).toBeFalsy();
    expect(mocks.markRead).not.toHaveBeenCalled();
  });
});

describe('SharkfinChat Shift+Escape mark all read', () => {
  afterEach(() => {
    while (disposers.length > 0) disposers.pop()?.();
    document.querySelectorAll('[data-test-overlay]').forEach((n) => n.remove());
  });
  beforeEach(() => {
    mocks.markRead.mockClear();
    mocks.markAllRead.mockClear();
    mocks.setChannels([{ uuid: 'uuid-gen', name: 'general', public: true, member: true }]);
    mocks.setActiveChannel('general');
  });

  const press = (init: KeyboardEventInit) => {
    const ev = new KeyboardEvent('keydown', { key: 'Escape', cancelable: true, bubbles: true, ...init });
    window.dispatchEvent(ev);
    return ev;
  };

  it('marks all channels read on Shift+Escape without marking only the active channel', async () => {
    renderInto(() => <SharkfinChat connected={true} />);
    await new Promise((r) => setTimeout(r, 0));
    const ev = press({ shiftKey: true });
    expect(ev.defaultPrevented).toBe(true);
    expect(mocks.markAllRead).toHaveBeenCalledTimes(1);
    expect(mocks.markRead).not.toHaveBeenCalled();
  });

  it('plain Escape still marks only the active channel', async () => {
    renderInto(() => <SharkfinChat connected={true} />);
    await new Promise((r) => setTimeout(r, 0));
    press({});
    expect(mocks.markAllRead).not.toHaveBeenCalled();
    expect(mocks.markRead).toHaveBeenCalledWith('general');
  });

  it('leaves plain Escape to an open dropdown menu', async () => {
    renderInto(() => <SharkfinChat connected={true} />);
    await new Promise((r) => setTimeout(r, 0));
    const menu = document.createElement('void-dropdown-menu');
    menu.setAttribute('open', '');
    menu.setAttribute('data-test-overlay', '');
    document.body.appendChild(menu);
    press({});
    expect(mocks.markRead).not.toHaveBeenCalled();
  });

  it.each([
    ['key repeat', { repeat: true }],
    ['IME composition', { isComposing: true }],
    ['Ctrl held', { ctrlKey: true }],
    ['Alt held', { altKey: true }],
    ['Meta held', { metaKey: true }],
  ])('ignores Shift+Escape during %s', async (_label, extra) => {
    renderInto(() => <SharkfinChat connected={true} />);
    await new Promise((r) => setTimeout(r, 0));
    press({ shiftKey: true, ...extra });
    expect(mocks.markAllRead).not.toHaveBeenCalled();
  });

  it.each([
    ['open popover', 'void-popover'],
    ['open menu', 'void-menu'],
    ['open dropdown menu', 'void-dropdown-menu'],
    ['open compose suggestions', 'void-compose-input'],
    ['open dialog', 'void-dialog'],
  ])('ignores Shift+Escape with an %s and does not fall through', async (_label, tag) => {
    renderInto(() => <SharkfinChat connected={true} />);
    await new Promise((r) => setTimeout(r, 0));
    const overlay = document.createElement(tag);
    overlay.setAttribute('open', '');
    overlay.setAttribute('data-test-overlay', '');
    document.body.appendChild(overlay);
    const ev = press({ shiftKey: true });
    expect(ev.defaultPrevented).toBe(false);
    expect(mocks.markAllRead).not.toHaveBeenCalled();
    expect(mocks.markRead).not.toHaveBeenCalled();
  });
});

describe('SharkfinChat keyboard navigation', () => {
  it('steps through conversations in ranked sidebar order', async () => {
    const el = document.createElement('div');
    document.body.appendChild(el);
    const dispose = render(() => <SharkfinChat connected={true} />, el);
    await new Promise((r) => setTimeout(r, 0));
    const ranked = [
      { name: 'alpha', public: true, member: true },
      { name: 'zulu', public: true, member: true, starred: true },
    ];
    mocks.setChannels(ranked);
    mocks.setActiveChannel('zulu');
    flush();

    const press = (key: string) => window.dispatchEvent(new KeyboardEvent('keydown', { key, altKey: true, bubbles: true }));
    press('ArrowDown');
    expect(mocks.getActiveChannel()).toBe('alpha');
    press('ArrowUp');
    expect(mocks.getActiveChannel()).toBe('zulu');
    dispose();
    el.remove();
  });
});

describe('SharkfinChat sending', () => {
  it.each([
    { tooLarge: false, name: 'takes the message about a full outbox away once another message left it' },
    { tooLarge: true, name: 'keeps it for text that is too long to wait, whatever else waits' },
  ])('$name', async ({ tooLarge }) => {
    resetDrafts();
    const waiting = (id: string): OutboxItem => ({ id, channel: 'general', body: id, createdAt: '2026-01-01T00:00:00Z', status: 'queued' });
    const [items, setItems] = createSignal([waiting('a'), waiting('b')]);
    mocks.outbox = { items, send: vi.fn().mockRejectedValue(new OutboxFullError(tooLarge)), cancel: () => {}, retry: () => {} };
    try {
      const el = renderInto(() => <SharkfinChat connected={true} />);
      mocks.setCanFn(() => true);
      mocks.setChannels([{ name: 'general', public: true, member: true }]);
      mocks.setActiveChannel('general');
      await new Promise((r) => setTimeout(r, 0));
      const composer = el.querySelector('void-compose-input') as HTMLElement & { value?: string };
      composer.dispatchEvent(new CustomEvent('void-submit', { detail: { value: 'one more' }, bubbles: true }));
      const error = () => el.querySelector('.sf-send-error void-alert-description')?.textContent;
      await vi.waitFor(() => expect(error()).toBe(OUTBOX_FULL));
      setItems([waiting('b')]);
      flush();
      expect(error()).toBe(tooLarge ? OUTBOX_FULL : undefined);
      expect(composer.value).toBe('one more');
      // Nothing is ahead of it any more: it can be sent at once.
      setItems([]);
      flush();
      expect(error()).toBeUndefined();
    } finally {
      mocks.outbox = undefined;
    }
  });

  it('puts the text back in the composer of the channel it was sent from when sending fails', async () => {
    resetDrafts();
    const el = renderInto(() => <SharkfinChat connected={true} />);
    mocks.setCanFn(() => true);
    mocks.setChannels(['general', 'random'].map((name) => ({ name, public: true, member: true })));
    mocks.setActiveChannel('general');
    await new Promise((r) => setTimeout(r, 0));
    const composer = () => el.querySelector('void-compose-input') as HTMLElement & { value?: string };
    const submit = (value: string) => composer().dispatchEvent(new CustomEvent('void-submit', { detail: { value }, bubbles: true }));

    mocks.send.mockRejectedValueOnce(new Error('client: disconnected'));
    submit('unsent text');
    await vi.waitFor(() => expect(composer().value).toBe('unsent text'));
    expect(el.textContent).toContain('Message could not be sent');

    let fail!: (err: Error) => void;
    mocks.send.mockReturnValueOnce(new Promise((_, reject) => (fail = reject)));
    submit('second');
    mocks.setActiveChannel('random');
    await new Promise((r) => setTimeout(r, 0));
    fail(new Error('client: disconnected'));
    await new Promise((r) => setTimeout(r, 0));
    expect(mocks.send).toHaveBeenLastCalledWith('general', 'second');
    expect(composer().value ?? '').toBe('');
    mocks.setActiveChannel('general');
    await vi.waitFor(() => expect(composer().value).toBe('second'));
    resetDrafts();
  });
});
