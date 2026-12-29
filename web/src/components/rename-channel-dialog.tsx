// SPDX-License-Identifier: Apache-2.0
import { Show, createEffect, createMemo, createSignal, untrack } from 'solid-js';

import { CHANNEL_NAME_RE, isValidDisplayName } from '../lib/channel-name';
import { errorText } from '../lib/error-text';
import { voidEvents } from '../lib/void-events';
import { ChannelAliases } from './channel-aliases';

interface RenameChannelDialogProps {
  open: boolean;
  channel: string;
  uuid?: string;
  displayName?: string;
  /** Sets or, with "", clears the display name. Missing for sub-channels, which have none of their own. */
  onDisplayName?: (displayName: string) => Promise<void> | void;
  onRename: (newName: string) => Promise<void> | void;
  /** Other names that open the channel. */
  aliases?: string[];
  onAddAlias?: (alias: string) => Promise<void>;
  onRemoveAlias?: (alias: string) => Promise<void>;
  onClose: () => void;
}

export function RenameChannelDialog(props: RenameChannelDialogProps) {
  const [name, setName] = createSignal('');
  const [displayName, setDisplayName] = createSignal('');
  const [saving, setSaving] = createSignal(false);
  const [error, setError] = createSignal('');

  // Reset the form each time the dialog opens (or the channel changes while open).
  createEffect(
    () => (props.open ? props.channel : undefined),
    (channel) => {
      if (channel === undefined) return;
      setName(channel);
      setDisplayName(untrack(() => props.displayName ?? ''));
      setError('');
      setSaving(false);
    },
  );

  const trimmed = createMemo(() => name().trim().replace(/^#/, ''));
  const validFormat = createMemo(() => CHANNEL_NAME_RE.test(trimmed()));
  const nameChanged = () => trimmed() !== props.channel;
  const displayNameChanged = () =>
    Boolean(props.onDisplayName) && displayName().trim() !== (props.displayName ?? '');
  const validDisplayName = () => isValidDisplayName(displayName());
  const canSubmit = createMemo(
    () => validFormat() && validDisplayName() && (nameChanged() || displayNameChanged()) && !saving(),
  );

  async function handleSubmit() {
    const next = trimmed();
    if (!CHANNEL_NAME_RE.test(next)) {
      setError('Channel name must be 1–64 characters of letters, numbers, hyphens, or underscores.');
      return;
    }
    if (!canSubmit()) return;
    const renamed = nameChanged();

    setSaving(true);
    setError('');
    try {
      if (displayNameChanged()) await props.onDisplayName?.(displayName().trim());
      if (renamed) await props.onRename(next);
      else props.onClose();
    } catch (err) {
      setError(errorText(err, 'Failed to rename channel.'));
    } finally {
      setSaving(false);
    }
  }

  return (
    <void-dialog size="sm" open={props.open || undefined} ref={voidEvents('void-dialog', { 'void-close': () => props.onClose() })}>
      <void-dialog-title>Rename Channel</void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside">
          <Show when={error()}>
            <void-alert color="error">
              <void-alert-description>{error()}</void-alert-description>
            </void-alert>
          </Show>
          <void-field label="Channel name">
            <void-input
              placeholder="New channel name"
              value={name()}
              ref={voidEvents('void-input', {
                'void-input': (e) => {
                  setName(e.detail.value);
                  if (error()) setError('');
                },
              })}
              onKeyDown={(e) => {
                if (e.key === 'Enter') void handleSubmit();
              }}
            />
          </void-field>
          <Show when={trimmed().length > 0 && !validFormat()}>
            <div class="sf-muted">Use 1–64 characters: letters, numbers, - or _.</div>
          </Show>
          <Show when={props.onDisplayName}>
            <void-field label="Display name (optional)">
              <void-input
                placeholder={props.channel}
                value={displayName()}
                ref={voidEvents('void-input', {
                  'void-input': (e) => {
                    setDisplayName(e.detail.value);
                    if (error()) setError('');
                  },
                })}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') void handleSubmit();
                }}
              />
            </void-field>
            <div class="sf-muted">
              {validDisplayName()
                ? `Shown instead of the name. Links keep #${trimmed() || props.channel}.`
                : 'Use at most 64 characters.'}
            </div>
          </Show>
          <Show when={props.onAddAlias && props.onRemoveAlias}>
            <ChannelAliases
              open={props.open}
              channel={props.channel}
              aliases={props.aliases ?? []}
              onAdd={props.onAddAlias!}
              onRemove={props.onRemoveAlias!}
            />
          </Show>
          <Show when={props.uuid}>
            <div class="sf-muted">UUID: {props.uuid}</div>
          </Show>
        </void-stack>
      </void-dialog-body>
      <void-dialog-actions>
        <void-button
          variant="ghost"
          disabled={saving() || undefined}
          ref={voidEvents('void-button', { 'void-click': () => props.onClose() })}
        >
          Cancel
        </void-button>
        <void-button
          variant="filled"
          disabled={!canSubmit() || undefined}
          ref={voidEvents('void-button', { 'void-click': () => void handleSubmit() })}
        >
          {saving() ? 'Renaming…' : 'Rename'}
        </void-button>
      </void-dialog-actions>
    </void-dialog>
  );
}
