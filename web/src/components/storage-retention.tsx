// SPDX-License-Identifier: Apache-2.0
import { For, Show, createEffect, createSignal, onCleanup } from 'solid-js';
import {
  attachmentStorageErrorCode,
  type AttachmentRetention,
  type AttachmentRetentionChange,
  type AttachmentRetentionMode,
  type AttachmentStorageScope,
} from '@workfort/sharkfin-client';
import { getClient } from '../client';
import { TTL_UNITS, describeRetention, describeTtl, joinTtl, removes, splitTtl, storageFailure, type TtlUnit } from '../lib/storage';
import { voidEvents } from '../lib/void-events';
import { ChannelPicker, type ChannelChoice } from './channel-picker';
import { ConfirmDialog, Problem, type Confirmation } from './settings-parts';

const FORT_WARNING =
  "This reaches every channel that follows the server's policy, including direct messages and private channels that you can't read.";

interface StorageRetentionProps {
  choices: ChannelChoice[];
  /** The channel to show; a new object selects it again. */
  channel: { choice: ChannelChoice } | null;
  /** The server's policy, which the page has read to find out whether to show this. */
  initial: AttachmentRetention;
}

/** How long attachments are kept: on the whole server, and in single channels that differ. */
export function StorageRetention(props: StorageRetentionProps) {
  const [scopeKind, setScopeKind] = createSignal<'fort' | 'channel'>('fort');
  const [channel, setChannel] = createSignal<ChannelChoice | null>(null);
  const [current, setCurrent] = createSignal<AttachmentRetention | null>(null);
  const [mode, setMode] = createSignal<AttachmentRetentionMode>('disabled');
  const [amount, setAmount] = createSignal('90');
  const [unit, setUnit] = createSignal<TtlUnit>('days');
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const [status, setStatus] = createSignal('');
  const [asked, setAsked] = createSignal<Confirmation | null>(null);

  // Counts the scopes shown: an answer about an earlier one is dropped.
  let session = 0;
  onCleanup(() => {
    session = -1;
  });

  function show(next: AttachmentRetention) {
    setCurrent(next);
    setMode(next.policy.mode);
    const ttl = splitTtl(next.policy.ttlSeconds ?? 90 * 86_400);
    setAmount(String(ttl.amount));
    setUnit(ttl.unit);
  }
  createEffect(
    () => props.initial,
    (first) => {
      if (scopeKind() === 'fort' && !current()) show(first);
    },
  );

  async function load(scope: AttachmentStorageScope | null, note = '') {
    const mine = ++session;
    setCurrent(null);
    setAsked(null);
    setStatus('');
    setError(note);
    setBusy(false);
    if (!scope) return;
    try {
      const next = await getClient().attachmentRetention(scope);
      if (mine === session) show(next);
    } catch (err) {
      if (mine === session) setError(storageFailure(err, 'The policy could not be loaded.'));
    }
  }
  const channelScope = (c: ChannelChoice | null): AttachmentStorageScope | null =>
    c ? { kind: 'channel', channelUuid: c.uuid } : null;

  createEffect(
    () => props.channel,
    (next) => {
      if (!next) return;
      setScopeKind('channel');
      setChannel(next.choice);
      void load(channelScope(next.choice));
    },
  );

  const scope = (): AttachmentStorageScope | null => (scopeKind() === 'fort' ? { kind: 'fort' } : channelScope(channel()));
  const ttl = () => joinTtl(amount(), unit());
  const ttlProblem = () => (mode() === 'ttl' && ttl() === null ? 'Enter a whole number, for at most 100 years.' : '');

  function change(cur: AttachmentRetention): AttachmentRetentionChange | null {
    const expectedRevision = cur.policy.revision;
    const seconds = ttl();
    if (mode() === 'disabled') return { mode: 'disabled', expectedRevision };
    if (mode() === 'ttl') return seconds === null ? null : { mode: 'ttl', ttlSeconds: seconds, expectedRevision };
    if (mode() === 'inherit' && cur.fortPolicy) {
      return { mode: 'inherit', expectedRevision, expectedFortRevision: cur.fortPolicy.revision };
    }
    return null;
  }
  const differs = (cur: AttachmentRetention) =>
    mode() !== cur.policy.mode || (mode() === 'ttl' && ttl() !== cur.policy.ttlSeconds);
  const ready = () => {
    const cur = current();
    return !!cur && !busy() && !!scope() && differs(cur) && !!change(cur);
  };

  /** Saves, and throws what to show in the dialog that asked, if any. */
  async function save(where: AttachmentStorageScope, next: AttachmentRetentionChange) {
    const mine = session;
    setBusy(true);
    setError('');
    setStatus('');
    try {
      const saved = await getClient().setAttachmentRetention(where, next);
      if (mine !== session) return;
      show(saved);
      setStatus('Saved.');
    } catch (err) {
      if (mine !== session) return;
      const text = storageFailure(err, 'The policy could not be saved.');
      if (attachmentStorageErrorCode(err) === 'REVISION_CONFLICT') {
        await load(where, text);
        return;
      }
      setError(text);
    } finally {
      if (mine === session) setBusy(false);
    }
  }

  function submit() {
    const cur = current();
    const where = scope();
    const next = cur && change(cur);
    if (!ready() || !cur || !where || !next) return;
    const starts = next.mode === 'ttl' || (next.mode === 'inherit' && removes(cur.fortPolicy));
    if (!starts) {
      void save(where, next);
      return;
    }
    const after = next.mode === 'ttl' ? describeTtl(next.ttlSeconds) : cur.fortPolicy?.ttlSeconds ? describeTtl(cur.fortPolicy.ttlSeconds) : 'a time';
    const place = where.kind === 'fort' ? 'on the server' : `in ${channel()?.label}`;
    setAsked({
      title: 'Remove attachments automatically?',
      text:
        `Attachments ${place} are removed ${after} after they were sent, also those that are that old now. Messages and ` +
        `their text stay. Removed files can't be brought back.${where.kind === 'fort' ? ` ${FORT_WARNING}` : ''}`,
      action: 'Turn on',
      run: () => save(where, next),
    });
  }

  const modes = (): { value: AttachmentRetentionMode; label: string }[] => [
    ...(scopeKind() === 'channel' ? [{ value: 'inherit' as const, label: "Follow the server's policy" }] : []),
    { value: 'disabled', label: 'Keep attachments' },
    { value: 'ttl', label: 'Remove after a time' },
    ...(current()?.policy.mode === 'unspecified' ? [{ value: 'unspecified' as const, label: 'Unknown' }] : []),
  ];

  return (
    <void-card variant="bordered" class="sf-storage__card" data-part="retention">
      <void-card-header>
        <void-card-title>Retention</void-card-title>
      </void-card-header>
      <void-card-body>
        <void-stack gap="inside">
          <p class="sf-storage__text">
            Removes old attachments automatically, as a cleanup does. Off unless you turn it on. A channel's own policy wins over
            the server's.
          </p>
          <void-segmented-control
            size="sm"
            aria-label="Whose policy"
            value={scopeKind()}
            ref={voidEvents('void-segmented-control', {
              'void-change': (e) => {
                const kind = e.detail.value === 'channel' ? 'channel' : 'fort';
                setScopeKind(kind);
                void load(kind === 'fort' ? { kind } : channelScope(channel()));
              },
            })}
          >
            <void-segmented-control-item value="fort">Whole server</void-segmented-control-item>
            <void-segmented-control-item value="channel">One channel</void-segmented-control-item>
          </void-segmented-control>
          <Show when={scopeKind() === 'channel'}>
            <ChannelPicker
              label="Channel with its own policy"
              choices={props.choices}
              value={channel()}
              onChange={(c) => {
                setChannel(c);
                void load(channelScope(c));
              }}
            />
          </Show>
          <Problem text={error()} />
          <Show when={scope() && !current() && !error()}>
            <void-skeleton shape="text" />
          </Show>
          <Show when={current()}>
            {(cur) => (
              <>
                <div class="sf-storage__now">
                  <strong>Now:</strong> {describeRetention(cur().effective)}
                  <Show when={scopeKind() === 'channel'}>
                    {' '}
                    <span class="sf-muted">{cur().effective.source === 'channel' ? "The channel's own policy." : "From the server's policy."}</span>
                  </Show>
                </div>
                <Show when={cur().fortPolicy}>
                  {(fort) => <div class="sf-muted">{`Server's policy: ${describeRetention(fort())}`}</div>}
                </Show>
                <div class="sf-storage__fields">
                  <void-field label="Policy">
                    <void-select
                      size="sm"
                      aria-label="Policy"
                      value={mode()}
                      ref={voidEvents('void-select', {
                        'void-change': (e) => {
                          setMode(e.detail.value as AttachmentRetentionMode);
                          setStatus('');
                        },
                      })}
                    >
                      <select value={mode()} disabled={busy()}>
                        <For each={modes()} keyed={(m) => m.value}>
                          {(m) => <option value={m().value} disabled={m().value === 'unspecified'}>{m().label}</option>}
                        </For>
                      </select>
                    </void-select>
                  </void-field>
                  <Show when={mode() === 'ttl'}>
                    <void-field label="Remove after" error={ttlProblem()}>
                      <void-input
                        size="sm"
                        inputmode="numeric"
                        aria-label="Remove after"
                        value={amount()}
                        ref={voidEvents('void-input', {
                          'void-input': (e) => {
                            setAmount(e.detail.value);
                            setStatus('');
                          },
                        })}
                      />
                    </void-field>
                    <void-field label="Unit">
                      <void-select
                        size="sm"
                        aria-label="Unit"
                        value={unit()}
                        ref={voidEvents('void-select', { 'void-change': (e) => setUnit(e.detail.value as TtlUnit) })}
                      >
                        <select value={unit()}>
                          <For each={TTL_UNITS}>{(u) => <option value={u}>{u[0]!.toUpperCase() + u.slice(1)}</option>}</For>
                        </select>
                      </void-select>
                    </void-field>
                  </Show>
                </div>
                <Show when={scopeKind() === 'fort' && mode() === 'ttl'}>
                  <void-alert color="warning">
                    <void-alert-description>{FORT_WARNING}</void-alert-description>
                  </void-alert>
                </Show>
                <void-button
                  class="sf-settings__choice"
                  size="sm"
                  variant="filled"
                  disabled={!ready() || undefined}
                  ref={voidEvents('void-button', { 'void-click': submit })}
                >
                  {busy() ? 'Saving…' : 'Save policy'}
                </void-button>
              </>
            )}
          </Show>
          <div role="status">
            <Show when={status()}>
              <void-alert color="success">
                <void-alert-description>{status()}</void-alert-description>
              </void-alert>
            </Show>
          </div>
        </void-stack>
        <ConfirmDialog asked={asked()} onClose={() => setAsked(null)} />
      </void-card-body>
    </void-card>
  );
}
