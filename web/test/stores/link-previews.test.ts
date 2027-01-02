// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import { createRoot, createSignal, flush } from 'solid-js';
import type { LinkPreview, Message } from '@workfort/sharkfin-client';
import { createFeedStore } from '../../src/stores/feed';
import { createMessageStore } from '../../src/stores/messages';
import { createMockClient, flushPromises } from '../helpers';

const PREVIEW: LinkPreview = { url: 'https://bikes.example/', title: 'The new city bike', cardType: 'text' };
const sent = (id: number, more: Partial<Message> = {}): Message => ({
  id, channel: 'general', from: 'alice', body: PREVIEW.url, sentAt: '2027-01-01T09:00:00Z', ...more,
});
const event = (messageId: number, more: object = {}) => ({
  channel: 'general', messageId, seq: messageId, linkPreviews: [], linkPreviewsPending: false, linkPreviewsRemoved: false, ...more,
});
const REMOVED = { linkPreviewsRemoved: true };

const STORES = {
  channel: (client: ReturnType<typeof createMockClient>, page: () => Promise<Message[]>) => {
    client.history.mockImplementation(page);
    return createMessageStore(client, createSignal('general')[0]);
  },
  'Latest feed': (client: ReturnType<typeof createMockClient>, page: () => Promise<Message[]>) => {
    (client as unknown as { feed: unknown }).feed = async () => ({ messages: await page(), hasMore: false });
    return createFeedStore(client, { active: () => true, isFeedChannel: () => true });
  },
};

describe.each(Object.entries(STORES))('link previews in the %s store', (_name, create) => {
  async function open(page: () => Promise<Message[]>) {
    const client = createMockClient();
    const store = createRoot(() => create(client, page));
    await flushPromises();
    const only = () => store.messages()[0]!;
    return { client, store, only };
  }

  it('keeps those of a live message, and takes them in when they come', async () => {
    const { client, only } = await open(async () => []);
    client._emit('message', { ...sent(1), channelType: 'public', linkPreviewsPending: true });
    expect(only().linkPreviewsPending).toBe(true);
    client._emit('message.link_previews', event(1, { linkPreviews: [PREVIEW] }));
    expect(only().linkPreviews).toEqual([PREVIEW]);
    expect(only().linkPreviewsPending).toBeUndefined();
  });

  it('never brings removed previews back', async () => {
    const { client, store, only } = await open(async () => [sent(1, { linkPreviews: [PREVIEW] })]);
    client._emit('message.link_previews', event(1, REMOVED));
    expect(only().linkPreviews).toBeUndefined();
    client._emit('message.link_previews', event(1, { linkPreviews: [PREVIEW] }));
    // A page that was read before the removal.
    await store.refresh();
    flush();
    expect(only().linkPreviews).toBeUndefined();
    expect(only().linkPreviewsRemoved).toBe(true);
  });

  it('takes no event for a message that history says has them removed', async () => {
    const { client, only } = await open(async () => [sent(1, REMOVED)]);
    client._emit('message.link_previews', event(1, { linkPreviews: [PREVIEW] }));
    expect(only().linkPreviews).toBeUndefined();
  });

  it('settles a message whose event came before the message itself', async () => {
    let answer!: (page: Message[]) => void;
    const { client, only } = await open(() => new Promise((r) => (answer = r)));
    client._emit('message.link_previews', event(1, { linkPreviews: [PREVIEW] }));
    answer([sent(1, { linkPreviewsPending: true })]);
    await flushPromises();
    expect(only().linkPreviews).toEqual([PREVIEW]);
    expect(only().linkPreviewsPending).toBeUndefined();
  });

  it('removes them through the server, and keeps them when that fails', async () => {
    const { client, store, only } = await open(async () => [sent(1, { linkPreviews: [PREVIEW] })]);
    client.removeLinkPreviews.mockRejectedValueOnce(new Error('offline'));
    await store.removeLinkPreviews(1);
    flush();
    expect(only().linkPreviews).toEqual([PREVIEW]);
    await store.removeLinkPreviews(1);
    flush();
    expect(client.removeLinkPreviews).toHaveBeenLastCalledWith(1);
    expect(only().linkPreviewsRemoved).toBe(true);
  });
});
