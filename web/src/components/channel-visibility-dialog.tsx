// SPDX-License-Identifier: Apache-2.0
import { Show, createEffect, createSignal, untrack } from 'solid-js';

import { voidEvents } from '../lib/void-events';

interface ChannelVisibilityDialogProps {
  open: boolean;
  channel: string;
  /** The channel's current visibility; confirming switches to the other one. */
  isPublic: boolean;
  onConfirm: (isPublic: boolean) => Promise<void> | void;
  onClose: () => void;
}

export function ChannelVisibilityDialog(props: ChannelVisibilityDialogProps) {
  const [saving, setSaving] = createSignal(false);
  const [error, setError] = createSignal('');
  // Fixed while the dialog is open: channel.updated flips isPublic before the dialog has closed.
  const [next, setNext] = createSignal(true);
  const action = () => (next() ? 'Make public' : 'Make private');

  // Start afresh each time the dialog opens (or the channel changes while open).
  createEffect(
    () => (props.open ? props.channel : undefined),
    (channel) => {
      if (channel === undefined) return;
      setNext(!untrack(() => props.isPublic));
      setError('');
      setSaving(false);
    },
  );

  async function handleConfirm() {
    if (saving()) return;
    setSaving(true);
    setError('');
    try {
      await props.onConfirm(next());
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to change the channel.');
    } finally {
      setSaving(false);
    }
  }

  return (
    <void-dialog
      size="sm"
      class="sf-visibility-dialog"
      open={props.open || undefined}
      ref={voidEvents('void-dialog', { 'void-close': () => props.onClose() })}
    >
      <void-dialog-title>
        {action()}: #{props.channel}
      </void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside">
          <Show when={error()}>
            <void-alert color="error">
              <void-alert-description>{error()}</void-alert-description>
            </void-alert>
          </Show>
          <div class="sf-settings__desc">
            {next()
              ? 'Everyone who can read public channels will see its whole history. Sub-channels keep their own visibility.'
              : 'Only members will be able to read this channel. Sub-channels keep their own visibility.'}
          </div>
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
          disabled={saving() || undefined}
          ref={voidEvents('void-button', { 'void-click': () => void handleConfirm() })}
        >
          {saving() ? 'Saving…' : action()}
        </void-button>
      </void-dialog-actions>
    </void-dialog>
  );
}
