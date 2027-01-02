// SPDX-License-Identifier: Apache-2.0
// When the channel list and a channel's first messages count as loaded.
import { describe, it, expect } from 'vitest';
import { createRoot, createSignal, flush } from 'solid-js';
import type { Message } from '@workfort/sharkfin-client';
import { createChannelStore } from '../../src/stores/channels';
import { createMessageStore } from '../../src/stores/messages';
import { createMockClient, flushPromises } from '../helpers';

const message = (id: number): Message => ({ id, from: 'alice', body: `m${id}`, sentAt: '2026-03-15T09:00:00Z' });

/** A message store whose history answers are given by hand, in the order they were asked for. */
function setup(first: string) {
  const client = createMockClient();
  const asked: { channel: string; resolve: (m: Message[]) => void; reject: (e: Error) => void }[] = [];
  client.history.mockImplementation(
    (channel: string) => new Promise<Message[]>((resolve, reject) => asked.push({ channel, resolve, reject })),
  );
  const [active, setActive] = createSignal(first);
  const store = createRoot(() => createMessageStore(client, active));
  flush();
  return { store, asked, setActive: (ch: string) => { setActive(ch); flush(); } };
}

describe('messages.loading', () => {
  it('lasts until the first messages came, also when there are none', async () => {
    const { store, asked } = setup('general');
    expect(store.loading()).toBe(true);
    asked[0]!.resolve([]);
    await flushPromises();
    expect(store.loading()).toBe(false);
  });

  it('ends when they could not be fetched', async () => {
    const { store, asked } = setup('general');
    asked[0]!.reject(new Error('offline'));
    await flushPromises();
    expect(store.loading()).toBe(false);
  });

  it('starts again with each channel, and an answer for the one before does not end it', async () => {
    const { store, asked, setActive } = setup('general');
    asked[0]!.resolve([message(1)]);
    await flushPromises();
    setActive('random');
    setActive('general');
    expect(store.loading()).toBe(true);
    asked[1]!.resolve([message(2)]);
    await flushPromises();
    expect(store.loading()).toBe(true);
    asked[2]!.resolve([message(1)]);
    await flushPromises();
    expect(store.loading()).toBe(false);
  });

  it('lasts as long as a jump that took over from the first page', async () => {
    const { store, asked } = setup('general');
    const jump = store.loadAroundMessage({ messageId: 5 });
    asked[0]!.resolve([message(9)]);
    await flushPromises();
    expect(store.loading()).toBe(true);
    asked[1]!.resolve([message(5)]);
    asked[2]!.resolve([]);
    await jump;
    flush();
    expect(store.loading()).toBe(false);
  });

  it('is off without a channel', () => {
    expect(setup('').store.loading()).toBe(false);
  });
});

describe('channels.loaded', () => {
  it.each([
    ['came', () => Promise.resolve([])],
    ['could not be fetched', () => Promise.reject(new Error('offline'))],
  ])('is set once the list %s', async (_name, answer) => {
    const client = createMockClient();
    client.channels.mockImplementation(answer);
    const store = createRoot(() => createChannelStore(client));
    expect(store.loaded()).toBe(false);
    await flushPromises();
    expect(store.loaded()).toBe(true);
  });
});
