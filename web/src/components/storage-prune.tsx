// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createSignal, onCleanup } from 'solid-js';
import {
  attachmentStorageErrorCode,
  type AttachmentMediaKind,
  type AttachmentPrunePreview,
  type AttachmentStorageScope,
} from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { formatBytes } from '../lib/models';
import { MEDIA_KINDS, storageFailure } from '../lib/storage';
import { voidEvents } from '../lib/void-events';
import { newId } from '../stores/outbox';
import { ChannelPicker, type ChannelChoice } from './channel-picker';
import { Problem } from './settings-parts';

const DAY_MS = 86_400_000;
const MB = 1_000_000;

/** The preview on show, with the key every try of running it uses. */
interface Previewed {
  preview: AttachmentPrunePreview;
  key: string;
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
  const [days, setDays] = createSignal('90');
  const [minMb, setMinMb] = createSignal('');
  const [kinds, setKinds] = createSignal<AttachmentMediaKind[]>([]);
  const [previewed, setPreviewed] = createSignal<Previewed | null>(null);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const [done, setDone] = createSignal('');
  const [understood, setUnderstood] = createSignal(false);

  // Counts changes of the form: the answer to an earlier one is dropped.
  let session = 0;
  onCleanup(() => {
    session = -1;
  });
  /** What was previewed no longer is what the form says. */
  function changed() {
    session++;
    setPreviewed(null);
    setUnderstood(false);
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
    Number.isSafeInteger(minBytes()) && minBytes() >= 0 ? '' : 'Enter a size in MB.';
  /** Undefined for any age, null when what was typed isn't one. */
  const cutoff = (): string | undefined | null => {
    if (days().trim() === '') return undefined;
    const n = Number(days());
    return n >= 0 && n <= 36_500 ? new Date(Date.now() - n * DAY_MS).toISOString() : null;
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
    changed();
    const mine = session;
    setBusy(true);
    try {
      const next = await getClient().previewAttachmentPrune(where, {
        ...(olderThan ? { olderThan } : {}),
        ...(minBytes() ? { minSizeBytes: minBytes() } : {}),
        ...(kinds().length > 0 ? { mediaKinds: kinds() } : {}),
      });
      if (mine === session) setPreviewed({ preview: next, key: newId() });
    } catch (err) {
      if (mine !== session) return;
      if (where.kind === 'fort' && attachmentStorageErrorCode(err) === 'PERMISSION_DENIED') {
        setFortDenied(true);
        setScopeKind('channel');
        setError('You can only clean up single channels.');
        return;
      }
      setError(storageFailure(err, 'The preview could not be loaded.'));
    } finally {
      if (mine === session) setBusy(false);
    }
  }

  async function remove({ preview: p, key }: Previewed) {
    const token = p.previewToken;
    if (!token || !understood() || busy()) return;
    const mine = session;
    setBusy(true);
    setError('');
    try {
      const result = await getClient().pruneAttachments(token, key);
      props.onRemoved();
      if (mine !== session) return;
      setPreviewed(null);
      setDone(`Removed ${result.removedCount.toLocaleString()} attachments. Background cleanup will reclaim space.`);
    } catch (err) {
      if (mine !== session) return;
      // Refused: this preview is used up. Without an answer it may have run, and the key makes a retry safe: it stays.
      if (attachmentStorageErrorCode(err)) setPreviewed(null);
      setError(storageFailure(err, 'No answer from the server. Try again.'));
    } finally {
      if (mine === session) setBusy(false);
    }
  }

  return (
    <void-card variant="bordered" class="sf-storage__card" data-part="prune">
      <void-card-header>
        <void-card-title>Clean up attachments</void-card-title>
      </void-card-header>
      <void-card-body>
        <void-stack gap="inside">
          <void-field label="Scope">
            <void-select
              size="sm"
              aria-label="Scope"
              value={scopeKind()}
              ref={voidEvents('void-select', {
                'void-change': (e) => {
                  changed();
                  setScopeKind(e.detail.value === 'fort' ? 'fort' : 'channel');
                },
              })}
            >
              <select value={scopeKind()}>
                <option value="channel">Single channel</option>
                <Show when={!fortDenied()}>
                  <option value="fort">All readable channels</option>
                </Show>
              </select>
            </void-select>
          </void-field>
          <Show when={scopeKind() === 'channel'}>
            <ChannelPicker
              label="Channel"
              choices={props.choices}
              value={channel()}
              onChange={(c) => {
                changed();
                setChannel(c);
              }}
            />
          </Show>
          <div class="sf-storage__fields">
            <void-field label="Older than (days)" error={cutoff() === null ? 'Enter a number of days.' : ''}>
              <void-input
                size="sm"
                inputmode="numeric"
                aria-label="Older than (days)"
                value={days()}
                ref={voidEvents('void-input', {
                  'void-input': (e) => {
                    changed();
                    setDays(e.detail.value);
                  },
                })}
              />
            </void-field>
            <void-field label="Minimum size (MB)" error={sizeProblem()}>
              <void-input
                size="sm"
                inputmode="decimal"
                aria-label="Minimum size (MB)"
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
          <div role="group" aria-label="File types" class="sf-storage__kinds">
            <span class="sf-storage__text">File types</span>
            <void-checkbox
              size="sm"
              checked={kinds().length === 0 || undefined}
              disabled={kinds().length === 0 || undefined}
              ref={voidEvents('void-checkbox', {
                'void-change': () => {
                  changed();
                  setKinds([]);
                },
              })}
            >
              All types
            </void-checkbox>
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
          <void-button
            class="sf-settings__choice"
            size="sm"
            variant="outline"
            disabled={!ready() || undefined}
            ref={voidEvents('void-button', { 'void-click': () => void preview() })}
          >
            Preview cleanup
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
              <div class="sf-storage__preview" role="region" aria-label="Cleanup preview">
                <h4 class="sf-settings__section-title">Cleanup preview</h4>
                <Show
                  when={p().preview.matchingCount > 0}
                  fallback={<div class="sf-storage__text">No attachments match these filters.</div>}
                >
                  <dl class="sf-storage__facts">
                    <dt>Attachments to remove</dt>
                    <dd>{p().preview.matchingCount.toLocaleString()}</dd>
                    <Show when={p().preview.estimatedReclaimableBytes != null}>
                      <dt>Estimated reclaimable</dt>
                      <dd>{formatBytes(p().preview.estimatedReclaimableBytes!)}</dd>
                    </Show>
                  </dl>
                </Show>
                <Show when={p().preview.excludedCount > 0}>
                  <div class="sf-muted">{`Kept (pinned, held or shared): ${p().preview.excludedCount.toLocaleString()}`}</div>
                </Show>
                <Show when={p().preview.limited}>
                  <div class="sf-muted">Only the oldest matches are included.</div>
                </Show>
                <Show when={p().preview.previewToken}>
                  <div class="sf-storage__text">
                    {'Messages stay in chat with an "[attachment removed]" marker. Free space updates after background cleanup.'}
                  </div>
                  <void-checkbox
                    size="sm"
                    checked={understood() || undefined}
                    ref={voidEvents('void-checkbox', { 'void-change': (e) => setUnderstood(e.detail.checked) })}
                  >
                    I understand these attachments cannot be restored.
                  </void-checkbox>
                  <div class="sf-storage__actions">
                    <void-button
                      size="sm"
                      variant="filled"
                      color="error"
                      disabled={!understood() || busy() || undefined}
                      ref={voidEvents('void-button', { 'void-click': () => void remove(p()) })}
                    >
                      Remove attachments
                    </void-button>
                    <void-button size="sm" variant="ghost" ref={voidEvents('void-button', { 'void-click': changed })}>
                      Cancel
                    </void-button>
                  </div>
                </Show>
              </div>
            )}
          </Show>
        </void-stack>
      </void-card-body>
    </void-card>
  );
}
