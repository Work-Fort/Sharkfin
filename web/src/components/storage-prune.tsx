// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createSignal, onCleanup } from 'solid-js';
import { attachmentStorageErrorCode, type AttachmentMediaKind, type AttachmentPrunePreview } from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { formatBytes } from '../lib/models';
import { MEDIA_KINDS, filesText, storageFailure } from '../lib/storage';
import { voidEvents } from '../lib/void-events';
import { newId } from '../stores/outbox';
import { Problem } from './settings-parts';

const DAY_MS = 86_400_000;
const MAX_DAYS = 36_500;
const MB = 1_000_000;
/** How long after a change the files are counted. */
const COUNT_DELAY_MS = 300;
/** The value for all channels: no channel has it as its UUID. */
const ALL = 'all';

/** The preview on show, with the key every try of running it uses. */
interface Previewed {
  preview: AttachmentPrunePreview;
  key: string;
}

interface StoragePruneProps {
  /** Where to start: "" for all channels, null while the dialog is closed. */
  channelUuid: string | null;
  /** The channels one may clean up. */
  channels: { uuid: string; label: string }[];
  canPruneFort: boolean;
  onClose: () => void;
  onRemoved: () => void;
}

/** Removes files. Each change of the form makes a preview, which changes nothing; the red button runs the latest. */
export function StoragePrune(props: StoragePruneProps) {
  const [where, setWhere] = createSignal(ALL);
  const [kinds, setKinds] = createSignal<AttachmentMediaKind[]>([]);
  const [days, setDays] = createSignal<number | null>(90);
  const [minMb, setMinMb] = createSignal<number | null>(null);
  const [previewed, setPreviewed] = createSignal<Previewed | null>(null);
  const [removing, setRemoving] = createSignal(false);
  const [error, setError] = createSignal('');

  // Counts changes of the form: the answer to an earlier one is dropped.
  let session = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;
  function forget() {
    session++;
    clearTimeout(timer);
    setPreviewed(null);
    setRemoving(false);
    setError('');
  }
  function changed(delay = COUNT_DELAY_MS) {
    forget();
    timer = setTimeout(() => void count(), delay);
  }
  onCleanup(() => {
    session = -1;
    clearTimeout(timer);
  });

  createEffect(
    () => props.channelUuid,
    (channelUuid) => {
      if (channelUuid === null) {
        forget();
        return;
      }
      setWhere(channelUuid || ALL);
      setKinds([]);
      setDays(90);
      setMinMb(null);
      changed(0);
    },
  );

  let types: (HTMLElement & { value: string[] }) | undefined;
  createEffect(kinds, (value) => {
    if (types) types.value = value;
  });

  const minBytes = () => Math.round((minMb() ?? 0) * MB);
  const sizeProblem = () => (Number.isSafeInteger(minBytes()) && minBytes() >= 0 ? '' : 'Enter a size in MB.');
  const daysProblem = () => ((days() ?? 0) >= 0 && (days() ?? 0) <= MAX_DAYS ? '' : 'Enter a number of days.');
  const valid = () => !sizeProblem() && !daysProblem();

  async function count() {
    if (!valid()) return;
    const mine = session;
    const age = days();
    try {
      const preview = await getClient().previewAttachmentPrune(
        where() === ALL ? { kind: 'fort' } : { kind: 'channel', channelUuid: where() },
        {
          ...(age === null ? {} : { olderThan: new Date(Date.now() - age * DAY_MS).toISOString() }),
          ...(minBytes() ? { minSizeBytes: minBytes() } : {}),
          ...(kinds().length > 0 ? { mediaKinds: kinds() } : {}),
        },
      );
      if (mine === session) setPreviewed({ preview, key: newId() });
    } catch (err) {
      if (mine === session) setError(storageFailure(err, 'The files could not be counted.'));
    }
  }

  const matching = () => previewed()?.preview.matchingCount ?? 0;
  const ready = () => !removing() && matching() > 0 && !!previewed()?.preview.previewToken;

  async function remove() {
    const run = previewed();
    if (!ready() || !run) return;
    const mine = session;
    setRemoving(true);
    setError('');
    try {
      await getClient().pruneAttachments(run.preview.previewToken!, run.key);
      props.onRemoved();
      if (mine === session) props.onClose();
    } catch (err) {
      if (mine !== session) return;
      // Refused: this preview is used up, so count again. Without an answer it may have run, and the key makes a retry safe: it stays.
      if (attachmentStorageErrorCode(err)) changed(0);
      setRemoving(false);
      setError(storageFailure(err, 'No answer from the server. Try again.'));
    }
  }

  const headline = () => {
    const p = previewed()?.preview;
    if (!p) return 'Checking…';
    if (p.matchingCount === 0) return 'No files match these filters.';
    // Only some may know how much space it frees.
    return [filesText(p.matchingCount), ...(p.estimatedReclaimableBytes == null ? [] : [formatBytes(p.estimatedReclaimableBytes)])].join(', ');
  };

  return (
    <void-dialog
      class="sf-storage-dialog"
      open={props.channelUuid !== null || undefined}
      ref={voidEvents('void-dialog', { 'void-close': (e) => e.target === e.currentTarget && props.onClose() })}
    >
      <void-dialog-title>Clean up files</void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside">
          <div class="sf-storage__fields">
            <void-field label="Where">
              <void-combobox
                value={where()}
                ref={voidEvents('void-combobox', {
                  'void-change': (e) => {
                    setWhere(e.detail.value);
                    changed();
                  },
                })}
              >
                <void-combobox-content>
                  {/* Only while open: there can be thousands. */}
                  <Show when={props.channelUuid !== null}>
                    <Show when={props.canPruneFort}>
                      <void-option value={ALL}>All channels</void-option>
                    </Show>
                    <For each={props.channels} keyed={(c) => c.uuid}>
                      {(c) => <void-option value={c().uuid}>{c().label}</void-option>}
                    </For>
                  </Show>
                </void-combobox-content>
              </void-combobox>
            </void-field>
            <void-field label="File types">
              <void-multiselect
                class="sf-storage__types"
                placeholder="All types"
                ref={[
                  (el: HTMLElement & { value: string[] }) => (types = el),
                  voidEvents('void-multiselect', {
                    'void-change': (e) => {
                      setKinds(e.detail.value as AttachmentMediaKind[]);
                      changed();
                    },
                  }),
                ]}
              >
                <void-multiselect-content>
                  <For each={MEDIA_KINDS}>{(k) => <void-option value={k.kind}>{k.label}</void-option>}</For>
                </void-multiselect-content>
              </void-multiselect>
            </void-field>
            <void-field label="Older than" error={daysProblem()}>
              <void-number-input
                controls="none"
                unit="days"
                min={0}
                value={days()}
                ref={voidEvents('void-number-input', {
                  'void-input': (e) => {
                    setDays(e.detail.value);
                    changed();
                  },
                })}
              />
            </void-field>
            <void-field label="Larger than" error={sizeProblem()}>
              <void-number-input
                controls="none"
                unit="MB"
                min={0}
                step="any"
                value={minMb()}
                ref={voidEvents('void-number-input', {
                  'void-input': (e) => {
                    setMinMb(e.detail.value);
                    changed();
                  },
                })}
              />
            </void-field>
          </div>
          <Problem text={error()} />
          <div role="status">
            <Show when={valid() && (previewed() || !error())}>
              <div class="sf-storage__count">
                <strong>{headline()}</strong>
                <Show when={matching() > 0}>
                  <span>The messages stay. The files can't be brought back.</span>
                </Show>
                <Show when={(previewed()?.preview.excludedCount ?? 0) > 0}>
                  <span>Pinned, held, or shared files stay.</span>
                </Show>
                <Show when={previewed()?.preview.limited}>
                  <span>Only the oldest matching files are included in this run.</span>
                </Show>
              </div>
            </Show>
          </div>
        </void-stack>
      </void-dialog-body>
      <void-dialog-actions>
        {/* Not the first field, which lists its channels as soon as it has the focus. */}
        <void-button autofocus variant="ghost" ref={voidEvents('void-button', { 'void-click': () => props.onClose() })}>
          Cancel
        </void-button>
        <void-button
          variant="filled"
          color="error"
          disabled={!ready() || undefined}
          ref={voidEvents('void-button', { 'void-click': () => void remove() })}
        >
          {previewed() ? `Remove ${filesText(matching())}` : 'Remove files'}
        </void-button>
      </void-dialog-actions>
    </void-dialog>
  );
}
