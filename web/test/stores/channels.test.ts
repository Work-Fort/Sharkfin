import { describe, it, expect, vi } from 'vitest';
import { createRoot, flush } from 'solid-js';
import { createChannelStore } from '../../src/stores/channels';
import { buildChannelTree } from '../../src/lib/channel-tree';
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
    });
    store.setActiveChannel('random');
    flush();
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
    });
    store.setActiveChannel('agent-ops');
    flush();

    await flushPromises();
    client._emit('channel.renamed', {
      id: 1,
      uuid: 'uuid-1',
      oldName: 'agent-ops',
      newName: 'ops',
    });

    expect(store.channels()).toEqual([
      { uuid: 'uuid-1', name: 'ops', public: true, member: true, aliases: ['agent-ops'] },
      { uuid: 'uuid-2', name: 'general', public: true, member: true },
    ]);
    expect(store.activeChannel()).toBe('ops');
  });

  it('keeps sub-channels under their parent when the parent is renamed', async () => {
    const client = createMockClient();
    client.channels.mockResolvedValue([
      { uuid: 'uuid-1', name: 'show', public: true, member: true },
      { uuid: 'uuid-2', name: 'show-editor', displayName: 'editor', parentUuid: 'uuid-1', parentName: 'show', public: true, member: true },
      { uuid: 'uuid-3', name: 'loose', displayName: 'loose', parentUuid: 'uuid-1', parentName: 'show', public: true, member: true },
    ]);
    let store!: ReturnType<typeof createChannelStore>;
    createRoot(() => {
      store = createChannelStore(client);
    });
    await flushPromises();

    client._emit('channel.renamed', { id: 1, uuid: 'uuid-1', oldName: 'show', newName: 'studio' });
    client._emit('channel.renamed', { id: 2, uuid: 'uuid-2', oldName: 'show-editor', newName: 'studio-editor' });
    flush();
    const [node, ...rest] = buildChannelTree(store.channels());
    expect(rest).toEqual([]);
    expect(node.channel.name).toBe('studio');
    expect(node.children.map((c) => [c.name, c.displayName])).toEqual([
      ['studio-editor', 'editor'],
      ['loose', 'loose'],
    ]);
  });

  it('follows channel.updated: shows the new visibility and drops a channel the user can no longer see', async () => {
    const client = createMockClient();
    const ops = { uuid: 'uuid-1', name: 'ops', public: true, member: false };
    const general = { uuid: 'uuid-2', name: 'general', public: true, member: true };
    client.channels.mockResolvedValue([ops, general]);
    let store!: ReturnType<typeof createChannelStore>;
    createRoot(() => {
      store = createChannelStore(client);
    });
    store.setActiveChannel('ops');
    flush();
    await flushPromises();

    client.channels.mockResolvedValue([general]);
    client._emit('channel.updated', { id: 1, uuid: 'uuid-1', name: 'ops', public: false });
    flush();
    expect(store.channels()[0].public).toBe(false);
    await flushPromises();
    expect(store.channels()).toEqual([general]);
    expect(store.activeChannel()).toBe('general');

    client.channels.mockResolvedValue([ops, general]);
    client._emit('channel.updated', { id: 1, uuid: 'uuid-1', name: 'ops', public: true });
    await flushPromises();
    expect(store.channels()).toEqual([ops, general]);
  });

  it('records the old name as an alias on channel.renamed and drops a reused one', async () => {
    const client = createMockClient();
    client.channels.mockResolvedValue([
      { uuid: 'uuid-1', name: 'agent-ops', public: true, member: true, aliases: ['ops'] },
    ]);
    let store!: ReturnType<typeof createChannelStore>;
    createRoot(() => {
      store = createChannelStore(client);
    });
    await flushPromises();

    // a -> b -> a: the new name leaves the alias list, the old one joins it.
    client._emit('channel.renamed', { id: 1, uuid: 'uuid-1', oldName: 'agent-ops', newName: 'ops' });
    expect(store.channels()[0]).toEqual({
      uuid: 'uuid-1', name: 'ops', public: true, member: true, aliases: ['agent-ops'],
    });
    client._emit('channel.renamed', { id: 1, uuid: 'uuid-1', oldName: 'ops', newName: 'Infra-Ops' });
    expect(store.channels()[0].aliases).toEqual(['agent-ops', 'ops']);
    // A server-supplied list wins.
    client._emit('channel.renamed', { id: 1, uuid: 'uuid-1', oldName: 'Infra-Ops', newName: 'infra', aliases: ['x', 'infra-ops'] });
    expect(store.channels()[0].aliases).toEqual(['x', 'infra-ops']);
  });

  it('replaces aliases on channel.aliases', async () => {
    const client = createMockClient();
    client.channels.mockResolvedValue([
      { uuid: 'uuid-1', name: 'ops', public: true, member: true },
    ]);
    let store!: ReturnType<typeof createChannelStore>;
    createRoot(() => {
      store = createChannelStore(client);
    });
    await flushPromises();
    client._emit('channel.aliases', { id: 1, uuid: 'uuid-1', name: 'ops', aliases: ['agent-ops'] });
    expect(store.channels()[0].aliases).toEqual(['agent-ops']);
    client._emit('channel.aliases', { id: 1, uuid: 'uuid-1', name: 'ops', aliases: [] });
    expect(store.channels()[0].aliases).toEqual([]);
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
    });
    store.setActiveChannel('agent-sharkfin');
    flush();
    await flushPromises();

    // Channel renamed without a live channel.renamed event (e.g. admin CLI across pod restart).
    store.setChannels([
      { uuid: 'uuid-1', name: 'sharkfin', public: true, member: true },
      { uuid: 'uuid-2', name: 'general', public: true, member: true },
    ]);
    flush();
    expect(store.activeChannel()).toBe('sharkfin');

    // Active channel removed altogether -> falls back to joined channel instead of staying on ghost name.
    store.setChannels([
      { uuid: 'uuid-2', name: 'general', public: true, member: true },
    ]);
    flush();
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
    });
    store.setActiveChannel('ops-old');
    flush();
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
    flush();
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

describe('channel stars', () => {
  function setup() {
    const listeners = new Map<string, (ev: unknown) => void>();
    const client = createMockClient();
    client.channels.mockResolvedValue([{ uuid: 'u1', name: 'general', public: true, member: true }]);
    client.dmList.mockResolvedValue([{ channel: 'dm-abc', participants: ['alice'] }]);
    client.on = vi.fn((ev: string, fn: (ev: unknown) => void) => listeners.set(ev, fn)) as never;
    client.setChannelStarred = vi.fn().mockResolvedValue(undefined) as never;
    let store!: ReturnType<typeof createChannelStore>;
    createRoot(() => {
      store = createChannelStore(client);
    });
    return { client, store, push: (ev: unknown) => listeners.get('channel.starred')!(ev) };
  }

  it('applies a star before the server replies', async () => {
    const { client, store } = setup();
    await flushPromises();
    const done = store.setChannelStarred('general', true);
    flush();
    expect(store.channels()[0].starred).toBe(true);
    await done;
    await store.setChannelStarred('dm-abc', true);
    expect(store.dms()[0].starred).toBe(true);
    expect(client.setChannelStarred).toHaveBeenCalledWith('dm-abc', true);
  });

  it('rolls back a failed toggle', async () => {
    const { client, store } = setup();
    await flushPromises();
    vi.mocked(client.setChannelStarred).mockRejectedValue(new Error('nope'));
    await expect(store.setChannelStarred('general', true)).rejects.toThrow('nope');
    expect(store.channels()[0].starred).toBe(false);
  });

  it('syncs stars pushed from other sessions', async () => {
    const { store, push } = setup();
    await flushPromises();
    push({ channel: 'renamed-general', uuid: 'u1', type: 'channel', starred: true });
    flush();
    expect(store.channels()[0].starred).toBe(true);
    push({ channel: 'dm-abc', type: 'dm', starred: true });
    flush();
    expect(store.dms()[0].starred).toBe(true);
    push({ channel: 'general', uuid: 'u1', type: 'channel', starred: false });
    flush();
    expect(store.channels()[0].starred).toBe(false);
  });
});
