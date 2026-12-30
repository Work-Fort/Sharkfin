// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createMemo, createSignal, onCleanup, untrack } from 'solid-js';
import type { CustomMediaAsset, CustomMediaAuditRecord, CustomMediaKind, CustomMediaLimits, CustomMediaScope } from '@workfort/sharkfin-client';
import { customMediaErrorCode } from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { customMediaMessage, isCustomMediaName, suggestedName } from '../lib/custom-media';
import { formatFullTimestamp } from '../lib/date';
import { voidEvents } from '../lib/void-events';
import type { CustomMediaStore, ScopeFilter } from '../stores/custom-media';
import { CustomEmoji } from './custom-emoji';
import { Problem } from './settings-parts';

type View = 'library' | 'limits' | 'history';

const KINDS: ReadonlyArray<{ value: CustomMediaKind; label: string }> = [
  { value: 'emoji', label: 'Emoji' },
  { value: 'sticker', label: 'Sticker' },
];

const KIB = 1024;
/** The limits as they are edited. `max` is the most the server takes. */
const LIMITS: ReadonlyArray<{ key: keyof CustomMediaLimits; label: string; unit: string; max: number; scale?: number }> = [
  { key: 'emojiMaxBytes', label: 'Emoji file size', unit: 'KiB', max: 16 * KIB, scale: KIB },
  { key: 'emojiMaxDimension', label: 'Emoji width and height', unit: 'px', max: 2048 },
  { key: 'stickerMaxBytes', label: 'Sticker file size', unit: 'KiB', max: 16 * KIB, scale: KIB },
  { key: 'stickerMaxDimension', label: 'Sticker width and height', unit: 'px', max: 2048 },
  { key: 'maxFrames', label: 'Frames in an animation', unit: '', max: 1000 },
  { key: 'maxTotalPixels', label: 'Pixels in all frames together', unit: 'px', max: 200_000_000 },
  { key: 'maxAssets', label: 'Emojis and stickers in all', unit: '', max: 100_000 },
];

const failure = (err: unknown, what: string) => customMediaMessage(err) ?? `${what} Please try again.`;

/** Whose the asset is: the fort's, or a team's by its name. */
const ownerOf = (store: CustomMediaStore, asset: CustomMediaAsset) =>
  asset.scope === 'team' ? (store.teamName(asset) ?? 'Team') : 'Fort';

function Upload(props: { store: CustomMediaStore; limits: CustomMediaLimits | null; onUploaded: (asset: CustomMediaAsset) => void }) {
  const [chosenScope, setScope] = createSignal<CustomMediaScope>('fort');
  const [chosenTeam, setTeam] = createSignal('');
  const teams = () => props.store.teams();
  // Only those who manage the emojis upload for the fort, and only members for a team.
  const scope = (): CustomMediaScope =>
    !props.store.canManage() ? 'team' : teams().length === 0 ? 'fort' : chosenScope();
  const team = () => teams().find((t) => t.id === chosenTeam())?.id ?? '';
  const [kind, setKind] = createSignal<CustomMediaKind>('emoji');
  const [name, setName] = createSignal('');
  const [altText, setAltText] = createSignal('');
  const [chosen, setChosen] = createSignal<{ file: File; url: string } | null>(null);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  // A new file field after each upload: it has no way to empty it.
  const [round, setRound] = createSignal(0);
  let preview: string | undefined;
  const release = () => {
    if (preview) URL.revokeObjectURL(preview);
    preview = undefined;
  };
  onCleanup(release);

  function choose(file: File | undefined) {
    release();
    setError('');
    if (file) preview = URL.createObjectURL(file);
    setChosen(file ? { file, url: preview! } : null);
    if (file && !name()) setName(suggestedName(file.name));
  }

  const nameProblem = () =>
    name() && !isCustomMediaName(name()) ? '2 to 32 lowercase letters, digits, _ or -.' : '';
  const maxBytes = () => (kind() === 'emoji' ? props.limits?.emojiMaxBytes : props.limits?.stickerMaxBytes);
  const limitsText = () => {
    const l = props.limits;
    if (!l) return 'A WebP picture, still or animated.';
    const side = kind() === 'emoji' ? l.emojiMaxDimension : l.stickerMaxDimension;
    return `A WebP picture, still or animated, up to ${Math.floor(maxBytes()! / KIB)} KiB and ${side} × ${side} pixels.`;
  };
  const ready = () => Boolean(chosen()) && isCustomMediaName(name()) && altText().trim() !== '' && !busy();

  async function upload() {
    const file = chosen()?.file;
    if (!file || !ready()) return;
    const forTeam = scope() === 'team';
    if (forTeam && !team()) {
      setError('Choose a team first.');
      return;
    }
    setBusy(true);
    setError('');
    try {
      const asset = await getClient().uploadCustomMedia(file, { kind: kind(), name: name(), altText: altText().trim(), ...(forTeam ? { teamId: team() } : {}) });
      choose(undefined);
      setName('');
      setAltText('');
      setRound((n) => n + 1);
      props.onUploaded(asset);
    } catch (err) {
      setError(
        forTeam && customMediaErrorCode(err) === 'PERMISSION_DENIED'
          ? 'You can only upload to your own teams.'
          : failure(err, 'The picture could not be uploaded.'),
      );
    } finally {
      setBusy(false);
    }
  }

  return (
    <void-stack gap="inside" class="sf-custom-upload">
      <h4 class="sf-settings__section-title">Upload</h4>
      <void-segmented-control
        class="sf-settings__choice"
        size="sm"
        aria-label="Kind to upload"
        value={kind()}
        ref={voidEvents('void-segmented-control', { 'void-change': (e) => setKind(e.detail.value as CustomMediaKind) })}
      >
        <For each={KINDS}>{(k) => <void-segmented-control-item value={k.value}>{k.label}</void-segmented-control-item>}</For>
      </void-segmented-control>
      <Show when={props.store.canManage() && teams().length > 0}>
        <void-field label="Scope">
          <void-segmented-control
            class="sf-settings__choice"
            size="sm"
            aria-label="Scope"
            value={scope()}
            ref={voidEvents('void-segmented-control', {
              'void-change': (e) => {
                setScope(e.detail.value as CustomMediaScope);
                setError('');
              },
            })}
          >
            <void-segmented-control-item value="fort">Fort</void-segmented-control-item>
            <void-segmented-control-item value="team">Team</void-segmented-control-item>
          </void-segmented-control>
        </void-field>
      </Show>
      <Show when={scope() === 'team'}>
        <void-field label="Team">
          <void-select
            class="sf-custom-upload__team"
            size="sm"
            aria-label="Team"
            value={team()}
            ref={voidEvents('void-select', {
              'void-change': (e) => {
                setTeam(e.detail.value);
                setError('');
              },
            })}
          >
            <select value={team()}>
              <option value="">Choose a team</option>
              <For each={teams()}>{(t) => <option value={t.id}>{t.name}</option>}</For>
            </select>
          </void-select>
          <void-field-helper>Only members of this team can see or use it.</void-field-helper>
        </void-field>
      </Show>
      <div class="sf-custom-upload__file">
        <For each={[round()]}>
          {() => (
            <void-file-upload
              accept="image/webp"
              aria-label="WebP picture"
              max-size={maxBytes() ?? 0}
              ref={voidEvents('void-file-upload', { 'void-change': (e) => choose(e.detail.files[0]) })}
            />
          )}
        </For>
        <Show when={chosen()}>
          {(c) => (
            <img
              class={`sf-custom-upload__preview sf-custom-upload__preview--${kind()}`}
              src={c().url}
              alt="Preview"
              onError={() => setError("This file isn't a WebP picture that can be used.")}
            />
          )}
        </Show>
      </div>
      <div class="sf-settings__desc">{limitsText()}</div>
      <div class="sf-settings__grid">
        <void-field label="Name" error={nameProblem()}>
          <void-input
            size="sm"
            name="custom_media_name"
            maxlength={32}
            autocapitalize="off"
            value={name()}
            ref={voidEvents('void-input', { 'void-input': (e) => setName(e.detail.value) })}
          />
          <void-field-helper>What people type to find it.</void-field-helper>
        </void-field>
        <void-field label="Description">
          <void-input
            size="sm"
            name="custom_media_alt"
            maxlength={200}
            value={altText()}
            ref={voidEvents('void-input', { 'void-input': (e) => setAltText(e.detail.value) })}
          />
          <void-field-helper>Read aloud by screen readers, and searched.</void-field-helper>
        </void-field>
      </div>
      <Problem text={error()} />
      <void-button
        class="sf-settings__choice"
        size="sm"
        variant="filled"
        disabled={!ready() || undefined}
        ref={voidEvents('void-button', { 'void-click': () => void upload() })}
      >
        {busy() ? 'Uploading…' : `Upload ${kind()}`}
      </void-button>
    </void-stack>
  );
}

function AssetRow(props: { asset: CustomMediaAsset; owner: string; canChange: boolean; onRetire: () => void }) {
  const [editing, setEditing] = createSignal(false);
  const [name, setName] = createSignal('');
  const [altText, setAltText] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');

  function edit() {
    setName(props.asset.name);
    setAltText(props.asset.altText);
    setError('');
    setEditing(true);
  }
  async function save() {
    if (busy()) return;
    const changes = {
      ...(name() !== props.asset.name ? { name: name() } : {}),
      ...(altText().trim() !== props.asset.altText ? { altText: altText().trim() } : {}),
    };
    if (Object.keys(changes).length === 0) {
      setEditing(false);
      return;
    }
    setBusy(true);
    setError('');
    try {
      // The row changes with the custom_media.updated push, which everyone who sees the asset gets.
      await getClient().updateCustomMedia(props.asset.id, changes);
      setEditing(false);
    } catch (err) {
      setError(failure(err, 'The change could not be saved.'));
    } finally {
      setBusy(false);
    }
  }

  return (
    <div class="sf-custom-media__row" role="listitem" data-asset={props.asset.id}>
      <span class="sf-custom-media__thumb">
        <CustomEmoji picture={props.asset} />
      </span>
      <Show
        when={editing()}
        fallback={
          <>
            <span class="sf-custom-media__text">
              <span class="sf-custom-media__name">:{props.asset.name}:</span>
              <span class="sf-muted">{props.asset.altText}</span>
            </span>
            <void-badge class="sf-custom-media__owner" size="sm" variant="outline">{props.owner}</void-badge>
            <void-badge size="sm" variant="outline">{props.asset.kind === 'emoji' ? 'Emoji' : 'Sticker'}</void-badge>
            <Show when={props.canChange}>
              <void-button
                size="sm"
                variant="outline"
                aria-label={`Edit ${props.asset.name}`}
                ref={voidEvents('void-button', { 'void-click': edit })}
              >
                Edit
              </void-button>
              <void-button
                size="sm"
                variant="outline"
                aria-label={`Retire ${props.asset.name}`}
                ref={voidEvents('void-button', { 'void-click': () => props.onRetire() })}
              >
                Retire
              </void-button>
            </Show>
          </>
        }
      >
        <div class="sf-custom-media__edit">
          <void-field label="Name" error={isCustomMediaName(name()) ? '' : '2 to 32 lowercase letters, digits, _ or -.'}>
            <void-input
              size="sm"
              name="edit_name"
              maxlength={32}
              autocapitalize="off"
              value={name()}
              ref={voidEvents('void-input', { 'void-input': (e) => setName(e.detail.value) })}
            />
          </void-field>
          <void-field label="Description">
            <void-input
              size="sm"
              name="edit_alt"
              maxlength={200}
              value={altText()}
              ref={voidEvents('void-input', { 'void-input': (e) => setAltText(e.detail.value) })}
            />
          </void-field>
          <Problem text={error()} />
          <div class="sf-settings__row">
            <void-button
              size="sm"
              variant="filled"
              disabled={busy() || !isCustomMediaName(name()) || !altText().trim() || undefined}
              ref={voidEvents('void-button', { 'void-click': () => void save() })}
            >
              {busy() ? 'Saving…' : 'Save'}
            </void-button>
            <void-button size="sm" variant="ghost" ref={voidEvents('void-button', { 'void-click': () => setEditing(false) })}>
              Cancel
            </void-button>
          </div>
        </div>
      </Show>
    </div>
  );
}

/** Asks before an asset is retired, which can't be taken back. */
function RetireDialog(props: { asset: CustomMediaAsset | null; onClose: () => void }) {
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  // Kept while the dialog closes.
  const shown = createMemo<CustomMediaAsset | null>((last) => props.asset ?? last ?? null);
  createEffect(
    () => props.asset?.id,
    () => {
      setError('');
      setBusy(false);
    },
  );
  async function retire() {
    const asset = props.asset;
    if (!asset || busy()) return;
    setBusy(true);
    setError('');
    try {
      await getClient().retireCustomMedia(asset.id);
      props.onClose();
    } catch (err) {
      setError(failure(err, 'It could not be retired.'));
    } finally {
      setBusy(false);
    }
  }
  return (
    <void-dialog
      size="sm"
      class="sf-custom-retire"
      open={props.asset ? true : undefined}
      ref={voidEvents('void-dialog', { 'void-close': () => props.onClose() })}
    >
      <void-dialog-title>Retire :{shown()?.name}:</void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside">
          <Problem text={error()} />
          <div class="sf-settings__desc">
            Nobody can use this {shown()?.kind} any more, and messages and reactions with it show its name instead of the
            picture. This can't be undone. The name becomes free for a new one.
          </div>
        </void-stack>
      </void-dialog-body>
      <void-dialog-actions>
        <void-button variant="ghost" ref={voidEvents('void-button', { 'void-click': () => props.onClose() })}>
          Cancel
        </void-button>
        <void-button
          variant="filled"
          color="error"
          disabled={busy() || undefined}
          ref={voidEvents('void-button', { 'void-click': () => void retire() })}
        >
          {busy() ? 'Retiring…' : 'Retire for good'}
        </void-button>
      </void-dialog-actions>
    </void-dialog>
  );
}

function Library(props: { store: CustomMediaStore; limits: CustomMediaLimits | null }) {
  const [kind, setKind] = createSignal<CustomMediaKind | ''>('');
  const [query, setQuery] = createSignal('');
  const [retiring, setRetiring] = createSignal<CustomMediaAsset | null>(null);
  const [status, setStatus] = createSignal('');
  /** 'all', 'fort' or the ID of a team. */
  const [chosenScope, setScope] = createSignal('all');
  const scope = () => (props.store.teams().some((t) => t.id === chosenScope()) || chosenScope() === 'fort' ? chosenScope() : 'all');
  const store = untrack(() => props.store);
  const catalog = store.createCatalog({
    kind: () => kind() || undefined,
    scope: createMemo((): ScopeFilter | undefined => {
      const s = scope();
      return s === 'all' ? undefined : s === 'fort' ? s : { teamId: s };
    }),
  });
  const own = untrack(() => store.canManage()) ? undefined : store.createOwn();
  const canChange = (a: CustomMediaAsset) => store.canManage() || (a.scope === 'team' && Boolean(own?.has(a.id)));
  return (
    <void-stack gap="group">
      <Upload
        store={props.store}
        limits={props.limits}
        onUploaded={(a) => {
          own?.add(a.id);
          setStatus(`Uploaded :${a.name}:.`);
        }}
      />
      <void-stack gap="inside">
        <h4 class="sf-settings__section-title">Library</h4>
        <Show when={status()}>
          <void-alert color="success">
            <void-alert-description>{status()}</void-alert-description>
          </void-alert>
        </Show>
        <div class="sf-settings__row">
          <void-input
            class="sf-custom-media__search"
            size="sm"
            type="search"
            name="custom_media_search"
            aria-label="Search emojis and stickers"
            placeholder="Search"
            value={query()}
            ref={voidEvents('void-input', {
              'void-input': (e) => {
                setQuery(e.detail.value);
                catalog.search(e.detail.value);
              },
            })}
          />
          <void-segmented-control
            size="sm"
            aria-label="Kinds shown"
            value={kind() || 'all'}
            ref={voidEvents('void-segmented-control', {
              'void-change': (e) => setKind(e.detail.value === 'all' ? '' : (e.detail.value as CustomMediaKind)),
            })}
          >
            <void-segmented-control-item value="all">All</void-segmented-control-item>
            <void-segmented-control-item value="emoji">Emojis</void-segmented-control-item>
            <void-segmented-control-item value="sticker">Stickers</void-segmented-control-item>
          </void-segmented-control>
          <Show when={props.store.teams().length > 0}>
            <void-select
              class="sf-custom-media__scope"
              size="sm"
              aria-label="Scope"
              value={scope()}
              ref={voidEvents('void-select', { 'void-change': (e) => setScope(e.detail.value) })}
            >
              <select value={scope()}>
                <option value="all">All</option>
                <option value="fort">Fort</option>
                <For each={props.store.teams()}>{(t) => <option value={t.id}>{t.name}</option>}</For>
              </select>
            </void-select>
          </Show>
        </div>
        <Problem text={catalog.failed() ? 'The emojis and stickers could not be loaded.' : ''} />
        <Show when={!catalog.answered() && !catalog.failed()}>
          <void-skeleton shape="text" />
        </Show>
        <Show when={catalog.answered() && !catalog.loading() && catalog.assets().length === 0}>
          <div class="sf-muted">{query().trim() ? 'Nothing matches the search.' : 'Nothing here yet.'}</div>
        </Show>
        <div class="sf-custom-media__list" role="list" aria-label="Emojis and stickers">
          {/* Keyed by ID, so that a change from elsewhere keeps the row that is being edited. */}
          <For each={catalog.assets()} keyed={(a) => a.id}>
            {(asset) => (
              <AssetRow
                asset={asset()}
                owner={ownerOf(props.store, asset())}
                canChange={canChange(asset())}
                onRetire={() => setRetiring(asset())}
              />
            )}
          </For>
        </div>
        <Show when={catalog.hasMore()}>
          <void-button
            class="sf-settings__choice"
            size="sm"
            variant="ghost"
            ref={voidEvents('void-button', { 'void-click': () => void catalog.loadMore() })}
          >
            Show more
          </void-button>
        </Show>
      </void-stack>
      <RetireDialog asset={retiring()} onClose={() => setRetiring(null)} />
    </void-stack>
  );
}

function Limits(props: { limits: CustomMediaLimits | null; onSaved: (limits: CustomMediaLimits) => void }) {
  const [changed, setChanged] = createSignal<Partial<Record<keyof CustomMediaLimits, number | null>>>({});
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const [saved, setSaved] = createSignal(false);

  async function save(limits: CustomMediaLimits) {
    const next = { ...limits };
    for (const l of LIMITS) {
      const value = changed()[l.key];
      if (value === undefined) continue;
      if (value === null || value <= 0) {
        setError(`${l.label} needs a number above 0.`);
        return;
      }
      next[l.key] = Math.round(value * (l.scale ?? 1));
    }
    setBusy(true);
    setError('');
    setSaved(false);
    try {
      props.onSaved(await getClient().setCustomMediaLimits(next));
      setChanged({});
      setSaved(true);
    } catch (err) {
      setError(failure(err, 'The limits could not be saved.'));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Show when={props.limits} fallback={<void-skeleton shape="text" />}>
      {(limits) => (
        <void-stack gap="inside">
          <div class="sf-settings__desc">
            For new uploads. Emojis and stickers that are already there stay as they are.
          </div>
          <div class="sf-settings__grid">
            <For each={LIMITS}>
              {(l) => (
                <void-field label={l.label}>
                  <void-number-input
                    size="sm"
                    controls="none"
                    name={l.key}
                    aria-label={l.label}
                    min={1}
                    max={l.max}
                    step="any"
                    unit={l.unit}
                    value={limits()[l.key] / (l.scale ?? 1)}
                    ref={voidEvents('void-number-input', {
                      'void-input': (e) => setChanged((prev) => ({ ...prev, [l.key]: e.detail.value })),
                      'void-change': (e) => setChanged((prev) => ({ ...prev, [l.key]: e.detail.value })),
                    })}
                  />
                </void-field>
              )}
            </For>
          </div>
          <Problem text={error()} />
          <Show when={saved()}>
            <void-alert color="success">
              <void-alert-description>Saved the limits.</void-alert-description>
            </void-alert>
          </Show>
          <void-button
            class="sf-settings__choice"
            size="sm"
            variant="filled"
            disabled={busy() || Object.keys(changed()).length === 0 || undefined}
            ref={voidEvents('void-button', { 'void-click': () => void save(limits()) })}
          >
            {busy() ? 'Saving…' : 'Save limits'}
          </void-button>
        </void-stack>
      )}
    </Show>
  );
}

/** Who uploaded and retired what, newest first. */
function History(props: { store: CustomMediaStore }) {
  const client = getClient();
  const [records, setRecords] = createSignal<CustomMediaAuditRecord[]>([]);
  const [cursor, setCursor] = createSignal<string | undefined>(undefined);
  const [loading, setLoading] = createSignal(true);
  const [error, setError] = createSignal('');
  let generation = 0;

  async function load(after?: string) {
    const gen = ++generation;
    setLoading(true);
    setError('');
    try {
      const page = await client.listCustomMediaAudit(after ? { cursor: after } : {});
      if (gen !== generation) return;
      setRecords((prev) => (after ? [...prev, ...page.records] : page.records));
      setCursor(page.nextCursor);
    } catch (err) {
      if (gen === generation) setError(failure(err, 'The history could not be loaded.'));
    } finally {
      if (gen === generation) setLoading(false);
    }
  }
  const onUpdated = () => void load();
  client.on?.('custom_media.updated', onUpdated);
  onCleanup(() => {
    generation++;
    client.off?.('custom_media.updated', onUpdated);
  });
  createEffect(
    () => undefined,
    () => void load(),
  );

  return (
    <void-stack gap="inside">
      <Problem text={error()} />
      <Show when={!loading() && records().length === 0 && !error()}>
        <div class="sf-muted">Nothing was uploaded yet.</div>
      </Show>
      <div class="sf-custom-media__list" role="list" aria-label="Upload history">
        <For each={records()} keyed={(r) => r.asset.id}>
          {(r) => (
            <div class="sf-custom-media__row" role="listitem" data-asset={r().asset.id}>
              <span class="sf-custom-media__text">
                <span class="sf-custom-media__name">:{r().asset.name}:</span>
                <span class="sf-muted">
                  Uploaded by {r().createdBy || 'someone unknown'}, {formatFullTimestamp(r().asset.createdAt)}
                </span>
                <Show when={r().asset.retired}>
                  <span class="sf-muted">
                    Retired by {r().retiredBy || 'someone unknown'}
                    {r().retiredAt ? `, ${formatFullTimestamp(r().retiredAt!)}` : ''}
                  </span>
                </Show>
              </span>
              <void-badge class="sf-custom-media__owner" size="sm" variant="outline">{ownerOf(props.store, r().asset)}</void-badge>
              <void-badge size="sm" variant="outline">{r().asset.kind === 'emoji' ? 'Emoji' : 'Sticker'}</void-badge>
              <Show when={r().asset.retired}>
                <void-badge size="sm" color="warning">Retired</void-badge>
              </Show>
            </div>
          )}
        </For>
      </div>
      <Show when={loading()}>
        <void-skeleton shape="text" />
      </Show>
      <Show when={cursor() && !loading()}>
        <void-button
          class="sf-settings__choice"
          size="sm"
          variant="ghost"
          ref={voidEvents('void-button', { 'void-click': () => void load(cursor()) })}
        >
          Show more
        </void-button>
      </Show>
    </void-stack>
  );
}

/** Settings of the custom emojis and stickers, for those who may upload some. Each change is saved at once. */
export function CustomMediaSettings(props: { store: CustomMediaStore; canSetLimits?: boolean }) {
  const [chosen, setView] = createSignal<View>('library');
  const canManage = () => props.store.canManage();
  const canSetLimits = () => canManage() && Boolean(props.canSetLimits);
  const view = (): View => (!canManage() || (chosen() === 'limits' && !canSetLimits()) ? 'library' : chosen());
  const [limits, setLimits] = createSignal<CustomMediaLimits | null>(null);
  let gone = false;
  onCleanup(() => (gone = true));
  // Without them the upload form just doesn't name any: the server checks them anyway.
  // Only those who manage the emojis may read them.
  createEffect(canManage, (manages) => {
    if (!manages) return;
    void getClient()
      .customMediaLimits()
      .then((l) => {
        if (!gone) setLimits(l);
      })
      .catch(() => {});
  });

  return (
    <void-stack gap="inside">
      <Show when={canManage()}>
        <void-segmented-control
          class="sf-settings__choice"
          size="sm"
          aria-label="Emoji settings"
          value={view()}
          ref={voidEvents('void-segmented-control', { 'void-change': (e) => setView(e.detail.value as View) })}
        >
          <void-segmented-control-item value="library">Library</void-segmented-control-item>
          <Show when={canSetLimits()}>
            <void-segmented-control-item value="limits">Limits</void-segmented-control-item>
          </Show>
          <void-segmented-control-item value="history">History</void-segmented-control-item>
        </void-segmented-control>
      </Show>
      <Show when={view() === 'library'}>
        <Library store={props.store} limits={limits()} />
      </Show>
      <Show when={view() === 'limits'}>
        <Limits limits={limits()} onSaved={setLimits} />
      </Show>
      <Show when={view() === 'history'}>
        <History store={props.store} />
      </Show>
    </void-stack>
  );
}
