// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { createSignal, flush, onSettled } from 'solid-js';

type Handler = (data: unknown) => void;

const h = vi.hoisted(() => {
  const listeners = new Map<string, Set<(data: unknown) => void>>();
  const client = {
    on: (ev: string, fn: (data: unknown) => void) => {
      if (!listeners.has(ev)) listeners.set(ev, new Set());
      listeners.get(ev)!.add(fn);
    },
    off: (ev: string, fn: (data: unknown) => void) => {
      listeners.get(ev)?.delete(fn);
    },
  };
  return {
    listeners,
    client,
    play: vi.fn(() => true),
    unlockCleanup: vi.fn(),
    initUnlock: vi.fn(),
  };
});

vi.mock('../../src/client', () => ({
  getClient: () => h.client,
  getApiBaseUrl: () => '',
}));

vi.mock('../../src/lib/sound', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../src/lib/sound')>();
  return {
    ...actual,
    playNotificationSound: h.play,
    initSoundUnlock: () => {
      h.initUnlock();
      return h.unlockCleanup;
    },
  };
});

const [sessionUser, setSessionUser] = createSignal('');
vi.mock('../../src/lib/session-identity', () => ({
  sessionUsername: () => sessionUser(),
  ensureSessionIdentity: () => Promise.resolve(sessionUser()),
  resetSessionIdentity: () => setSessionUser(''),
}));

vi.mock('../../src/lib/hooks', () => ({
  useAuth: () => ({ user: () => null, isAuthenticated: () => false }),
}));

const [channelList] = createSignal([
  { name: 'general', public: true, member: true, notifyLevel: 'all' },
]);
const [storeUser, setStoreUser] = createSignal('');
vi.mock('../../src/stores', () => ({
  loading: () => false,
  currentUsername: () => storeUser(),
  setCurrentUsername: (u: string) => setStoreUser(u),
  getStores: () => ({
    channels: {
      channels: channelList,
      dms: () => [],
      activeChannel: () => 'general',
      setActiveChannel: () => {},
    },
    users: { users: () => [] },
    unread: { unreads: () => [] },
    permissions: { can: () => false },
  }),
}));

// The real chat acquires the shared listener on mount; mirror only that.
vi.mock('../../src/components/chat', async () => {
  const { acquireSoundListener } = await import('../../src/lib/sound-listener');
  return {
    SharkfinChat: () => {
      onSettled(() => acquireSoundListener());
      return <div data-testid="chat" />;
    },
  };
});
vi.mock('../../src/components/sidebar', () => ({ ChannelSidebar: () => <div data-testid="sidebar" /> }));
vi.mock('../../src/components/create-channel-dialog', () => ({ CreateChannelDialog: () => null }));
vi.mock('../../src/components/dm-dialog', () => ({ DMDialog: () => null }));
vi.mock('../../src/components/settings-dialog', () => ({ SettingsDialog: () => null }));

import { mount, mountSidebar, unmount, unmountSidebar } from '../../src/index';
import {
  acquireSoundListener,
  resetSoundListener,
  soundListenerRefCount,
} from '../../src/lib/sound-listener';

function emit(msg: Record<string, unknown>) {
  for (const fn of [...(h.listeners.get('message') ?? [])] as Handler[]) fn(msg);
}

const chatMsg = { channel: 'general', channelType: 'channel', from: 'bob', body: 'hi', mentions: [] };

describe('shared notification sound listener', () => {
  let chatEl: HTMLElement;
  let sidebarEl: HTMLElement;

  beforeEach(() => {
    resetSoundListener();
    h.listeners.clear();
    h.play.mockClear();
    h.initUnlock.mockClear();
    h.unlockCleanup.mockClear();
    setStoreUser('');
    setSessionUser('kazw');
    flush();
    chatEl = document.createElement('div');
    sidebarEl = document.createElement('div');
    document.body.append(chatEl, sidebarEl);
  });

  afterEach(() => {
    unmount(chatEl);
    unmountSidebar(sidebarEl);
    chatEl.remove();
    sidebarEl.remove();
    resetSoundListener();
  });

  it('chimes with only the sidebar mounted, using the session username', () => {
    mountSidebar(sidebarEl);
    flush();
    expect(soundListenerRefCount()).toBe(1);
    // SidebarLoaded hydrates the store username too.
    expect(storeUser()).toBe('kazw');

    emit(chatMsg);
    expect(h.play).toHaveBeenCalledTimes(1);
    expect(h.play).toHaveBeenCalledWith('message');
  });

  it('chimes once when chat and sidebar are both mounted', () => {
    mount(chatEl, { connected: true });
    mountSidebar(sidebarEl);
    flush();
    expect(soundListenerRefCount()).toBeGreaterThan(1);
    expect(h.listeners.get('message')?.size).toBe(1);
    expect(h.initUnlock).toHaveBeenCalledTimes(1);

    emit({ ...chatMsg, mentions: ['kazw'] });
    expect(h.play).toHaveBeenCalledTimes(1);
    expect(h.play).toHaveBeenCalledWith('mention');
  });

  it('does not play the mention chime for body text outside an explicit mention list', () => {
    mountSidebar(sidebarEl);
    flush();
    emit({ ...chatMsg, body: 'literal @kazw', mentionsExplicit: true });
    expect(h.play).toHaveBeenLastCalledWith('message');
    emit({ ...chatMsg, body: 'hi', mentions: ['kazw'], mentionsExplicit: true });
    expect(h.play).toHaveBeenLastCalledWith('mention');
    expect(h.play).toHaveBeenCalledTimes(2);
  });

  it('keeps chiming after the chat unmounts while the sidebar stays', () => {
    mount(chatEl, { connected: true });
    mountSidebar(sidebarEl);
    flush();
    unmount(chatEl);
    flush();

    expect(soundListenerRefCount()).toBe(1);
    emit(chatMsg);
    expect(h.play).toHaveBeenCalledTimes(1);
  });

  it('tears down the client listener and gesture unlock when every root unmounts', () => {
    mount(chatEl, { connected: true });
    mountSidebar(sidebarEl);
    flush();
    unmount(chatEl);
    unmountSidebar(sidebarEl);
    flush();

    expect(soundListenerRefCount()).toBe(0);
    expect(h.listeners.get('message')?.size ?? 0).toBe(0);
    expect(h.unlockCleanup).toHaveBeenCalledTimes(1);
    emit(chatMsg);
    expect(h.play).not.toHaveBeenCalled();
  });

  it('stays silent until a username resolves, then falls back to the session identity', () => {
    setSessionUser('');
    flush();
    const release = acquireSoundListener();
    emit(chatMsg);
    expect(h.play).not.toHaveBeenCalled();

    setSessionUser('kazw');
    flush();
    emit(chatMsg);
    expect(h.play).toHaveBeenCalledTimes(1);

    // Self-sent messages never chime, whichever source supplied the username.
    setStoreUser('bob');
    flush();
    emit(chatMsg);
    expect(h.play).toHaveBeenCalledTimes(1);
    release();
  });

  it('release is idempotent and reset invalidates stale releases', () => {
    const a = acquireSoundListener();
    const b = acquireSoundListener();
    a();
    a();
    expect(soundListenerRefCount()).toBe(1);

    resetSoundListener();
    expect(soundListenerRefCount()).toBe(0);
    expect(h.unlockCleanup).toHaveBeenCalledTimes(1);

    const c = acquireSoundListener();
    b(); // stale: from before the reset
    expect(soundListenerRefCount()).toBe(1);
    c();
    expect(soundListenerRefCount()).toBe(0);
  });
});
