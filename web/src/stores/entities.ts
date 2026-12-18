// SPDX-License-Identifier: Apache-2.0
// Batched, de-duplicated and cached lookups of entity titles through Scope's entity bridge.
import { createSignal, type Accessor } from 'solid-js';
import { currentFort, getEntityBridge, isSafeEntityRoute, type ResolvedEntity } from '../lib/entities';

export const ENTITY_DEBOUNCE_MS = 40;
export const ENTITY_BATCH_MAX = 100;
export const ENTITY_HIT_TTL_MS = 300_000;
export const ENTITY_MISS_TTL_MS = 60_000;

interface CacheEntry {
  entity: ResolvedEntity | null;
  expires: number;
}

const cache = new Map<string, CacheEntry>();
const inFlight = new Set<string>();
/** Waiting for the debounce, per fort. */
let pending = new Map<string, Set<string>>();
let timer: ReturnType<typeof setTimeout> | undefined;
/** Bumped whenever results land, so lookups re-run. */
const [version, setVersion] = createSignal(0);

const keyOf = (fort: string, id: string) => `${fort}\u0000${id}`;

function freshEntry(fort: string, id: string): CacheEntry | undefined {
  const entry = cache.get(keyOf(fort, id));
  if (!entry) return undefined;
  if (entry.expires <= Date.now()) {
    cache.delete(keyOf(fort, id));
    return undefined;
  }
  return entry;
}

/** The cached entity for an ID in a fort (the active one by default), without fetching. */
export function getCachedEntity(id: string, fort: string = currentFort()): ResolvedEntity | null {
  return freshEntry(fort, id)?.entity ?? null;
}

/** Forgets every cached, pending and in-flight lookup (for tests). */
export function resetEntityCache(): void {
  clearTimeout(timer);
  timer = undefined;
  cache.clear();
  inFlight.clear();
  pending = new Map();
}

function valid(entity: unknown, id: string): entity is ResolvedEntity {
  if (!entity || typeof entity !== 'object') return false;
  const e = entity as Partial<ResolvedEntity>;
  return typeof e.title === 'string' && e.title.trim() !== '' && isSafeEntityRoute(e.route) && (e.id == null || e.id === id);
}

function settle(fort: string, ids: string[], results: Record<string, ResolvedEntity> | null): void {
  const now = Date.now();
  for (const id of ids) {
    const key = keyOf(fort, id);
    inFlight.delete(key);
    const hit = results && Object.prototype.hasOwnProperty.call(results, id) ? results[id] : undefined;
    cache.set(
      key,
      valid(hit, id)
        ? { entity: { ...hit, id }, expires: now + ENTITY_HIT_TTL_MS }
        : { entity: null, expires: now + ENTITY_MISS_TTL_MS },
    );
  }
  setVersion((v) => v + 1);
}

function dispatch(): void {
  timer = undefined;
  const batches = pending;
  pending = new Map();
  const bridge = getEntityBridge();
  for (const [fort, idSet] of batches) {
    const ids = [...idSet];
    if (!bridge) {
      for (const id of ids) inFlight.delete(keyOf(fort, id));
      continue;
    }
    for (let i = 0; i < ids.length; i += ENTITY_BATCH_MAX) {
      const chunk = ids.slice(i, i + ENTITY_BATCH_MAX);
      let call: Promise<Record<string, ResolvedEntity>>;
      try {
        call = Promise.resolve(bridge.resolve(chunk, fort ? { fort } : undefined));
      } catch (err) {
        call = Promise.reject(err);
      }
      call.then(
        (results) => settle(fort, chunk, results && typeof results === 'object' ? results : null),
        () => settle(fort, chunk, null),
      );
    }
  }
}

/** Asks for an entity's title, batched with other requests in the next 40ms. A no-op without a bridge. */
export function requestEntity(id: string, fort: string = currentFort()): void {
  if (!getEntityBridge()) return;
  const key = keyOf(fort, id);
  if (inFlight.has(key) || freshEntry(fort, id)) return;
  inFlight.add(key);
  let ids = pending.get(fort);
  if (!ids) pending.set(fort, (ids = new Set()));
  ids.add(id);
  timer ??= setTimeout(dispatch, ENTITY_DEBOUNCE_MS);
}

/** The entity for an ID in the active fort, once resolved; requests it now. */
export function useEntity(id: string): Accessor<ResolvedEntity | null> {
  const fort = currentFort();
  requestEntity(id, fort);
  return () => {
    version();
    return getCachedEntity(id, fort);
  };
}
