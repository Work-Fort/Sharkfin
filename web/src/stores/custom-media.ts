// SPDX-License-Identifier: Apache-2.0
import { createEffect, createSignal, onCleanup } from 'solid-js';
import type {
  CustomMediaAsset,
  CustomMediaKind,
  CustomMediaUpdated,
  SharkfinClient,
} from '@workfort/sharkfin-client';

const PAGE_SIZE = 60;
const SEARCH_DEBOUNCE_MS = 150;

/** The server finds text in names and alt texts, whatever its case, and leaves out colons around it. */
function matches(asset: CustomMediaAsset, query: string): boolean {
  const q = query.replace(/^[: ]+|[: ]+$/g, '').toLowerCase();
  return asset.name.toLowerCase().includes(q) || asset.altText.toLowerCase().includes(q);
}

/** The catalog of custom emojis and stickers, read a page at a time: it may hold thousands. */
export function createCustomMediaStore(client: SharkfinClient, can: (permission: string) => boolean) {
  const canUse = () => can('emoji:use');

  /**
   * One searchable list of the catalog, for a picker or the settings. It belongs to the component that makes it,
   * and follows what others upload, rename and retire while it is open.
   */
  function createCatalog(opts: { kind?: () => CustomMediaKind | undefined } = {}) {
    const kind = () => opts.kind?.();
    let list: CustomMediaAsset[] = [];
    const [assets, writeAssets] = createSignal<readonly CustomMediaAsset[]>([]);
    const setAssets = (next: CustomMediaAsset[]) => {
      list = next;
      writeAssets(next);
    };
    /** Every asset seen, so one picked from an earlier search is known. */
    const seen = new Map<string, CustomMediaAsset>();
    const [loading, setLoading] = createSignal(true);
    const [answered, setAnswered] = createSignal(false);
    const [failed, setFailed] = createSignal(false);
    const [hasMore, setHasMore] = createSignal(false);
    let currentKind: CustomMediaKind | undefined;
    let query = '';
    let cursor: string | undefined;
    let generation = 0;
    let loadingMore = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    /** Changes that came while a page was on its way, which may have been read before them. */
    let during: CustomMediaUpdated[] = [];

    const belongs = (a: CustomMediaAsset) => !a.retired && (!currentKind || a.kind === currentKind) && matches(a, query);

    async function load(more: boolean): Promise<void> {
      const gen = more ? generation : ++generation;
      if (more) loadingMore = true;
      else {
        loadingMore = false;
        during = [];
        setLoading(true);
      }
      try {
        const page = await client.listCustomMedia({
          ...(currentKind ? { kind: currentKind } : {}),
          ...(query.trim() ? { q: query.trim() } : {}),
          ...(more && cursor ? { cursor } : {}),
          limit: PAGE_SIZE,
        });
        if (gen !== generation) return;
        cursor = page.nextCursor;
        for (const a of page.assets) seen.set(a.id, a);
        const known = new Set(more ? list.map((a) => a.id) : []);
        setAssets([...(more ? list : []), ...page.assets.filter((a) => !known.has(a.id))]);
        setHasMore(Boolean(cursor));
        setFailed(false);
        setAnswered(true);
        const missed = during;
        during = [];
        missed.forEach(apply);
      } catch {
        if (gen === generation) setFailed(true);
      } finally {
        if (gen === generation) {
          if (more) loadingMore = false;
          else setLoading(false);
        }
      }
    }

    function apply({ action, asset }: CustomMediaUpdated): void {
      seen.set(asset.id, asset);
      const at = list.findIndex((a) => a.id === asset.id);
      if (!belongs(asset)) {
        if (at >= 0) setAssets(list.filter((a) => a.id !== asset.id));
      } else if (at >= 0) {
        setAssets(list.map((a) => (a.id === asset.id ? asset : a)));
      } else if (action === 'created') {
        setAssets([asset, ...list]);
      }
      // One renamed into the search is found by the next search.
    }

    const onUpdated = (raw: unknown) => {
      const ev = raw as CustomMediaUpdated;
      if (loading() || loadingMore) during.push(ev);
      apply(ev);
    };
    const onReconnect = () => void load(false);
    client.on?.('custom_media.updated', onUpdated);
    client.on?.('reconnect', onReconnect);
    onCleanup(() => {
      generation++;
      clearTimeout(timer);
      client.off?.('custom_media.updated', onUpdated);
      client.off?.('reconnect', onReconnect);
    });
    createEffect(kind, (next) => {
      currentKind = next;
      clearTimeout(timer);
      void load(false);
    });

    return {
      assets,
      loading,
      /** A page has come, if an empty one. */
      answered,
      /** The last load didn't work. */
      failed,
      hasMore,
      find: (id: string) => seen.get(id),
      /** Replaces the list with what the text finds, once typing pauses. */
      search(text: string): void {
        query = text;
        clearTimeout(timer);
        timer = setTimeout(() => void load(false), SEARCH_DEBOUNCE_MS);
      },
      loadMore(): Promise<void> {
        return cursor && !loadingMore && !loading() ? load(true) : Promise.resolve();
      },
      reload: () => load(false),
    };
  }

  return {
    canUse,
    canManage: () => can('emoji:manage'),
    createCatalog,
  };
}

export type CustomMediaStore = ReturnType<typeof createCustomMediaStore>;
export type CustomMediaCatalog = ReturnType<CustomMediaStore['createCatalog']>;
