// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createSignal, onCleanup } from 'solid-js';
import {
  attachmentStorageErrorCode,
  type AttachmentMediaKind,
  type AttachmentPrunePreview,
  type AttachmentStorageScope,
} from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { formatFullTimestamp } from '../lib/date';
import { formatBytes } from '../lib/models';
import { MEDIA_KINDS, describeFilter, fileCount, storageFailure } from '../lib/storage';
import { voidEvents } from '../lib/void-events';
import { newId } from '../stores/outbox';
import { ChannelPicker, type ChannelChoice } from './channel-picker';
import { ConfirmDialog, Problem, type Confirmation } from './settings-parts';

const DAY_MS = 86_400_000;
const AGES = [
  { value: '', label: 'Any age' },
  { value: '7', label: 'Older than 7 days' },
  { value: '30', label: 'Older than 30 days' },
  { value: '90', label: 'Older than 90 days' },
  { value: '180', label: 'Older than 180 days' },
  { value: '365', label: 'Older than 1 year' },
  { value: 'date', label: 'Before a date' },
];
const MB = 1_000_000;

/** The preview on show, with the key every try of running it uses. */
interface Previewed {
  preview: AttachmentPrunePreview;
  key: string;
  /** Where, for people. */
  place: string;
}

interface StoragePruneProps {
  choices: ChannelChoice[];
  /** The channel to start with; a new object selects it again. */
  channel: { choice: ChannelChoice } | null;
  onRemoved: () => void;
}

/** Removes attachments in two steps: a preview that changes nothing, then a confirmation. */
export function StoragePrune(props: StoragePruneProps) {
  const [scopeKind, setScopeKind] = createSignal<'channel' | 'fort'>('channel');
  const [channel, setChannel] = createSignal<ChannelChoice | null>(null);
  const [fortDenied, setFortDenied] = createSignal(false);
  const [age, setAge] = createSignal('90');
  const [date, setDate] = createSignal('');
  const [minMb, setMinMb] = createSignal('');
  const [kinds, setKinds] = createSignal<AttachmentMediaKind[]>([]);
  const [previewed, setPreviewed] = createSignal<Previewed | null>(null);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const [done, setDone] = createSignal('');
  const [asked, setAsked] = createSignal<Confirmation | null>(null);

  // Counts changes of the form: the answer to an earlier one is dropped.
  let session = 0;
  onCleanup(() => {
    session = -1;
  });
  /** What was previewed no longer is what the form says. */
  function changed() {
    session++;
    setPreviewed(null);
    setAsked(null);
    setBusy(false);
    setError('');
    setDone('');
  }

  createEffect(
    () => props.channel,
    (next) => {
      if (!next) return;
      changed();
      setScopeKind('channel');
      setChannel(next.choice);
    },
  );

  const minBytes = () => (minMb().trim() === '' ? 0 : Math.round(Number(minMb()) * MB));
  const sizeProblem = () =>
    Number.isSafeInteger(minBytes()) && minBytes() >= 0 ? '' : 'Enter a size in MB, such as 25 or 0.5.';
  const cutoff = (): string | undefined | null => {
    if (!age()) return undefined;
    if (age() !== 'date') return new Date(Date.now() - Number(age()) * DAY_MS).toISOString();
    // Midnight where the reader is.
    const day = /^\d{4}-\d{2}-\d{2}$/.test(date()) ? new Date(`${date()}T00:00:00`) : null;
    return day && !Number.isNaN(day.getTime()) ? day.toISOString() : null;
  };
  const scope = (): AttachmentStorageScope | null => {
    if (scopeKind() === 'fort') return { kind: 'fort' };
    const c = channel();
    return c ? { kind: 'channel', channelUuid: c.uuid } : null;
  };
  const ready = () => !busy() && !!scope() && !sizeProblem() && cutoff() !== null;

  async function preview() {
    const where = scope();
    const olderThan = cutoff();
    if (!ready() || !where || olderThan === null) return;
    const place = where.kind === 'fort' ? 'every channel and direct message you can read and clean up' : channel()!.label;
    changed();
    const mine = session;
    setBusy(true);
    try {
      const next = await getClient().previewAttachmentPrune(where, {
        ...(olderThan ? { olderThan } : {}),
        ...(minBytes() ? { minSizeBytes: minBytes() } : {}),
        ...(kinds().length > 0 ? { mediaKinds: kinds() } : {}),
      });
      if (mine === session) setPreviewed({ preview: next, key: newId(), place });
    } catch (err) {
      if (mine !== session) return;
      if (where.kind === 'fort' && attachmentStorageErrorCode(err) === 'PERMISSION_DENIED') {
        setFortDenied(true);
        setScopeKind('channel');
        setError('You may clean up single channels, but not the whole server.');
        return;
      }
      setError(storageFailure(err, 'The preview could not be made.'));
    } finally {
      if (mine === session) setBusy(false);
    }
  }

  function ask({ preview: p, key, place }: Previewed) {
    const token = p.previewToken;
    if (!token) return;
    const mine = session;
    setAsked({
      title: `Remove ${fileCount(p.matchingCount)}?`,
      text:
        `The files in ${place} are removed from their messages for good. The messages and their text stay, with ` +
        `“[attachment removed]” where each file was. This can't be undone.`,
      action: `Remove ${fileCount(p.matchingCount)}`,
      run: async () => {
        try {
          const result = await getClient().pruneAttachments(token, key);
          props.onRemoved();
          if (mine !== session) return;
          setPreviewed(null);
          setError('');
          setDone(
            `Removed ${fileCount(result.removedCount)}. Storage use goes down later, once files that nothing else uses are deleted.` +
              (p.limited ? ' More attachments match: preview again to remove the next ones.' : ''),
          );
        } catch (err) {
          const code = attachmentStorageErrorCode(err);
          if (!code) {
            // It may have run all the same. The key makes a retry safe, so the preview stays.
            throw new Error(`${storageFailure(err, 'No confirmation from the server.')} Trying again is safe: nothing is removed twice.`);
          }
          // Refused: this preview is used up, so the page says so and the dialog closes.
          if (mine !== session) return;
          setPreviewed(null);
          setError(storageFailure(err, 'Nothing was removed.'));
        }
      },
    });
  }

  return (
    <void-card variant="bordered" class="sf-storage__card" data-part="prune">
      <void-card-header>
        <void-card-title>Clean up attachments</void-card-title>
      </void-card-header>
      <void-card-body>
        <void-stack gap="inside">
          <p class="sf-storage__text">
            Removes files from messages and keeps the messages. Files that are pinned, on hold or have a public link stay.
          </p>
          <Show when={!fortDenied()}>
            <void-segmented-control
              size="sm"
              aria-label="Where to clean up"
              value={scopeKind()}
              ref={voidEvents('void-segmented-control', {
                'void-change': (e) => {
                  changed();
                  setScopeKind(e.detail.value === 'fort' ? 'fort' : 'channel');
                },
              })}
            >
              <void-segmented-control-item value="channel">One channel</void-segmented-control-item>
              <void-segmented-control-item value="fort">Whole server</void-segmented-control-item>
            </void-segmented-control>
          </Show>
          <Show
            when={scopeKind() === 'channel'}
            fallback={<div class="sf-muted">Every channel and direct message that you can read and clean up.</div>}
          >
            <ChannelPicker
              label="Channel to clean up"
              choices={props.choices}
              value={channel()}
              onChange={(c) => {
                changed();
                setChannel(c);
              }}
            />
          </Show>
          <div class="sf-storage__fields">
            <void-field label="Age">
              <void-select
                size="sm"
                aria-label="Age"
                value={age()}
                ref={voidEvents('void-select', {
                  'void-change': (e) => {
                    changed();
                    setAge(e.detail.value);
                  },
                })}
              >
                <select value={age()}>
                  <For each={AGES}>{(a) => <option value={a.value}>{a.label}</option>}</For>
                </select>
              </void-select>
            </void-field>
            <Show when={age() === 'date'}>
              <void-field label="Attached before">
                <void-input
                  type="date"
                  size="sm"
                  aria-label="Attached before"
                  value={date()}
                  ref={voidEvents('void-input', {
                    'void-input': (e) => {
                      changed();
                      setDate(e.detail.value);
                    },
                  })}
                />
              </void-field>
            </Show>
            <void-field label="Smallest size (MB)" error={sizeProblem()}>
              <void-input
                size="sm"
                inputmode="decimal"
                aria-label="Smallest size (MB)"
                placeholder="Any size"
                value={minMb()}
                ref={voidEvents('void-input', {
                  'void-input': (e) => {
                    changed();
                    setMinMb(e.detail.value);
                  },
                })}
              />
            </void-field>
          </div>
          <div role="group" aria-label="Kinds of files" class="sf-storage__kinds">
            <For each={MEDIA_KINDS}>
              {(k) => (
                <void-checkbox
                  size="sm"
                  checked={kinds().includes(k.kind) || undefined}
                  ref={voidEvents('void-checkbox', {
                    'void-change': (e) => {
                      changed();
                      const { checked } = e.detail;
                      setKinds((prev) => (checked ? [...prev.filter((x) => x !== k.kind), k.kind] : prev.filter((x) => x !== k.kind)));
                    },
                  })}
                >
                  {k.label}
                </void-checkbox>
              )}
            </For>
          </div>
          <div class="sf-muted">{kinds().length === 0 ? 'No kind chosen: every kind of file.' : 'Only the chosen kinds.'}</div>
          <void-button
            class="sf-settings__choice"
            size="sm"
            variant="outline"
            disabled={!ready() || undefined}
            ref={voidEvents('void-button', { 'void-click': () => void preview() })}
          >
            {busy() ? 'Looking…' : 'Preview'}
          </void-button>
          <Problem text={error()} />
          <div role="status">
            <Show when={done()}>
              <void-alert color="success">
                <void-alert-description>{done()}</void-alert-description>
              </void-alert>
            </Show>
          </div>
          <Show when={previewed()}>
            {(p) => (
              <div class="sf-storage__preview" role="region" aria-label="Preview">
                <h4 class="sf-settings__section-title">
                  {p().preview.matchingCount > 0
                    ? `${fileCount(p().preview.matchingCount)} would be removed`
                    : 'Nothing would be removed'}
                </h4>
                <ul class="sf-storage__facts">
                  <li>{`In ${p().place}`}</li>
                  <For each={describeFilter(p().preview.filter)}>{(line) => <li>{line}</li>}</For>
                  <Show when={p().preview.excludedCount > 0}>
                    <li>{`Not counted: ${fileCount(p().preview.excludedCount)} that match but stay (pinned, on hold or with a public link)`}</li>
                  </Show>
                  <Show when={p().preview.estimatedReclaimableBytes != null && p().preview.matchingCount > 0}>
                    <li>{`Could free about ${formatBytes(p().preview.estimatedReclaimableBytes!)}. An estimate, not a promise`}</li>
                  </Show>
                  <Show when={p().preview.limited}>
                    <li>More match than one cleanup removes: these are the oldest. Preview again afterwards.</li>
                  </Show>
                </ul>
                <Show when={p().preview.previewToken}>
                  <void-alert color="warning">
                    <void-alert-description>
                      Chat history stays, with “[attachment removed]” where each file was. Storage use goes down later, not
                      at once. Download links that were already given out can work until they expire.
                    </void-alert-description>
                  </void-alert>
                  <div class="sf-storage__actions">
                    <void-button
                      size="sm"
                      variant="filled"
                      color="error"
                      ref={voidEvents('void-button', { 'void-click': () => ask(p()) })}
                    >
                      {`Remove ${fileCount(p().preview.matchingCount)}…`}
                    </void-button>
                    <Show when={p().preview.expiresAt}>
                      {(at) => <span class="sf-muted">{`This preview works until ${formatFullTimestamp(at())}.`}</span>}
                    </Show>
                  </div>
                </Show>
              </div>
            )}
          </Show>
        </void-stack>
        <ConfirmDialog asked={asked()} onClose={() => setAsked(null)} />
      </void-card-body>
    </void-card>
  );
}
