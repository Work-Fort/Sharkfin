// SPDX-License-Identifier: Apache-2.0
import { Show, createEffect, createMemo, createSignal } from 'solid-js';
import type { Channel, ChannelTeam } from '@workfort/sharkfin-client';
import { CHANNEL_NAME_RE, isValidDisplayName } from '../lib/channel-name';
import { errorText } from '../lib/error-text';
import { voidEvents } from '../lib/void-events';
import { TeamSelect } from './team-select';

export interface NewChannelOptions {
  parent?: string;
  /** The team's slug. */
  team?: string;
  displayName?: string;
}

interface CreateChannelDialogProps {
  open: boolean;
  parentChannel?: Channel | null;
  /** The team chosen to begin with. */
  team?: ChannelTeam;
  /** The teams to choose from; empty when the person may not set one. */
  teams?: ChannelTeam[];
  /** Rejects when the channel could not be created. */
  onCreate: (name: string, isPublic: boolean, opts: NewChannelOptions) => Promise<void> | void;
  onClose: () => void;
}

export function CreateChannelDialog(props: CreateChannelDialogProps) {
  const [name, setName] = createSignal('');
  const [isPublic, setIsPublic] = createSignal(true);
  const [displayName, setDisplayName] = createSignal('');
  const [team, setTeam] = createSignal('');
  const [saving, setSaving] = createSignal(false);
  const [error, setError] = createSignal('');

  const parent = createMemo(() => props.parentChannel ?? null);
  const lockedPrivate = createMemo(() => {
    const p = parent();
    return Boolean(p && !p.public);
  });

  // Start afresh each time the dialog opens, with the parent's visibility (or public).
  createEffect(
    () => (props.open ? { isPublic: props.parentChannel?.public ?? true, team: props.team?.slug ?? '' } : undefined),
    (initial) => {
      if (!initial) return;
      setName('');
      setDisplayName('');
      setIsPublic(initial.isPublic);
      setTeam(initial.team);
      setError('');
      setSaving(false);
    },
  );

  const slugPreview = createMemo(() => {
    const p = parent();
    const trimmed = name().trim().replace(/^#/, '');
    if (!p || !trimmed) return '';
    const prefix = `${p.name}-`;
    return trimmed.startsWith(prefix) && trimmed.length > prefix.length ? trimmed : `${prefix}${trimmed}`;
  });

  const cleanName = () => name().trim().replace(/^#/, '');
  const canCreate = () => !saving() && cleanName() !== '' && (Boolean(parent()) || isValidDisplayName(displayName()));

  async function handleCreate() {
    if (!canCreate()) return;
    const n = cleanName();
    if (!CHANNEL_NAME_RE.test(n)) {
      setError('Channel name must be 1–64 characters of letters, numbers, hyphens, or underscores.');
      return;
    }
    const p = parent();
    // A sub-channel has its parent's team, and no display name of its own.
    const opts: NewChannelOptions = p
      ? { parent: p.name }
      : {
          ...(props.teams?.length && team() ? { team: team() } : {}),
          ...(displayName().trim() ? { displayName: displayName().trim() } : {}),
        };
    setSaving(true);
    setError('');
    try {
      await props.onCreate(n, lockedPrivate() ? false : isPublic(), opts);
    } catch (err) {
      setError(errorText(err, 'Failed to create the channel.'));
    } finally {
      setSaving(false);
    }
  }

  return (
    <void-dialog size="sm" open={props.open || undefined} ref={voidEvents('void-dialog', { 'void-close': () => props.onClose() })}>
      <void-dialog-title>
        {parent() ? `New Sub-Channel in #${parent()!.name}` : 'Create Channel'}
      </void-dialog-title>
      <void-dialog-body>
        <void-stack gap="inside">
          <Show when={error()}>
            <void-alert color="error">
              <void-alert-description>{error()}</void-alert-description>
            </void-alert>
          </Show>
          <void-field label={parent() ? 'Sub-channel name' : 'Channel name'}>
            <void-input
              placeholder={parent() ? 'e.g. debug' : 'Channel name'}
              value={name()}
              ref={voidEvents('void-input', {
                'void-input': (e) => {
                  setName(e.detail.value);
                  if (error()) setError('');
                },
              })}
              onKeyDown={(e) => {
                if (e.key === 'Enter') void handleCreate();
              }}
            />
          </void-field>
          <Show when={slugPreview()}>
            {(slug) => (
              <div class="sf-dialog__hint">
                Canonical channel: <code>#{slug()}</code>
              </div>
            )}
          </Show>
          <Show when={!parent()}>
            <void-field label="Display name (optional)">
              <void-input
                placeholder={cleanName() || 'Shown instead of the name'}
                value={displayName()}
                ref={voidEvents('void-input', { 'void-input': (e) => setDisplayName(e.detail.value) })}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') void handleCreate();
                }}
              />
            </void-field>
            <Show when={!isValidDisplayName(displayName())}>
              <div class="sf-muted">Use at most 64 characters.</div>
            </Show>
            <Show when={props.teams?.length}>
              <TeamSelect teams={props.teams!} value={team()} onChange={setTeam} />
            </Show>
          </Show>
          <void-checkbox
            checked={isPublic() || undefined}
            disabled={lockedPrivate() || undefined}
            ref={voidEvents('void-checkbox', {
              'void-change': (e) => {
                if (!lockedPrivate()) setIsPublic(e.detail.checked);
              },
            })}
          >
            {lockedPrivate() ? 'Private (inherited from parent)' : 'Public channel'}
          </void-checkbox>
        </void-stack>
      </void-dialog-body>
      <void-dialog-actions>
        <void-button variant="ghost" disabled={saving() || undefined} ref={voidEvents('void-button', { 'void-click': () => props.onClose() })}>
          Cancel
        </void-button>
        <void-button
          variant="filled"
          disabled={!canCreate() || undefined}
          ref={voidEvents('void-button', { 'void-click': () => void handleCreate() })}
        >
          {saving() ? 'Creating…' : 'Create'}
        </void-button>
      </void-dialog-actions>
    </void-dialog>
  );
}
