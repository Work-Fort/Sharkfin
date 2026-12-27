// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi } from 'vitest';
import { createRoot, flush } from 'solid-js';
import type { Attachment, FeedMessage } from '@workfort/sharkfin-client';
import { createMessageStore } from '../../src/stores/messages';
import { createFeedStore } from '../../src/stores/feed';
import { isLinkExpired } from '../../src/lib/attachments';
import { createMockClient, flushPromises } from '../helpers';

const FUTURE = '2099-01-01T00:00:00Z';
const PAST = '2020-01-01T00:00:00Z';
const att = (id: string, sig = '1', urlExpiresAt = FUTURE): Attachment => ({
  id, filename: `${id}.png`, contentType: 'image/png', sizeBytes: 1, inline: true, url: `/media/${id}?sig=${sig}`, urlExpiresAt,
});
const msg = (id: number, attachments?: Attachment[]): FeedMessage => ({
  id, channel: 'general', from: 'alice', body: '', sentAt: '2026-12-14T00:00:00Z', ...(attachments ? { attachments } : {}),
});

async function messageStore(history: FeedMessage[]) {
  const client = createMockClient();
  client.history.mockResolvedValue(history);
  const store = createRoot(() => createMessageStore(client, () => 'general'));
  await flushPromises();
  return { client, store };
}

describe('attachments in the message store', () => {
  it('keeps them from history and message.new', async () => {
    const { client, store } = await messageStore([msg(1, [att('a')])]);
    client._emit('message', { ...msg(2, [att('b')]), channelType: 'channel' });
    client._emit('message', { ...msg(3), channelType: 'channel' });
    // The second message of a burst shows in the next frame.
    await vi.waitFor(() =>
      expect(store.messages().map((m) => m.attachments?.map((a) => a.id))).toEqual([['a'], ['b'], undefined]),
    );
  });

  it('shows the sender their own message when no broadcast arrives', async () => {
    const { client, store } = await messageStore([]);
    client.sendMessage.mockResolvedValueOnce(5);
    client.history.mockResolvedValue([msg(5, [att('a')])]);
    await store.sendMessage('', { attachmentIds: ['a'] });
    await vi.waitFor(() => expect(store.messages()[0]?.attachments?.[0]?.id).toBe('a'));
    await expect(store.sendMessage('')).rejects.toThrow();
  });

  it('keeps message objects on refresh while their links work, and replaces expired ones', async () => {
    const { client, store } = await messageStore([msg(1, [att('a')]), msg(2, [att('b', '1', PAST)])]);
    const [first, second] = store.messages();
    client.history.mockResolvedValue([msg(1, [att('a', '2')]), msg(2, [att('b', '2')])]);
    await store.refresh();
    expect(store.messages()[0]).toBe(first);
    expect(store.messages()[1]).not.toBe(second);
    expect(store.messages()[1]!.attachments![0]!.url).toBe('/media/b?sig=2');
  });

  it('applies fresh links without touching other messages, in both stores', async () => {
    const list = () => [msg(1, [att('a'), att('b')]), msg(2, [att('c')]), msg(3)];
    const { client, store } = await messageStore(list());
    const feedClient = Object.assign(client, { feed: vi.fn().mockResolvedValue({ messages: list(), hasMore: false }) });
    const feed = createRoot(() => createFeedStore(feedClient, { active: () => false, isFeedChannel: () => true }));
    await feed.loadInitial();
    for (const s of [store, feed]) {
      const before = s.messages();
      s.applyAttachmentUrls({ b: { url: '/new', urlExpiresAt: FUTURE }, other: { url: '/x', urlExpiresAt: FUTURE } });
      flush();
      const after = s.messages();
      expect(after[0]!.attachments!.map((a) => a.url)).toEqual(['/media/a?sig=1', '/new']);
      expect(after[0]!.attachments![1]!.filename).toBe('b.png');
      expect(after[1]).toBe(before[1]);
      expect(after[2]).toBe(before[2]);
      s.applyAttachmentUrls({ other: { url: '/y', urlExpiresAt: FUTURE } });
      flush();
      expect(s.messages()).toBe(after);
    }
  });

  it('treats missing and nearly expired links as expired', () => {
    const now = Date.parse('2026-01-01T00:00:00Z');
    expect(isLinkExpired({}, now)).toBe(true);
    expect(isLinkExpired({ url: '/a' }, now)).toBe(false);
    expect(isLinkExpired({ url: '/a', urlExpiresAt: '2026-01-01T00:00:10Z' }, now)).toBe(true);
    expect(isLinkExpired({ url: '/a', urlExpiresAt: '2026-01-01T00:10:00Z' }, now)).toBe(false);
  });
});
