// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ResolvedEntity, WorkFortEntityBridge } from '../../src/lib/entities';
import {
  ENTITY_HIT_TTL_MS,
  ENTITY_MISS_TTL_MS,
  getCachedEntity,
  requestEntity,
  resetEntityCache,
} from '../../src/stores/entities';

const entity = (id: string): ResolvedEntity => ({
  id,
  kind: 'work_item',
  title: `Title of ${id}`,
  route: `/forts/kaz/flow/work-items/${id}`,
});

function installBridge(resolve: WorkFortEntityBridge['resolve']) {
  const bridge = { resolve: vi.fn(resolve), navigate: vi.fn() };
  window.__WORKFORT_ENTITIES__ = bridge;
  return bridge;
}

/** Answers every ID except those listed. */
const answerAll =
  (omit: string[] = []) =>
  async (ids: string[]) =>
    Object.fromEntries(ids.filter((id) => !omit.includes(id)).map((id) => [id, entity(id)]));

async function settle(ms = 40) {
  await vi.advanceTimersByTimeAsync(ms);
}

describe('entity store', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    resetEntityCache();
  });
  afterEach(() => {
    delete window.__WORKFORT_ENTITIES__;
    resetEntityCache();
    vi.useRealTimers();
  });

  it('does nothing without a bridge', async () => {
    requestEntity('wi_04063536', '');
    await settle(100);
    expect(getCachedEntity('wi_04063536', '')).toBeNull();
  });

  it('coalesces requests within 40ms into one call per fort', async () => {
    const bridge = installBridge(answerAll());
    requestEntity('wi_00000001', 'kaz');
    await settle(20);
    requestEntity('wi_00000002', 'kaz');
    requestEntity('doc_0000000000000003', 'other');
    await settle(19);
    expect(bridge.resolve).not.toHaveBeenCalled();
    await settle(21);
    expect(bridge.resolve).toHaveBeenCalledTimes(2);
    expect(bridge.resolve).toHaveBeenCalledWith(['wi_00000001', 'wi_00000002'], { fort: 'kaz' });
    expect(bridge.resolve).toHaveBeenCalledWith(['doc_0000000000000003'], { fort: 'other' });
    expect(getCachedEntity('wi_00000001', 'kaz')?.title).toBe('Title of wi_00000001');
  });

  it('passes no fort outside /forts/<fort>/', async () => {
    const bridge = installBridge(answerAll());
    requestEntity('wi_00000001', '');
    await settle();
    expect(bridge.resolve).toHaveBeenCalledWith(['wi_00000001'], undefined);
  });

  it('chunks batches at 100 IDs', async () => {
    const bridge = installBridge(answerAll());
    for (let i = 0; i < 250; i++) requestEntity(`wi_${i.toString(16).padStart(8, '0')}`, 'kaz');
    await settle();
    expect(bridge.resolve.mock.calls.map((c) => c[0].length)).toEqual([100, 100, 50]);
  });

  it('never re-requests IDs pending, in flight or cached', async () => {
    let finish!: () => void;
    const bridge = installBridge(
      (ids) =>
        new Promise((resolve) => {
          finish = () => resolve(Object.fromEntries(ids.map((id) => [id, entity(id)])));
        }),
    );
    requestEntity('wi_00000001', 'kaz');
    requestEntity('wi_00000001', 'kaz');
    await settle();
    requestEntity('wi_00000001', 'kaz');
    await settle();
    expect(bridge.resolve).toHaveBeenCalledTimes(1);
    finish();
    await settle(0);
    requestEntity('wi_00000001', 'kaz');
    await settle();
    expect(bridge.resolve).toHaveBeenCalledTimes(1);
  });

  it('keys the cache by fort', async () => {
    installBridge(async (ids, opts) =>
      opts?.fort === 'kaz' ? Object.fromEntries(ids.map((id) => [id, entity(id)])) : {},
    );
    requestEntity('wi_00000001', 'kaz');
    requestEntity('wi_00000001', 'other');
    await settle();
    expect(getCachedEntity('wi_00000001', 'kaz')).not.toBeNull();
    expect(getCachedEntity('wi_00000001', 'other')).toBeNull();
  });

  it('keeps hits for 5 minutes and misses for 60 seconds', async () => {
    const bridge = installBridge(answerAll(['wi_00000002']));
    requestEntity('wi_00000001', 'kaz');
    requestEntity('wi_00000002', 'kaz');
    await settle();
    expect(bridge.resolve).toHaveBeenCalledTimes(1);

    await vi.advanceTimersByTimeAsync(ENTITY_MISS_TTL_MS);
    requestEntity('wi_00000001', 'kaz');
    requestEntity('wi_00000002', 'kaz');
    await settle();
    expect(bridge.resolve).toHaveBeenCalledTimes(2);
    expect(bridge.resolve).toHaveBeenLastCalledWith(['wi_00000002'], { fort: 'kaz' });

    await vi.advanceTimersByTimeAsync(ENTITY_HIT_TTL_MS - ENTITY_MISS_TTL_MS);
    expect(getCachedEntity('wi_00000001', 'kaz')).toBeNull();
    requestEntity('wi_00000001', 'kaz');
    await settle();
    expect(bridge.resolve).toHaveBeenLastCalledWith(['wi_00000001'], { fort: 'kaz' });
  });

  it('caches a rejected or throwing call as a miss without unhandled rejections', async () => {
    const unhandled = vi.fn();
    process.on('unhandledRejection', unhandled);
    try {
      const bridge = installBridge(async () => {
        throw new Error('403');
      });
      requestEntity('wi_00000001', 'kaz');
      await settle();
      expect(getCachedEntity('wi_00000001', 'kaz')).toBeNull();
      requestEntity('wi_00000001', 'kaz');
      await settle();
      expect(bridge.resolve).toHaveBeenCalledTimes(1);

      bridge.resolve.mockImplementation(() => {
        throw new Error('sync');
      });
      requestEntity('wi_00000002', 'kaz');
      await settle();
      expect(getCachedEntity('wi_00000002', 'kaz')).toBeNull();
      await Promise.resolve();
      expect(unhandled).not.toHaveBeenCalled();
    } finally {
      process.off('unhandledRejection', unhandled);
    }
  });

  it('treats an entity with an unsafe route as a miss', async () => {
    installBridge(async (ids) => ({ [ids[0]!]: { ...entity(ids[0]!), route: 'javascript:alert(1)' } }));
    requestEntity('wi_00000001', 'kaz');
    await settle();
    expect(getCachedEntity('wi_00000001', 'kaz')).toBeNull();
  });
});
