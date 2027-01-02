// SPDX-License-Identifier: Apache-2.0
import { describe, it, expect, vi, afterEach } from 'vitest';
import { createRoot, createSignal, flush } from 'solid-js';
import { SharkfinError } from '@workfort/sharkfin-client';
import { createMediaStore } from '../../src/stores/media';
import { createMockClient, flushPromises } from '../helpers';

const httpError = (status: number) => new SharkfinError(`HTTP ${status}`, status);
const config = { enabled: true, maxUploadBytes: 100, maxAttachments: 3 };

describe('createMediaStore', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('loads once, and again on refresh', async () => {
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
    await media.refresh();
    flush();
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

  it.each([404, 501])('turns uploads off, and asks no more, when the server has no settings (HTTP %s)', async (status) => {
    vi.useFakeTimers();
    const client = createMockClient();
    client.mediaConfig.mockResolvedValueOnce(config).mockRejectedValue(httpError(status));
    const media = createRoot(() => createMediaStore(client, () => true));
    await vi.advanceTimersByTimeAsync(0);
    flush();
    expect(media.canUpload()).toBe(true);

    await media.refresh();
    flush();
    expect(media.canUpload()).toBe(false);
    await vi.advanceTimersByTimeAsync(300_000);
    expect(client.mediaConfig).toHaveBeenCalledTimes(2);
  });

  it.each([
    ['HTTP 502', httpError(502)],
    ['HTTP 408', httpError(408)],
    ['HTTP 429', httpError(429)],
    ['a network error', new TypeError('Failed to fetch')],
  ])('keeps the loaded settings on %s', async (_name, err) => {
    const client = createMockClient();
    client.mediaConfig.mockResolvedValueOnce(config).mockRejectedValue(err);
    const media = createRoot(() => createMediaStore(client, () => true));
    await flushPromises();
    await media.refresh();
    flush();
    expect(client.mediaConfig).toHaveBeenCalledTimes(2);
    expect(media.canUpload()).toBe(true);
    expect(media.config()).toEqual(config);
  });

  it('recovers from a failed first load on refresh', async () => {
    const client = createMockClient();
    client.mediaConfig.mockRejectedValueOnce(new TypeError('Failed to fetch')).mockResolvedValue(config);
    const media = createRoot(() => createMediaStore(client, () => true));
    await flushPromises();
    expect(media.canUpload()).toBe(false);
    await media.refresh();
    flush();
    expect(media.canUpload()).toBe(true);
  });

  it('recovers from a failed first load by itself, then stops asking', async () => {
    vi.useFakeTimers();
    const client = createMockClient();
    client.mediaConfig.mockRejectedValueOnce(httpError(503)).mockRejectedValueOnce(httpError(503)).mockResolvedValue(config);
    const media = createRoot(() => createMediaStore(client, () => true));
    await vi.advanceTimersByTimeAsync(1_000);
    flush();
    expect(client.mediaConfig).toHaveBeenCalledTimes(2);
    expect(media.canUpload()).toBe(false);
    await vi.advanceTimersByTimeAsync(2_000);
    flush();
    expect(media.canUpload()).toBe(true);
    await vi.advanceTimersByTimeAsync(300_000);
    expect(client.mediaConfig).toHaveBeenCalledTimes(3);
  });

  it('gives up after a few tries until the next refresh', async () => {
    vi.useFakeTimers();
    const client = createMockClient();
    client.mediaConfig.mockRejectedValue(httpError(502));
    const media = createRoot(() => createMediaStore(client, () => true));
    await vi.advanceTimersByTimeAsync(300_000);
    expect(client.mediaConfig).toHaveBeenCalledTimes(7);
    await media.refresh();
    await vi.advanceTimersByTimeAsync(300_000);
    expect(client.mediaConfig).toHaveBeenCalledTimes(14);
  });

  it('stops trying once disposed', async () => {
    vi.useFakeTimers();
    const client = createMockClient();
    client.mediaConfig.mockRejectedValue(httpError(502));
    const dispose = createRoot((d) => {
      createMediaStore(client, () => true);
      return d;
    });
    await vi.advanceTimersByTimeAsync(0);
    dispose();
    flush();
    await vi.advanceTimersByTimeAsync(300_000);
    expect(client.mediaConfig).toHaveBeenCalledTimes(1);
  });

  it('ignores a slow reply to an earlier request', async () => {
    const client = createMockClient();
    let resolveOld!: (c: unknown) => void;
    client.mediaConfig.mockReturnValueOnce(new Promise((r) => (resolveOld = r))).mockResolvedValueOnce(config);
    const media = createRoot(() => createMediaStore(client, () => true));
    await media.refresh();
    resolveOld({ enabled: false });
    await flushPromises();
    expect(media.enabled()).toBe(true);
  });
});
