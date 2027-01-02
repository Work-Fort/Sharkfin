// SPDX-License-Identifier: Apache-2.0
// What Chat shows from its first frame until the first messages are there: never nothing.
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createSignal, flush } from 'solid-js';
import { render } from '@solidjs/web';

const s = vi.hoisted(() => ({ stores: {} as Record<string, () => unknown>, initApp: () => Promise.resolve() }));

vi.mock('../../src/client', () => ({
  getClient: () => ({ on: () => {}, off: () => {}, uiActivity: () => true, listHandles: () => Promise.resolve([]) }),
}));
vi.mock('../../src/lib/session-identity', async (original) => ({
  ...(await original<object>()),
  connectionProblem: () => Promise.resolve('signed-out'),
}));
vi.mock('../../src/stores', () => ({
  initApp: () => s.initApp(),
  getStores: () => s.stores.all!(),
  loading: () => s.stores.loading!(),
  connectionState: () => s.stores.connection!(),
  disconnected: () => false,
  currentUsername: () => '',
  setCurrentUsername: () => {},
  enterChatView: () => {},
  leaveChatView: () => {},
  viewActive: () => true,
}));

import { SharkfinChat } from '../../src/components/chat';

const GENERAL = { uuid: 'u1', name: 'general', public: true, member: true };
const RANDOM = { uuid: 'u2', name: 'random', public: true, member: true };
const HELLO = { id: 1, from: 'alice', body: 'hello', sentAt: '2026-03-15T09:00:00Z' };

function state() {
  const [loading, setLoading] = createSignal(true);
  const [connection, setConnection] = createSignal('connecting');
  const [channels, setChannels] = createSignal<(typeof GENERAL)[]>([]);
  const [loaded, setLoaded] = createSignal(false);
  const [active, setActive] = createSignal('');
  const [view, setView] = createSignal('channel');
  const [messages, setMessages] = createSignal<(typeof HELLO)[]>([]);
  const [loadingMessages, setLoadingMessages] = createSignal(true);
  const all = {
    channels: { channels, loaded, activeChannel: active, setActiveChannel: setActive, activeView: view, dms: () => [] },
    messages: { messages, loading: () => active() !== '' && loadingMessages(), loadAroundMessage: async () => true },
    uploads: {},
    users: { users: () => [] },
    permissions: { can: () => true },
    holds: { request: () => null, visible: () => false },
  };
  s.stores = { all: () => all, loading, connection };
  return { setLoading, setConnection, setChannels, setLoaded, setActive, setView, setMessages, setLoadingMessages };
}

let el: HTMLElement;
let dispose = () => {};
function mount(connected = true) {
  el = document.createElement('div');
  document.body.append(el);
  dispose = render(() => <SharkfinChat connected={connected} />, el);
  flush();
}
const page = () => el.querySelectorAll('.sf-shapes').length;
const list = () => el.querySelectorAll('.sf-messages__shapes').length;
const status = () => el.querySelector('.sf-loading-notice [role="status"]')?.textContent;
const reload = () => [...el.querySelectorAll('.sf-loading-notice void-button')].map((b) => b.textContent?.trim());

describe('Chat while it loads', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    s.initApp = () => Promise.resolve();
  });
  afterEach(() => {
    dispose();
    el.remove();
    vi.useRealTimers();
  });

  it('has shapes at every step until the first messages are there', () => {
    const st = state();
    mount();
    expect([page(), list()]).toEqual([1, 0]);
    expect(status()).toBe('Loading Chat');

    // Used to show nothing at all: loaded, but still connecting.
    st.setLoading(false);
    flush();
    expect([page(), list()]).toEqual([1, 0]);

    st.setConnection('connected');
    flush();
    expect([page(), list()]).toEqual([1, 0]);
    expect(el.textContent).not.toContain('No channels yet');

    st.setChannels([GENERAL]);
    st.setLoaded(true);
    flush();
    expect([page(), list()]).toEqual([0, 1]);
    expect(el.querySelector('.sf-main__channel-name')?.textContent).toBe('general');
    // Still the first load: these shapes come without the wait that later channels have.
    expect(el.querySelector('.sf-main')!.hasAttribute('data-started')).toBe(false);
    expect(status()).toBe('Loading Chat');

    st.setMessages([HELLO]);
    st.setLoadingMessages(false);
    flush();
    expect([page(), list()]).toEqual([0, 0]);
    expect(status()).toBeUndefined();
    expect(el.textContent).toContain('hello');
  });

  it('offers a reload after 5 seconds, counted over all steps', () => {
    const st = state();
    mount();
    vi.advanceTimersByTime(3000);
    st.setLoading(false);
    st.setConnection('connected');
    flush();
    vi.advanceTimersByTime(1900);
    flush();
    expect(reload()).toEqual([]);
    vi.advanceTimersByTime(200);
    flush();
    expect(reload()).toEqual(['Reload']);
    expect(status()).toBe('Loading ChatStill loading. This can take a moment on a slow connection.');
  });

  it('shows only the shapes of the messages when another channel loads later', () => {
    const st = state();
    mount();
    st.setLoading(false);
    st.setConnection('connected');
    st.setChannels([GENERAL, RANDOM]);
    st.setLoaded(true);
    st.setMessages([HELLO]);
    st.setLoadingMessages(false);
    flush();
    expect(el.querySelector('.sf-main')!.hasAttribute('data-started')).toBe(true);

    st.setActive('random');
    st.setMessages([]);
    st.setLoadingMessages(true);
    flush();
    expect(list()).toBe(1);
    expect(status()).toBeUndefined();
  });

  it('shows an empty channel, and a user without channels, without shapes', () => {
    const st = state();
    mount();
    st.setLoading(false);
    st.setConnection('connected');
    st.setLoaded(true);
    flush();
    expect(el.textContent).toContain('No channels yet');

    st.setChannels([GENERAL]);
    st.setLoadingMessages(false);
    flush();
    expect([page(), list()]).toEqual([0, 0]);
    expect(el.querySelector('.sf-loading-notice')).toBeNull();
  });

  it('gives way to the sign-in notice', async () => {
    state();
    s.initApp = () => Promise.reject(new Error('401'));
    mount(false); // or it tries again at once
    await vi.advanceTimersByTimeAsync(0);
    flush();
    expect(el.textContent).toContain('Sign in to use Chat');
    expect(page()).toBe(0);
    expect(el.querySelector('.sf-loading-notice')).toBeNull();
  });
});
