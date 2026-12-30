// SPDX-License-Identifier: Apache-2.0
import { createEffect, createMemo, createSignal, onCleanup } from 'solid-js';
import type {
  ChannelTeam,
  CustomMediaAsset,
  CustomMediaKind,
  CustomMediaUpdated,
  SharkfinClient,
} from '@workfort/sharkfin-client';

const PAGE_SIZE = 60;
const SEARCH_DEBOUNCE_MS = 150;
const MINE_PAGE_SIZE = 200;

/** Which assets to list: those of the fort, or of the team with an ID. */
export type ScopeFilter = 'fort' | { teamId: string };

/** The server finds text in names and alt texts, whatever its case, and leaves out colons around it. */
function matches(asset: CustomMediaAsset, query: string): boolean {
  const q = query.replace(/^[: ]+|[: ]+$/g, '').toLowerCase();
  return asset.name.toLowerCase().includes(q) || asset.altText.toLowerCase().includes(q);
}

/** The catalog of custom emojis and stickers, read a page at a time: it may hold thousands. */
export function createCustomMediaStore(client: SharkfinClient, can: (permission: string) => boolean, teams: () => ChannelTeam[] = () => []) {
  const canUse = () => can('emoji:use');
  const canManage = () => can('emoji:manage');
  /** The name of the asset's team. Undefined for one of the whole fort, and for a team the person isn't in. */
  const teamName = (asset: Pick<CustomMediaAsset, 'teamId'>) => teams().find((t) => t.id === asset.teamId)?.name;

  /**
   * One searchable list of the catalog, for a picker or the settings. It belongs to the component that makes it,
   * and follows what others upload, rename and retire while it is open.
   */
  function createCatalog(opts: { kind?: () => CustomMediaKind | undefined; scope?: () => ScopeFilter | undefined } = {}) {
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
    let currentScope: ScopeFilter | undefined;
    let query = '';
    let cursor: string | undefined;
    let generation = 0;
    let loadingMore = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    /** Changes that came while a page was on its way, which may have been read before them. */
    let during: CustomMediaUpdated[] = [];

    const inScope = (a: CustomMediaAsset) =>
      !currentScope || (currentScope === 'fort' ? a.scope === 'fort' : a.teamId === currentScope.teamId);
    const belongs = (a: CustomMediaAsset) => !a.retired && inScope(a) && (!currentKind || a.kind === currentKind) && matches(a, query);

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
          ...(currentScope === 'fort' ? { scope: 'fort' as const } : (currentScope ?? {})),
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
    // Joining or leaving a team changes what the server lists.
    const teamIds = createMemo(() => teams().map((t) => t.id).sort().join(' '));
    createEffect(
      () => ({ kind: kind(), scope: opts.scope?.(), teams: teamIds() }),
      (next) => {
        currentKind = next.kind;
        currentScope = next.scope;
        clearTimeout(timer);
        void load(false);
      },
    );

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

  /** Which assets the person uploaded, for those who may only change their own. */
  function createOwn() {
    const [own, setOwn] = createSignal<ReadonlySet<string>>(new Set<string>());
    let gone = false;
    onCleanup(() => (gone = true));
    const add = (ids: string[]) => void (gone || setOwn((prev) => new Set([...prev, ...ids])));
    void (async () => {
      let cursor: string | undefined;
      do {
        const page = await client.listCustomMedia({ mine: true, limit: MINE_PAGE_SIZE, ...(cursor ? { cursor } : {}) });
        add(page.assets.map((a) => a.id));
        cursor = page.nextCursor;
      } while (cursor && !gone);
    })().catch(() => {});
    return { has: (id: string) => own().has(id), add: (id: string) => add([id]) };
  }

  return {
    canUse,
    canManage,
    /** May upload something: for the fort, or for a team of their own. */
    canUpload: () => canManage() || (can('emoji:upload') && teams().length > 0),
    teams,
    teamName,
    createCatalog,
    createOwn,
  };
}

export type CustomMediaStore = ReturnType<typeof createCustomMediaStore>;
export type CustomMediaCatalog = ReturnType<CustomMediaStore['createCatalog']>;
