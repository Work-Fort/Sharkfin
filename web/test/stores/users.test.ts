import { describe, it, expect } from 'vitest';
import { createRoot } from 'solid-js';
import { createUserStore } from '../../src/stores/users';
import { createMockClient, flushPromises } from '../helpers';
import type { PresenceUpdate, User } from '@workfort/sharkfin-client';

describe('createUserStore', () => {
  it('fetches users on creation', async () => {
    const client = createMockClient();
    const userList: User[] = [
      { username: 'alice', online: true, type: 'user' },
      { username: 'bob', online: false, type: 'agent' },
    ];
    client.users.mockResolvedValue(userList);

    let store!: ReturnType<typeof createUserStore>;
    createRoot(() => {
      store = createUserStore(client);
    });

    await flushPromises();
    expect(store.users()).toEqual(userList);
  });

  it('updates user online status on presence event', async () => {
    const client = createMockClient();
    client.users.mockResolvedValue([
      { username: 'alice', online: true, type: 'user' },
      { username: 'bob', online: false, type: 'agent' },
    ]);

    let store!: ReturnType<typeof createUserStore>;
    createRoot(() => {
      store = createUserStore(client);
    });

    await flushPromises();

    const update: PresenceUpdate = { username: 'bob', status: 'online' };
    client._emit('presence', update);

    const bob = store.users().find((u) => u.username === 'bob');
    expect(bob?.online).toBe(true);
  });

  it('applies an identity type change without touching lastSeen', async () => {
    const client = createMockClient();
    client.users.mockResolvedValue([
      { username: 'bob', online: false, type: 'agent', lastSeen: '2026-03-15T09:00:00Z' },
    ]);
    let store!: ReturnType<typeof createUserStore>;
    createRoot(() => {
      store = createUserStore(client);
    });
    await flushPromises();

    client._emit('presence', { username: 'bob', status: 'offline', type: 'service' } as PresenceUpdate);
    expect(store.users()[0]).toMatchObject({ type: 'service', online: false, lastSeen: '2026-03-15T09:00:00Z' });
  });

  it('refreshes autocompleteHidden on handle and identity type changes, not on plain presence', async () => {
    const client = createMockClient();
    const bob = (extra: Partial<User> = {}): User[] => [{ username: 'bob', online: true, type: 'agent', ...extra }];
    client.users.mockResolvedValue(bob());
    let store!: ReturnType<typeof createUserStore>;
    let dispose!: () => void;
    createRoot((d) => {
      dispose = d;
      store = createUserStore(client);
    });
    await flushPromises();
    expect(store.users()[0]?.autocompleteHidden).toBeUndefined();

    client.users.mockResolvedValue(bob({ autocompleteHidden: true }));
    client._emit('presence', { username: 'bob', status: 'online', state: 'idle' } as PresenceUpdate);
    await flushPromises();
    expect(client.users).toHaveBeenCalledTimes(1);

    client._emit('handle.changed', { slug: 'x', holder: 'bob', changed: true });
    await flushPromises();
    expect(store.users()[0]?.autocompleteHidden).toBe(true);

    client.users.mockResolvedValue(bob());
    client._emit('handle.changed', { slug: 'x', previousHolder: 'bob', changed: true });
    await flushPromises();
    expect(store.users()[0]?.autocompleteHidden).toBeUndefined();

    client.users.mockResolvedValue(bob({ type: 'service', autocompleteHidden: true }));
    client._emit('presence', { username: 'bob', status: 'online', type: 'service' } as PresenceUpdate);
    await flushPromises();
    expect(store.users()[0]).toMatchObject({ type: 'service', autocompleteHidden: true });

    // A failed refresh keeps the current list.
    client.users.mockRejectedValue(new Error('offline'));
    client._emit('handle.changed', { slug: 'x', changed: true });
    await flushPromises();
    expect(store.users()).toHaveLength(1);

    dispose();
    expect(client.off).toHaveBeenCalledWith('handle.changed', expect.any(Function));
  });

  it('updates user state on presence event', async () => {
    const client = createMockClient();
    client.users.mockResolvedValue([
      { username: 'alice', online: true, type: 'user', state: 'active' },
    ]);

    let store!: ReturnType<typeof createUserStore>;
    createRoot(() => {
      store = createUserStore(client);
    });

    await flushPromises();

    client._emit('presence', { username: 'alice', status: 'online', state: 'idle' } as PresenceUpdate);

    const alice = store.users().find((u) => u.username === 'alice');
    expect(alice?.state).toBe('idle');
  });

  it('preserves workItem and lastSeen from user_list and live presence events', async () => {
    const client = createMockClient();
    client.users.mockResolvedValue([
      {
        username: 'agent',
        online: true,
        type: 'agent',
        state: 'working',
        workItem: 'wi_1',
        lastSeen: '2026-12-14T05:00:00Z',
      },
    ]);

    let store!: ReturnType<typeof createUserStore>;
    createRoot(() => {
      store = createUserStore(client);
    });
    await flushPromises();

    const agent = () => store.users().find((u) => u.username === 'agent');
    expect(agent()?.workItem).toBe('wi_1');
    expect(agent()?.lastSeen).toBe('2026-12-14T05:00:00Z');

    // A presence event without state (status only) keeps state and work item.
    client._emit('presence', { username: 'agent', status: 'online' } as PresenceUpdate);
    expect(agent()?.state).toBe('working');
    expect(agent()?.workItem).toBe('wi_1');
    expect(agent()?.lastSeen).not.toBe('2026-12-14T05:00:00Z');

    // New state with a new work item.
    client._emit('presence', { username: 'agent', status: 'online', state: 'working', workItem: 'wi_2' } as PresenceUpdate);
    expect(agent()?.workItem).toBe('wi_2');

    // State change without work_item clears it.
    client._emit('presence', { username: 'agent', status: 'online', state: 'idle' } as PresenceUpdate);
    expect(agent()?.state).toBe('idle');
    expect(agent()?.workItem).toBeUndefined();

    // Offline clears state and work item, except "waking".
    client._emit('presence', { username: 'agent', status: 'online', state: 'working', workItem: 'wi_3' } as PresenceUpdate);
    client._emit('presence', { username: 'agent', status: 'offline' } as PresenceUpdate);
    expect(agent()?.online).toBe(false);
    expect(agent()?.state).toBeUndefined();
    expect(agent()?.workItem).toBeUndefined();

    client._emit('presence', { username: 'agent', status: 'offline', state: 'waking', workItem: 'wi_4' } as PresenceUpdate);
    expect(agent()?.state).toBe('waking');
    expect(agent()?.workItem).toBe('wi_4');
  });

  it('updates and clears user metadata on user.updated', async () => {
    const client = createMockClient();
    client.users.mockResolvedValue([
      { username: 'alice', online: true, type: 'agent', state: 'working', metadata: { model: 'm1' } },
      { username: 'bob', online: true, type: 'user' },
    ]);
    let store!: ReturnType<typeof createUserStore>;
    let dispose!: () => void;
    createRoot((d) => {
      dispose = d;
      store = createUserStore(client);
    });
    await flushPromises();
    const alice = () => store.users().find((u) => u.username === 'alice');

    client._emit('user.updated', { username: 'alice', metadata: { model: 'm2', runtime: 'r' } });
    expect(alice()).toEqual({
      username: 'alice', online: true, type: 'agent', state: 'working', metadata: { model: 'm2', runtime: 'r' },
    });
    expect(store.users()[1]?.metadata).toBeUndefined();

    // Presence changes keep it.
    client._emit('presence', { username: 'alice', status: 'offline' } as PresenceUpdate);
    expect(alice()?.metadata).toEqual({ model: 'm2', runtime: 'r' });

    client._emit('user.updated', { username: 'alice', metadata: null });
    expect(alice()?.metadata).toBeUndefined();
    client._emit('user.updated', { username: 'alice', metadata: {} });
    expect(alice()?.metadata).toBeUndefined();

    dispose();
    expect(client.off).toHaveBeenCalledWith('user.updated', expect.any(Function));
  });

  it('sets and clears the avatar on user_profile.updated', async () => {
    const client = createMockClient();
    client.users.mockResolvedValue([{ username: 'flow', online: true, type: 'service', displayName: 'Workflows' }]);
    let store!: ReturnType<typeof createUserStore>;
    let dispose!: () => void;
    createRoot((d) => {
      dispose = d;
      store = createUserStore(client);
    });
    await flushPromises();

    client._emit('user_profile.updated', { username: 'flow', avatarRef: 'r1', avatarUrl: '/a/r1' });
    expect(store.users()[0]).toMatchObject({ displayName: 'Workflows', online: true, avatarRef: 'r1', avatarUrl: '/a/r1' });
    client._emit('user_profile.updated', { username: 'flow' });
    expect(store.users()[0]?.avatarUrl).toBeUndefined();
    expect(store.users()[0]?.displayName).toBe('Workflows');

    dispose();
    expect(client.off).toHaveBeenCalledWith('user_profile.updated', expect.any(Function));
  });

  describe('UserStoreRefreshesOnUnknownUserPresence', () => {
    const alice: User = { username: 'alice', online: true, type: 'user' };
    const agent = (username: string): User => ({ username, online: true, type: 'agent' });

    async function setup() {
      const client = createMockClient();
      client.users.mockResolvedValue([alice]);
      let store!: ReturnType<typeof createUserStore>;
      let dispose!: () => void;
      createRoot((d) => {
        dispose = d;
        store = createUserStore(client);
      });
      await flushPromises();
      expect(client.users).toHaveBeenCalledTimes(1);
      return { client, dispose, names: () => store.users().map((u) => u.username), refresh: () => store.refresh() };
    }

    /** Makes client.users() wait; each call to the result answers the oldest waiting request. */
    function holdRequests(client: ReturnType<typeof createMockClient>) {
      const waiting: ((list: User[]) => void)[] = [];
      client.users.mockImplementation(() => new Promise<User[]>((resolve) => waiting.push(resolve)));
      return async (list: User[]) => {
        waiting.shift()!(list);
        await flushPromises();
      };
    }

    it('does not ask again for known users or events without a name', async () => {
      const { client } = await setup();
      client._emit('presence', { username: 'alice', status: 'offline' });
      client._emit('presence', { username: 'alice', status: 'online', state: 'idle' });
      client._emit('user.updated', { username: 'alice', metadata: { model: 'm' } });
      client._emit('presence', { username: '', status: 'online' });
      client._emit('user.updated', { username: '', metadata: null });
      await flushPromises();
      expect(client.users).toHaveBeenCalledTimes(1);
    });

    it.each([
      ['presence', { username: 'newbie', status: 'online' }],
      ['user.updated', { username: 'newbie', metadata: { model: 'm' } }],
    ])('adds an unknown user on %s', async (event, payload) => {
      const { client, names } = await setup();
      client.users.mockResolvedValue([alice, agent('newbie')]);
      client._emit(event, payload);
      await flushPromises();
      expect(client.users).toHaveBeenCalledTimes(2);
      expect(names()).toEqual(['alice', 'newbie']);

      client._emit(event, payload);
      await flushPromises();
      expect(client.users).toHaveBeenCalledTimes(2);
    });

    it('sends one request at a time and one more for everything that came during it', async () => {
      const { client, names } = await setup();
      const answer = holdRequests(client);
      for (let i = 0; i < 10; i++) {
        client._emit('presence', { username: `agent-${i}`, status: 'online' });
        client._emit('user.updated', { username: `agent-${i}`, metadata: { model: 'm' } });
      }
      await flushPromises();
      expect(client.users).toHaveBeenCalledTimes(2);

      await answer([alice, agent('agent-0')]);
      expect(client.users).toHaveBeenCalledTimes(3);

      const all = Array.from({ length: 10 }, (_, i) => `agent-${i}`);
      await answer([alice, ...all.map(agent)]);
      expect(client.users).toHaveBeenCalledTimes(3);
      expect(names()).toEqual(['alice', ...all]);
    });

    it('still asks again when the request in flight fails', async () => {
      const { client, names, refresh } = await setup();
      client.users.mockRejectedValueOnce(new Error('offline')).mockResolvedValue([alice, agent('newbie')]);
      refresh();
      client._emit('presence', { username: 'newbie', status: 'online' });
      await flushPromises();
      await flushPromises();
      expect(client.users).toHaveBeenCalledTimes(3);
      expect(names()).toEqual(['alice', 'newbie']);
    });

    it('stops asking once disposed', async () => {
      const { client, dispose } = await setup();
      const answer = holdRequests(client);
      client._emit('presence', { username: 'a', status: 'online' });
      client._emit('presence', { username: 'b', status: 'online' });
      dispose();
      await answer([alice]);
      expect(client.users).toHaveBeenCalledTimes(2);
    });
  });

  it('follows a status that is set, changed and cleared', async () => {
    const client = createMockClient();
    client.users.mockResolvedValue([{ username: 'bob', online: true, type: 'user' }]);
    let store!: ReturnType<typeof createUserStore>;
    createRoot(() => {
      store = createUserStore(client);
    });
    await flushPromises();
    client._emit('user_profile.updated', { username: 'bob', avatarRef: 'av', avatarUrl: '/av', status: { text: 'Lunch', emoji: '🍜' } });
    expect(store.users()[0]).toMatchObject({ avatarUrl: '/av', status: { text: 'Lunch', emoji: '🍜' } });
    client._emit('user_profile.updated', { username: 'bob' });
    expect(store.users()[0]?.status).toBeUndefined();
    expect(store.users()[0]?.avatarUrl).toBeUndefined();
  });
});
