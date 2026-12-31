// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect } from 'vitest';
import { createRoot, createSignal, flush } from 'solid-js';
import { createMediaStore } from '../../src/stores/media';
import { createMockClient, flushPromises } from '../helpers';

const config = { enabled: true, maxUploadBytes: 100, maxAttachments: 3 };

describe('createMediaStore', () => {
  it('loads once, and again on reconnect', async () => {
    const client = createMockClient();
    client.mediaConfig.mockResolvedValue(config);
    const [allowed, setAllowed] = createSignal(false);
    const media = createRoot(() => createMediaStore(client, (p) => p === 'upload_media' && allowed()));
    expect(media.enabled()).toBe(false);
    await flushPromises();
    expect(media.enabled()).toBe(true);
    expect(media.maxUploadBytes()).toBe(100);
    expect(media.maxAttachments()).toBe(3);
    expect(media.canUpload()).toBe(false);
    setAllowed(true);
    flush();
    expect(media.canUpload()).toBe(true);
    expect(client.mediaConfig).toHaveBeenCalledTimes(1);

    client.mediaConfig.mockResolvedValue({ enabled: false });
    client._emit('reconnect');
    await flushPromises();
    expect(client.mediaConfig).toHaveBeenCalledTimes(2);
    expect(media.canUpload()).toBe(false);
  });

  it.each([
    [10, 10],
    [1, 1],
    [undefined, 10],
  ])('takes as many files per message as the server says (%s: %s)', async (maxAttachments, expected) => {
    const client = createMockClient();
    client.mediaConfig.mockResolvedValue({ ...config, maxAttachments });
    const media = createRoot(() => createMediaStore(client, () => true));
    await flushPromises();
    expect(media.maxAttachments()).toBe(expected);
  });

  it('turns uploads off when the settings cannot be loaded', async () => {
    const client = createMockClient();
    client.mediaConfig.mockRejectedValueOnce(new Error('HTTP 404'));
    const media = createRoot(() => createMediaStore(client, () => true));
    await flushPromises();
    expect(media.canUpload()).toBe(false);

    client.mediaConfig.mockResolvedValueOnce(config);
    client._emit('reconnect');
    await flushPromises();
    expect(media.canUpload()).toBe(true);
    client.mediaConfig.mockRejectedValueOnce(new Error('HTTP 502'));
    client._emit('reconnect');
    await flushPromises();
    expect(media.canUpload()).toBe(false);
  });

  it('ignores a slow reply from an earlier connection', async () => {
    const client = createMockClient();
    let resolveOld!: (c: unknown) => void;
    client.mediaConfig.mockReturnValueOnce(new Promise((r) => (resolveOld = r))).mockResolvedValueOnce(config);
    const media = createRoot(() => createMediaStore(client, () => true));
    client._emit('reconnect');
    await flushPromises();
    resolveOld({ enabled: false });
    await flushPromises();
    expect(media.enabled()).toBe(true);
  });
});
