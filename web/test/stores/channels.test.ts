import { describe, it, expect, vi } from 'vitest';
import { createRoot } from 'solid-js';
import { createChannelStore } from '../../src/stores/channels';
import { createMockClient, flushPromises } from '../helpers';

describe('createChannelStore', () => {
  it('fetches channels on creation', async () => {
    const client = createMockClient();
    client.channels.mockResolvedValue([
      { name: 'general', public: true, member: true },
      { name: 'random', public: true, member: true },
    ]);

    let store!: ReturnType<typeof createChannelStore>;
    createRoot(() => {
      store = createChannelStore(client);
    });

    await flushPromises();
    expect(store.channels()).toEqual([
      { name: 'general', public: true, member: true },
      { name: 'random', public: true, member: true },
    ]);
  });

  it('defaults active channel to empty string', () => {
    const client = createMockClient();
    let store!: ReturnType<typeof createChannelStore>;
    createRoot(() => {
      store = createChannelStore(client);
    });
    expect(store.activeChannel()).toBe('');
  });

  it('updates active channel', () => {
    const client = createMockClient();
    let store!: ReturnType<typeof createChannelStore>;
    createRoot(() => {
      store = createChannelStore(client);
      store.setActiveChannel('random');
    });
    expect(store.activeChannel()).toBe('random');
  });

  it('fetches DMs on creation', async () => {
    const client = createMockClient();
    client.dmList.mockResolvedValue([
      { channel: 'dm-abc', participants: ['alice', 'bob'] },
    ]);

    let store!: ReturnType<typeof createChannelStore>;
    createRoot(() => {
      store = createChannelStore(client);
    });

    await flushPromises();
    expect(store.dms()).toEqual([
      { channel: 'dm-abc', participants: ['alice', 'bob'] },
    ]);
  });

  it('updates channel list and activeChannel on channel.renamed event', async () => {
    const client = createMockClient();
    client.channels.mockResolvedValue([
      { uuid: 'uuid-1', name: 'agent-ops', public: true, member: true },
      { uuid: 'uuid-2', name: 'general', public: true, member: true },
    ]);

    let store!: ReturnType<typeof createChannelStore>;
    createRoot(() => {
      store = createChannelStore(client);
      store.setActiveChannel('agent-ops');
    });

    await flushPromises();
    client._emit('channel.renamed', {
      id: 1,
      uuid: 'uuid-1',
      oldName: 'agent-ops',
      newName: 'ops',
    });

    expect(store.channels()).toEqual([
      { uuid: 'uuid-1', name: 'ops', public: true, member: true },
      { uuid: 'uuid-2', name: 'general', public: true, member: true },
    ]);
    expect(store.activeChannel()).toBe('ops');
  });

  it('resolves offline-renamed active channel by UUID on setChannels and falls back when removed', async () => {
    const client = createMockClient();
    client.channels.mockResolvedValue([
      { uuid: 'uuid-1', name: 'agent-sharkfin', public: true, member: true },
      { uuid: 'uuid-2', name: 'general', public: true, member: true },
    ]);

    let store!: ReturnType<typeof createChannelStore>;
    createRoot(() => {
      store = createChannelStore(client);
      store.setActiveChannel('agent-sharkfin');
    });
    await flushPromises();

    // Channel renamed without a live channel.renamed event (e.g. admin CLI across pod restart).
    store.setChannels([
      { uuid: 'uuid-1', name: 'sharkfin', public: true, member: true },
      { uuid: 'uuid-2', name: 'general', public: true, member: true },
    ]);
    expect(store.activeChannel()).toBe('sharkfin');

    // Active channel removed altogether -> falls back to joined channel instead of staying on ghost name.
    store.setChannels([
      { uuid: 'uuid-2', name: 'general', public: true, member: true },
    ]);
    expect(store.activeChannel()).toBe('general');
  });

  it('opens archived preview and handles channel.archived events cleanly', async () => {
    const client = createMockClient();
    client.channels.mockResolvedValue([
      { uuid: 'uuid-1', name: 'ops-old', public: true, member: true },
      { uuid: 'uuid-2', name: 'general', public: true, member: true },
    ]);

    let store!: ReturnType<typeof createChannelStore>;
    createRoot(() => {
      store = createChannelStore(client);
      store.setActiveChannel('ops-old');
    });
    await flushPromises();

    // Archiving removes channel from sidebar list and switches active channel away.
    client._emit('channel.archived', {
      id: 1,
      uuid: 'uuid-1',
      name: 'ops-old',
      archived: true,
    });
    expect(store.channels().map((c) => c.name)).toEqual(['general']);
    expect(store.activeChannel()).toBe('general');

    // Opening archived preview preserves activeChannel despite not being in active list.
    store.openArchivedChannel({ uuid: 'uuid-1', name: 'ops-old', public: true, member: false, archived: true });
    expect(store.activeChannel()).toBe('ops-old');
    expect(store.archivedPreview()?.archived).toBe(true);

    // Unarchiving clears preview and refreshes active channel list.
    client.channels.mockResolvedValue([
      { uuid: 'uuid-1', name: 'ops-old', public: true, member: true },
      { uuid: 'uuid-2', name: 'general', public: true, member: true },
    ]);
    client._emit('channel.archived', {
      id: 1,
      uuid: 'uuid-1',
      name: 'ops-old',
      archived: false,
    });
    await flushPromises();
    expect(store.archivedPreview()).toBeNull();
    expect(store.channels().map((c) => c.name)).toEqual(['ops-old', 'general']);
  });
});
