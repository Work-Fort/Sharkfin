import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { flush } from 'solid-js';
import { createMockClient, flushPromises } from '../helpers';

// We need to mock the client module so initApp uses our mock.
let mockClient: ReturnType<typeof createMockClient>;

vi.mock('../../src/client', () => ({
  getClient: () => mockClient,
}));

// Import after mock setup.
import { initApp, getStores, connectionState, loading, resetStores, enterChatView, leaveChatView } from '../../src/stores';

describe('connection lifecycle', () => {
  beforeEach(() => {
    resetStores();
    mockClient = createMockClient();
    mockClient.channels.mockResolvedValue([{ name: 'general', public: true, member: true }]);
    mockClient.users.mockResolvedValue([{ username: 'alice', online: true }]);
    mockClient.unreadCounts.mockResolvedValue([]);
  });

  afterEach(() => {
    resetStores();
  });

  it('starts in connecting/loading state', () => {
    expect(connectionState()).toBe('connecting');
    expect(loading()).toBe(true);
  });

  it('calls client.connect() during initApp', async () => {
    await initApp();
    expect(mockClient.connect).toHaveBeenCalledOnce();
  });

  it('sets connected and loading=false after initApp', async () => {
    await initApp();
    expect(connectionState()).toBe('connected');
    expect(loading()).toBe(false);
  });

  it('creates stores accessible via getStores()', async () => {
    await initApp();
    const stores = getStores();
    expect(stores.channels).toBeDefined();
    expect(stores.messages).toBeDefined();
    expect(stores.users).toBeDefined();
    expect(stores.unread).toBeDefined();
    expect(stores.permissions).toBeDefined();
  });

  it('throws if getStores() called before initApp()', () => {
    expect(() => getStores()).toThrow('initApp() must be called before getStores()');
  });

  it('sets disconnected state on disconnect event', async () => {
    await initApp();
    mockClient._emit('disconnect');
    expect(connectionState()).toBe('disconnected');
  });

  it('sets connected state on reconnect event', async () => {
    await initApp();
    mockClient._emit('disconnect');
    expect(connectionState()).toBe('disconnected');
    mockClient._emit('reconnect');
    expect(connectionState()).toBe('connected');
  });

  it('refetches data on reconnect', async () => {
    await initApp();
    // Reset call counts after initial store creation fetches.
    mockClient.channels.mockClear();
    mockClient.users.mockClear();
    mockClient.unreadCounts.mockClear();

    mockClient._emit('reconnect');
    await flushPromises();

    expect(mockClient.channels).toHaveBeenCalledOnce();
    expect(mockClient.users).toHaveBeenCalledOnce();
    expect(mockClient.unreadCounts).toHaveBeenCalledOnce();
  });

  it('refetches capabilities on reconnect', async () => {
    await initApp();
    // Reset call count after initial store creation fetch.
    mockClient.capabilities.mockClear();

    mockClient._emit('reconnect');
    await flushPromises();

    expect(mockClient.capabilities).toHaveBeenCalledOnce();
  });

  it('asks for the media settings once on reconnect, and keeps uploads on when that fails', async () => {
    mockClient.mediaConfig.mockResolvedValue({ enabled: true });
    mockClient.capabilities.mockResolvedValue(['upload_media']);
    await initApp();
    await flushPromises();
    expect(getStores().media.canUpload()).toBe(true);

    mockClient.mediaConfig.mockClear();
    mockClient.mediaConfig.mockRejectedValue(new TypeError('Failed to fetch'));
    mockClient._emit('disconnect');
    mockClient._emit('reconnect');
    await flushPromises();
    expect(mockClient.mediaConfig).toHaveBeenCalledOnce();
    expect(getStores().media.canUpload()).toBe(true);
  });

  it.each([
    ['visibilitychange', () => document],
    ['focus', () => window],
    ['online', () => window],
  ] as const)('loads the media settings again on %s', async (event, target) => {
    mockClient.mediaConfig.mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValue({ enabled: true });
    await initApp();
    await flushPromises();
    expect(getStores().media.enabled()).toBe(false);

    target().dispatchEvent(new Event(event));
    await flushPromises();
    expect(mockClient.mediaConfig).toHaveBeenCalledTimes(2);
    expect(getStores().media.enabled()).toBe(true);
  });

  it.each([
    ['reconnect', () => mockClient._emit('reconnect')],
    ['visibilitychange', () => document.dispatchEvent(new Event('visibilitychange'))],
    ['focus', () => window.dispatchEvent(new Event('focus'))],
    ['online', () => window.dispatchEvent(new Event('online'))],
  ])('reads the saved order of the decisions at the start and again on %s', async (_, resume) => {
    await initApp();
    await flushPromises();
    expect(mockClient.myPreferences).toHaveBeenCalledOnce();
    expect(getStores().decisions.newestFirst()).toBe(true);

    mockClient.myPreferences.mockResolvedValue({ decisionsNewestFirst: false });
    resume();
    await flushPromises();
    expect(mockClient.myPreferences).toHaveBeenCalledTimes(2);
    expect(getStores().decisions.newestFirst()).toBe(false);
  });

  it('refetches active channel history and DMs on reconnect', async () => {
    mockClient.history.mockResolvedValue([
      { id: 1, from: 'alice', body: 'before sleep', sentAt: '2026-03-15T09:00:00Z' },
    ]);
    await initApp();
    const stores = getStores();
    stores.channels.setActiveChannel('general');
    await flushPromises();
    expect(stores.messages.messages().map((m) => m.id)).toEqual([1]);

    mockClient.history.mockClear();
    mockClient.dmList.mockClear();
    mockClient.markRead.mockClear();
    mockClient.history.mockResolvedValue([
      { id: 1, from: 'alice', body: 'before sleep', sentAt: '2026-03-15T09:00:00Z' },
      { id: 2, from: 'bob', body: 'sent while asleep', sentAt: '2026-03-15T09:01:00Z' },
    ]);
    mockClient.dmList.mockResolvedValue([
      { channel: 'dm-alice-bob', participants: ['alice', 'bob'] },
    ]);

    // No Chat view mounted: reconnect refreshes but must not mark read.
    mockClient._emit('reconnect');
    await flushPromises();
    expect(mockClient.markRead).not.toHaveBeenCalled();

    mockClient.history.mockClear();
    mockClient.dmList.mockClear();
    enterChatView();
    try {
      await flushPromises();
      mockClient.markRead.mockClear();
      mockClient._emit('reconnect');
      await flushPromises();

      expect(mockClient.history).toHaveBeenCalledWith('general', { limit: 50 });
      expect(mockClient.dmList).toHaveBeenCalledOnce();
      expect(mockClient.markRead).toHaveBeenCalledWith('general');
      expect(stores.messages.messages().map((m) => m.id)).toEqual([1, 2]);
      expect(stores.channels.dms()).toHaveLength(1);
    } finally {
      leaveChatView();
    }
  });

  it('refreshes active channel messages on visibilitychange when connected, not when disconnected', async () => {
    vi.useFakeTimers();
    try {
      vi.setSystemTime(new Date('2026-03-15T09:00:00Z'));
      mockClient.history.mockResolvedValue([]);
      await initApp();
      const stores = getStores();
      stores.channels.setActiveChannel('general');
      await vi.advanceTimersByTimeAsync(10);

      mockClient.history.mockClear();
      mockClient.dmList.mockClear();
      mockClient.history.mockResolvedValue([
        { id: 5, from: 'bob', body: 'missed on wake', sentAt: '2026-03-15T09:02:00Z' },
      ]);

      // Advance past coalesce window and wake page from hidden -> visible while connected.
      vi.setSystemTime(new Date('2026-03-15T09:05:00Z'));
      Object.defineProperty(document, 'hidden', { configurable: true, get: () => false });
      document.dispatchEvent(new Event('visibilitychange'));
      await vi.advanceTimersByTimeAsync(10);

      expect(mockClient.history).toHaveBeenCalledWith('general', { limit: 50 });
      expect(mockClient.dmList).toHaveBeenCalledOnce();
      expect(stores.messages.messages().map((m) => m.id)).toEqual([5]);

      // If disconnected, visibilitychange should wait for reconnect instead of querying closed socket.
      mockClient.history.mockClear();
      mockClient._emit('disconnect');
      vi.setSystemTime(new Date('2026-03-15T09:06:00Z'));
      document.dispatchEvent(new Event('visibilitychange'));
      await vi.advanceTimersByTimeAsync(10);
      expect(mockClient.history).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
  });

  describe('coming back to the page', () => {
    const page = (from: number, to: number) =>
      Array.from({ length: to - from + 1 }, (_, i) => ({ id: from + i, from: 'bob', body: 'x', sentAt: '2026-03-15T09:00:00Z' }));
    let hidden = false;
    const setHidden = (value: boolean) => {
      hidden = value;
      document.dispatchEvent(new Event('visibilitychange'));
    };

    /** The active channel with 1..100 loaded, whose latest page is now 61..110. */
    async function openScrolledUp() {
      hidden = false;
      Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });
      mockClient.history.mockResolvedValue(page(51, 100));
      await initApp();
      const { channels, messages } = getStores();
      channels.setActiveChannel('general');
      await flushPromises();
      mockClient.history.mockResolvedValue(page(1, 50));
      await messages.loadOlder();
      flush();
      expect(messages.messages()).toHaveLength(100);
      mockClient.history.mockClear();
      mockClient.history.mockResolvedValue(page(61, 110));
      return messages;
    }
    afterEach(() => {
      delete (document as { hidden?: boolean }).hidden;
    });

    it('resets to the latest page when the page becomes visible, even right after another refresh', async () => {
      const messages = await openScrolledUp();
      window.dispatchEvent(new Event('focus'));
      await flushPromises();
      expect(messages.latestSnapSeq()).toBe(0);
      setHidden(true);
      setHidden(false);
      await flushPromises();
      expect(messages.messages().map((m) => m.id)).toEqual(page(61, 110).map((m) => m.id));
      expect(messages.latestSnapSeq()).toBe(1);
    });

    it('resets to the latest page on reconnect', async () => {
      const messages = await openScrolledUp();
      mockClient._emit('disconnect');
      mockClient._emit('reconnect');
      await flushPromises();
      expect(messages.messages()).toHaveLength(50);
      expect(messages.latestSnapSeq()).toBe(1);
    });

    it('keeps the older messages and the place on a plain window focus', async () => {
      const messages = await openScrolledUp();
      window.dispatchEvent(new Event('focus'));
      await flushPromises();
      expect(mockClient.history).toHaveBeenCalledOnce();
      expect(messages.messages()).toHaveLength(110);
      expect(messages.latestSnapSeq()).toBe(0);
    });
  });

  it('resetStores clears state back to initial', async () => {
    await initApp();
    expect(loading()).toBe(false);
    expect(connectionState()).toBe('connected');

    resetStores();
    flush();
    expect(loading()).toBe(true);
    expect(connectionState()).toBe('connecting');
    expect(() => getStores()).toThrow();
  });
});
