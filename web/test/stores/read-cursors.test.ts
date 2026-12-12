// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import { createRoot, createSignal } from 'solid-js';
import { createReadCursorStore } from '../../src/stores/read-cursors';
import { createMockClient, flushPromises } from '../helpers';

describe('createReadCursorStore', () => {
  it('fetches read cursors for active channel and applies read_cursor.updated pushes', async () => {
    const client = createMockClient();
    client.readCursors.mockResolvedValue({
      channel: 'sharkfin',
      latestMessageId: 10,
      cursors: [
        { username: 'kazw', type: 'user', lastReadMessageId: 8 },
      ],
    });

    let store!: ReturnType<typeof createReadCursorStore>;
    const [active] = createSignal('sharkfin');
    createRoot(() => {
      store = createReadCursorStore(client, active);
    });
    await flushPromises();

    expect(store.cursors()).toEqual([
      { username: 'kazw', type: 'user', lastReadMessageId: 8 },
    ]);

    // Forward cursor update advances in place.
    client._emit('read_cursor.updated', {
      channel: 'sharkfin',
      username: 'kazw',
      type: 'user',
      lastReadMessageId: 10,
      updatedAt: '2026-12-12T00:05:00Z',
    });
    expect(store.cursors()[0]?.lastReadMessageId).toBe(10);

    // Other channel events are ignored.
    client._emit('read_cursor.updated', {
      channel: 'other',
      username: 'bob',
      lastReadMessageId: 2,
    });
    expect(store.cursors()).toHaveLength(1);

    // New reader on active channel is appended.
    client._emit('read_cursor.updated', {
      channel: 'sharkfin',
      username: 'alice',
      type: 'user',
      lastReadMessageId: 9,
    });
    expect(store.cursors()).toHaveLength(2);
  });
});
