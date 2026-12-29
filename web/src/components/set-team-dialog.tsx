// SPDX-License-Identifier: Apache-2.0
import { Show, createEffect, createSignal, untrack } from 'solid-js';
import type { ChannelTeam } from '@workfort/sharkfin-client';
import { errorText } from '../lib/error-text';
import { voidEvents } from '../lib/void-events';
import { TeamSelect } from './team-select';

interface SetTeamDialogProps {
  open: boolean;
  channel: string;
  /** The channel's team now. */
  team?: ChannelTeam;
  teams: ChannelTeam[];
  /** Gets the slug of the team, or "" for none. */
  onSave: (slug: string) => Promise<void> | void;
  onClose: () => void;
}

export function SetTeamDialog(props: SetTeamDialogProps) {
  const [slug, setSlug] = createSignal('');
  const [saving, setSaving] = createSignal(false);
  const [error, setError] = createSignal('');

  // Start afresh each time the dialog opens (or the channel changes while open).
  createEffect(
    () => (props.open ? props.channel : undefined),
    (channel) => {
      if (channel === undefined) return;
      setSlug(untrack(() => props.team?.slug ?? ''));
      setError('');
      setSaving(false);
    },
  );

  const canSave = () => !saving() && slug() !== (props.team?.slug ?? '');

  async function handleSave() {
    if (!canSave()) return;
    setSaving(true);
    setError('');
    try {
      await props.onSave(slug());
    } catch (err) {
      setError(errorText(err, 'Failed to set the team.'));
    } finally {
      setSaving(false);
    }
  }

  return (
    <void-dialog
      size="sm"
      class="sf-set-team-dialog"
      open={props.open || undefined}
      ref={voidEvents('void-dialog', { 'void-close': () => props.onClose() })}
    >
      <void-dialog-title>Set team: #{props.channel}</void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside">
          <Show when={error()}>
            <void-alert color="error">
              <void-alert-description>{error()}</void-alert-description>
            </void-alert>
          </Show>
          <TeamSelect teams={props.teams} value={slug()} onChange={setSlug} />
          <div class="sf-dialog__hint">
            Groups the channel and its sub-channels under the team in the sidebar. It doesn't change who has access.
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
          disabled={!canSave() || undefined}
          ref={voidEvents('void-button', { 'void-click': () => void handleSave() })}
        >
          {saving() ? 'Saving…' : 'Set team'}
        </void-button>
      </void-dialog-actions>
    </void-dialog>
  );
}
