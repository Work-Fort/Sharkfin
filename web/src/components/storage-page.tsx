// SPDX-License-Identifier: Apache-2.0
import { For, Show, createMemo, createSignal, onCleanup, onSettled } from 'solid-js';
import {
  attachmentStorageErrorCode,
  type AttachmentKindStorage,
  type AttachmentMediaKind,
  type AttachmentStoragePage,
  type Channel,
  type ChannelAttachmentStorage,
  type DM,
} from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { channelLabelOf } from '../lib/channel-tree';
import { initialsFor } from '../lib/date';
import { formatBytes } from '../lib/models';
import { navUrl } from '../lib/nav-history';
import { MEDIA_KINDS, filesText, retentionLabel, storageFailure } from '../lib/storage';
import { voidEvents } from '../lib/void-events';
import { Problem } from './settings-parts';
import { StoragePrune } from './storage-prune';
import { StorageRetention } from './storage-retention';

/** The most the server sends at once. */
const PAGE_SIZE = 200;
/** Only this many rows are drawn at first: a server can have thousands of channels. */
const SHOWN = 100;

interface StoragePageProps {
  channels: Channel[];
  dms: DM[];
  onSelectChannel: (name: string) => void;
  /** Attachments were removed: messages that are loaded still show them. */
  onRemoved: () => void;
}

/** A channel or DM as the list shows it, with the chosen file type only. */
interface Row {
  uuid: string;
  dm: boolean;
  /** Without "#" or "@". */
  name: string;
  /** What opens it. */
  channel: string;
  bytes: number;
  files: number;
  kinds: AttachmentKindStorage[];
  keep: string;
  canPrune: boolean;
}

/** How a sentence names it. */
const titleOf = (row: Pick<Row, 'dm' | 'name'>) => `${row.dm ? '@' : '#'}${row.name}`;

/** One part for each file type, always in the same order and color. */
function KindBar(props: { kinds: AttachmentKindStorage[]; class?: string; width?: number }) {
  const parts = createMemo(() =>
    MEDIA_KINDS.flatMap(({ kind, label }) => {
      const bytes = props.kinds.find((k) => k.mediaKind === kind)?.liveBytes ?? 0;
      return bytes > 0 ? [{ kind, label, bytes }] : [];
    }),
  );
  const total = () => parts().reduce((sum, p) => sum + p.bytes, 0);
  return (
    <div
      class={`sf-storage__bar ${props.class ?? ''}`}
      role="img"
      aria-label={parts().map((p) => `${p.label} ${formatBytes(p.bytes)}`).join(', ') || formatBytes(0)}
      style={{ width: `${props.width ?? 100}%` }}
    >
      <For each={parts()} keyed={(p) => p.kind}>
        {(p) => (
          <span
            class={`sf-storage__part sf-storage__color--${p().kind}`}
            style={{ 'flex-grow': String((p().bytes / total()) * 100) }}
          />
        )}
      </For>
    </div>
  );
}

/** The three dots of a row. Drawn only when there is something to choose. */
function RowMenu(props: { name: string; onCleanUp?: () => void; onKeep?: () => void }) {
  const [open, setOpen] = createSignal(false);
  let popover: HTMLElement | undefined;
  return (
    <void-popover
      class="sf-storage__actions"
      side="bottom"
      align="end"
      close-on-select
      ref={[
        (el: HTMLElement) => (popover = el),
        voidEvents('void-popover', {
          // The menu is only rendered while open, so the popover finds nothing to focus by itself.
          'void-open': () => {
            setOpen(true);
            requestAnimationFrame(() => popover?.querySelector<HTMLElement>('void-menu-item')?.focus());
          },
          'void-close': () => setOpen(false),
        }),
      ]}
    >
      <void-popover-trigger>
        <void-button class="sf-storage__dots" size="sm" variant="ghost" aria-label={`Actions for ${props.name}`}>
          <svg class="sf-main__more-icon" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
            <circle cx="3" cy="8" r="1.5" />
            <circle cx="8" cy="8" r="1.5" />
            <circle cx="13" cy="8" r="1.5" />
          </svg>
        </void-button>
      </void-popover-trigger>
      <void-popover-content>
        <Show when={open()}>
          <void-menu
            open
            class="sf-storage__menu"
            aria-label={`Actions for ${props.name}`}
            ref={[
              // Escape is left to the popover, which closes and returns focus to the button.
              (el: HTMLElement) => el.setAttribute('keys', '{"close":[]}'),
              voidEvents('void-menu', {
                'void-select': (e) => (e.detail.value === 'keep' ? props.onKeep?.() : props.onCleanUp?.()),
              }),
            ]}
          >
            <void-menu-content>
              <Show when={props.onCleanUp}>
                <void-menu-item value="clean">Clean up…</void-menu-item>
              </Show>
              <Show when={props.onKeep}>
                <void-menu-item value="keep">Keep files for…</void-menu-item>
              </Show>
            </void-menu-content>
          </void-menu>
        </Show>
      </void-popover-content>
    </void-popover>
  );
}

/** What attachments use in the channels and DMs one can read, and for those who may, cleaning up and keep times. */
export function StoragePage(props: StoragePageProps) {
  const [stored, setStored] = createSignal<ChannelAttachmentStorage[]>([]);
  const [summary, setSummary] = createSignal<AttachmentStoragePage | null>(null);
  const [loading, setLoading] = createSignal(true);
  const [error, setError] = createSignal('');
  const [picked, setPicked] = createSignal<AttachmentMediaKind | null>(null);
  const [query, setQuery] = createSignal('');
  const [shown, setShown] = createSignal(SHOWN);
  const [mayKeep, setMayKeep] = createSignal(false);
  /** The channel whose dialog is open: "" is all of Chat, null none. */
  const [cleanUp, setCleanUp] = createSignal<string | null>(null);
  const [keep, setKeep] = createSignal<{ channelUuid: string; name: string } | null>(null);

  // Only the latest load may show its answers.
  let latest = 0;
  onCleanup(() => {
    latest = -1;
  });

  /** Reads every page: the search and the longest bar need all rows. */
  async function load() {
    const request = ++latest;
    const first = summary() === null;
    setLoading(true);
    setError('');
    let restarts = 2;
    try {
      let all = new Map<string, ChannelAttachmentStorage>();
      let pageToken: string | undefined;
      for (;;) {
        let page: AttachmentStoragePage;
        try {
          page = await getClient().attachmentStorage({ pageSize: PAGE_SIZE, ...(pageToken ? { pageToken } : {}) });
        } catch (err) {
          if (request !== latest) return;
          // The list has moved on since its first page.
          if (!pageToken || attachmentStorageErrorCode(err) !== 'INVALID_REQUEST' || restarts-- === 0) throw err;
          all = new Map();
          pageToken = undefined;
          continue;
        }
        if (request !== latest) return;
        for (const row of page.channels) all.set(row.channelUuid, row);
        pageToken = page.nextPageToken;
        // A later load replaces the rows only when it has them all.
        if (first || !pageToken) {
          setSummary(page);
          setStored([...all.values()]);
        }
        if (!pageToken) return;
      }
    } catch (err) {
      if (request === latest) setError(storageFailure(err, 'Storage usage could not be loaded.'));
    } finally {
      if (request === latest) setLoading(false);
    }
  }

  onSettled(() => {
    void load();
    getClient()
      .attachmentRetention({ kind: 'fort' })
      .then(() => latest >= 0 && setMayKeep(true))
      // Not theirs to change.
      .catch(() => {});
  });

  const legend = createMemo(() =>
    MEDIA_KINDS.flatMap(({ kind, label }) => {
      const total = summary()?.totalMediaKinds.find((k) => k.mediaKind === kind);
      return total ? [{ kind, label, bytes: total.liveBytes }] : [];
    }),
  );
  /** The chosen type, unless a cleanup removed the last of it. */
  const kind = createMemo(() => (legend().some((k) => k.kind === picked()) ? picked() : null));

  const all = createMemo<Row[]>(() => {
    const dms = new Map(props.dms.flatMap((d) => [[d.channel, d] as const, ...(d.participant ? [[d.participant, d] as const] : [])]));
    return stored().map((row) => {
      const isDM = row.channelType === 'dm';
      // The server names a DM by the other person.
      const dm = isDM ? dms.get(row.channel) : undefined;
      return {
        uuid: row.channelUuid,
        dm: isDM,
        name: isDM ? (dm ? (dm.participant ?? dm.participants.join(', ')) : row.channel) : channelLabelOf(props.channels, row.channel),
        channel: dm?.channel ?? row.channel,
        bytes: row.liveBytes,
        files: row.attachmentCount,
        kinds: row.mediaKinds,
        keep: row.effectiveRetention ? retentionLabel(row.effectiveRetention) : '',
        canPrune: row.canPrune,
      };
    });
  });
  const ofKind = createMemo<Row[]>(() => {
    const only = kind();
    const rows = only
      ? all().flatMap((row) => {
          const part = row.kinds.find((k) => k.mediaKind === only);
          return part ? [{ ...row, kinds: [part], bytes: part.liveBytes, files: part.attachmentCount }] : [];
        })
      : [...all()];
    return rows.sort((a, b) => b.bytes - a.bytes || a.name.localeCompare(b.name));
  });
  const rows = createMemo(() => {
    const q = query().trim().replace(/^[#@]/, '').toLowerCase();
    return q ? ofKind().filter((row) => row.name.toLowerCase().includes(q)) : ofKind();
  });
  const largest = () => ofKind()[0]?.bytes || 1;

  const cleanable = createMemo(() => all().filter((row) => row.canPrune).map((row) => ({ uuid: row.uuid, label: titleOf(row) })));
  const canPruneFort = () => summary()?.canPruneFort === true;
  /** Without files there is nothing to clean up or find. */
  const hasFiles = () => stored().length > 0;
  const hasMenus = () => mayKeep() || cleanable().length > 0;

  return (
    <>
      <div class="sf-main__header sf-storage__header">
        <span class="sf-main__channel-name">Storage</span>
        <Show when={hasFiles() && (canPruneFort() || cleanable().length > 0)}>
          <void-spacer />
          <void-button
            size="sm"
            variant="outline"
            ref={voidEvents('void-button', { 'void-click': () => setCleanUp(canPruneFort() ? '' : cleanable()[0]!.uuid) })}
          >
            Clean up…
          </void-button>
        </Show>
      </div>
      <void-divider />
      <div class="sf-stats sf-storage" role="region" aria-label="Attachment storage" tabindex="0">
        <div class="sf-storage__content">
          <Problem text={error()} />
          <Show when={error()}>
            <void-button
              class="sf-settings__choice"
              size="sm"
              variant="outline"
              ref={voidEvents('void-button', { 'void-click': () => void load() })}
            >
              Try again
            </void-button>
          </Show>

          <Show when={summary()}>
            {(sum) => (
              <void-card class="sf-storage__summary" data-part="summary">
                <void-card-body>
                  <div class="sf-storage__total">
                    <strong class="sf-storage__size">{formatBytes(sum().totalLiveBytes ?? 0)}</strong>
                    <span class="sf-muted">{filesText(sum().totalAttachmentCount)}</span>
                  </div>
                  <Show when={legend().length > 0}>
                    <KindBar class="sf-storage__bar--total" kinds={sum().totalMediaKinds} />
                    <div class="sf-storage__legend" role="group" aria-label="File types">
                      <For each={legend()} keyed={(k) => k.kind}>
                        {(k) => (
                          <button
                            type="button"
                            class="sf-storage__kind"
                            aria-pressed={kind() === k().kind ? 'true' : 'false'}
                            onClick={() => {
                              setPicked(kind() === k().kind ? null : k().kind);
                              setShown(SHOWN);
                            }}
                          >
                            <span class={`sf-storage__dot sf-storage__color--${k().kind}`} aria-hidden="true" />
                            <span>{k().label}</span> <strong>{formatBytes(k().bytes)}</strong>
                          </button>
                        )}
                      </For>
                    </div>
                  </Show>
                </void-card-body>
                <Show when={sum().fortEffectiveRetention}>
                  {(fort) => (
                    <void-card-footer class="sf-storage__keep">
                      <span>Keep files</span> <strong>{retentionLabel(fort())}</strong>
                      <Show when={mayKeep()}>
                        <void-spacer />
                        <void-button
                          size="sm"
                          variant="outline"
                          ref={voidEvents('void-button', { 'void-click': () => setKeep({ channelUuid: '', name: 'all of Chat' }) })}
                        >
                          Change…
                        </void-button>
                      </Show>
                    </void-card-footer>
                  )}
                </Show>
              </void-card>
            )}
          </Show>

          <Show when={summary()}>
            <section class="sf-storage__channels" data-part="channels">
              <div class="sf-storage__find">
                <h2 class="sf-storage__heading">Channels and DMs</h2>
                <Show when={hasFiles()}>
                  <void-input
                    type="search"
                    aria-label="Search"
                    placeholder="Search"
                    value={query()}
                    ref={voidEvents('void-input', {
                      'void-input': (e) => {
                        setQuery(e.detail.value);
                        setShown(SHOWN);
                      },
                    })}
                  />
                </Show>
              </div>
              <Show
                when={rows().length > 0}
                fallback={
                  <Show when={!loading()}>
                    <div class="sf-storage__empty sf-muted" role="status">
                      {all().length === 0 ? 'No stored files yet.' : 'No channels match this filter.'}
                    </div>
                  </Show>
                }
              >
                <div class={`sf-storage__table${hasMenus() ? ' sf-storage__table--menus' : ''}`} role="table" aria-label="Channels and DMs">
                  <div class="sf-storage__head sf-muted" role="row">
                    <span role="columnheader">Name</span>
                    <span role="columnheader">
                      <span class="sf-visually-hidden">File types</span>
                    </span>
                    <span class="sf-storage__number" role="columnheader">Size</span>
                    <span class="sf-storage__number" role="columnheader">Files</span>
                    <span role="columnheader">Keep files</span>
                    <Show when={hasMenus()}>
                      <span role="columnheader">
                        <span class="sf-visually-hidden">Actions</span>
                      </span>
                    </Show>
                  </div>
                  <For each={rows().slice(0, shown())} keyed={(r) => r.uuid}>
                    {(row) => (
                      <div class="sf-storage__row" role="row">
                        <span class="sf-storage__name" role="cell">
                          <Show when={row().dm} fallback={<span class="sf-storage__hash" aria-hidden="true">#</span>}>
                            <void-avatar color="auto" color-key={row().name} initials={initialsFor(row().name)} alt={row().name} size="sm" aria-hidden="true" />
                          </Show>
                          <a
                            title={row().name}
                            href={navUrl({ view: 'channel', channel: row().channel }, window.location)}
                            onClick={(e) => {
                              // Leave "open in a new tab" to the browser.
                              if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
                              e.preventDefault();
                              props.onSelectChannel(row().channel);
                            }}
                          >
                            {row().name}
                          </a>
                        </span>
                        <span class="sf-storage__usage" role="cell">
                          <KindBar kinds={row().kinds} width={(row().bytes / largest()) * 100} />
                        </span>
                        <span class="sf-storage__bytes sf-storage__number" role="cell">{formatBytes(row().bytes)}</span>
                        <span class="sf-storage__files sf-storage__number" role="cell">
                          <span class="sf-storage__wide">{row().files.toLocaleString()}</span>
                          <span class="sf-storage__narrow">{filesText(row().files)}</span>
                        </span>
                        <span class="sf-storage__time" role="cell">
                          <span class="sf-storage__wide">{row().keep}</span>
                          <Show when={row().keep}>
                            <span class="sf-storage__narrow">{`Keep ${row().keep.toLowerCase()}`}</span>
                          </Show>
                        </span>
                        <Show when={hasMenus()}>
                          <span class="sf-storage__menu-cell" role="cell">
                            <Show when={row().canPrune || mayKeep()}>
                              <RowMenu
                                name={titleOf(row())}
                                onCleanUp={row().canPrune ? () => setCleanUp(row().uuid) : undefined}
                                onKeep={mayKeep() ? () => setKeep({ channelUuid: row().uuid, name: titleOf(row()) }) : undefined}
                              />
                            </Show>
                          </span>
                        </Show>
                      </div>
                    )}
                  </For>
                </div>
              </Show>
              <Show when={rows().length > shown()}>
                <void-button
                  class="sf-settings__choice"
                  size="sm"
                  variant="ghost"
                  ref={voidEvents('void-button', { 'void-click': () => setShown(shown() + SHOWN) })}
                >
                  Show more
                </void-button>
              </Show>
            </section>
          </Show>
          <Show when={loading() && rows().length === 0}>
            <div class="sf-muted" role="status">Loading storage usage…</div>
          </Show>
        </div>
      </div>

      <StoragePrune
        channelUuid={cleanUp()}
        channels={cleanable()}
        canPruneFort={canPruneFort()}
        onClose={() => setCleanUp(null)}
        onRemoved={() => {
          void load();
          props.onRemoved();
        }}
      />
      <StorageRetention target={keep()} onClose={() => setKeep(null)} onSaved={() => void load()} />
    </>
  );
}
