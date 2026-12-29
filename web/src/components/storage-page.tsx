// SPDX-License-Identifier: Apache-2.0
import { For, Show, createMemo, createSignal, onCleanup, onSettled } from 'solid-js';
import {
  attachmentStorageErrorCode,
  type AttachmentMediaKind,
  type AttachmentRetention,
  type Channel,
  type ChannelAttachmentStorage,
  type DM,
} from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { channelLabelOf } from '../lib/channel-tree';
import { formatBytes } from '../lib/models';
import { navUrl } from '../lib/nav-history';
import { MEDIA_KINDS, kindLabel, storageFailure } from '../lib/storage';
import { voidEvents } from '../lib/void-events';
import { ChannelPicker, type ChannelChoice } from './channel-picker';
import { Problem } from './settings-parts';
import { StoragePrune } from './storage-prune';
import { StorageRetention } from './storage-retention';

const PAGE_SIZE = 50;

interface StoragePageProps {
  channels: Channel[];
  dms: DM[];
  onSelectChannel: (name: string) => void;
  /** Attachments were removed: messages that are loaded still show them. */
  onRemoved: () => void;
}

function Metric(props: { label: string; value: string }) {
  return (
    <span class="sf-storage__metric">
      <span class="sf-muted">{props.label}</span> <strong>{props.value}</strong>
    </span>
  );
}

/** What attachments use in the channels and DMs one can read, and for those who may, cleaning up and retention. */
export function StoragePage(props: StoragePageProps) {
  const [rows, setRows] = createSignal<ChannelAttachmentStorage[]>([]);
  const [next, setNext] = createSignal<string | undefined>(undefined);
  const [loading, setLoading] = createSignal(true);
  const [error, setError] = createSignal('');
  const [kind, setKind] = createSignal<AttachmentMediaKind | ''>('');
  const [only, setOnly] = createSignal<ChannelChoice | null>(null);
  const [incomplete, setIncomplete] = createSignal(false);
  /** By channel UUID; empty for those who may not see estimates. */
  const [estimates, setEstimates] = createSignal<ReadonlyMap<string, number>>(new Map());
  const [retention, setRetention] = createSignal<AttachmentRetention | null>(null);
  const [cleanUp, setCleanUp] = createSignal<{ choice: ChannelChoice } | null>(null);
  const [keep, setKeep] = createSignal<{ choice: ChannelChoice } | null>(null);
  // Not from the filtered rows, so that choosing a filter doesn't take the cleanup away.
  const [mayClean, setMayClean] = createSignal(false);
  /** Every row seen, so that a DM or an archived channel can be found by name. */
  const [seen, setSeen] = createSignal<ReadonlyMap<string, ChannelChoice>>(new Map());
  let page!: HTMLDivElement;

  const label = (row: Pick<ChannelAttachmentStorage, 'channel' | 'channelType'>) => {
    if (row.channelType === 'channel') return `#${channelLabelOf(props.channels, row.channel)}`;
    const dm = props.dms.find((d) => d.channel === row.channel);
    return `@${dm ? (dm.participant ?? dm.participants.join(', ')) : row.channel}`;
  };
  const choiceOf = (row: ChannelAttachmentStorage): ChannelChoice => ({ uuid: row.channelUuid, label: label(row) });
  const choices = createMemo(() => {
    const all = new Map(seen());
    for (const c of props.channels) if (c.uuid) all.set(c.uuid, { uuid: c.uuid, label: `#${channelLabelOf(props.channels, c.name)}` });
    return [...all.values()].sort((a, b) => a.label.localeCompare(b.label));
  });

  // Only the latest request may show its answer.
  let latest = 0;
  onCleanup(() => {
    latest = -1;
  });

  function take(list: ChannelAttachmentStorage[], more: boolean) {
    setRows((prev) => {
      const had = new Set(more ? prev.map((r) => r.channelUuid) : []);
      return more ? [...prev, ...list.filter((r) => !had.has(r.channelUuid))] : list;
    });
    setSeen((prev) => new Map([...prev, ...list.map((r) => [r.channelUuid, choiceOf(r)] as const)]));
    if (list.some((r) => r.canPrune)) setMayClean(true);
  }

  async function load(more = false) {
    const request = ++latest;
    setLoading(true);
    setError('');
    try {
      const answer = await getClient().attachmentStorage({
        pageSize: PAGE_SIZE,
        ...(kind() ? { mediaKinds: [kind() as AttachmentMediaKind] } : {}),
        ...(only() ? { channelUuid: only()!.uuid } : {}),
        ...(more && next() ? { pageToken: next() } : {}),
      });
      if (request !== latest) return;
      take(answer.channels, more);
      setNext(answer.nextPageToken);
    } catch (err) {
      if (request !== latest) return;
      if (more && attachmentStorageErrorCode(err) === 'INVALID_REQUEST') {
        // The list has moved on since its first page.
        void load();
        return;
      }
      if (!more) setRows([]);
      setError(storageFailure(err, 'Storage usage could not be loaded.'));
    } finally {
      if (request === latest) setLoading(false);
    }
  }

  let usageRequests = 0;
  /** The estimates of the largest channels. An addition: the page works without. */
  async function loadUsage() {
    const request = ++usageRequests;
    try {
      const answer = await getClient().storageUsage({ pageSize: 200 });
      if (latest < 0 || request !== usageRequests) return;
      setIncomplete(answer.incomplete);
      setEstimates(
        new Map(answer.buckets.flatMap((b) => (b.estimatedReclaimableBytes == null ? [] : [[b.id, b.estimatedReclaimableBytes] as const]))),
      );
    } catch {
      // The rows are complete without estimates.
    }
  }

  function refresh() {
    void load();
    void loadUsage();
  }
  onSettled(() => {
    refresh();
    getClient()
      .attachmentRetention({ kind: 'fort' })
      .then((r) => latest >= 0 && setRetention(r))
      // Not theirs to see, or an older server.
      .catch(() => {});
  });

  function goTo(part: 'prune' | 'retention') {
    queueMicrotask(() => page.querySelector(`[data-part="${part}"]`)?.scrollIntoView?.({ block: 'start' }));
  }

  return (
    <>
      <div class="sf-main__header">
        <span class="sf-main__channel-name">Chat storage</span>
      </div>
      <void-divider />
      <div ref={page} class="sf-stats sf-storage" role="region" aria-label="Attachment storage" tabindex="0">
        <div class="sf-stats__content">
          <p class="sf-storage__text sf-muted">Review attachment storage and clean up old files.</p>

          <void-card variant="bordered" class="sf-storage__card" data-part="breakdown">
            <void-card-header>
              <void-card-title>Storage by channel</void-card-title>
            </void-card-header>
            <void-card-body>
              <void-stack gap="inside">
                <div class="sf-storage__fields">
                  <ChannelPicker
                    label="Channel"
                    choices={choices()}
                    value={only()}
                    onChange={(c) => {
                      setOnly(c);
                      queueMicrotask(() => void load());
                    }}
                  />
                  <void-field label="File types">
                    <void-select
                      size="sm"
                      aria-label="File types"
                      value={kind()}
                      ref={voidEvents('void-select', {
                        'void-change': (e) => {
                          setKind(e.detail.value as AttachmentMediaKind | '');
                          queueMicrotask(() => void load());
                        },
                      })}
                    >
                      <select value={kind()}>
                        <option value="">All types</option>
                        <For each={MEDIA_KINDS}>{(k) => <option value={k.kind}>{k.label}</option>}</For>
                      </select>
                    </void-select>
                  </void-field>
                </div>
                <Problem text={error()} />
                <Show when={error()}>
                  <void-button
                    class="sf-settings__choice"
                    size="sm"
                    variant="outline"
                    ref={voidEvents('void-button', { 'void-click': refresh })}
                  >
                    Try again
                  </void-button>
                </Show>
                <Show when={!loading() && !error() && rows().length === 0}>
                  <div class="sf-muted">No stored attachments found.</div>
                </Show>
                <div class="sf-directory__list" role="list" aria-label="Storage by channel">
                  <For each={rows()} keyed={(r) => r.channelUuid}>
                    {(row) => (
                      <div class="sf-directory__row sf-storage__row" role="listitem">
                        <span class="sf-directory__text">
                          <a
                            class="sf-directory__name"
                            href={navUrl({ view: 'channel', channel: row().channel }, window.location)}
                            onClick={(e) => {
                              // Leave "open in a new tab" to the browser.
                              if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
                              e.preventDefault();
                              props.onSelectChannel(row().channel);
                            }}
                          >
                            {label(row())}
                          </a>
                          <span class="sf-storage__kinds">
                            <For each={row().mediaKinds} keyed={(k) => k.mediaKind}>
                              {(k) => (
                                <void-badge size="sm" variant="outline">{`${kindLabel(k().mediaKind)}: ${k().attachmentCount.toLocaleString()}, ${formatBytes(k().liveBytes)}`}</void-badge>
                              )}
                            </For>
                          </span>
                        </span>
                        <span class="sf-directory__actions">
                          <Metric label="Files" value={row().attachmentCount.toLocaleString()} />
                          <Metric label="Live size" value={formatBytes(row().liveBytes)} />
                          <Show when={!kind() && estimates().has(row().channelUuid)}>
                            <Metric label="Reclaimable (est.)" value={formatBytes(estimates().get(row().channelUuid)!)} />
                          </Show>
                          <Show when={row().canPrune}>
                            <void-button
                              size="sm"
                              variant="outline"
                              aria-label={`Clean up ${label(row())}`}
                              ref={voidEvents('void-button', {
                                'void-click': () => {
                                  setCleanUp({ choice: choiceOf(row()) });
                                  goTo('prune');
                                },
                              })}
                            >
                              Clean up
                            </void-button>
                          </Show>
                          <Show when={retention()}>
                            <void-button
                              size="sm"
                              variant="outline"
                              aria-label={`Retention of ${label(row())}`}
                              ref={voidEvents('void-button', {
                                'void-click': () => {
                                  setKeep({ choice: choiceOf(row()) });
                                  goTo('retention');
                                },
                              })}
                            >
                              Retention
                            </void-button>
                          </Show>
                        </span>
                      </div>
                    )}
                  </For>
                </div>
                <Show when={loading()}>
                  <div class="sf-muted" role="status">Loading storage usage…</div>
                </Show>
                <Show when={next() && !loading()}>
                  <void-button
                    class="sf-settings__choice"
                    size="sm"
                    variant="ghost"
                    ref={voidEvents('void-button', { 'void-click': () => void load(true) })}
                  >
                    Show more
                  </void-button>
                </Show>
                <Show when={incomplete()}>
                  <div class="sf-muted">Some sizes are still being measured.</div>
                </Show>
              </void-stack>
            </void-card-body>
          </void-card>

          <Show when={mayClean()}>
            <StoragePrune
              choices={choices()}
              channel={cleanUp()}
              onRemoved={() => {
                refresh();
                props.onRemoved();
              }}
            />
          </Show>
          <Show when={retention()}>
            {(r) => <StorageRetention choices={choices()} channel={keep()} initial={r()} />}
          </Show>
        </div>
      </div>
    </>
  );
}
