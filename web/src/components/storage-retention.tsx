// SPDX-License-Identifier: Apache-2.0
import { Show, createEffect, createMemo, createSignal, onCleanup } from 'solid-js';
import {
  attachmentStorageErrorCode,
  type AttachmentRetention,
  type AttachmentRetentionChange,
  type AttachmentRetentionMode,
  type AttachmentStorageScope,
} from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { daysToSeconds, retentionLabel, secondsToDays, storageFailure } from '../lib/storage';
import { voidEvents } from '../lib/void-events';
import { Problem } from './settings-parts';

interface StorageRetentionProps {
  /** Whose files: channelUuid "" is all of Chat. Null while the dialog is closed. */
  target: { channelUuid: string; name: string } | null;
  onClose: () => void;
  onSaved: () => void;
}

const scopeOf = (channelUuid: string): AttachmentStorageScope =>
  channelUuid ? { kind: 'channel', channelUuid } : { kind: 'fort' };

/** How long files are kept in all of Chat, or in one channel that may differ. */
export function StorageRetention(props: StorageRetentionProps) {
  const [current, setCurrent] = createSignal<AttachmentRetention | null>(null);
  const [mode, setMode] = createSignal<AttachmentRetentionMode>('disabled');
  const [days, setDays] = createSignal<number | null>(90);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  // Kept while the dialog closes.
  const shown = createMemo<StorageRetentionProps['target']>((last) => props.target ?? last ?? null);

  // Counts openings: an answer about an earlier one is dropped.
  let session = 0;
  onCleanup(() => {
    session = -1;
  });

  async function load(channelUuid: string, note = '') {
    const mine = ++session;
    setCurrent(null);
    setError(note);
    setBusy(false);
    try {
      const next = await getClient().attachmentRetention(scopeOf(channelUuid));
      if (mine !== session) return;
      setCurrent(next);
      setMode(next.policy.mode);
      setDays(next.policy.ttlSeconds ? secondsToDays(next.policy.ttlSeconds) : 90);
    } catch (err) {
      if (mine === session) setError(storageFailure(err, 'The policy could not be loaded.'));
    }
  }
  createEffect(
    () => props.target,
    (target) => {
      if (target) void load(target.channelUuid);
      else session++;
    },
  );

  const ttl = () => daysToSeconds(days());
  const ttlProblem = () => (mode() === 'ttl' && ttl() === null ? 'Enter a number of days.' : '');

  /** What to save; null when nothing changed or it can't be saved. */
  function change(): AttachmentRetentionChange | null {
    const cur = current();
    if (!cur || (mode() === cur.policy.mode && (mode() !== 'ttl' || ttl() === cur.policy.ttlSeconds))) return null;
    const expectedRevision = cur.policy.revision;
    const seconds = ttl();
    if (mode() === 'disabled') return { mode: 'disabled', expectedRevision };
    if (mode() === 'ttl' && seconds !== null) return { mode: 'ttl', ttlSeconds: seconds, expectedRevision };
    if (mode() === 'inherit' && cur.fortPolicy) {
      return { mode: 'inherit', expectedRevision, expectedFortRevision: cur.fortPolicy.revision };
    }
    return null;
  }

  async function save() {
    const target = props.target;
    const next = change();
    if (!target || !next || busy()) return;
    const mine = session;
    setBusy(true);
    setError('');
    try {
      await getClient().setAttachmentRetention(scopeOf(target.channelUuid), next);
      props.onSaved();
      if (mine === session) props.onClose();
    } catch (err) {
      if (mine !== session) return;
      const text = storageFailure(err, 'The policy could not be saved.');
      if (attachmentStorageErrorCode(err) === 'REVISION_CONFLICT') {
        await load(target.channelUuid, text);
        return;
      }
      setBusy(false);
      setError(text);
    }
  }

  return (
    <void-dialog
      class="sf-storage-dialog"
      open={props.target !== null || undefined}
      ref={voidEvents('void-dialog', { 'void-close': (e) => e.target === e.currentTarget && props.onClose() })}
    >
      <void-dialog-title>{`Keep files in ${shown()?.name ?? ''}`}</void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside">
          <Problem text={error()} />
          <Show when={current()} fallback={<Show when={!error()}><void-skeleton shape="text" /></Show>}>
            {(cur) => (
              <void-radio-group
                class="sf-storage__choices"
                aria-label={`Keep files in ${shown()?.name ?? ''}`}
                value={mode()}
                ref={voidEvents('void-radio-group', {
                  'void-change': (e) => {
                    // The number field's own changes come by here too.
                    if (e.target === e.currentTarget) setMode(e.detail.value as AttachmentRetentionMode);
                  },
                })}
              >
                <Show when={cur().fortPolicy}>
                  {(fort) => (
                    <void-radio value="inherit">
                      Same as all of Chat <span class="sf-storage__same sf-muted">{retentionLabel(fort())}</span>
                    </void-radio>
                  )}
                </Show>
                <void-radio value="disabled">Forever</void-radio>
                <div class="sf-storage__after">
                  <void-radio value="ttl">Remove after</void-radio>
                  <void-number-input
                    controls="none"
                    label="Remove after (days)"
                    min={0}
                    step="any"
                    value={days()}
                    ref={voidEvents('void-number-input', {
                      'void-input': (e) => {
                        setDays(e.detail.value);
                        setMode('ttl');
                      },
                    })}
                  />
                  <span>days</span>
                </div>
              </void-radio-group>
            )}
          </Show>
          <Problem text={ttlProblem()} />
        </void-stack>
      </void-dialog-body>
      <void-dialog-actions>
        <void-button variant="ghost" ref={voidEvents('void-button', { 'void-click': () => props.onClose() })}>
          Cancel
        </void-button>
        <void-button
          variant="filled"
          color="success"
          disabled={busy() || !change() || undefined}
          ref={voidEvents('void-button', { 'void-click': () => void save() })}
        >
          Save
        </void-button>
      </void-dialog-actions>
    </void-dialog>
  );
}
