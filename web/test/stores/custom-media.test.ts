// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createRoot, createSignal, flush } from 'solid-js';
import type { CustomMediaAsset } from '@workfort/sharkfin-client';
import { createMockClient } from '../helpers';
import { createCustomMediaStore, type CustomMediaCatalog } from '../../src/stores/custom-media';

const asset = (n: number, over: Partial<CustomMediaAsset> = {}): CustomMediaAsset => ({
  id: `cm_${n}`, kind: 'emoji', scope: 'fort', name: `emoji-${n}`, altText: `Number ${n}`, mediaUrl: `/m/${n}`, animated: false,
  width: 64, height: 64, bytes: 1, retired: false, createdAt: '2026-01-01T00:00:00Z', ...over,
});

describe('custom media catalog', () => {
  let client: ReturnType<typeof createMockClient> & { listCustomMedia: ReturnType<typeof vi.fn> };
  let catalog: CustomMediaCatalog;
  let dispose: () => void;
  const settle = async () => {
    await vi.advanceTimersByTimeAsync(200);
    flush();
  };
  const ids = () => catalog.assets().map((a) => a.id);

  beforeEach(async () => {
    vi.useFakeTimers();
    client = createMockClient() as typeof client;
    client.listCustomMedia = vi.fn(async ({ cursor, q }: { cursor?: string; q?: string }) =>
      q ? { assets: [asset(9)] } : cursor ? { assets: [asset(2), asset(1)] } : { assets: [asset(4), asset(3)], nextCursor: '3' },
    );
    createRoot((d) => {
      dispose = d;
      catalog = createCustomMediaStore(client, () => true).createCatalog({ kind: () => 'emoji' });
    });
    await settle();
  });
  afterEach(() => {
    dispose();
    vi.useRealTimers();
  });

  it('loads a page at a time, and one search for a burst of typing', async () => {
    expect(ids()).toEqual(['cm_4', 'cm_3']);
    void catalog.loadMore();
    void catalog.loadMore();
    await settle();
    expect(ids()).toEqual(['cm_4', 'cm_3', 'cm_2', 'cm_1']);
    expect(client.listCustomMedia).toHaveBeenCalledTimes(2);
    expect(catalog.hasMore()).toBe(false);

    for (const text of ['n', 'ni', 'nine']) catalog.search(text);
    await settle();
    expect(client.listCustomMedia).toHaveBeenCalledTimes(3);
    expect(client.listCustomMedia).toHaveBeenLastCalledWith({ kind: 'emoji', q: 'nine', limit: 60 });
    expect(ids()).toEqual(['cm_9']);
    // What an earlier search showed can still be picked.
    expect(catalog.find('cm_4')?.name).toBe('emoji-4');
  });

  it('follows uploads, renames and retirements', () => {
    client._emit('custom_media.updated', { action: 'created', asset: asset(5) });
    client._emit('custom_media.updated', { action: 'created', asset: asset(6, { kind: 'sticker' }) });
    client._emit('custom_media.updated', { action: 'updated', asset: asset(3, { name: 'renamed' }) });
    expect(catalog.assets().map((a) => a.name)).toEqual(['emoji-5', 'emoji-4', 'renamed']);
    client._emit('custom_media.updated', { action: 'retired', asset: asset(4, { retired: true, mediaUrl: undefined }) });
    expect(ids()).toEqual(['cm_5', 'cm_3']);
  });

  it('keeps out one that was retired while its page was on the way', async () => {
    let answer!: (page: unknown) => void;
    client.listCustomMedia.mockReturnValueOnce(new Promise((r) => (answer = r)));
    void catalog.reload();
    flush();
    client._emit('custom_media.updated', { action: 'retired', asset: asset(4, { retired: true }) });
    answer({ assets: [asset(4), asset(3)] });
    await settle();
    expect(ids()).toEqual(['cm_3']);
  });

  it('stops listening with its owner', () => {
    dispose();
    client._emit('custom_media.updated', { action: 'created', asset: asset(5) });
    expect(client.off).toHaveBeenCalledWith('custom_media.updated', expect.any(Function));
  });
});

describe('custom media of teams', () => {
  it('reloads for another scope or when the teams change, and drops pushes from elsewhere', async () => {
    const client = createMockClient() as ReturnType<typeof createMockClient> & { listCustomMedia: ReturnType<typeof vi.fn> };
    client.listCustomMedia = vi.fn(async () => ({ assets: [] }));
    const design = { id: 'tm_1', slug: 'design', name: 'Design Guild' };
    const [teams, setTeams] = createSignal([design]);
    const [scope, setScope] = createSignal<'fort' | { teamId: string } | undefined>({ teamId: 'tm_1' });
    const settle = async () => {
      flush();
      await new Promise((r) => setTimeout(r));
      flush();
    };
    let store!: ReturnType<typeof createCustomMediaStore>;
    let catalog!: CustomMediaCatalog;
    const dispose = createRoot((d) => {
      store = createCustomMediaStore(client, (p) => p === 'emoji:upload', teams);
      catalog = store.createCatalog({ scope });
      return d;
    });
    await settle();
    expect(client.listCustomMedia).toHaveBeenLastCalledWith({ teamId: 'tm_1', limit: 60 });
    expect(store.canUpload()).toBe(true);
    const own = asset(1, { scope: 'team', teamId: 'tm_1' });
    expect(store.teamName(own)).toBe('Design Guild');
    for (const a of [own, asset(2), asset(3, { scope: 'team', teamId: 'tm_2' })]) {
      client._emit('custom_media.updated', { action: 'created', asset: a });
      flush();
    }
    expect(catalog.assets().map((a) => a.id)).toEqual(['cm_1']);
    setScope('fort');
    await settle();
    expect(client.listCustomMedia).toHaveBeenLastCalledWith({ scope: 'fort', limit: 60 });
    setTeams([]);
    await settle();
    expect(client.listCustomMedia).toHaveBeenCalledTimes(3);
    expect(store.canUpload()).toBe(false);
    dispose();
  });
});
