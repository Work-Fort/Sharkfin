// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { createRoot } from 'solid-js';
import type { AttachmentUrl } from '@workfort/sharkfin-client';
import { createAttachmentLinks } from '../../src/stores/attachment-links';
import { createMockClient } from '../helpers';

const link = (id: string): AttachmentUrl => ({ url: `/media/${id}?sig=new`, urlExpiresAt: '2030-01-01T00:00:00Z' });

function setup() {
  const client = createMockClient();
  client.attachmentUrls.mockImplementation(async (ids: string[]) =>
    Object.fromEntries(ids.filter((id) => !id.startsWith('gone')).map((id) => [id, link(id)])),
  );
  const onUrls = vi.fn();
  const { links, dispose } = createRoot((dispose) => ({ links: createAttachmentLinks(client, onUrls), dispose }));
  return { client, onUrls, links, dispose };
}

describe('createAttachmentLinks', () => {
  beforeEach(() => void vi.useFakeTimers());
  afterEach(() => void vi.useRealTimers());

  it('batches close requests and shares one per ID', async () => {
    const { client, onUrls, links } = setup();
    const results = Promise.all([links.refresh('a'), links.refresh('b'), links.refresh('a')]);
    await vi.advanceTimersByTimeAsync(50);
    expect(await results).toEqual([link('a'), link('b'), link('a')]);
    expect(client.attachmentUrls).toHaveBeenCalledExactlyOnceWith(['a', 'b'], 'inline');
    expect(onUrls).toHaveBeenCalledExactlyOnceWith({ a: link('a'), b: link('b') });
  });

  it('shares a request that is already on its way', async () => {
    const { client, links } = setup();
    let reply!: (v: unknown) => void;
    client.attachmentUrls.mockReturnValueOnce(new Promise((r) => (reply = r)));
    const first = links.refresh('a');
    await vi.advanceTimersByTimeAsync(50);
    const second = links.refresh('a');
    await vi.advanceTimersByTimeAsync(50);
    reply({ a: link('a') });
    expect(await first).toEqual(await second);
    expect(client.attachmentUrls).toHaveBeenCalledTimes(1);
  });

  it('asks for at most 100 IDs per call', async () => {
    const { client, links } = setup();
    for (let i = 0; i < 250; i++) void links.refresh(`a${i}`);
    await vi.advanceTimersByTimeAsync(50);
    expect(client.attachmentUrls.mock.calls.map(([ids]) => ids.length)).toEqual([100, 100, 50]);
  });

  it('asks for links through the daemon apart, and leaves stores alone for them', async () => {
    const { client, onUrls, links } = setup();
    void links.refresh('a', 'attachment');
    const viewed = links.refresh('a', 'attachment', { proxy: true });
    await vi.advanceTimersByTimeAsync(50);
    expect(client.attachmentUrls.mock.calls).toEqual([
      [['a'], 'attachment'],
      [['a'], 'attachment', { proxy: true }],
    ]);
    expect(await viewed).toEqual(link('a'));
    expect(onUrls).not.toHaveBeenCalled();
    // A second ask so soon gets the same link.
    expect(await links.refresh('a', 'attachment', { proxy: true })).toEqual(link('a'));
    expect(client.attachmentUrls).toHaveBeenCalledTimes(2);
  });

  it('keeps dispositions apart and leaves stores alone for downloads', async () => {
    const { client, onUrls, links } = setup();
    void links.refresh('a', 'inline');
    const download = links.refresh('b', 'attachment');
    await vi.advanceTimersByTimeAsync(50);
    expect(client.attachmentUrls.mock.calls).toEqual([[['a'], 'inline'], [['b'], 'attachment']]);
    expect(await download).toEqual(link('b'));
    expect(onUrls).toHaveBeenCalledExactlyOnceWith({ a: link('a') });
  });

  it('does not ask again for an omitted ID until a reconnect', async () => {
    const { client, links } = setup();
    for (let i = 0; i < 3; i++) {
      const p = links.refresh('gone');
      await vi.advanceTimersByTimeAsync(50);
      expect(await p).toBeNull();
    }
    expect(client.attachmentUrls).toHaveBeenCalledTimes(1);
    client._emit('reconnect');
    void links.refresh('gone');
    await vi.advanceTimersByTimeAsync(50);
    expect(client.attachmentUrls).toHaveBeenCalledTimes(2);
  });

  it('hands a brand-new link out again rather than refetching it', async () => {
    const { client, links } = setup();
    void links.refresh('a');
    await vi.advanceTimersByTimeAsync(50);
    expect(await links.refresh('a')).toEqual(link('a'));
    expect(client.attachmentUrls).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(10_000);
    void links.refresh('a');
    await vi.advanceTimersByTimeAsync(50);
    expect(client.attachmentUrls).toHaveBeenCalledTimes(2);
  });

  it('never hands out again a new link that has already expired', async () => {
    const { client, links } = setup();
    const dying = { url: '/media/a?sig=short', urlExpiresAt: new Date(Date.now() + 31_000).toISOString() };
    client.attachmentUrls.mockResolvedValueOnce({ a: dying });
    const first = links.refresh('a', 'attachment');
    await vi.advanceTimersByTimeAsync(50);
    expect(await first).toEqual(dying);
    await vi.advanceTimersByTimeAsync(2_000);
    const second = links.refresh('a', 'attachment');
    await vi.advanceTimersByTimeAsync(50);
    expect(await second).toEqual(link('a'));
    expect(client.attachmentUrls).toHaveBeenCalledTimes(2);
  });

  it('resolves to null on failure and may be asked again', async () => {
    const { client, links, dispose } = setup();
    client.attachmentUrls.mockRejectedValueOnce(new Error('client: disconnected'));
    const failed = links.refresh('a');
    await vi.advanceTimersByTimeAsync(50);
    expect(await failed).toBeNull();
    const again = links.refresh('a');
    await vi.advanceTimersByTimeAsync(50);
    expect(await again).toEqual(link('a'));

    const pending = links.refresh('z');
    dispose();
    expect(await pending).toBeNull();
  });
});
