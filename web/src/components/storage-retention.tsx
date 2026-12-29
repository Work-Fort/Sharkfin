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
import { daysToSeconds, retentionLabel, secondsToDays, storageFailure } from '../lib/storage';
import { voidEvents } from '../lib/void-events';
import { ChannelPicker, type ChannelChoice } from './channel-picker';
import { Problem } from './settings-parts';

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
  const [days, setDays] = createSignal('90');
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal('');
  const [status, setStatus] = createSignal('');

  // Counts the scopes shown: an answer about an earlier one is dropped.
  let session = 0;
  onCleanup(() => {
    session = -1;
  });

  function show(next: AttachmentRetention) {
    setCurrent(next);
    setMode(next.policy.mode);
    setDays(secondsToDays(next.policy.ttlSeconds ?? 90 * 86_400));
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
  const ttl = () => daysToSeconds(days());
  const ttlProblem = () => (mode() === 'ttl' && ttl() === null ? 'Enter a number of days.' : '');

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

  async function save(where: AttachmentStorageScope, next: AttachmentRetentionChange) {
    const mine = session;
    setBusy(true);
    setError('');
    setStatus('');
    try {
      const saved = await getClient().setAttachmentRetention(where, next);
      if (mine !== session) return;
      show(saved);
      setStatus('Retention policy saved.');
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
    void save(where, next);
  }

  const modes = (): { value: AttachmentRetentionMode; label: string }[] => [
    { value: 'disabled', label: 'Off' },
    ...(scopeKind() === 'channel' ? [{ value: 'inherit' as const, label: 'Inherit Fort default' }] : []),
    { value: 'ttl', label: 'Delete after days' },
    ...(current()?.policy.mode === 'unspecified' ? [{ value: 'unspecified' as const, label: 'Unknown' }] : []),
  ];

  return (
    <void-card variant="bordered" class="sf-storage__card" data-part="retention">
      <void-card-header>
        <void-card-title>Automatic retention</void-card-title>
      </void-card-header>
      <void-card-body>
        <void-stack gap="inside">
          <void-field label="Policy scope">
            <void-select
              size="sm"
              aria-label="Policy scope"
              value={scopeKind()}
              ref={voidEvents('void-select', {
                'void-change': (e) => {
                  const kind = e.detail.value === 'channel' ? 'channel' : 'fort';
                  setScopeKind(kind);
                  void load(kind === 'fort' ? { kind } : channelScope(channel()));
                },
              })}
            >
              <select value={scopeKind()}>
                <option value="fort">Fort default</option>
                <option value="channel">Channel override</option>
              </select>
            </void-select>
          </void-field>
          <Show when={scopeKind() === 'fort'}>
            <div class="sf-storage__text">Applies to every channel and DM that inherits the Fort default.</div>
          </Show>
          <Show when={scopeKind() === 'channel'}>
            <ChannelPicker
              label="Channel"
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
                <Show when={cur().fortPolicy}>
                  {(fort) => <div class="sf-muted">{`Fort default: ${retentionLabel(fort())}`}</div>}
                </Show>
                <div class="sf-storage__fields">
                  <void-field label="Mode">
                    <void-select
                      size="sm"
                      aria-label="Mode"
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
                    <void-field label="Keep attachments for (days)" error={ttlProblem()}>
                      <void-input
                        size="sm"
                        inputmode="numeric"
                        aria-label="Keep attachments for (days)"
                        value={days()}
                        ref={voidEvents('void-input', {
                          'void-input': (e) => {
                            setDays(e.detail.value);
                            setStatus('');
                          },
                        })}
                      />
                    </void-field>
                  </Show>
                </div>
                <void-button
                  class="sf-settings__choice"
                  size="sm"
                  variant="filled"
                  disabled={!ready() || undefined}
                  ref={voidEvents('void-button', { 'void-click': submit })}
                >
                  Save policy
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
      </void-card-body>
    </void-card>
  );
}
